// Package plist decodes Apple property lists, in their XML and binary
// ("bplist00") forms, into plain Go values: map[string]any for a
// dictionary, []any for an array, string, int64 (or uint64 above the
// int64 range), float64, bool, []byte and time.Time. Only what launchd
// job definitions use is needed, but every object type is read so that
// any valid file decodes.
//
// The input is untrusted (a user's own LaunchAgents): sizes, object counts
// and nesting are bounded, and a binary plist whose objects refer to
// themselves is refused.
package plist

import (
	"bytes"
	"errors"
)

// Limits of what is decoded.
const (
	// MaxSize is the largest file accepted.
	MaxSize = 1 << 20
	// MaxDepth bounds the nesting of arrays and dictionaries.
	MaxDepth = 32
	// MaxObjects bounds the values decoded from one file.
	MaxObjects = 100000
)

// Errors.
var (
	ErrTooLarge = errors.New("plist: too large")
	ErrFormat   = errors.New("plist: not a property list")
)

// Decode reads a property list in XML or binary form.
func Decode(data []byte) (any, error) {
	if len(data) > MaxSize {
		return nil, ErrTooLarge
	}
	if bytes.HasPrefix(data, []byte("bplist00")) {
		return decodeBinary(data)
	}
	trimmed := bytes.TrimLeft(data, "\xef\xbb\xbf \t\r\n")
	if bytes.HasPrefix(trimmed, []byte("<")) {
		return decodeXML(trimmed)
	}
	return nil, ErrFormat
}

// Dict returns v as a dictionary.
func Dict(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

// String returns m[key] when it is a string.
func String(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

// Bool returns m[key] when it is a boolean, false otherwise.
func Bool(m map[string]any, key string) bool {
	b, _ := m[key].(bool)
	return b
}

// Int returns m[key] when it is an integer that fits an int64.
func Int(m map[string]any, key string) (int64, bool) {
	switch n := m[key].(type) {
	case int64:
		return n, true
	case uint64:
		if n <= 1<<63-1 {
			return int64(n), true
		}
	}
	return 0, false
}

// Strings returns m[key] when it is an array of strings.
func Strings(m map[string]any, key string) ([]string, bool) {
	arr, ok := m[key].([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(arr))
	for _, v := range arr {
		s, ok := v.(string)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}
