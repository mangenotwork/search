package engine

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

func rebuildTestIndex(t *testing.T, docCount int) (*Engine, *Index) {
	t.Helper()
	return rebuildTestIndexWithKeys(t, docCount, func(i int) string {
		return fmt.Sprintf("k%05d", i)
	})
}

// rebuildTestIndexWithKeys 允许自定义 key 生成器：非顺序 key 用于验证
// 「按 key 排序重建」后 version 仍与文档对齐（回归：曾因只排文档不排 version 丢文档）。
func rebuildTestIndexWithKeys(t *testing.T, docCount int, keyOf func(int) string) (*Engine, *Index) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Data.SegmentDocs = 1000
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { eng.Close() })
	ix, err := eng.CreateIndexWithSchema("rb", Schema{Dynamic: true, Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "en"},
		{ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1, Analyzer: "en"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < docCount; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key: keyOf(i),
			URL: fmt.Sprintf("u/%d", i),
			Fields: map[string][]string{
				"title":   {fmt.Sprintf("title word%d common", i%50)},
				"content": {fmt.Sprintf("content body%d common shared", i%30)},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	return eng, ix
}

func TestRebuildKeepsQueryAndData(t *testing.T) {
	eng, ix := rebuildTestIndex(t, 2500)
	defer func() { _ = eng.Close() }()

	before, err := ix.Search(context.Background(), SearchRequest{Query: "common", Page: 1, Size: 5})
	if err != nil {
		t.Fatal(err)
	}
	if before.Total == 0 {
		t.Fatal("重建前应有命中")
	}
	beforeKeys := make([]string, 0, len(before.Hits))
	for _, h := range before.Hits {
		beforeKeys = append(beforeKeys, h.Key)
	}

	if err := ix.Rebuild(); err != nil {
		t.Fatalf("重建失败: %v", err)
	}

	after, err := ix.Search(context.Background(), SearchRequest{Query: "common", Page: 1, Size: 5})
	if err != nil {
		t.Fatal(err)
	}
	if after.Total != before.Total {
		t.Fatalf("重建后 total 变化: %d -> %d", before.Total, after.Total)
	}
	if len(after.Hits) != len(beforeKeys) {
		t.Fatalf("重建后命中数变化: %d -> %d", len(beforeKeys), len(after.Hits))
	}
	for i := range beforeKeys {
		if after.Hits[i].Key != beforeKeys[i] {
			t.Fatalf("第 %d 条命中变化: %s -> %s", i, beforeKeys[i], after.Hits[i].Key)
		}
	}
	// 重建后只剩一个段，且 stored 原文仍可读。
	st := ix.Stats()
	if st.Segments != 1 {
		t.Fatalf("重建后应有 1 个段，实际 %d", st.Segments)
	}
	doc, err := ix.GetDoc("k00007")
	if err != nil {
		t.Fatalf("重建后取文档失败: %v", err)
	}
	if doc.Fields["title"][0] != "title word7 common" {
		t.Fatalf("stored 原文被破坏: %v", doc.Fields["title"])
	}
}

func TestRebuildQueryableWhileRunning(t *testing.T) {
	eng, ix := rebuildTestIndex(t, 6000)
	defer func() { _ = eng.Close() }()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	var queries int64
	var firstErr error
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			res, err := ix.Search(context.Background(), SearchRequest{Query: "common", Page: 1, Size: 3})
			if err != nil {
				if firstErr == nil {
					firstErr = err
				}
				return
			}
			if res.Total == 0 {
				if firstErr == nil {
					firstErr = fmt.Errorf("重建期间查询无命中")
				}
				return
			}
			queries++
		}
	}()

	if err := ix.Rebuild(); err != nil {
		close(stop)
		wg.Wait()
		t.Fatalf("重建失败: %v", err)
	}
	close(stop)
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("重建期间查询出错: %v", firstErr)
	}
	if queries == 0 {
		t.Fatal("重建期间未能执行任何查询（说明全程持锁）")
	}
	t.Logf("重建期间完成查询 %d 次", queries)
}

