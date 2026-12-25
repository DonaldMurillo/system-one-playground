//go:build amd64

package sosgguf

var useAVX2FMA = cpuidAVX2FMA()

//go:noescape
func cpuidAVX2FMA() bool

//go:noescape
func dotQ4RowAVX2(rowPtr *byte, xPtr *float32, nBlocks int, f16Tbl *float32) float32

//go:noescape
func dotQ4TwoRowsAVX2(row0Ptr, row1Ptr *byte, xPtr *float32, nBlocks int, f16Tbl *float32) (r0, r1 float32)

//go:noescape
func dotQ8RowAVX2(rowPtr *byte, xPtr *float32, nBlocks int, f16Tbl *float32) float32

func matVecQ4RangeFast(dst []float32, mat q8Matrix, x []float32, startRow, endRow int) {
	if !useAVX2FMA || mat.cols == 0 {
		matVecQ4RangePure(dst, mat, x, startRow, endRow)
		return
	}
	nBlocks := mat.cols / q4BlockSize
	rowBytes := mat.rowBytes
	data := mat.data
	xPtr := &x[0]
	tblPtr := &f16ToF32Table[0]
	r := startRow
	for ; r+1 < endRow; r += 2 {
		off := r * rowBytes
		dst[r], dst[r+1] = dotQ4TwoRowsAVX2(&data[off], &data[off+rowBytes], xPtr, nBlocks, tblPtr)
	}
	if r < endRow {
		dst[r] = dotQ4RowAVX2(&data[r*rowBytes], xPtr, nBlocks, tblPtr)
	}
}

func matVecQ8RangeFast(dst []float32, mat q8Matrix, x []float32, startRow, endRow int) {
	if !useAVX2FMA || mat.cols == 0 {
		matVecQ8RangePure(dst, mat, x, startRow, endRow)
		return
	}
	nBlocks := mat.cols / q8BlockSize
	rowBytes := mat.rowBytes
	data := mat.data
	xPtr := &x[0]
	tblPtr := &f16ToF32Table[0]
	for r := startRow; r < endRow; r++ {
		dst[r] = dotQ8RowAVX2(&data[r*rowBytes], xPtr, nBlocks, tblPtr)
	}
}
