//go:build !amd64

package sosgguf

const useAVX2FMA = false

func matVecQ4RangeFast(dst []float32, mat q8Matrix, x []float32, startRow, endRow int) {
	matVecQ4RangePure(dst, mat, x, startRow, endRow)
}

func matVecQ8RangeFast(dst []float32, mat q8Matrix, x []float32, startRow, endRow int) {
	matVecQ8RangePure(dst, mat, x, startRow, endRow)
}
