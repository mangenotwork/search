package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// ---------- A. 健康与运维 ----------

func registerHealthAndOps(c *checker) {
	group := "A. 健康检查与运维"

	c.add(group, "healthz", "GET /healthz 返回 ok 与索引列表（裸响应，无信封）", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/healthz", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		var raw map[string]any
		_ = json.Unmarshal(r.Raw, &raw)
		if s, _ := raw["status"].(string); s != "ok" {
			return fmt.Errorf("status 期望 ok，实际 %q", s)
		}
		if _, ok := raw["disk_writable"]; !ok {
			return fmt.Errorf("缺少 disk_writable 字段")
		}
		if _, ok := raw["indices"]; !ok {
			return fmt.Errorf("缺少 indices 字段")
		}
		return nil
	})

	c.add(group, "root", "GET / 返回服务信息", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/", nil, nil, false)
		if err != nil {
			return err
		}
		return c.expectStatus(r, http.StatusOK)
	})

	c.add(group, "index-list", "GET /v1/indices 列出全部索引", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		list, ok := r.Data["indices"].([]any)
		if !ok {
			return fmt.Errorf("data.indices 不是数组")
		}
		found := false
		for _, e := range list {
			if m, ok := e.(map[string]any); ok {
				if n, _ := m["name"].(string); n == c.index {
					found = true
				}
			}
		}
		if !found {
			return fmt.Errorf("索引列表里没有 %s（共 %d 个）", c.index, len(list))
		}
		return nil
	})

	c.add(group, "stats", "GET /stats 返回 docs/segments/memory", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index+"/stats", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if _, ok := getPath(r.Data, "stats.docs"); !ok {
			return fmt.Errorf("缺少 stats.docs")
		}
		for _, f := range []string{"heap_alloc_mb", "heap_sys_mb", "num_gc", "goroutines"} {
			if _, ok := getPath(r.Data, "memory."+f); !ok {
				return fmt.Errorf("缺少 memory.%s", f)
			}
		}
		return nil
	})

	c.add(group, "index-get", "GET /v1/indices/{name} 返回 schema + stats", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.index, nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if _, ok := getPath(r.Data, "schema.fields"); !ok {
			return fmt.Errorf("缺少 schema.fields")
		}
		if _, ok := getPath(r.Data, "schema.default_fields"); !ok {
			return fmt.Errorf("缺少 schema.default_fields")
		}
		return nil
	})

	c.add(group, "request-id", "业务接口响应带 request_id（healthz 除外）", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices", nil, nil, false)
		if err != nil {
			return err
		}
		if r.RequestID == "" {
			return fmt.Errorf("缺少 request_id: %.120s", r.Raw)
		}
		return nil
	})
}

// ---------- B. 索引管理 ----------

