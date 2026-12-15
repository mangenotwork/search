package main

import (
	"fmt"
	"net/http"
	"net/url"
)

// ---------- G. 排序与相关性（真实语料） ----------

func registerSearchRanking(c *checker) {
	group := "G. 相关性排序（真实语料）"

	c.add(group, "ranking-desc", "分数严格降序且命中非空", func(c *checker) error {
		r, err := c.search(c.index, "泛型", url.Values{"size": {"10"}})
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
		for i := 1; i < len(hits); i++ {
			prev, _ := numOf(hits[i-1]["score"])
			cur, _ := numOf(hits[i]["score"])
			if cur > prev {
				return fmt.Errorf("第 %d 条分数上升：%v -> %v", i, prev, cur)
			}
		}
		return nil
	})

	c.add(group, "title-weight", "标题权重更高：标题命中(weight=3) 排在正文命中(weight=1) 之前", func(c *checker) error {
		// 两篇受控文档：A 的词只在标题；B 的同词在正文出现两次。
		word := fmt.Sprintf("权重词%d", timeNowUnix()-1765000000)
		a := []byte(fmt.Sprintf(`{"fields":{"title":"%s","content":"无关内容"}}`, word))
		b := []byte(fmt.Sprintf(`{"fields":{"title":"无关标题","content":"%s %s 出现两次的词"}}`, word, word))
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/tw-title", nil, a, false); err != nil {
			return err
		}
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/tw-body", nil, b, false); err != nil {
			return err
		}
		r, err := c.search(c.scratch, word, url.Values{"size": {"5"}, "with_fields": {"true"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) < 2 {
			return fmt.Errorf("期望 2 条命中，实际 %d", len(hits))
		}
		firstKey, _ := hits[0]["key"].(string)
		if firstKey != "tw-title" {
			sa, _ := numOf(hits[0]["score"])
			sb, _ := numOf(hits[1]["score"])
			return fmt.Errorf("标题命中(weight=3) 应排第一，实际首条 %s（%.3f vs %.3f）", firstKey, sa, sb)
		}
		return nil
	})

	c.add(group, "version-ranking", "同一主题三版本：完整版分数高于精简版（正文更长）", func(c *checker) error {
		r, err := c.search(c.index, "topic:Go泛型编程实战", url.Values{"size": {"5"}, "with_fields": {"true"}})
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		hits := hitsOf(r)
		if len(hits) != 3 {
			return fmt.Errorf("该主题应有 3 个版本，实际 %d", len(hits))
		}
		var orig, slim float64
		for _, h := range hits {
			key, _ := h["key"].(string)
			sc, _ := numOf(h["score"])
			switch {
			case contains(key, "-精简版"):
				slim = sc
			case contains(key, "v2.md"):
				orig = sc
			}
		}
		if orig == 0 || slim == 0 {
			return fmt.Errorf("未取到两个版本分数（orig=%v slim=%v）", orig, slim)
		}
		if orig < slim {
			return fmt.Errorf("完整版分数应 >= 精简版：%v < %v", orig, slim)
		}
		return nil
	})

	c.add(group, "zero-hit", "不存在的词：total=0 且 hits 为空数组", func(c *checker) error {
		r, err := c.search(c.index, "qqzzzzkk", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectNum(r, "total", 0); err != nil {
			return err
		}
		if hits := hitsOf(r); len(hits) != 0 {
			return fmt.Errorf("应返回空 hits，实际 %d", len(hits))
		}
		return nil
	})
}

// ---------- H. B 端点：按 key + term 查位置 ----------

func registerTermPositions(c *checker) {
	group := "H. 位置查询（B 端点）"

	c.add(group, "terms-basic", "/docs/{key}/terms 返回 term/field/positions", func(c *checker) error {
		vals := url.Values{"terms": {"泛"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/docs/001-Go泛型编程实战v2.md/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		matches, ok := r.Data["matches"].([]any)
		if !ok || len(matches) == 0 {
			return fmt.Errorf("matches 为空: %v", r.Data)
		}
		m, _ := matches[0].(map[string]any)
		for _, k := range []string{"term", "field", "value_index", "positions"} {
			if _, ok := m[k]; !ok {
				return fmt.Errorf("match 缺少 %s: %v", k, mapKeys(m))
			}
		}
		pos, _ := m["positions"].([]any)
		if len(pos) == 0 {
			return fmt.Errorf("positions 为空")
		}
		return nil
	})

	c.add(group, "terms-multi", "一次查多个 term", func(c *checker) error {
		vals := url.Values{"terms": {"泛,类型"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/docs/001-Go泛型编程实战v2.md/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		matches, _ := r.Data["matches"].([]any)
		seen := map[string]bool{}
		for _, e := range matches {
			if m, ok := e.(map[string]any); ok {
				if t, _ := m["term"].(string); t != "" {
					seen[t] = true
				}
			}
		}
		if !seen["泛"] {
			return fmt.Errorf("未查到「泛」的位置")
		}
		return nil
	})

	c.add(group, "terms-field-filter", "fields 参数限定字段", func(c *checker) error {
		vals := url.Values{"terms": {"泛"}, "fields": {"title"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/docs/001-Go泛型编程实战v2.md/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		matches, _ := r.Data["matches"].([]any)
		for _, e := range matches {
			if m, ok := e.(map[string]any); ok {
				if f, _ := m["field"].(string); f != "title" {
					return fmt.Errorf("fields=title 但出现了字段 %s", f)
				}
			}
		}
		return nil
	})

	c.add(group, "terms-doc-not-found", "不存在的 key → 404", func(c *checker) error {
		vals := url.Values{"terms": {"泛"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/docs/不存在的文档.md/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusNotFound); err != nil {
			return err
		}
		return c.expectCode(r, 404)
	})

	c.add(group, "terms-missing-param", "缺少 terms 参数 → 400", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/docs/001-Go泛型编程实战v2.md/terms", url.Values{}, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})
}
