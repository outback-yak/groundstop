package gguf

import (
	"bytes"
	"encoding/binary"
	"errors"
	"strings"
	"testing"
)

// builder writes a GGUF header in memory.
type builder struct {
	bytes.Buffer
	n uint64
}

func (b *builder) u32(v uint32) { binary.Write(&b.Buffer, binary.LittleEndian, v) }
func (b *builder) u64(v uint64) { binary.Write(&b.Buffer, binary.LittleEndian, v) }
func (b *builder) s(v string)   { b.u64(uint64(len(v))); b.WriteString(v) }

func (b *builder) kvString(k, v string) { b.s(k); b.u32(tString); b.s(v); b.n++ }
func (b *builder) kvU32(k string, v uint32) {
	b.s(k)
	b.u32(tU32)
	b.u32(v)
	b.n++
}
func (b *builder) kvI32Array(k string, vs []int32) {
	b.s(k)
	b.u32(tArray)
	b.u32(tI32)
	b.u64(uint64(len(vs)))
	for _, v := range vs {
		binary.Write(&b.Buffer, binary.LittleEndian, v)
	}
	b.n++
}
func (b *builder) kvStringArray(k string, n int) {
	b.s(k)
	b.u32(tArray)
	b.u32(tString)
	b.u64(uint64(n))
	for i := 0; i < n; i++ {
		b.s("tok")
	}
	b.n++
}

func file(kv func(b *builder)) []byte {
	var body builder
	kv(&body)
	var out builder
	out.WriteString("GGUF")
	out.u32(3)
	out.u64(201)
	out.u64(body.n)
	out.Write(body.Bytes())
	return out.Bytes()
}

func TestNanbeigeShape(t *testing.T) {
	data := file(func(b *builder) {
		b.kvString("general.architecture", "nanbeige")
		b.kvString("general.name", "Nanbeige4.3 3B")
		b.kvU32("nanbeige.block_count", 22)
		b.kvU32("nanbeige.context_length", 524288)
		b.kvU32("nanbeige.embedding_length", 3072)
		b.kvU32("nanbeige.attention.head_count", 48)
		b.kvU32("nanbeige.attention.head_count_kv", 8)
		b.kvU32("nanbeige.attention.key_length", 128)
		b.kvU32("nanbeige.attention.value_length", 128)
		b.kvU32("nanbeige.num_loops", 2)
		b.kvStringArray("tokenizer.ggml.tokens", 166144)
		b.kvString("tokenizer.chat_template", "{% if enable_thinking %}<think>{% endif %}{% if preserve_thinking %}{% endif %}{{ tools }}")
	})
	m, err := Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if got := m.KV["tokenizer.ggml.tokens"]; got != (ArrayLen{Type: tString, Len: 166144}) {
		t.Fatalf("vocabulary kept as %v", got)
	}
	s := m.Shape()
	if s.Arch != "nanbeige" || s.Layers != 22 || s.Loops != 2 || s.KVLayers != 22 || s.KVHeads != 8 || s.TrainedCtx != 524288 {
		t.Fatalf("shape %+v", s)
	}
	// 22 layers x 2 loops x 8 heads x (128+128) x 2 bytes: the 49 GB surprise of 2026-12-15.
	if got := s.KVBytesPerToken("f16"); got != 180224 {
		t.Fatalf("f16 KV per token %d", got)
	}
	if got := s.KVBytesPerToken("q8_0"); got != 95744 {
		t.Fatalf("q8_0 KV per token %d", got)
	}
	tpl := ReadTemplate(s.ChatTemplate)
	if !tpl.EnableThinking || tpl.ReasoningEffort || !tpl.PreserveThinking || !tpl.Tools {
		t.Fatalf("template %+v", tpl)
	}
}

func TestHybridLayers(t *testing.T) {
	data := file(func(b *builder) {
		b.kvString("general.architecture", "qwen4exp")
		b.kvU32("qwen4exp.block_count", 4)
		b.kvU32("qwen4exp.attention.head_count", 16)
		b.kvI32Array("qwen4exp.attention.head_count_kv", []int32{0, 0, 0, 2})
		b.kvU32("qwen4exp.attention.key_length", 256)
	})
	m, err := Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	s := m.Shape()
	if s.KVLayers != 1 || s.KVHeads != 2 || s.ValueLength != 256 {
		t.Fatalf("shape %+v", s)
	}
}

