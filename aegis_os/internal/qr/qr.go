// Package qr generates ISO 18004 QR Code bit matrices (Versions 1-4, EC Level M, Byte mode).
package qr

import "errors"

type verSpec struct {
	version    int
	size       int
	blocks     int
	dataPerBlk int
	eccPerBlk  int
	align      []int
}

var specs = []verSpec{
	{version: 1, size: 21, blocks: 1, dataPerBlk: 16, eccPerBlk: 10, align: nil},
	{version: 2, size: 25, blocks: 1, dataPerBlk: 28, eccPerBlk: 16, align: []int{6, 18}},
	{version: 3, size: 29, blocks: 1, dataPerBlk: 44, eccPerBlk: 26, align: []int{6, 22}},
	{version: 4, size: 33, blocks: 2, dataPerBlk: 32, eccPerBlk: 18, align: []int{6, 26}},
}

// Encode encodes text into an ISO QR matrix (size x size) returning row-major '1'/'0' bits.
func Encode(text string) (size int, bits string, err error) {
	payload := []byte(text)
	var chosen *verSpec
	for i := range specs {
		totalData := specs[i].blocks * specs[i].dataPerBlk
		// 4-bit mode + 8-bit length + 8*N payload bits (fits versions 1-9 byte mode)
		if 2+len(payload) <= totalData {
			chosen = &specs[i]
			break
		}
	}
	if chosen == nil {
		return 0, "", errors.New("qr payload too long for versions 1-4")
	}

	codewords := buildCodewords(payload, *chosen)
	mat, fixed := initFunctionPatterns(chosen.size, chosen.align)
	placeDataBits(mat, fixed, chosen.size, codewords)

	bestMask := 0
	bestPenalty := 1 << 30
	var bestMat [][]bool
	for mask := 0; mask < 8; mask++ {
		cand := cloneMatrix(mat)
		applyMask(cand, fixed, chosen.size, mask)
		writeFormatBits(cand, chosen.size, 0, mask) // EC level M = 00
		p := penaltyScore(cand, chosen.size)
		if p < bestPenalty {
			bestPenalty = p
			bestMask = mask
			bestMat = cand
		}
	}
	_ = bestMask

	out := make([]byte, chosen.size*chosen.size)
	idx := 0
	for y := 0; y < chosen.size; y++ {
		for x := 0; x < chosen.size; x++ {
			if bestMat[y][x] {
				out[idx] = '1'
			} else {
				out[idx] = '0'
			}
			idx++
		}
	}
	return chosen.size, string(out), nil
}

func buildCodewords(payload []byte, s verSpec) []byte {
	totalData := s.blocks * s.dataPerBlk
	bitBuf := make([]bool, 0, totalData*8)
	appendBits := func(val, n int) {
		for i := n - 1; i >= 0; i-- {
			bitBuf = append(bitBuf, ((val>>i)&1) == 1)
		}
	}
	appendBits(0b0100, 4) // Byte mode
	appendBits(len(payload), 8)
	for _, b := range payload {
		appendBits(int(b), 8)
	}
	for i := 0; i < 4 && len(bitBuf) < totalData*8; i++ {
		bitBuf = append(bitBuf, false)
	}
	for len(bitBuf)%8 != 0 {
		bitBuf = append(bitBuf, false)
	}
	data := make([]byte, 0, totalData)
	for i := 0; i < len(bitBuf); i += 8 {
		var v byte
		for j := 0; j < 8; j++ {
			v = (v << 1)
			if bitBuf[i+j] {
				v |= 1
			}
		}
		data = append(data, v)
	}
	pad := []byte{0xEC, 0x11}
	for pi := 0; len(data) < totalData; pi++ {
		data = append(data, pad[pi%2])
	}

	gen := rsGenerator(s.eccPerBlk)
	dataBlocks := make([][]byte, s.blocks)
	eccBlocks := make([][]byte, s.blocks)
	for b := 0; b < s.blocks; b++ {
		blk := data[b*s.dataPerBlk : (b+1)*s.dataPerBlk]
		dataBlocks[b] = blk
		eccBlocks[b] = rsRemainder(blk, gen)
	}

	out := make([]byte, 0, totalData+s.blocks*s.eccPerBlk)
	for i := 0; i < s.dataPerBlk; i++ {
		for b := 0; b < s.blocks; b++ {
			out = append(out, dataBlocks[b][i])
		}
	}
	for i := 0; i < s.eccPerBlk; i++ {
		for b := 0; b < s.blocks; b++ {
			out = append(out, eccBlocks[b][i])
		}
	}
	return out
}

func gfMul(a, b byte) byte {
	var r byte
	for i := 0; i < 8; i++ {
		if (b & 1) != 0 {
			r ^= a
		}
		hi := (a & 0x80) != 0
		a <<= 1
		if hi {
			a ^= 0x1D // x^8 + x^4 + x^3 + x^2 + 1
		}
		b >>= 1
	}
	return r
}

func rsGenerator(deg int) []byte {
	res := make([]byte, deg)
	res[deg-1] = 1
	var root byte = 1
	for i := 0; i < deg; i++ {
		for j := 0; j < deg; j++ {
			res[j] = gfMul(res[j], root)
			if j+1 < deg {
				res[j] ^= res[j+1]
			}
		}
		root = gfMul(root, 0x02)
	}
	return res
}

