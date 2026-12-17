package httpsvc

import (
	"net/http"
	"sort"
	"strings"

	"github.com/mangenotwork/search/internal/analysis"
	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/segment"
)

type fieldSchemaReq struct {
	Indexed     *bool    `json:"indexed"`
	Stored      *bool    `json:"stored"`
	Weight      *float64 `json:"weight"`
	Analyzer    string   `json:"analyzer"`
	Positions   *bool    `json:"positions"`
	MultiValue  *bool    `json:"multi_value"`
	PositionGap *int     `json:"position_gap"`
	HTML        *bool    `json:"html"`
}

type settingsReq struct {
	K1           *float64 `json:"k1"`
	B            *float64 `json:"b"`
	OrderWeight  *float64 `json:"order_weight"`
	TimeWeight   *float64 `json:"time_weight"`
	TimeHalfLife *int     `json:"time_half_life_days"`
	OrderMax     *float64 `json:"order_max"`
}

type createIndexReq struct {
	Dynamic       *bool                     `json:"dynamic"`
	DefaultFields []string                  `json:"default_fields"`
	Fields        map[string]fieldSchemaReq `json:"fields"`
	Settings      *settingsReq              `json:"settings"`
}

func boolPtr(v bool) *bool { return &v }

func (s *Server) handleIndexCreate(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req createIndexReq
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	fields := make([]segment.FieldSpec, 0, len(req.Fields))
	names := make([]string, 0, len(req.Fields))
	for fieldName := range req.Fields {
		names = append(names, fieldName)
	}
	sort.Strings(names)
	indexedNames := make([]string, 0, len(names))
	for _, fieldName := range names {
		fr := req.Fields[fieldName]
		if strings.TrimSpace(fieldName) == "" {
			writeEngineError(w, r, engine.BadRequest("字段名不能为空"))
			return
		}
		spec := segment.FieldSpec{
			Name:        fieldName,
			Index:       true,
			Store:       true,
			Positions:   true,
			MultiValue:  true,
			Weight:      1.0,
			Analyzer:    "zh",
			PositionGap: 100,
		}
		if fr.Indexed != nil {
			spec.Index = *fr.Indexed
		}
		if fr.Stored != nil {
			spec.Store = *fr.Stored
		}
		if fr.Positions != nil {
			spec.Positions = *fr.Positions
		}
		if fr.MultiValue != nil {
			spec.MultiValue = *fr.MultiValue
		}
		if fr.Weight != nil {
			spec.Weight = *fr.Weight
		}
		if fr.Analyzer != "" {
			spec.Analyzer = fr.Analyzer
		}
		if fr.PositionGap != nil {
			spec.PositionGap = *fr.PositionGap
		}
		if fr.HTML != nil {
			spec.HTML = *fr.HTML
		}
		fields = append(fields, spec)
		if spec.Index {
			indexedNames = append(indexedNames, fieldName)
		}
	}
	if len(fields) == 0 {
		writeEngineError(w, r, engine.BadRequest("fields 不能为空"))
		return
	}
	// 建索引时就校验分析器：否则非法 analyzer 会被接受，直到第一次查询才报错。
	for _, spec := range fields {
		if !spec.Index {
			continue
		}
		if _, err := analysis.New(spec.Analyzer, nil); err != nil {
			writeEngineError(w, r, engine.BadRequest("字段 %s 的 analyzer %q 不可用: %v", spec.Name, spec.Analyzer, err))
			return
		}
	}

	schema := engine.Schema{
		Dynamic:       true,
		DefaultFields: req.DefaultFields,
		Fields:        fields,
	}
	if req.Dynamic != nil {
		schema.Dynamic = *req.Dynamic
	}
	if len(schema.DefaultFields) == 0 {
		schema.DefaultFields = indexedNames
	}
	if req.Settings != nil {
		st := engine.ManifestSettings{
			K1:           1.2,
			B:            0.75,
			TimeHalfLife: 30,
			OrderMax:     1.0,
		}
		if req.Settings.K1 != nil && *req.Settings.K1 > 0 {
			st.K1 = *req.Settings.K1
		}
		if req.Settings.B != nil && *req.Settings.B > 0 {
			st.B = *req.Settings.B
		}
		if req.Settings.OrderWeight != nil {
			st.OrderWeight = *req.Settings.OrderWeight
		}
		if req.Settings.TimeWeight != nil {
			st.TimeWeight = *req.Settings.TimeWeight
		}
		if req.Settings.TimeHalfLife != nil && *req.Settings.TimeHalfLife > 0 {
			st.TimeHalfLife = *req.Settings.TimeHalfLife
		}
		if req.Settings.OrderMax != nil && *req.Settings.OrderMax > 0 {
			st.OrderMax = *req.Settings.OrderMax
		}
		schema.Settings = &st
	}

	ix, err := s.engine.CreateIndexWithSchema(name, schema)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"name": ix.Name(), "created": true})
}

func (s *Server) handleIndexList(w http.ResponseWriter, r *http.Request) {
	names := s.engine.IndexNames()
	items := make([]map[string]any, 0, len(names))
	for _, name := range names {
		item := map[string]any{"name": name}
		if ix, ok := s.engine.Index(name); ok {
			item["docs"] = ix.Stats().Docs
			item["live_docs"] = ix.Stats().LiveDocs
		}
		items = append(items, item)
	}
	WriteOK(w, r, map[string]any{"indices": items})
}

func (s *Server) handleIndexGet(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{
		"name":   ix.Name(),
		"schema": ix.Schema(),
		"stats":  ix.Stats(),
	})
}

func (s *Server) handleIndexDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.engine.DeleteIndex(r.PathValue("name")); err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"deleted": true})
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{
		"name":   ix.Name(),
		"stats":  ix.Stats(),
		"schema": ix.Schema(),
		"memory": s.engine.MemoryStats(),
	})
}
