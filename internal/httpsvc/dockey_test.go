package httpsvc

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestDocKeyURLEncoded 路径里的 key 经过 URL 编码后应还原为原始 key。
func TestDocKeyURLEncoded(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	body := `{"fields":{"title":"Key 编码测试","content":"用于验证中文 key 的写入"}}`

	for _, tc := range []struct {
		name string
		key  string
	}{
		{"中文", "中文-key"},
		{"空格", "with space"},
		{"百分号字面量", "100%-done"},
		{"井号", "post#1"},
	} {
		escaped := url.PathEscape(tc.key)
		if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/news/docs/"+escaped, body); status != http.StatusOK {
			t.Fatalf("[%s] 写入失败 %d: %v", tc.name, status, resp)
		}
		status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/news/docs/"+escaped, nil)
		if status != http.StatusOK {
			t.Fatalf("[%s] 读取失败 %d: %v", tc.name, status, resp)
		}
		got, _ := resp["data"].(map[string]any)["key"].(string)
		if got != tc.key {
			t.Fatalf("[%s] key 还原不符：期望 %q，实际 %q", tc.name, tc.key, got)
		}
	}
}

// TestDocKeyWithSlash 含 "/" 的层级 key 用 {key...} 通配支持。
func TestDocKeyWithSlash(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	body := `{"fields":{"title":"层级 key","content":"用于验证斜杠 key"}}`
	keyPath := "2026/12/post-1"

	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/news/docs/"+keyPath, body); status != http.StatusOK {
		t.Fatalf("写入层级 key 失败 %d: %v", status, resp)
	}
	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/news/docs/"+keyPath, nil)
	if status != http.StatusOK {
		t.Fatalf("读取层级 key 失败 %d: %v", status, resp)
	}
	if got, _ := resp["data"].(map[string]any)["key"].(string); got != keyPath {
		t.Fatalf("层级 key 不符：期望 %q，实际 %q", keyPath, got)
	}
	// 删除也应生效
	if status, _ := doReq(t, http.MethodDelete, ts.URL+"/v1/indices/news/docs/"+keyPath, nil); status != http.StatusOK {
		t.Fatalf("删除层级 key 失败 %d", status)
	}
	if status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices/news/docs/"+keyPath, nil); status != http.StatusNotFound {
		t.Fatalf("删除后应 404，实际 %d", status)
	}
}

// TestDocTermsRouteNotShadowed terms 路由必须优先于 {key...} 通配。
func TestDocTermsRouteNotShadowed(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	body := `{"fields":{"title":"Key 编码测试","content":"验证 terms 路由"}}`
	if status, _ := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/news/docs/with%20space", body); status != http.StatusOK {
		t.Fatalf("写入失败 %d", status)
	}
	// /docs/with%20space/terms 应走 terms handler（返回 matches），而不是把 "with space/terms" 当 key
	status, resp := doReq(t, http.MethodGet,
		ts.URL+"/v1/indices/news/docs/with%20space/terms?terms="+url.QueryEscape("编码"), nil)
	if status != http.StatusOK {
		t.Fatalf("terms 请求失败 %d: %v", status, resp)
	}
	data, _ := resp["data"].(map[string]any)
	if got, _ := data["key"].(string); got != "with space" {
		t.Fatalf("terms 拿到的 key 不符：期望 %q，实际 %q", "with space", got)
	}
	if _, ok := data["matches"]; !ok {
		t.Fatalf("terms 响应缺少 matches：%v", resp)
	}
}

// TestDocKeyEmpty 空 key 应 400，而不是写入成功。
func TestDocKeyEmpty(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/news/docs/", `{"fields":{"title":"空 key"}}`)
	if status != http.StatusBadRequest {
		t.Fatalf("空 key 期望 400，实际 %d: %v", status, resp)
	}
	code, _ := resp["code"].(float64)
	if int(code) != 400 {
		t.Fatalf("空 key 错误码期望 400，实际 %v", resp["code"])
	}
}

// 确保导入了 json（doReqBody 之外本文件用到 json 解析的场景）。
var _ = json.Marshal
var _ = strings.TrimSpace