func TestRebuildKeepsDocsWrittenDuringRebuild(t *testing.T) {
	eng, ix := rebuildTestIndex(t, 2000)
	defer func() { _ = eng.Close() }()

	// 重建期间写入的新文档必须保留。
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			_, _ = ix.UpsertDocument(Document{
				Key:    fmt.Sprintf("new%02d", i),
				Fields: map[string][]string{"title": {"fresh common"}},
			})
			time.Sleep(2 * time.Millisecond)
		}
	}()

	if err := ix.Rebuild(); err != nil {
		wg.Wait()
		t.Fatalf("重建失败: %v", err)
	}
	wg.Wait()

	res, err := ix.Search(context.Background(), SearchRequest{Query: "fresh", Page: 1, Size: 25})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 20 {
		t.Fatalf("重建期间写入的文档丢失: total=%d（期望 20）", res.Total)
	}
	for i := 0; i < 20; i++ {
		if _, err := ix.GetDoc(fmt.Sprintf("new%02d", i)); err != nil {
			t.Fatalf("重建期间写入的文档不可读: new%02d", i)
		}
	}
}

func TestRebuildRequiresStoredFields(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("nostore", Schema{Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: false, Weight: 1, Analyzer: "en"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Rebuild(); err == nil {
		t.Fatal("未存储字段应拒绝重建")
	}
}

func TestRebuildEmptyIndex(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("empty", Schema{Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Weight: 1, Analyzer: "en"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Rebuild(); err != nil {
		t.Fatalf("空索引重建应成功: %v", err)
	}
}

func TestRebuildWithNonSequentialKeys(t *testing.T) {
	// key 与写入顺序不同：重建内部按 key 排序，version 必须跟着对齐，否则会误删文档。
	_, ix := rebuildTestIndexWithKeys(t, 3000, func(i int) string {
		return fmt.Sprintf("doc-%06d", (i*7919)%100003)
	})
	defer func() { _ = ix.Close() }()

	before, err := ix.Search(context.Background(), SearchRequest{Query: "common", Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if before.Total == 0 {
		t.Fatal("重建前应有命中")
	}

	if err := ix.Rebuild(); err != nil {
		t.Fatalf("重建失败: %v", err)
	}

	after, err := ix.Search(context.Background(), SearchRequest{Query: "common", Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if after.Total != before.Total {
		t.Fatalf("非顺序 key 重建后 total 变化: %d -> %d", before.Total, after.Total)
	}
	st := ix.Stats()
	if st.LiveDocs != st.Docs {
		t.Fatalf("重建后不应丢文档: docs=%d live=%d", st.Docs, st.LiveDocs)
	}
}

// iDiv 保证 key 生成器落在文档数量范围内（避免取模为 0）。
func iDiv(n int) int {
	if n <= 0 {
		return 1
	}
	return n
}

// TestRebuildProducesSegmentFromMemtable 回归：文档只在内存表时，重建必须先落段再重建，
// 否则重建会成为空操作（API 返回成功但没有产出任何段）。
func TestRebuildProducesSegmentFromMemtable(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("mem", Schema{Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 1, Analyzer: "en"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key:    fmt.Sprintf("k%02d", i),
			Fields: map[string][]string{"title": {"hello world"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	// 此时全部文档都在内存表，没有任何段。
	if got := ix.Stats().Segments; got != 0 {
		t.Fatalf("前置条件不符，段数应为 0，实际 %d", got)
	}
	if err := ix.Rebuild(); err != nil {
		t.Fatalf("重建失败: %v", err)
	}
	st := ix.Stats()
	if st.Segments == 0 {
		t.Fatal("重建后应产出段（内存表需先落段）")
	}
	if st.MemDocs != 0 {
		t.Fatalf("重建后内存表应为空，实际 %d", st.MemDocs)
	}
	res, err := ix.Search(context.Background(), SearchRequest{Query: "hello", Page: 1, Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total != 50 {
		t.Fatalf("重建后命中数不符: %d", res.Total)
	}
}
