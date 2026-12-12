package segment

import (
	"fmt"
	"math/bits"
)

// bitWidth 返回无符号值的打包位宽（范围 1..32）。
func bitWidth(max uint32) uint8 {
	if max == 0 {
		return 1
	}
	return uint8(bits.Len32(max))
}

// PackBits 把 n 个值按 width 位宽（LSB first）打包。
func PackBits(values []uint32, width uint8) []byte {
	if width == 0 {
		width = 1
	}
	need := (len(values)*int(width) + 7) / 8
	out := make([]byte, need)
	for i, v := range values {
		base := i * int(width)
		for b := 0; b < int(width); b++ {
			if v&(1<<uint(b)) == 0 {
				continue
			}
			pos := base + b
			out[pos/8] |= 1 << uint(pos%8)
		}
	}
	return out
}

// UnpackBits 解包 n 个 width 位的值。
// 按 64 位字批量提取（比逐 bit 循环快一个数量级，是打分热路径）。
func UnpackBits(data []byte, n int, width uint8) ([]uint32, error) {
	if width == 0 {
		width = 1
	}
	if width > 32 {
		return nil, fmt.Errorf("位宽非法: %d", width)
	}
	if n < 0 || n > 1<<24 {
		return nil, fmt.Errorf("数量非法: %d", n)
	}
	need := (n*int(width) + 7) / 8
	if len(data) < need {
		return nil, fmt.Errorf("数据不足: 需要 %d 字节，实际 %d", need, len(data))
	}
	if n == 0 {
		return nil, nil
	}

	// 把字节流拼成 64 位字（末尾不足补零），避免非对齐读取。
	nWords := (need + 7) / 8
	words := make([]uint64, nWords)
	for i := 0; i < need; i++ {
		words[i/8] |= uint64(data[i]) << uint((i%8)*8)
	}

	mask := uint64(1)<<width - 1
	out := make([]uint32, n)
	w := uint64(width)
	for i := 0; i < n; i++ {
		bitPos := uint64(i) * w
		wordIdx := bitPos >> 6
		shift := bitPos & 63
		v := words[wordIdx] >> shift
		if shift+w > 64 && int(wordIdx)+1 < len(words) {
			v |= words[wordIdx+1] << (64 - shift)
		}
		out[i] = uint32(v & mask)
	}
	return out, nil
}
