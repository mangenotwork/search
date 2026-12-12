package engine

import (
	"context"
	"sort"
	tm "time"

	"github.com/mangenotwork/search/internal/segment"
)

// Warmup 预热索引：把 df 最高的若干个词在各段的倒排块读入缓存。
// 冷启动时首个查询可能耗时数百毫秒（磁盘冷 + 分析器初始化），
// 启动后异步跑一遍预热可显著降低首个查询延迟。
func (ix *Index) Warmup(ctx context.Context, topTerms int) (int, error) {
	if topTerms <= 0 {
		return 0, nil
	}
	ix.mu.RLock()
	closed := ix.closed
	segs := append([]*segment.SegmentReader(nil), ix.segments...)
	ix.mu.RUnlock()
	if closed {
		return 0, ErrIndexClosed
	}
	if len(segs) == 0 {
		return 0, nil
	}

	// 预热分析器：gse 中文词典加载约 200 MB、耗时可接近 1 秒，
	// 若留到首个查询才加载，会表现为「冷启动首查 1 秒」。
	reg := ix.fieldSnap.load()
	for _, id := range reg.defaults {
		if _, err := ix.analyzerFor(id); err != nil {
			return 0, err
		}
	}

	// 收集全段 term 统计，按 df 降序取前 topTerms 个。
	type termStat struct {
		fieldID uint16
		term    string
		df      uint32
	}
	stats := make([]termStat, 0, topTerms*8)
	for _, r := range segs {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		err := r.Terms().Iterate(func(info *segment.TermInfo) error {
			for _, f := range info.Fields {
				stats = append(stats, termStat{fieldID: f.FieldID, term: info.Term, df: f.DF})
			}
			return nil
		})
		if err != nil {
			return 0, err
		}
	}
	if len(stats) == 0 {
		return 0, nil
	}
	sort.Slice(stats, func(i, j int) bool {
		if stats[i].df != stats[j].df {
			return stats[i].df > stats[j].df
		}
		if stats[i].term != stats[j].term {
			return stats[i].term < stats[j].term
		}
		return stats[i].fieldID < stats[j].fieldID
	})
	if len(stats) > topTerms {
		stats = stats[:topTerms]
	}

	// 每个词只读开头若干个块：热词 df 可达数万，全量遍历会把预热变成大量无用 IO，
	// 而块缓存本身也装不下所有块。
	const postsPerTerm = 256
	count := 0
	for _, s := range stats {
		if err := ctx.Err(); err != nil {
			return count, err
		}
		for _, r := range segs {
			list, ok, err := r.List(s.fieldID, s.term)
			if err != nil || !ok {
				continue
			}
			seen := 0
			if err := list.ForEach(func(segment.Posting) bool {
				seen++
				return seen < postsPerTerm
			}); err != nil {
				return count, err
			}
		}
		count++
	}
	return count, nil
}

// WarmupAsync 在后台预热门词，返回完成信号（用于测试等待）。
func (ix *Index) WarmupAsync(topTerms int, timeout tm.Duration) <-chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		start := tm.Now()
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		defer cancel()
		n, err := ix.Warmup(ctx, topTerms)
		if err != nil {
			ix.log.Warn("预热未完成", "index", ix.name, "warmed", n,
				"elapsed_ms", tm.Since(start).Milliseconds(), "err", err)
			return
		}
		ix.log.Info("预热完成", "index", ix.name, "terms", n,
			"elapsed_ms", tm.Since(start).Milliseconds())
	}()
	return done
}
