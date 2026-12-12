package suggest

import (
	"container/heap"
	"sort"
	"strings"

	"github.com/mozillazg/go-pinyin"
)

type pyKind uint8

const (
	pyFull     pyKind = 1
	pyInitials pyKind = 2
)

type pyEntry struct {
	Key  string
	Term uint32
	DF   uint32
	Mask uint64
	Kind pyKind
}

func buildPinyin(terms []Term, opts Options) ([]pyEntry, error) {
	args := pinyin.NewArgs()
	args.Style = pinyin.Normal
	args.Heteronym = opts.Polyphonic
	args.Fallback = func(r rune, a pinyin.Args) []string {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return []string{strings.ToLower(string(r))}
		}
		return nil
	}

	entries := make([]pyEntry, 0, len(terms)*2)
	cache := newRunePinyinCache(args)
	// 每个词最多 MaxVariants×2 个键，用定长小数组去重，避免每词分配一个 map
	//（1M 词项时那是 100 万次 map 分配，是构建耗时的主要来源之一）。
	var seenKey [8]string
	var seenKind [8]pyKind
	for idx, t := range terms {
		keys := cache.termKeys(t.Text, opts)
		n := 0
		add := func(key string, kind pyKind) {
			if key == "" || len(key) > opts.KeyMaxBytes {
				return
			}
			for i := 0; i < n; i++ {
				if seenKind[i] == kind && seenKey[i] == key {
					return
				}
			}
			if n >= len(seenKey) {
				return
			}
			seenKey[n] = key
			seenKind[n] = kind
			n++
			entries = append(entries, pyEntry{
				Key: key, Term: uint32(idx), DF: t.DF, Mask: t.FieldMask, Kind: kind,
			})
		}
		for _, k := range keys {
			add(k.full, pyFull)
			add(k.initials, pyInitials)
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Key != entries[j].Key {
			return entries[i].Key < entries[j].Key
		}
		if entries[i].Term != entries[j].Term {
			return entries[i].Term < entries[j].Term
		}
		return entries[i].Kind < entries[j].Kind
	})
	return entries, nil
}

type pyKeys struct {
	full     string
	initials string
}

// runePinyinCache 缓存单个字的拼音读音。
// 直接对整词调用 pinyin.Pinyin 会为每个词重复解析与分配；
// 按字缓存后，常见词表（数千到数万不同汉字）的构建开销下降一个数量级，
// 同时保持与原实现完全一致的读音集合（多音字同样取 Heteronym 结果）。
type runePinyinCache struct {
	args    pinyin.Args
	reading map[rune][]string
	initial map[string]string
}

func newRunePinyinCache(args pinyin.Args) *runePinyinCache {
	return &runePinyinCache{
		args:    args,
		reading: make(map[rune][]string, 4096),
		initial: make(map[string]string, 4096),
	}
}

// readings 返回某字的读音列表（已按 args 处理回退规则）。
func (c *runePinyinCache) readings(r rune) []string {
	if v, ok := c.reading[r]; ok {
		return v
	}
	all := pinyin.Pinyin(string(r), c.args)
	var v []string
	if len(all) > 0 {
		v = all[0]
	}
	c.reading[r] = v
	return v
}

func (c *runePinyinCache) initialOf(syllable string) string {
	if v, ok := c.initial[syllable]; ok {
		return v
	}
	v := initialOf(syllable)
	c.initial[syllable] = v
	return v
}

// termKeys 计算一个词的拼音键（全拼与首字母，含多音字变体）。
func (c *runePinyinCache) termKeys(term string, opts Options) []pyKeys {
	runes := []rune(term)
	if len(runes) == 0 {
		return nil
	}
	fullCombos := []string{""}
	initCombos := []string{""}
	maxVariants := opts.MaxVariants
	if maxVariants <= 0 {
		maxVariants = 4
	}
	for _, r := range runes {
		readings := c.readings(r)
		if len(readings) == 0 {
			continue
		}
		if !opts.Polyphonic {
			readings = readings[:1]
		}
		nextFull := make([]string, 0, len(fullCombos)*len(readings))
		nextInit := make([]string, 0, len(initCombos)*len(readings))
		for i, base := range fullCombos {
			for _, reading := range readings {
				nextFull = append(nextFull, base+reading)
				nextInit = append(nextInit, initCombos[i]+c.initialOf(reading))
			}
		}
		if len(nextFull) > maxVariants {
			nextFull = nextFull[:maxVariants]
			nextInit = nextInit[:maxVariants]
		}
		fullCombos = nextFull
		initCombos = nextInit
	}
	out := make([]pyKeys, 0, len(fullCombos))
	for i := range fullCombos {
		full := sanitizePinyin(fullCombos[i])
		ini := sanitizePinyin(initCombos[i])
		if full == "" && ini == "" {
			continue
		}
		out = append(out, pyKeys{full: full, initials: ini})
	}
	return out
}

