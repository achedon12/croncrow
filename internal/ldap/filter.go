package ldap

import (
	"errors"
	"fmt"
	"strings"
)

// Search filters in their string form (RFC 4515), compiled to BER.

// MaxFilterLength bounds a filter's string form.
const MaxFilterLength = 8192

// maxFilterDepth bounds the nesting of &, | and !.
const maxFilterDepth = 16

// Filter choice tags (RFC 4511, section 4.5.1).
const (
	filterAnd        = 0
	filterOr         = 1
	filterNot        = 2
	filterEquality   = 3
	filterSubstrings = 4
	filterGreater    = 5
	filterLess       = 6
	filterPresent    = 7
	filterApprox     = 8
	filterExtensible = 9
)

// CompileFilter turns a filter's string form into its BER encoding. It
// refuses anything RFC 4515 does not allow: unbalanced parentheses, an
// unescaped "(", ")" or "\" in a value, an escape that is not two hex
// digits, a NUL, trailing text.
func CompileFilter(s string) ([]byte, error) {
	if len(s) > MaxFilterLength {
		return nil, fmt.Errorf("ldap filter: longer than %d bytes", MaxFilterLength)
	}
	p := &filterParser{s: s}
	b, err := p.filter(0)
	if err != nil {
		return nil, fmt.Errorf("ldap filter: %w", err)
	}
	if p.i != len(s) {
		return nil, fmt.Errorf("ldap filter: unexpected %q after the filter", shortText(s[p.i:]))
	}
	return b, nil
}

func shortText(s string) string {
	if len(s) > 20 {
		return s[:20] + "…"
	}
	return s
}

type filterParser struct {
	s string
	i int
}

func (p *filterParser) peek() byte {
	if p.i < len(p.s) {
		return p.s[p.i]
	}
	return 0
}

func (p *filterParser) expect(c byte) error {
	if p.i >= len(p.s) || p.s[p.i] != c {
		if p.i >= len(p.s) {
			return fmt.Errorf("expected %q at the end", c)
		}
		return fmt.Errorf("expected %q at %d", c, p.i)
	}
	p.i++
	return nil
}

// filter = "(" filtercomp ")"
func (p *filterParser) filter(depth int) ([]byte, error) {
	if depth > maxFilterDepth {
		return nil, errors.New("nested too deep")
	}
	if err := p.expect('('); err != nil {
		return nil, err
	}
	var b []byte
	var err error
	switch p.peek() {
	case '&', '|':
		tag := filterAnd
		if p.peek() == '|' {
			tag = filterOr
		}
		p.i++
		var list [][]byte
		for p.peek() == '(' {
			f, err := p.filter(depth + 1)
			if err != nil {
				return nil, err
			}
			list = append(list, f)
		}
		if len(list) == 0 {
			return nil, fmt.Errorf("empty & or | at %d", p.i)
		}
		b = tlv(classContext, true, tag, list...)
	case '!':
		p.i++
		f, err := p.filter(depth + 1)
		if err != nil {
			return nil, err
		}
		b = tlv(classContext, true, filterNot, f)
	default:
		if b, err = p.item(); err != nil {
			return nil, err
		}
	}
	if err := p.expect(')'); err != nil {
		return nil, err
	}
	return b, nil
}

// item = simple / present / substring / extensible
func (p *filterParser) item() ([]byte, error) {
	start := p.i
	for p.i < len(p.s) && !strings.ContainsRune("=~<>:()", rune(p.s[p.i])) {
		p.i++
	}
	attr := p.s[start:p.i]
	if p.peek() == ':' {
		return p.extensible(attr)
	}
	if !ValidAttribute(attr) {
		return nil, fmt.Errorf("%q is not an attribute description", shortText(attr))
	}
	tag := filterEquality
	switch p.peek() {
	case '~':
		tag = filterApprox
		p.i++
	case '>':
		tag = filterGreater
		p.i++
	case '<':
		tag = filterLess
		p.i++
	}
	if err := p.expect('='); err != nil {
		return nil, err
	}
	raw, err := p.rawValue()
	if err != nil {
		return nil, err
	}
	if tag != filterEquality {
		v, err := unescapeValue(raw)
		if err != nil {
			return nil, err
		}
		return tlv(classContext, true, tag, berString(attr), berString(v)), nil
	}
	if raw == "*" {
		return tlv(classContext, false, filterPresent, []byte(attr)), nil
	}
	if !strings.Contains(raw, "*") {
		v, err := unescapeValue(raw)
		if err != nil {
			return nil, err
		}
		return tlv(classContext, true, filterEquality, berString(attr), berString(v)), nil
	}
	// substring = attr "=" [initial] *(any "*") [final]
	parts := strings.Split(raw, "*")
	var subs [][]byte
	for i, part := range parts {
		if part == "" {
			if i != 0 && i != len(parts)-1 {
				return nil, errors.New("two * in a row in a substring")
			}
			continue
		}
		v, err := unescapeValue(part)
		if err != nil {
			return nil, err
		}
		kind := 1 // any
		switch i {
		case 0:
			kind = 0 // initial
		case len(parts) - 1:
			kind = 2 // final
		}
		subs = append(subs, tlv(classContext, false, kind, []byte(v)))
	}
	return tlv(classContext, true, filterSubstrings, berString(attr), berSequence(subs...)), nil
}

