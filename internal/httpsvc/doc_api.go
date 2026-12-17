package httpsvc

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/segment"
)

type docBody struct {
	URL       string                        `json:"url"`
	OrderInt  float64                       `json:"order_int"`
	Timestamp int64                         `json:"timestamp"`
	Fields    map[string]segment.FieldValue `json:"fields"`
}

func (b *docBody) toDocument(key string) engine.Document {
	fields := make(map[string][]string, len(b.Fields))
	for name, v := range b.Fields {
		fields[name] = []string(v)
	}
	return engine.Document{
		Key: key, URL: b.URL, OrderInt: b.OrderInt, Timestamp: b.Timestamp, Fields: fields,
	}
}

func (s *Server) handleDocUpsert(w http.ResponseWriter, r *http.Request) {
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
	var body docBody
	if err := decodeJSON(r, &body); err != nil {
		WriteError(w, r, err)
		return
	}
	result, err := ix.UpsertDocument(body.toDocument(key))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"key": key, "result": result})
}

func (s *Server) handleDocGet(w http.ResponseWriter, r *http.Request) {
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
	doc, err := ix.GetDoc(key)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	include := splitCSV(r.URL.Query().Get("include_fields"))
	WriteOK(w, r, map[string]any{
		"key":    doc.Key,
		"url":    doc.URL,
		"fields": storedFieldsToAny(doc.Fields, include),
	})
}

func (s *Server) handleDocDelete(w http.ResponseWriter, r *http.Request) {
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
	deleted, err := ix.Delete(key)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"key": key, "deleted": deleted})
}

type bulkDelete struct {
	Key string `json:"key"`
}

type bulkLine struct {
	Key       string                        `json:"key"`
	URL       string                        `json:"url"`
	OrderInt  float64                       `json:"order_int"`
	Timestamp int64                         `json:"timestamp"`
	Fields    map[string]segment.FieldValue `json:"fields"`
	Delete    *bulkDelete                   `json:"delete"`
}

type bulkError struct {
	Line int    `json:"line"`
	Key  string `json:"key"`
	Msg  string `json:"msg"`
}

func (s *Server) handleBulk(w http.ResponseWriter, r *http.Request) {
	ix, err := s.openIndex(r.PathValue("name"))
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	// 批量写入耗时可达分钟级（GC 压力下更明显），用独立超时而非 HTTP WriteTimeout。
	if d := s.cfg.Server.IngestTimeout.Std(); d > 0 {
		var cancel context.CancelFunc
		_, cancel = context.WithTimeout(r.Context(), d)
		defer cancel()
	}
	var reader io.Reader = r.Body
	if strings.EqualFold(r.Header.Get("Content-Encoding"), "gzip") {
		zr, err := gzip.NewReader(r.Body)
		if err != nil {
			writeEngineError(w, r, engine.BadRequest("gzip 解压失败: %v", err))
			return
		}
		defer func() { _ = zr.Close() }()
		reader = zr
	}

	start := time.Now()
	counts := struct {
		received int
		indexed  int
		updated  int
		deleted  int
		failed   int
	}{}
	errs := make([]bulkError, 0, 8)

	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 64*1024), 4<<20)
	line := 0
	for scanner.Scan() {
		line++
		raw := strings.TrimSpace(scanner.Text())
		if raw == "" {
			continue
		}
		counts.received++
		var bl bulkLine
		if err := json.Unmarshal([]byte(raw), &bl); err != nil {
			counts.failed++
			appendBulkError(&errs, line, "", "JSON 解析失败: "+err.Error())
			continue
		}
		if bl.Delete != nil {
			if bl.Delete.Key == "" {
				counts.failed++
				appendBulkError(&errs, line, "", "delete.key 不能为空")
				continue
			}
			deleted, err := ix.Delete(bl.Delete.Key)
			if err != nil {
				counts.failed++
				appendBulkError(&errs, line, bl.Delete.Key, err.Error())
				continue
			}
			if deleted {
				counts.deleted++
			} else {
				counts.failed++
				appendBulkError(&errs, line, bl.Delete.Key, "文档不存在")
			}
			continue
		}
		if bl.Key == "" {
			counts.failed++
			appendBulkError(&errs, line, "", "key 不能为空")
			continue
		}
		body := docBody{
			URL: bl.URL, OrderInt: bl.OrderInt, Timestamp: bl.Timestamp, Fields: bl.Fields,
		}
		result, err := ix.UpsertDocument(body.toDocument(bl.Key))
		if err != nil {
			counts.failed++
			appendBulkError(&errs, line, bl.Key, err.Error())
			continue
		}
		if result == "created" {
			counts.indexed++
		} else {
			counts.updated++
		}
	}
	if err := scanner.Err(); err != nil {
		writeEngineError(w, r, engine.BadRequest("读取批量数据失败: %v", err))
		return
	}

	WriteOK(w, r, map[string]any{
		"received": counts.received,
		"indexed":  counts.indexed,
		"updated":  counts.updated,
		"deleted":  counts.deleted,
		"failed":   counts.failed,
		"errors":   errs,
		"took_ms":  float64(time.Since(start).Microseconds()) / 1000.0,
	})
}

func appendBulkError(errs *[]bulkError, line int, key, msg string) {
	if len(*errs) >= 100 {
		return
	}
	*errs = append(*errs, bulkError{Line: line, Key: key, Msg: msg})
}

func (s *Server) handleDocTerms(w http.ResponseWriter, r *http.Request) {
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
	terms := splitCSV(r.URL.Query().Get("terms"))
	if len(terms) == 0 {
		writeEngineError(w, r, engine.BadRequest("缺少 terms 参数"))
		return
	}
	fields := splitCSV(r.URL.Query().Get("fields"))
	matches, err := ix.TermPositions(key, terms, fields)
	if err != nil {
		writeEngineError(w, r, err)
		return
	}
	WriteOK(w, r, map[string]any{"key": key, "matches": matches})
}

// docKey 取路径里的 key 并做基本校验。
//
// 客户端应先用 url.PathEscape / encodeURIComponent 编码 key；Go 的 ServeMux 会解码一次，
// 因此这里拿到的是原始 key（中文、空格、"/" 都可用）。key 允许包含 "/"（层级 key），
// 路由用 {key...} 通配匹配；但 B 端点（/docs/{key}/terms）只支持单段 key。
func docKey(r *http.Request) (string, error) {
	k := r.PathValue("key")
	if strings.TrimSpace(k) == "" {
		return "", engine.BadRequest("key 不能为空")
	}
	return k, nil
}
