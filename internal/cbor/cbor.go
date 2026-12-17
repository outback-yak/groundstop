// Package cbor reads and writes the part of CBOR (RFC 8949) that
// gondolind's controller protocol uses: maps with text keys, arrays, text
// and byte strings, integers, floats, booleans and null.
//
// Values are plain Go values, so a message is built and taken apart without
// a type per message:
//
//	map[string]any, []any, string, []byte, int64, uint64, float64, bool, nil
//
// Marshal also accepts int, uint32 and friends, and []string. Unmarshal
// returns integers as int64 when they fit and as uint64 otherwise.
//
// The package exists because Groundstop keeps to the standard library, and
// the protocol needs no more than this.
package cbor

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sort"
	"unicode/utf8"
)

const (
	majorUint  = 0
	majorNeg   = 1
	majorBytes = 2
	majorText  = 3
	majorArray = 4
	majorMap   = 5
	majorTag   = 6
	majorOther = 7
)

// Marshal encodes a value.
func Marshal(v any) ([]byte, error) {
	return appendValue(nil, v)
}

func appendHead(b []byte, major byte, n uint64) []byte {
	m := major << 5
	switch {
	case n < 24:
		return append(b, m|byte(n))
	case n <= math.MaxUint8:
		return append(b, m|24, byte(n))
	case n <= math.MaxUint16:
		return binary.BigEndian.AppendUint16(append(b, m|25), uint16(n))
	case n <= math.MaxUint32:
		return binary.BigEndian.AppendUint32(append(b, m|26), uint32(n))
	default:
		return binary.BigEndian.AppendUint64(append(b, m|27), n)
	}
}

func appendInt(b []byte, n int64) []byte {
	if n >= 0 {
		return appendHead(b, majorUint, uint64(n))
	}
	return appendHead(b, majorNeg, uint64(-(n + 1)))
}

func appendValue(b []byte, v any) ([]byte, error) {
	switch v := v.(type) {
	case nil:
		return append(b, majorOther<<5|22), nil
	case bool:
		if v {
			return append(b, majorOther<<5|21), nil
		}
		return append(b, majorOther<<5|20), nil
	case string:
		return append(appendHead(b, majorText, uint64(len(v))), v...), nil
	case []byte:
		return append(appendHead(b, majorBytes, uint64(len(v))), v...), nil
	case int:
		return appendInt(b, int64(v)), nil
	case int32:
		return appendInt(b, int64(v)), nil
	case int64:
		return appendInt(b, v), nil
	case uint:
		return appendHead(b, majorUint, uint64(v)), nil
	case uint16:
		return appendHead(b, majorUint, uint64(v)), nil
	case uint32:
		return appendHead(b, majorUint, uint64(v)), nil
	case uint64:
		return appendHead(b, majorUint, v), nil
	case float64:
		return binary.BigEndian.AppendUint64(append(b, majorOther<<5|27), math.Float64bits(v)), nil
	case []string:
		b = appendHead(b, majorArray, uint64(len(v)))
		for _, s := range v {
			b = append(appendHead(b, majorText, uint64(len(s))), s...)
		}
		return b, nil
	case []any:
		b = appendHead(b, majorArray, uint64(len(v)))
		for _, item := range v {
			var err error
			if b, err = appendValue(b, item); err != nil {
				return nil, err
			}
		}
		return b, nil
	case map[string]any:
		// Keys in a fixed order, so the same message is always the same bytes.
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		b = appendHead(b, majorMap, uint64(len(v)))
		for _, k := range keys {
			b = append(appendHead(b, majorText, uint64(len(k))), k...)
			var err error
			if b, err = appendValue(b, v[k]); err != nil {
				return nil, err
			}
		}
		return b, nil
	default:
		return nil, fmt.Errorf("cbor: cannot encode a %T", v)
	}
}

// maxDepth bounds how deeply values may nest. The protocol's messages are a
// few levels deep.
const maxDepth = 32

// ErrTrailing means bytes followed the one value Unmarshal read.
var ErrTrailing = errors.New("cbor: bytes after the value")

// Unmarshal decodes exactly one value.
func Unmarshal(data []byte) (any, error) {
	d := decoder{data: data}
	v, err := d.value(0)
	if err != nil {
		return nil, err
	}
	if d.pos != len(d.data) {
		return nil, ErrTrailing
	}
	return v, nil
}

type decoder struct {
	data []byte
	pos  int
}

var errShort = errors.New("cbor: the value ends early")