func termPinyinKeys(term string, args pinyin.Args, opts Options) []pyKeys {
	syllables := pinyin.Pinyin(term, args)
	if len(syllables) == 0 {
		return nil
	}
	fullCombos := []string{""}
	initCombos := []string{""}
	maxVariants := opts.MaxVariants
	if maxVariants <= 0 {
		maxVariants = 4
	}

	for _, readings := range syllables {
		if len(readings) == 0 {
			continue
		}
		if !opts.Polyphonic {
			readings = readings[:1]
		}
		nextFull := make([]string, 0, len(fullCombos)*len(readings))
		nextInit := make([]string, 0, len(initCombos)*len(readings))
		for i, base := range fullCombos {
			for _, reading := range readings {
				nextFull = append(nextFull, base+reading)
				nextInit = append(nextInit, initCombos[i]+initialOf(reading))
			}
		}
		if len(nextFull) > maxVariants {
			nextFull = nextFull[:maxVariants]
			nextInit = nextInit[:maxVariants]
		}
		fullCombos = nextFull
		initCombos = nextInit
	}

	out := make([]pyKeys, 0, len(fullCombos))
	for i := range fullCombos {
		full := sanitizePinyin(fullCombos[i])
		ini := sanitizePinyin(initCombos[i])
		if full == "" && ini == "" {
			continue
		}
		out = append(out, pyKeys{full: full, initials: ini})
	}
	return out
}

func initialOf(syllable string) string {
	if syllable == "" {
		return ""
	}
	return syllable[:1]
}

func sanitizePinyin(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func normalizePinyinQuery(q string) string {
	return sanitizePinyin(q)
}

func kindString(k pyKind) string {
	if k == pyFull {
		return "full"
	}
	return "initials"
}

func (s *Snapshot) pinyinSearch(q string, k int, mask uint64) ([]Item, bool) {
	key := normalizePinyinQuery(q)
	if key == "" {
		return nil, false
	}
	start := sort.Search(len(s.py), func(i int) bool { return s.py[i].Key >= key })
	limit := k * 2
	if limit < k+2 {
		limit = k + 2
	}
	h := &candHeap{}
	heap.Init(h)
	visits := 0
	truncated := false
	for i := start; i < len(s.py); {
		if !strings.HasPrefix(s.py[i].Key, key) {
			break
		}
		block := i / 64
		blockEnd := (block + 1) * 64
		if blockEnd > len(s.py) {
			blockEnd = len(s.py)
		}
		if h.Len() >= limit && int(s.pyBlk[block]) <= int((*h)[0].df) &&
			strings.HasPrefix(s.py[blockEnd-1].Key, key) {
			visits += blockEnd - i
			if visits > s.opts.MaxVisitNodes {
				truncated = true
				break
			}
			i = blockEnd
			continue
		}
		e := s.py[i]
		visits++
		if visits > s.opts.MaxVisitNodes {
			truncated = true
			break
		}
		if e.DF > 0 && maskMatch(e.Mask, mask) {
			by := "full_pinyin"
			if e.Kind == pyInitials {
				by = "initials"
			}
			h.push(cand{text: s.terms[e.Term].Text, df: e.DF, mask: e.Mask, matchedBy: by}, limit)
		}
		i++
	}

	// 按词项去重：full_pinyin 优于 initials，同方式取更高 df。
	byText := make(map[string]Item, h.Len())
	for _, c := range *h {
		item := Item{Text: c.text, DF: c.df, Fields: fieldsFromMask(c.mask), MatchedBy: c.matchedBy}
		if old, ok := byText[item.Text]; ok {
			if old.MatchedBy == "full_pinyin" && item.MatchedBy == "initials" {
				continue
			}
			if old.MatchedBy == item.MatchedBy && old.DF >= item.DF {
				continue
			}
		}
		byText[item.Text] = item
	}
	items := make([]Item, 0, len(byText))
	for _, it := range byText {
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		if items[i].DF != items[j].DF {
			return items[i].DF > items[j].DF
		}
		return items[i].Text < items[j].Text
	})
	if len(items) > k {
		items = items[:k]
	}
	return items, truncated
}
