package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/mangenotwork/search/internal/analysis"
	"github.com/mangenotwork/search/internal/query"
	"github.com/mangenotwork/search/internal/segment"
)

var searchFields = []segment.FieldSpec{
	{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3.0, Analyzer: "zh"},
	{ID: 2, Name: "body", Index: true, Store: true, Positions: true, Weight: 1.0, Analyzer: "zh"},
}

func newSearchIndex(t *testing.T) (*Engine, *Index) {
	t.Helper()
	eng, _ := testEngine(t)
	ix, err := eng.CreateIndex("news", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix
}

func zhAnalyzerForTest(t *testing.T) analysis.Analyzer {
	t.Helper()
	a, err := analysis.New("zh", []string{"w", "u", "uj", "y", "a", "e", "d"})
	if err != nil {
		t.Fatalf("创建分析器失败: %v", err)
	}
	return a
}

func analyzedField(a analysis.Analyzer, id uint16, text string) segment.FieldInput {
	tokens := a.Analyze(text)
	terms := make([]segment.TermInput, 0, len(tokens))
	for _, tok := range tokens {
		terms = append(terms, segment.TermInput{
			Text: tok.Text, Ordinal: tok.Ordinal, StartRune: tok.StartRune,
		})
	}
	return segment.FieldInput{FieldID: id, Values: []string{text}, Terms: terms}
}

func addSearchDoc(t *testing.T, ix *Index, a analysis.Analyzer, key, title, body string, order float64, ts int64) {
	t.Helper()
	doc := segment.DocInput{
		Key: key, URL: "https://example.com/" + key,
		OrderInt: order, Timestamp: ts,
		Fields: []segment.FieldInput{
			analyzedField(a, 1, title),
			analyzedField(a, 2, body),
		},
	}
	if err := ix.Upsert(doc); err != nil {
		t.Fatalf("写入 %s 失败: %v", key, err)
	}
}

func runSearch(t *testing.T, ix *Index, req SearchRequest) *SearchResult {
	t.Helper()
	res, err := ix.Search(context.Background(), req)
	if err != nil {
		t.Fatalf("搜索失败: %v", err)
	}
	return res
}

func hitKeys(res *SearchResult) map[string]Hit {
	m := make(map[string]Hit, len(res.Hits))
	for _, h := range res.Hits {
		m[h.Key] = h
	}
	return m
}

func TestSearchSingleTermAndWeights(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)

	res := runSearch(t, ix, SearchRequest{Query: "北京", Page: 1, Size: 10})
	if res.Total != 2 {
		t.Fatalf("total 不符: %d", res.Total)
	}
	hits := hitKeys(res)
	ha, hb := hits["a"], hits["b"]
	if ha.Key == "" || hb.Key == "" {
		t.Fatalf("缺少命中: %+v", res.Hits)
	}
	if ha.RelScore <= hb.RelScore {
		t.Fatalf("标题命中得分应高于正文: a=%f b=%f", ha.RelScore, hb.RelScore)
	}
}

func TestSearchRequiredExcludeField(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)
	addSearchDoc(t, ix, a, "c", "广州 深圳", "体育 新闻", 0.1, 300)

	res := runSearch(t, ix, SearchRequest{Query: "+中国 +新闻", Page: 1, Size: 10})
	if res.Total != 1 || res.Hits[0].Key != "a" {
		t.Fatalf("required 结果不符: %+v", res.Hits)
	}

	res = runSearch(t, ix, SearchRequest{Query: "中国 -新闻", Page: 1, Size: 10})
	if res.Total != 1 || res.Hits[0].Key != "b" {
		t.Fatalf("exclude 结果不符: %+v", res.Hits)
	}

	res = runSearch(t, ix, SearchRequest{Query: "北京", Fields: []string{"title"}, Page: 1, Size: 10})
	if res.Total != 1 || res.Hits[0].Key != "a" {
		t.Fatalf("字段过滤结果不符: %+v", res.Hits)
	}
}

