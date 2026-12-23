package httpsvc

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/engine"
)

// Server 是 HTTP 服务装配层。
type Server struct {
	cfg     *config.Config
	engine  *engine.Engine
	log     *slog.Logger
	mux     *http.ServeMux
	handler http.Handler
	srv     *http.Server
}

// New 构建路由与中间件。
func New(cfg *config.Config, eng *engine.Engine, log *slog.Logger) *Server {
	s := &Server{cfg: cfg, engine: eng, log: log, mux: http.NewServeMux()}
	s.routes()
	s.handler = chain(s.mux,
		recoverMiddleware(log),
		requestIDMiddleware,
		bodyLimitMiddleware(cfg.Server.MaxBodyBytes),
		accessLogMiddleware(log, cfg.Log.AccessLog),
		rateLimitMiddleware(newRateLimiter(cfg.Server.RateLimitQPS, cfg.Server.RateBurst)),
		authMiddleware(cfg.Server.AuthTokens()),
	)
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	// 管理界面：静态页免鉴权（页面本身无数据），其调用的 /v1 接口仍受 token 保护。
	s.mux.HandleFunc("GET /admin", s.handleAdmin)
	s.mux.HandleFunc("GET /admin/api/overview", s.handleAdminOverview)
	s.mux.HandleFunc("GET /", s.handleRoot)

	s.mux.HandleFunc("GET /v1/indices", s.handleIndexList)
	s.mux.HandleFunc("PUT /v1/indices/{name}", s.handleIndexCreate)
	s.mux.HandleFunc("GET /v1/indices/{name}", s.handleIndexGet)
	s.mux.HandleFunc("DELETE /v1/indices/{name}", s.handleIndexDelete)
	s.mux.HandleFunc("GET /v1/indices/{name}/stats", s.handleStats)

	s.mux.HandleFunc("PUT /v1/indices/{name}/docs/{key...}", s.handleDocUpsert)
	s.mux.HandleFunc("GET /v1/indices/{name}/docs/{key...}", s.handleDocGet)
	s.mux.HandleFunc("DELETE /v1/indices/{name}/docs/{key...}", s.handleDocDelete)
	s.mux.HandleFunc("POST /v1/indices/{name}/docs/bulk", s.handleBulk)
	s.mux.HandleFunc("GET /v1/indices/{name}/docs/{key}/terms", s.handleDocTerms)

	s.mux.HandleFunc("GET /v1/indices/{name}/search", s.handleSearch)
	s.mux.HandleFunc("GET /v1/indices/{name}/suggest", s.handleSuggest)
	s.mux.HandleFunc("POST /v1/indices/{name}/suggest/reload", s.handleSuggestReload)
	s.mux.HandleFunc("POST /v1/indices/{name}/rebuild", s.handleRebuild)

	// 自动标签（v1.0.4）：实时抽取 / 任意文本抽取 / 全量重算
	s.mux.HandleFunc("GET /v1/indices/{name}/docs/{key}/tags", s.handleDocTags)
	s.mux.HandleFunc("POST /v1/indices/{name}/tags/extract", s.handleTagsExtract)
	s.mux.HandleFunc("POST /v1/indices/{name}/tags/recompute", s.handleTagsRecompute)

	// 标签聚合（v1.0.6）：全库 TopN / 通用 facet / 分组统计
	s.mux.HandleFunc("GET /v1/indices/{name}/tags/top", s.handleTagsTop)
	s.mux.HandleFunc("GET /v1/indices/{name}/facets", s.handleFacets)
}

// Handler 返回带中间件的 handler（便于测试）。
func (s *Server) Handler() http.Handler { return s.handler }

// ListenAndServe 启动 HTTP 服务。
func (s *Server) ListenAndServe() error {
	s.srv = &http.Server{
		Addr:              s.cfg.Server.Addr,
		Handler:           s.handler,
		ReadTimeout:       s.cfg.Server.ReadTimeout.Std(),
		ReadHeaderTimeout: 10 * time.Second,
		// 注意：不能设置 WriteTimeout——它覆盖整个响应写出，包含 handler 执行时间，
		// 批量写入（bulk）在 GC 压力下可能超过该值，导致连接被强制关闭。
		// 写入侧的超时改由各 handler 的 context（ingest_timeout）控制。
		WriteTimeout:   0,
		IdleTimeout:    60 * time.Second,
		MaxHeaderBytes: 1 << 20,
	}
	ln, err := net.Listen("tcp", s.cfg.Server.Addr)
	if err != nil {
		return err
	}
	return s.srv.Serve(ln)
}

// Shutdown 优雅关闭。
func (s *Server) Shutdown(ctx context.Context) error {
	if s.srv == nil {
		return nil
	}
	err := s.srv.Shutdown(ctx)
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
