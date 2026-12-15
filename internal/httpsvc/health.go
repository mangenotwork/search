package httpsvc

import (
	"net/http"
	"time"

	"github.com/mangenotwork/search/internal/apperr"
	"github.com/mangenotwork/search/pkg/version"
)

type healthResponse struct {
	Status       string   `json:"status"`
	Version      string   `json:"version"`
	UptimeMS     int64    `json:"uptime_ms"`
	Indices      []string `json:"indices"`
	DiskWritable bool     `json:"disk_writable"`
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	resp := healthResponse{
		Status:       "ok",
		Version:      version.Version,
		UptimeMS:     time.Since(s.engine.StartedAt()).Milliseconds(),
		Indices:      s.engine.IndexNames(),
		DiskWritable: true,
	}
	if err := s.engine.HealthCheck(); err != nil {
		resp.Status = "error"
		resp.DiskWritable = false
		s.log.Error("health check failed", "request_id", RequestIDFrom(r.Context()), "err", err)
		WriteJSON(w, http.StatusServiceUnavailable, resp)
		return
	}
	WriteJSON(w, http.StatusOK, resp)
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	// "GET /" 是 catch-all 模式，必须排除其它路径，否则未知路由会返回 200 的服务信息。
	if r.URL.Path != "/" {
		WriteError(w, r, apperr.New(apperr.CodeNotFound, "接口不存在: "+r.URL.Path, nil))
		return
	}
	WriteOK(w, r, map[string]any{
		"service": "searchd",
		"version": version.Version,
		"docs":    "/healthz",
	})
}
