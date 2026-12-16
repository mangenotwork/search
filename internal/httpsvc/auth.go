package httpsvc

import (
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/search/internal/apperr"
)

// authMiddleware 校验静态 token。未配置 token 时直接放行。
// 支持两种传法：`Authorization: Bearer <token>` 与 `X-API-Token: <token>`。
func authMiddleware(tokens []string) func(http.Handler) http.Handler {
	if len(tokens) == 0 {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// 健康检查与管理台静态页不鉴权：页面本身不含数据，
			// 它调用的 /v1 接口仍会经过这里校验 token。
			if r.URL.Path == "/healthz" || r.URL.Path == "/admin" {
				next.ServeHTTP(w, r)
				return
			}
			got := ""
			if h := r.Header.Get("Authorization"); h != "" {
				if v, ok := strings.CutPrefix(h, "Bearer "); ok {
					got = strings.TrimSpace(v)
				}
			}
			if got == "" {
				got = r.Header.Get("X-API-Token")
			}
			if got != "" && tokenMatch(got, tokens) {
				next.ServeHTTP(w, r)
				return
			}
			WriteError(w, r, apperr.New(apperr.CodeUnauthorized, "缺少或无效的 token", nil))
		})
	}
}

// tokenMatch 用常量时间比较，避免计时侧信道。
func tokenMatch(got string, tokens []string) bool {
	ok := false
	for _, want := range tokens {
		if subtle.ConstantTimeCompare([]byte(got), []byte(want)) == 1 {
			ok = true
		}
	}
	return ok
}

// rateLimiter 是按客户端（IP）的令牌桶限流器。
type rateLimiter struct {
	mu       sync.Mutex
	qps      float64
	burst    float64
	buckets  map[string]*bucket
	lastGC   time.Time
	gcWindow time.Duration
}

type bucket struct {
	tokens float64
	last   time.Time
}

func newRateLimiter(qps, burst int) *rateLimiter {
	if qps <= 0 {
		return nil
	}
	if burst <= 0 {
		burst = qps
	}
	return &rateLimiter{
		qps:      float64(qps),
		burst:    float64(burst),
		buckets:  make(map[string]*bucket, 1024),
		gcWindow: time.Minute,
		lastGC:   time.Now(),
	}
}

// allow 判断是否放行，并返回建议的重试等待时间。
func (l *rateLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()

	// 周期清理空闲桶，避免长期运行时 map 无限增长。
	if now.Sub(l.lastGC) > l.gcWindow {
		for k, b := range l.buckets {
			if now.Sub(b.last) > time.Minute {
				delete(l.buckets, k)
			}
		}
		l.lastGC = now
	}

	b, ok := l.buckets[key]
	if !ok {
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	// 按流逝时间补充令牌。
	elapsed := now.Sub(b.last).Seconds()
	if elapsed > 0 {
		b.tokens = min(l.burst, b.tokens+elapsed*l.qps)
		b.last = now
	}
	if b.tokens < 1 {
		need := (1 - b.tokens) / l.qps
		return false, time.Duration(need * float64(time.Second))
	}
	b.tokens--
	return true, 0
}

func min(a, b float64) float64 {
	if a < b {
		return a
	}
	return b
}

// rateLimitMiddleware 按客户端 IP 限流；未配置时放行。
func rateLimitMiddleware(limiter *rateLimiter) func(http.Handler) http.Handler {
	if limiter == nil {
		return func(next http.Handler) http.Handler { return next }
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/healthz" || r.URL.Path == "/admin" {
				next.ServeHTTP(w, r)
				return
			}
			ok, wait := limiter.allow(clientIP(r), time.Now())
			if !ok {
				w.Header().Set("Retry-After", strconvItoa(int(wait.Seconds())+1))
				WriteError(w, r, apperr.New(apperr.CodeRateLimited, "请求过于频繁，请稍后重试", nil))
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// clientIP 取客户端 IP（优先 X-Forwarded-For 首个，否则 RemoteAddr）。
func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		if i := strings.IndexByte(xff, ','); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return strings.TrimSpace(xff)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func strconvItoa(n int) string {
	if n <= 0 {
		return "1"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}
