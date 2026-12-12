package httpsvc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/mangenotwork/search/internal/apperr"
	"github.com/mangenotwork/search/internal/engine"
)

// writeEngineError 把引擎错误映射为 HTTP 错误码。
func writeEngineError(w http.ResponseWriter, r *http.Request, err error) {
	WriteError(w, r, mapEngineError(err))
}

func mapEngineError(err error) error {
	switch {
	case errors.Is(err, engine.ErrDocNotFound):
		return apperr.New(apperr.CodeNotFound, "文档不存在", err)
	case errors.Is(err, engine.ErrIndexNotFound):
		return apperr.New(apperr.CodeNotFound, "索引不存在", err)
	case errors.Is(err, engine.ErrAlreadyExists):
		return apperr.New(apperr.CodeConflict, err.Error(), err)
	case errors.Is(err, engine.ErrInvalidArgument):
		return apperr.New(apperr.CodeBadRequest, err.Error(), err)
	case errors.Is(err, engine.ErrIndexClosed):
		return apperr.New(apperr.CodeInternal, "索引已关闭", err)
	case errors.Is(err, context.DeadlineExceeded):
		return apperr.New(apperr.CodeTimeout, "查询超时", err)
	default:
		return err
	}
}

func decodeJSON(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(v); err != nil {
		return apperr.New(apperr.CodeBadRequest, "请求体不是合法 JSON: "+err.Error(), err)
	}
	return nil
}

func (s *Server) openIndex(name string) (*engine.Index, error) {
	return s.engine.OpenIndex(name)
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	v, err := strconv.Atoi(s)
	if err != nil {
		return def
	}
	return v
}

func parseFloatDefault(s string, def float64) float64 {
	if s == "" {
		return def
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return def
	}
	return v
}

func parseBoolDefault(s string, def bool) bool {
	if s == "" {
		return def
	}
	switch strings.ToLower(s) {
	case "1", "true", "yes":
		return true
	case "0", "false", "no":
		return false
	default:
		return def
	}
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if v := strings.TrimSpace(p); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// storedFieldsToAny 把 stored 字段转成响应结构：单值输出字符串，多值输出数组。
func storedFieldsToAny(fields map[string][]string, include []string) map[string]any {
	allow := map[string]struct{}{}
	for _, name := range include {
		allow[name] = struct{}{}
	}
	out := make(map[string]any, len(fields))
	for name, vals := range fields {
		if len(allow) > 0 {
			if _, ok := allow[name]; !ok {
				continue
			}
		}
		if len(vals) == 1 {
			out[name] = vals[0]
		} else {
			out[name] = vals
		}
	}
	return out
}
