package server

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SkillfulHacking/rankfile/relay/internal/store"
)

const appOrigin = "https://app.example"

type harness struct {
	t     *testing.T
	ts    *httptest.Server
	srv   *Server
	mu    sync.Mutex
	links map[string]string // email -> last link
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db, err := store.Open("")
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, links: map[string]string{}}
	h.srv = New(Config{
		AppOrigins: []string{appOrigin}, OpenSignup: true,
		Logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		MagicLinkTo: func(email, link string) { h.mu.Lock(); h.links[email] = link; h.mu.Unlock() },
	}, db)
	h.ts = httptest.NewServer(h.srv.Handler())
	t.Cleanup(func() { h.srv.Close(); h.ts.Close(); db.Close() })
	return h
}

func (h *harness) call(method, path, token string, body any, out any) int {
	h.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, h.ts.URL+path, rd)
	req.Header.Set("Origin", appOrigin)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		h.t.Fatal(err)
	}
	defer res.Body.Close()
	if out != nil {
		_ = json.NewDecoder(res.Body).Decode(out)
	}
	return res.StatusCode
}

func (h *harness) guest(name string) (token, id string) {
	var r struct {
		Token string     `json:"token"`
		Me    meResponse `json:"me"`
	}
	if code := h.call("POST", "/api/auth/guest", "", map[string]string{"name": name}, &r); code != 200 {
		h.t.Fatalf("guest %s: %d", name, code)
	}
	return r.Token, r.Me.ID
}

// ---- minimal test WebSocket client ----

type wsClient struct {
	t    *testing.T
	conn net.Conn
	br   *bufio.Reader
	msgs chan map[string]any
}

func (h *harness) dial(token string) *wsClient {
	h.t.Helper()
	u, _ := url.Parse(h.ts.URL)
	conn, err := net.Dial("tcp", u.Host)
	if err != nil {
		h.t.Fatal(err)
	}
	keyRaw := make([]byte, 16)
	rand.Read(keyRaw)
	key := base64.StdEncoding.EncodeToString(keyRaw)
	req := "GET /api/ws HTTP/1.1\r\nHost: " + u.Host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: " + key +
		"\r\nOrigin: " + appOrigin + "\r\nSec-WebSocket-Protocol: rankfile.v1, bearer." + token + "\r\n\r\n"
	conn.Write([]byte(req))
	br := bufio.NewReader(conn)
	res, err := http.ReadResponse(br, nil)
	if err != nil || res.StatusCode != 101 {
		h.t.Fatalf("handshake: %v %v", err, res)
	}
	sum := sha1.Sum([]byte(key + guid))
	if res.Header.Get("Sec-WebSocket-Accept") != base64.StdEncoding.EncodeToString(sum[:]) || res.Header.Get("Sec-WebSocket-Protocol") != "rankfile.v1" {
		h.t.Fatalf("bad handshake headers: %v", res.Header)
	}
	c := &wsClient{t: h.t, conn: conn, br: br, msgs: make(chan map[string]any, 100)}
	go c.read()
	h.t.Cleanup(func() { conn.Close() })
	return c
}

const guid = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"

func (c *wsClient) read() {
	defer close(c.msgs)
	for {
		var hdr [2]byte
		if _, err := io.ReadFull(c.br, hdr[:]); err != nil {
			return
		}
		n := int(hdr[1] & 0x7f)
		if n == 126 {
			var b [2]byte
			io.ReadFull(c.br, b[:])
			n = int(binary.BigEndian.Uint16(b[:]))
		} else if n == 127 {
			var b [8]byte
			io.ReadFull(c.br, b[:])
			n = int(binary.BigEndian.Uint64(b[:]))
		}
		p := make([]byte, n)
		io.ReadFull(c.br, p)
		switch hdr[0] & 0x0f {
		case 1:
			var m map[string]any
			json.Unmarshal(p, &m)
			c.msgs <- m
		case 8:
			code := 0
			if len(p) >= 2 {
				code = int(binary.BigEndian.Uint16(p))
			}
			c.msgs <- map[string]any{"t": "_closed", "code": float64(code)}
			return
		}
	}
}

func (c *wsClient) send(v any) {
	p, _ := json.Marshal(v)
	mask := []byte{1, 2, 3, 4}
	frame := []byte{0x81}
	if len(p) < 126 {
		frame = append(frame, 0x80|byte(len(p)))
	} else {
		frame = append(frame, 0x80|126, byte(len(p)>>8), byte(len(p)))
	}
	frame = append(frame, mask...)
	for i, b := range p {
		frame = append(frame, b^mask[i%4])
	}
	c.conn.Write(frame)
}

