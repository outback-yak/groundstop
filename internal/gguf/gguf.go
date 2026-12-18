// Package gguf reads the metadata at the start of a GGUF model file: its
// architecture, its shape and its chat template. It reads only the header,
// so a model on the Hub can be inspected with a few range requests instead
// of downloading it (package hf gives an io.ReaderAt over a remote file).
//
// What the header says is used to tell whether a runtime can serve the
// model and how much memory a context of a given length takes (KVBytesPerToken).
package gguf

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sort"
	"strings"
)

// Metadata is the header of a GGUF file: its key-value pairs. Large arrays
// (the tokenizer's vocabulary) are kept as their length only.
type Metadata struct {
	Version uint32
	Tensors uint64
	KV      map[string]any
	// TensorInfos and DataStart are filled by ReadTensors only: where each
	// tensor's data begins, counted from DataStart, the offset in the file
	// at which the data of all tensors begins.
	TensorInfos []Tensor
	DataStart   int64
}

// Tensor is one tensor of a file: its name, and where its data begins,
// counted from the start of the file's tensor data.
type Tensor struct {
	Name   string
	Offset uint64
}

// Limits on what a header may hold, so a hostile or broken file cannot make
// the reader allocate without end.
const (
	maxKeys      = 1 << 16
	maxString    = 64 << 20 // a chat template can be long; a vocabulary token is short
	maxKeptArray = 4096     // longer arrays are skipped and kept as their length
	// MaxHeader is the most of a file Read will consume. A vocabulary of a
	// few hundred thousand tokens takes some MiB.
	MaxHeader = 96 << 20
	// The most a header's numbers may say about the model's shape. A file
	// that says more has a shape of nothing: see Shape.
	maxLayers = 1 << 12
	maxLoops  = 1 << 10
	maxWidth  = 1 << 20 // heads, and the length of a key or a value
	maxCtx    = 1 << 40
	// What a tensor list may hold: a model of a hundred layers of a hundred
	// experts each stays far below.
	maxTensors    = 1 << 18
	maxTensorName = 1 << 12
	maxDims       = 8
)

// ArrayLen stands for an array too long to keep: only its length is known.
type ArrayLen struct {
	Type uint32
	Len  uint64
}

// ErrNotGGUF is returned for a file that does not start with "GGUF".
var ErrNotGGUF = errors.New("not a GGUF file")

// Read parses the header from r, which is read from the start.
func Read(r io.Reader) (*Metadata, error) {
	m, _, err := read(r)
	return m, err
}

// ReadTensors parses the header and the list of tensors that follows it,
// which says where in the file each tensor's data is: enough to tell how
// many bytes of a file a set of tensors takes (TensorBytes) without reading
// the file.
func ReadTensors(r io.Reader) (*Metadata, error) {
	m, br, err := read(r)
	if err != nil {
		return nil, err
	}
	if m.Tensors > maxTensors {
		return nil, fmt.Errorf("the header claims %d tensors", m.Tensors)
	}
	m.TensorInfos = make([]Tensor, 0, min(m.Tensors, 4096))
	for i := uint64(0); i < m.Tensors && br.err == nil; i++ {
		name := br.strMax(maxTensorName)
		dims := br.u32()
		if br.err == nil && dims > maxDims {
			br.err = fmt.Errorf("a tensor of %d dimensions", dims)
		}
		br.skip(uint64(dims) * 8)
		br.u32() // the type; sizes are read off the offsets instead
		offset := br.u64()
		if br.err == nil {
			m.TensorInfos = append(m.TensorInfos, Tensor{Name: name, Offset: offset})
		}
	}
	if br.err != nil {
		return nil, fmt.Errorf("reading the list of tensors: %w", br.err)
	}
	// The data begins at the next multiple of the file's alignment.
	align := int64(32)
	if a, ok := m.Int("general.alignment"); ok && a > 0 && a <= 1<<20 {
		align = a
	}
	m.DataStart = (br.n + align - 1) / align * align
	return m, nil
}

