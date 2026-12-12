package engine

import "sync"

// searchBuf 是查询期复用的分数/频次缓冲。
// 1M 文档时每个查询需要 scores 8MB + freqs 4MB，若每次分配会造成巨大 GC 压力
// （实测 1M 语料 500 次查询累计分配 193GB）。池化后只保留一份大缓冲。
type searchBuf struct {
	scores []float64
	freqs  []uint32
}

var searchBufPool = sync.Pool{
	New: func() any { return &searchBuf{} },
}

// getSearchBuf 返回长度至少 n 的缓冲，并把使用区间清零。
func getSearchBuf(n int) *searchBuf {
	b := searchBufPool.Get().(*searchBuf)
	if cap(b.scores) < n {
		b.scores = make([]float64, n)
		b.freqs = make([]uint32, n)
	} else {
		b.scores = b.scores[:n]
		b.freqs = b.freqs[:n]
		clear(b.scores)
		clear(b.freqs)
	}
	return b
}

func putSearchBuf(b *searchBuf) {
	if b == nil {
		return
	}
	// 过大（超过 200 万篇）的缓冲不回收，避免长期占用内存。
	if cap(b.scores) > 2_000_000 {
		return
	}
	searchBufPool.Put(b)
}

// bitsetPool 复用位图底层数组。
var bitsetPool = sync.Pool{
	New: func() any { return &bitset{} },
}

func acquireBitset(n int) *bitset {
	b := bitsetPool.Get().(*bitset)
	words := (n + 63) / 64
	if cap(b.words) < words {
		b.words = make([]uint64, words)
	} else {
		b.words = b.words[:words]
		clear(b.words)
	}
	return b
}

func releaseBitset(b *bitset) {
	if b == nil {
		return
	}
	if cap(b.words) > 64*1024 { // 超过约 50 万篇的位图不回收
		return
	}
	bitsetPool.Put(b)
}
