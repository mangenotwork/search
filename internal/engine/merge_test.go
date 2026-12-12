package engine

import (
	"fmt"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

func mergeTestIndex(t *testing.T, factor int) (*Engine, *Index, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = filepath.Join(t.TempDir(), "data")
	cfg.Data.Sync = "never"
	cfg.Data.MergeFactor = factor
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	ix, err := eng.CreateIndex("news", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix, cfg
}

func TestMergeAllPreservesSearchAndPositions(t *testing.T) {
	eng, ix, _ := mergeTestIndex(t, 8)
	defer func() { _ = eng.Close() }()
	a := zhAnalyzerForTest(t)
	keys := []string{"a", "b", "c", "d", "e"}
	for i, key := range keys {
		addSearchDoc(t, ix, a, key, fmt.Sprintf("中国 %d", i), "经济 新闻", float64(i)/10, int64(100+i))
		if err := ix.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	if len(ix.segments) < 2 {
		t.Fatalf("应先有多个段: %d", len(ix.segments))
	}

	before := runSearch(t, ix, SearchRequest{Query: "中国", Page: 1, Size: 10})
	posBefore, err := ix.TermPositions("a", []string{"中国"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	if err := ix.MergeAll(); err != nil {
		t.Fatalf("MergeAll 失败: %v", err)
	}
	if len(ix.segments) != 1 {
		t.Fatalf("合并后应只有 1 个段: %d", len(ix.segments))
	}

	after := runSearch(t, ix, SearchRequest{Query: "中国", Page: 1, Size: 10})
	if before.Total != after.Total || len(before.Hits) != len(after.Hits) {
		t.Fatalf("合并前后结果数量不符: %d/%d vs %d/%d", before.Total, len(before.Hits), after.Total, len(after.Hits))
	}
	for i := range before.Hits {
		if before.Hits[i].Key != after.Hits[i].Key {
			t.Fatalf("合并后排序变化: %d %s != %s", i, before.Hits[i].Key, after.Hits[i].Key)
		}
		if diff := before.Hits[i].RelScore - after.Hits[i].RelScore; diff > 1e-9 || diff < -1e-9 {
			t.Fatalf("合并后分数变化: %f != %f", before.Hits[i].RelScore, after.Hits[i].RelScore)
		}
	}
	posAfter, err := ix.TermPositions("a", []string{"中国"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(posBefore) != len(posAfter) || len(posBefore) == 0 {
		t.Fatalf("合并后位置数量不符: %d != %d", len(posBefore), len(posAfter))
	}
	for i := range posBefore {
		if posBefore[i].Field != posAfter[i].Field || posBefore[i].Term != posAfter[i].Term {
			t.Fatalf("位置字段不符: %+v != %+v", posBefore[i], posAfter[i])
		}
		if len(posBefore[i].Positions) != len(posAfter[i].Positions) {
			t.Fatalf("位置数量不符: %v != %v", posBefore[i].Positions, posAfter[i].Positions)
		}
		for j := range posBefore[i].Positions {
			if posBefore[i].Positions[j] != posAfter[i].Positions[j] {
				t.Fatalf("位置值不符: %d != %d", posBefore[i].Positions[j], posAfter[i].Positions[j])
			}
		}
	}

	for _, key := range keys {
		if _, err := ix.GetDoc(key); err != nil {
			t.Fatalf("合并后丢失文档 %s: %v", key, err)
		}
	}

	// 重启后仍可检索。
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	eng2, _ := Open(ix.cfg, testLogger())
	ix2, err := eng2.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	res := runSearch(t, ix2, SearchRequest{Query: "中国", Page: 1, Size: 10})
	if res.Total != before.Total {
		t.Fatalf("重启后 total 不符: %d != %d", res.Total, before.Total)
	}
}

func TestMergeDropsDeletedDocs(t *testing.T) {
	eng, ix, _ := mergeTestIndex(t, 2)
	defer func() { _ = eng.Close() }()
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 新闻", 0.9, 200)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := ix.MergeAll(); err != nil {
		t.Fatal(err)
	}
	st := ix.Stats()
	if st.LiveDocs != 1 || st.Segments != 1 {
		t.Fatalf("合并后统计不符: %+v", st)
	}
	if ix.Live("a") {
		t.Fatal("已删除文档不应复活")
	}
	if _, err := ix.GetDoc("a"); err == nil {
		t.Fatal("已删除文档仍可读")
	}
	res := runSearch(t, ix, SearchRequest{Query: "北京", Page: 1, Size: 10})
	if res.Total != 0 {
		t.Fatalf("已删除文档仍被检索: %+v", res.Hits)
	}
	if res := runSearch(t, ix, SearchRequest{Query: "中国", Page: 1, Size: 10}); res.Total != 1 || res.Hits[0].Key != "b" {
		t.Fatalf("存活文档检索不符: %+v", res.Hits)
	}
}

func TestMergeAutoTrigger(t *testing.T) {
	eng, ix, _ := mergeTestIndex(t, 2)
	defer func() { _ = eng.Close() }()
	a := zhAnalyzerForTest(t)
	for i := 0; i < 5; i++ {
		key := fmt.Sprintf("k%d", i)
		addSearchDoc(t, ix, a, key, "中国 北京", "经济 新闻", 0.1, int64(100+i))
		if err := ix.Flush(); err != nil {
			t.Fatal(err)
		}
	}
	ix.WaitMerge()
	if len(ix.segments) > 2 {
		t.Fatalf("自动合并后段数不符: %d", len(ix.segments))
	}
	if res := runSearch(t, ix, SearchRequest{Query: "中国", Page: 1, Size: 10}); res.Total != 5 {
		t.Fatalf("自动合并后检索不符: %d", res.Total)
	}
}

func TestRandomOpsMatchRebuild(t *testing.T) {
	eng1, ix1, cfg1 := mergeTestIndex(t, 3)
	defer func() { _ = eng1.Close() }()
	a := zhAnalyzerForTest(t)

	vocab := []string{"中国", "北京", "上海", "广州", "新闻", "体育", "经济", "科技", "福彩", "双色球"}
	rnd := rand.New(rand.NewSource(42))
	state := make(map[string]string)
	for step := 0; step < 200; step++ {
		key := fmt.Sprintf("k%d", rnd.Intn(50))
		if _, exists := state[key]; exists && rnd.Intn(5) == 0 {
			if _, err := ix1.Delete(key); err != nil {
				t.Fatal(err)
			}
			delete(state, key)
		} else {
			title := vocab[rnd.Intn(len(vocab))] + " " + vocab[rnd.Intn(len(vocab))]
			body := vocab[rnd.Intn(len(vocab))] + " " + vocab[rnd.Intn(len(vocab))]
			doc := segment.DocInput{
				Key: key, URL: "u-" + key, Timestamp: int64(step),
				Fields: []segment.FieldInput{
					analyzedField(a, 1, title),
					analyzedField(a, 2, body),
				},
			}
			if err := ix1.Upsert(doc); err != nil {
				t.Fatal(err)
			}
			state[key] = title + "|" + body
		}
		if step%20 == 0 {
			if err := ix1.Flush(); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := ix1.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := ix1.MergeAll(); err != nil {
		t.Fatal(err)
	}

	// 全量重建：同一批最终文档写入新索引。
	cfg2 := config.Default()
	cfg2.Data.Path = filepath.Join(t.TempDir(), "data")
	cfg2.Data.Sync = "never"
	if err := cfg2.Validate(); err != nil {
		t.Fatal(err)
	}
	eng2, err := Open(cfg2, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	ix2, err := eng2.CreateIndex("rebuild", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	for key, content := range state {
		parts := splitContent(content)
		doc := segment.DocInput{
			Key: key, URL: "u-" + key,
			Fields: []segment.FieldInput{
				analyzedField(a, 1, parts[0]),
				analyzedField(a, 2, parts[1]),
			},
		}
		if err := ix2.Upsert(doc); err != nil {
			t.Fatal(err)
		}
	}
	if err := ix2.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := ix2.MergeAll(); err != nil {
		t.Fatal(err)
	}

	for _, q := range []string{"中国", "北京", "新闻", "中国 北京", "+中国 +新闻", "福彩"} {
		r1 := runSearch(t, ix1, SearchRequest{Query: q, Page: 1, Size: 50})
		r2 := runSearch(t, ix2, SearchRequest{Query: q, Page: 1, Size: 50})
		if r1.Total != r2.Total {
			t.Fatalf("query %q total 不一致: %d != %d", q, r1.Total, r2.Total)
		}
		// 版本号在重建后会重置，等分文档的次序可能不同；这里比较 key 集合与逐 key 分数。
		score1 := make(map[string]float64, len(r1.Hits))
		for _, h := range r1.Hits {
			score1[h.Key] = h.RelScore
		}
		if len(score1) != len(r2.Hits) {
			t.Fatalf("query %q 命中集合大小不一致: %d != %d", q, len(score1), len(r2.Hits))
		}
		for _, h := range r2.Hits {
			s1, ok := score1[h.Key]
			if !ok {
				t.Fatalf("query %q 重建结果多出 key %s", q, h.Key)
			}
			if diff := s1 - h.RelScore; diff > 1e-9 || diff < -1e-9 {
				t.Fatalf("query %q key %s 分数不一致: %f != %f", q, h.Key, s1, h.RelScore)
			}
		}
	}
	_ = cfg1
}

func splitContent(s string) []string {
	for i := 0; i < len(s); i++ {
		if s[i] == '|' {
			return []string{s[:i], s[i+1:]}
		}
	}
	return []string{s, ""}
}
