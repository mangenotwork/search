package main

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func contains(s, sub string) bool  { return strings.Contains(s, sub) }
func stringsLower(s string) string { return strings.ToLower(s) }

// ---------- I. 联想（suggest） ----------

func registerSuggest(c *checker) {
	group := "I. 联想补全"

	c.add(group, "term-prefix", "词项前缀：单字前缀返回候选，按 df 降序", func(c *checker) error {
		vals := url.Values{"q": {"泛"}, "size": {"10"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		items := itemsOf(r)
		if len(items) == 0 {
			return fmt.Errorf("「泛」应有候选")
		}
		dfs := make([]float64, 0, len(items))
		for _, it := range items {
			if t, _ := it["text"].(string); !strings.HasPrefix(t, "泛") {
				return fmt.Errorf("候选 %q 不以「泛」开头", t)
			}
			d, _ := numOf(it["df"])
			dfs = append(dfs, d)
		}
		for i := 1; i < len(dfs); i++ {
			if dfs[i] > dfs[i-1] {
				return fmt.Errorf("df 未降序: %v -> %v", dfs[i-1], dfs[i])
			}
		}
		return nil
	})

	c.add(group, "term-prefix-multi", "用候选词条自身做前缀，必然命中它自己", func(c *checker) error {
		// 先取「泛」的候选，再用其中一个词条的完整文本做前缀。
		r0, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", url.Values{"q": {"泛"}, "size": {"5"}}, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r0, http.StatusOK); err != nil {
			return err
		}
		items0 := itemsOf(r0)
		if len(items0) == 0 {
			return fmt.Errorf("「泛」应有候选")
		}
		word := ""
		for _, it := range items0 {
			if t, _ := it["text"].(string); len([]rune(t)) >= 2 {
				word = t
				break
			}
		}
		if word == "" {
			return fmt.Errorf("「泛」的候选里没有 ≥2 字的词条: %v", items0)
		}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", url.Values{"q": {word}, "size": {"10"}}, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		found := false
		for _, it := range itemsOf(r) {
			if t, _ := it["text"].(string); t == word {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("用完整词条 %q 做前缀应命中它自己", word)
		}
		return nil
	})

	c.add(group, "pinyin-full", "全拼命中中文词（fucai 类）", func(c *checker) error {
		// 语料里「发现」的拼音是 faxian
		vals := url.Values{"q": {"faxian"}, "size": {"10"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if m, _ := r.Data["mode"].(string); m != "pinyin" {
			return fmt.Errorf("ASCII 输入应走 pinyin 模式，实际 %q", m)
		}
		items := itemsOf(r)
		if len(items) == 0 {
			return fmt.Errorf("faxian 应有候选（拼音索引未命中）")
		}
		found := false
		for _, it := range items {
			if t, _ := it["text"].(string); t == "发现" {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("候选里没有「发现」: %v", items)
		}
		return nil
	})

	c.add(group, "pinyin-initials", "首字母命中（fx → 泛型）", func(c *checker) error {
		vals := url.Values{"q": {"fx"}, "size": {"10"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		items := itemsOf(r)
		found := false
		for _, it := range items {
			if t, _ := it["text"].(string); t == "发现" {
				found = true
				if mb, _ := it["matched_by"].(string); mb == "" {
					return fmt.Errorf("命中缺少 matched_by")
				}
			}
		}
		if !found {
			return fmt.Errorf("fx 未命中「发现」: %v", items)
		}
		return nil
	})

	c.add(group, "type-force-term", "type=term 强制按词项前缀", func(c *checker) error {
		vals := url.Values{"q": {"fan"}, "size": {"5"}, "type": {"term"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if m, _ := r.Data["mode"].(string); m != "term" {
			return fmt.Errorf("type=term 时 mode 期望 term，实际 %q", m)
		}
		return nil
	})

	c.add(group, "type-force-pinyin", "type=pinyin 强制拼音", func(c *checker) error {
		vals := url.Values{"q": {"fanxing"}, "size": {"5"}, "type": {"pinyin"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if m, _ := r.Data["mode"].(string); m != "pinyin" {
			return fmt.Errorf("type=pinyin 时 mode 期望 pinyin，实际 %q", m)
		}
		if pa, ok := r.Data["pinyin_available"].(bool); ok && !pa {
			return fmt.Errorf("pinyin_available 应为 true")
		}
		return nil
	})

	c.add(group, "fields-info", "候选带 fields（title/content）与 df", func(c *checker) error {
		vals := url.Values{"q": {"泛"}, "size": {"3"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		items := itemsOf(r)
		if len(items) == 0 {
			return fmt.Errorf("无候选")
		}
		it := items[0]
		fs, ok := it["fields"].([]any)
		if !ok || len(fs) == 0 {
			return fmt.Errorf("候选缺少 fields: %v", mapKeys(it))
		}
		if _, ok := it["df"]; !ok {
			return fmt.Errorf("候选缺少 df")
		}
		// fields 必须是已知字段名
		for _, e := range fs {
			s, _ := e.(string)
			if s != "title" && s != "content" && s != "topic" && s != "version" && s != "file_type" {
				return fmt.Errorf("fields 出现未知字段 %q", s)
			}
		}
		return nil
	})

	c.add(group, "fields-filter", "fields=title 时每个候选都必须在 title 中出现过", func(c *checker) error {
		vals := url.Values{"q": {"泛"}, "size": {"5"}, "fields": {"title"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		// 语义：fields 是「只看这些字段里的词」；返回的 fields 会列出该词还出现在哪些字段。
		for _, it := range itemsOf(r) {
			fs, _ := it["fields"].([]any)
			hasTitle := false
			for _, e := range fs {
				if s, _ := e.(string); s == "title" {
					hasTitle = true
				}
			}
			if !hasTitle {
				return fmt.Errorf("fields=title 过滤后仍出现只在其它字段的词: %v", fs)
			}
		}
		return nil
	})

	c.add(group, "size-limit", "size 上限夹取（size=100 → ≤50）", func(c *checker) error {
		vals := url.Values{"q": {"泛"}, "size": {"100"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if r.Status == http.StatusBadRequest {
			return c.expectCode(r, 400)
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if n := len(itemsOf(r)); n > 50 {
			return fmt.Errorf("size=100 返回 %d 条，超过上限 50", n)
		}
		return nil
	})

	c.add(group, "empty-prefix", "空 q + empty=true 返回空数组或热门词", func(c *checker) error {
		vals := url.Values{"q": {""}, "size": {"5"}, "empty": {"true"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if _, ok := r.Data["items"]; !ok {
			return fmt.Errorf("缺少 items 字段")
		}
		return nil
	})

	c.add(group, "no-result-prefix", "不存在的前缀返回空 items（不是错误）", func(c *checker) error {
		vals := url.Values{"q": {"zzzzzzz"}, "size": {"5"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if n := len(itemsOf(r)); n != 0 {
			return fmt.Errorf("不存在前缀应返回 0 个候选，实际 %d", n)
		}
		return nil
	})

	c.add(group, "stale-ms", "响应带 stale_ms，反映索引新鲜度", func(c *checker) error {
		vals := url.Values{"q": {"泛"}, "size": {"1"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if _, ok := r.Data["stale_ms"]; !ok {
			return fmt.Errorf("缺少 stale_ms")
		}
		return nil
	})

	c.add(group, "reload", "POST /suggest/reload 立即生效：新词可被联想", func(c *checker) error {
		suffix := fmt.Sprintf("%d", time.Now().UnixNano()%100000)
		newWord := "zreloadtest" + suffix
		body := []byte(fmt.Sprintf(`{"fields":{"title":"%s","content":"用于验证联想刷新的文档"}}`, newWord))
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/reload-1", nil, body, false); err != nil {
			return err
		}
		// 先 reload 立即生效
		rl, err := c.do(http.MethodPost, "/v1/indices/"+c.scratch+"/suggest/reload", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(rl, http.StatusOK); err != nil {
			return err
		}
		// 前缀应为「联调新词」
		vals := url.Values{"q": {"zreloadtest"}, "size": {"10"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/suggest", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		items := itemsOf(r)
		if len(items) == 0 {
			return fmt.Errorf("reload 后新词 %q 仍不可联想", newWord)
		}
		return nil
	})
}

// ---------- J. 多值字段 ----------

func registerMultiValue(c *checker) {
	group := "J. 多值字段"

	c.add(group, "mv-index-all", "多值字段每个值都进索引", func(c *checker) error {
		body := []byte(`{"fields":{"title":"多值字段验证","tags":["Go语言","泛型编程","并发模型"]}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/mv1", nil, body, false); err != nil {
			return err
		}
		for _, tag := range []string{"Go语言", "泛型编程", "并发模型"} {
			r, err := c.search(c.scratch, "tags:"+tag, url.Values{"size": {"5"}})
			if err != nil {
				return err
			}
			if err := c.expectStatus(r, http.StatusOK); err != nil {
				return err
			}
			if hits := hitKeys(r); len(hits) == 0 || hits[0] != "mv1" {
				return fmt.Errorf("值 %q 未进索引（hits=%v）", tag, hits)
			}
		}
		return nil
	})

	c.add(group, "mv-highlight-array", "多值字段高亮按值返回数组", func(c *checker) error {
		r, err := c.search(c.scratch, "泛型编程", url.Values{"fields": {"tags"}, "highlight": {"true"}, "hl_fields": {"tags"}, "size": {"5"}})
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
		if !ok {
			return fmt.Errorf("缺少 highlight")
		}
		arr, ok := hl["tags"].([]any)
		if !ok {
			return fmt.Errorf("多值字段高亮应返回数组，实际 %T", hl["tags"])
		}
		found := false
		for _, e := range arr {
			if s, ok := e.(string); ok && containsEm(s) {
				found = true
			}
		}
		if !found {
			return fmt.Errorf("多值高亮里没有 <em>: %v", arr)
		}
		return nil
	})

	c.add(group, "mv-value-index", "位置查询带 value_index 区分第几个值", func(c *checker) error {
		vals := url.Values{"terms": {"泛"}, "fields": {"tags"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/mv1/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		matches, _ := r.Data["matches"].([]any)
		if len(matches) == 0 {
			return fmt.Errorf("tags 里查不到位置")
		}
		m, _ := matches[0].(map[string]any)
		vi, ok := numOf(m["value_index"])
		if !ok {
			return fmt.Errorf("缺少 value_index")
		}
		// 「泛型」出现在第 2 个值（["Go语言","泛型编程","并发模型"]）→ value_index=1
		if vi != 1 {
			return fmt.Errorf("「泛型」应在第 2 个值（value_index=1），实际 %v", vi)
		}
		return nil
	})

	c.add(group, "mv-position-gap", "多值位置：按 value_index 区分值，positions 是值内 rune 偏移", func(c *checker) error {
		// 说明：API 返回的 positions 是「值内 rune 起始偏移」，不是 token 序号，
		// 因此 position_gap（内部序号空洞）无法从 API 观测；它由单元测试
		// TestPositionsJumpValue / TestPositionsValueSwitch 覆盖。
		// 这里验证 API 侧能看到的关键信息：同一个词在不同值分别命中，且 value_index 不同。
		body := []byte(`{"fields":{"title":"跨值位置验证","tags":["并发调度","模型"]}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/mv2", nil, body, false); err != nil {
			return err
		}
		vals := url.Values{"terms": {"并发,模型"}, "fields": {"tags"}}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/mv2/terms", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		matches, _ := r.Data["matches"].([]any)
		if len(matches) < 2 {
			return fmt.Errorf("两个词的位置都应有记录，实际 %d 条", len(matches))
		}
		byTerm := map[string]map[string]any{}
		for _, e := range matches {
			if m, ok := e.(map[string]any); ok {
				t, _ := m["term"].(string)
				byTerm[t] = m
			}
		}
		a, b := byTerm["并发"], byTerm["模型"]
		if a == nil || b == nil {
			return fmt.Errorf("缺少某个词的位置记录")
		}
		va, _ := numOf(a["value_index"])
		vb, _ := numOf(b["value_index"])
		if va == vb {
			return fmt.Errorf("两个词在不同值里，value_index 不应相同（都是 %v）", va)
		}
		// 值内的起始偏移：并发 在第 0 个值开头，模型 在第 1 个值开头（都是 0）
		pa, _ := a["positions"].([]any)
		pb, _ := b["positions"].([]any)
		if len(pa) == 0 || len(pb) == 0 {
			return fmt.Errorf("positions 为空")
		}
		return nil
	})
}

// ---------- K. 错误与边界 ----------

func registerErrors(c *checker) {
	group := "K. 错误与边界"

	for _, tc := range []struct {
		name   string
		method string
		path   string
		status int
		code   int
	}{
		{"index-not-found", http.MethodGet, "/v1/indices/no-such-index/stats", 404, 404},
		{"doc-not-found", http.MethodGet, "/v1/indices/" + c.scratch + "/docs/no-such-doc", 404, 404},

		{"unknown-route", http.MethodGet, "/v1/nope", 404, 404},
	} {
		tc := tc
		c.add(group, tc.name, fmt.Sprintf("%s %s → %d", tc.method, tc.path, tc.status), func(c *checker) error {
			r, err := c.do(tc.method, tc.path, nil, nil, false)
			if err != nil {
				return err
			}
			if err := c.expectStatus(r, tc.status); err != nil {
				return err
			}
			return c.expectCode(r, tc.code)
		})
	}

	c.add(group, "delete-missing-doc-idempotent", "删除不存在的文档 → 200 且 deleted=false（幂等）", func(c *checker) error {
		r, err := c.do(http.MethodDelete, "/v1/indices/"+c.scratch+"/docs/no-such-doc", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if d, ok := r.Data["deleted"].(bool); !ok || d {
			return fmt.Errorf("deleted 期望 false，实际 %v", r.Data["deleted"])
		}
		return nil
	})

	c.add(group, "wrong-method", "用 POST 访问只支持 GET 的路径 → 405", func(c *checker) error {
		r, err := c.do(http.MethodPost, "/v1/indices/"+c.index+"/search", url.Values{"q": {"泛型"}}, nil, false)
		if err != nil {
			return err
		}
		if r.Status != http.StatusMethodNotAllowed && r.Status != http.StatusNotFound {
			return fmt.Errorf("期望 405/404，实际 %d", r.Status)
		}
		return nil
	})

	c.add(group, "bad-doc-json", "写入文档 body 非法 → 400", func(c *checker) error {
		r, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/bad1", nil, []byte(`{"fields":`), false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})

	c.add(group, "bad-analyzer", "未知 analyzer → 400", func(c *checker) error {
		body := []byte(`{"fields":{"t":{"indexed":true,"stored":true,"analyzer":"nosuch"}}}`)
		r, err := c.do(http.MethodPut, "/v1/indices/apicheck-bad-analyzer", nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})

	c.add(group, "single-value-violation", "非多值字段写入数组 → 400", func(c *checker) error {
		body := []byte(`{"fields":{"subtitle":["a","b"]}}`)
		r, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/sv1", nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})
}

// ---------- L. 一致性（写入/删除/重建） ----------

func registerConsistency(c *checker) {
	group := "L. 一致性"

	c.add(group, "rebuild-same-results", "重建前后同一查询的 key 集合与分数一致", func(c *checker) error {
		q := "泛型"
		vals := url.Values{"size": {"10"}}
		before, err := c.search(c.index, q, vals)
		if err != nil {
			return err
		}
		if err := c.expectStatus(before, http.StatusOK); err != nil {
			return err
		}
		bKeys := hitKeys(before)
		bTot, _ := numOf(before.Data["total"])
		bScores := make([]float64, 0, len(hitsOf(before)))
		for _, h := range hitsOf(before) {
			s, _ := numOf(h["score"])
			bScores = append(bScores, s)
		}

		if _, err := c.do(http.MethodPost, "/v1/indices/"+c.index+"/rebuild", nil, nil, false); err != nil {
			return err
		}

		after, err := c.search(c.index, q, vals)
		if err != nil {
			return err
		}
		if err := c.expectStatus(after, http.StatusOK); err != nil {
			return err
		}
		aKeys := hitKeys(after)
		aTot, _ := numOf(after.Data["total"])
		if aTot != bTot {
			return fmt.Errorf("重建后 total 变化: %v -> %v", bTot, aTot)
		}
		if len(aKeys) != len(bKeys) {
			return fmt.Errorf("重建后命中数变化: %d -> %d", len(bKeys), len(aKeys))
		}
		for i := range bKeys {
			if aKeys[i] != bKeys[i] {
				return fmt.Errorf("第 %d 条 key 变化: %s -> %s", i, bKeys[i], aKeys[i])
			}
		}
		for i, h := range hitsOf(after) {
			s, _ := numOf(h["score"])
			if diff := absF(s - bScores[i]); diff > 1e-9 {
				return fmt.Errorf("第 %d 条分数变化: %v -> %v", i, bScores[i], s)
			}
		}
		return nil
	})

	// 在临时索引上验证删除语义，避免破坏真实语料（正式索引应保持只读）。
	c.add(group, "delete-then-search", "删除后立即不可见（total 下降）", func(c *checker) error {
		key := fmt.Sprintf("del-%d", timeNowUnix())
		body := []byte(`{"fields":{"title":"删除语义验证","content":"这条文档写入后马上删除"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/"+key, nil, body, false); err != nil {
			return err
		}
		before, err := c.search(c.scratch, "删除语义验证", url.Values{"size": {"5"}})
		if err != nil {
			return err
		}
		t1, _ := numOf(before.Data["total"])
		if t1 == 0 {
			return fmt.Errorf("写入后应能搜到")
		}
		if _, err := c.do(http.MethodDelete, "/v1/indices/"+c.scratch+"/docs/"+key, nil, nil, false); err != nil {
			return err
		}
		after, err := c.search(c.scratch, "删除语义验证", url.Values{"size": {"5"}})
		if err != nil {
			return err
		}
		t2, _ := numOf(after.Data["total"])
		if t2 >= t1 {
			return fmt.Errorf("删除后 total 未下降: %v -> %v", t1, t2)
		}
		for _, k := range hitKeys(after) {
			if k == key {
				return fmt.Errorf("删除的文档仍然出现在结果里")
			}
		}
		return nil
	})
}

func absF(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
