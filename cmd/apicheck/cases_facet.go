package main

import (
	"fmt"
	"net/http"
	"net/url"
)

// ---------- M. 标签聚合（facet / TopN / 分组统计，v1.0.6） ----------

// apicheckFacetIndex 是聚合用例专用的临时索引（tags/category 均为 keyword）。
const apicheckFacetIndex = "apicheck-facet"

func registerFacets(c *checker) {
	group := "M. 标签聚合"
	base := "/v1/indices/" + apicheckFacetIndex

	c.add(group, "facet-cleanup", "清理聚合临时索引（不存在应 404）", func(c *checker) error {
		r, err := c.do(http.MethodDelete, base, nil, nil, false)
		if err != nil {
			return err
		}
		if r.Status != http.StatusOK && r.Status != http.StatusNotFound {
			return fmt.Errorf("清理聚合索引返回 %d", r.Status)
		}
		return nil
	})

	c.add(group, "facet-create", "创建聚合索引（tags/category 为 keyword）", func(c *checker) error {
		body := []byte(`{
  "dynamic": true,
  "default_fields": ["title"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "tags":     {"indexed":true,"stored":true,"analyzer":"keyword","multi_value":true},
    "category": {"indexed":true,"stored":true,"analyzer":"keyword"}
  }
}`)
		r, err := c.do(http.MethodPut, base, nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		return c.expectStr(r, "name", apicheckFacetIndex)
	})

	c.add(group, "facet-seed", "写入 5 篇分公司文档", func(c *checker) error {
		docs := []string{
			`{"fields":{"title":"文档一","tags":["Go","索引"],"category":"tech"}}`,
			`{"fields":{"title":"文档二","tags":["Go"],"category":"tech"}}`,
			`{"fields":{"title":"文档三","tags":["Rust"],"category":"life"}}`,
			`{"fields":{"title":"文档四","tags":["Go","Rust"],"category":"life"}}`,
			`{"fields":{"title":"文档五","category":"life"}}`,
		}
		for i, d := range docs {
			r, err := c.do(http.MethodPut, base+"/docs/f"+fmt.Sprint(i+1), nil, []byte(d), false)
			if err != nil {
				return err
			}
			if err := c.expectStatus(r, http.StatusOK); err != nil {
				return err
			}
		}
		return nil
	})

	c.add(group, "tags-top-order", "全库标签 TopN：按包含该标签的存活文档数降序", func(c *checker) error {
		vals := url.Values{"field": {"tags"}, "size": {"20"}}
		r, err := c.do(http.MethodGet, base+"/tags/top", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectNum(r, "docs", 5); err != nil {
			return err
		}
		if err := c.expectStr(r, "source", "index"); err != nil {
			return err
		}
		items := itemsOf(r)
		if len(items) != 3 {
			return fmt.Errorf("标签数应为 3，实际 %d: %v", len(items), items)
		}
		want := []struct {
			term string
			n    float64
		}{{"Go", 3}, {"Rust", 2}, {"索引", 1}}
		for i, w := range want {
			term, _ := items[i]["term"].(string)
			if term != w.term {
				return fmt.Errorf("第 %d 个标签应为 %q，实际 %q", i, w.term, term)
			}
			n, _ := numOf(items[i]["count"])
			if n != w.n {
				return fmt.Errorf("标签 %q 计数应为 %v，实际 %v", w.term, w.n, n)
			}
		}
		if ob, _ := r.Data["order_by"].(string); ob != "count" {
			return fmt.Errorf("order_by 默认应为 count，实际 %q", ob)
		}
		if n, _ := numOf(r.Data["total_terms"]); n != 3 {
			return fmt.Errorf("total_terms 应为 3，实际 %v", r.Data["total_terms"])
		}
		return nil
	})

	c.add(group, "tags-top-size", "size 截断后 total_terms 仍为候选总数", func(c *checker) error {
		vals := url.Values{"field": {"tags"}, "size": {"2"}}
		r, err := c.do(http.MethodGet, base+"/tags/top", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if n := len(itemsOf(r)); n != 2 {
			return fmt.Errorf("size=2 应返回 2 条，实际 %d", n)
		}
		if n, _ := numOf(r.Data["total_terms"]); n != 3 {
			return fmt.Errorf("截断后 total_terms 仍应为 3，实际 %v", r.Data["total_terms"])
		}
		return nil
	})

	c.add(group, "tags-top-term", "sort=term 按标签字典序（用于浏览整张标签表）", func(c *checker) error {
		vals := url.Values{"field": {"tags"}, "sort": {"term"}}
		r, err := c.do(http.MethodGet, base+"/tags/top", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if ob, _ := r.Data["order_by"].(string); ob != "term" {
			return fmt.Errorf("order_by 应为 term，实际 %q", ob)
		}
		items := itemsOf(r)
		prev := ""
		for _, it := range items {
			term, _ := it["term"].(string)
			if term < prev {
				return fmt.Errorf("按值排序未升序: %q 在 %q 之后", term, prev)
			}
			prev = term
		}
		return nil
	})

	c.add(group, "facets-multi", "多字段 facet：tags 与 category 同时统计", func(c *checker) error {
		vals := url.Values{"fields": {"tags,category"}, "size": {"10"}}
		r, err := c.do(http.MethodGet, base+"/facets", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectNum(r, "docs", 5); err != nil {
			return err
		}
		tags := facetEntriesOf(r, "tags")
		if len(tags) != 3 {
			return fmt.Errorf("tags facet 应有 3 项，实际 %v", tags)
		}
		if v, _ := tags[0]["value"].(string); v != "Go" {
			return fmt.Errorf("tags 首项应为 Go，实际 %q", v)
		}
		cats := facetEntriesOf(r, "category")
		if len(cats) != 2 {
			return fmt.Errorf("category facet 应有 2 项，实际 %v", cats)
		}
		if v, _ := cats[0]["value"].(string); v != "life" {
			return fmt.Errorf("category 首项应为 life(3 篇)，实际 %q", v)
		}
		return nil
	})

	c.add(group, "facets-group", "分组统计：按 category 分组后组内统计 tags", func(c *checker) error {
		vals := url.Values{"fields": {"tags"}, "group_by": {"category"}, "group_size": {"10"}}
		r, err := c.do(http.MethodGet, base+"/facets", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectStr(r, "group_by", "category"); err != nil {
			return err
		}
		if n, _ := numOf(r.Data["total_groups"]); n != 2 {
			return fmt.Errorf("分组总数应为 2，实际 %v", r.Data["total_groups"])
		}
		groups, _ := r.Data["groups"].([]any)
		if len(groups) != 2 {
			return fmt.Errorf("应返回 2 个分组，实际 %v", r.Data["groups"])
		}
		first, _ := groups[0].(map[string]any)
		if v, _ := first["value"].(string); v != "life" {
			return fmt.Errorf("分组应按文档数降序，首组应为 life，实际 %q", v)
		}
		if n, _ := numOf(first["count"]); n != 3 {
			return fmt.Errorf("life 组应有 3 篇，实际 %v", n)
		}
		gf, _ := first["facets"].(map[string]any)
		tags, _ := gf["tags"].([]any)
		if len(tags) != 2 {
			return fmt.Errorf("life 组的 tags 应有 2 项，实际 %v", tags)
		}
		if v, _ := tags[0].(map[string]any)["value"].(string); v != "Rust" {
			return fmt.Errorf("life 组 tags 首项应为 Rust，实际 %q", v)
		}
		return nil
	})

	c.add(group, "facets-cache", "写入后缓存立即失效，重复请求命中缓存", func(c *checker) error {
		// 先写一篇新文档：任何写入都应让此前所有聚合缓存失效。
		doc := []byte(`{"fields":{"title":"新增文档","tags":["Go","Java"],"category":"tech"}}`)
		if _, err := c.do(http.MethodPut, base+"/docs/f6", nil, doc, false); err != nil {
			return err
		}
		vals := url.Values{"fields": {"tags"}}
		r1, err := c.do(http.MethodGet, base+"/facets", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r1, http.StatusOK); err != nil {
			return err
		}
		if hit, _ := r1.Data["cache_hit"].(bool); hit {
			return fmt.Errorf("写入后缓存应失效，实际 cache_hit=true")
		}
		if err := c.expectNum(r1, "docs", 6); err != nil {
			return err
		}
		r2, err := c.do(http.MethodGet, base+"/facets", vals, nil, false)
		if err != nil {
			return err
		}
		if hit, _ := r2.Data["cache_hit"].(bool); !hit {
			return fmt.Errorf("第二次相同聚合应命中缓存")
		}
		tags := facetEntriesOf(r2, "tags")
		if len(tags) == 0 || tags[0]["value"] != "Go" {
			return fmt.Errorf("写入后 tags facet 首项应为 Go，实际 %v", tags)
		}
		return nil
	})

	c.add(group, "facets-validation", "字段缺失/非 keyword/size 越界均 400", func(c *checker) error {
		for _, q := range []string{
			"", "?fields=no_such", "?fields=title", "?fields=tags&size=999",
			"?fields=tags&group_by=title", "?fields=tags&group_by=category&group_size=999",
		} {
			r, err := c.do(http.MethodGet, base+"/facets"+q, nil, nil, false)
			if err != nil {
				return err
			}
			if r.Status != http.StatusBadRequest {
				return fmt.Errorf("%s 期望 400，实际 %d（msg=%q）", q, r.Status, r.Msg)
			}
		}
		return nil
	})

	c.add(group, "facet-cleanup-after", "用例结束删除聚合临时索引", func(c *checker) error {
		r, err := c.do(http.MethodDelete, base, nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		return nil
	})
}

// facetEntriesOf 取 data.facets[field] 数组。
func facetEntriesOf(r *resp, field string) []map[string]any {
	facets, _ := r.Data["facets"].(map[string]any)
	if facets == nil {
		return nil
	}
	arr, _ := facets[field].([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}