// TensorBytes is how many bytes of a file of fileSize bytes hold the
// tensors whose names match. A tensor's data runs to where the next one's
// begins, so the bytes include the padding between two tensors. It is 0
// for a list that was not read (ReadTensors) or that makes no sense for a
// file of that size.
func (m *Metadata) TensorBytes(fileSize int64, match func(name string) bool) int64 {
	data := fileSize - m.DataStart
	if len(m.TensorInfos) == 0 || data <= 0 {
		return 0
	}
	sorted := append([]Tensor(nil), m.TensorInfos...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Offset < sorted[j].Offset })
	var total int64
	for i, t := range sorted {
		end := uint64(data)
		if i+1 < len(sorted) {
			end = sorted[i+1].Offset
		}
		if t.Offset > uint64(data) || end > uint64(data) || end < t.Offset {
			return 0 // offsets beyond the file: the list is not this file's
		}
		if match(t.Name) {
			total += int64(end - t.Offset)
		}
	}
	return total
}

func read(r io.Reader) (*Metadata, *reader, error) {
	br := &reader{r: bufio.NewReaderSize(io.LimitReader(r, MaxHeader), 1<<16)}
	var magic [4]byte
	if _, err := io.ReadFull(br.r, magic[:]); err != nil {
		return nil, nil, fmt.Errorf("reading the header: %w", err)
	}
	br.n += 4
	if string(magic[:]) != "GGUF" {
		return nil, nil, ErrNotGGUF
	}
	m := &Metadata{KV: map[string]any{}}
	m.Version = br.u32()
	if br.err == nil && (m.Version < 2 || m.Version > 3) {
		return nil, nil, fmt.Errorf("GGUF version %d is not one this reader knows", m.Version)
	}
	m.Tensors = br.u64()
	n := br.u64()
	if br.err == nil && n > maxKeys {
		return nil, nil, fmt.Errorf("the header claims %d keys", n)
	}
	for i := uint64(0); i < n && br.err == nil; i++ {
		key := br.str()
		t := br.u32()
		v := br.value(t, true)
		if br.err == nil {
			m.KV[key] = v
		}
	}
	if br.err != nil {
		return nil, nil, fmt.Errorf("reading the header: %w", br.err)
	}
	return m, br, nil
}

type reader struct {
	r   *bufio.Reader
	err error
	buf [8]byte
	n   int64 // bytes of the file read so far
}

func (r *reader) fill(n int) []byte {
	if r.err != nil {
		return r.buf[:n]
	}
	if _, err := io.ReadFull(r.r, r.buf[:n]); err != nil {
		r.err = err
	}
	r.n += int64(n)
	return r.buf[:n]
}

func (r *reader) u8() uint8   { return r.fill(1)[0] }
func (r *reader) u16() uint16 { return binary.LittleEndian.Uint16(r.fill(2)) }
func (r *reader) u32() uint32 { return binary.LittleEndian.Uint32(r.fill(4)) }
func (r *reader) u64() uint64 { return binary.LittleEndian.Uint64(r.fill(8)) }

func (r *reader) str() string { return r.strMax(maxString) }

func (r *reader) strMax(limit uint64) string {
	n := r.u64()
	if r.err != nil {
		return ""
	}
	if n > limit {
		r.err = fmt.Errorf("a string of %d bytes", n)
		return ""
	}
	b := make([]byte, n)
	if _, err := io.ReadFull(r.r, b); err != nil {
		r.err = err
		return ""
	}
	r.n += int64(n)
	return string(b)
}

func (r *reader) skip(n uint64) {
	if r.err != nil {
		return
	}
	if _, err := r.r.Discard(int(n)); err != nil {
		r.err = err
	}
	r.n += int64(n)
}

// Value types of GGUF.
const (
	tU8, tI8, tU16, tI16, tU32, tI32, tF32, tBool, tString, tArray, tU64, tI64, tF64 = 0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12
)

var fixedSize = map[uint32]uint64{tU8: 1, tI8: 1, tU16: 2, tI16: 2, tU32: 4, tI32: 4, tF32: 4, tBool: 1, tU64: 8, tI64: 8, tF64: 8}

