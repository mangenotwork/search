package segment

import (
	"encoding/binary"
	"fmt"
	"math/bits"
	"os"
)

// LiveBitmap 是段内文档的存活位图（1 = live）。
type LiveBitmap struct {
	n    uint32
	bits []uint64
}

// NewLiveBitmap 创建全 1 位图（maxDoc 篇全部存活）。
func NewLiveBitmap(n uint32) *LiveBitmap {
	words := (n + 63) / 64
	b := &LiveBitmap{n: n, bits: make([]uint64, words)}
	for i := uint32(0); i < n; i++ {
		b.Set(i)
	}
	return b
}

// Len 返回位图覆盖的文档数。
func (b *LiveBitmap) Len() uint32 { return b.n }

// Get 返回 localDocId 是否存活。
func (b *LiveBitmap) Get(local uint32) bool {
	if local >= b.n {
		return false
	}
	return b.bits[local/64]&(1<<(local%64)) != 0
}

// Set 置位。
func (b *LiveBitmap) Set(local uint32) {
	if local >= b.n {
		return
	}
	b.bits[local/64] |= 1 << (local % 64)
}

// Clear 清位（删除/覆盖）。
func (b *LiveBitmap) Clear(local uint32) {
	if local >= b.n {
		return
	}
	b.bits[local/64] &^= 1 << (local % 64)
}

// Count 返回存活文档数。
func (b *LiveBitmap) Count() uint32 {
	var c uint32
	for _, w := range b.bits {
		c += uint32(bits.OnesCount64(w))
	}
	return c
}

// Write 写入 live.dat：n(4) + words(8×N)。
func (b *LiveBitmap) Write(path string) error {
	buf := make([]byte, 4+len(b.bits)*8)
	binary.LittleEndian.PutUint32(buf[0:4], b.n)
	for i, w := range b.bits {
		binary.LittleEndian.PutUint64(buf[4+i*8:], w)
	}
	if err := os.WriteFile(path, buf, 0o644); err != nil {
		return fmt.Errorf("写入 live.dat 失败: %w", err)
	}
	return nil
}

// OpenLiveBitmap 读取 live.dat。
func OpenLiveBitmap(path string) (*LiveBitmap, error) {
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 live.dat 失败: %w", err)
	}
	if len(buf) < 4 {
		return nil, fmt.Errorf("live.dat 过短")
	}
	n := binary.LittleEndian.Uint32(buf[0:4])
	words := (n + 63) / 64
	if len(buf) != 4+int(words)*8 {
		return nil, fmt.Errorf("live.dat 长度不符: %d（期望 %d）", len(buf), 4+int(words)*8)
	}
	b := &LiveBitmap{n: n, bits: make([]uint64, words)}
	for i := range b.bits {
		b.bits[i] = binary.LittleEndian.Uint64(buf[4+i*8:])
	}
	return b, nil
}
