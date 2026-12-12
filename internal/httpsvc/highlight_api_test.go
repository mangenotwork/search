package httpsvc

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestSearchHighlightAndPositions(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败: %d", status)
	}
	status, resp := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/h1", map[string]any{
		"fields": map[string]any{
			"title":   "福彩 开奖",
			"content": "本期福彩双色球开奖，福彩号码公布。",
			"tags":    []string{"福彩", "双色球"},
		},
	})
	if status != 200 || resp.Code != 0 {
		t.Fatalf("写入失败: %d %+v", status, resp)
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/search?q=%E7%A6%8F%E5%BD%A9&highlight=true&fields=title,content,tags", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("带高亮搜索失败: %d %+v", status, resp)
	}
	var data struct {
		Hits []struct {
			Key     string `json:"key"`
			Matches []struct {
				Term       string   `json:"term"`
				Field      string   `json:"field"`
				ValueIndex uint32   `json:"value_index"`
				Positions  []uint32 `json:"positions"`
			} `json:"matches"`
			Highlight map[string]any `json:"highlight"`
		} `json:"hits"`
	}
	if err := json.Unmarshal(resp.Data, &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Hits) != 1 {
		t.Fatalf("命中数不符: %+v", data.Hits)
	}
	hit := data.Hits[0]
	if len(hit.Matches) == 0 {
		t.Fatalf("缺少 matches: %+v", hit)
	}
	content, _ := hit.Highlight["content"].(string)
	if !strings.Contains(content, "<em>福彩</em>") {
		t.Fatalf("content 未高亮: %q", content)
	}
	tags, ok := hit.Highlight["tags"].([]any)
	if !ok || len(tags) != 2 {
		t.Fatalf("多值高亮应为数组: %#v", hit.Highlight["tags"])
	}
	if tags[0] != "<em>福彩</em>" {
		t.Fatalf("tags[0] 高亮不符: %v", tags[0])
	}
}

func TestSearchHighlightEscapesHTML(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败")
	}
	status, _ := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/xss", map[string]any{
		"fields": map[string]any{
			"title":   "脚本 测试",
			"content": "hello <script> alert 福彩",
		},
	})
	if status != 200 {
		t.Fatalf("写入失败: %d", status)
	}
	status, resp := callAPI(t, s, http.MethodGet, "/v1/indices/news/search?q=script&highlight=true", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("搜索失败: %d %+v", status, resp)
	}
	var data struct {
		Total int `json:"total"`
		Hits  []struct {
			Highlight map[string]any `json:"highlight"`
		} `json:"hits"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	if data.Total != 1 {
		t.Fatalf("script 查询未命中: %+v", data)
	}
	if len(data.Hits) == 0 {
		t.Fatal("缺少命中")
	}
	content, _ := data.Hits[0].Highlight["content"].(string)
	if !strings.Contains(content, "&lt;") {
		t.Fatalf("< 未被转义: %q", content)
	}
	if strings.Contains(content, "<script>") {
		t.Fatalf("原文 HTML 未被转义: %q", content)
	}
	if !strings.Contains(content, "<em>script</em>") {
		t.Fatalf("script 未高亮: %q", content)
	}
}

func TestSearchPositionsCanBeDisabled(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败")
	}
	if status, _ := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/p1", map[string]any{
		"fields": map[string]any{"title": "中国 北京"},
	}); status != 200 {
		t.Fatalf("写入失败")
	}
	status, resp := callAPI(t, s, http.MethodGet, "/v1/indices/news/search?q=%E4%B8%AD%E5%9B%BD&positions=false", nil)
	if status != 200 {
		t.Fatalf("搜索失败: %d", status)
	}
	var data struct {
		Hits []map[string]any `json:"hits"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	if len(data.Hits) == 0 {
		t.Fatal("缺少命中")
	}
	if _, ok := data.Hits[0]["matches"]; ok {
		t.Fatalf("positions=false 不应返回 matches: %+v", data.Hits[0])
	}
}
