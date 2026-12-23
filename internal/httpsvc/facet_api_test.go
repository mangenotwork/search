package httpsvc

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// facetSchema 建一个带 tags/category 的索引，用于聚合接口测试。
func facetSchema(t *testing.T, ts *httptest.Server, name string) {
	t.Helper()
	schema := `{"dynamic":true,"default_fields":["title"],"fields":{
  "title":{"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
  "tags":{"indexed":true,"stored":true,"analyzer":"keyword","multi_value":true},
  "category":{"indexed":true,"stored":true,"analyzer":"keyword"}}}`
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/"+name, schema); status != http.StatusOK {
		t.Fatalf("创建索引失败 %d: %v", status, resp)
	}
}

// seedFacetDocs 写入 5 篇测试文档（部分标签/分类组合）。
func seedFacetDocs(t *testing.T, base, index string) {
	t.Helper()
	docs := []struct {
		key, body string
	}{
		{"d1", `{"fields":{"title":"文档一","tags":["Go","索引"],"category":"tech"}}`},
		{"d2", `{"fields":{"title":"文档二","tags":["Go"],"category":"tech"}}`},
		{"d3", `{"fields":{"title":"文档三","tags":["Rust"],"category":"life"}}`},
		{"d4", `{"fields":{"title":"文档四","tags":["Go","Rust"],"category":"life"}}`},
		{"d5", `{"fields":{"title":"文档五","category":"life"}}`},
	}
	for _, d := range docs {
		status, resp := doReqBody(t, http.MethodPut, base+"/v1/indices/"+index+"/docs/"+d.key, d.body)
		if status != http.StatusOK {
			t.Fatalf("写入 %s 失败 %d: %v", d.key, status, resp)
		}
	}
}

// entriesOf 从 facets 响应里取某字段的列表。
func entriesOf(t *testing.T, data map[string]any, field string) []map[string]any {
	t.Helper()
	facets, ok := data["facets"].(map[string]any)
	if !ok {
		t.Fatalf("缺少 facets 对象: %v", data)
	}
	arr, ok := facets[field].([]any)
	if !ok {
		t.Fatalf("facets[%q] 不是数组: %v", field, facets)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// numOf 把 JSON 解出来的数字归一为 float64（不存在/非数字返回 0）。
func numOf(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case uint32:
		return float64(n)
	}
	return 0
}

// itemsOf 取成功响应里的 data.items 列表。
func itemsOf(resp map[string]any) []map[string]any {
	data, _ := resp["data"].(map[string]any)
	if data == nil {
		return nil
	}
	arr, _ := data["items"].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func TestTagsTopAPI(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "topidx")
	seedFacetDocs(t, ts.URL, "topidx")

	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/topidx/tags/top?field=tags", nil)
	if status != http.StatusOK {
		t.Fatalf("tags/top 失败 %d: %v", status, resp)
	}
	data := resp["data"].(map[string]any)
	if got := numOf(data["docs"]); got != 5 {
		t.Fatalf("docs 应为 5，实际 %v", data["docs"])
	}
	if n, _ := data["total_terms"].(float64); n != 3 {
		t.Fatalf("total_terms 应为 3，实际 %v", data["total_terms"])
	}
	if ob, _ := data["order_by"].(string); ob != "count" {
		t.Fatalf("默认 order_by 应为 count，实际 %q", ob)
	}
	items := itemsOf(resp)
	if len(items) != 3 {
		t.Fatalf("应返回 3 个标签，实际 %d: %v", len(items), items)
	}
	wantOrder := []struct {
		term string
		n    float64
	}{{"Go", 3}, {"Rust", 2}, {"索引", 1}}
	for i, w := range wantOrder {
		if term, _ := items[i]["term"].(string); term != w.term {
			t.Fatalf("第 %d 个标签应为 %q，实际 %q（全部 %v）", i, w.term, term, items)
		}
		if n := numOf(items[i]["count"]); n != w.n {
			t.Fatalf("标签 %q 计数应为 %v，实际 %v", w.term, w.n, items[i]["count"])
		}
		if r := numOf(items[i]["ratio"]); r <= 0 {
			t.Fatalf("ratio 应 > 0: %v", items[i])
		}
	}

	// size=2 截断但 total_terms 仍报候选总数。
	status, resp = doReq(t, http.MethodGet, ts.URL+"/v1/indices/topidx/tags/top?field=tags&size=2", nil)
	if status != http.StatusOK {
		t.Fatalf("size=2 失败 %d", status)
	}
	if n := len(itemsOf(resp)); n != 2 {
		t.Fatalf("size=2 应返回 2 条，实际 %d", n)
	}
	if n, _ := resp["data"].(map[string]any)["total_terms"].(float64); n != 3 {
		t.Fatalf("截断后 total_terms 应为 3，实际 %v", resp["data"])
	}

	// sort=term 按标签字典序。
	status, resp = doReq(t, http.MethodGet, ts.URL+"/v1/indices/topidx/tags/top?field=tags&sort=term", nil)
	if status != http.StatusOK {
		t.Fatalf("sort=term 失败 %d", status)
	}
	if ob, _ := resp["data"].(map[string]any)["order_by"].(string); ob != "term" {
		t.Fatalf("order_by 应为 term，实际 %q", ob)
	}
	if term, _ := itemsOf(resp)[0]["term"].(string); term != "Go" {
		t.Fatalf("按值排序首条应为 Go，实际 %q", term)
	}
}

func TestTagsTopDefaultFieldAndErrors(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "toperr")
	seedFacetDocs(t, ts.URL, "toperr")

	// 默认 field 是 auto_tags（自动标签默认开启，派生字段已落盘）。
	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/toperr/tags/top?size=5", nil)
	if status != http.StatusOK {
		t.Fatalf("默认字段聚合失败 %d: %v", status, resp)
	}
	if field, _ := resp["data"].(map[string]any)["field"].(string); field != "auto_tags" {
		t.Fatalf("默认 field 应为 auto_tags，实际 %q", field)
	}

	cases := []struct {
		desc string
		url  string
	}{
		{"size 越界", "/v1/indices/toperr/tags/top?field=tags&size=999"},
		{"min_count 为负", "/v1/indices/toperr/tags/top?field=tags&min_count=-1"},
		{"sort 非法", "/v1/indices/toperr/tags/top?field=tags&sort=bad"},
		{"字段不存在", "/v1/indices/toperr/tags/top?field=no_such"},
		{"非 keyword 字段", "/v1/indices/toperr/tags/top?field=title"},
	}
	for _, tc := range cases {
		status, resp := doReq(t, http.MethodGet, ts.URL+tc.url, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("%s 应 400，实际 %d: %v", tc.desc, status, resp)
		}
	}
}

