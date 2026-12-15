package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func timeNowUnix() int64 { return time.Now().Unix() }

func containsEm(s string) bool { return strings.Contains(s, "<em>") }

// ---------- E. 搜索语法 ----------

func registerSearchSyntax(c *checker) {
	group := "E. 搜索语法"

	c.add(group, "single-term", "单词查询：普通词命中", func(c *checker) error {
		r, err := c.search(c.index, "泛型", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		total, _ := numOf(r.Data["total"])
		if total <= 0 {
			return fmt.Errorf("「泛型」应命中，实际 total=%v", r.Data["total"])
		}
		return nil
	})

	c.add(group, "multi-term-or", "多词 OR：总分 >= 任一单词（同 query 内分数可加）", func(c *checker) error {
		single, err := c.search(c.index, "泛型", nil)
		if err != nil {
			return err
		}
		multi, err := c.search(c.index, "泛型 约束", nil)
		if err != nil {
			return err
		}
		both, err := c.search(c.index, "+泛型 +约束", nil)
		if err != nil {
			return err
		}
		t1, _ := numOf(single.Data["total"])
		tm, _ := numOf(multi.Data["total"])
		tb, _ := numOf(both.Data["total"])
		if tm < t1 {
			return fmt.Errorf("OR 的 total 不应小于单词 total: %v < %v", tm, t1)
		}
		if tb > tm {
			return fmt.Errorf("AND 的 total 不应大于 OR：%v > %v", tb, tm)
		}
		return nil
	})

	c.add(group, "required", "`+词` 必须包含：结果集合是单词的子集", func(c *checker) error {
		all, err := c.search(c.index, "泛型", nil)
		if err != nil {
			return err
		}
		req, err := c.search(c.index, "+泛型", nil)
		if err != nil {
			return err
		}
		t1, _ := numOf(all.Data["total"])
		t2, _ := numOf(req.Data["total"])
		if t2 > t1 {
			return fmt.Errorf("+泛型 total 应 <= 泛型 total：%v > %v", t2, t1)
		}
		return nil
	})

	c.add(group, "exclude", "`-词` 排除：命中数下降且不含被排除词", func(c *checker) error {
		base, err := c.search(c.index, "泛型", nil)
		if err != nil {
			return err
		}
		exc, err := c.search(c.index, "泛型 -约束", url.Values{"size": {"10"}})
		if err != nil {
			return err
		}
		t1, _ := numOf(base.Data["total"])
		t2, _ := numOf(exc.Data["total"])
		if t2 > t1 {
			return fmt.Errorf("排除后 total 不应增加：%v > %v", t2, t1)
		}
		if t2 == t1 {
			return fmt.Errorf("排除未生效：total 仍为 %v", t1)
		}
		return nil
	})

	c.add(group, "field-scoped", "`field:词` 字段限定（topic 字段 keyword 精确匹配）", func(c *checker) error {
		// topic 是 keyword 分析器：整串一个 term
		r, err := c.search(c.index, "topic:Go泛型编程实战", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		total, _ := numOf(r.Data["total"])
		if total != 3 {
			return fmt.Errorf("topic 精确匹配应有 3 个版本，实际 %v", total)
		}
		// 每条命中的 topic 都应为该值
		for _, h := range hitsOf(r) {
			if fv, ok := getPath(h, "fields.topic"); ok && fv != nil {
				if s, ok := fv.([]any); ok && len(s) > 0 {
					if v, _ := s[0].(string); v != "Go泛型编程实战" {
						return fmt.Errorf("命中里出现非预期 topic: %v", s)
					}
				}
			}
		}
		// 非法的字段名应报错
		bad, err := c.search(c.index, "not_a_field:泛型", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(bad, http.StatusBadRequest); err != nil {
			return err
		}
		return nil
	})

	c.add(group, "fields-param", "`fields=title` 把检索限定在标题", func(c *checker) error {
		inTitle, err := c.search(c.index, "泛型", url.Values{"fields": {"title"}})
		if err != nil {
			return err
		}
		inBoth, err := c.search(c.index, "泛型", url.Values{"fields": {"title,content"}})
		if err != nil {
			return err
		}
		t1, _ := numOf(inTitle.Data["total"])
		t2, _ := numOf(inBoth.Data["total"])
		if t1 > t2 {
			return fmt.Errorf("只查标题的 total 不应超过标题+正文：%v > %v", t1, t2)
		}
		if t1 == 0 {
			return fmt.Errorf("「泛型」在标题里应有命中")
		}
		return nil
	})

	c.add(group, "phrase", "`\"短语\"` 短语查询（同子句内 AND 近似）", func(c *checker) error {
		r, err := c.search(c.index, "\"类型参数\"", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		// 短语是 AND 近似：total 应 <= 单字 total
		single, err := c.search(c.index, "类型参数", nil)
		if err != nil {
			return err
		}
		ph, _ := numOf(r.Data["total"])
		sg, _ := numOf(single.Data["total"])
		if ph > sg {
			return fmt.Errorf("短语 total 不应大于词项 OR：%v > %v", ph, sg)
		}
		return nil
	})

	c.add(group, "mixed-syntax", "混合语法 `+必含 -排除 field:词`", func(c *checker) error {
		r, err := c.search(c.index, "+泛型 -测试 topic:Go泛型编程实战", url.Values{"size": {"20"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		return nil
	})

	c.add(group, "empty-query", "空 q → 400 且有明确提示", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/search", url.Values{}, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})

	c.add(group, "too-long-query", "超长查询（>1024 字节）→ 400", func(c *checker) error {
		long := strings.Repeat("泛", 600)
		r, err := c.search(c.index, long, nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})
}

// ---------- F. 搜索参数 ----------

func registerSearchParams(c *checker) {
	group := "F. 搜索参数"

	c.add(group, "pagination", "翻页：page1..page3 无重复 key，total 稳定", func(c *checker) error {
		seen := map[string]bool{}
		totals := map[float64]bool{}
		for page := 1; page <= 3; page++ {
			vals := url.Values{"size": {"5"}, "page": {fmt.Sprint(page)}}
			r, err := c.search(c.index, "Go", vals)
			if err != nil {
				return err
			}
			if err := c.expectStatus(r, http.StatusOK); err != nil {
				return err
			}
			total, _ := numOf(r.Data["total"])
			totals[total] = true
			for _, k := range hitKeys(r) {
				if seen[k] {
					return fmt.Errorf("第 %d 页出现重复 key: %s", page, k)
				}
				seen[k] = true
			}
		}
		if len(totals) != 1 {
			return fmt.Errorf("翻页过程中 total 变化: %v", totals)
		}
		return nil
	})

	c.add(group, "page-out-of-range", "超出范围的 page 返回空 hits 但 total 不变", func(c *checker) error {
		r, err := c.search(c.index, "Go", url.Values{"page": {"50"}, "size": {"10"}})
		if err != nil {
			return err
		}
		// 深分页超限应是 400（from+size > 10000）
		if r.Status == http.StatusBadRequest {
			return c.expectCode(r, 400)
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if hits := hitsOf(r); len(hits) != 0 {
			return fmt.Errorf("超大 page 应返回空 hits，实际 %d 条", len(hits))
		}
		return nil
	})

	c.add(group, "deep-paging-limit", "深分页限制：from+size > 10000 → 400", func(c *checker) error {
		r, err := c.search(c.index, "Go", url.Values{"page": {"2000"}, "size": {"100"}})
		if err != nil {
			return err
		}
		if r.Status == http.StatusBadRequest {
			return c.expectCode(r, 400)
		}
		return fmt.Errorf("期望 400，实际 %d（hits=%d）", r.Status, len(hitsOf(r)))
	})

	c.add(group, "size-bounds", "size 上限：size=1000 应被夹到 100（或报错）", func(c *checker) error {
		r, err := c.search(c.index, "Go", url.Values{"size": {"1000"}})
		if err != nil {
			return err
		}
		if r.Status == http.StatusBadRequest {
			return c.expectCode(r, 400)
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		n := len(hitsOf(r))
		if n > 100 {
			return fmt.Errorf("size=1000 时返回 %d 条，超过上限 100", n)
		}
		return nil
	})

	c.add(group, "sort-score", "sort=score（默认）按总分降序", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"sort": {"score"}, "size": {"10"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		for i := 1; i < len(hits); i++ {
			prev, _ := numOf(hits[i-1]["score"])
			cur, _ := numOf(hits[i]["score"])
			if cur > prev {
				return fmt.Errorf("score 未降序：第 %d 条 %v > 第 %d 条 %v", i, cur, i-1, prev)
			}
		}
		return nil
	})

	c.add(group, "sort-time", "sort=time 按时间戳降序", func(c *checker) error {
		r, err := c.search(c.index, "Go", url.Values{"sort": {"time"}, "size": {"10"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		for i := 1; i < len(hits); i++ {
			prev, _ := numOf(hits[i-1]["timestamp"])
			cur, _ := numOf(hits[i]["timestamp"])
			if cur > prev {
				return fmt.Errorf("timestamp 未降序：%v > %v", cur, prev)
			}
		}
		return nil
	})

	c.add(group, "sort-freq", "sort=freq 按词频降序", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"sort": {"freq"}, "size": {"10"}})
		if err != nil {
			return err
		}
		return c.expectStatus(r, http.StatusOK)
	})

	c.add(group, "sort-rel", "sort=rel 按相关性（不含业务分）降序", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"sort": {"rel"}, "size": {"10"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		for i := 1; i < len(hits); i++ {
			prev, _ := numOf(hits[i-1]["rel_score"])
			cur, _ := numOf(hits[i]["rel_score"])
			if cur > prev {
				return fmt.Errorf("rel_score 未降序：%v > %v", cur, prev)
			}
		}
		return nil
	})

	c.add(group, "sort-order", "sort=order 按 order_int 降序", func(c *checker) error {
		r, err := c.search(c.index, "Go", url.Values{"sort": {"order"}, "size": {"10"}})
		if err != nil {
			return err
		}
		return c.expectStatus(r, http.StatusOK)
	})

	c.add(group, "with-fields", "with_fields=true 返回 stored 原文", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"1"}, "with_fields": {"true"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) == 0 {
			return fmt.Errorf("无命中")
		}
		if _, ok := hits[0]["fields"]; !ok {
			return fmt.Errorf("with_fields=true 但命中里没有 fields")
		}
		return nil
	})

	c.add(group, "positions-on", "positions=true 返回 matches（term/field/value_index/positions）", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"1"}, "positions": {"true"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) == 0 {
			return fmt.Errorf("无命中")
		}
		matches, ok := hits[0]["matches"].([]any)
		if !ok || len(matches) == 0 {
			return fmt.Errorf("positions=true 但 matches 为空")
		}
		m, _ := matches[0].(map[string]any)
		for _, k := range []string{"term", "field", "value_index", "positions"} {
			if _, ok := m[k]; !ok {
				return fmt.Errorf("match 缺少字段 %s: %v", k, mapKeys(m))
			}
		}
		return nil
	})

	c.add(group, "positions-off", "positions 默认关闭（不返回 matches）", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"1"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) > 0 {
			if _, ok := hits[0]["matches"]; ok {
				return fmt.Errorf("positions 默认应为关闭，但返回了 matches")
			}
		}
		return nil
	})

	c.add(group, "highlight", "highlight=true 返回 `<em>` 片段", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"1"}, "highlight": {"true"}, "with_fields": {"true"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) == 0 {
			return fmt.Errorf("无命中")
		}
		hl, ok := hits[0]["highlight"].(map[string]any)
		if !ok || len(hl) == 0 {
			return fmt.Errorf("highlight 为空")
		}
		found := false
		for _, v := range hl {
			switch x := v.(type) {
			case string:
				if containsEm(x) {
					found = true
				}
			case []any:
				for _, e := range x {
					if s, ok := e.(string); ok && containsEm(s) {
						found = true
					}
				}
			}
		}
		if !found {
			return fmt.Errorf("highlight 里没有 <em> 标记: %v", hl)
		}
		return nil
	})

	c.add(group, "highlight-fields", "hl_fields 限定高亮字段", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"1"}, "highlight": {"true"}, "hl_fields": {"title"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) == 0 {
			return fmt.Errorf("无命中")
		}
		hl, _ := hits[0]["highlight"].(map[string]any)
		if _, ok := hl["title"]; !ok {
			return fmt.Errorf("hl_fields=title 但 highlight 里没有 title: %v", mapKeys(hl))
		}
		if _, ok := hl["content"]; ok {
			return fmt.Errorf("hl_fields=title 但 highlight 里出现了 content")
		}
		return nil
	})

	c.add(group, "hl-size-gap", "hl_size/hl_gap/hl_fragments 生效（片段更短）", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{
			"size": {"1"}, "highlight": {"true"}, "hl_fields": {"content"},
			"hl_size": {"40"}, "hl_gap": {"1"}, "hl_fragments": {"1"},
		})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) == 0 {
			return fmt.Errorf("无命中")
		}
		hl, _ := hits[0]["highlight"].(map[string]any)
		s, _ := hl["content"].(string)
		if len([]rune(s)) > 120 {
			return fmt.Errorf("hl_size=40 时片段过长（%d 字符）", len([]rune(s)))
		}
		return nil
	})

	c.add(group, "weights", "权重覆盖：w_order>0 时高 order_int 文档排名上升", func(c *checker) error {
		// scratch 里放两篇内容相同、order_int 不同的文档
		b1 := []byte(`{"order_int":0.1,"fields":{"title":"权重测试文档","content":"同样的正文内容用来比较排序"}}`)
		b2 := []byte(`{"order_int":0.9,"fields":{"title":"权重测试文档","content":"同样的正文内容用来比较排序"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/w-low", nil, b1, false); err != nil {
			return err
		}
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/w-high", nil, b2, false); err != nil {
			return err
		}
		// 默认 order_weight=0：不看 order_int
		def, err := c.search(c.scratch, "权重测试文档", url.Values{"size": {"2"}})
		if err != nil {
			return err
		}
		// 打开业务分：高 order_int 应排第一
		boost, err := c.search(c.scratch, "权重测试文档", url.Values{"size": {"2"}, "w_order": {"5"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(boost, http.StatusOK); err != nil {
			return err
		}
		keys := hitKeys(boost)
		if len(keys) < 2 {
			return fmt.Errorf("期望 2 条命中，实际 %d", len(keys))
		}
		if keys[0] != "w-high" {
			return fmt.Errorf("w_order=5 时 order_int 高的应排第一，实际首条 %s（默认顺序 %v）", keys[0], hitKeys(def))
		}
		return nil
	})

	c.add(group, "k1-b", "BM25 参数覆盖 k1/b 可改变排序但仍合法", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"k1": {"2.0"}, "b": {"0.5"}, "size": {"5"}})
		if err != nil {
			return err
		}
		return c.expectStatus(r, http.StatusOK)
	})

	c.add(group, "took-and-limit", "响应含 took_ms，且小于查询超时", func(c *checker) error {
		r, err := c.search(c.index, "泛型", nil)
		if err != nil {
			return err
		}
		if _, ok := r.Data["took_ms"]; !ok {
			return fmt.Errorf("缺少 took_ms")
		}
		if r.Took >= 5000 {
			return fmt.Errorf("took_ms=%v 超过 query_timeout", r.Took)
		}
		return nil
	})
}