func TestRefusals(t *testing.T) {
	if _, err := Read(strings.NewReader("PK\x03\x04 not a model")); !errors.Is(err, ErrNotGGUF) {
		t.Fatalf("zip read as %v", err)
	}
	data := file(func(b *builder) { b.kvString("general.architecture", "x") })
	if _, err := Read(bytes.NewReader(data[:len(data)-3])); err == nil {
		t.Fatal("a cut header was read")
	}
	var huge builder
	huge.WriteString("GGUF")
	huge.u32(3)
	huge.u64(0)
	huge.u64(1 << 40)
	if _, err := Read(bytes.NewReader(huge.Bytes())); err == nil {
		t.Fatal("2^40 keys were accepted")
	}
}

// tensorFile is a header with one key and a list of tensors at the given
// offsets, cut where the data would begin.
func tensorFile(names []string, offsets []uint64) []byte {
	var out builder
	out.WriteString("GGUF")
	out.u32(3)
	out.u64(uint64(len(names)))
	out.u64(1)
	out.kvString("general.architecture", "x")
	for i, name := range names {
		out.s(name)
		out.u32(2) // dimensions
		out.u64(8)
		out.u64(16)
		out.u32(0) // type
		out.u64(offsets[i])
	}
	return out.Bytes()
}

// The list of tensors says where each one's data is, which is enough to
// tell how much of a file some of them take.
func TestTensorBytes(t *testing.T) {
	data := tensorFile([]string{"per_layer_token_embd.weight", "blk.0.attn_q.weight", "per_layer_token_embd.bias"}, []uint64{128, 0, 64})
	m, err := ReadTensors(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(m.TensorInfos) != 3 || m.DataStart < int64(len(data)) || m.DataStart%32 != 0 || m.DataStart-int64(len(data)) >= 32 {
		t.Fatalf("%d tensors, data at %d after a header of %d bytes", len(m.TensorInfos), m.DataStart, len(data))
	}
	lazy := func(name string) bool { return strings.HasPrefix(name, "per_layer_token_embd") }
	// The data is 1,000 bytes: 64 for the attention weights, 64 for the
	// bias, and the rest for the table that comes last.
	if got := m.TensorBytes(m.DataStart+1000, lazy); got != 1000-64 {
		t.Errorf("%d bytes of the table, want %d", got, 1000-64)
	}
	if got := m.TensorBytes(m.DataStart+1000, func(string) bool { return true }); got != 1000 {
		t.Errorf("%d bytes of every tensor, want 1000", got)
	}
	// A list that does not fit the file says nothing about it.
	if got := m.TensorBytes(m.DataStart+100, lazy); got != 0 {
		t.Errorf("%d bytes in a file shorter than its offsets", got)
	}
	if got := m.TensorBytes(10, lazy); got != 0 {
		t.Errorf("%d bytes in a file shorter than its header", got)
	}
	// Read alone leaves the list unread, and so counts nothing.
	if m, err := Read(bytes.NewReader(data)); err != nil || m.TensorBytes(1<<20, lazy) != 0 {
		t.Errorf("Read: %v", err)
	}
	// general.alignment moves where the data begins.
	var wide builder
	wide.WriteString("GGUF")
	wide.u32(3)
	wide.u64(0)
	wide.u64(1)
	wide.kvU32("general.alignment", 4096)
	if m, err := ReadTensors(bytes.NewReader(wide.Bytes())); err != nil || m.DataStart != 4096 {
		t.Errorf("alignment 4096: data at %d, %v", m.DataStart, err)
	}

	// A cut list, a count beyond any model and a name beyond any name are refused.
	if _, err := ReadTensors(bytes.NewReader(data[:len(data)-5])); err == nil {
		t.Error("a cut list of tensors was read")
	}
	var many builder
	many.WriteString("GGUF")
	many.u32(3)
	many.u64(1 << 40)
	many.u64(0)
	if _, err := ReadTensors(bytes.NewReader(many.Bytes())); err == nil {
		t.Error("2^40 tensors were accepted")
	}
	var long builder
	long.WriteString("GGUF")
	long.u32(3)
	long.u64(1)
	long.u64(0)
	long.u64(1 << 30) // the length of a name that is not there
	if _, err := ReadTensors(bytes.NewReader(long.Bytes())); err == nil {
		t.Error("a tensor name of 2^30 bytes was accepted")
	}
}

// A header's numbers are claims. Ones that are negative or absurd must not
// make the reader allocate by them, or panic.
func TestHostileNumbers(t *testing.T) {
	for name, kv := range map[string]func(b *builder){
		"layers beyond memory": func(b *builder) {
			b.kvU32("x.block_count", 0xffffffff)
			b.kvU32("x.attention.head_count", 8)
		},
		"negative layers": func(b *builder) {
			b.s("x.block_count")
			b.u32(tI64)
			b.u64(1 << 63)
			b.n++
			b.kvU32("x.attention.head_count_kv", 8)
		},
		"layers as 2^64-1": func(b *builder) {
			b.s("x.block_count")
			b.u32(tU64)
			b.u64(^uint64(0))
			b.n++
			b.kvU32("x.attention.head_count", 8)
		},
		"negative heads in an array": func(b *builder) {
			b.kvU32("x.block_count", 2)
			b.kvI32Array("x.attention.head_count_kv", []int32{-5, 1 << 30})
		},
		"absurd widths": func(b *builder) {
			b.kvU32("x.block_count", 4)
			b.kvU32("x.attention.head_count", 0xffffffff)
			b.kvU32("x.attention.key_length", 0xffffffff)
			b.kvU32("x.num_loops", 0xffffffff)
		},
	} {
		data := file(func(b *builder) { b.kvString("general.architecture", "x"); kv(b) })
		m, err := Read(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		s := m.Shape()
		if s.Layers < 0 || s.Layers > maxLayers || s.KVLayers < 0 || s.KVLayers > maxLayers || s.KVHeads < 0 || s.Loops < 1 || s.Loops > maxLoops {
			t.Errorf("%s: shape %+v", name, s)
		}
		if got := s.KVBytesPerToken("f16"); got < 0 {
			t.Errorf("%s: %d bytes a token", name, got)
		}
	}

	// An array that claims more values than a header can hold, and a
	// vocabulary whose first token claims to be longer than any string.
	for name, kv := range map[string]func(b *builder){
		"array of 2^62 numbers": func(b *builder) { b.s("k"); b.u32(tArray); b.u32(tU64); b.u64(1 << 62); b.n++ },
		"token of 2^40 bytes": func(b *builder) {
			b.s("k")
			b.u32(tArray)
			b.u32(tString)
			b.u64(5000)
			b.u64(1 << 40)
			b.n++
		},
	} {
		if _, err := Read(bytes.NewReader(file(kv))); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

// FuzzRead feeds the reader anything: it may refuse, and must not panic or
// take memory by what the bytes claim.
func FuzzRead(f *testing.F) {
	f.Add(file(func(b *builder) {
		b.kvString("general.architecture", "x")
		b.kvU32("x.block_count", 4)
		b.kvU32("x.attention.head_count", 16)
		b.kvI32Array("x.attention.head_count_kv", []int32{0, 0, 0, 2})
		b.kvStringArray("tokenizer.ggml.tokens", 5000)
	}))
	f.Add([]byte("GGUF\x03\x00\x00\x00"))
	f.Add(tensorFile([]string{"a", "b"}, []uint64{0, 64}))
	f.Fuzz(func(t *testing.T, data []byte) {
		m, err := Read(bytes.NewReader(data))
		if err != nil {
			return
		}
		s := m.Shape()
		_ = s.KVBytesPerToken("f16")
		_ = ReadTemplate(s.ChatTemplate)
		if m, err := ReadTensors(bytes.NewReader(data)); err == nil {
			_ = m.TensorBytes(int64(len(data)), func(string) bool { return true })
		}
	})
}
