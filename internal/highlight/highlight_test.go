package highlight

import (
	"strings"
	"testing"
)

func TestRenderSingle(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"本期福彩双色球开奖"},
		Spans:  map[uint32][]Span{0: {{Start: 2, End: 4}}},
	}, DefaultOptions())
	if got != "本期<em>福彩</em>双色球开奖" {
		t.Fatalf("高亮结果不符: %q", got)
	}
}

func TestRenderMergeGap(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"abcdefghij"},
		Spans:  map[uint32][]Span{0: {{0, 2}, {3, 5}}},
	}, Options{FragmentRunes: 120, Fragments: 2, Gap: 4, Before: "<em>", After: "</em>"})
	if got != "<em>abcde</em>fghij" {
		t.Fatalf("相邻 span 合并结果不符: %q", got)
	}
}

func TestRenderEscapesHTML(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"a<script>b"},
		Spans:  map[uint32][]Span{0: {{2, 8}}},
	}, DefaultOptions())
	want := "a&lt;<em>script</em>&gt;b"
	if got != want {
		t.Fatalf("转义结果不符:\n got=%q\nwant=%q", got, want)
	}
}

func TestRenderMultiValue(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"福彩", "双色球", "开奖"},
		Spans: map[uint32][]Span{
			0: {{0, 2}},
			1: {{0, 3}},
		},
	}, DefaultOptions())
	arr, ok := got.([]string)
	if !ok || len(arr) != 3 {
		t.Fatalf("多值输出不符: %#v", got)
	}
	if arr[0] != "<em>福彩</em>" || arr[1] != "<em>双色球</em>" || arr[2] != "开奖" {
		t.Fatalf("多值结果不符: %v", arr)
	}
}

func TestRenderLongFragment(t *testing.T) {
	value := strings.Repeat("甲", 300) + "福彩" + strings.Repeat("乙", 300)
	opts := DefaultOptions()
	got := RenderField(Field{
		Values: []string{value},
		Spans:  map[uint32][]Span{0: {{300, 302}}},
	}, opts)
	s, _ := got.(string)
	if !strings.Contains(s, "<em>福彩</em>") {
		t.Fatalf("长文本未高亮: %q", s)
	}
	if !strings.HasPrefix(s, "…") || !strings.HasSuffix(s, "…") {
		t.Fatalf("长文本应带省略号: %q", s)
	}
	if len([]rune(s)) > opts.FragmentRunes+16 {
		t.Fatalf("片段过长: %d", len([]rune(s)))
	}
}

func TestRenderEmoji(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"a😀b"},
		Spans:  map[uint32][]Span{0: {{1, 2}}},
	}, DefaultOptions())
	if got != "a<em>😀</em>b" {
		t.Fatalf("emoji 高亮不符: %q", got)
	}
}

func TestRenderNoSpans(t *testing.T) {
	if got := RenderField(Field{Values: []string{"无命中"}}, DefaultOptions()); got != nil {
		t.Fatalf("无命中应返回 nil: %#v", got)
	}
}

func TestRenderShortValueWithoutHit(t *testing.T) {
	got := RenderField(Field{
		Values: []string{"命中", "未命中"},
		Spans:  map[uint32][]Span{0: {{0, 2}}},
	}, DefaultOptions())
	arr := got.([]string)
	if arr[0] != "<em>命中</em>" || arr[1] != "未命中" {
		t.Fatalf("多值未命中处理不符: %v", arr)
	}
}

func TestRenderInvalidUTF8(t *testing.T) {
	value := string([]byte{0xff, 0xfe, 'a', 'b'})
	got := RenderField(Field{
		Values: []string{value},
		Spans:  map[uint32][]Span{0: {{2, 3}}},
	}, DefaultOptions())
	if got == nil {
		t.Fatal("非法 UTF-8 不应 panic/返回 nil")
	}
	_ = got
}

func BenchmarkRenderField(b *testing.B) {
	value := strings.Repeat("本期福彩双色球开奖，号码公布。", 40)
	spans := map[uint32][]Span{0: {{4, 6}, {160, 162}}}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = RenderField(Field{Values: []string{value}, Spans: spans}, DefaultOptions())
	}
}