func rsRemainder(data, gen []byte) []byte {
	rem := make([]byte, len(gen))
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[len(rem)-1] = 0
		for i, g := range gen {
			rem[i] ^= gfMul(g, factor)
		}
	}
	return rem
}

func initFunctionPatterns(size int, align []int) ([][]bool, [][]bool) {
	mat := make([][]bool, size)
	fixed := make([][]bool, size)
	for y := 0; y < size; y++ {
		mat[y] = make([]bool, size)
		fixed[y] = make([]bool, size)
	}
	setMod := func(x, y int, v bool) {
		if x >= 0 && x < size && y >= 0 && y < size {
			mat[y][x] = v
			fixed[y][x] = true
		}
	}

	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				dist := maxAbs(dx, dy)
				setMod(cx+dx, cy+dy, dist != 2 && dist != 4)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)

	// Timing patterns
	for i := 8; i < size-8; i++ {
		setMod(i, 6, i%2 == 0)
		setMod(6, i, i%2 == 0)
	}

	// Alignment patterns
	for _, cy := range align {
		for _, cx := range align {
			if fixed[cy][cx] {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					setMod(cx+dx, cy+dy, maxAbs(dx, dy) != 1)
				}
			}
		}
	}

	// Format areas reserved as fixed (written later per mask)
	for i := 0; i <= 8; i++ {
		if i != 6 {
			fixed[8][i] = true
			fixed[i][8] = true
		}
	}
	for i := size - 8; i < size; i++ {
		fixed[8][i] = true
	}
	for i := size - 7; i < size; i++ {
		fixed[i][8] = true
	}
	setMod(8, size-8, true) // Dark module
	return mat, fixed
}

func placeDataBits(mat, fixed [][]bool, size int, codewords []byte) {
	bitIdx := 0
	totalBits := len(codewords) * 8
	nextBit := func() bool {
		if bitIdx >= totalBits {
			return false
		}
		v := ((codewords[bitIdx>>3] >> uint(7-(bitIdx&7))) & 1) == 1
		bitIdx++
		return v
	}

	up := true
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		for vert := 0; vert < size; vert++ {
			y := vert
			if up {
				y = size - 1 - vert
			}
			for dx := 0; dx < 2; dx++ {
				x := right - dx
				if !fixed[y][x] {
					mat[y][x] = nextBit()
				}
			}
		}
		up = !up
	}
}

func applyMask(mat, fixed [][]bool, size, mask int) {
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			if fixed[y][x] {
				continue
			}
			var inv bool
			switch mask {
			case 0:
				inv = (x+y)%2 == 0
			case 1:
				inv = y%2 == 0
			case 2:
				inv = x%3 == 0
			case 3:
				inv = (x+y)%3 == 0
			case 4:
				inv = (y/2+x/3)%2 == 0
			case 5:
				inv = (x*y)%2+(x*y)%3 == 0
			case 6:
				inv = ((x*y)%2+(x*y)%3)%2 == 0
			case 7:
				inv = ((x+y)%2+(x*y)%3)%2 == 0
			}
			if inv {
				mat[y][x] = !mat[y][x]
			}
		}
	}
}

func writeFormatBits(mat [][]bool, size, ecLevelBits, mask int) {
	data := (ecLevelBits << 3) | mask
	rem := data
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ (((rem >> 9) & 1) * 0x537)
	}
	bits := ((data << 10) | rem) ^ 0x5412

	for i := 0; i <= 5; i++ {
		mat[8][i] = ((bits >> uint(14-i)) & 1) == 1
	}
	mat[8][7] = ((bits >> 8) & 1) == 1
	mat[8][8] = ((bits >> 7) & 1) == 1
	mat[7][8] = ((bits >> 6) & 1) == 1
	for i := 9; i < 15; i++ {
		mat[14-i][8] = ((bits >> uint(14-i)) & 1) == 1
	}
	for i := 0; i < 8; i++ {
		mat[8][size-1-i] = ((bits >> uint(i)) & 1) == 1
	}
	for i := 8; i < 15; i++ {
		mat[size-15+i][8] = ((bits >> uint(i)) & 1) == 1
	}
}

func penaltyScore(mat [][]bool, size int) int {
	pen := 0
	// Rule 1: 5+ adjacent same-color modules in row/col
	for y := 0; y < size; y++ {
		run := 1
		for x := 1; x < size; x++ {
			if mat[y][x] == mat[y][x-1] {
				run++
				if run == 5 {
					pen += 3
				} else if run > 5 {
					pen++
				}
			} else {
				run = 1
			}
		}
	}
	for x := 0; x < size; x++ {
		run := 1
		for y := 1; y < size; y++ {
			if mat[y][x] == mat[y-1][x] {
				run++
				if run == 5 {
					pen += 3
				} else if run > 5 {
					pen++
				}
			} else {
				run = 1
			}
		}
	}
	// Rule 2: 2x2 blocks
	for y := 0; y < size-1; y++ {
		for x := 0; x < size-1; x++ {
			c := mat[y][x]
			if mat[y][x+1] == c && mat[y+1][x] == c && mat[y+1][x+1] == c {
				pen += 3
			}
		}
	}
	return pen
}

func cloneMatrix(m [][]bool) [][]bool {
	c := make([][]bool, len(m))
	for i := range m {
		c[i] = append([]bool(nil), m[i]...)
	}
	return c
}

func maxAbs(a, b int) int {
	if a < 0 {
		a = -a
	}
	if b < 0 {
		b = -b
	}
	if a > b {
		return a
	}
	return b
}
