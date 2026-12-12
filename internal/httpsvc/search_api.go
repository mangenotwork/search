package httpsvc

import (
	"context"
	"net/http"
	"time"

	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/highlight"
	"github.com/mangenotwork/search/internal/segment"
)

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	q := r.URL.Query().Get("q")
	if q == "" {
		writeEngineError(w, r, engine.BadRequest("缺少 q 参数"))
		return
	}
	withFields := parseBoolDefault(r.URL.Query().Get("with_fields"), false)
	include := splitCSV(r.URL.Query().Get("include_fields"))
	req := engine.SearchRequest{
		Query:  q,
		Fields: splitCSV(r.URL.Query().Get("fields")),
		Sort:   r.URL.Query().Get("sort"),
		Page:   parseIntDefault(r.URL.Query().Get("page"), 1),
		Size:   parseIntDefault(r.URL.Query().Get("size"), 10),
		WRel:   parseFloatDefault(r.URL.Query().Get("w_rel"), 0),
		WOrder: parseFloatDefault(r.URL.Query().Get("w_order"), 0),
		WTime:  parseFloatDefault(r.URL.Query().Get("w_time"), 0),
		K1:     parseFloatDefault(r.URL.Query().Get("k1"), 0),
		B:      parseFloatDefault(r.URL.Query().Get("b"), 0),
	}

	ctx := r.Context()
	if d := s.cfg.Server.QueryTimeout.Std(); d > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d)
		defer cancel()
	}
	res, err := ix.Search(ctx, req)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	// 慢查询日志：超过阈值时记录查询与本轮扫描信息。
	if threshold := s.cfg.Log.SlowQueryMS; threshold > 0 && res.TookMS >= float64(threshold) {
		s.log.Warn("slow_query",
			"request_id", RequestIDFrom(r.Context()),
			"index", ix.Name(),
			"q", q,
			"page", res.Page,
			"size", res.Size,
			"total", res.Total,
			"took_ms", res.TookMS,
		)
	}

	hits := make([]map[string]any, 0, len(res.Hits))
	// positions 默认关闭：为每条命中回填位置是 1M 级语料下最贵的可选操作，
	// 需要时显式 positions=true（或 highlight=true 自动开启）。
	withPositions := parseBoolDefault(r.URL.Query().Get("positions"), false)
	withHighlight := parseBoolDefault(r.URL.Query().Get("highlight"), false)
	if withHighlight {
		withPositions = true
	}
	hlFields := splitCSV(r.URL.Query().Get("hl_fields"))
	hlOpts := highlight.DefaultOptions()
	if v := parseIntDefault(r.URL.Query().Get("hl_size"), 0); v > 0 {
		hlOpts.FragmentRunes = v
	}
	if v := parseIntDefault(r.URL.Query().Get("hl_fragments"), 0); v > 0 {
		hlOpts.Fragments = v
	}
	if v := parseIntDefault(r.URL.Query().Get("hl_gap"), -1); v >= 0 {
		hlOpts.Gap = v
	}

	for _, h := range res.Hits {
		item := map[string]any{
			"key":       h.Key,
			"url":       h.URL,
			"score":     h.Score,
			"rel_score": h.RelScore,
			"order_int": h.OrderInt,
			"timestamp": h.Timestamp,
		}
		var doc *segment.StoredDoc
		if withFields || withHighlight {
			if d, err := ix.GetDoc(h.Key); err == nil {
				doc = d
			}
		}
		if withPositions || withHighlight {
			if matches, err := ix.TermPositions(h.Key, res.Terms, req.Fields); err == nil && len(matches) > 0 {
				if withPositions {
					item["matches"] = matches
				}
				if withHighlight && doc != nil {
					if hl := buildHighlight(doc, matches, hlFields, hlOpts); len(hl) > 0 {
						item["highlight"] = hl
					}
				}
			}
		}
		if withFields && doc != nil {
			item["fields"] = storedFieldsToAny(doc.Fields, include)
		}
		hits = append(hits, item)
	}
	WriteOK(w, r, map[string]any{
		"total":   res.Total,
		"page":    res.Page,
		"size":    res.Size,
		"took_ms": res.TookMS,
		"hits":    hits,
	})
}

func buildHighlight(doc *segment.StoredDoc, matches []engine.TermMatch, onlyFields []string, opts highlight.Options) map[string]any {
	allow := make(map[string]struct{}, len(onlyFields))
	for _, name := range onlyFields {
		allow[name] = struct{}{}
	}
	spans := make(map[string]map[uint32][]highlight.Span)
	for _, m := range matches {
		if len(allow) > 0 {
			if _, ok := allow[m.Field]; !ok {
				continue
			}
		}
		if _, ok := doc.Fields[m.Field]; !ok {
			continue
		}
		termLen := len([]rune(m.Term))
		if spans[m.Field] == nil {
			spans[m.Field] = make(map[uint32][]highlight.Span)
		}
		for _, pos := range m.Positions {
			spans[m.Field][m.ValueIndex] = append(spans[m.Field][m.ValueIndex], highlight.Span{
				Start: int(pos), End: int(pos) + termLen,
			})
		}
	}
	out := make(map[string]any, len(spans))
	for field, sv := range spans {
		vals, ok := doc.Fields[field]
		if !ok || len(vals) == 0 {
			continue
		}
		rendered := highlight.RenderField(highlight.Field{Values: vals, Spans: sv}, opts)
		if rendered != nil {
			out[field] = rendered
		}
	}
	return out
}

func (s *Server) handleSuggest(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	allowEmpty := parseBoolDefault(r.URL.Query().Get("empty"), true)
	res, err := ix.Suggest(engine.SuggestRequest{
		Query:      r.URL.Query().Get("q"),
		Size:       parseIntDefault(r.URL.Query().Get("size"), 0),
		Fields:     splitCSV(r.URL.Query().Get("fields")),
		Type:       r.URL.Query().Get("type"),
		AllowEmpty: &allowEmpty,
	})
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	items := make([]map[string]any, 0, len(res.Items))
	for _, it := range res.Items {
		fieldNames := make([]string, 0, len(it.Fields))
		for _, id := range it.Fields {
			if name, ok := ix.FieldName(id); ok {
				fieldNames = append(fieldNames, name)
			}
		}
		items = append(items, map[string]any{
			"text":       it.Text,
			"df":         it.DF,
			"fields":     fieldNames,
			"matched_by": it.MatchedBy,
		})
	}
	WriteOK(w, r, map[string]any{
		"q":                r.URL.Query().Get("q"),
		"items":            items,
		"mode":             res.Mode,
		"pinyin_available": res.PinyinAvailable,
		"stale_ms":         res.StaleMS,
		"truncated":        res.Truncated,
	})
}

func (s *Server) handleRebuild(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	start := time.Now()
	if err := ix.Rebuild(); err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{
		"rebuilt": true,
		"docs":    ix.Stats().LiveDocs,
		"took_ms": float64(time.Since(start).Microseconds()) / 1000.0,
	})
}

func (s *Server) handleSuggestReload(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	if err := ix.ReloadSuggest(); err != nil {
		writeEngineError(w, r, err)
		return
	}
	res, err := ix.Suggest(engine.SuggestRequest{AllowEmpty: boolPtr(true)})
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{
		"rebuilt": true,
		"mode":    res.Mode,
		"terms":   len(res.Items),
	})
}
