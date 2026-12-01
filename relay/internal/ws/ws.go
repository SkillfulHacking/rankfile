// Package ws is a small, dependency-free RFC 6455 WebSocket server implementation.
// It supports what the relay needs: text messages, fragmentation, ping/pong and
// close handshakes, with a hard per-message size limit. No extensions (no compression).
package ws

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

const (
	opCont   = 0x0
	opText   = 0x1
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA
)

// Close codes used by the relay.
const (
	CloseNormal       = 1000
	CloseGoingAway    = 1001
	CloseProtocol     = 1002
	CloseTooBig       = 1009
	CloseUnauthorized = 4401
)

var ErrClosed = errors.New("ws: connection closed")

// CloseError reports the close code the peer sent.
type CloseError struct{ Code int }

func (e *CloseError) Error() string { return fmt.Sprintf("ws: closed with code %d", e.Code) }

type Conn struct {
	nc       net.Conn
	br       *bufio.Reader
	wmu      sync.Mutex
	maxBytes int64
	closed   bool
	// Protocols holds every subprotocol the client offered (used for bearer auth).
	Protocols []string
}

// Upgrade performs the server handshake. `choose` picks the subprotocol to echo
// from those offered ("" for none). maxBytes caps a single (reassembled) message.
func Upgrade(w http.ResponseWriter, r *http.Request, choose func(offered []string) string, maxBytes int64) (*Conn, error) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return nil, errors.New("ws: not GET")
	}
	if !headerHasToken(r.Header, "Connection", "upgrade") || !headerHasToken(r.Header, "Upgrade", "websocket") {
		http.Error(w, "websocket upgrade required", http.StatusUpgradeRequired)
		return nil, errors.New("ws: missing upgrade headers")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		w.Header().Set("Sec-WebSocket-Version", "13")
		http.Error(w, "unsupported websocket version", http.StatusBadRequest)
		return nil, errors.New("ws: bad version")
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	if raw, err := base64.StdEncoding.DecodeString(key); err != nil || len(raw) != 16 {
		http.Error(w, "bad websocket key", http.StatusBadRequest)
		return nil, errors.New("ws: bad key")
	}
	var offered []string
	for _, v := range r.Header.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				offered = append(offered, p)
			}
		}
	}
	proto := ""
	if choose != nil {
		proto = choose(offered)
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "server cannot hijack", http.StatusInternalServerError)
		return nil, errors.New("ws: no hijacker")
	}
	nc, rw, err := hj.Hijack()
	if err != nil {
		return nil, err
	}
	h := sha1.Sum([]byte(key + guid))
	resp := "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " +
		base64.StdEncoding.EncodeToString(h[:]) + "\r\n"
	if proto != "" {
		resp += "Sec-WebSocket-Protocol: " + proto + "\r\n"
	}
	resp += "\r\n"
	_ = nc.SetDeadline(time.Time{})
	if _, err := nc.Write([]byte(resp)); err != nil {
		nc.Close()
		return nil, err
	}
	return &Conn{nc: nc, br: rw.Reader, maxBytes: maxBytes, Protocols: offered}, nil
}

func headerHasToken(h http.Header, name, token string) bool {
	for _, v := range h.Values(name) {
		for _, t := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(t), token) {
				return true
			}
		}
	}
	return false
}

// SetReadDeadline bounds how long the next read may block (keepalive timeouts).
func (c *Conn) SetReadDeadline(t time.Time) error { return c.nc.SetReadDeadline(t) }

func (c *Conn) RemoteAddr() net.Addr { return c.nc.RemoteAddr() }

