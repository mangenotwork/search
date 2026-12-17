// Package htmlstrip 把 HTML 片段清洗成纯文本，供倒排与 stored 使用。
//
// 目标不是"完整解析 HTML"，而是用一次线性扫描去掉对检索无意义、且会污染倒排与高亮的标签与实体：
//   - 删除 <script>/<style> 及其内容（这些内容既不该被搜到，也不该出现在摘要里）
//   - 删除注释 <!-- ... -->
//   - 块级标签替换为单个空格（避免 "a<br>b" 粘成 "ab"），内联标签直接删除
//   - 解码常见 HTML 实体（&amp; &lt; &gt; &quot; &#39; &nbsp; 及数字实体）
//   - 折叠连续空白（含换行/制表），保留单个空格
//   - 形如 "a < b" 的数学比较、`<3` 这类不是标签的尖括号原样保留
//
// 不做：反向转义（清洗结果是纯文本，渲染安全由调用方负责）、保留排版、提取链接/图片信息。
package htmlstrip

import (
	"strconv"
	"strings"
	"unicode"
)

// Options 控制清洗行为。
type Options struct {
	// CollapseSpace 把连续空白折叠成单个空格（默认行为，置 false 时保留原文换行）。
	CollapseSpace bool
}

// DefaultOptions 返回默认清洗选项。
func DefaultOptions() Options { return Options{CollapseSpace: true} }

// Strip 用默认选项清洗 HTML。
func Strip(s string) string { return StripWith(s, DefaultOptions()) }

// StripWith 按给定选项清洗 HTML。
func StripWith(s string, opts Options) string {
	if s == "" {
		return ""
	}
	// 快速路径：既没有标签也没有实体时，只做空白处理（零解析开销）。
	if !strings.ContainsAny(s, "<&") {
		if opts.CollapseSpace {
			s = collapseSpace(s)
		}
		return strings.TrimSpace(s)
	}

	var b strings.Builder
	b.Grow(len(s))

	i := 0
	for i < len(s) {
		if s[i] != '<' {
			j := strings.IndexByte(s[i:], '<')
			if j < 0 {
				b.WriteString(s[i:])
				break
			}
			b.WriteString(s[i : i+j])
			i += j
			continue
		}

		// 注释 <!-- ... -->
		if strings.HasPrefix(s[i:], "<!--") {
			end := strings.Index(s[i+4:], "-->")
			if end < 0 {
				break // 注释未闭合：丢弃到结尾
			}
			i += 4 + end + 3
			b.WriteByte(' ')
			continue
		}

		gt := strings.IndexByte(s[i:], '>')
		if gt < 0 {
			// 没有闭合的 '>'，不是标签：保留 '<' 继续
			b.WriteByte('<')
			i++
			continue
		}
		raw := s[i : i+gt+1]
		tag := s[i+1 : i+gt]
		i += gt + 1

		name, kind := classifyTag(tag)
		switch kind {
		case tagDecl:
			b.WriteByte(' ')
		case tagReal:
			if name == "script" || name == "style" {
				if close := findClosing(s, i, name); close >= 0 {
					i = close
				}
				b.WriteByte(' ')
				continue
			}
			if isBlockTag(name) {
				b.WriteByte(' ')
			}
			// 内联标签直接删除，避免把英文单词粘在一起/拆开
		default:
			// 不是标签（例如 "a < b"）：原样保留
			b.WriteString(raw)
		}
	}

	out := b.String()
	// 先解码实体（&nbsp; 也参与后面的空白折叠），再折叠空白。
	out = DecodeEntities(out)
	if opts.CollapseSpace {
		out = collapseSpace(out)
	}
	return strings.TrimSpace(out)
}

type tagKind int

const (
	tagNotTag tagKind = iota // 不是标签，原样保留
	tagReal                  // 真实标签（开/闭标签）
	tagDecl                  // <!doctype>、<?xml ?>、</> 之类，视为分隔
)

