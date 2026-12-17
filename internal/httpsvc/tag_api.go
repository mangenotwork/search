package httpsvc

import (
	"net/http"
	"strings"

	"github.com/mangenotwork/search/internal/autotag"
	"github.com/mangenotwork/search/internal/engine"
)

// handleDocTags 实时抽取已存文档的标签（基于当前语料统计，不落盘）。
//
// GET /v1/indices/{name}/docs/{key}/tags?size=5
func (s *Server) handleDocTags(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	key, kerr := docKey(r)
	if kerr != nil {
		writeEngineError(w, r, kerr)
		return
	}
	size := parseIntDefault(r.URL.Query().Get("size"), 0)
	if size < 0 || size > 32 {
		writeEngineError(w, r, engine.BadRequest("size 取值 0..32"))
		return
	}
	tags, err := ix.ExtractTags(key, size)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"key": key, "tags": tags, "dynamic": true})
}

type tagExtractReq struct {
	Title   string              `json:"title"`
	Content string              `json:"content"`
	Size    int                 `json:"size"`
	Fields  map[string][]string `json:"fields"`
}

// handleTagsExtract 从任意文本抽取标签（不依赖已写文档）。
//
// POST /v1/indices/{name}/tags/extract
// body: {"title":"...","content":"...","size":5}
//
//	或 {"fields":{"title":[".."],"content":[".."]}}
func (s *Server) handleTagsExtract(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	var req tagExtractReq
	if err := decodeJSON(r, &req); err != nil {
		WriteError(w, r, err)
		return
	}
	if req.Size < 0 || req.Size > 32 {
		writeEngineError(w, r, engine.BadRequest("size 取值 0..32"))
		return
	}
	hasText := strings.TrimSpace(req.Title) != "" || strings.TrimSpace(req.Content) != ""
	if !hasText && len(req.Fields) == 0 {
		writeEngineError(w, r, engine.BadRequest("需要 title/content 或 fields"))
		return
	}
	var tags []autotag.Tag
	if len(req.Fields) > 0 {
		tags, err = ix.ExtractTagsFromFields(req.Fields, req.Size)
	} else {
		tags, err = ix.ExtractTagsFromText(req.Title, req.Content, req.Size)
	}
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"tags": tags, "dynamic": true, "size": len(tags)})
}

// handleTagsRecompute 按当前语料重算全量标签（= 在线重建）。
//
// POST /v1/indices/{name}/tags/recompute
func (s *Server) handleTagsRecompute(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	stats, err := ix.RecomputeTags()
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, stats)
}
