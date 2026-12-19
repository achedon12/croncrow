package plist

import (
	"encoding/binary"
	"fmt"
	"math"
	"math/big"
	"time"
	"unicode/utf16"
)

// appleEpoch is the origin of binary plist dates.
var appleEpoch = time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)

type binDecoder struct {
	data       []byte
	offsets    []uint64
	refSize    int
	objects    int
	inProgress map[uint64]bool
}

// decodeBinary reads a "bplist00" file: a header, the objects, a table of
// their offsets and a 32-byte trailer that locates the table and the top
// object.
func decodeBinary(data []byte) (any, error) {
	if len(data) < 8+32 {
		return nil, fmt.Errorf("plist: binary file too short")
	}
	tr := data[len(data)-32:]
	offSize := int(tr[6])
	refSize := int(tr[7])
	numObjects := binary.BigEndian.Uint64(tr[8:16])
	top := binary.BigEndian.Uint64(tr[16:24])
	tableOff := binary.BigEndian.Uint64(tr[24:32])
	if !validIntSize(offSize) || !validIntSize(refSize) {
		return nil, fmt.Errorf("plist: bad binary trailer")
	}
	body := uint64(len(data) - 32)
	if numObjects == 0 || numObjects > MaxObjects || top >= numObjects || tableOff < 8 || tableOff >= body ||
		numObjects*uint64(offSize) > body-tableOff {
		return nil, fmt.Errorf("plist: bad binary trailer")
	}
	d := &binDecoder{data: data[:body], refSize: refSize, inProgress: map[uint64]bool{}}
	d.offsets = make([]uint64, numObjects)
	for i := range d.offsets {
		p := tableOff + uint64(i*offSize)
		off := readUint(data[p : p+uint64(offSize)])
		if off < 8 || off >= tableOff {
			return nil, fmt.Errorf("plist: object offset out of range")
		}
		d.offsets[i] = off
	}
	return d.object(top, 0)
}

func validIntSize(n int) bool { return n == 1 || n == 2 || n == 4 || n == 8 }

func readUint(b []byte) uint64 {
	var n uint64
	for _, c := range b {
		n = n<<8 | uint64(c)
	}
	return n
}

// bytesAt returns n bytes at off, or an error when they run past the
// objects.
func (d *binDecoder) bytesAt(off, n uint64) ([]byte, error) {
	if off > uint64(len(d.data)) || n > uint64(len(d.data))-off {
		return nil, fmt.Errorf("plist: object runs past the end of the file")
	}
	return d.data[off : off+n], nil
}

// count reads the length of an object: the marker's low nibble, or an
// integer object that follows it when the nibble is 0xF. It returns the
// length and the offset of the content.
func (d *binDecoder) count(off uint64, nibble byte) (uint64, uint64, error) {
	if nibble != 0x0f {
		return uint64(nibble), off + 1, nil
	}
	m, err := d.bytesAt(off+1, 1)
	if err != nil {
		return 0, 0, err
	}
	if m[0]>>4 != 0x1 || m[0]&0x0f > 3 {
		return 0, 0, fmt.Errorf("plist: bad length")
	}
	size := uint64(1) << (m[0] & 0x0f)
	b, err := d.bytesAt(off+2, size)
	if err != nil {
		return 0, 0, err
	}
	n := readUint(b)
	if n > MaxSize {
		return 0, 0, ErrTooLarge
	}
	return n, off + 2 + size, nil
}

func (d *binDecoder) ref(b []byte) uint64 { return readUint(b) }