// classifyTag 判断尖括号内是否是 HTML 标签，并返回小写标签名。
//
// 判定规则：标签名必须紧跟 '<'（允许 '<' 后立即是 '/'），且以字母开头。
// 因此 " a < b" 里的 "< b" 不是标签（'<' 后是空格），会原样保留。
func classifyTag(tag string) (string, tagKind) {
	if tag == "" {
		return "", tagNotTag
	}
	t := tag
	if t[0] == '/' {
		t = t[1:]
		if t == "" {
			return "", tagDecl
		}
	}
	switch t[0] {
	case '!', '?':
		return "", tagDecl
	}
	if !isAlpha(t[0]) {
		return "", tagNotTag
	}
	end := 0
	for end < len(t) {
		c := t[end]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '/' {
			break
		}
		end++
	}
	return strings.ToLower(t[:end]), tagReal
}

func isAlpha(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// findClosing 找到 </name> 的结束位置（返回 '>' 之后的下标），找不到返回 -1。
func findClosing(s string, from int, name string) int {
	lower := strings.ToLower(s[from:])
	needle := "</" + name
	idx := 0
	for {
		pos := strings.Index(lower[idx:], needle)
		if pos < 0 {
			return -1
		}
		pos += idx
		after := pos + len(needle)
		// 边界校验：</scriptx 不算
		if after < len(lower) {
			switch lower[after] {
			case '>', ' ', '\t', '\n', '\r', '/':
			default:
				idx = after
				continue
			}
		}
		gt := strings.IndexByte(s[from+after:], '>')
		if gt < 0 {
			return len(s)
		}
		return from + after + gt + 1
	}
}

// isBlockTag 判断是否是块级/会换行的标签（这些替换为空格，其它标签直接删除）。
func isBlockTag(name string) bool {
	switch name {
	case "p", "div", "br", "hr", "li", "ul", "ol", "dl", "dt", "dd",
		"h1", "h2", "h3", "h4", "h5", "h6", "tr", "td", "th", "table",
		"section", "article", "header", "footer", "aside", "nav", "main",
		"blockquote", "pre", "figure", "figcaption", "form", "fieldset",
		"label", "option", "textarea", "summary", "details", "caption",
		"address", "iframe", "video", "audio", "canvas", "svg", "img":
		return true
	}
	return false
}

// collapseSpace 把连续空白折叠为单个空格。
func collapseSpace(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	space := false
	for _, r := range s {
		if unicode.IsSpace(r) {
			if !space {
				b.WriteByte(' ')
				space = true
			}
			continue
		}
		b.WriteRune(r)
		space = false
	}
	return b.String()
}

// DecodeEntities 解码常见 HTML 实体（也可单独用于"已是纯文本但含实体"的场景）。
func DecodeEntities(s string) string {
	if !strings.Contains(s, "&") {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	i := 0
	for i < len(s) {
		c := s[i]
		if c != '&' {
			b.WriteByte(c)
			i++
			continue
		}
		semi := strings.IndexByte(s[i:], ';')
		if semi < 0 || semi > 12 {
			b.WriteByte('&')
			i++
			continue
		}
		ent := s[i+1 : i+semi]
		decoded, ok := decodeEntity(ent)
		if !ok {
			b.WriteByte('&')
			i++
			continue
		}
		b.WriteString(decoded)
		i += semi + 1
	}
	return b.String()
}

func decodeEntity(ent string) (string, bool) {
	switch strings.ToLower(ent) {
	case "amp":
		return "&", true
	case "lt":
		return "<", true
	case "gt":
		return ">", true
	case "quot":
		return `"`, true
	case "apos", "#39":
		return "'", true
	case "nbsp":
		return " ", true
	case "mdash":
		return "—", true
	case "ndash":
		return "–", true
	case "hellip":
		return "…", true
	case "copy":
		return "©", true
	case "reg":
		return "®", true
	case "times":
		return "×", true
	case "divide":
		return "÷", true
	case "ldquo":
		return "“", true
	case "rdquo":
		return "”", true
	case "lsquo":
		return "‘", true
	case "rsquo":
		return "’", true
	}
	// 数字实体：&#123; / &#x1F600;
	if len(ent) > 1 && ent[0] == '#' {
		hex := false
		numStr := ent[1:]
		if numStr != "" && (numStr[0] == 'x' || numStr[0] == 'X') {
			hex = true
			numStr = numStr[1:]
		}
		if numStr == "" {
			return "", false
		}
		base := 10
		if hex {
			base = 16
		}
		v, err := strconv.ParseInt(numStr, base, 32)
		if err != nil || v <= 0 || v > unicode.MaxRune {
			return "", false
		}
		return string(rune(v)), true
	}
	return "", false
}