func (r *reader) value(t uint32, top bool) any {
	switch t {
	case tU8:
		return uint64(r.u8())
	case tI8:
		return int64(int8(r.u8()))
	case tU16:
		return uint64(r.u16())
	case tI16:
		return int64(int16(r.u16()))
	case tU32:
		return uint64(r.u32())
	case tI32:
		return int64(int32(r.u32()))
	case tF32:
		return float64(math.Float32frombits(r.u32()))
	case tBool:
		return r.u8() != 0
	case tString:
		return r.str()
	case tU64:
		return r.u64()
	case tI64:
		return int64(r.u64())
	case tF64:
		return math.Float64frombits(r.u64())
	case tArray:
		if !top {
			r.err = errors.New("an array inside an array")
			return nil
		}
		et := r.u32()
		n := r.u64()
		if r.err != nil {
			return nil
		}
		if n > MaxHeader {
			r.err = fmt.Errorf("an array of %d values", n)
			return nil
		}
		if n > maxKeptArray {
			if size, fixed := fixedSize[et]; fixed {
				r.skip(n * size)
			} else if et == tString {
				for i := uint64(0); i < n && r.err == nil; i++ {
					l := r.u64()
					if l > maxString {
						r.err = fmt.Errorf("a string of %d bytes", l)
						break
					}
					r.skip(l)
				}
			} else {
				r.err = fmt.Errorf("an array of type %d", et)
			}
			return ArrayLen{Type: et, Len: n}
		}
		out := make([]any, 0, n)
		for i := uint64(0); i < n && r.err == nil; i++ {
			out = append(out, r.value(et, false))
		}
		return out
	}
	r.err = fmt.Errorf("a value of unknown type %d", t)
	return nil
}

// Arch is the model's architecture, such as "qwen4exp" or "nanbeige".
func (m *Metadata) Arch() string { s, _ := m.KV["general.architecture"].(string); return s }

// String returns a string value, or "".
func (m *Metadata) String(key string) string { s, _ := m.KV[key].(string); return s }

