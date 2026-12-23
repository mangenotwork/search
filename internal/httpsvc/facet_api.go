package httpsvc

import (
	"net/http"
	"strings"

	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/facet"
)

const (
	// facetMaxSize 是 TopN / facet 单字段返回条数上限。
	facetMaxSize = 200
	// facetMaxFields 是 /facets 一次允许统计的字段数上限（与引擎侧一致）。
	facetMaxFields = 8
)

// facetEntry 是一条 facet 计数。
type facetEntry struct {
	Value string  `json:"value"`
	Count uint32  `json:"count"`
	Ratio float64 `json:"ratio"`
}

// tagTopItem 是一条标签 TopN 计数（沿用 tag 接口的 term 命名）。
type tagTopItem struct {
	Term  string  `json:"term"`
	Count uint32  `json:"count"`
	Ratio float64 `json:"ratio"`
}

// handleTagsTop 全库标签 TopN 聚合。
//
// GET /v1/indices/{name}/tags/top?field=auto_tags&size=20&min_count=1&sort=count
//
// 统计口径：count = 包含该标签的存活文档数（文档频率），默认按 count 降序、
// count 相同按标签字典序升序；ratio = count / docs。
func (s *Server) handleTagsTop(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	field := strings.TrimSpace(r.URL.Query().Get("field"))
	if field == "" {
		field = ix.TagFieldName()
	}
	size := parseIntDefault(r.URL.Query().Get("size"), 20)
	if size < 1 || size > facetMaxSize {
		writeEngineError(w, r, engine.BadRequest("size 取值 1..%d", facetMaxSize))
		return
	}
	minCount := parseIntDefault(r.URL.Query().Get("min_count"), 1)
	if minCount < 0 {
		writeEngineError(w, r, engine.BadRequest("min_count 不能为负"))
		return
	}
	orderBy := strings.TrimSpace(r.URL.Query().Get("sort"))
	if orderBy == "" {
		orderBy = "count"
	}
	if orderBy != "count" && orderBy != "term" {
		writeEngineError(w, r, engine.BadRequest("sort 仅支持 count / term"))
		return
	}

	res, err := ix.Aggregate(engine.AggregateRequest{Fields: []string{field}})
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	values, total := facet.TopN(res.Values[field], size, uint32(minCount), orderBy == "term")
	items := make([]tagTopItem, 0, len(values))
	for _, v := range values {
		items = append(items, tagTopItem{
			Term:  v.Value,
			Count: v.Count,
			Ratio: ratioOf(v.Count, res.Docs),
		})
	}
	WriteOK(w, r, map[string]any{
		"field":       field,
		"size":        size,
		"order_by":    orderBy,
		"docs":        res.Docs,
		"total_terms": total,
		"items":       items,
		"source":      res.Source,
		"partial":     res.Partial,
		"cache_hit":   res.CacheHit,
		"took_ms":     res.TookMS,
	})
}

// handleFacets 通用 facet / 分组统计。
//
// GET /v1/indices/{name}/facets?fields=tags,category&size=10&min_count=1
// GET /v1/indices/{name}/facets?fields=tags&group_by=category&group_size=20
//
// 无 group_by：按字段返回全库 facet（facets: {字段: [{value,count,ratio}]}）。
// 有 group_by：按分组字段返回分组统计（groups: [{value,count,facets:{...}}]），
// 组内 ratio 的分母是该组文档数（groups[].count）。
func (s *Server) handleFacets(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	fields := normalizeFacetFields(splitCSV(r.URL.Query().Get("fields")))
	if len(fields) == 0 {
		writeEngineError(w, r, engine.BadRequest("缺少 fields 参数（逗号分隔，最多 %d 个）", facetMaxFields))
		return
	}
	if len(fields) > facetMaxFields {
		writeEngineError(w, r, engine.BadRequest("fields 最多 %d 个，当前 %d", facetMaxFields, len(fields)))
		return
	}
	size := parseIntDefault(r.URL.Query().Get("size"), 10)
	if size < 1 || size > facetMaxSize {
		writeEngineError(w, r, engine.BadRequest("size 取值 1..%d", facetMaxSize))
		return
	}
	minCount := parseIntDefault(r.URL.Query().Get("min_count"), 1)
	if minCount < 0 {
		writeEngineError(w, r, engine.BadRequest("min_count 不能为负"))
		return
	}
	groupBy := strings.TrimSpace(r.URL.Query().Get("group_by"))
	groupSize := parseIntDefault(r.URL.Query().Get("group_size"), 20)
	if groupSize < 1 || groupSize > facetMaxSize {
		writeEngineError(w, r, engine.BadRequest("group_size 取值 1..%d", facetMaxSize))
		return
	}

	res, err := ix.Aggregate(engine.AggregateRequest{Fields: fields, GroupBy: groupBy})
	if err != nil {
		writeEngineError(w, r, err)
		return
	}

	out := map[string]any{
		"fields":    fields,
		"docs":      res.Docs,
		"size":      size,
		"source":    res.Source,
		"partial":   res.Partial,
		"cache_hit": res.CacheHit,
		"took_ms":   res.TookMS,
	}
	if groupBy == "" {
		facets := make(map[string][]facetEntry, len(fields))
		for _, field := range fields {
			facets[field] = facetEntries(res.Values[field], size, uint32(minCount), res.Docs)
		}
		out["facets"] = facets
		WriteOK(w, r, out)
		return
	}

	out["group_by"] = groupBy
	out["group_size"] = groupSize
	groups, total := facet.TopGroups(res.GroupDocs, groupSize)
	out["total_groups"] = total
	groupOut := make([]map[string]any, 0, len(groups))
	for _, g := range groups {
		facets := make(map[string][]facetEntry, len(fields))
		for _, field := range fields {
			facets[field] = facetEntries(res.GroupValues[g.Value][field], size, uint32(minCount), g.Count)
		}
		groupOut = append(groupOut, map[string]any{
			"value":  g.Value,
			"count":  g.Count,
			"facets": facets,
		})
	}
	out["groups"] = groupOut
	WriteOK(w, r, out)
}

// facetEntries 把原始计数排成 facet 列表（ratio 分母为 docs）。
func facetEntries(counts map[string]uint32, size int, minCount uint32, docs uint32) []facetEntry {
	values, _ := facet.TopN(counts, size, minCount, false)
	out := make([]facetEntry, 0, len(values))
	for _, v := range values {
		out = append(out, facetEntry{Value: v.Value, Count: v.Count, Ratio: ratioOf(v.Count, docs)})
	}
	return out
}

func ratioOf(count, docs uint32) float64 {
	if docs == 0 {
		return 0
	}
	return float64(count) / float64(docs)
}

// normalizeFacetFields 去空白/去重，保留请求顺序（响应里的 fields 与入参一致）。
func normalizeFacetFields(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	return out
}