// extensible = ( attr [":dn"] [":" matchingrule] ":=" value )
//
//	/ ( [":dn"] ":" matchingrule ":=" value )
func (p *filterParser) extensible(attr string) ([]byte, error) {
	if attr != "" && !ValidAttribute(attr) {
		return nil, fmt.Errorf("%q is not an attribute description", shortText(attr))
	}
	dn := false
	rule := ""
	for {
		if err := p.expect(':'); err != nil {
			return nil, err
		}
		if p.peek() == '=' {
			p.i++
			break
		}
		start := p.i
		for p.i < len(p.s) && p.s[p.i] != ':' && p.s[p.i] != '=' && p.s[p.i] != '(' && p.s[p.i] != ')' {
			p.i++
		}
		part := p.s[start:p.i]
		switch {
		case strings.EqualFold(part, "dn") && !dn && rule == "":
			dn = true
		case rule == "" && ValidAttribute(part):
			rule = part
		default:
			return nil, fmt.Errorf("%q is not a matching rule", shortText(part))
		}
	}
	if attr == "" && rule == "" {
		return nil, errors.New("an extensible match needs an attribute or a matching rule")
	}
	raw, err := p.rawValue()
	if err != nil {
		return nil, err
	}
	v, err := unescapeValue(raw)
	if err != nil {
		return nil, err
	}
	var content [][]byte
	if rule != "" {
		content = append(content, tlv(classContext, false, 1, []byte(rule)))
	}
	if attr != "" {
		content = append(content, tlv(classContext, false, 2, []byte(attr)))
	}
	content = append(content, tlv(classContext, false, 3, []byte(v)))
	if dn {
		content = append(content, tlv(classContext, false, 4, []byte{0xff}))
	}
	return tlv(classContext, true, filterExtensible, content...), nil
}

// rawValue reads a value up to the closing parenthesis, still escaped.
func (p *filterParser) rawValue() (string, error) {
	start := p.i
	for p.i < len(p.s) && p.s[p.i] != ')' {
		if p.s[p.i] == '(' {
			return "", fmt.Errorf("unescaped ( in a value at %d", p.i)
		}
		p.i++
	}
	return p.s[start:p.i], nil
}

// unescapeValue decodes the \XX escapes of a value; an unescaped "*" is
// refused.
func unescapeValue(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch c {
		case '\\':
			if i+2 >= len(s) {
				return "", errors.New("an escape needs two hex digits")
			}
			h, ok1 := unhex(s[i+1])
			l, ok2 := unhex(s[i+2])
			if !ok1 || !ok2 {
				return "", errors.New("an escape needs two hex digits")
			}
			b.WriteByte(h<<4 | l)
			i += 2
		case 0, '(', ')':
			return "", fmt.Errorf("%q must be escaped in a value", c)
		case '*':
			return "", errors.New("* must be escaped in a value")
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), nil
}

func unhex(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

// ValidAttribute checks an attribute description (RFC 4512): a name
// (letter, then letters, digits, hyphens) or a numeric OID, followed by
// options (";" name).
func ValidAttribute(s string) bool {
	if s == "" || len(s) > 256 {
		return false
	}
	parts := strings.Split(s, ";")
	if !validDescr(parts[0]) && !validOID(parts[0]) {
		return false
	}
	for _, o := range parts[1:] {
		if o == "" {
			return false
		}
		for _, c := range []byte(o) {
			if !isAlnum(c) && c != '-' {
				return false
			}
		}
	}
	return true
}

func validDescr(s string) bool {
	if s == "" || !isAlpha(s[0]) {
		return false
	}
	for _, c := range []byte(s) {
		if !isAlnum(c) && c != '-' {
			return false
		}
	}
	return true
}

func validOID(s string) bool {
	for _, n := range strings.Split(s, ".") {
		if n == "" || (len(n) > 1 && n[0] == '0') {
			return false
		}
		for _, c := range []byte(n) {
			if c < '0' || c > '9' {
				return false
			}
		}
	}
	return true
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }
func isAlnum(c byte) bool { return isAlpha(c) || (c >= '0' && c <= '9') }

// EscapeFilter escapes a value for a filter's string form (RFC 4515): "*",
// "(", ")", "\", NUL, other control characters and every byte outside
// ASCII become \XX. The result holds none of the characters that give a
// filter its structure, so substituting it into a filter cannot change
// what the filter tests, only the value it compares.
func EscapeFilter(v string) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		if c == '*' || c == '(' || c == ')' || c == '\\' || c < 0x20 || c >= 0x7f {
			b.WriteByte('\\')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
			continue
		}
		b.WriteByte(c)
	}
	return b.String()
}

// EscapeDN escapes a value for an attribute value of a distinguished
// name's string form (RFC 4514): the special characters get a backslash,
// a leading space or "#" and a trailing space too, and NUL, control
// characters and bytes outside ASCII become \XX.
func EscapeDN(v string) string {
	const hex = "0123456789abcdef"
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c < 0x20 || c >= 0x7f:
			b.WriteByte('\\')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&0x0f])
		case strings.IndexByte(`"+,;<>\=`, c) >= 0,
			i == 0 && (c == ' ' || c == '#'),
			i == len(v)-1 && c == ' ':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}
