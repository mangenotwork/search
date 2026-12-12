package engine

import (
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
)

func newSuggestIndex(t *testing.T, cfg *config.Config) (*Engine, *Index) {
	t.Helper()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.RefreshInterval = config.Duration(0)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	ix, err := eng.CreateIndex("news", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	return eng, ix
}

func TestEngineSuggestTermAndPinyin(t *testing.T) {
	cfg := config.Default()
	_, ix := newSuggestIndex(t, cfg)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)
	addSearchDoc(t, ix, a, "c", "福利 彩票", "公益 新闻", 0.1, 300)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}

	res, err := ix.Suggest(SuggestRequest{Query: "中", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "中国" || res.Items[0].DF != 2 {
		t.Fatalf("词项联想不符: %+v", res)
	}
	if len(res.Items[0].Fields) != 1 || res.Items[0].Fields[0] != 1 {
		t.Fatalf("字段信息不符: %+v", res.Items[0])
	}
	if res.Mode != "term" {
		t.Fatalf("mode 不符: %s", res.Mode)
	}

	res, err = ix.Suggest(SuggestRequest{Query: "zhongguo", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "pinyin" || len(res.Items) != 1 || res.Items[0].Text != "中国" {
		t.Fatalf("全拼联想不符: %+v", res)
	}
	if res.Items[0].MatchedBy != "full_pinyin" {
		t.Fatalf("matched_by 不符: %+v", res.Items[0])
	}

	res, err = ix.Suggest(SuggestRequest{Query: "zg", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "中国" || res.Items[0].MatchedBy != "initials" {
		t.Fatalf("首字母联想不符: %+v", res)
	}

	allow := true
	res, err = ix.Suggest(SuggestRequest{Size: 3, AllowEmpty: &allow})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 3 || res.Items[0].Text != "中国" || res.Items[1].Text != "北京" {
		t.Fatalf("热门词不符: %+v", res.Items)
	}
}

func TestEngineSuggestFieldFilter(t *testing.T) {
	cfg := config.Default()
	_, ix := newSuggestIndex(t, cfg)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	addSearchDoc(t, ix, a, "b", "中国 上海", "体育 北京", 0.9, 200)

	res, err := ix.Suggest(SuggestRequest{Query: "体育", Size: 10, Fields: []string{"title"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("标题字段不应有体育: %+v", res.Items)
	}
	res, err = ix.Suggest(SuggestRequest{Query: "体育", Size: 10, Fields: []string{"body"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "体育" {
		t.Fatalf("body 字段过滤不符: %+v", res.Items)
	}
}

func TestEngineSuggestDirtyRefresh(t *testing.T) {
	cfg := config.Default()
	_, ix := newSuggestIndex(t, cfg)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	res, err := ix.Suggest(SuggestRequest{Query: "中新", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("尚未写入中新: %+v", res.Items)
	}

	addSearchDoc(t, ix, a, "d", "中新 集团", "科技 新闻", 0.3, 150)
	res, err = ix.Suggest(SuggestRequest{Query: "中新", Size: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Items) != 1 || res.Items[0].Text != "中新" {
		t.Fatalf("dirty 重建后应包含中新: %+v", res.Items)
	}
}

func TestEngineSuggestDisabled(t *testing.T) {
	cfg := config.Default()
	cfg.Suggest.Enabled = false
	cfg.Data.Path = t.TempDir()
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndex("news", searchFields)
	if err != nil {
		t.Fatal(err)
	}
	res, err := ix.Suggest(SuggestRequest{Query: "中国"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Mode != "disabled" || len(res.Items) != 0 {
		t.Fatalf("禁用联想行为不符: %+v", res)
	}
}

func TestEngineSuggestStale(t *testing.T) {
	cfg := config.Default()
	_, ix := newSuggestIndex(t, cfg)
	a := zhAnalyzerForTest(t)
	addSearchDoc(t, ix, a, "a", "中国 北京", "经济 新闻", 0.5, 100)
	res, err := ix.Suggest(SuggestRequest{Query: "中"})
	if err != nil {
		t.Fatal(err)
	}
	if res.StaleMS < 0 {
		t.Fatalf("stale_ms 不应为负: %d", res.StaleMS)
	}
	_ = time.Now()
}
