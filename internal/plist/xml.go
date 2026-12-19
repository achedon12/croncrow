package plist

import (
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

type xmlDecoder struct {
	d       *xml.Decoder
	objects int
}

func decodeXML(data []byte) (any, error) {
	d := xml.NewDecoder(bytes.NewReader(data))
	d.Strict = true
	// No entity other than the five predefined ones, and no external
	// definition is ever fetched (encoding/xml never does).
	d.Entity = nil
	x := &xmlDecoder{d: d}
	start, err := x.nextStart()
	if err != nil {
		return nil, err
	}
	if start.Name.Local == "plist" {
		start, err = x.nextStart()
		if err != nil {
			return nil, err
		}
	}
	return x.value(start, 0)
}

// nextStart returns the next start element, skipping the prolog,
// comments and whitespace. Any other text is an error.
func (x *xmlDecoder) nextStart() (xml.StartElement, error) {
	for {
		tok, err := x.d.Token()
		if err != nil {
			if err == io.EOF {
				return xml.StartElement{}, ErrFormat
			}
			return xml.StartElement{}, fmt.Errorf("plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return t, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return xml.StartElement{}, ErrFormat
			}
		case xml.EndElement:
			return xml.StartElement{}, ErrFormat
		}
	}
}

// text reads the character data of a simple element up to its end.
func (x *xmlDecoder) text() (string, error) {
	var sb strings.Builder
	for {
		tok, err := x.d.Token()
		if err != nil {
			return "", fmt.Errorf("plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.CharData:
			if sb.Len()+len(t) > MaxSize {
				return "", ErrTooLarge
			}
			sb.Write(t)
		case xml.EndElement:
			return sb.String(), nil
		case xml.StartElement:
			return "", fmt.Errorf("plist: unexpected <%s> in a value", t.Name.Local)
		}
	}
}

// end consumes the end of an empty element (<true/>).
func (x *xmlDecoder) end() error {
	s, err := x.text()
	if err == nil && strings.TrimSpace(s) != "" {
		err = ErrFormat
	}
	return err
}

func (x *xmlDecoder) value(start xml.StartElement, depth int) (any, error) {
	x.objects++
	if x.objects > MaxObjects {
		return nil, ErrTooLarge
	}
	if depth > MaxDepth {
		return nil, fmt.Errorf("plist: nested too deep")
	}
	switch start.Name.Local {
	case "dict":
		return x.dict(depth)
	case "array":
		return x.array(depth)
	case "string":
		return x.text()
	case "key":
		return nil, fmt.Errorf("plist: <key> outside a dictionary")
	case "integer":
		s, err := x.text()
		if err != nil {
			return nil, err
		}
		return parseInt(strings.TrimSpace(s))
	case "real":
		s, err := x.text()
		if err != nil {
			return nil, err
		}
		f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			return nil, fmt.Errorf("plist: bad real %q", s)
		}
		return f, nil
	case "true", "false":
		if err := x.end(); err != nil {
			return nil, err
		}
		return start.Name.Local == "true", nil
	case "date":
		s, err := x.text()
		if err != nil {
			return nil, err
		}
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(s))
		if err != nil {
			return nil, fmt.Errorf("plist: bad date %q", s)
		}
		return t.UTC(), nil
	case "data":
		s, err := x.text()
		if err != nil {
			return nil, err
		}
		b, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(s), ""))
		if err != nil {
			return nil, fmt.Errorf("plist: bad data")
		}
		return b, nil
	}
	return nil, fmt.Errorf("plist: unknown element <%s>", start.Name.Local)
}

func parseInt(s string) (any, error) {
	if n, err := strconv.ParseInt(s, 0, 64); err == nil {
		return n, nil
	}
	if n, err := strconv.ParseUint(s, 0, 64); err == nil {
		return n, nil
	}
	return nil, fmt.Errorf("plist: bad integer %q", s)
}

func (x *xmlDecoder) dict(depth int) (any, error) {
	m := map[string]any{}
	for {
		tok, err := x.d.Token()
		if err != nil {
			return nil, fmt.Errorf("plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return m, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return nil, ErrFormat
			}
		case xml.StartElement:
			if t.Name.Local != "key" {
				return nil, fmt.Errorf("plist: <%s> where a <key> was expected", t.Name.Local)
			}
			key, err := x.text()
			if err != nil {
				return nil, err
			}
			vs, err := x.nextStart()
			if err != nil {
				return nil, err
			}
			v, err := x.value(vs, depth+1)
			if err != nil {
				return nil, err
			}
			m[key] = v
		}
	}
}

func (x *xmlDecoder) array(depth int) (any, error) {
	out := []any{}
	for {
		tok, err := x.d.Token()
		if err != nil {
			return nil, fmt.Errorf("plist: %w", err)
		}
		switch t := tok.(type) {
		case xml.EndElement:
			return out, nil
		case xml.CharData:
			if len(bytes.TrimSpace(t)) != 0 {
				return nil, ErrFormat
			}
		case xml.StartElement:
			v, err := x.value(t, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	}
}
