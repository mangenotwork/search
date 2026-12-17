// Package autotag 从一篇文档的词频统计中提取"最合理的几个标签"。
//
// 设计要点：
//   - 打分用 TF-IDF 变体：tf 饱和（tf/(tf+1)）× idf（基于全库 df）× 标题加权；
//   - df 来自**当前语料**，因此同一篇文章在不同写作阶段会得到不同标签（这是"动态"的来源）；
//   - 过滤掉单字、纯数字/符号、语料里只出现 1 次的词（除非语料很小）、停用词；
//   - 排序稳定（分数相同按词字典序），便于复现与测试。
//
// 本包是纯函数，不依赖索引结构，便于单测与替换算法。
package autotag

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

// Candidate 是一个候选词在本篇文档中的统计。
type Candidate struct {
	Term     string
	TF       uint32 // 该词在这篇文档里出现次数（跨参与字段合计）
	DF       uint32 // 全库出现该词的文档数
	TitleHit bool   // 是否在该文档的标题类字段出现过
}

// Params 控制提取行为。
type Params struct {
	Size       int     // 取前 N 个，默认 5
	MinDF      uint32  // 最小文档频率，默认 0=不过滤（标签恰恰来自"本文独有的词"，其 df 天然很小）
	MinTF      uint32  // 最小本文词频，默认 2；标题命中的词放宽到 1
	MinRunes   int     // 最短词长（rune），默认 2
	MaxRunes   int     // 最长词长（rune），默认 24
	TitleBoost float64 // 标题命中的加权倍数，默认 2.0
	Stopwords  map[string]struct{}
}

// Tag 是一个提取结果。
type Tag struct {
	Term  string  `json:"term"`
	Score float64 `json:"score"`
	TF    uint32  `json:"tf"`
	DF    uint32  `json:"df"`
}

// DefaultParams 返回默认参数（size=5、min_df=1、min_tf=2、min_runes=2、max_runes=24、标题加权 2x）。
func DefaultParams() Params {
	return Params{
		Size:       5,
		MinDF:      0,
		MinTF:      2,
		MinRunes:   2,
		MaxRunes:   24,
		TitleBoost: 2.0,
		Stopwords:  DefaultStopwords(),
	}
}

// Normalize 补默认值并做边界收敛。
func (p Params) Normalize(totalDocs uint32) Params {
	if p.Size <= 0 {
		p.Size = 5
	}
	if p.Size > 32 {
		p.Size = 32
	}
	if p.MinRunes <= 0 {
		p.MinRunes = 2
	}
	if p.MaxRunes <= 0 {
		p.MaxRunes = 24
	}
	if p.MaxRunes < p.MinRunes {
		p.MaxRunes = p.MinRunes
	}
	if p.TitleBoost <= 0 {
		p.TitleBoost = 1.0
	}
	if p.Stopwords == nil {
		p.Stopwords = DefaultStopwords()
	}
	if p.MinDF == 0 {
		// 0 = 不按文档频率过滤（默认）：新写文档的特色词 df 天然为 0/1
	}
	if p.MinTF == 0 {
		p.MinTF = 2
	}
	// 小语料（新站刚起步）时放宽本文词频：只出现 1 次也算，否则几乎提不出标签。
	if totalDocs > 0 && totalDocs < 10 && p.MinTF > 1 {
		p.MinTF = 1
	}
	return p
}

// Extract 从候选里挑出前 N 个标签。
func Extract(cands []Candidate, totalDocs uint32, p Params) []Tag {
	p = p.Normalize(totalDocs)
	if len(cands) == 0 {
		return nil
	}
	if totalDocs == 0 {
		totalDocs = 1
	}

	type scored struct {
		tag Tag
	}
	seen := make(map[string]struct{}, len(cands))
	out := make([]scored, 0, len(cands))
	for _, c := range cands {
		term := strings.TrimSpace(c.Term)
		if term == "" {
			continue
		}
		if _, dup := seen[term]; dup {
			continue
		}
		seen[term] = struct{}{}
		if !acceptable(term, p) {
			continue
		}
		if c.DF < p.MinDF {
			continue
		}
		// 纯 ASCII 词（英文/代码标识符）需要"跨文档证据"：至少 2 篇文档出现过。
		// 中文词由分词器已做过"是否成词"的判定，不需要这条；而代码里的
		// `addtohead`/`myint` 这类标识符往往只在一篇里高频出现，靠 df 门槛挡掉。
		if !hasHan(term) && asciiMinDF(totalDocs) > 1 && c.DF < asciiMinDF(totalDocs) {
			continue
		}
		// 降噪靠"本文词频"：过路词（只出现 1 次且不在标题）不当标签；
		// 本文独有的重要词（df=1 但 tf 高或出现在标题）应当保留。
		if c.TF < p.MinTF && !c.TitleHit {
			continue
		}
		if c.TF == 0 {
			continue
		}
		// tf 饱和，避免长文里高频虚词靠次数压过关键词
		tfScore := float64(c.TF) / (float64(c.TF) + 1.0)
		df := c.DF
		if df > totalDocs {
			df = totalDocs
		}
		idf := math.Log(1 + (float64(totalDocs)-float64(df)+0.5)/(float64(df)+0.5))
		if idf < 0 {
			idf = 0
		}
		score := tfScore * idf
		if c.TitleHit {
			score *= 1 + p.TitleBoost
		}
		if score <= 0 {
			continue
		}
		out = append(out, scored{tag: Tag{Term: term, Score: score, TF: c.TF, DF: c.DF}})
	}

	sort.Slice(out, func(i, j int) bool {
		if out[i].tag.Score != out[j].tag.Score {
			return out[i].tag.Score > out[j].tag.Score
		}
		return out[i].tag.Term < out[j].tag.Term
	})
	if len(out) > p.Size {
		out = out[:p.Size]
	}
	tags := make([]Tag, 0, len(out))
	for _, s := range out {
		tags = append(tags, s.tag)
	}
	return tags
}

