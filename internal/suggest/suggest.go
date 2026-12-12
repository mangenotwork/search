// Package suggest 提供词项前缀联想与拼音/首字母联想。
package suggest

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Term 是联想词典中的一个词项。
type Term struct {
	Text      string
	DF        uint32
	FieldMask uint64
}

// Options 是联想索引构建参数。
type Options struct {
	MaxVisitNodes    int
	MemoryLimitBytes int64
	Pinyin           bool
	Polyphonic       bool
	MaxVariants      int
	KeyMaxBytes      int
}

// Request 是一次联想查询。
type Request struct {
	Query      string
	Size       int
	FieldMask  uint64
	Type       string // auto/term/pinyin
	AllowEmpty bool
}

// Item 是一条联想结果。
type Item struct {
	Text      string
	DF        uint32
	Fields    []uint16
	MatchedBy string // term/full_pinyin/initials
}

// Result 是一次联想查询的结果。
type Result struct {
	Items           []Item
	Mode            string // term/fallback/pinyin
	PinyinAvailable bool
	Truncated       bool
}

// Snapshot 是不可变的联想索引快照。
type Snapshot struct {
	terms  []Term // 已按 Text 排序并合并
	root   *node
	mode   string
	py     []pyEntry
	pyBlk  []uint32 // 每 64 条的最大 df
	opts   Options
	pinyin bool
}

const defaultMaxVisit = 200000

// Build 构建联想快照。
func Build(terms []Term, opts Options) (*Snapshot, error) {
	if opts.MaxVisitNodes <= 0 {
		opts.MaxVisitNodes = defaultMaxVisit
	}
	if opts.MaxVariants <= 0 {
		opts.MaxVariants = 4
	}
	if opts.KeyMaxBytes <= 0 {
		opts.KeyMaxBytes = 64
	}
	merged := mergeTerms(terms)
	s := &Snapshot{terms: merged, opts: opts, mode: "trie"}

	// 内存估算：trie 节点约 64B/term；超限则降级为有序词典扫描。
	if opts.MemoryLimitBytes > 0 && int64(len(merged))*64 > opts.MemoryLimitBytes {
		s.mode = "fallback"
	} else {
		s.root = &node{}
		for _, t := range merged {
			insert(s.root, []byte(t.Text), t.DF, t.FieldMask)
		}
		computeMaxDF(s.root)
	}

	if opts.Pinyin && len(merged) > 0 {
		entries, err := buildPinyin(merged, opts)
		if err != nil {
			return nil, err
		}
		estimated := int64(len(entries)) * 40
		if opts.MemoryLimitBytes > 0 && estimated > opts.MemoryLimitBytes {
			s.pinyin = false
		} else {
			s.py = entries
			s.pyBlk = make([]uint32, (len(entries)+63)/64)
			for i, e := range entries {
				b := i / 64
				if e.DF > s.pyBlk[b] {
					s.pyBlk[b] = e.DF
				}
			}
			s.pinyin = true
		}
	}
	return s, nil
}

// Terms 返回合并后的词项数。
func (s *Snapshot) Terms() []Term { return s.terms }

// Mode 返回当前索引模式。
func (s *Snapshot) Mode() string { return s.mode }

// PinyinAvailable 返回拼音索引是否可用。
func (s *Snapshot) PinyinAvailable() bool { return s.pinyin }

// Suggest 执行一次联想查询。
func (s *Snapshot) Suggest(req Request) Result {
	size := req.Size
	if size <= 0 {
		size = 10
	}
	if size > 50 {
		size = 50
	}
	res := Result{Mode: s.mode, PinyinAvailable: s.pinyin, Items: []Item{}}

	kind := req.Type
	q := req.Query
	if kind == "" || kind == "auto" {
		if containsCJK(q) {
			kind = "term"
		} else if s.pinyin {
			kind = "pinyin"
		} else {
			kind = "term"
		}
	}

	if q == "" {
		if !req.AllowEmpty {
			return res
		}
		if s.mode == "fallback" {
			res.Items, res.Truncated = s.fallbackSearch("", size, req.FieldMask)
		} else {
			res.Items, res.Truncated = s.trieSearch(nil, size, req.FieldMask)
			res.Mode = "term"
		}
		if res.Mode == "trie" {
			res.Mode = "term"
		}
		return res
	}

	if kind == "pinyin" {
		if !s.pinyin {
			res.Mode = "pinyin"
			return res
		}
		res.Items, res.Truncated = s.pinyinSearch(q, size, req.FieldMask)
		res.Mode = "pinyin"
		return res
	}

	prefix := q
	if !containsCJK(prefix) {
		prefix = strings.ToLower(prefix)
	}
	if s.mode == "fallback" {
		res.Items, res.Truncated = s.fallbackSearch(prefix, size, req.FieldMask)
		res.Mode = "fallback"
	} else {
		res.Items, res.Truncated = s.trieSearch([]byte(prefix), size, req.FieldMask)
		res.Mode = "term"
	}
	return res
}

func mergeTerms(terms []Term) []Term {
	sort.Slice(terms, func(i, j int) bool { return terms[i].Text < terms[j].Text })
	out := make([]Term, 0, len(terms))
	for _, t := range terms {
		if t.Text == "" {
			continue
		}
		if n := len(out); n > 0 && out[n-1].Text == t.Text {
			out[n-1].DF += t.DF
			out[n-1].FieldMask |= t.FieldMask
			continue
		}
		out = append(out, t)
	}
	return out
}

func fieldsFromMask(mask uint64) []uint16 {
	if mask == 0 {
		return []uint16{}
	}
	fields := make([]uint16, 0, 8)
	for i := 0; i < 64; i++ {
		if mask&(1<<uint(i)) != 0 {
			fields = append(fields, uint16(i+1))
		}
	}
	return fields
}

func containsCJK(s string) bool {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) {
			return true
		}
	}
	return false
}

func runeLen(s string) uint32 { return uint32(utf8.RuneCountInString(s)) }
