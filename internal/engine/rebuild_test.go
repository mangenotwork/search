package engine

import (
	"strings"
	"testing"

	"github.com/mangenotwork/search/internal/segment"
)

func compareSearchSets(t *testing.T, a, b *SearchResult, query string) {
	t.Helper()
	if a.Total != b.Total {
		t.Fatalf("query %q total 不一致: %d != %d", query, a.Total, b.Total)
	}
	if len(a.Hits) != len(b.Hits) {
		t.Fatalf("query %q 命中数不一致: %d != %d", query, len(a.Hits), len(b.Hits))
	}
	scoreA := make(map[string]float64, len(a.Hits))
	for _, h := range a.Hits {
		scoreA[h.Key] = h.RelScore
	}
	for _, h := range b.Hits {
		s, ok := scoreA[h.Key]
		if !ok {
			t.Fatalf("query %q 重建后多出 key %s", query, h.Key)
		}
		if diff := s - h.RelScore; diff > 1e-9 || diff < -1e-9 {
			t.Fatalf("query %q key %s 分数不一致: %f != %f", query, h.Key, s, h.RelScore)
		}
	}
}

func TestRebuildPreservesResults(t *testing.T) {
	eng, ix, cfg := mergeTestIndex(t, 8)
	defer func() { _ = eng.Close() }()
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.2, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.8, 200)
	addSearchDoc(t, ix, a, "c", "广州 深圳", "体育 新闻", 0.1, 300)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Delete("b"); err != nil {
		t.Fatal(err)
	}
	addSearchDoc(t, ix, a, "d", "中国 广州", "科技 新闻", 0.5, 150)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	// 先合并，消除「删除文档抬高 df」的近似误差，再与重建结果比较。
	if err := ix.MergeAll(); err != nil {
		t.Fatal(err)
	}

	queries := []string{"中国", "北京", "新闻", "中国 北京"}
	before := make([]*SearchResult, 0, len(queries))
	for _, q := range queries {
		before = append(before, runSearch(t, ix, SearchRequest{Query: q, Page: 1, Size: 20}))
	}

	if err := ix.Rebuild(); err != nil {
		t.Fatalf("Rebuild 失败: %v", err)
	}
	st := ix.Stats()
	if st.LiveDocs != 3 || st.Segments != 1 || st.MemDocs != 0 {
		t.Fatalf("重建后统计不符: %+v", st)
	}
	for i, q := range queries {
		after := runSearch(t, ix, SearchRequest{Query: q, Page: 1, Size: 20})
		compareSearchSets(t, before[i], after, q)
	}
	for _, key := range []string{"a", "c", "d"} {
		if _, err := ix.GetDoc(key); err != nil {
			t.Fatalf("重建后文档 %s 不可读: %v", key, err)
		}
	}
	if _, err := ix.GetDoc("b"); err == nil {
		t.Fatal("已删除文档 b 应不可读")
	}

	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	eng2, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	ix2, err := eng2.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	if st := ix2.Stats(); st.LiveDocs != 3 || st.Segments != 1 {
		t.Fatalf("重启后统计不符: %+v", st)
	}
	for i, q := range queries {
		after := runSearch(t, ix2, SearchRequest{Query: q, Page: 1, Size: 20})
		compareSearchSets(t, before[i], after, q)
	}
}

func TestRebuildRequiresStoredFields(t *testing.T) {
	eng, _ := testEngine(t)
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndex("nostore", testFields) // body: indexed=true, stored=false
	if err != nil {
		t.Fatal(err)
	}
	a := zhAnalyzerForTest(t)
	doc := segment.DocInput{
		Key: "k1",
		Fields: []segment.FieldInput{
			analyzedField(a, 1, "中国"),
			analyzedField(a, 2, "经济 新闻"),
		},
	}
	if err := ix.Upsert(doc); err != nil {
		t.Fatal(err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	err = ix.Rebuild()
	if err == nil {
		t.Fatal("未存储的索引字段应拒绝重建")
	}
	if !strings.Contains(err.Error(), "未存储") {
		t.Fatalf("错误信息不符: %v", err)
	}
}