// acceptable 判断一个词是否适合当标签。
func acceptable(term string, p Params) bool {
	if _, stop := p.Stopwords[term]; stop {
		return false
	}
	runes := []rune(term)
	if len(runes) < p.MinRunes || len(runes) > p.MaxRunes {
		return false
	}
	// 纯汉字词不应以虚词结尾：`折叠为`（折叠+为）、`更好的` 这类组合不是"标签"。
	// 只检查结尾，避免误杀 `有效词`（含"有"）这类正常词。
	if !strings.ContainsAny(term, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789") {
		if len(runes) > 1 {
			if _, stop := p.Stopwords[string(runes[len(runes)-1])]; stop {
				return false
			}
		}
	}
	// 至少一半字符是字母/汉字：过滤纯数字、纯符号、表情
	letters := 0
	for _, r := range runes {
		// 汉字属于 Lo 类别，IsLetter 已覆盖；数字/符号不计入
		if unicode.IsLetter(r) {
			letters++
		}
	}
	if letters*2 < len(runes) {
		return false
	}
	return true
}

// MergeStopwords 合并内置停用词与额外词表（逗号/空白分隔）。
func MergeStopwords(extra string) map[string]struct{} {
	out := DefaultStopwords()
	for _, w := range strings.FieldsFunc(extra, func(r rune) bool {
		return r == ',' || r == '，' || unicode.IsSpace(r)
	}) {
		w = strings.TrimSpace(strings.ToLower(w))
		if w != "" {
			out[w] = struct{}{}
		}
	}
	return out
}

// DefaultStopwords 内置停用词（保守：只放高频虚词，避免误杀技术词）。
func DefaultStopwords() map[string]struct{} {
	var words = []string{
		// 中文虚词
		"的", "了", "和", "是", "在", "有", "也", "就", "都", "而", "及", "与", "或",
		"你", "我", "他", "她", "它", "这", "那", "之", "其", "被", "把", "为", "以",
		"于", "从", "到", "对", "向", "让", "给", "着", "过", "很", "更", "最", "会",
		"能", "可以", "如果", "因为", "所以", "虽然", "但是", "然后", "以及", "这个",
		"那个", "我们", "你们", "他们", "什么", "怎么", "如何", "一些", "一个", "进行",
		"通过", "已经", "需要", "使用", "支持", "包括", "例如", "比如", "同时", "时候", "用于", "使得", "以及", "并且", "其中", "此外",
		"问题", "地方", "方面", "情况", "内容", "部分", "方法", "方式", "过程", "结果",
		// 英文高频虚词
		"the", "a", "an", "of", "to", "in", "and", "or", "for", "is", "are", "was",
		"were", "be", "been", "on", "at", "by", "with", "from", "as", "that", "this",
		"these", "those", "it", "its", "we", "you", "they", "he", "she", "i", "not",
		"no", "but", "if", "then", "than", "so", "do", "does", "did", "have", "has",
		"had", "will", "would", "can", "could", "should", "may", "might", "must",
		"about", "into", "over", "after", "before", "between", "out", "up", "down",
		"off", "more", "most", "other", "some", "any", "all", "both", "each", "few",
		"many", "much", "such", "own", "same", "too", "very", "just", "only", "also",
	}
	// 只收录 1-2 个字符的中文虚词也照收（上面已列出），英文短词同样直接匹配
	out := make(map[string]struct{}, len(words))
	for _, w := range words {
		out[w] = struct{}{}
	}
	return out
}

// asciiMinDF 返回纯 ASCII 候选词要求的最小文档频率。
//
// 小语料（<10 篇）时退化为 1：新站前几篇不应因为没有英文标签而拿不到标签。
func asciiMinDF(totalDocs uint32) uint32 {
	if totalDocs > 0 && totalDocs < 10 {
		return 1
	}
	return 2
}

// hasHan 判断词里是否含汉字。
func hasHan(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}
