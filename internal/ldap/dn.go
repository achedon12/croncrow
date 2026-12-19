package ldap

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// NormalizeDN puts a distinguished name in a form to compare it with
// another: attribute types and values lowercase, spaces around "," "="
// and "+" gone, escapes decoded then written the one way EscapeDN does.
// Names that differ only by case or spacing compare equal, which is how
// directories compare group names in practice (cn, ou and dc match
// without case). A name that does not parse is only trimmed and
// lowercased.
func NormalizeDN(dn string) string {
	rdns, ok := splitUnescaped(strings.TrimSpace(dn), ',')
	if !ok {
		return strings.ToLower(strings.TrimSpace(dn))
	}
	out := make([]string, 0, len(rdns))
	for _, rdn := range rdns {
		avas, ok := splitUnescaped(rdn, '+')
		if !ok {
			return strings.ToLower(strings.TrimSpace(dn))
		}
		parts := make([]string, 0, len(avas))
		for _, ava := range avas {
			typ, val, found := strings.Cut(ava, "=")
			if !found {
				return strings.ToLower(strings.TrimSpace(dn))
			}
			v, ok := unescapeDN(strings.TrimSpace(val))
			if !ok {
				return strings.ToLower(strings.TrimSpace(dn))
			}
			parts = append(parts, strings.ToLower(strings.TrimSpace(typ))+"="+EscapeDN(strings.ToLower(v)))
		}
		out = append(out, strings.Join(parts, "+"))
	}
	return strings.Join(out, ",")
}

// splitUnescaped splits s on sep where it is not escaped by a backslash.
func splitUnescaped(s string, sep byte) ([]string, bool) {
	if s == "" {
		return nil, false
	}
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case sep:
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:]), true
}

// unescapeDN decodes the escapes of a DN's attribute value: \XX and a
// backslash before a special character. A trailing escaped space is kept.
func unescapeDN(s string) (string, bool) {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(s) {
			return "", false
		}
		if h, ok := unhex(s[i+1]); ok && i+2 < len(s) {
			if l, ok := unhex(s[i+2]); ok {
				b.WriteByte(h<<4 | l)
				i += 2
				continue
			}
		}
		b.WriteByte(s[i+1])
		i++
	}
	return b.String(), true
}

// FormatID turns the value of the attribute that identifies an entry into
// text: Active Directory's objectGUID (16 bytes, little-endian fields) in
// its usual form, readable text as is, anything else in hex.
func FormatID(attr string, v []byte) string {
	if strings.EqualFold(attr, "objectGUID") && len(v) == 16 {
		return fmt.Sprintf("%02x%02x%02x%02x-%02x%02x-%02x%02x-%x-%x",
			v[3], v[2], v[1], v[0], v[5], v[4], v[7], v[6], v[8:10], v[10:])
	}
	if utf8.Valid(v) && strings.IndexFunc(string(v), func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return string(v)
	}
	return hex.EncodeToString(v)
}