// ReadText returns the next complete text message, answering pings and close frames itself.
func (c *Conn) ReadText() ([]byte, error) {
	var msg []byte
	var started bool
	for {
		fin, op, payload, err := c.readFrame()
		if err != nil {
			return nil, err
		}
		switch op {
		case opPing:
			if err := c.writeFrame(opPong, payload); err != nil {
				return nil, err
			}
			continue
		case opPong:
			continue
		case opClose:
			code := CloseNormal
			if len(payload) >= 2 {
				code = int(binary.BigEndian.Uint16(payload[:2]))
			}
			_ = c.writeClose(code, "")
			c.nc.Close()
			return nil, &CloseError{Code: code}
		case opText, opBinary:
			if started {
				c.fail(CloseProtocol)
				return nil, errors.New("ws: new message before previous finished")
			}
			started = true
			msg = append(msg[:0], payload...)
		case opCont:
			if !started {
				c.fail(CloseProtocol)
				return nil, errors.New("ws: continuation without start")
			}
			msg = append(msg, payload...)
		default:
			c.fail(CloseProtocol)
			return nil, fmt.Errorf("ws: unknown opcode %d", op)
		}
		if int64(len(msg)) > c.maxBytes {
			c.fail(CloseTooBig)
			return nil, errors.New("ws: message too big")
		}
		if fin {
			return msg, nil
		}
	}
}

func (c *Conn) readFrame() (fin bool, op byte, payload []byte, err error) {
	var hdr [2]byte
	if _, err = io.ReadFull(c.br, hdr[:]); err != nil {
		return
	}
	fin = hdr[0]&0x80 != 0
	if hdr[0]&0x70 != 0 { // RSV bits: no extensions negotiated
		c.fail(CloseProtocol)
		return false, 0, nil, errors.New("ws: reserved bits set")
	}
	op = hdr[0] & 0x0F
	masked := hdr[1]&0x80 != 0
	if !masked {
		c.fail(CloseProtocol)
		return false, 0, nil, errors.New("ws: client frames must be masked")
	}
	n := int64(hdr[1] & 0x7F)
	switch n {
	case 126:
		var b [2]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		n = int64(binary.BigEndian.Uint16(b[:]))
	case 127:
		var b [8]byte
		if _, err = io.ReadFull(c.br, b[:]); err != nil {
			return
		}
		u := binary.BigEndian.Uint64(b[:])
		if u > uint64(c.maxBytes) {
			c.fail(CloseTooBig)
			return false, 0, nil, errors.New("ws: frame too big")
		}
		n = int64(u)
	}
	if op >= 0x8 && (n > 125 || !fin) {
		c.fail(CloseProtocol)
		return false, 0, nil, errors.New("ws: bad control frame")
	}
	if n > c.maxBytes {
		c.fail(CloseTooBig)
		return false, 0, nil, errors.New("ws: frame too big")
	}
	var mask [4]byte
	if _, err = io.ReadFull(c.br, mask[:]); err != nil {
		return
	}
	payload = make([]byte, n)
	if _, err = io.ReadFull(c.br, payload); err != nil {
		return
	}
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return
}

func (c *Conn) writeFrame(op byte, payload []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	if c.closed {
		return ErrClosed
	}
	hdr := make([]byte, 0, 10)
	hdr = append(hdr, 0x80|op)
	switch n := len(payload); {
	case n < 126:
		hdr = append(hdr, byte(n))
	case n <= 0xFFFF:
		hdr = append(hdr, 126, byte(n>>8), byte(n))
	default:
		hdr = append(hdr, 127)
		hdr = binary.BigEndian.AppendUint64(hdr, uint64(n))
	}
	_ = c.nc.SetWriteDeadline(time.Now().Add(10 * time.Second))
	if _, err := c.nc.Write(append(hdr, payload...)); err != nil {
		return err
	}
	if op == opClose {
		c.closed = true
	}
	return nil
}

// WriteText sends one unfragmented text message. Safe for concurrent use.
func (c *Conn) WriteText(b []byte) error { return c.writeFrame(opText, b) }

// Ping sends a ping control frame.
func (c *Conn) Ping() error { return c.writeFrame(opPing, nil) }

func (c *Conn) writeClose(code int, reason string) error {
	if len(reason) > 120 {
		reason = reason[:120]
	}
	p := binary.BigEndian.AppendUint16(nil, uint16(code))
	return c.writeFrame(opClose, append(p, reason...))
}

// Close sends a close frame with code and reason, then closes the socket.
func (c *Conn) Close(code int, reason string) error {
	_ = c.writeClose(code, reason)
	return c.nc.Close()
}

func (c *Conn) fail(code int) {
	_ = c.writeClose(code, "")
	c.nc.Close()
}