// Int returns a whole-number value, or 0 and false.
func (m *Metadata) Int(key string) (int64, bool) {
	switch v := m.KV[key].(type) {
	case uint64:
		return int64(v), true
	case int64:
		return v, true
	case float64:
		return int64(v), true
	case bool:
		if v {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

// ArchInt returns "<arch>.<key>".
func (m *Metadata) ArchInt(key string) (int64, bool) { return m.Int(m.Arch() + "." + key) }

// within returns v when it is between 0 and limit, and 0 otherwise: a
// number a header gives is a claim, and one out of range is not believed.
func within(v, limit int64) int64 {
	if v < 0 || v > limit {
		return 0
	}
	return v
}

// ints returns an array of whole numbers, or one number repeated n times.
// n is at most maxLayers.
func (m *Metadata) ints(key string, n int) []int64 {
	if n < 0 || n > maxLayers {
		n = 0
	}
	switch v := m.KV[m.Arch()+"."+key].(type) {
	case []any:
		out := make([]int64, 0, len(v))
		for _, x := range v {
			switch y := x.(type) {
			case uint64:
				out = append(out, int64(y))
			case int64:
				out = append(out, y)
			default:
				out = append(out, 0)
			}
		}
		return out
	default:
		x, ok := m.ArchInt(key)
		if !ok {
			return nil
		}
		out := make([]int64, n)
		for i := range out {
			out[i] = x
		}
		return out
	}
}

// Shape is what the header says about the model's size and attention.
type Shape struct {
	Arch          string `json:"arch"`
	Name          string `json:"name,omitempty"`
	Layers        int64  `json:"layers"`
	Loops         int64  `json:"loops"`        // how often the layers run per token; 1 for most models
	KVLayers      int64  `json:"kv_layers"`    // layers that keep a KV cache
	KVHeads       int64  `json:"kv_heads"`     // the largest number of KV heads of a layer
	KeyLength     int64  `json:"key_length"`   // per head
	ValueLength   int64  `json:"value_length"` // per head
	TrainedCtx    int64  `json:"trained_context"`
	Experts       int64  `json:"experts,omitempty"`
	ChatTemplate  string `json:"-"`
	SlidingWindow int64  `json:"sliding_window,omitempty"`
}

// Shape reads the fields of the model's shape that are there. Every number
// comes from the file, which may be anyone's: one that is negative or
// beyond what a model can have is read as 0, so the shape of such a file
// says nothing, and nothing here allocates by it.
func (m *Metadata) Shape() Shape {
	s := Shape{Arch: m.Arch(), Name: m.String("general.name"), Loops: 1}
	num := func(key string, limit int64) int64 {
		v, _ := m.ArchInt(key)
		return within(v, limit)
	}
	s.Layers = num("block_count", maxLayers)
	if loops := num("num_loops", maxLoops); loops > 1 {
		s.Loops = loops
	}
	s.TrainedCtx = num("context_length", maxCtx)
	s.Experts = num("expert_count", maxWidth)
	s.SlidingWindow = num("attention.sliding_window", maxCtx)
	heads := num("attention.head_count", maxWidth)
	embd := num("embedding_length", maxWidth)
	s.KeyLength = num("attention.key_length", maxWidth)
	s.ValueLength = num("attention.value_length", maxWidth)
	if s.KeyLength == 0 && heads > 0 {
		s.KeyLength = embd / heads
	}
	if s.ValueLength == 0 {
		s.ValueLength = s.KeyLength
	}
	kv := m.ints("attention.head_count_kv", int(s.Layers))
	if kv == nil && heads > 0 {
		kv = make([]int64, s.Layers)
		for i := range kv {
			kv[i] = heads
		}
	}
	// Hybrid models (linear attention in most layers) say which layers
	// attend in a mask, or as head_count_kv 0 for the others.
	for _, h := range kv {
		if h = within(h, maxWidth); h > 0 {
			s.KVLayers++
			if h > s.KVHeads {
				s.KVHeads = h
			}
		}
	}
	if interval, ok := m.ArchInt("full_attention_interval"); ok && interval > 1 && s.KVLayers == s.Layers {
		s.KVLayers = s.Layers / interval
	}
	s.ChatTemplate = m.String("tokenizer.chat_template")
	return s
}

// KVBytes are the bytes of one element of the KV cache in a type a runtime
// takes: f16, bf16, q8_0, q5_1, q4_0, int8 or nvfp4.
func KVBytes(kvType string) float64 {
	switch strings.ToLower(kvType) {
	case "f32":
		return 4
	case "q8_0":
		return 34.0 / 32
	case "int8":
		return 1
	case "q5_1":
		return 24.0 / 32
	case "q5_0":
		return 22.0 / 32
	case "q4_0", "nvfp4":
		return 18.0 / 32
	case "q4_1":
		return 20.0 / 32
	}
	return 2 // f16, bf16 and anything unknown
}

// KVBytesPerToken estimates the KV cache one token of context takes: keys
// and values of every layer that keeps them, for every loop. It is an
// estimate: a runtime may round, pad, or keep sliding-window layers short.
func (s Shape) KVBytesPerToken(kvType string) int64 {
	if s.KVLayers == 0 || s.KVHeads == 0 {
		return 0
	}
	per := float64(s.KVHeads*(s.KeyLength+s.ValueLength)) * KVBytes(kvType)
	return int64(per * float64(s.KVLayers*max64(s.Loops, 1)))
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// Template is what a chat template says about how a model is asked to think
// and to call tools.
type Template struct {
	EnableThinking   bool `json:"enable_thinking"`
	ReasoningEffort  bool `json:"reasoning_effort"`
	PreserveThinking bool `json:"preserve_thinking"`
	Tools            bool `json:"tools"`
}

// ReadTemplate looks for the switches a chat template reads. It does not
// run the template; it only finds the names in it.
func ReadTemplate(t string) Template {
	return Template{
		EnableThinking:   strings.Contains(t, "enable_thinking"),
		ReasoningEffort:  strings.Contains(t, "reasoning_effort"),
		PreserveThinking: strings.Contains(t, "preserve_thinking"),
		Tools:            strings.Contains(t, "tools") || strings.Contains(t, "tool_call"),
	}
}