func (d *decoder) take(n uint64) ([]byte, error) {
	if n > uint64(len(d.data)-d.pos) {
		return nil, errShort
	}
	out := d.data[d.pos : d.pos+int(n)]
	d.pos += int(n)
	return out, nil
}

// head reads an initial byte and its argument. indefinite reports the
// "length follows until a break" form.
func (d *decoder) head() (major, info byte, n uint64, indefinite bool, err error) {
	first, err := d.take(1)
	if err != nil {
		return 0, 0, 0, false, err
	}
	major, info = first[0]>>5, first[0]&0x1f
	switch {
	case info < 24:
		return major, info, uint64(info), false, nil
	case info <= 27:
		arg, err := d.take(1 << (info - 24))
		if err != nil {
			return 0, 0, 0, false, err
		}
		for _, c := range arg {
			n = n<<8 | uint64(c)
		}
		return major, info, n, false, nil
	case info == 31:
		return major, info, 0, true, nil
	}
	return 0, 0, 0, false, errors.New("cbor: reserved length form")
}

func (d *decoder) value(depth int) (any, error) {
	if depth > maxDepth {
		return nil, errors.New("cbor: nested too deeply")
	}
	major, info, n, indefinite, err := d.head()
	if err != nil {
		return nil, err
	}
	switch major {
	case majorUint:
		if indefinite {
			break
		}
		if n <= math.MaxInt64 {
			return int64(n), nil
		}
		return n, nil
	case majorNeg:
		if indefinite || n > math.MaxInt64 {
			break
		}
		return -1 - int64(n), nil
	case majorBytes, majorText:
		var raw []byte
		if indefinite {
			// Chunks of the same kind until a break.
			for {
				if d.pos < len(d.data) && d.data[d.pos] == 0xff {
					d.pos++
					break
				}
				m, _, size, nested, err := d.head()
				if err != nil {
					return nil, err
				}
				if m != major || nested {
					return nil, errors.New("cbor: malformed chunked string")
				}
				chunk, err := d.take(size)
				if err != nil {
					return nil, err
				}
				raw = append(raw, chunk...)
			}
		} else if raw, err = d.take(n); err != nil {
			return nil, err
		}
		if major == majorBytes {
			return append([]byte(nil), raw...), nil
		}
		if !utf8.Valid(raw) {
			return nil, errors.New("cbor: text is not UTF-8")
		}
		return string(raw), nil
	case majorArray:
		var out []any
		for i := uint64(0); indefinite || i < n; i++ {
			if indefinite && d.pos < len(d.data) && d.data[d.pos] == 0xff {
				d.pos++
				break
			}
			if d.pos >= len(d.data) {
				return nil, errShort
			}
			item, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			out = append(out, item)
		}
		if out == nil {
			out = []any{}
		}
		return out, nil
	case majorMap:
		out := map[string]any{}
		for i := uint64(0); indefinite || i < n; i++ {
			if indefinite && d.pos < len(d.data) && d.data[d.pos] == 0xff {
				d.pos++
				break
			}
			if d.pos >= len(d.data) {
				return nil, errShort
			}
			key, err := d.value(depth + 1)
			if err != nil {
				return nil, err
			}
			name, ok := key.(string)
			if !ok {
				return nil, errors.New("cbor: a map key that is not text")
			}
			if out[name], err = d.value(depth + 1); err != nil {
				return nil, err
			}
		}
		return out, nil
	case majorTag:
		// A tag only says how to read what follows; the protocol uses none
		// that change the value.
		if indefinite {
			break
		}
		return d.value(depth + 1)
	case majorOther:
		switch info {
		case 20:
			return false, nil
		case 21:
			return true, nil
		case 22, 23:
			return nil, nil
		case 25:
			return float64(halfToFloat(uint16(n))), nil
		case 26:
			return float64(math.Float32frombits(uint32(n))), nil
		case 27:
			return math.Float64frombits(n), nil
		}
	}
	return nil, fmt.Errorf("cbor: unsupported value (major %d, info %d)", major, info)
}

// halfToFloat widens an IEEE 754 half-precision number.
func halfToFloat(h uint16) float32 {
	sign := uint32(h>>15) << 31
	exp := uint32(h>>10) & 0x1f
	frac := uint32(h) & 0x3ff
	switch exp {
	case 0:
		return math.Float32frombits(sign) + float32(frac)*float32(math.Pow(2, -24))*float32(1-2*int(h>>15))
	case 0x1f:
		return math.Float32frombits(sign | 0x7f800000 | frac<<13)
	}
	return math.Float32frombits(sign | (exp+112)<<23 | frac<<13)
}
