package webauthn

import (
	"encoding/binary"
	"errors"
	"fmt"
)

// A deliberately small CBOR decoder (RFC 8949) covering what WebAuthn uses:
// unsigned/negative ints, byte and text strings, arrays, maps, and simple
// values (false/true/null). Indefinite lengths, tags and floats are rejected.

const maxDepth = 16

var errCBOR = errors.New("webauthn: malformed CBOR")

// decodeCBOR decodes one item from b and returns it with the number of bytes consumed.
// Maps decode to map[any]any with int64 or string keys.
func decodeCBOR(b []byte) (any, int, error) {
	return decodeItem(b, 0)
}

func decodeItem(b []byte, depth int) (any, int, error) {
	if depth > maxDepth {
		return nil, 0, fmt.Errorf("%w: nested too deep", errCBOR)
	}
	if len(b) == 0 {
		return nil, 0, fmt.Errorf("%w: unexpected end", errCBOR)
	}
	major := b[0] >> 5
	info := b[0] & 0x1f
	arg, n, err := readArg(b, info)
	if err != nil {
		return nil, 0, err
	}
	switch major {
	case 0:
		if arg > 1<<62 {
			return nil, 0, fmt.Errorf("%w: int overflow", errCBOR)
		}
		return int64(arg), n, nil
	case 1:
		if arg > 1<<62 {
			return nil, 0, fmt.Errorf("%w: int overflow", errCBOR)
		}
		return -1 - int64(arg), n, nil
	case 2, 3:
		if arg > uint64(len(b)-n) {
			return nil, 0, fmt.Errorf("%w: string past end", errCBOR)
		}
		end := n + int(arg)
		if major == 2 {
			out := make([]byte, arg)
			copy(out, b[n:end])
			return out, end, nil
		}
		return string(b[n:end]), end, nil
	case 4:
		if arg > uint64(len(b)) {
			return nil, 0, fmt.Errorf("%w: array too long", errCBOR)
		}
		out := make([]any, 0, arg)
		for i := uint64(0); i < arg; i++ {
			v, m, err := decodeItem(b[n:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			out = append(out, v)
			n += m
		}
		return out, n, nil
	case 5:
		if arg > uint64(len(b)) {
			return nil, 0, fmt.Errorf("%w: map too long", errCBOR)
		}
		out := make(map[any]any, arg)
		for i := uint64(0); i < arg; i++ {
			k, m, err := decodeItem(b[n:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			n += m
			switch k.(type) {
			case int64, string:
			default:
				return nil, 0, fmt.Errorf("%w: unsupported map key", errCBOR)
			}
			if _, dup := out[k]; dup {
				return nil, 0, fmt.Errorf("%w: duplicate map key", errCBOR)
			}
			v, m, err := decodeItem(b[n:], depth+1)
			if err != nil {
				return nil, 0, err
			}
			n += m
			out[k] = v
		}
		return out, n, nil
	case 7:
		switch info {
		case 20:
			return false, n, nil
		case 21:
			return true, n, nil
		case 22:
			return nil, n, nil
		}
		return nil, 0, fmt.Errorf("%w: unsupported simple/float value", errCBOR)
	default:
		return nil, 0, fmt.Errorf("%w: tags not supported", errCBOR)
	}
}

func readArg(b []byte, info byte) (uint64, int, error) {
	switch {
	case info < 24:
		return uint64(info), 1, nil
	case info == 24:
		if len(b) < 2 {
			return 0, 0, errCBOR
		}
		return uint64(b[1]), 2, nil
	case info == 25:
		if len(b) < 3 {
			return 0, 0, errCBOR
		}
		return uint64(binary.BigEndian.Uint16(b[1:3])), 3, nil
	case info == 26:
		if len(b) < 5 {
			return 0, 0, errCBOR
		}
		return uint64(binary.BigEndian.Uint32(b[1:5])), 5, nil
	case info == 27:
		if len(b) < 9 {
			return 0, 0, errCBOR
		}
		return binary.BigEndian.Uint64(b[1:9]), 9, nil
	}
	return 0, 0, fmt.Errorf("%w: indefinite or reserved length", errCBOR)
}