func TestSearchPagination(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)

	p1 := runSearch(t, ix, SearchRequest{Query: "北京", Page: 1, Size: 1})
	p2 := runSearch(t, ix, SearchRequest{Query: "北京", Page: 2, Size: 1})
	if p1.Total != 2 || p2.Total != 2 {
		t.Fatalf("分页 total 不符: %d %d", p1.Total, p2.Total)
	}
	if len(p1.Hits) != 1 || len(p2.Hits) != 1 {
		t.Fatalf("分页大小不符: %d %d", len(p1.Hits), len(p2.Hits))
	}
	if p1.Hits[0].Key == p2.Hits[0].Key {
		t.Fatalf("分页重复: %s", p1.Hits[0].Key)
	}
}

func TestSearchReadYourWritesFlushAndDelete(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	addSearchDoc(t, ix, a, "d", "中国 广州", "科技 新闻", 0.3, 150)

	res := runSearch(t, ix, SearchRequest{Query: "中国", Page: 1, Size: 10})
	if res.Total != 3 {
		t.Fatalf("跨段/内存合并 total 不符: %d (%+v)", res.Total, res.Hits)
	}
	if _, ok := hitKeys(res)["d"]; !ok {
		t.Fatalf("写入即可见失败，缺少 d: %+v", res.Hits)
	}

	// 覆盖 a：新标题不再包含“北京”，旧命中的 live 位应清除。
	addSearchDoc(t, ix, a, "a", "广州 深圳", "经济 新闻", 0.5, 100)
	res = runSearch(t, ix, SearchRequest{Query: "北京", Page: 1, Size: 10})
	if res.Total != 1 || res.Hits[0].Key != "b" {
		t.Fatalf("覆盖后旧词仍可见: %+v", res.Hits)
	}

	if _, err := ix.Delete("b"); err != nil {
		t.Fatal(err)
	}
	res = runSearch(t, ix, SearchRequest{Query: "北京", Page: 1, Size: 10})
	if res.Total != 0 {
		t.Fatalf("删除后仍命中: %+v", res.Hits)
	}
}

func TestSearchSortModes(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.1, 100)
	addSearchDoc(t, ix, a, "c", "广州 深圳", "体育 新闻", 0.9, 300)

	res := runSearch(t, ix, SearchRequest{Query: "新闻", Sort: "time", Page: 1, Size: 10})
	if res.Total != 2 || res.Hits[0].Key != "c" {
		t.Fatalf("time 排序不符: %+v", res.Hits)
	}
	res = runSearch(t, ix, SearchRequest{Query: "新闻", Sort: "order", Page: 1, Size: 10})
	if res.Total != 2 || res.Hits[0].Key != "c" {
		t.Fatalf("order 排序不符: %+v", res.Hits)
	}
}

func TestSearchPhraseApprox(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)

	res := runSearch(t, ix, SearchRequest{Query: `"中国 北京"`, Page: 1, Size: 10})
	if res.Total != 2 {
		t.Fatalf("短语近似（AND）结果不符: %d", res.Total)
	}
}

func TestSearchErrors(t *testing.T) {
	_, ix := newSearchIndex(t)
	if _, err := ix.Search(context.Background(), SearchRequest{Query: " "}); err == nil {
		t.Fatal("空查询应报错")
	}
	if _, err := ix.Search(context.Background(), SearchRequest{Query: "中国", Fields: []string{"nope"}}); err == nil {
		t.Fatal("未知字段应报错")
	}
	if _, err := ix.Search(context.Background(), SearchRequest{Query: "中国", Page: 200, Size: 100}); err == nil {
		t.Fatal("深分页应报错")
	}
	if _, err := query.Parse(""); err == nil {
		t.Fatal("query.Parse 空串应报错")
	}
	if !errors.Is(ErrDocNotFound, ErrDocNotFound) {
		t.Fatal("错误变量自反失败")
	}
}
