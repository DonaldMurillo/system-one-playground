package sosgguf

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"testing"
)

// TestSyntheticGGUFRoundTrip builds a valid 1-layer Q8_0 Llama GGUF v3 binary
// completely in memory and runs ParseGGUF -> LoadModelFromGGUF -> WarmPrefix ->
// Generate so CI exercises the entire inference pipeline without external files.
func TestSyntheticGGUFRoundTrip(t *testing.T) {
	raw := buildTinySyntheticGGUF(t)
	gf, err := ParseGGUF(raw)
	if err != nil {
		t.Fatalf("ParseGGUF: %v", err)
	}
	m, err := LoadModelFromGGUF(gf)
	if err != nil {
		t.Fatalf("LoadModelFromGGUF: %v", err)
	}
	if m.Config.Dim != 32 || m.Config.NLayers != 1 || m.Config.VocabSize != 8 {
		t.Fatalf("unexpected config: %+v", m.Config)
	}
	if ids := m.Tokenizer.Encode("<|im_start|>ab<|im_end|>"); len(ids) != 4 || ids[0] != 1 || ids[3] != 2 {
		t.Fatalf("unexpected encoded IDs: %v", ids)
	}

	m.WarmPrefix("<|im_start|>")
	if len(m.prefixTokens) != 1 || m.prefixTokens[0] != 1 {
		t.Fatalf("unexpected prefixTokens: %v", m.prefixTokens)
	}

	res1, err := m.Generate(context.Background(), "<|im_start|>a", 4)
	if err != nil {
		t.Fatalf("Generate(1): %v", err)
	}
	res2, err := m.Generate(context.Background(), "<|im_start|>a", 4)
	if err != nil {
		t.Fatalf("Generate(2): %v", err)
	}
	if res1.Text != res2.Text || res1.Confidence != res2.Confidence {
		t.Fatalf("non-deterministic generation: %+v vs %+v", res1, res2)
	}
	if math.IsNaN(res1.Confidence) || res1.Confidence < 0 || res1.Confidence > 1.0001 {
		t.Fatalf("invalid confidence: %v", res1.Confidence)
	}
}

