package httpsvc

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"net/http"
	"testing"
)

func TestBulkGzip(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败: %d", status)
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write([]byte(`{"key":"g1","url":"u","fields":{"title":"中国 北京"}}
{"key":"g2","url":"u","fields":{"title":"中国 上海"}}
`))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	status, resp := callRaw(t, s, http.MethodPost, "/v1/indices/news/docs/bulk", "application/x-ndjson", buf.Bytes(),
		map[string]string{"Content-Encoding": "gzip"})
	if status != 200 || resp.Code != 0 {
		t.Fatalf("gzip bulk 失败: %d %+v", status, resp)
	}
	var counts struct {
		Received int `json:"received"`
		Indexed  int `json:"indexed"`
	}
	if err := json.Unmarshal(resp.Data, &counts); err != nil {
		t.Fatal(err)
	}
	if counts.Received != 2 || counts.Indexed != 2 {
		t.Fatalf("gzip bulk 计数不符: %+v", counts)
	}
}

func TestDynamicFieldRegistration(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败: %d", status)
	}
	status, resp := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/dyn", map[string]any{
		"fields": map[string]any{
			"title":    "动态字段测试",
			"category": "财经",
		},
	})
	if status != 200 || resp.Code != 0 {
		t.Fatalf("动态字段写入失败: %d %+v", status, resp)
	}
	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news", nil)
	if status != 200 {
		t.Fatalf("索引详情失败: %d", status)
	}
	var detail struct {
		Schema struct {
			Fields []struct {
				Name string `json:"name"`
			} `json:"fields"`
		} `json:"schema"`
	}
	_ = json.Unmarshal(resp.Data, &detail)
	found := false
	for _, f := range detail.Schema.Fields {
		if f.Name == "category" {
			found = true
		}
	}
	if !found {
		t.Fatalf("动态字段未注册: %+v", detail.Schema.Fields)
	}
}

func TestRebuildEndpoint(t *testing.T) {
	s, _ := newAPI(t)
	if status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil); status != 200 {
		t.Fatalf("创建索引失败")
	}
	if status, _ := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/r1", map[string]any{
		"fields": map[string]any{"title": "中国 北京", "content": "经济 新闻"},
	}); status != 200 {
		t.Fatalf("写入失败")
	}
	status, resp := callAPI(t, s, http.MethodPost, "/v1/indices/news/rebuild", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("重建失败: %d %+v", status, resp)
	}
	var data struct {
		Rebuilt bool `json:"rebuilt"`
		Docs    int  `json:"docs"`
	}
	_ = json.Unmarshal(resp.Data, &data)
	if !data.Rebuilt || data.Docs != 1 {
		t.Fatalf("重建结果不符: %+v", data)
	}
	if status, _ := callAPI(t, s, http.MethodGet, "/v1/indices/news/search?q=%E4%B8%AD%E5%9B%BD", nil); status != 200 {
		t.Fatalf("重建后搜索失败: %d", status)
	}
}
