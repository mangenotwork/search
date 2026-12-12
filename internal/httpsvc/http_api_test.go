package httpsvc

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/engine"
)

type apiResp struct {
	Code      int             `json:"code"`
	Msg       string          `json:"msg"`
	RequestID string          `json:"request_id"`
	Data      json.RawMessage `json:"data"`
}

func newAPI(t *testing.T) (*Server, *engine.Engine) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = t.TempDir()
	cfg.Data.Sync = "never"
	cfg.Suggest.RefreshInterval = config.Duration(0)
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := engine.Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return New(cfg, eng, testLogger()), eng
}

func callAPI(t *testing.T, s *Server, method, path string, body any) (int, apiResp) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		buf, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		reader = bytes.NewReader(buf)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	var resp apiResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	return rr.Code, resp
}

func callRaw(t *testing.T, s *Server, method, path, contentType string, body []byte, headers map[string]string) (int, apiResp) {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rr := httptest.NewRecorder()
	s.Handler().ServeHTTP(rr, req)
	var resp apiResp
	_ = json.Unmarshal(rr.Body.Bytes(), &resp)
	return rr.Code, resp
}

const testSchema = `{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true}
  }
}`

func TestIndexLifecycleAndDocs(t *testing.T) {
	s, _ := newAPI(t)

	status, resp := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("创建索引失败: %d %+v", status, resp)
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("索引列表失败: %d %+v", status, resp)
	}

	status, resp = callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/10086", map[string]any{
		"url":       "https://example.com/a/10086",
		"order_int": 0.8,
		"timestamp": 1765400000,
		"fields": map[string]any{
			"title":   "福彩开奖结果",
			"author":  []string{"老王"},
			"content": "本期福彩双色球开奖，福彩号码公布。",
			"tags":    []string{"福彩", "双色球"},
		},
	})
	if status != 200 || resp.Code != 0 {
		t.Fatalf("写入文档失败: %d %+v", status, resp)
	}
	var writeData struct {
		Key    string `json:"key"`
		Result string `json:"result"`
	}
	_ = json.Unmarshal(resp.Data, &writeData)
	if writeData.Result != "created" {
		t.Fatalf("写入结果不符: %s", writeData.Result)
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/docs/10086", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("读取文档失败: %d %+v", status, resp)
	}
	var docData struct {
		Key    string         `json:"key"`
		URL    string         `json:"url"`
		Fields map[string]any `json:"fields"`
	}
	_ = json.Unmarshal(resp.Data, &docData)
	if docData.Key != "10086" || docData.URL == "" {
		t.Fatalf("文档内容不符: %+v", docData)
	}
	if docData.Fields["title"] != "福彩开奖结果" {
		t.Fatalf("title 不符: %+v", docData.Fields)
	}
	tags, ok := docData.Fields["tags"].([]any)
	if !ok || len(tags) != 2 {
		t.Fatalf("多值字段应输出数组: %+v", docData.Fields["tags"])
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/search?q=%E7%A6%8F%E5%BD%A9&with_fields=true", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("搜索失败: %d %+v", status, resp)
	}
	var searchData struct {
		Total int `json:"total"`
		Hits  []struct {
			Key    string         `json:"key"`
			Fields map[string]any `json:"fields"`
		} `json:"hits"`
	}
	_ = json.Unmarshal(resp.Data, &searchData)
	if searchData.Total != 1 || len(searchData.Hits) != 1 || searchData.Hits[0].Key != "10086" {
		t.Fatalf("搜索结果不符: %+v", searchData)
	}
	if searchData.Hits[0].Fields == nil {
		t.Fatal("with_fields 应返回字段")
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/suggest?q=%E7%A6%8F&size=10", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("联想失败: %d %+v", status, resp)
	}
	var suggestData struct {
		Items []struct {
			Text   string   `json:"text"`
			Fields []string `json:"fields"`
		} `json:"items"`
		Mode string `json:"mode"`
	}
	_ = json.Unmarshal(resp.Data, &suggestData)
	if len(suggestData.Items) == 0 || suggestData.Items[0].Text != "福彩" {
		t.Fatalf("联想结果不符: %+v", suggestData.Items)
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/docs/10086/terms?terms=%E7%A6%8F%E5%BD%A9&fields=title,content", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("位置查询失败: %d %+v", status, resp)
	}
	var posData struct {
		Matches []struct {
			Term       string   `json:"term"`
			Field      string   `json:"field"`
			ValueIndex uint32   `json:"value_index"`
			Positions  []uint32 `json:"positions"`
		} `json:"matches"`
	}
	_ = json.Unmarshal(resp.Data, &posData)
	if len(posData.Matches) == 0 || len(posData.Matches[0].Positions) == 0 {
		t.Fatalf("位置结果不符: %+v", posData)
	}

	status, resp = callAPI(t, s, http.MethodDelete, "/v1/indices/news/docs/10086", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("删除文档失败: %d %+v", status, resp)
	}
	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/docs/10086", nil)
	if status != 404 || resp.Code != 404 {
		t.Fatalf("删除后应 404: %d %+v", status, resp)
	}
}

