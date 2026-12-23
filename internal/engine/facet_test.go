package engine

import (
	"errors"
	"fmt"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/facet"
	"github.com/mangenotwork/search/internal/segment"
)

// aggIndex 建一个带标签/分类字段的索引：tags 是否进倒排由 indexed 决定。
func aggIndex(t *testing.T, tagsIndexed bool) (*Engine, *Index) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	cfg.AutoTags.Enabled = false
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ix, err := eng.CreateIndexWithSchema("agg", Schema{
		Dynamic: true,
		Fields: []segment.FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Analyzer: "zh"},
			{ID: 2, Name: "tags", Index: tagsIndexed, Store: true, MultiValue: true, Analyzer: "keyword"},
			{ID: 3, Name: "tags_copy", Index: false, Store: true, MultiValue: true, Analyzer: "keyword"},
			{ID: 4, Name: "category", Index: true, Store: true, Analyzer: "keyword"},
			{ID: 5, Name: "hidden", Index: true, Store: false, Analyzer: "keyword"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix
}

// seedAggDocs 写 5 篇：d1/d2 先落段，d3/d4/d5 留在内存表，覆盖两条统计路径。
// tags_copy 与 tags 内容一致，用来对比「倒排快路径」与「原文扫描」的口径。
func seedAggDocs(t *testing.T, ix *Index) {
	t.Helper()
	docs := []struct {
		key      string
		tags     []string
		category string
	}{{"d1", []string{"Go", "索引"}, "tech"},
		{"d2", []string{"Go"}, "tech"},
		{"d3", []string{"Rust"}, "life"},
		{"d4", []string{"Go", "Rust"}, "life"},
		{"d5", nil, "life"},
	}
	for i, d := range docs {
		fields := map[string][]string{"title": {fmt.Sprintf("文档 %d", i)}, "category": {d.category}}
		if len(d.tags) > 0 {
			fields["tags"] = d.tags
			fields["tags_copy"] = d.tags
		}
		if _, err := ix.UpsertDocument(Document{Key: d.key, Fields: fields}); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := ix.Flush(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestAggregateFastPathCounts(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)

	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "index" {
		t.Fatalf("tags 已进倒排时应走倒排快路径，实际 source=%q", res.Source)
	}
	if res.Docs != 5 {
		t.Fatalf("存活文档数应为 5，实际 %d", res.Docs)
	}
	want := map[string]uint32{"Go": 3, "Rust": 2, "索引": 1}
	got := res.Values["tags"]
	if len(got) != len(want) {
		t.Fatalf("标签集合不符: got %v want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("标签 %q 计数应为 %d，实际 %d（全量 %v）", k, v, got[k], got)
		}
	}
}

func TestAggregateScanPathMatchesPostings(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)

	fast, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags_copy"}})
	if err != nil {
		t.Fatal(err)
	}
	if fast.Source != "scan" {
		t.Fatalf("tags_copy 未进倒排，应走扫描路径，实际 %q", fast.Source)
	}
	// 同一个字段在两种数据来源（段 + memtable）上都要统计到。
	want := map[string]uint32{"Go": 3, "Rust": 2, "索引": 1}
	for k, v := range want {
		if fast.Values["tags_copy"][k] != v {
			t.Fatalf("扫描路径 %q 应为 %d，实际 %d", k, v, fast.Values["tags_copy"][k])
		}
	}
	if fast.Docs != 5 {
		t.Fatalf("扫描路径 docs 应为 5，实际 %d", fast.Docs)
	}
}

func TestAggregateDeletionExcludesDocs(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)

	if _, err := ix.Delete("d1"); err != nil {
		t.Fatal(err)
	}
	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Docs != 4 {
		t.Fatalf("删除后存活文档应为 4，实际 %d", res.Docs)
	}
	if res.Values["tags"]["索引"] != 0 {
		t.Fatalf("只出现在已删文档的标签不应计入: %v", res.Values["tags"])
	}
	if res.Values["tags"]["Go"] != 2 {
		t.Fatalf("删除 d1 后 Go 应为 2，实际 %d", res.Values["tags"]["Go"])
	}
}

func TestAggregateGroupBy(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)

	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}, GroupBy: "category"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Source != "scan" {
		t.Fatalf("分组统计需要共现，应走扫描路径，实际 %q", res.Source)
	}
	if res.GroupDocs["tech"] != 2 || res.GroupDocs["life"] != 3 {
		t.Fatalf("分组文档数不符: %v", res.GroupDocs)
	}
	if res.GroupValues["tech"]["tags"]["Go"] != 2 {
		t.Fatalf("tech 组 Go 应为 2，实际 %v", res.GroupValues["tech"])
	}
	if res.GroupValues["life"]["tags"]["Rust"] != 2 {
		t.Fatalf("life 组 Rust 应为 2，实际 %v", res.GroupValues["life"])
	}
}