// expect waits for the next message of type t, skipping presence chatter.
func (c *wsClient) expect(t string) map[string]any {
	c.t.Helper()
	deadline := time.After(3 * time.Second)
	for {
		select {
		case m, ok := <-c.msgs:
			if !ok {
				c.t.Fatalf("connection closed waiting for %s", t)
			}
			if m["t"] == t {
				return m
			}
			if m["t"] == "error" && t != "error" {
				c.t.Fatalf("server error waiting for %s: %v", t, m["msg"])
			}
		case <-deadline:
			c.t.Fatalf("timed out waiting for %s", t)
		}
	}
}

// ---- tests ----

func TestLiveChallengeGame(t *testing.T) {
	h := newHarness(t)
	ta, ida := h.guest("Alice")
	tb, idb := h.guest("Bob")
	a := h.dial(ta)
	a.expect("presence")
	b := h.dial(tb)
	b.expect("presence")
	for {
		u := a.expect("presence_update")["user"].(map[string]any)
		if u["id"] == idb {
			if u["status"] != "online" {
				t.Fatalf("alice should see bob online: %v", u)
			}
			break
		}
	}

	a.send(map[string]any{"t": "challenge", "to": idb, "tc": map[string]int{"initial": 60, "increment": 1}, "color": "w"})
	a.expect("invite_sent")
	inv := b.expect("invite")["invite"].(map[string]any)
	b.send(map[string]any{"t": "invite_accept", "id": inv["id"]})
	g := a.expect("game_start")["game"].(map[string]any)
	b.expect("game_start")
	gid := g["id"].(string)
	if g["white"].(map[string]any)["id"] != ida {
		t.Fatalf("alice asked for white: %v", g["white"])
	}

	// Bob can't move out of turn.
	b.send(map[string]any{"t": "move", "game": gid, "uci": "e7e5", "ply": 1})
	if m := b.expect("error"); !strings.Contains(m["msg"].(string), "turn") {
		t.Fatalf("expected turn error, got %v", m)
	}
	a.send(map[string]any{"t": "move", "game": gid, "uci": "e2e4", "ply": 1})
	if m := b.expect("move"); m["uci"] != "e2e4" || m["ply"] != float64(1) {
		t.Fatalf("bad move relay %v", m)
	}
	a.expect("move")
	b.send(map[string]any{"t": "move", "game": gid, "uci": "e7e5", "ply": 2})
	a.expect("move")

	// Draw offer, declined; then resign.
	a.send(map[string]any{"t": "draw_offer", "game": gid})
	b.expect("draw_offer")
	b.send(map[string]any{"t": "draw_reply", "game": gid, "accept": false})
	a.expect("draw_declined")
	b.send(map[string]any{"t": "resign", "game": gid})
	end := a.expect("game_end")["result"].(map[string]any)
	if end["winner"] != "w" || end["reason"] != "resignation" {
		t.Fatalf("bad result %v", end)
	}

	var got struct {
		Game map[string]any `json:"game"`
	}
	if code := h.call("GET", "/api/games/"+gid, ta, nil, &got); code != 200 || len(got.Game["moves"].([]any)) != 2 {
		t.Fatalf("game fetch: %d %v", code, got)
	}
	// Strangers can't read it.
	tc, _ := h.guest("Carol")
	if code := h.call("GET", "/api/games/"+gid, tc, nil, nil); code != 404 {
		t.Fatalf("stranger read game: %d", code)
	}
}

func TestChallengeOfflineFails(t *testing.T) {
	h := newHarness(t)
	ta, _ := h.guest("Alice")
	_, idb := h.guest("Bob")
	a := h.dial(ta)
	a.send(map[string]any{"t": "challenge", "to": idb, "tc": nil, "color": "r"})
	if m := a.expect("invite_failed"); m["reason"] != "offline" {
		t.Fatalf("got %v", m)
	}
}

