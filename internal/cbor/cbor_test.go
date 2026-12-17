package cbor

import (
	"bytes"
	"encoding/hex"
	"reflect"
	"strings"
	"testing"
)

// Examples from RFC 8949, appendix A.
func TestKnownEncodings(t *testing.T) {
	for want, v := range map[string]any{
		"00":                 0,
		"17":                 23,
		"1818":               24,
		"1903e8":             1000,
		"1a000f4240":         1000000,
		"1b000000e8d4a51000": int64(1000000000000),
		"1bffffffffffffffff": uint64(18446744073709551615),
		"20":                 -1,
		"3903e7":             -1000,
		"f4":                 false,
		"f5":                 true,
		"f6":                 nil,
		"fb3ff199999999999a": 1.1,
		"4401020304":         []byte{1, 2, 3, 4},
		"6449455446":         "IETF",
		"62c3bc":             "ü",
		"80":                 []any{},
		"83010203":           []any{1, 2, 3},
		"8301820203820405":   []any{1, []any{2, 3}, []any{4, 5}},
		"a0":                 map[string]any{},
		"a26161016162820203": map[string]any{"a": 1, "b": []any{2, 3}},
		"826161a161626163":   []any{"a", map[string]any{"b": "c"}},
		"82616161 62":        []string{"a", "b"},
	} {
		got, err := Marshal(v)
		if err != nil || hex.EncodeToString(got) != strings.ReplaceAll(want, " ", "") {
			t.Errorf("Marshal(%v) = %x, %v; want %s", v, got, err, want)
		}
	}
}

func TestRoundTrip(t *testing.T) {
	msg := map[string]any{
		"v": int64(1), "t": "exec", "id": int64(7),
		"p": map[string]any{
			"client": int64(1), "cmd": "/bin/sh", "argv": []any{"-c", "true"}, "stdin": true,
			"data": []byte{0, 255, 10}, "big": uint64(1 << 63), "neg": int64(-42), "none": nil, "ratio": 0.5,
		},
	}
	b, err := Marshal(msg)
	if err != nil {
		t.Fatal(err)
	}
	got, err := Unmarshal(b)
	if err != nil || !reflect.DeepEqual(got, msg) {
		t.Fatalf("round trip:\n got %#v\nwant %#v\n%v", got, msg, err)
	}
	again, _ := Marshal(got)
	if !bytes.Equal(again, b) {
		t.Error("the same value encoded to different bytes")
	}
}

func TestDecodingOtherForms(t *testing.T) {
	for in, want := range map[string]any{
		"5f42010243030405ff":         []byte{1, 2, 3, 4, 5}, // a byte string in chunks
		"7f657374726561646d696e67ff": "streaming",           // a text string in chunks
		"9f018202039f0405ffff":       []any{int64(1), []any{int64(2), int64(3)}, []any{int64(4), int64(5)}},
		"bf6161019f0203ffff":         map[string]any{"a": int64(1)},
		"f93c00":                     1.0,      // half precision
		"fa47c35000":                 100000.0, // single precision
		"c074323031332d30332d32315432303a30343a30305a": "2013-03-21T20:04:00Z", // a tagged value
	} {
		raw, _ := hex.DecodeString(in)
		got, err := Unmarshal(raw)
		if in == "bf6161019f0203ffff" {
			// {"a": 1, <array key>}: a key that is not text is refused.
			if err == nil {
				t.Errorf("a map with a non-text key was accepted: %v", got)
			}
			continue
		}
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("Unmarshal(%s) = %#v, %v; want %#v", in, got, err, want)
		}
	}
}

// Whatever the bytes, decoding ends with a value or an error.
func TestMalformedInput(t *testing.T) {
	for _, in := range []string{
		"", "18", "1903", "62c3", "62ffff", "8301", "a16161", "a1016161", "5f6161ff", "1c", "ff", "0000",
		strings.Repeat("81", 64) + "00", // nested too deeply
		"9b7fffffffffffffff", "5b7fffffffffffffff", "bb7fffffffffffffff",
	} {
		raw, _ := hex.DecodeString(in)
		if v, err := Unmarshal(raw); err == nil {
			t.Errorf("Unmarshal(%s) = %#v, want an error", in, v)
		}
	}
	if _, err := Marshal(struct{}{}); err == nil {
		t.Error("a value of an unknown type was encoded")
	}
}
