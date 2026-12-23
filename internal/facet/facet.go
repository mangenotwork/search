// Package facet 提供标签/facet 的排序与截断规则（纯函数，便于单测）。
//
// 统计口径（v1.0.6 起固定）：
//   - count = **包含该值的存活文档数**（文档频率，不是出现次数；同一篇文档里重复出现的值只算一次）；
//   - 默认按 count 降序，count 相同时按值字典序升序（保证结果可复现、可翻页）；
//   - min_count 先过滤，再截断到 size；total 返回过滤后的候选数（不是截断后的条数）。
package facet

import "sort"

// Value 是一个 facet 值及其文档数。
type Value struct {
	Value string `json:"value"`
	Count uint32 `json:"count"`
}

// TopN 按统计口径挑出前 size 个值，并返回过滤后的候选总数。
//
// byTerm=false：count 降序，同 count 按值升序；
// byTerm=true ：仅按值升序（用于浏览整张标签表）。
func TopN(counts map[string]uint32, size int, minCount uint32, byTerm bool) ([]Value, int) {
	if size < 0 {
		size = 0
	}
	cands := make([]Value, 0, len(counts))
	for v, c := range counts {
		if c == 0 || c < minCount {
			continue
		}
		cands = append(cands, Value{Value: v, Count: c})
	}
	sortValues(cands, byTerm)
	total := len(cands)
	if size > 0 && len(cands) > size {
		cands = cands[:size]
	}
	if size == 0 {
		cands = nil
	}
	return cands, total
}

// sortValues 按固定口径排序：count 降序 + 值升序，或纯值升序。
func sortValues(vals []Value, byTerm bool) {
	sort.Slice(vals, func(i, j int) bool {
		if !byTerm && vals[i].Count != vals[j].Count {
			return vals[i].Count > vals[j].Count
		}
		return vals[i].Value < vals[j].Value
	})
}

// Group 是一个分组及其文档数。
type Group struct {
	Value string `json:"value"`
	Count uint32 `json:"count"`
}

// TopGroups 按 count 降序 + 组值升序挑出前 limit 个分组，并返回分组总数。
func TopGroups(counts map[string]uint32, limit int) ([]Group, int) {
	if limit < 0 {
		limit = 0
	}
	groups := make([]Group, 0, len(counts))
	for v, c := range counts {
		if c == 0 {
			continue
		}
		groups = append(groups, Group{Value: v, Count: c})
	}
	sort.Slice(groups, func(i, j int) bool {
		if groups[i].Count != groups[j].Count {
			return groups[i].Count > groups[j].Count
		}
		return groups[i].Value < groups[j].Value
	})
	total := len(groups)
	if limit > 0 && len(groups) > limit {
		groups = groups[:limit]
	}
	if limit == 0 {
		groups = nil
	}
	return groups, total
}
