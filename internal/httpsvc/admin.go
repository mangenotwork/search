package httpsvc

import (
	_ "embed"
	"net/http"

	"github.com/mangenotwork/search/pkg/version"
)

// adminHTML 是内嵌的管理界面（单文件、无外部依赖，离线可用）。
//
//go:embed admin_ui.html
var adminHTML string

// handleAdmin 返回管理界面静态页。
//
// 页面本身不含数据；它调用的 /v1 接口仍受 token 保护：
// 页面里可以输入 token（保存在浏览器 localStorage），前端请求会带 Authorization。
func (s *Server) handleAdmin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	if _, err := w.Write([]byte(adminHTML)); err != nil {
		s.log.Warn("写入管理页面失败", "request_id", RequestIDFrom(r.Context()), "err", err)
	}
}

// handleAdminOverview 返回管理界面所需的系统概况：版本、运行时长、内存、磁盘、索引清单。
func (s *Server) handleAdminOverview(w http.ResponseWriter, r *http.Request) {
	stats := s.engine.SystemStats()
	WriteOK(w, r, map[string]any{
		"version":       version.String(),
		"version_short": version.Version,
		"uptime_ms":     stats.UptimeMS,
		"runtime":       stats.Runtime,
		"memory":        stats.Memory,
		"disk":          stats.Disk,
		"indices":       s.engine.IndexNames(),
		"auth":          len(s.cfg.Server.AuthTokens()) > 0,
	})
}
