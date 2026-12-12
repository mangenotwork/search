// Package analysis 提供索引与查询共用的分析链。
package analysis

import (
	"fmt"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/go-ego/gse"
)

// Token 是一个分析后的词项及其位置。
type Token struct {
	Text      string
	Ordinal   uint32 // tokenizer 原始序号（过滤词会留下空洞）
	StartRune uint32
	EndRune   uint32
}

// Analyzer 把文本切成词项。
type Analyzer interface {
	Name() string
	Analyze(text string) []Token
}

// New 按类型创建分析器：zh（gse）、en（小写切分）、keyword（整串）。
func New(kind string, filterPos []string) (Analyzer, error) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "zh":
		seg, err := loadGSE()
		if err != nil {
			return nil, err
		}
		return &zhAnalyzer{seg: seg, filter: makePosFilter(filterPos)}, nil
	case "en":
		return &enAnalyzer{}, nil
	case "keyword":
		return &keywordAnalyzer{}, nil
	default:
		return nil, fmt.Errorf("未知 analyzer: %q（可选 zh/en/keyword）", kind)
	}
}

var (
	gseOnce sync.Once
	gseSeg  gse.Segmenter
	gseErr  error
)

func loadGSE() (*gse.Segmenter, error) {
	gseOnce.Do(func() {
		gseErr = gseSeg.LoadDictEmbed()
	})
	if gseErr != nil {
		return nil, fmt.Errorf("加载 gse 词典失败: %w", gseErr)
	}
	return &gseSeg, nil
}

func makePosFilter(pos []string) map[string]struct{} {
	m := make(map[string]struct{}, len(pos))
	for _, p := range pos {
		m[p] = struct{}{}
	}
	return m
}

type zhAnalyzer struct {
	seg    *gse.Segmenter
	filter map[string]struct{}
}

func (a *zhAnalyzer) Name() string { return "zh" }

func (a *zhAnalyzer) Analyze(text string) []Token {
	if text == "" {
		return nil
	}
	runeMap := buildRuneMap(text)
	segments := a.seg.Segment([]byte(text))
	tokens := make([]Token, 0, len(segments))
	var ordinal uint32
	for _, v := range segments {
		t := v.Token()
		if t == nil || t.Text() == "" {
			continue
		}
		skip := false
		if _, ok := a.filter[t.Pos()]; ok {
			skip = true
		}
		if t.Pos() == "x" && !containsEnglishAndNumber(t.Text()) {
			skip = true
		}
		if skip {
			ordinal++
			continue
		}
		start, end := v.Start(), v.End()
		tokens = append(tokens, Token{
			Text:      t.Text(),
			Ordinal:   ordinal,
			StartRune: runeMap[start],
			EndRune:   runeMap[end],
		})
		ordinal++
	}
	return tokens
}

func buildRuneMap(s string) []uint32 {
	m := make([]uint32, len(s)+1)
	var runePos uint32
	for i := 0; i < len(s); {
		m[i] = runePos
		_, size := utf8.DecodeRuneInString(s[i:])
		i += size
		runePos++
	}
	m[len(s)] = runePos
	return m
}

func containsEnglishAndNumber(s string) bool {
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			return true
		}
	}
	return false
}

type enAnalyzer struct{}

func (a *enAnalyzer) Name() string { return "en" }

func (a *enAnalyzer) Analyze(text string) []Token {
	var tokens []Token
	var ordinal uint32
	startByte := -1
	startRune := uint32(0)
	var runePos uint32

	flush := func(endByte int, endRune uint32) {
		if startByte < 0 {
			return
		}
		word := strings.ToLower(text[startByte:endByte])
		tokens = append(tokens, Token{Text: word, Ordinal: ordinal, StartRune: startRune, EndRune: endRune})
		ordinal++
		startByte = -1
	}

	for byteIdx, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if startByte < 0 {
				startByte = byteIdx
				startRune = runePos
			}
		} else {
			flush(byteIdx, runePos)
		}
		runePos++
	}
	flush(len(text), runePos)
	return tokens
}

type keywordAnalyzer struct{}

func (a *keywordAnalyzer) Name() string { return "keyword" }

func (a *keywordAnalyzer) Analyze(text string) []Token {
	if text == "" {
		return nil
	}
	runes := uint32(utf8.RuneCountInString(text))
	return []Token{{Text: text, Ordinal: 0, StartRune: 0, EndRune: runes}}
}