func (d *binDecoder) object(idx uint64, depth int) (any, error) {
	if idx >= uint64(len(d.offsets)) {
		return nil, fmt.Errorf("plist: object reference out of range")
	}
	d.objects++
	if d.objects > MaxObjects {
		return nil, ErrTooLarge
	}
	if depth > MaxDepth {
		return nil, fmt.Errorf("plist: nested too deep")
	}
	off := d.offsets[idx]
	m, err := d.bytesAt(off, 1)
	if err != nil {
		return nil, err
	}
	kind, nibble := m[0]>>4, m[0]&0x0f
	switch kind {
	case 0x0:
		switch nibble {
		case 0x8:
			return false, nil
		case 0x9:
			return true, nil
		case 0x0:
			return nil, nil
		}
		return nil, fmt.Errorf("plist: unknown marker 0x%02x", m[0])
	case 0x1:
		if nibble > 4 {
			return nil, fmt.Errorf("plist: bad integer size")
		}
		size := uint64(1) << nibble
		b, err := d.bytesAt(off+1, size)
		if err != nil {
			return nil, err
		}
		switch size {
		case 8:
			return int64(binary.BigEndian.Uint64(b)), nil
		case 16:
			// 128-bit integers hold unsigned 64-bit values above the
			// int64 range (or negative ones).
			n := new(big.Int).SetBytes(b)
			if b[0]&0x80 != 0 {
				n.Sub(n, new(big.Int).Lsh(big.NewInt(1), 128))
			}
			if n.IsInt64() {
				return n.Int64(), nil
			}
			if n.IsUint64() {
				return n.Uint64(), nil
			}
			return nil, fmt.Errorf("plist: integer out of range")
		}
		// 1, 2 and 4-byte integers are unsigned.
		return int64(readUint(b)), nil
	case 0x2:
		switch nibble {
		case 2:
			b, err := d.bytesAt(off+1, 4)
			if err != nil {
				return nil, err
			}
			return float64(math.Float32frombits(binary.BigEndian.Uint32(b))), nil
		case 3:
			b, err := d.bytesAt(off+1, 8)
			if err != nil {
				return nil, err
			}
			return math.Float64frombits(binary.BigEndian.Uint64(b)), nil
		}
		return nil, fmt.Errorf("plist: bad real size")
	case 0x3:
		if nibble != 3 {
			return nil, fmt.Errorf("plist: bad date")
		}
		b, err := d.bytesAt(off+1, 8)
		if err != nil {
			return nil, err
		}
		secs := math.Float64frombits(binary.BigEndian.Uint64(b))
		if math.IsNaN(secs) || math.Abs(secs) > 1e11 {
			return nil, fmt.Errorf("plist: bad date")
		}
		return appleEpoch.Add(time.Duration(secs * float64(time.Second))), nil
	case 0x4:
		n, start, err := d.count(off, nibble)
		if err != nil {
			return nil, err
		}
		b, err := d.bytesAt(start, n)
		if err != nil {
			return nil, err
		}
		return append([]byte(nil), b...), nil
	case 0x5:
		n, start, err := d.count(off, nibble)
		if err != nil {
			return nil, err
		}
		b, err := d.bytesAt(start, n)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	case 0x6:
		n, start, err := d.count(off, nibble)
		if err != nil {
			return nil, err
		}
		b, err := d.bytesAt(start, 2*n)
		if err != nil {
			return nil, err
		}
		u := make([]uint16, n)
		for i := range u {
			u[i] = binary.BigEndian.Uint16(b[2*i:])
		}
		return string(utf16.Decode(u)), nil
	case 0x8:
		b, err := d.bytesAt(off+1, uint64(nibble)+1)
		if err != nil {
			return nil, err
		}
		return readUint(b), nil
	case 0xa, 0xd:
		return d.collection(idx, off, kind, nibble, depth)
	}
	return nil, fmt.Errorf("plist: unknown marker 0x%02x", m[0])
}

// collection reads an array (0xA) or a dictionary (0xD). An object met
// again while it is being read is a cycle: refused.
func (d *binDecoder) collection(idx, off uint64, kind, nibble byte, depth int) (any, error) {
	if d.inProgress[idx] {
		return nil, fmt.Errorf("plist: object refers to itself")
	}
	d.inProgress[idx] = true
	defer delete(d.inProgress, idx)
	n, start, err := d.count(off, nibble)
	if err != nil {
		return nil, err
	}
	rs := uint64(d.refSize)
	refsLen := n * rs
	if kind == 0xd {
		refsLen *= 2
	}
	refs, err := d.bytesAt(start, refsLen)
	if err != nil {
		return nil, err
	}
	if kind == 0xa {
		out := make([]any, 0, n)
		for i := uint64(0); i < n; i++ {
			v, err := d.object(d.ref(refs[i*rs:(i+1)*rs]), depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
		return out, nil
	}
	m := make(map[string]any, n)
	for i := uint64(0); i < n; i++ {
		k, err := d.object(d.ref(refs[i*rs:(i+1)*rs]), depth+1)
		if err != nil {
			return nil, err
		}
		key, ok := k.(string)
		if !ok {
			return nil, fmt.Errorf("plist: dictionary key is not a string")
		}
		v, err := d.object(d.ref(refs[(n+i)*rs:(n+i+1)*rs]), depth+1)
		if err != nil {
			return nil, err
		}
		m[key] = v
	}
	return m, nil
}
