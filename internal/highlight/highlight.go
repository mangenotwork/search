// Package highlight 把命中位置渲染为带 <em> 片段的 HTML。
package highlight

import (
	"sort"
	"strings"
)

// Span 是 rune 偏移区间 [Start, End)。
type Span struct {
	Start int
	End   int
}

// Options 控制片段生成。
type Options struct {
	FragmentRunes int // 片段最大 rune 长度
	Fragments     int // 每字段最多片段数
	Gap           int // 相邻 span 合并间隔（rune）
	Before        string
	After         string
}

// DefaultOptions 返回默认参数。
func DefaultOptions() Options {
	return Options{FragmentRunes: 120, Fragments: 2, Gap: 4, Before: "<em>", After: "</em>"}
}

// Field 是一个字段的高亮输入。
type Field struct {
	Values []string
	Spans  map[uint32][]Span // valueIndex → spans
}

// RenderField 渲染字段：单值返回 string，多值返回 []string（每个值一段）。
func RenderField(f Field, opts Options) any {
	if opts.FragmentRunes <= 0 {
		opts.FragmentRunes = 120
	}
	if opts.Fragments <= 0 {
		opts.Fragments = 2
	}
	if opts.Gap < 0 {
		opts.Gap = 4
	}
	if opts.Before == "" {
		opts.Before = "<em>"
	}
	if opts.After == "" {
		opts.After = "</em>"
	}
	if len(f.Values) <= 1 {
		var spans []Span
		if f.Spans != nil {
			spans = f.Spans[0]
		}
		if len(spans) == 0 {
			return nil
		}
		return render(f.Values[0], spans, opts)
	}
	out := make([]string, len(f.Values))
	for vi, value := range f.Values {
		spans := f.Spans[uint32(vi)]
		if len(spans) == 0 {
			// 无命中的值：短值原样转义，长值留空，避免返回大段无关文本。
			if len([]rune(value)) <= opts.FragmentRunes*2 {
				out[vi] = escapeRunes([]rune(value))
			}
			continue
		}
		out[vi] = render(value, spans, opts)
	}
	return out
}

func render(value string, spans []Span, opts Options) string {
	runes := []rune(value)
	merged := mergeSpans(spans, len(runes), opts.Gap)
	if len(merged) == 0 {
		return ""
	}
	ctx := opts.FragmentRunes / 3
	var windows []Span
	for _, sp := range merged {
		start := sp.Start - ctx
		if start < 0 {
			start = 0
		}
		end := start + opts.FragmentRunes
		if end < sp.End {
			end = sp.End
		}
		if end > len(runes) {
			end = len(runes)
		}
		if len(windows) > 0 && start <= windows[len(windows)-1].End {
			if end > windows[len(windows)-1].End {
				windows[len(windows)-1].End = end
			}
			continue
		}
		windows = append(windows, Span{Start: start, End: end})
	}
	if len(windows) > opts.Fragments {
		windows = windows[:opts.Fragments]
	}

	piece := make([]string, 0, len(windows))
	for _, win := range windows {
		var b strings.Builder
		if win.Start > 0 {
			b.WriteString("…")
		}
		spanIdx := 0
		open := false
		for i := win.Start; i < win.End; i++ {
			for spanIdx < len(merged) && merged[spanIdx].End <= i {
				spanIdx++
			}
			if spanIdx < len(merged) && !open &&
				merged[spanIdx].Start <= i && i < merged[spanIdx].End {
				b.WriteString(opts.Before)
				open = true
			}
			b.WriteString(escapeRune(runes[i]))
			if open && (i+1 >= merged[spanIdx].End || i+1 >= win.End) {
				b.WriteString(opts.After)
				open = false
			}
		}
		if open {
			b.WriteString(opts.After)
		}
		if win.End < len(runes) {
			b.WriteString("…")
		}
		piece = append(piece, b.String())
	}
	return strings.Join(piece, " … ")
}

func mergeSpans(spans []Span, runeLen, gap int) []Span {
	if len(spans) == 0 {
		return nil
	}
	clean := make([]Span, 0, len(spans))
	for _, sp := range spans {
		if sp.Start < 0 {
			sp.Start = 0
		}
		if sp.End > runeLen {
			sp.End = runeLen
		}
		if sp.End <= sp.Start {
			continue
		}
		clean = append(clean, sp)
	}
	sort.Slice(clean, func(i, j int) bool {
		if clean[i].Start != clean[j].Start {
			return clean[i].Start < clean[j].Start
		}
		return clean[i].End < clean[j].End
	})
	out := make([]Span, 0, len(clean))
	for _, sp := range clean {
		if n := len(out); n > 0 && sp.Start <= out[n-1].End+gap {
			if sp.End > out[n-1].End {
				out[n-1].End = sp.End
			}
			continue
		}
		out = append(out, sp)
	}
	return out
}

func escapeRunes(runes []rune) string {
	var b strings.Builder
	b.Grow(len(runes))
	for _, r := range runes {
		b.WriteString(escapeRune(r))
	}
	return b.String()
}

func escapeRune(r rune) string {
	switch r {
	case '&':
		return "&amp;"
	case '<':
		return "&lt;"
	case '>':
		return "&gt;"
	case '"':
		return "&#34;"
	case '\'':
		return "&#39;"
	default:
		return string(r)
	}
}