func TestAggregateDedupesRepeatedValues(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	if _, err := ix.UpsertDocument(Document{
		Key: "dup",
		Fields: map[string][]string{
			"title": {"重复值"}, "tags": {"Go", "Go", "Go"}, "tags_copy": {"Go", "Go"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags", "tags_copy"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Values["tags"]["Go"] != 1 || res.Values["tags_copy"]["Go"] != 1 {
		t.Fatalf("同一文档内重复值应只计 1 次: tags=%v copy=%v", res.Values["tags"], res.Values["tags_copy"])
	}
	if res.Docs != 1 {
		t.Fatalf("docs 应为 1，实际 %d", res.Docs)
	}
}

func TestAggregateCacheInvalidatedByWrite(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)

	r1, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if r1.CacheHit {
		t.Fatal("首次聚合不应命中缓存")
	}
	r2, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if !r2.CacheHit {
		t.Fatal("第二次相同聚合应命中缓存")
	}
	if _, err := ix.UpsertDocument(Document{
		Key: "d6", Fields: map[string][]string{"title": {"新文档"}, "tags": {"Go", "Go"}, "tags_copy": {"Go"}},
	}); err != nil {
		t.Fatal(err)
	}
	r3, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	if r3.CacheHit {
		t.Fatal("写入后缓存应失效")
	}
	if r3.Values["tags"]["Go"] != 4 {
		t.Fatalf("写入后 Go 应为 4，实际 %d", r3.Values["tags"]["Go"])
	}
}

func TestAggregatePartialScan(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	ix.cfg.Facets.MaxScanDocs = 2
	seedAggDocs(t, ix)

	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags_copy"}})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Partial {
		t.Fatalf("超过 max_scan_docs 时应标记 partial，实际 docs=%d", res.Docs)
	}
	if res.Docs != 2 {
		t.Fatalf("截断后 docs 应为 2，实际 %d", res.Docs)
	}
}

func TestAggregateValidation(t *testing.T) {
	eng, ix := aggIndex(t, false)
	defer func() { _ = eng.Close() }()

	cases := []struct {
		name string
		req  AggregateRequest
	}{
		{"空字段", AggregateRequest{}},
		{"未知字段", AggregateRequest{Fields: []string{"no_such"}}},
		{"非 keyword 字段", AggregateRequest{Fields: []string{"title"}}},
		{"分组字段未知", AggregateRequest{Fields: []string{"tags"}, GroupBy: "no_such"}},
		{"分组字段非 keyword", AggregateRequest{Fields: []string{"tags"}, GroupBy: "title"}},
		{"分组字段未存储", AggregateRequest{Fields: []string{"tags"}, GroupBy: "hidden"}},
	}
	for _, tc := range cases {
		_, err := ix.Aggregate(tc.req)
		if err == nil {
			t.Fatalf("%s: 期望错误，实际成功", tc.name)
		}
		if !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("%s: 期望 ErrInvalidArgument，实际 %v", tc.name, err)
		}
	}
	// keyword + 已进倒排 + 未存储 → 允许走倒排快路径。
	if _, err := ix.Aggregate(AggregateRequest{Fields: []string{"hidden"}}); err != nil {
		t.Fatalf("keyword 已进倒排的字段应支持聚合: %v", err)
	}
}

// 确保 facet 包的排序口径与引擎返回的原始计数配合正确。
func TestAggregateTopNSorting(t *testing.T) {
	eng, ix := aggIndex(t, true)
	defer func() { _ = eng.Close() }()
	seedAggDocs(t, ix)
	res, err := ix.Aggregate(AggregateRequest{Fields: []string{"tags"}})
	if err != nil {
		t.Fatal(err)
	}
	items, total := facet.TopN(res.Values["tags"], 2, 1, false)
	if total != 3 || len(items) != 2 {
		t.Fatalf("total/len 不符: total=%d items=%v", total, items)
	}
	if items[0].Value != "Go" || items[0].Count != 3 || items[1].Value != "Rust" {
		t.Fatalf("Top2 排序不符: %v", items)
	}
}
