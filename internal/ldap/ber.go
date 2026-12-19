// Package ldap is a small LDAPv3 client (RFC 4511): simple bind, search,
// StartTLS, unbind, over TLS only. It speaks the subset a sign-in needs
// and nothing more, and reads what the server sends with bounded sizes:
// a message is at most MaxMessageSize bytes, nested at most maxDepth
// levels, and malformed input is an error, never a panic.
package ldap

import (
	"bufio"
	"errors"
	"fmt"
	"io"
)

// MaxMessageSize bounds a message read from the server.
const MaxMessageSize = 1 << 20

// maxDepth bounds the nesting of a decoded message.
const maxDepth = 32

// BER classes and the universal tags used by LDAP.
const (
	classUniversal   = 0x00
	classApplication = 0x40
	classContext     = 0x80

	tagBoolean     = 0x01
	tagInteger     = 0x02
	tagOctetString = 0x04
	tagEnumerated  = 0x0a
	tagSequence    = 0x10
	tagSet         = 0x11
)

// ErrMalformed is returned for a message that does not decode.
var ErrMalformed = errors.New("ldap: malformed message")

// packet is a decoded BER element.
type packet struct {
	class       byte
	constructed bool
	tag         int
	// value is the content of a primitive element.
	value    []byte
	children []*packet
}

func (p *packet) is(class byte, constructed bool, tag int) bool {
	return p != nil && p.class == class && p.constructed == constructed && p.tag == tag
}

// --- encoding -------------------------------------------------------------------

// appendLength appends a definite length.
func appendLength(b []byte, n int) []byte {
	switch {
	case n < 0x80:
		return append(b, byte(n))
	case n <= 0xff:
		return append(b, 0x81, byte(n))
	case n <= 0xffff:
		return append(b, 0x82, byte(n>>8), byte(n))
	case n <= 0xffffff:
		return append(b, 0x83, byte(n>>16), byte(n>>8), byte(n))
	default:
		return append(b, 0x84, byte(n>>24), byte(n>>16), byte(n>>8), byte(n))
	}
}

// tlv encodes an element of a low tag number (< 31).
func tlv(class byte, constructed bool, tag int, content ...[]byte) []byte {
	n := 0
	for _, c := range content {
		n += len(c)
	}
	id := class | byte(tag)
	if constructed {
		id |= 0x20
	}
	b := appendLength([]byte{id}, n)
	for _, c := range content {
		b = append(b, c...)
	}
	return b
}

func berInt(class byte, tag int, v int64) []byte {
	var c []byte
	// The shortest two's complement form.
	for i := 7; i >= 0; i-- {
		by := byte(v >> (8 * i))
		if len(c) == 0 && i > 0 {
			next := byte(v >> (8 * (i - 1)))
			if (by == 0x00 && next&0x80 == 0) || (by == 0xff && next&0x80 != 0) {
				continue
			}
		}
		c = append(c, by)
	}
	return tlv(class, false, tag, c)
}

func berInteger(v int64) []byte    { return berInt(classUniversal, tagInteger, v) }
func berEnumerated(v int64) []byte { return berInt(classUniversal, tagEnumerated, v) }
func berString(s string) []byte {
	return tlv(classUniversal, false, tagOctetString, []byte(s))
}
func berBool(v bool) []byte {
	if v {
		return tlv(classUniversal, false, tagBoolean, []byte{0xff})
	}
	return tlv(classUniversal, false, tagBoolean, []byte{0x00})
}
func berSequence(content ...[]byte) []byte { return tlv(classUniversal, true, tagSequence, content...) }

// --- decoding -------------------------------------------------------------------

// decode reads one element from b, which it must fill exactly.
func decode(b []byte) (*packet, error) {
	p, rest, err := decodeOne(b, 0)
	if err != nil {
		return nil, err
	}
	if len(rest) != 0 {
		return nil, ErrMalformed
	}
	return p, nil
}

// header reads an element's identifier and length: the class, whether it
// is constructed, the tag, the length of the content and the size of the
// header. Only definite lengths of at most 4 bytes and low tag numbers
// are accepted: LDAP uses nothing else.
func header(b []byte) (class byte, constructed bool, tag, length, size int, err error) {
	if len(b) < 2 {
		return 0, false, 0, 0, 0, ErrMalformed
	}
	id := b[0]
	if id&0x1f == 0x1f {
		return 0, false, 0, 0, 0, ErrMalformed
	}
	class, constructed, tag = id&0xc0, id&0x20 != 0, int(id&0x1f)
	l := b[1]
	if l < 0x80 {
		return class, constructed, tag, int(l), 2, nil
	}
	n := int(l & 0x7f)
	// 0x80 is the indefinite length, which LDAP forbids.
	if n == 0 || n > 4 || len(b) < 2+n {
		return 0, false, 0, 0, 0, ErrMalformed
	}
	length = 0
	for _, c := range b[2 : 2+n] {
		length = length<<8 | int(c)
	}
	if length < 0 || length > MaxMessageSize {
		return 0, false, 0, 0, 0, ErrMalformed
	}
	return class, constructed, tag, length, 2 + n, nil
}

func decodeOne(b []byte, depth int) (*packet, []byte, error) {
	if depth > maxDepth {
		return nil, nil, ErrMalformed
	}
	class, constructed, tag, length, size, err := header(b)
	if err != nil {
		return nil, nil, err
	}
	if length > len(b)-size {
		return nil, nil, ErrMalformed
	}
	content, rest := b[size:size+length], b[size+length:]
	p := &packet{class: class, constructed: constructed, tag: tag}
	if !constructed {
		p.value = content
		return p, rest, nil
	}
	for len(content) > 0 {
		c, r, err := decodeOne(content, depth+1)
		if err != nil {
			return nil, nil, err
		}
		p.children = append(p.children, c)
		content = r
	}
	return p, rest, nil
}

// readMessage reads one whole element from r, at most max bytes.
func readMessage(r *bufio.Reader, max int) ([]byte, error) {
	head := make([]byte, 2, 6)
	if _, err := io.ReadFull(r, head); err != nil {
		return nil, err
	}
	if head[1]&0x80 != 0 {
		n := int(head[1] & 0x7f)
		if n == 0 || n > 4 {
			return nil, ErrMalformed
		}
		more := make([]byte, n)
		if _, err := io.ReadFull(r, more); err != nil {
			return nil, err
		}
		head = append(head, more...)
	}
	_, _, _, length, size, err := header(head)
	if err != nil {
		return nil, err
	}
	if size+length > max {
		return nil, fmt.Errorf("ldap: message of %d bytes, more than the %d allowed", size+length, max)
	}
	msg := make([]byte, size+length)
	copy(msg, head)
	if _, err := io.ReadFull(r, msg[size:]); err != nil {
		return nil, err
	}
	return msg, nil
}

// integer reads an INTEGER or ENUMERATED of at most 8 bytes.
func (p *packet) integer() (int64, error) {
	if p == nil || p.constructed || len(p.value) == 0 || len(p.value) > 8 {
		return 0, ErrMalformed
	}
	v := int64(int8(p.value[0]))
	for _, c := range p.value[1:] {
		v = v<<8 | int64(c)
	}
	return v, nil
}

// str reads a primitive element's content as a string.
func (p *packet) str() (string, error) {
	if p == nil || p.constructed {
		return "", ErrMalformed
	}
	return string(p.value), nil
}
