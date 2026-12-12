package httpsvc

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/apperr"
	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/logging"
	"github.com/mangenotwork/search/internal/segment"
)

func newAuthTestServer(t *testing.T, mutate func(*config.Config)) *httptest.Server {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.Enabled = false
	cfg.Log.AccessLog = false

	if mutate != nil {
		mutate(cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("配置非法: %v", err)
	}
	log, err := logging.New("error", nil)
	if err != nil {
		t.Fatal(err)
	}
	eng, err := engine.Open(cfg, log)
	if err != nil {
		t.Fatal(err)
	}
	ix, err := eng.CreateIndexWithSchema("news", engine.Schema{
		Dynamic: true,
		Fields: []segment.FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "keyword"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ix.UpsertDocument(engine.Document{
		Key: "1", Fields: map[string][]string{"title": {"hello"}},
	}); err != nil {
		t.Fatal(err)
	}
	srv := New(cfg, eng, log)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		_ = eng.Close()
	})
	return ts
}

func doReq(t *testing.T, method, url string, header map[string]string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var body map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&body)
	return resp.StatusCode, body
}

func TestAuthRejectsWithoutToken(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	status, body := doReq(t, http.MethodGet, ts.URL+"/v1/indices", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d (%v)", status, body)
	}
	if code, _ := body["code"].(float64); int(code) != int(apperr.CodeUnauthorized) {
		t.Fatalf("错误码不符: %v", body["code"])
	}
}

func TestAuthAcceptsBearer(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	status, body := doReq(t, http.MethodGet, ts.URL+"/v1/indices", map[string]string{
		"Authorization": "Bearer s3cret",
	})
	if status != http.StatusOK {
		t.Fatalf("期望 200，实际 %d (%v)", status, body)
	}
}

func TestAuthAcceptsXAPIToken(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	status, body := doReq(t, http.MethodGet, ts.URL+"/v1/indices", map[string]string{
		"X-API-Token": "s3cret",
	})
	if status != http.StatusOK {
		t.Fatalf("期望 200，实际 %d (%v)", status, body)
	}
}

func TestAuthRejectsWrongToken(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices", map[string]string{
		"Authorization": "Bearer wrong",
	})
	if status != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", status)
	}
}

func TestAuthMultipleTokens(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Tokens = []string{"t1", "t2"}
	})
	for _, tok := range []string{"t1", "t2"} {
		status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices", map[string]string{
			"Authorization": "Bearer " + tok,
		})
		if status != http.StatusOK {
			t.Fatalf("token %s 期望 200，实际 %d", tok, status)
		}
	}
	// token 与 tokens 合并生效
	if got := (config.ServerConfig{Token: "a", Tokens: []string{"b"}}).AuthTokens(); len(got) != 2 {
		t.Fatalf("AuthTokens 合并失败: %v", got)
	}
}

func TestHealthzSkipsAuth(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	status, _ := doReq(t, http.MethodGet, ts.URL+"/healthz", nil)
	if status != http.StatusOK {
		t.Fatalf("healthz 不应要求鉴权，实际 %d", status)
	}
}

func TestAuthDisabledByDefault(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices", nil)
	if status != http.StatusOK {
		t.Fatalf("默认不鉴权，期望 200，实际 %d", status)
	}
}

func TestRateLimitReturns429(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.RateLimitQPS = 2
		c.Server.RateBurst = 2
	})
	// 桶容量 2：前两次放行，之后拒绝。
	var limited bool
	for i := 0; i < 6; i++ {
		status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices", nil)
		if status == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("期望触发 429，但未限流")
	}
}

func TestRateLimiterRefills(t *testing.T) {
	l := newRateLimiter(10, 2)
	now := time.Now()
	if ok, _ := l.allow("ip", now); !ok {
		t.Fatal("首次应放行")
	}
	if ok, _ := l.allow("ip", now); !ok {
		t.Fatal("第二次应放行")
	}
	if ok, _ := l.allow("ip", now); ok {
		t.Fatal("桶空时应拒绝")
	}
	// 200ms 后按 10 QPS 应补 2 个令牌
	ok, _ := l.allow("ip", now.Add(200*time.Millisecond))
	if !ok {
		t.Fatal("补充令牌后应放行")
	}
}

func TestRateLimiterPerClientIsolation(t *testing.T) {
	l := newRateLimiter(1, 1)
	now := time.Now()
	if ok, _ := l.allow("a", now); !ok {
		t.Fatal("a 首次应放行")
	}
	if ok, _ := l.allow("b", now); !ok {
		t.Fatal("b 不应受 a 影响")
	}
	if ok, _ := l.allow("a", now); ok {
		t.Fatal("a 第二次应拒绝")
	}
}

func TestRateLimitDisabledByDefault(t *testing.T) {
	if newRateLimiter(0, 0) != nil {
		t.Fatal("qps=0 应返回 nil")
	}
}

func TestClientIP(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = "10.1.2.3:5555"
	if got := clientIP(r); got != "10.1.2.3" {
		t.Fatalf("RemoteAddr 解析失败: %s", got)
	}
	r.Header.Set("X-Forwarded-For", "8.8.8.8, 10.0.0.1")
	if got := clientIP(r); got != "8.8.8.8" {
		t.Fatalf("XFF 解析失败: %s", got)
	}
}
