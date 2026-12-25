package sosgguf

import (
	"math"
	"math/rand"
	"testing"
)

func TestQ4AndQ8FastMatchesPure(t *testing.T) {
	rng := rand.New(rand.NewSource(12345))
	const rows, cols = 131, 960
	x := make([]float32, cols)
	for i := range x {
		x[i] = rng.Float32()*2 - 1
	}

	t.Run("Q4_0", func(t *testing.T) {
		rowBytes := (cols / q4BlockSize) * q4BlockBytes
		data := make([]byte, rows*rowBytes)
		for r := 0; r < rows; r++ {
			for b := 0; b < cols/q4BlockSize; b++ {
				off := r*rowBytes + b*q4BlockBytes
				// Use small valid f16 scales (0x3800 = 0.5, 0x3C00 = 1.0, 0xB800 = -0.5)
				f16 := uint16(0x3800)
				if (r+b)%3 == 1 {
					f16 = 0x3C00
				} else if (r+b)%3 == 2 {
					f16 = 0xB400
				}
				data[off] = byte(f16)
				data[off+1] = byte(f16 >> 8)
				for j := 0; j < 16; j++ {
					data[off+2+j] = byte(rng.Intn(256))
				}
			}
		}
		mat := q8Matrix{ttype: GGMLTypeQ4_0, rows: rows, cols: cols, rowBytes: rowBytes, data: data}
		got := make([]float32, rows)
		want := make([]float32, rows)
		matVecQ4RangeFast(got, mat, x, 0, rows)
		matVecQ4RangePure(want, mat, x, 0, rows)
		maxDiff := 0.0
		for i := range want {
			diff := math.Abs(float64(got[i] - want[i]))
			if diff > maxDiff {
				maxDiff = diff
			}
			if diff > 1e-3 {
				t.Fatalf("Q4_0 row %d mismatch: got=%v want=%v (diff=%v)", i, got[i], want[i], diff)
			}
		}
		t.Logf("Q4_0 parity OK (useAVX2FMA=%v, maxDiff=%g)", useAVX2FMA, maxDiff)
	})

	t.Run("Q8_0", func(t *testing.T) {
		rowBytes := (cols / q8BlockSize) * q8BlockBytes
		data := make([]byte, rows*rowBytes)
		for r := 0; r < rows; r++ {
			for b := 0; b < cols/q8BlockSize; b++ {
				off := r*rowBytes + b*q8BlockBytes
				f16 := uint16(0x3400) // 0.25
				if (r+b)%2 == 1 {
					f16 = 0xB400 // -0.25
				}
				data[off] = byte(f16)
				data[off+1] = byte(f16 >> 8)
				for j := 0; j < 32; j++ {
					data[off+2+j] = byte(rng.Intn(256))
				}
			}
		}
		mat := q8Matrix{ttype: GGMLTypeQ8_0, rows: rows, cols: cols, rowBytes: rowBytes, data: data}
		got := make([]float32, rows)
		want := make([]float32, rows)
		matVecQ8RangeFast(got, mat, x, 0, rows)
		matVecQ8RangePure(want, mat, x, 0, rows)
		maxDiff := 0.0
		for i := range want {
			diff := math.Abs(float64(got[i] - want[i]))
			if diff > maxDiff {
				maxDiff = diff
			}
			if diff > 1e-2 {
				t.Fatalf("Q8_0 row %d mismatch: got=%v want=%v (diff=%v)", i, got[i], want[i], diff)
			}
		}
		t.Logf("Q8_0 parity OK (useAVX2FMA=%v, maxDiff=%g)", useAVX2FMA, maxDiff)
	})
}
