package httpsvc

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// TestDocTagsRealtime 已存文档的实时标签接口。
func TestDocTagsRealtime(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	schema := `{"dynamic":true,"default_fields":["title","content"],"fields":{
  "title":{"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
  "content":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/tagidx", schema); status != http.StatusOK {
		t.Fatalf("创建索引失败 %d: %v", status, resp)
	}
	doc := `{"fields":{"title":"倒排索引原理","content":"倒排索引把词映射到文档，倒排结构支撑检索，倒排索引是搜索引擎核心。"}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/tagidx/docs/t1", doc); status != http.StatusOK {
		t.Fatalf("写入失败 %d: %v", status, resp)
	}

	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/tagidx/docs/t1/tags?size=5", nil)
	if status != http.StatusOK {
		t.Fatalf("标签接口失败 %d: %v", status, resp)
	}
	data, _ := resp["data"].(map[string]any)
	tags, _ := data["tags"].([]any)
	if len(tags) == 0 {
		t.Fatalf("应返回标签: %v", data)
	}
	if len(tags) > 5 {
		t.Fatalf("标签数超过 size: %d", len(tags))
	}
	for _, e := range tags {
		m, _ := e.(map[string]any)
		if _, ok := m["term"]; !ok {
			t.Fatalf("标签缺少 term: %v", m)
		}
		if sc, _ := m["score"].(float64); sc <= 0 {
			t.Fatalf("标签分数应 > 0: %v", m)
		}
	}
	if dyn, _ := data["dynamic"].(bool); !dyn {
		t.Fatalf("dynamic 应为 true")
	}

	// 不存在的 key → 404
	if status, _ := doReq(t, http.MethodGet, ts.URL+"/v1/indices/tagidx/docs/nope/tags", nil); status != http.StatusNotFound {
		t.Fatalf("不存在的 key 应 404，实际 %d", status)
	}
}

// TestTagsExtract 任意文本抽取。
func TestTagsExtract(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	schema := `{"dynamic":true,"default_fields":["content"],"fields":{
  "title":{"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
  "content":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}}}`
	if status, _ := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/exidx", schema); status != http.StatusOK {
		t.Fatalf("创建索引失败")
	}

	body := `{"title":"Redis 缓存设计","content":"Redis 缓存 缓存穿透 缓存雪崩 Redis 缓存一致性","size":3}`
	status, resp := doReqBody(t, http.MethodPost, ts.URL+"/v1/indices/exidx/tags/extract", body)
	if status != http.StatusOK {
		t.Fatalf("抽取失败 %d: %v", status, resp)
	}
	data, _ := resp["data"].(map[string]any)
	tags, _ := data["tags"].([]any)
	if len(tags) == 0 || len(tags) > 3 {
		t.Fatalf("抽取数量不符: %v", tags)
	}
	joined := ""
	for _, e := range tags {
		if m, ok := e.(map[string]any); ok {
			if term, _ := m["term"].(string); term != "" {
				joined += term + " "
			}
		}
	}
	if !strings.Contains(joined, "缓存") {
		t.Fatalf("应抽出「缓存」相关标签，实际 %q", joined)
	}

	// 空请求 → 400
	if status, _ := doReqBody(t, http.MethodPost, ts.URL+"/v1/indices/exidx/tags/extract", `{}`); status != http.StatusBadRequest {
		t.Fatalf("空请求应 400，实际 %d", status)
	}
	// 非法 size → 400
	if status, _ := doReqBody(t, http.MethodPost, ts.URL+"/v1/indices/exidx/tags/extract", `{"title":"x","size":99}`); status != http.StatusBadRequest {
		t.Fatalf("size=99 应 400，实际 %d", status)
	}
}

// TestAutoTagsWriteDerivedFieldAPI 写入后 GET doc 应带 auto_tags 派生字段（默认开启）。
func TestAutoTagsWriteDerivedFieldAPI(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	schema := `{"dynamic":true,"default_fields":["title","content"],"fields":{
  "title":{"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
  "content":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}}}`
	if status, _ := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/derivedidx", schema); status != http.StatusOK {
		t.Fatalf("创建索引失败")
	}
	// 写两篇，让 df 有意义
	docs := []string{
		`{"fields":{"title":"Kafka 消息队列","content":"Kafka 消息队列 消息 分区 消费"}}`,
		`{"fields":{"title":"RabbitMQ 消息队列","content":"RabbitMQ 消息队列 消息 路由 消费"}}`,
	}
	for i, d := range docs {
		if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/derivedidx/docs/d"+url.QueryEscape(string(rune('a'+i))), d); status != http.StatusOK {
			t.Fatalf("写入失败 %d: %v", status, resp)
		}
	}
	_, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/derivedidx/docs/da", nil)
	fields, _ := resp["data"].(map[string]any)["fields"].(map[string]any)
	if fields == nil {
		t.Fatalf("读不到 fields")
	}
	auto, ok := fields["auto_tags"]
	if !ok {
		t.Fatalf("默认开启时应写入 auto_tags 派生字段，实际字段: %v", fieldNames(fields))
	}
	if txt := fieldText(fields, "auto_tags"); txt == "" {
		t.Fatalf("auto_tags 为空: %v", auto)
	}
}

// TestTagsRecompute 全量重算接口。
func TestTagsRecompute(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	schema := `{"dynamic":true,"default_fields":["content"],"fields":{
  "content":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}}}`
	if status, _ := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/rcidx", schema); status != http.StatusOK {
		t.Fatalf("创建失败")
	}
	if status, _ := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/rcidx/docs/r1", `{"fields":{"content":"索引 索引 结构 性能"}}`); status != http.StatusOK {
		t.Fatalf("写入失败")
	}
	status, resp := doReqBody(t, http.MethodPost, ts.URL+"/v1/indices/rcidx/tags/recompute", "")
	if status != http.StatusOK {
		t.Fatalf("重算失败 %d: %v", status, resp)
	}
	if rb, _ := resp["data"].(map[string]any)["rebuilt"].(bool); !rb {
		t.Fatalf("rebuilt 应为 true: %v", resp["data"])
	}
	// 重算后仍能读到 auto_tags
	_, docResp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/rcidx/docs/r1", nil)
	fields, _ := docResp["data"].(map[string]any)["fields"].(map[string]any)
	if _, ok := fields["auto_tags"]; !ok {
		t.Fatalf("重算后 auto_tags 丢失: %v", fieldNames(fields))
	}
}

func fieldNames(m map[string]any) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