func TestFacetsAPI(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "facetidx")
	seedFacetDocs(t, ts.URL, "facetidx")

	status, resp := doReq(t, http.MethodGet,
		ts.URL+"/v1/indices/facetidx/facets?fields=tags,category&size=10", nil)
	if status != http.StatusOK {
		t.Fatalf("facets 失败 %d: %v", status, resp)
	}
	data := resp["data"].(map[string]any)
	if got := numOf(data["docs"]); got != 5 {
		t.Fatalf("docs 应为 5，实际 %v", data["docs"])
	}
	if src, _ := data["source"].(string); src != "index" {
		t.Fatalf("tags/category 均已进倒排，source 应为 index，实际 %q", src)
	}
	tagEntries := entriesOf(t, data, "tags")
	if len(tagEntries) != 3 {
		t.Fatalf("tags facet 应有 3 项，实际 %v", tagEntries)
	}
	if v, _ := tagEntries[0]["value"].(string); v != "Go" {
		t.Fatalf("tags 首项应为 Go，实际 %q", v)
	}
	catEntries := entriesOf(t, data, "category")
	if len(catEntries) != 2 {
		t.Fatalf("category facet 应有 2 项，实际 %v", catEntries)
	}
	if v, _ := catEntries[0]["value"].(string); v != "life" {
		t.Fatalf("category 首项应为 life(3 篇)，实际 %q（全部 %v）", v, catEntries)
	}
}

