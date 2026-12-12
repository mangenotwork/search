package engine

import (
	"fmt"
	"sort"
)

// TermMatch 是某文档内一个词在某字段/某值上的位置集合。
type TermMatch struct {
	Term       string   `json:"term"`
	Field      string   `json:"field"`
	ValueIndex uint32   `json:"value_index"`
	Positions  []uint32 `json:"positions"`
}

// TermPositions 返回指定文档中这些词的位置（B 端点）。
func (ix *Index) TermPositions(key string, terms []string, fieldNames []string) ([]TermMatch, error) {
	if len(terms) == 0 {
		return []TermMatch{}, nil
	}
	if len(terms) > 32 {
		return nil, fmt.Errorf("%w: terms 数量超过 32", ErrInvalidArgument)
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return nil, ErrIndexClosed
	}
	e, ok := ix.km.Get(key)
	if !ok || e.Deleted {
		return nil, ErrDocNotFound
	}
	fieldIDs, err := ix.resolveFieldsLocked(fieldNames)
	if err != nil {
		return nil, err
	}

	var byFieldLocal func(fieldID uint16, term string) ([]positionLike, bool, error)
	if isMemID(e.Ref.SegmentID) {
		mem := ix.memtableByID(e.Ref.SegmentID)
		if mem == nil {
			return nil, ErrDocNotFound
		}
		byFieldLocal = func(fieldID uint16, term string) ([]positionLike, bool, error) {
			entries, ok := mem.PostingList(term, fieldID)
			if !ok {
				return nil, false, nil
			}
			for _, entry := range entries {
				if entry.LocalDocID != e.Ref.LocalDocID || !mem.Live(entry.LocalDocID) {
					continue
				}
				out := make([]positionLike, 0, len(entry.Positions))
				for _, p := range entry.Positions {
					out = append(out, positionLike{value: p.ValueIdx, start: p.StartRune})
				}
				return out, true, nil
			}
			return nil, false, nil
		}
	} else {
		r, ok := ix.segByID[e.Ref.SegmentID]
		if !ok {
			return nil, ErrDocNotFound
		}
		byFieldLocal = func(fieldID uint16, term string) ([]positionLike, bool, error) {
			list, ok, err := r.List(fieldID, term)
			if err != nil || !ok {
				return nil, false, err
			}
			idx, found, err := list.FindDoc(e.Ref.LocalDocID)
			if err != nil || !found {
				return nil, false, err
			}
			pos, err := list.Positions(idx)
			if err != nil {
				return nil, false, err
			}
			out := make([]positionLike, 0, len(pos))
			for _, p := range pos {
				out = append(out, positionLike{value: p.ValueIdx, start: p.StartRune})
			}
			return out, true, nil
		}
	}

	matches := make([]TermMatch, 0, len(terms)*len(fieldIDs))
	seenTerms := make(map[string]struct{}, len(terms))
	for _, term := range terms {
		if term == "" {
			continue
		}
		if _, dup := seenTerms[term]; dup {
			continue
		}
		seenTerms[term] = struct{}{}
		for _, fid := range fieldIDs {
			spec, ok := ix.fieldByID[fid]
			if !ok || !spec.Positions {
				continue
			}
			positions, found, err := byFieldLocal(fid, term)
			if err != nil {
				return nil, err
			}
			if !found || len(positions) == 0 {
				continue
			}
			groups := make(map[uint32][]uint32)
			for _, p := range positions {
				groups[p.value] = append(groups[p.value], p.start)
			}
			values := make([]uint32, 0, len(groups))
			for v := range groups {
				values = append(values, v)
			}
			sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
			for _, v := range values {
				ps := groups[v]
				sort.Slice(ps, func(i, j int) bool { return ps[i] < ps[j] })
				matches = append(matches, TermMatch{
					Term: term, Field: spec.Name, ValueIndex: v, Positions: ps,
				})
			}
		}
	}
	sort.Slice(matches, func(i, j int) bool {
		if matches[i].Term != matches[j].Term {
			return matches[i].Term < matches[j].Term
		}
		if matches[i].Field != matches[j].Field {
			return matches[i].Field < matches[j].Field
		}
		return matches[i].ValueIndex < matches[j].ValueIndex
	})
	return matches, nil
}

type positionLike struct {
	value uint32
	start uint32
}