func TestLinkInviteWithMagicSignup(t *testing.T) {
	h := newHarness(t)
	ta, _ := h.guest("Alice")
	a := h.dial(ta)
	var inv struct {
		Token string `json:"token"`
		URL   string `json:"url"`
	}
	if code := h.call("POST", "/api/invites", ta, map[string]any{"tc": nil, "color": "b", "returnTo": appOrigin + "/rankfile/"}, &inv); code != 200 {
		t.Fatalf("create invite %d", code)
	}
	if !strings.HasPrefix(inv.URL, appOrigin+"/rankfile/#/join/"+inv.Token+"?relay=") {
		t.Fatalf("bad invite url %s", inv.URL)
	}
	// returnTo must be an allowed app.
	if code := h.call("POST", "/api/invites", ta, map[string]any{"tc": nil, "color": "b", "returnTo": "https://evil.example/"}, nil); code != 400 {
		t.Fatalf("open redirect allowed: %d", code)
	}
	// Email it to a new person; the emailed magic link signs them up.
	if code := h.call("POST", "/api/invites/"+inv.Token+"/email", ta, map[string]any{"email": "dan@example.net", "returnTo": appOrigin + "/rankfile/"}, nil); code != 200 {
		t.Fatalf("email invite %d", code)
	}
	h.mu.Lock()
	link := h.links["dan@example.net"]
	h.mu.Unlock()
	frag := link[strings.Index(link, "#/auth/magic/")+len("#/auth/magic/"):]
	magic := frag[:strings.Index(frag, "?")]
	var ver struct {
		Token string     `json:"token"`
		Me    meResponse `json:"me"`
	}
	if code := h.call("POST", "/api/auth/magic/verify", "", map[string]string{"token": magic}, &ver); code != 200 || ver.Me.Email != "dan@example.net" {
		t.Fatalf("verify %d %+v", code, ver)
	}
	if code := h.call("POST", "/api/auth/magic/verify", "", map[string]string{"token": magic}, nil); code != 401 {
		t.Fatalf("magic link reusable: %d", code)
	}
	var acc struct {
		Game map[string]any `json:"game"`
	}
	if code := h.call("POST", "/api/invites/"+inv.Token+"/accept", ver.Token, nil, &acc); code != 200 {
		t.Fatalf("accept %d", code)
	}
	if acc.Game["white"].(map[string]any)["id"] != ver.Me.ID {
		t.Fatalf("Alice chose black, so Dan should be white: %v", acc.Game)
	}
	a.expect("game_start")
	if code := h.call("POST", "/api/invites/"+inv.Token+"/accept", ver.Token, nil, nil); code != 400 {
		t.Fatalf("invite reusable: %d", code)
	}
}

func TestOriginAndAuthChecks(t *testing.T) {
	h := newHarness(t)
	req, _ := http.NewRequest("GET", h.ts.URL+"/api/health", nil)
	req.Header.Set("Origin", "https://evil.example")
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != 403 {
		t.Fatalf("foreign origin allowed: %d", res.StatusCode)
	}
	if code := h.call("GET", "/api/me", "nope", nil, nil); code != 401 {
		t.Fatalf("bad token accepted: %d", code)
	}
	c := h.dial("nope")
	if m := c.expect("_closed"); m["code"] != float64(4401) {
		t.Fatalf("expected 4401 close, got %v", m)
	}
	// Magic start never reveals whether an account exists, and rejects foreign returnTo.
	if code := h.call("POST", "/api/auth/magic/start", "", map[string]string{"email": "x@example.net", "returnTo": "https://evil.example/"}, nil); code != 400 {
		t.Fatalf("foreign returnTo accepted: %d", code)
	}
	if code := h.call("POST", "/api/auth/magic/start", "", map[string]string{"email": "x@example.net\r\nBcc: y@z", "returnTo": appOrigin}, nil); code != 400 {
		t.Fatalf("header injection accepted: %d", code)
	}
}

// Regression: a client disconnecting while presence is being broadcast used to race
// a channel close against a send (caught by -race in CI).
func TestDisconnectDuringBroadcast(t *testing.T) {
	h := newHarness(t)
	var tokens []string
	for i := 0; i < 5; i++ { // guest sign-up allows 5 per IP
		tok, _ := h.guest("P" + string(rune('A'+i)))
		tokens = append(tokens, tok)
	}
	stay := h.dial(tokens[0])
	var wg sync.WaitGroup
	for round := 0; round < 15; round++ {
		for _, tok := range tokens[1:] {
			wg.Add(1)
			go func(tok string) {
				defer wg.Done()
				c := h.dial(tok)
				c.send(map[string]any{"t": "status", "status": "away"})
				c.conn.Close()
			}(tok)
		}
		wg.Wait()
	}
	stay.send(map[string]any{"t": "ping"})
	stay.expect("presence")
}