func TestFacetsGroupByAPI(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "grpidx")
	seedFacetDocs(t, ts.URL, "grpidx")

	status, resp := doReq(t, http.MethodGet,
		ts.URL+"/v1/indices/grpidx/facets?fields=tags&group_by=category&group_size=5", nil)
	if status != http.StatusOK {
		t.Fatalf("分组 facets 失败 %d: %v", status, resp)
	}
	data := resp["data"].(map[string]any)
	if gb, _ := data["group_by"].(string); gb != "category" {
		t.Fatalf("group_by 应回显 category，实际 %q", gb)
	}
	if n, _ := data["total_groups"].(float64); n != 2 {
		t.Fatalf("分组总数应为 2，实际 %v", data["total_groups"])
	}
	groups, ok := data["groups"].([]any)
	if !ok || len(groups) != 2 {
		t.Fatalf("应返回 2 个分组，实际 %v", data["groups"])
	}
	// 分组按文档数降序：life(3) 在前，tech(2) 在后。
	first := groups[0].(map[string]any)
	if v, _ := first["value"].(string); v != "life" {
		t.Fatalf("首个分组应为 life，实际 %q", v)
	}
	if n := numOf(first["count"]); n != 3 {
		t.Fatalf("life 组应有 3 篇，实际 %v", first["count"])
	}
	groupFacets := first["facets"].(map[string]any)
	tagArr, _ := groupFacets["tags"].([]any)
	if len(tagArr) != 2 {
		t.Fatalf("life 组的 tags 应有 2 项，实际 %v", tagArr)
	}
	// 组内 ratio 的分母是该组文档数：Rust 2/3。
	e := tagArr[0].(map[string]any)
	if v, _ := e["value"].(string); v != "Rust" {
		t.Fatalf("life 组首项应为 Rust，实际 %q", v)
	}
	if r := numOf(e["ratio"]); r < 0.66 || r > 0.67 {
		t.Fatalf("组内 ratio 应为 2/3，实际 %v", r)
	}
}

func TestFacetsValidation(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "fval")
	cases := []struct {
		desc string
		url  string
	}{
		{"缺少 fields", "/v1/indices/fval/facets"},
		{"字段不存在", "/v1/indices/fval/facets?fields=no_such"},
		{"非 keyword 字段", "/v1/indices/fval/facets?fields=title"},
		{"size 越界", "/v1/indices/fval/facets?fields=tags&size=999"},
		{"group_size 越界", "/v1/indices/fval/facets?fields=tags&group_by=category&group_size=999"},
		{"分组字段非 keyword", "/v1/indices/fval/facets?fields=tags&group_by=title"},
	}
	for _, tc := range cases {
		status, resp := doReq(t, http.MethodGet, ts.URL+tc.url, nil)
		if status != http.StatusBadRequest {
			t.Fatalf("%s 应 400，实际 %d: %v", tc.desc, status, resp)
		}
	}
}

func TestFacetsCacheInvalidatedByWrite(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "fcache")
	seedFacetDocs(t, ts.URL, "fcache")

	check := func(wantCacheHit bool) map[string]any {
		t.Helper()
		status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/fcache/facets?fields=tags", nil)
		if status != http.StatusOK {
			t.Fatalf("facets 失败 %d: %v", status, resp)
		}
		data := resp["data"].(map[string]any)
		hit, _ := data["cache_hit"].(bool)
		if hit != wantCacheHit {
			t.Fatalf("cache_hit 期望 %v，实际 %v", wantCacheHit, hit)
		}
		return data
	}
	check(false)
	check(true)
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/fcache/docs/d6",
		`{"fields":{"title":"新文档","tags":["Go","Java"],"category":"tech"}}`); status != http.StatusOK {
		t.Fatalf("写入失败 %d: %v", status, resp)
	}
	data := check(false)
	if n := numOf(data["docs"]); n != 6 {
		t.Fatalf("写入后 docs 应为 6，实际 %v", data["docs"])
	}
	entries := entriesOf(t, data, "tags")
	if v, _ := entries[0]["value"].(string); v != "Go" {
		t.Fatalf("写入后首项仍应为 Go，实际 %q", v)
	}
}

// 保证 URL 编码的 field 参数（中文/逗号）也能正确解析。
func TestFacetsFieldsURLEncoded(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	facetSchema(t, ts, "fenc")
	if status, resp := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/fenc/docs/e1",
		`{"fields":{"title":"编码验证","tags":["中文,标签"],"category":"tech"}}`); status != http.StatusOK {
		t.Fatalf("写入失败 %d: %v", status, resp)
	}
	q := url.Values{"fields": {"tags,category"}}
	status, resp := doReq(t, http.MethodGet, ts.URL+"/v1/indices/fenc/facets?"+q.Encode(), nil)
	if status != http.StatusOK {
		t.Fatalf("facets 失败 %d: %v", status, resp)
	}
	entries := entriesOf(t, resp["data"].(map[string]any), "tags")
	if len(entries) != 1 {
		t.Fatalf("带逗号的标签应作为一个整体值，实际 %v", entries)
	}
	if v, _ := entries[0]["value"].(string); v != "中文,标签" {
		t.Fatalf("标签值被错误拆分: %q", v)
	}
}
