package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

// printMem 输出关键内存指标，便于按阶段定位增长来源。
// SEARCHD_MEM_GC=1 时先强制 GC，得到「存活堆」而不是含垃圾的堆。
func printMem(t *testing.T, label string) {
	t.Helper()
	if os.Getenv("SEARCHD_MEM_GC") == "1" {
		runtime.GC()
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	const mb = 1024 * 1024
	t.Logf("%-28s heap_alloc=%5.1fMB heap_inuse=%5.1fMB heap_sys=%5.1fMB sys=%5.1fMB gc=%d",
		label,
		float64(ms.HeapAlloc)/mb, float64(ms.HeapInuse)/mb,
		float64(ms.HeapSys)/mb, float64(ms.Sys)/mb, ms.NumGC)
}

func TestMemoryBreakdown(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过内存分解测试")
	}
	cfg := config.Default()
	cfg.Data.Path = filepath.Join(t.TempDir(), "data")
	cfg.Data.Sync = "never"
	cfg.Data.SegmentDocs = 10000
	cfg.Data.MergeFactor = 4
	cfg.Data.MergeMaxDocs = 40000
	cfg.Data.DocstoreCacheBytes = 32 << 20
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("mem", Schema{Dynamic: true, Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "zh"},
		{ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1, Analyzer: "zh"},
	}})
	if err != nil {
		t.Fatal(err)
	}

	printMem(t, "baseline(空)")

	words := []string{"国安", "民生", "经济", "发展", "城市", "科技", "教育", "文化"}
	next := 0
	nextDoc := func() Document {
		i := next
		next++
		title := words[i%len(words)] + " " + words[(i+3)%len(words)]
		content := make([]byte, 0, 400)
		for k := 0; k < 40; k++ {
			content = append(content, []byte(words[(i+k)%len(words)]+" ")...)
		}
		return Document{
			Key: fmt.Sprintf("k%d", i), URL: "u", Timestamp: int64(i),
			Fields: map[string][]string{"title": {title}, "content": {string(content)}},
		}
	}

	// rounds 可通过环境变量调整（默认 8，即 20 万篇），避免压测占满本机内存。
	rounds := 8
	if v := os.Getenv("SEARCHD_MEM_ROUNDS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			rounds = n
		}
	}
	for r := 0; r < rounds; r++ {
		for d := 0; d < 25000; d++ {
			if _, err := ix.UpsertDocument(nextDoc()); err != nil {
				t.Fatalf("写入失败: %v", err)
			}
		}
		printMem(t, fmt.Sprintf("写入 %dx25k(未落段)", r+1))
		if err := ix.Flush(); err != nil {
			t.Fatalf("flush 失败: %v", err)
		}
		ix.WaitMerge()
		printMem(t, fmt.Sprintf("flush %d 后", r+1))
	}

	st := ix.Stats()
	t.Logf("最终: docs=%d live=%d segments=%d", st.Docs, st.LiveDocs, st.Segments)

	// 搜索延迟：混合单词/双词查询，统计 P50/P95/P99。
	if os.Getenv("SEARCHD_MEM_SEARCH") == "1" {
		queries := []string{"国安", "民生", "经济", "国安 民生", "经济 发展", "科技"}
		lat := make([]time.Duration, 0, 600)
		ctx := context.Background()
		for round := 0; round < 100; round++ {
			for _, q := range queries {
				t0 := time.Now()
				res, err := ix.Search(ctx, SearchRequest{Query: q, Page: 1, Size: 10})
				if err != nil {
					t.Errorf("query %q 失败: %v", q, err)
					return
				}
				if res.Total == 0 {
					t.Errorf("query %q 无命中（语料应包含该词）", q)
				}
				lat = append(lat, time.Since(t0))
			}
		}
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		pick := func(p float64) float64 {
			return float64(lat[int(float64(len(lat)-1)*p)].Microseconds()) / 1000
		}
		t.Logf("搜索延迟: n=%d p50=%.2fms p95=%.2fms p99=%.2fms max=%.2fms",
			len(lat), pick(0.50), pick(0.95), pick(0.99),
			float64(lat[len(lat)-1].Microseconds())/1000)
	}
}
