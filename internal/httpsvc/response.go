package httpsvc

import (
	"encoding/json"
	"net/http"

	"github.com/mangenotwork/search/internal/apperr"
)

// Envelope 是统一响应结构。
type Envelope struct {
	Code      int    `json:"code"`
	Msg       string `json:"msg"`
	RequestID string `json:"request_id,omitempty"`
	Data      any    `json:"data,omitempty"`
}

// WriteJSON 输出 JSON。
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// 响应已开始写出，无法再改状态码，只能记录由调用方处理。
		_ = err
	}
}

// WriteError 把错误归一为统一错误响应。
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	ae := apperr.From(err)
	WriteJSON(w, ae.HTTPStatus, Envelope{
		Code:      int(ae.Code),
		Msg:       ae.Message,
		RequestID: RequestIDFrom(r.Context()),
	})
}

// WriteOK 输出成功响应。
func WriteOK(w http.ResponseWriter, r *http.Request, data any) {
	WriteJSON(w, http.StatusOK, Envelope{
		Code:      int(apperr.CodeOK),
		Msg:       "ok",
		RequestID: RequestIDFrom(r.Context()),
		Data:      data,
	})
}
