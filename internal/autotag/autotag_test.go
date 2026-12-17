package autotag

import (
	"math"
	"strings"
	"testing"
)

func terms(tags []Tag) []string {
	out := make([]string, 0, len(tags))
	for _, t := range tags {
		out = append(out, t.Term)
	}
	return out
}

func TestExtractRanking(t *testing.T) {
	cands := []Candidate{
		{Term: "泛型", TF: 5, DF: 3, TitleHit: true},
		{Term: "并发的", TF: 3, DF: 10},
		{Term: "编程", TF: 1, DF: 60},
		{Term: "Go", TF: 2, DF: 20, TitleHit: true},
	}
	tags := Extract(cands, 100, DefaultParams())
	if len(tags) == 0 {
		t.Fatal("应有标签")
	}
	if tags[0].Term != "泛型" {
		t.Fatalf("期望「泛型」排第一，实际 %v（分数 %v）", terms(tags), tags)
	}
	// 高 tf/低 df/标题命中 的词分数应高于低 tf/高 df 的词
	var fan, bian float64
	for _, tg := range tags {
		switch tg.Term {
		case "泛型":
			fan = tg.Score
		case "编程":
			bian = tg.Score
		}
	}
	if fan <= bian {
		t.Fatalf("「泛型」分数应高于「编程」: %v <= %v", fan, bian)
	}
}

func TestExtractFilters(t *testing.T) {
	cands := []Candidate{
		{Term: "的", TF: 50, DF: 100},   // 停用词
		{Term: "x", TF: 5, DF: 50},     // 单字
		{Term: "12345", TF: 4, DF: 30}, // 纯数字
		{Term: "!!@#", TF: 3, DF: 10},  // 纯符号
		{Term: "只出现一次", TF: 1, DF: 1},  // df < min_df(2)
		{Term: "有效词", TF: 3, DF: 5},    // 应保留
	}
	tags := Extract(cands, 100, DefaultParams())
	if len(tags) != 1 {
		t.Fatalf("期望只剩 1 个有效标签，实际 %v", terms(tags))
	}
	if tags[0].Term != "有效词" {
		t.Fatalf("期望「有效词」，实际 %q", tags[0].Term)
	}
}

func TestExtractSmallCorpusRelaxesMinDF(t *testing.T) {
	cands := []Candidate{{Term: "新站首篇", TF: 2, DF: 1}}
	tags := Extract(cands, 3, DefaultParams()) // 只有 3 篇文档
	if len(tags) != 1 {
		t.Fatalf("小语料应放宽 min_df 并提取到标签，实际 %v", terms(tags))
	}
}

func TestExtractEmptyAndZeroDocs(t *testing.T) {
	if got := Extract(nil, 0, DefaultParams()); len(got) != 0 {
		t.Fatalf("空输入应返回空，实际 %v", terms(got))
	}
	if got := Extract([]Candidate{{Term: "词", TF: 1, DF: 1}}, 0, DefaultParams()); len(got) != 0 {
		t.Fatalf("totalDocs=0 且词太短应返回空，实际 %v", terms(got))
	}
}

func TestExtractSizeLimit(t *testing.T) {
	cands := make([]Candidate, 0, 30)
	for i := 0; i < 30; i++ {
		cands = append(cands, Candidate{Term: string(rune('a'+i)) + "term", TF: 3, DF: 5})
	}
	got := Extract(cands, 100, Params{Size: 5, MinDF: 2, MinRunes: 2, TitleBoost: 1})
	if len(got) != 5 {
		t.Fatalf("size=5 应返回 5 个，实际 %d", len(got))
	}
}

func TestExtractStableOrder(t *testing.T) {
	// 分数完全相同时按词字典序，保证结果可复现
	cands := []Candidate{
		{Term: "bbb", TF: 2, DF: 5},
		{Term: "aaa", TF: 2, DF: 5},
		{Term: "ccc", TF: 2, DF: 5},
	}
	got := terms(Extract(cands, 100, Params{Size: 3, MinDF: 1, MinRunes: 2, TitleBoost: 1}))
	want := []string{"aaa", "bbb", "ccc"}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("同分排序不稳定: %v", got)
		}
	}
}

func TestExtractTitleBoost(t *testing.T) {
	base := Candidate{Term: "标题词", TF: 2, DF: 5}
	withTitle := Candidate{Term: "标题词", TF: 2, DF: 5, TitleHit: true}
	if s1, s2 := 0.0, 0.0; true {
		p := DefaultParams()
		t1 := Extract([]Candidate{base}, 100, p)
		t2 := Extract([]Candidate{withTitle}, 100, p)
		if len(t1) == 0 || len(t2) == 0 {
			t.Fatal("应都有结果")
		}
		s1, s2 = t1[0].Score, t2[0].Score
		if s2 <= s1 {
			t.Fatalf("标题命中应加分: %v <= %v", s2, s1)
		}
	}
}

func TestExtractHighDFGetsLowerIDF(t *testing.T) {
	p := DefaultParams()
	rare := Extract([]Candidate{{Term: "稀有词", TF: 3, DF: 2}}, 1000, p)
	common := Extract([]Candidate{{Term: "常见词", TF: 3, DF: 900}}, 1000, p)
	if len(rare) == 0 {
		t.Fatalf("稀有词应通过（df>=2）")
	}
	if len(common) == 0 {
		t.Fatalf("常见词也应通过（df 高只导致分数低）")
	}
	if rare[0].Score <= common[0].Score {
		t.Fatalf("稀有词分数应更高: %v <= %v", rare[0].Score, common[0].Score)
	}
	if math.IsInf(rare[0].Score, 0) || math.IsNaN(rare[0].Score) {
		t.Fatalf("分数不应是 Inf/NaN: %v", rare[0].Score)
	}
}

func TestMergeStopwords(t *testing.T) {
	sw := MergeStopwords("自定义词,另一个 词2")
	for _, w := range []string{"自定义词", "另一个", "词2", "的", "the"} {
		if _, ok := sw[w]; !ok {
			t.Fatalf("停用词表缺少 %q", w)
		}
	}
}

func TestExtractLongTermFiltered(t *testing.T) {
	tooLong := strings.Repeat("长词", 20) // 40 runes，超过 MaxRunes(24)
	p := DefaultParams()
	tags := Extract([]Candidate{{Term: tooLong, TF: 3, DF: 5}}, 100, p)
	if len(tags) != 0 {
		t.Fatalf("超长词应被过滤，实际 %v", terms(tags))
	}
}

func TestExtractMixedScript(t *testing.T) {
	tags := Extract([]Candidate{
		{Term: "golang泛型", TF: 3, DF: 4},
		{Term: "C++", TF: 2, DF: 4},
	}, 100, DefaultParams())
	// "C++" 只有 1 个字母、3 个符号 → 应被过滤；"golang泛型" 保留
	if len(tags) != 1 || tags[0].Term != "golang泛型" {
		t.Fatalf("混合脚本过滤不符: %v", terms(tags))
	}
}
