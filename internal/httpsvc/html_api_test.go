package httpsvc

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestHTMLAttributeRoundTrip 验证 HTTP 层：schema 透传 html 属性 → 写入自动清洗。
func TestHTMLAttributeRoundTrip(t *testing.T) {
	ts := newAuthTestServer(t, nil)

	schema := `{
  "dynamic": true,
  "default_fields": ["content"],
  "fields": {
    "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh","html":true}
  }
}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/htmlidx", schema); status != http.StatusOK {
		t.Fatalf("创建索引失败 %d: %v", status, resp)
	}

	// schema 回读应带 html=true
	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/htmlidx", nil)
	if status != http.StatusOK {
		t.Fatalf("读取 schema 失败 %d", status)
	}
	rawSchema, _ := resp["data"].(map[string]any)["schema"].(map[string]any)
	fields, _ := rawSchema["fields"].([]any)
	var sawHTML bool
	for _, e := range fields {
		m, _ := e.(map[string]any)
		if n, _ := m["name"].(string); n == "content" {
			if v, _ := m["html"].(bool); v {
				sawHTML = true
			}
		}
	}
	if !sawHTML {
		t.Fatalf("schema 未回读 html=true")
	}

	// 写入带 HTML 的正文
	body := `{"fields":{"content":"<h1>标题</h1><p>正文<strong>加粗</strong>内容</p><script>bad()</script>"}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/htmlidx/docs/h1", body); status != http.StatusOK {
		t.Fatalf("写入失败 %d: %v", status, resp)
	}

	// 1) GET 文档应为纯文本
	status, docResp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/htmlidx/docs/h1", nil)
	if status != http.StatusOK {
		t.Fatalf("读取文档失败 %d", status)
	}
	docFields, _ := docResp["data"].(map[string]any)["fields"].(map[string]any)
	text := fieldText(docFields, "content")
	if text == "" {
		t.Fatalf("content 为空: %v", docFields)
	}
	for _, bad := range []string{"<h1>", "<strong>", "bad()"} {
		if strings.Contains(text, bad) {
			t.Fatalf("stored 仍含 %q: %q", bad, text)
		}
	}
	for _, want := range []string{"标题", "正文", "加粗"} {
		if !strings.Contains(text, want) {
			t.Fatalf("stored 缺少 %q: %q", want, text)
		}
	}

	// 2) 正文词可搜到，脚本内容搜不到
	status, sr := doReq(t, http.MethodGet, ts.URL+"/v1/indices/htmlidx/search?q="+url.QueryEscape("加粗"), nil)
	if status != http.StatusOK {
		t.Fatalf("搜索失败 %d", status)
	}
	if total, _ := sr["data"].(map[string]any)["total"].(float64); total != 1 {
		t.Fatalf("「加粗」应命中 1 条，实际 %v", total)
	}
	status, sr2 := doReq(t, http.MethodGet, ts.URL+"/v1/indices/htmlidx/search?q=bad", nil)
	if status != http.StatusOK {
		t.Fatalf("搜索失败 %d", status)
	}
	if total, _ := sr2["data"].(map[string]any)["total"].(float64); total != 0 {
		t.Fatalf("脚本内容不应被搜到，实际命中 %v", total)
	}
}

// TestHTMLAttributeOffByDefault 不写 html 属性时保持原样（向后兼容）。
func TestHTMLAttributeOffByDefault(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	schema := `{"dynamic":true,"default_fields":["content"],"fields":{"content":{"indexed":true,"stored":true,"analyzer":"zh"}}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/plainidx", schema); status != http.StatusOK {
		t.Fatalf("创建失败 %d: %v", status, resp)
	}
	body := `{"fields":{"content":"<p>未开启</p>"}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/plainidx/docs/p1", body); status != http.StatusOK {
		t.Fatalf("写入失败 %d: %v", status, resp)
	}
	_, docResp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/plainidx/docs/p1", nil)
	docFields, _ := docResp["data"].(map[string]any)["fields"].(map[string]any)
	text := fieldText(docFields, "content")
	if !strings.Contains(text, "<p>") {
		t.Fatalf("未开启 html 时不应清洗，实际 %q", text)
	}
}

// fieldText 取 stored 字段文本：单值返回字符串，多值返回第一个元素。
func fieldText(fields map[string]any, name string) string {
	switch v := fields[name].(type) {
	case string:
		return v
	case []any:
		if len(v) > 0 {
			s, _ := v[0].(string)
			return s
		}
	}
	return ""
}
