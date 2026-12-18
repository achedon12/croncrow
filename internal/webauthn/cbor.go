package webauthn

import (
	"encoding/binary"
	"errors"
)

// A small CBOR (RFC 8949) decoder for what authenticators send: maps,
// arrays, byte and text strings, integers, simple values. Tags,
// indefinite lengths and floats are refused: no authenticator uses them in
// the structures read here.

var errCBOR = errors.New("malformed CBOR")

const (
	maxCBORDepth = 8
	maxCBORItems = 256
)

// decodeCBOR decodes one item from b and returns it with the number of
// bytes it took. Maps come back as map[any]any with int64 or string keys,
// byte strings as []byte, text as string, integers as int64.
func decodeCBOR(b []byte) (any, int, error) {
	d := cborDecoder{b: b}
	v, err := d.item(0)
	return v, d.off, err
}

type cborDecoder struct {
	b   []byte
	off int
}

func (d *cborDecoder) head() (major byte, arg uint64, err error) {
	if d.off >= len(d.b) {
		return 0, 0, errCBOR
	}
	ib := d.b[d.off]
	d.off++
	major, info := ib>>5, ib&0x1f
	switch {
	case info < 24:
		return major, uint64(info), nil
	case info <= 27:
		n := 1 << (info - 24)
		if len(d.b)-d.off < n {
			return 0, 0, errCBOR
		}
		p := d.b[d.off : d.off+n]
		d.off += n
		switch n {
		case 1:
			arg = uint64(p[0])
		case 2:
			arg = uint64(binary.BigEndian.Uint16(p))
		case 4:
			arg = uint64(binary.BigEndian.Uint32(p))
		default:
			arg = binary.BigEndian.Uint64(p)
		}
		return major, arg, nil
	}
	return 0, 0, errCBOR
}

func (d *cborDecoder) item(depth int) (any, error) {
	if depth > maxCBORDepth {
		return nil, errCBOR
	}
	major, arg, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case 0:
		if arg > 1<<63-1 {
			return nil, errCBOR
		}
		return int64(arg), nil
	case 1:
		if arg > 1<<63-1 {
			return nil, errCBOR
		}
		return -1 - int64(arg), nil
	case 2, 3:
		if arg > uint64(len(d.b)-d.off) {
			return nil, errCBOR
		}
		s := d.b[d.off : d.off+int(arg)]
		d.off += int(arg)
		if major == 3 {
			return string(s), nil
		}
		return append([]byte(nil), s...), nil
	case 4:
		if arg > maxCBORItems {
			return nil, errCBOR
		}
		out := make([]any, 0, arg)
		for range arg {
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	case 5:
		if arg > maxCBORItems {
			return nil, errCBOR
		}
		out := make(map[any]any, arg)
		for range arg {
			k, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			switch k.(type) {
			case int64, string:
			default:
				return nil, errCBOR
			}
			v, err := d.item(depth + 1)
			if err != nil {
				return nil, err
			}
			if _, dup := out[k]; dup {
				return nil, errCBOR
			}
			out[k] = v
		}
		return out, nil
	case 7:
		switch arg {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22:
			return nil, nil
		}
	}
	return nil, errCBOR
}
