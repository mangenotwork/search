package analysis

import (
	"strings"
	"testing"
)

func TestZHAnalyzer(t *testing.T) {
	a, err := New("zh", []string{"w", "u", "uj", "y", "a", "e", "d"})
	if err != nil {
		t.Fatalf("加载 zh 分析器失败: %v", err)
	}
	text := "中国，北京欢迎你"
	tokens := a.Analyze(text)
	if len(tokens) == 0 {
		t.Fatal("中文分词结果为空")
	}
	runes := []rune(text)
	var prevOrdinal uint32
	for i, tok := range tokens {
		if tok.Text == "" {
			t.Fatalf("第 %d 个 token 为空", i)
		}
		if tok.StartRune > tok.EndRune || int(tok.EndRune) > len(runes) {
			t.Fatalf("位置越界: %+v", tok)
		}
		if got := string(runes[tok.StartRune:tok.EndRune]); got != tok.Text {
			t.Fatalf("token 文本与位置不符: %q != %q", got, tok.Text)
		}
		if i > 0 && tok.Ordinal <= prevOrdinal {
			t.Fatalf("ordinal 未递增: %d <= %d", tok.Ordinal, prevOrdinal)
		}
		prevOrdinal = tok.Ordinal
	}
}

func TestZHAnalyzerFilteredGap(t *testing.T) {
	a, err := New("zh", []string{"u", "uj"})
	if err != nil {
		t.Fatal(err)
	}
	// “的”被过滤后应留下 ordinal 空洞。
	tokens := a.Analyze("中国的北京")
	if len(tokens) == 0 {
		t.Fatal("分词结果为空")
	}
	if tokens[0].Ordinal != 0 {
		t.Fatalf("首个 token ordinal 应为 0: %+v", tokens[0])
	}
	hasGap := false
	for i := 1; i < len(tokens); i++ {
		if tokens[i].Ordinal > tokens[i-1].Ordinal+1 {
			hasGap = true
		}
	}
	if !hasGap {
		t.Fatalf("过滤词后应有 ordinal 空洞: %+v", tokens)
	}
}

func TestENAnalyzer(t *testing.T) {
	a, _ := New("en", nil)
	tokens := a.Analyze("Hello, World 123")
	if len(tokens) != 3 {
		t.Fatalf("英文分词数量不符: %+v", tokens)
	}
	if tokens[0].Text != "hello" || tokens[1].Text != "world" || tokens[2].Text != "123" {
		t.Fatalf("英文分词结果不符: %+v", tokens)
	}
	if tokens[0].StartRune != 0 || tokens[1].StartRune != 7 {
		t.Fatalf("英文位置不符: %+v", tokens)
	}
}

func TestKeywordAnalyzer(t *testing.T) {
	a, _ := New("keyword", nil)
	tokens := a.Analyze("老王")
	if len(tokens) != 1 || tokens[0].Text != "老王" {
		t.Fatalf("keyword 结果不符: %+v", tokens)
	}
}

func TestNewInvalidAnalyzer(t *testing.T) {
	if _, err := New("nope", nil); err == nil {
		t.Fatal("未知分析器应报错")
	}
}

func TestENAnalyzerUnicode(t *testing.T) {
	a, _ := New("en", nil)
	tokens := a.Analyze("Go 语言 Rocks")
	if len(tokens) != 3 {
		t.Fatalf("结果不符: %+v", tokens)
	}
	if !strings.EqualFold(tokens[2].Text, "rocks") {
		t.Fatalf("大小写折叠失败: %+v", tokens[2])
	}
}

func TestZHAnalyzerEmojiAndPunct(t *testing.T) {
	a, err := New("zh", []string{"w", "u", "uj", "y", "a", "e", "d"})
	if err != nil {
		t.Fatal(err)
	}
	text := "中国🎉北京！"
	tokens := a.Analyze(text)
	if len(tokens) == 0 {
		t.Fatal("混排文本不应为空")
	}
	runes := []rune(text)
	for _, tok := range tokens {
		if int(tok.EndRune) > len(runes) {
			t.Fatalf("位置越界: %+v", tok)
		}
		if tok.Text == "" {
			t.Fatal("token 为空")
		}
	}
}

func BenchmarkZHAnalyze(b *testing.B) {
	a, err := New("zh", []string{"w", "u", "uj", "y", "a", "e", "d"})
	if err != nil {
		b.Fatal(err)
	}
	text := strings.Repeat("中国 北京 经济 新闻 发展 ", 20)
	b.SetBytes(int64(len(text)))
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = a.Analyze(text)
	}
}
