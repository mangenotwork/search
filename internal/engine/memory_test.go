package engine

import (
	"fmt"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

// printMem 输出关键内存指标，便于按阶段定位增长来源。
func printMem(t *testing.T, label string) {
	t.Helper()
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

	const rounds = 20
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
}
