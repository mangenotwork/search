package engine

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func goldenCorpus(t *testing.T, ix *Index) {
	t.Helper()
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.2, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.8, 200)
	addSearchDoc(t, ix, a, "c", "广州 深圳", "体育 新闻", 0.1, 300)
	addSearchDoc(t, ix, a, "d", "中国 广州", "科技 新闻", 0.5, 150)
	addSearchDoc(t, ix, a, "e", "北京 上海", "经济 体育", 0.9, 250)
}

var goldenQueries = []SearchRequest{
	{Query: "中国", Page: 1, Size: 10},
	{Query: "北京", Page: 1, Size: 10},
	{Query: "中国 北京", Page: 1, Size: 10},
	{Query: "+中国 +新闻", Page: 1, Size: 10},
	{Query: "中国 -新闻", Page: 1, Size: 10},
	{Query: "新闻", Sort: "order", Page: 1, Size: 10},
	{Query: "新闻", Sort: "time", Page: 1, Size: 10},
}

func TestSearchGolden(t *testing.T) {
	_, ix := newSearchIndex(t)
	goldenCorpus(t, ix)

	var b strings.Builder
	for _, req := range goldenQueries {
		res, err := ix.Search(context.Background(), req)
		if err != nil {
			t.Fatalf("query %q 失败: %v", req.Query, err)
		}
		keys := make([]string, 0, len(res.Hits))
		rels := make([]string, 0, len(res.Hits))
		for _, h := range res.Hits {
			keys = append(keys, h.Key)
			rels = append(rels, fmt.Sprintf("%.6f", h.RelScore))
		}
		fmt.Fprintf(&b, "%s|%s|%d|%s|%s\n",
			req.Query, req.Sort, res.Total, strings.Join(keys, ","), strings.Join(rels, ","))
	}

	path := filepath.Join("testdata", "search_golden.txt")
	if os.Getenv("UPDATE_GOLDEN") == "1" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Log("golden 已更新")
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读取 golden 失败（可先 UPDATE_GOLDEN=1 生成）: %v", err)
	}
	if strings.TrimSpace(string(want)) != strings.TrimSpace(b.String()) {
		t.Fatalf("排序 golden 不符:\n--- want ---\n%s\n--- got ---\n%s", want, b.String())
	}
}

func TestRebuildConsistency(t *testing.T) {
	eng1, _ := testEngine(t)
	ix1, err := eng1.CreateIndex("a", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	eng2, _ := testEngine(t)
	ix2, err := eng2.CreateIndex("b", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	a := zhAnalyzerForTest(t)

	docs := []struct {
		key, title, body string
		order            float64
		ts               int64
	}{
		{"a", "中国 北京", "经济 新闻", 0.2, 100},
		{"b", "中国 上海", "体育 北京", 0.8, 200},
		{"c", "广州 深圳", "体育 新闻", 0.1, 300},
		{"d", "中国 广州", "科技 新闻", 0.5, 150},
	}
	for i, d := range docs {
		addSearchDoc(t, ix1, a, d.key, d.title, d.body, d.order, d.ts)
		if i == 1 {
			if err := ix1.Flush(); err != nil {
				t.Fatal(err)
			}
		}
		addSearchDoc(t, ix2, a, d.key, d.title, d.body, d.order, d.ts)
	}
	if err := ix1.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := ix2.Flush(); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{"中国", "北京", "新闻", "中国 北京", "+中国 +新闻"} {
		r1 := runSearch(t, ix1, SearchRequest{Query: q, Page: 1, Size: 10})
		r2 := runSearch(t, ix2, SearchRequest{Query: q, Page: 1, Size: 10})
		if r1.Total != r2.Total {
			t.Fatalf("query %q total 不一致: %d != %d", q, r1.Total, r2.Total)
		}
		if len(r1.Hits) != len(r2.Hits) {
			t.Fatalf("query %q 命中数不一致", q)
		}
		for i := range r1.Hits {
			if r1.Hits[i].Key != r2.Hits[i].Key {
				t.Fatalf("query %q 第 %d 名不一致: %s != %s", q, i, r1.Hits[i].Key, r2.Hits[i].Key)
			}
			if diff := r1.Hits[i].RelScore - r2.Hits[i].RelScore; diff > 1e-9 || diff < -1e-9 {
				t.Fatalf("query %q 第 %d 名分数不一致: %f != %f", q, i, r1.Hits[i].RelScore, r2.Hits[i].RelScore)
			}
		}
	}
}
