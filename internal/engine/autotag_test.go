package engine

import (
	"context"
	"fmt"
	"testing"

	"github.com/mangenotwork/search/internal/autotag"
	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

func autoTagIndex(t *testing.T, enabled bool, size int) (*Engine, *Index) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	cfg.AutoTags.Enabled = enabled
	if size > 0 {
		cfg.AutoTags.Size = size
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ix, err := eng.CreateIndexWithSchema("tags", Schema{
		Dynamic: true,
		Fields: []segment.FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "zh"},
			{ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1, Analyzer: "zh"},
			{ID: 3, Name: "category", Index: true, Store: true, Weight: 1, Analyzer: "keyword"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix
}

// seedCorpus 先铺一批"背景语料"，让 df 有意义（自动标签依赖全库统计）。
func seedCorpus(t *testing.T, ix *Index, n int) {
	t.Helper()
	topic := []string{"分布式系统", "数据库索引", "网络协议", "操作系统调度", "编译器优化"}
	for i := 0; i < n; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key: fmt.Sprintf("bg-%d", i),
			Fields: map[string][]string{
				"title":    {fmt.Sprintf("背景文章 %d 计算机基础", i)},
				"content":  {"这些文章用于制造基础词频 计算机 基础 系统 数据"},
				"category": {topic[i%len(topic)]},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
}

// TestAutoTagsWriteDerivedField 写入时自动生成 auto_tags 派生字段（默认开启）。
func TestAutoTagsWriteDerivedField(t *testing.T) {
	eng, ix := autoTagIndex(t, true, 5)
	defer func() { _ = eng.Close() }()
	seedCorpus(t, ix, 40)

	if _, err := ix.UpsertDocument(Document{
		Key: "post-1",
		Fields: map[string][]string{
			"title":    {"Go 泛型的类型参数与约束"},
			"content":  {"泛型的类型参数与约束是 Go 的核心能力，泛型让代码复用更容易。约束用于限定类型集。"},
			"category": {"编程语言"},
		},
	}); err != nil {
		t.Fatalf("写入失败: %v", err)
	}

	doc, err := ix.GetDoc("post-1")
	if err != nil {
		t.Fatal(err)
	}
	tags, ok := doc.Fields["auto_tags"]
	if !ok || len(tags) == 0 {
		t.Fatalf("应自动生成 auto_tags，实际 fields=%v", doc.Fields)
	}
	if len(tags) > 5 {
		t.Fatalf("标签数超过配置上限 5: %v", tags)
	}
	// 分类字段（keyword）不应成为标签来源
	for _, tag := range tags {
		if tag == "编程语言" {
			t.Fatalf("keyword 字段的值不应被当作自动标签: %v", tags)
		}
	}
	// 标签应来自正文的关键词
	joined := ""
	for _, tag := range tags {
		joined += tag + " "
	}
	t.Logf("自动标签: %s", joined)
}

// TestAutoTagsDisabled 关闭时行为与 v1.0.3 一致（不产生派生字段）。
func TestAutoTagsDisabled(t *testing.T) {
	eng, ix := autoTagIndex(t, false, 5)
	defer func() { _ = eng.Close() }()
	seedCorpus(t, ix, 20)

	if _, err := ix.UpsertDocument(Document{
		Key:    "post-2",
		Fields: map[string][]string{"title": {"标题"}, "content": {"正文内容"}},
	}); err != nil {
		t.Fatal(err)
	}
	doc, err := ix.GetDoc("post-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := doc.Fields["auto_tags"]; ok {
		t.Fatalf("关闭自动标签后不应有 auto_tags")
	}
}

// TestExtractTagsDynamic 标签随语料变化：同一篇文章在不同语料下排序/入选可能不同。
func TestExtractTagsDynamic(t *testing.T) {
	eng, ix := autoTagIndex(t, true, 5)
	defer func() { _ = eng.Close() }()

	// 先只有少量语料
	seedCorpus(t, ix, 5)
	if _, err := ix.UpsertDocument(Document{
		Key:    "dyn-1",
		Fields: map[string][]string{"title": {"并发编程实战"}, "content": {"并发编程与并发控制，并发模型"}},
	}); err != nil {
		t.Fatal(err)
	}
	before, err := ix.ExtractTags("dyn-1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(before) == 0 {
		t.Fatalf("小语料也应能抽出标签")
	}

	// 大量灌入含"并发"的文章，稀释它的 idf
	for i := 0; i < 60; i++ {
		if _, err := ix.UpsertDocument(Document{
			Key:    fmt.Sprintf("dilute-%d", i),
			Fields: map[string][]string{"title": {"并发说明"}, "content": {"并发 并发 系统 说明"}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	after, err := ix.ExtractTags("dyn-1", 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) == 0 {
		t.Fatalf("语料变化后仍应有标签")
	}
	// 统计"并发"的分数变化：被稀释后应下降
	scoreOf := func(tags []autotag.Tag, term string) float64 {
		for _, tg := range tags {
			if tg.Term == term {
				return tg.Score
			}
		}
		return 0
	}
	b := scoreOf(before, "并发")
	a := scoreOf(after, "并发")
	if b > 0 && a > 0 && a >= b {
		t.Fatalf("语料增加后高频词的 idf 应下降：before=%.4f after=%.4f", b, a)
	}
}

type tagList = []struct {
	Term  string  `json:"term"`
	Score float64 `json:"score"`
	TF    uint32  `json:"tf"`
	DF    uint32  `json:"df"`
}

// TestRecomputeTags 全量重算（= 重建）后派生字段仍存在且可用。
func TestRecomputeTags(t *testing.T) {
	eng, ix := autoTagIndex(t, true, 5)
	defer func() { _ = eng.Close() }()
	seedCorpus(t, ix, 20)
	if _, err := ix.UpsertDocument(Document{
		Key:    "rc-1",
		Fields: map[string][]string{"title": {"索引结构"}, "content": {"索引 索引 结构 性能"}},
	}); err != nil {
		t.Fatal(err)
	}
	before, _ := ix.GetDoc("rc-1")

	stats, err := ix.RecomputeTags()
	if err != nil {
		t.Fatalf("重算失败: %v", err)
	}
	if !stats.Rebuilt || stats.Docs == 0 {
		t.Fatalf("重算统计不符: %+v", stats)
	}
	after, err := ix.GetDoc("rc-1")
	if err != nil {
		t.Fatal(err)
	}
	if after.Fields["auto_tags"] == nil {
		t.Fatalf("重算后 auto_tags 丢失: %v", after.Fields)
	}
	// 正文本身不应被重建改变
	if before.Fields["content"][0] != after.Fields["content"][0] {
		t.Fatalf("重建改变了正文: %q -> %q", before.Fields["content"][0], after.Fields["content"][0])
	}
}

// TestAutoTagsIndexOption auto_tags.index=true 时标签可被检索过滤。
func TestAutoTagsIndexOption(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.Enabled = false
	cfg.Search.WarmupTerms = 0
	cfg.AutoTags.Enabled = true
	cfg.AutoTags.Index = true
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndexWithSchema("tagsidx", Schema{
		Dynamic: true,
		Fields: []segment.FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Weight: 3, Analyzer: "zh"},
			{ID: 2, Name: "content", Index: true, Store: true, Weight: 1, Analyzer: "zh"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	seedCorpus(t, ix, 30)
	if _, err := ix.UpsertDocument(Document{
		Key:    "idx-1",
		Fields: map[string][]string{"title": {"Elasticsearch 倒排索引"}, "content": {"倒排 索引 倒排 索引 检索"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err != nil {
		t.Fatal(err)
	}
	res, err := ix.Search(context.Background(), SearchRequest{
		Query: "auto_tags:倒排", Fields: []string{"auto_tags"}, Page: 1, Size: 5,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Total == 0 {
		// 再试不过滤 fields
		res2, _ := ix.Search(context.Background(), SearchRequest{
			Query: "auto_tags:倒排", Page: 1, Size: 5,
		})
		t.Fatalf("auto_tags.index=true 时应能按标签过滤（不带 fields 时 total=%d）", res2.Total)
	}
}
