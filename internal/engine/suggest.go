package engine

import (
	"fmt"
	"sort"
	"time"

	"github.com/mangenotwork/search/internal/segment"
	"github.com/mangenotwork/search/internal/suggest"
)

// SuggestRequest 是一次联想查询。
type SuggestRequest struct {
	Query      string
	Size       int
	Fields     []string
	Type       string // auto/term/pinyin
	AllowEmpty *bool
}

// SuggestResult 是联想结果。
type SuggestResult struct {
	Items           []suggest.Item `json:"items"`
	Mode            string         `json:"mode"`
	PinyinAvailable bool           `json:"pinyin_available"`
	Truncated       bool           `json:"truncated"`
	StaleMS         int64          `json:"stale_ms"`
}

// Suggest 执行前缀/拼音联想。
func (ix *Index) Suggest(req SuggestRequest) (*SuggestResult, error) {
	if !ix.cfg.Suggest.Enabled {
		return &SuggestResult{Items: []suggest.Item{}, Mode: "disabled"}, nil
	}
	ix.mu.Lock()
	if ix.closed {
		ix.mu.Unlock()
		return nil, ErrIndexClosed
	}
	ix.mu.Unlock()

	size := req.Size
	if size <= 0 {
		size = ix.cfg.Suggest.DefaultSize
	}
	if size > ix.cfg.Suggest.MaxSize {
		size = ix.cfg.Suggest.MaxSize
	}
	mask, err := ix.fieldMaskFor(req.Fields)
	if err != nil {
		return nil, err
	}
	allowEmpty := true
	if req.AllowEmpty != nil {
		allowEmpty = *req.AllowEmpty
	}
	typ := req.Type
	switch typ {
	case "", "auto", "term", "pinyin":
	default:
		typ = "auto"
	}

	if err := ix.ensureSuggest(); err != nil {
		return nil, err
	}

	ix.sgMu.Lock()
	snap := ix.sg
	buildAt := ix.sgBuildAt
	ix.sgMu.Unlock()
	if snap == nil {
		return nil, fmt.Errorf("联想索引未就绪")
	}
	res := snap.Suggest(suggest.Request{
		Query: req.Query, Size: size, FieldMask: mask, Type: typ, AllowEmpty: allowEmpty,
	})
	return &SuggestResult{
		Items:           res.Items,
		Mode:            res.Mode,
		PinyinAvailable: res.PinyinAvailable,
		Truncated:       res.Truncated,
		StaleMS:         time.Since(buildAt).Milliseconds(),
	}, nil
}

func (ix *Index) ensureSuggest() error {
	ix.sgMu.Lock()
	defer ix.sgMu.Unlock()
	interval := ix.cfg.Suggest.RefreshInterval.Std()
	if ix.sgBuilt && !ix.sgDirty.Load() {
		return nil
	}
	if ix.sgBuilt && interval > 0 && time.Since(ix.sgBuildAt) < interval {
		return nil
	}

	// 先清 dirty，再在 ix.mu 下取一致快照；期间的写入会重新置 dirty。
	ix.sgDirty.Store(false)
	ix.mu.Lock()
	terms, err := ix.collectSuggestTermsLocked()
	ix.mu.Unlock()
	if err != nil {
		return err
	}

	opts := suggest.Options{
		MaxVisitNodes:    ix.cfg.Suggest.MaxVisitNodes,
		MemoryLimitBytes: ix.cfg.Suggest.MemoryBytes,
		Pinyin:           ix.cfg.Suggest.Pinyin,
		Polyphonic:       ix.cfg.Suggest.PinyinPolyphonic,
		MaxVariants:      ix.cfg.Suggest.PinyinMaxVariants,
		KeyMaxBytes:      ix.cfg.Suggest.PinyinKeyMaxBytes,
	}
	snap, err := suggest.Build(terms, opts)
	if err != nil {
		return fmt.Errorf("构建联想索引失败: %w", err)
	}
	ix.sg = snap
	ix.sgBuilt = true
	ix.sgBuildAt = time.Now()
	return nil
}

func (ix *Index) collectSuggestTermsLocked() ([]suggest.Term, error) {
	out := make([]suggest.Term, 0, 1024)
	for _, r := range ix.segments {
		err := r.Terms().Iterate(func(info *segment.TermInfo) error {
			var mask uint64
			for _, f := range info.Fields {
				if f.FieldID >= 1 && f.FieldID <= 64 {
					mask |= 1 << uint(f.FieldID-1)
				}
			}
			out = append(out, suggest.Term{Text: info.Term, DF: info.DF, FieldMask: mask})
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	out = append(out, ix.mem.Terms()...)
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	return out, nil
}

func (ix *Index) fieldMaskFor(names []string) (uint64, error) {
	ids := ix.defaultFields
	if len(names) > 0 {
		ids = ids[:0:0]
		for _, name := range names {
			spec, ok := ix.fieldByName[name]
			if !ok || !spec.Index {
				return 0, fmt.Errorf("未知字段: %s", name)
			}
			ids = append(ids, spec.ID)
		}
	}
	var mask uint64
	for _, id := range ids {
		if id < 1 || id > 64 {
			return 0, fmt.Errorf("字段 ID %d 超出联想支持的 1..64 范围", id)
		}
		mask |= 1 << uint(id-1)
	}
	return mask, nil
}
