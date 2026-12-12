package engine

import (
	"context"
	"math"
	"testing"
	"time"
)

func TestSearchBM25Exact(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 新闻", 0.9, 200)

	res := runSearch(t, ix, SearchRequest{Query: "中国", Fields: []string{"title"}, Page: 1, Size: 10})
	if res.Total != 2 {
		t.Fatalf("total 不符: %d", res.Total)
	}
	// N=2, df=2, avgLen=2, tf=1, k1=1.2, b=0.75, weight=3
	idf := math.Log(1 + (2-2+0.5)/(2+0.5))
	bm := (1 * (1.2 + 1)) / (1 + 1.2*(1-0.75+0.75*2/2))
	want := idf * 3 * bm
	for _, h := range res.Hits {
		if math.Abs(h.RelScore-want) > 1e-9 {
			t.Fatalf("BM25 分数不符: 实际 %.12f 期望 %.12f", h.RelScore, want)
		}
	}
}

func TestSearchBusinessWeightFlips(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	// a: tf=2 order=0；b: tf=1 order=1。默认相关性 a 在前；order 权重足够大时 b 反超。
	addSearchDoc(t, ix, a, "a", "中国 中国", "经济 新闻", 0.0, 100)
	addSearchDoc(t, ix, a, "b", "中国 北京", "体育 新闻", 1.0, 200)

	res := runSearch(t, ix, SearchRequest{Query: "中国", Fields: []string{"title"}, WOrder: 0, Page: 1, Size: 10})
	if res.Hits[0].Key != "a" {
		t.Fatalf("纯相关性应 a 在前: %+v", res.Hits)
	}
	res = runSearch(t, ix, SearchRequest{Query: "中国", Fields: []string{"title"}, WOrder: 1, Page: 1, Size: 10})
	if res.Hits[0].Key != "b" {
		t.Fatalf("业务权重应让 b 反超: %+v", res.Hits)
	}
}

func TestSearchCanceledContext(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := ix.Search(ctx, SearchRequest{Query: "中国"}); err == nil {
		t.Fatal("已取消的 context 应返回错误")
	}
}

func TestSearchTimeWeight(t *testing.T) {
	_, ix := newSearchIndex(t)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, time.Now().Add(-365*24*time.Hour).Unix())
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 新闻", 0.9, time.Now().Unix())
	res := runSearch(t, ix, SearchRequest{Query: "中国", Fields: []string{"title"}, WTime: 1, Page: 1, Size: 10})
	if res.Hits[0].Key != "b" {
		t.Fatalf("时间衰减应让新文档在前: %+v", res.Hits)
	}
}
