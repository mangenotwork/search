package httpsvc

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/pkg/version"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func newTestServer(t *testing.T) (*Server, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("测试配置非法: %v", err)
	}
	eng, err := engine.Open(cfg, testLogger())
	if err != nil {
		t.Fatalf("engine.Open 失败: %v", err)
	}
	return New(cfg, eng, testLogger()), cfg
}

func doRequest(s *Server, method, path string) *httptest.ResponseRecorder {
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, nil)
	s.Handler().ServeHTTP(rr, req)
	return rr
}

func TestHealthOK(t *testing.T) {
	s, _ := newTestServer(t)
	rr := doRequest(s, http.MethodGet, "/healthz")
	if rr.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rr.Code)
	}
	if rr.Header().Get("X-Request-Id") == "" {
		t.Fatal("缺少 X-Request-Id")
	}

	var resp healthResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Status != "ok" || !resp.DiskWritable {
		t.Fatalf("健康状态错误: %+v", resp)
	}
	if resp.Version != version.Version {
		t.Fatalf("版本不符: %+v", resp)
	}
	if resp.Indices == nil {
		t.Fatal("indices 应为数组而非 null")
	}
}

func TestHealthServiceUnavailable(t *testing.T) {
	s, cfg := newTestServer(t)
	if err := os.RemoveAll(cfg.Data.Path); err != nil {
		t.Fatal(err)
	}
	rr := doRequest(s, http.MethodGet, "/healthz")
	if rr.Code != http.StatusServiceUnavailable {
		t.Fatalf("数据目录不可写时应 503，实际 %d", rr.Code)
	}
	var resp healthResponse
	if err := json.Unmarshal(rr.Body.Bytes(), &resp); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if resp.Status != "error" || resp.DiskWritable {
		t.Fatalf("状态应为 error: %+v", resp)
	}
}

func TestRequestIDEcho(t *testing.T) {
	s, _ := newTestServer(t)
	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	req.Header.Set("X-Request-Id", "abc123")
	s.Handler().ServeHTTP(rr, req)
	if got := rr.Header().Get("X-Request-Id"); got != "abc123" {
		t.Fatalf("request id 未透传: %q", got)
	}
}

func TestRootEnvelope(t *testing.T) {
	s, _ := newTestServer(t)
	rr := doRequest(s, http.MethodGet, "/")
	if rr.Code != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", rr.Code)
	}
	var env Envelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if env.Code != 0 {
		t.Fatalf("code 应为 0: %+v", env)
	}
	if env.RequestID == "" {
		t.Fatal("响应缺少 request_id")
	}
}

func TestRecoverMiddleware(t *testing.T) {
	h := chain(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}), recoverMiddleware(testLogger()))

	rr := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/panic", nil)
	h.ServeHTTP(rr, req)

	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("panic 应返回 500，实际 %d", rr.Code)
	}
	var env Envelope
	if err := json.Unmarshal(rr.Body.Bytes(), &env); err != nil {
		t.Fatalf("响应不是 JSON: %v", err)
	}
	if env.Code != 500 {
		t.Fatalf("code 应为 500: %+v", env)
	}
}