func buildTinySyntheticGGUF(t *testing.T) []byte {
	t.Helper()
	const (
		dim       = 32
		hiddenDim = 64
		nHeads    = 2
		nKVHeads  = 1
		headDim   = 16
		kvDim     = nKVHeads * headDim
		vocabSize = 8
	)

	var hdr bytes.Buffer
	writeU32 := func(v uint32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeI32 := func(v int32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeU64 := func(v uint64) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeF32 := func(v float32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeStr := func(s string) { writeU64(uint64(len(s))); hdr.WriteString(s) }
	writeKVStr := func(k, v string) { writeStr(k); writeU32(ggufValString); writeStr(v) }
	writeKVU32 := func(k string, v uint32) { writeStr(k); writeU32(ggufValUint32); writeU32(v) }
	writeKVF32 := func(k string, v float32) { writeStr(k); writeU32(ggufValFloat32); writeF32(v) }

	tokens := []string{"<|endoftext|>", "<|im_start|>", "<|im_end|>", "a", "b", "c", "d", "e"}
	tokenTypes := []int32{3, 3, 3, 1, 1, 1, 1, 1}
	merges := []string{}

	type tSpec struct {
		name string
		dims []uint64
		tt   uint32
		data []byte
	}
	makeF32 := func(n int, val float32) []byte {
		b := make([]byte, n*4)
		bits := math.Float32bits(val)
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint32(b[i*4:], bits)
		}
		return b
	}
	makeQ8 := func(rows, cols int, qval int8) []byte {
		rowBytes := (cols / q8BlockSize) * q8BlockBytes
		b := make([]byte, rows*rowBytes)
		for r := 0; r < rows; r++ {
			for blk := 0; blk < cols/q8BlockSize; blk++ {
				off := r*rowBytes + blk*q8BlockBytes
				// float16(0.0625) = 0x2c00
				binary.LittleEndian.PutUint16(b[off:], 0x2c00)
				for j := 0; j < q8BlockSize; j++ {
					b[off+2+j] = byte(qval)
				}
			}
		}
		return b
	}

	// Note: Q8_0 requires innermost dim divisible by 32; dims[0]=cols, dims[1]=rows.
	// Use kvDim=32? Wait: kvDim=16 for attn_k/v has cols=32 (dim=32), rows=16 (kvDim=16) — cols is 32!
	specs := []tSpec{
		{"output_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"token_embd.weight", []uint64{dim, vocabSize}, GGMLTypeQ8_0, makeQ8(vocabSize, dim, 2)},
		{"blk.0.attn_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"blk.0.ffn_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"blk.0.attn_q.weight", []uint64{dim, dim}, GGMLTypeQ8_0, makeQ8(dim, dim, 1)},
		{"blk.0.attn_k.weight", []uint64{dim, kvDim}, GGMLTypeQ8_0, makeQ8(kvDim, dim, 1)},
		{"blk.0.attn_v.weight", []uint64{dim, kvDim}, GGMLTypeQ8_0, makeQ8(kvDim, dim, 1)},
		{"blk.0.attn_output.weight", []uint64{dim, dim}, GGMLTypeQ8_0, makeQ8(dim, dim, 1)},
		{"blk.0.ffn_gate.weight", []uint64{dim, hiddenDim}, GGMLTypeQ8_0, makeQ8(hiddenDim, dim, 1)},
		{"blk.0.ffn_up.weight", []uint64{dim, hiddenDim}, GGMLTypeQ8_0, makeQ8(hiddenDim, dim, 1)},
		{"blk.0.ffn_down.weight", []uint64{hiddenDim, dim}, GGMLTypeQ8_0, makeQ8(dim, hiddenDim, 1)},
	}

	hdr.WriteString(ggufMagic)
	writeU32(3)
	writeU64(uint64(len(specs)))
	writeU64(17) // KV count

	writeKVStr("general.architecture", "llama")
	writeKVStr("general.name", "tiny-test")
	writeKVU32("llama.block_count", 1)
	writeKVU32("llama.context_length", 64)
	writeKVU32("llama.embedding_length", dim)
	writeKVU32("llama.feed_forward_length", hiddenDim)
	writeKVU32("llama.attention.head_count", nHeads)
	writeKVU32("llama.attention.head_count_kv", nKVHeads)
	writeKVU32("llama.attention.key_length", headDim)
	writeKVU32("llama.vocab_size", vocabSize)
	writeKVU32("llama.rope.dimension_count", headDim)
	writeKVF32("llama.rope.freq_base", 100000.0)
	writeKVF32("llama.attention.layer_norm_rms_epsilon", 1e-5)
	writeKVU32("tokenizer.ggml.bos_token_id", 1)
	writeKVU32("tokenizer.ggml.eos_token_id", 2)

	// tokens array
	writeStr("tokenizer.ggml.tokens")
	writeU32(ggufValArray)
	writeU32(ggufValString)
	writeU64(uint64(len(tokens)))
	for _, s := range tokens {
		writeStr(s)
	}
	// merges array (empty) + token_type array -> wait, KV count needs to match!
	// Let's make sure KV count is exact (18 with merges + token_type).
	writeStr("tokenizer.ggml.merges")
	writeU32(ggufValArray)
	writeU32(ggufValString)
	writeU64(uint64(len(merges)))

	// Patch KV count at byte offset 16 (4 magic + 4 ver + 8 n_tensors = 16)
	writeStr("tokenizer.ggml.token_type")
	writeU32(ggufValArray)
	writeU32(ggufValInt32)
	writeU64(uint64(len(tokenTypes)))
	for _, tt := range tokenTypes {
		writeI32(tt)
	}
	b := hdr.Bytes()
	binary.LittleEndian.PutUint64(b[16:24], 18)

	// Build tensor data blob with 32-byte alignment per tensor.
	var dataBlob bytes.Buffer
	for _, sp := range specs {
		for uint64(dataBlob.Len())%ggufDefaultAln != 0 {
			dataBlob.WriteByte(0)
		}
		off := uint64(dataBlob.Len())
		dataBlob.Write(sp.data)

		writeStr(sp.name)
		writeU32(uint32(len(sp.dims)))
		for _, d := range sp.dims {
			writeU64(d)
		}
		writeU32(sp.tt)
		writeU64(off)
	}

	for uint64(hdr.Len())%ggufDefaultAln != 0 {
		hdr.WriteByte(0)
	}
	hdr.Write(dataBlob.Bytes())
	return hdr.Bytes()
}

// TestQ4_0DequantAndMatVec verifies split-half nibble unpacking and 2-row
// unrolled matrix-vector multiplication for GGML Q4_0 blocks.
func TestQ4_0DequantAndMatVec(t *testing.T) {
	// Build a 3-row x 32-col Q4_0 matrix (odd row count tests remainder path).
	// float16(0.5) = 0x3800.
	rows, cols := 3, 32
	data := make([]byte, rows*q4BlockBytes)
	expected := make([][]float32, rows)
	for r := 0; r < rows; r++ {
		expected[r] = make([]float32, cols)
		off := r * q4BlockBytes
		binary.LittleEndian.PutUint16(data[off:], 0x3800) // d = 0.5
		for j := 0; j < 16; j++ {
			lo := (r + j) % 16         // [0..15] -> signed [-8..7]
			hi := (15 - (r+j)%16) % 16 // [0..15] -> signed [-8..7]
			data[off+2+j] = byte(lo | (hi << 4))
			expected[r][j] = 0.5 * float32(lo-8)
			expected[r][j+16] = 0.5 * float32(hi-8)
		}
	}
	w := q8Matrix{
		ttype:    GGMLTypeQ4_0,
		rows:     rows,
		cols:     cols,
		rowBytes: q4BlockBytes,
		data:     data,
	}

	// Verify row dequantization.
	gotRow := make([]float32, cols)
	for r := 0; r < rows; r++ {
		dequantRowQ8_0(gotRow, w, r)
		for c := 0; c < cols; c++ {
			if math.Abs(float64(gotRow[c]-expected[r][c])) > 1e-5 {
				t.Fatalf("row %d col %d: got %v, want %v", r, c, gotRow[c], expected[r][c])
			}
		}
	}

	// Verify matVecQ4Range matches dot product with dequantized rows.
	x := make([]float32, cols)
	for c := range x {
		x[c] = float32(c-16) * 0.25
	}
	out := make([]float32, rows)
	matVecQ4Range(out, w, x, 0, rows)
	for r := 0; r < rows; r++ {
		var want float32
		for c := 0; c < cols; c++ {
			want += expected[r][c] * x[c]
		}
		if math.Abs(float64(out[r]-want)) > 1e-4 {
			t.Fatalf("matvec row %d: got %v, want %v", r, out[r], want)
		}
	}
}

// TestSyntheticQ4_0GGUFRoundTrip exercises a hybrid Q8_0 (embeddings) + Q4_0
// (layer projections) GGUF v3 binary end-to-end.
func TestSyntheticQ4_0GGUFRoundTrip(t *testing.T) {
	raw := buildTinySyntheticQ4GGUF(t)
	gf, err := ParseGGUF(raw)
	if err != nil {
		t.Fatalf("ParseGGUF(Q4_0): %v", err)
	}
	m, err := LoadModelFromGGUF(gf)
	if err != nil {
		t.Fatalf("LoadModelFromGGUF(Q4_0): %v", err)
	}
	if m.layers[0].wq.ttype != GGMLTypeQ4_0 {
		t.Fatalf("expected Q4_0 layer weights, got type %d", m.layers[0].wq.ttype)
	}
	if m.tokenEmbd.ttype != GGMLTypeQ8_0 {
		t.Fatalf("expected Q8_0 token_embd, got type %d", m.tokenEmbd.ttype)
	}
	m.WarmPrefix("<|im_start|>")
	res, err := m.Generate(context.Background(), "<|im_start|>a", 4)
	if err != nil {
		t.Fatalf("Generate(Q4_0): %v", err)
	}
	if math.IsNaN(res.Confidence) || res.Confidence < 0 || res.Confidence > 1.0001 {
		t.Fatalf("invalid confidence: %v", res.Confidence)
	}
}

func buildTinySyntheticQ4GGUF(t *testing.T) []byte {
	t.Helper()
	const (
		dim       = 32
		hiddenDim = 64
		nHeads    = 2
		nKVHeads  = 1
		headDim   = 16
		kvDim     = nKVHeads * headDim
		vocabSize = 8
	)

	var hdr bytes.Buffer
	writeU32 := func(v uint32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeI32 := func(v int32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeU64 := func(v uint64) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeF32 := func(v float32) { _ = binary.Write(&hdr, binary.LittleEndian, v) }
	writeStr := func(s string) { writeU64(uint64(len(s))); hdr.WriteString(s) }
	writeKVStr := func(k, v string) { writeStr(k); writeU32(ggufValString); writeStr(v) }
	writeKVU32 := func(k string, v uint32) { writeStr(k); writeU32(ggufValUint32); writeU32(v) }
	writeKVF32 := func(k string, v float32) { writeStr(k); writeU32(ggufValFloat32); writeF32(v) }

	tokens := []string{"<|endoftext|>", "<|im_start|>", "<|im_end|>", "a", "b", "c", "d", "e"}
	tokenTypes := []int32{3, 3, 3, 1, 1, 1, 1, 1}

	type tSpec struct {
		name string
		dims []uint64
		tt   uint32
		data []byte
	}
	makeF32 := func(n int, val float32) []byte {
		b := make([]byte, n*4)
		bits := math.Float32bits(val)
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint32(b[i*4:], bits)
		}
		return b
	}
	makeQ8 := func(rows, cols int, qval int8) []byte {
		rowBytes := (cols / q8BlockSize) * q8BlockBytes
		b := make([]byte, rows*rowBytes)
		for r := 0; r < rows; r++ {
			for blk := 0; blk < cols/q8BlockSize; blk++ {
				off := r*rowBytes + blk*q8BlockBytes
				binary.LittleEndian.PutUint16(b[off:], 0x2c00)
				for j := 0; j < q8BlockSize; j++ {
					b[off+2+j] = byte(qval)
				}
			}
		}
		return b
	}
	makeQ4 := func(rows, cols int, qval byte) []byte {
		rowBytes := (cols / q4BlockSize) * q4BlockBytes
		b := make([]byte, rows*rowBytes)
		packed := (qval & 0x0F) | ((qval & 0x0F) << 4)
		for r := 0; r < rows; r++ {
			for blk := 0; blk < cols/q4BlockSize; blk++ {
				off := r*rowBytes + blk*q4BlockBytes
				binary.LittleEndian.PutUint16(b[off:], 0x2c00)
				for j := 0; j < 16; j++ {
					b[off+2+j] = packed
				}
			}
		}
		return b
	}

	specs := []tSpec{
		{"output_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"token_embd.weight", []uint64{dim, vocabSize}, GGMLTypeQ8_0, makeQ8(vocabSize, dim, 2)},
		{"blk.0.attn_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"blk.0.ffn_norm.weight", []uint64{dim}, GGMLTypeF32, makeF32(dim, 1.0)},
		{"blk.0.attn_q.weight", []uint64{dim, dim}, GGMLTypeQ4_0, makeQ4(dim, dim, 9)},
		{"blk.0.attn_k.weight", []uint64{dim, kvDim}, GGMLTypeQ4_0, makeQ4(kvDim, dim, 9)},
		{"blk.0.attn_v.weight", []uint64{dim, kvDim}, GGMLTypeQ4_0, makeQ4(kvDim, dim, 9)},
		{"blk.0.attn_output.weight", []uint64{dim, dim}, GGMLTypeQ4_0, makeQ4(dim, dim, 9)},
		{"blk.0.ffn_gate.weight", []uint64{dim, hiddenDim}, GGMLTypeQ4_0, makeQ4(hiddenDim, dim, 9)},
		{"blk.0.ffn_up.weight", []uint64{dim, hiddenDim}, GGMLTypeQ4_0, makeQ4(hiddenDim, dim, 9)},
		{"blk.0.ffn_down.weight", []uint64{hiddenDim, dim}, GGMLTypeQ4_0, makeQ4(dim, hiddenDim, 9)},
	}

	hdr.WriteString(ggufMagic)
	writeU32(3)
	writeU64(uint64(len(specs)))
	writeU64(18)

	writeKVStr("general.architecture", "llama")
	writeKVStr("general.name", "tiny-q4-test")
	writeKVU32("llama.block_count", 1)
	writeKVU32("llama.context_length", 64)
	writeKVU32("llama.embedding_length", dim)
	writeKVU32("llama.feed_forward_length", hiddenDim)
	writeKVU32("llama.attention.head_count", nHeads)
	writeKVU32("llama.attention.head_count_kv", nKVHeads)
	writeKVU32("llama.attention.key_length", headDim)
	writeKVU32("llama.vocab_size", vocabSize)
	writeKVU32("llama.rope.dimension_count", headDim)
	writeKVF32("llama.rope.freq_base", 100000.0)
	writeKVF32("llama.attention.layer_norm_rms_epsilon", 1e-5)
	writeKVU32("tokenizer.ggml.bos_token_id", 1)
	writeKVU32("tokenizer.ggml.eos_token_id", 2)

	writeStr("tokenizer.ggml.tokens")
	writeU32(ggufValArray)
	writeU32(ggufValString)
	writeU64(uint64(len(tokens)))
	for _, s := range tokens {
		writeStr(s)
	}
	writeStr("tokenizer.ggml.merges")
	writeU32(ggufValArray)
	writeU32(ggufValString)
	writeU64(0)
	writeStr("tokenizer.ggml.token_type")
	writeU32(ggufValArray)
	writeU32(ggufValInt32)
	writeU64(uint64(len(tokenTypes)))
	for _, tt := range tokenTypes {
		writeI32(tt)
	}

	var dataBlob bytes.Buffer
	for _, sp := range specs {
		for uint64(dataBlob.Len())%ggufDefaultAln != 0 {
			dataBlob.WriteByte(0)
		}
		off := uint64(dataBlob.Len())
		dataBlob.Write(sp.data)

		writeStr(sp.name)
		writeU32(uint32(len(sp.dims)))
		for _, d := range sp.dims {
			writeU64(d)
		}
		writeU32(sp.tt)
		writeU64(off)
	}
	for uint64(hdr.Len())%ggufDefaultAln != 0 {
		hdr.WriteByte(0)
	}
	hdr.Write(dataBlob.Bytes())
	return hdr.Bytes()
}
