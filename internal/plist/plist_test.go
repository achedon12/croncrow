package plist

import (
	"bytes"
	"encoding/binary"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func load(t *testing.T, name string) any {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	v, err := Decode(data)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return v
}

// Both fixtures hold the same values, written by Python's plistlib (the
// binary one in the format macOS's plutil writes).
func TestDecodeXMLAndBinary(t *testing.T) {
	want := map[string]any{
		"Label":    "com.example.types",
		"String":   "héllo 🌍 wörld",
		"Int":      int64(42),
		"Negative": int64(-7),
		"Big":      uint64(1<<63 + 5),
		"Real":     1.5,
		"True":     true,
		"False":    false,
		"Date":     time.Date(2026, 12, 19, 10, 30, 0, 0, time.UTC),
		"Data":     []byte("\x00\x01binary"),
		"Array":    []any{"a", int64(1), map[string]any{"Nested": []any{"deep"}}},
		"Empty":    map[string]any{},
		"Long":     strings.Repeat("x", 300),
		"Short":    int64(200),
		"Medium":   int64(70000),
	}
	for _, name := range []string{"types.xml.plist", "types.binary.plist"} {
		got := load(t, name)
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %#v\nwant %#v", name, got, want)
		}
	}
}

func TestAccessors(t *testing.T) {
	m, ok := Dict(load(t, "types.binary.plist"))
	if !ok {
		t.Fatal("not a dictionary")
	}
	if String(m, "Label") != "com.example.types" || String(m, "Int") != "" {
		t.Error("String")
	}
	if !Bool(m, "True") || Bool(m, "False") || Bool(m, "Label") {
		t.Error("Bool")
	}
	if n, ok := Int(m, "Int"); !ok || n != 42 {
		t.Error("Int")
	}
	if _, ok := Int(m, "Big"); ok {
		t.Error("Int accepted a value above the int64 range")
	}
	if _, ok := Strings(m, "Array"); ok {
		t.Error("Strings accepted a mixed array")
	}
}

func TestDecodeRejects(t *testing.T) {
	bad := map[string]string{
		"not a plist":   "hello",
		"empty":         "",
		"text in dict":  `<plist><dict>oops<key>a</key><string>b</string></dict></plist>`,
		"key outside":   `<plist><key>a</key></plist>`,
		"value no key":  `<plist><dict><string>b</string></dict></plist>`,
		"bad integer":   `<plist><integer>12x</integer></plist>`,
		"bad date":      `<plist><date>yesterday</date></plist>`,
		"unknown":       `<plist><thing/></plist>`,
		"unclosed":      `<plist><dict><key>a</key>`,
		"entity":        `<!DOCTYPE plist [<!ENTITY x "boom">]><plist><string>&x;</string></plist>`,
		"short binary":  "bplist00",
		"bad trailer":   "bplist00" + strings.Repeat("\x00", 40),
		"too deep":      strings.Repeat("<array>", MaxDepth+2) + strings.Repeat("</array>", MaxDepth+2),
		"element in it": `<plist><string>a<b/></string></plist>`,
	}
	for name, s := range bad {
		if _, err := Decode([]byte(s)); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	if _, err := Decode(make([]byte, MaxSize+1)); err != ErrTooLarge {
		t.Errorf("too large: %v", err)
	}
}

// binaryPlist builds a binary plist from raw objects (each one encoded,
// with 1-byte references) with object 0 at the top.
func binaryPlist(objects ...[]byte) []byte {
	var b bytes.Buffer
	b.WriteString("bplist00")
	offsets := make([]int, len(objects))
	for i, o := range objects {
		offsets[i] = b.Len()
		b.Write(o)
	}
	table := b.Len()
	for _, o := range offsets {
		b.WriteByte(byte(o))
	}
	trailer := make([]byte, 32)
	trailer[6], trailer[7] = 1, 1
	binary.BigEndian.PutUint64(trailer[8:], uint64(len(objects)))
	binary.BigEndian.PutUint64(trailer[24:], uint64(table))
	b.Write(trailer)
	return b.Bytes()
}

func TestBinaryRejectsCyclesAndBadReferences(t *testing.T) {
	cases := map[string][]byte{
		// An array that holds itself.
		"cycle": binaryPlist([]byte{0xa1, 0}),
		// A dictionary whose value is the dictionary.
		"dict cycle": binaryPlist([]byte{0xd1, 1, 0}, []byte{0x51, 'k'}),
		// A reference past the object table.
		"bad ref": binaryPlist([]byte{0xa1, 7}),
		// A string longer than the file.
		"long string": binaryPlist([]byte{0x5f, 0x10, 200, 'a'}),
		// A dictionary key that is not a string.
		"int key": binaryPlist([]byte{0xd1, 1, 1}, []byte{0x10, 3}),
		// An unknown marker.
		"marker": binaryPlist([]byte{0x70}),
	}
	for name, data := range cases {
		if _, err := Decode(data); err == nil {
			t.Errorf("%s: decoded", name)
		}
	}
	// Shared (not cyclic) references are fine.
	v, err := Decode(binaryPlist([]byte{0xa2, 1, 1}, []byte{0x51, 'x'}))
	if err != nil || !reflect.DeepEqual(v, []any{"x", "x"}) {
		t.Errorf("shared references: %v %v", v, err)
	}
}

// A small file whose references fan out exponentially stops at the
// object limit instead of using unbounded time and memory.
func TestBinaryBoundsFanOut(t *testing.T) {
	var objs [][]byte
	const levels = 30
	for i := 0; i < levels; i++ {
		next := byte(i + 1)
		objs = append(objs, []byte{0xa4, next, next, next, next})
	}
	objs = append(objs, []byte{0x09})
	if _, err := Decode(binaryPlist(objs...)); err == nil {
		t.Fatal("decoded an exponential fan-out")
	}
}

func FuzzDecode(f *testing.F) {
	for _, name := range []string{"types.xml.plist", "types.binary.plist"} {
		if data, err := os.ReadFile("testdata/" + name); err == nil {
			f.Add(data)
		}
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = Decode(data)
	})
}