func registerIndexAdmin(c *checker) {
	group := "B. 索引管理"

	// 清场：删除可能残留的临时索引。
	c.add(group, "scratch-cleanup", "清理临时索引（不存在应 404）", func(c *checker) error {
		r, err := c.do(http.MethodDelete, "/v1/indices/"+c.scratch, nil, nil, false)
		if err != nil {
			return err
		}
		if r.Status != http.StatusOK && r.Status != http.StatusNotFound {
			return fmt.Errorf("删除临时索引返回 %d", r.Status)
		}
		return nil
	})

	c.add(group, "create-dynamic", "创建动态字段索引（含多值与 keyword 字段）", func(c *checker) error {
		body := []byte(`{
  "dynamic": true,
  "default_fields": ["title","content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false},
    "view":     {"indexed":false,"stored":true}
  }
}`)
		r, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch, nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		return c.expectStr(r, "name", c.scratch)
	})

	c.add(group, "create-duplicate", "重复创建同名索引应报错（已存在）", func(c *checker) error {
		body := []byte(`{"fields":{"title":{"indexed":true,"stored":true}}}`)
		r, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch, nil, body, false)
		if err != nil {
			return err
		}
		if r.Status == http.StatusOK {
			return fmt.Errorf("重复创建应失败，实际成功")
		}
		return nil
	})

	c.add(group, "create-bad-json", "创建索引时 body 非法 JSON → 400", func(c *checker) error {
		r, err := c.do(http.MethodPut, "/v1/indices/apicheck-bad", nil, []byte(`{"fields":`), false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})

	c.add(group, "create-empty-name", "字段名为空 → 400", func(c *checker) error {
		r, err := c.do(http.MethodPut, "/v1/indices/apicheck-bad", nil, []byte(`{"fields":{"":{"indexed":true}}}`), false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusBadRequest); err != nil {
			return err
		}
		return c.expectCode(r, 400)
	})

	c.add(group, "schema-fields", "schema 回读字段属性（weight/analyzer/multi_value）", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch, nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		fields, _ := getPath(r.Data, "schema.fields")
		arr, ok := fields.([]any)
		if !ok || len(arr) == 0 {
			return fmt.Errorf("schema.fields 为空")
		}
		var sawTags bool
		for _, e := range arr {
			m, ok := e.(map[string]any)
			if !ok {
				continue
			}
			name, _ := m["name"].(string)
			switch name {
			case "tags":
				sawTags = true
				if mv, _ := m["multi_value"].(bool); !mv {
					return fmt.Errorf("tags 的 multi_value 期望 true，实际 %v", m["multi_value"])
				}
			case "title":
				if w, ok := numOf(m["weight"]); !ok || w != 3 {
					return fmt.Errorf("title 的 weight 期望 3，实际 %v", m["weight"])
				}
				if an, _ := m["analyzer"].(string); an != "zh" {
					return fmt.Errorf("title 的 analyzer 期望 zh，实际 %v", m["analyzer"])
				}
			case "author":
				if an, _ := m["analyzer"].(string); an != "keyword" {
					return fmt.Errorf("author 的 analyzer 期望 keyword，实际 %v", m["analyzer"])
				}
			case "subtitle":
				if mv, _ := m["multi_value"].(bool); mv {
					return fmt.Errorf("subtitle 的 multi_value 期望 false")
				}
			case "view":
				if idx, _ := m["indexed"].(bool); idx {
					return fmt.Errorf("view 的 indexed 期望 false，实际 true")
				}
			}
		}
		if !sawTags {
			return fmt.Errorf("schema 里没有 tags 字段")
		}
		return nil
	})

	c.add(group, "dynamic-register", "动态字段：写入未声明的新字段自动注册", func(c *checker) error {
		body := []byte(`{"fields":{"title":"动态字段测试","extra_field":"这是新增的可检索字段内容"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/dyn1", nil, body, false); err != nil {
			return err
		}
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch, nil, nil, false)
		if err != nil {
			return err
		}
		fields, _ := getPath(r.Data, "schema.fields")
		raw, _ := json.Marshal(fields)
		if !strings.Contains(string(raw), "extra_field") {
			return fmt.Errorf("schema 未注册动态字段 extra_field")
		}
		// 并且可被检索
		sr, err := c.search(c.scratch, "新增的可检索字段", nil)
		if err != nil {
			return err
		}
		if err := c.expectStatus(sr, http.StatusOK); err != nil {
			return err
		}
		if hits := hitsOf(sr); len(hits) == 0 {
			return fmt.Errorf("动态字段内容搜不到")
		}
		return nil
	})

	c.add(group, "delete-index", "删除索引后 GET 返回 404", func(c *checker) error {
		// 用一个独立索引，避免破坏 scratch
		if _, err := c.do(http.MethodPut, "/v1/indices/apicheck-tmp-del", nil, []byte(`{"fields":{"t":{"indexed":true,"stored":true}}}`), false); err != nil {
			return err
		}
		r, err := c.do(http.MethodDelete, "/v1/indices/apicheck-tmp-del", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		g, err := c.do(http.MethodGet, "/v1/indices/apicheck-tmp-del", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(g, http.StatusNotFound); err != nil {
			return err
		}
		return c.expectCode(g, 404)
	})

	c.add(group, "rebuild", "POST /rebuild 重建后统计与命中数不变", func(c *checker) error {
		before, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/stats", nil, nil, false)
		if err != nil {
			return err
		}
		b1, _ := getPath(before.Data, "stats.docs")
		n1, _ := numOf(b1)

		r, err := c.do(http.MethodPost, "/v1/indices/"+c.scratch+"/rebuild", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if rb, _ := r.Data["rebuilt"].(bool); !rb {
			return fmt.Errorf("rebuilt 期望 true，实际 %v", r.Data["rebuilt"])
		}

		after, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/stats", nil, nil, false)
		if err != nil {
			return err
		}
		b2, _ := getPath(after.Data, "stats.docs")
		n2, _ := numOf(b2)
		if n1 != n2 {
			return fmt.Errorf("重建前后 docs 变化: %v -> %v", n1, n2)
		}
		// 重建后内存表应为空（文档全部进段）
		mem, _ := getPath(after.Data, "stats.mem_docs")
		md, _ := numOf(mem)
		if md != 0 {
			return fmt.Errorf("重建后 mem_docs 期望 0，实际 %v", md)
		}
		return nil
	})
}

// ---------- C. 文档 CRUD ----------

func registerDocs(c *checker) {
	group := "C. 文档增删改查"

	c.add(group, "put-doc", "PUT 写入文档（含 url/order_int/timestamp/多字段）", func(c *checker) error {
		body := []byte(`{
  "url": "https://example.com/doc/1",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "泛型的类型参数与约束是 Go 1.18 引入的核心能力",
    "author": "mangenotwork",
    "tags": ["Go", "泛型"]
  }
}`)
		r, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/d1", nil, body, false)
		if err != nil {
			return err
		}
		return c.expectStatus(r, http.StatusOK)
	})

	c.add(group, "get-doc", "GET 读回 stored 字段（多值返回数组）", func(c *checker) error {
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/d1", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectStr(r, "key", "d1"); err != nil {
			return err
		}
		if err := c.expectStr(r, "url", "https://example.com/doc/1"); err != nil {
			return err
		}
		if _, ok := getPath(r.Data, "fields.tags"); !ok {
			return fmt.Errorf("缺少 fields.tags")
		}
		// indexed:false 的 view 字段不在种子里，跳过
		return nil
	})

	c.add(group, "get-doc-include", "GET 支持 include_fields 只返回指定字段", func(c *checker) error {
		vals := url.Values{}
		vals.Set("include_fields", "title")
		r, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/d1", vals, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		fields, _ := r.Data["fields"].(map[string]any)
		if len(fields) != 1 {
			return fmt.Errorf("include_fields=title 应只返回 1 个字段，实际 %d 个: %v", len(fields), mapKeys(fields))
		}
		if _, ok := fields["title"]; !ok {
			return fmt.Errorf("返回字段里没有 title: %v", mapKeys(fields))
		}
		return nil
	})

	c.add(group, "overwrite-doc", "同 key 覆盖写入：旧词失效、新词可搜", func(c *checker) error {
		body := []byte(`{"fields":{"title":"Redis 客户端封装实战","content":"连接池与命令封装"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/d2", nil, body, false); err != nil {
			return err
		}
		oldQ, err := c.search(c.scratch, "Redis", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(oldQ); len(hits) == 0 {
			return fmt.Errorf("覆盖后新词应可搜到")
		}

		body2 := []byte(`{"fields":{"title":"MySQL 索引优化","content":"B+ 树与联合索引"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/d2", nil, body2, false); err != nil {
			return err
		}
		newQ, err := c.search(c.scratch, "MySQL", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(newQ); len(hits) != 1 {
			return fmt.Errorf("覆盖后新词命中数期望 1，实际 %d", len(hits))
		}
		goneQ, err := c.search(c.scratch, "Redis", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(goneQ); len(hits) != 0 {
			return fmt.Errorf("覆盖后旧词应搜不到，实际命中 %d", len(hits))
		}
		return nil
	})

	c.add(group, "delete-doc", "DELETE 文档：立刻搜不到、GET 404", func(c *checker) error {
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/d3", nil, []byte(`{"fields":{"title":"待删除的文档","content":"这个文档会被删除"}}`), false); err != nil {
			return err
		}
		r, err := c.do(http.MethodDelete, "/v1/indices/"+c.scratch+"/docs/d3", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		g, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/d3", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(g, http.StatusNotFound); err != nil {
			return err
		}
		s, err := c.search(c.scratch, "待删除的文档", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(s); len(hits) != 0 {
			return fmt.Errorf("删除后仍能搜到 %d 条", len(hits))
		}
		return nil
	})

	c.add(group, "read-your-writes", "写入后立即可见（不落段也能搜到）", func(c *checker) error {
		key := fmt.Sprintf("ryw-%d", timeNowUnix())
		body := []byte(`{"fields":{"title":"立即可见性验证","content":"这条文档写入后应当立刻可以被检索到"}}`)
		if _, err := c.do(http.MethodPut, "/v1/indices/"+c.scratch+"/docs/"+key, nil, body, false); err != nil {
			return err
		}
		s, err := c.search(c.scratch, "立即可见性验证", nil)
		if err != nil {
			return err
		}
		if hits := hitKeys(s); len(hits) == 0 || hits[0] != key {
			return fmt.Errorf("期望首条命中 %s，实际 %v", key, hits)
		}
		return nil
	})
}

// ---------- D. 批量写入 ----------

func registerBulk(c *checker) {
	group := "D. 批量写入（bulk）"

	c.add(group, "bulk-ndjson", "NDJSON 批量写入（含 delete 行）", func(c *checker) error {
		body := []byte(`{"key":"b1","url":"https://example.com/b1","fields":{"title":"批量写入一","content":"batch 一 内容 关于 Kafka 消息队列"}}
{"key":"b2","url":"https://example.com/b2","fields":{"title":"批量写入二","content":"batch 二 内容 关于 RabbitMQ 消息队列"}}
{"delete":{"key":"b1"}}
`)
		r, err := c.do(http.MethodPost, "/v1/indices/"+c.scratch+"/docs/bulk", nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		if err := c.expectNum(r, "received", 3); err != nil {
			return err
		}
		// b2 应可搜到，b1 已删除
		s, err := c.search(c.scratch, "RabbitMQ", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(s); len(hits) != 1 {
			return fmt.Errorf("b2 命中数期望 1，实际 %d", len(hits))
		}
		g, err := c.do(http.MethodGet, "/v1/indices/"+c.scratch+"/docs/b1", nil, nil, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(g, http.StatusNotFound); err != nil {
			return err
		}
		return nil
	})

	c.add(group, "bulk-gzip", "bulk 支持 Content-Encoding: gzip", func(c *checker) error {
		plain := []byte(`{"key":"g1","fields":{"title":"gzip 批量写入","content":"支持压缩传输的批量接口"}}` + "\n")
		r, err := c.do(http.MethodPost, "/v1/indices/"+c.scratch+"/docs/bulk", nil, gzipBytes(plain), true)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		return c.expectNum(r, "received", 1)
	})

	c.add(group, "bulk-bad-line", "bulk 中非法行计入 failed，不影响其它行", func(c *checker) error {
		body := []byte(`{"key":"ok1","fields":{"title":"合法行"}}
{ this is not json
{"key":"ok2","fields":{"title":"另一个合法行"}}
`)
		r, err := c.do(http.MethodPost, "/v1/indices/"+c.scratch+"/docs/bulk", nil, body, false)
		if err != nil {
			return err
		}
		if err := c.expectStatus(r, http.StatusOK); err != nil {
			return err
		}
		failed, _ := numOf(r.Data["failed"])
		if failed != 1 {
			return fmt.Errorf("failed 期望 1，实际 %v", r.Data["failed"])
		}
		received, _ := numOf(r.Data["received"])
		if received != 3 {
			return fmt.Errorf("received 期望 3，实际 %v", r.Data["received"])
		}
		// 合法行仍然写入
		s, err := c.search(c.scratch, "合法行", nil)
		if err != nil {
			return err
		}
		if hits := hitsOf(s); len(hits) < 1 {
			return fmt.Errorf("合法行未写入")
		}
		return nil
	})
}