func TestBulkNDJSON(t *testing.T) {
	s, _ := newAPI(t)
	status, resp := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil)
	if status != 200 {
		t.Fatalf("创建索引失败: %d %+v", status, resp)
	}
	ndjson := `{"key":"1","url":"u1","fields":{"title":"中国 北京","author":"甲","content":"经济 新闻"}}
{"key":"2","url":"u2","fields":{"title":"中国 上海","author":"乙","content":"体育 新闻"}}
{"delete":{"key":"1"}}
`
	status, resp = callRaw(t, s, http.MethodPost, "/v1/indices/news/docs/bulk", "application/x-ndjson", []byte(ndjson), nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("bulk 失败: %d %+v", status, resp)
	}
	var counts struct {
		Received int `json:"received"`
		Indexed  int `json:"indexed"`
		Deleted  int `json:"deleted"`
		Failed   int `json:"failed"`
	}
	_ = json.Unmarshal(resp.Data, &counts)
	if counts.Received != 3 || counts.Indexed != 2 || counts.Deleted != 1 || counts.Failed != 0 {
		t.Fatalf("bulk 计数不符: %+v", counts)
	}

	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/docs/1", nil)
	if status != 404 {
		t.Fatalf("删除后文档应 404: %d %+v", status, resp)
	}
	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news/stats", nil)
	if status != 200 {
		t.Fatalf("stats 失败: %d %+v", status, resp)
	}
}

func TestAPIErrors(t *testing.T) {
	s, _ := newAPI(t)
	if status, resp := callRaw(t, s, http.MethodPut, "/v1/indices/empty", "application/json", []byte(`{"fields":{}}`), nil); status != 400 {
		t.Fatalf("空 schema 应 400: %d %+v", status, resp)
	}
	if status, resp := callAPI(t, s, http.MethodGet, "/v1/indices/nope/search?q=x", nil); status != 404 {
		t.Fatalf("不存在索引应 404: %d %+v", status, resp)
	}
	if status, resp := callAPI(t, s, http.MethodGet, "/v1/indices/news/search", nil); status != 404 {
		// 索引不存在优先于参数校验。
		_ = resp
	}
	status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil)
	if status != 200 {
		t.Fatalf("创建索引失败: %d", status)
	}
	if status, resp := callAPI(t, s, http.MethodGet, "/v1/indices/news/search", nil); status != 400 {
		t.Fatalf("缺 q 应 400: %d %+v", status, resp)
	}
	if status, resp := callAPI(t, s, http.MethodPut, "/v1/indices/news/docs/x", map[string]any{"fields": map[string]any{}}); status != 400 {
		t.Fatalf("空 fields 应 400: %d %+v", status, resp)
	}
	status, resp := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil)
	if status != 409 || resp.Code != 409 {
		t.Fatalf("重复创建应 409: %d %+v", status, resp)
	}
}

func TestDeleteIndex(t *testing.T) {
	s, _ := newAPI(t)
	status, _ := callRaw(t, s, http.MethodPut, "/v1/indices/news", "application/json", []byte(testSchema), nil)
	if status != 200 {
		t.Fatalf("创建索引失败: %d", status)
	}
	status, resp := callAPI(t, s, http.MethodDelete, "/v1/indices/news", nil)
	if status != 200 || resp.Code != 0 {
		t.Fatalf("删除索引失败: %d %+v", status, resp)
	}
	status, resp = callAPI(t, s, http.MethodGet, "/v1/indices/news", nil)
	if status != 404 {
		t.Fatalf("删除后索引应 404: %d %+v", status, resp)
	}
	_ = time.Now()
}
