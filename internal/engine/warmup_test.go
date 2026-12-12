package engine

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

func TestWarmupFillsCache(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"

	cfg.Data.MergeFactor = 4
	cfg.Search.WarmupTerms = 10
	cfg.Suggest.Enabled = false
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("warm", Schema{Dynamic: true, Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "en"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	// 写入足够多文档并落段（warmup 需要有段）。
	words := []string{"alpha", "beta", "gamma", "delta"}
	for i := 0; i < 300; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key:    fmt.Sprintf("k%d", i),
			Fields: map[string][]string{"title": {words[i%len(words)] + " shared"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	if ix.Stats().Segments == 0 {
		t.Fatal("应有段可用于预热")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	n, err := ix.Warmup(ctx, 5)
	if err != nil {
		t.Fatalf("预热失败: %v", err)
	}
	if n == 0 {
		t.Fatal("预热不应为 0 个词")
	}

	// 预热后查询仍然正确。
	res, err := ix.Search(ctx, SearchRequest{Query: "shared", Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total == 0 {
		t.Fatal("预热后查询应有命中")
	}
}

func TestWarmupZeroIsNoop(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Suggest.Enabled = false
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("noop", Schema{Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Weight: 1, Analyzer: "keyword"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := ix.Warmup(context.Background(), 0); n != 0 || err != nil {
		t.Fatalf("topTerms=0 应直接返回 0: n=%d err=%v", n, err)
	}
}

func TestWarmupAsyncSignals(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"

	cfg.Suggest.Enabled = false
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("async", Schema{Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Weight: 1, Analyzer: "keyword"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 120; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key:    fmt.Sprintf("k%d", i),
			Fields: map[string][]string{"title": {"common"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	done := ix.WarmupAsync(5, 30*time.Second)
	select {
	case <-done:
	case <-time.After(40 * time.Second):
		t.Fatal("预热超时未完成")
	}
}
