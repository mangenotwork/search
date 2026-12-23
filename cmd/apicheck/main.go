// Command apicheck 逐条执行 searchd 的 HTTP 接口用例，并把期望值/实际值打印成表。
//
// 用法：
//
//	go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles
//	go run ./cmd/apicheck -base http://127.0.0.1:18888 -token secret
//
// 说明：
//   - 语料相关用例跑在 -index 指定的索引上（默认 it-articles，由 cmd/importer 导入的知识文章）；
//   - 增删改相关用例跑在独立的临时索引 -scratch 上（默认 apicheck-scratch），跑完会删除，
//     不会污染正式索引；
//   - 退出码：0 = 全部通过；1 = 有失败（失败明细会打印出来）。
package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"time"
)

// ---------- 基础框架 ----------

type checker struct {
	base    string
	token   string
	index   string // 语料索引
	scratch string // 临时索引
	client  *http.Client

	cases  []testCase
	passed int
	failed []string
}

type testCase struct {
	group string
	name  string
	desc  string
	run   func(c *checker) error
}

func (c *checker) add(group, name, desc string, run func(*checker) error) {
	c.cases = append(c.cases, testCase{group: group, name: name, desc: desc, run: run})
}

// resp 是简化的响应。
type resp struct {
	Status    int
	Code      int
	Msg       string
	Data      map[string]any
	Raw       []byte
	Took      float64
	RequestID string
	Headers   http.Header
}

func (c *checker) do(method, path string, query url.Values, body []byte, gzipBody bool) (*resp, error) {
	u := c.base + path
	if len(query) > 0 {
		u += "?" + query.Encode()
	}
	var rdr io.Reader
	if body != nil {
		rdr = bytes.NewReader(body)
	}
	req, err := http.NewRequest(method, u, rdr)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if gzipBody {
		req.Header.Set("Content-Encoding", "gzip")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	raw, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = raw.Body.Close() }()
	data, err := io.ReadAll(raw.Body)
	if err != nil {
		return nil, err
	}
	out := &resp{Status: raw.StatusCode, Raw: data, Headers: raw.Header}
	var env struct {
		Code      int            `json:"code"`
		Msg       string         `json:"msg"`
		RequestID string         `json:"request_id"`
		Data      map[string]any `json:"data"`
	}
	_ = json.Unmarshal(data, &env)
	out.Code = env.Code
	out.Msg = env.Msg
	out.RequestID = env.RequestID
	out.Data = env.Data
	if v, ok := env.Data["took_ms"].(float64); ok {
		out.Took = v
	}
	return out, nil
}

// ---------- 断言小工具 ----------

func (c *checker) expectStatus(r *resp, want int) error {
	if r.Status != want {
		return fmt.Errorf("HTTP 状态期望 %d，实际 %d（msg=%q body=%.200s）", want, r.Status, r.Msg, r.Raw)
	}
	if want == http.StatusOK && r.Code != 0 {
		return fmt.Errorf("成功响应 code 应为 0，实际 %d（msg=%q）", r.Code, r.Msg)
	}
	return nil
}

func (c *checker) expectCode(r *resp, want int) error {
	if r.Code != want {
		return fmt.Errorf("业务 code 期望 %d，实际 %d（msg=%q）", want, r.Code, r.Msg)
	}
	return nil
}

func numOf(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func (c *checker) expectNum(r *resp, path string, want float64) error {
	v, ok := getPath(r.Data, path)
	if !ok {
		return fmt.Errorf("响应缺少字段 data.%s（keys=%v）", path, mapKeys(r.Data))
	}
	got, ok := numOf(v)
	if !ok {
		return fmt.Errorf("data.%s 不是数字：%T", path, v)
	}
	if got != want {
		return fmt.Errorf("data.%s 期望 %v，实际 %v", path, want, got)
	}
	return nil
}

func (c *checker) expectStr(r *resp, path, want string) error {
	v, ok := getPath(r.Data, path)
	if !ok {
		return fmt.Errorf("响应缺少字段 data.%s", path)
	}
	got, _ := v.(string)
	if got != want {
		return fmt.Errorf("data.%s 期望 %q，实际 %q", path, want, got)
	}
	return nil
}

func getPath(data map[string]any, path string) (any, bool) {
	if data == nil {
		return nil, false
	}
	var cur any = data
	for _, seg := range strings.Split(path, ".") {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil, false
		}
		v, ok := m[seg]
		if !ok {
			return nil, false
		}
		cur = v
	}
	return cur, true
}

func mapKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func hitsOf(r *resp) []map[string]any {
	v, ok := r.Data["hits"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(v))
	for _, e := range v {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func hitKeys(r *resp) []string {
	hits := hitsOf(r)
	out := make([]string, 0, len(hits))
	for _, h := range hits {
		key, _ := h["key"].(string)
		out = append(out, key)
	}
	return out
}

func itemsOf(r *resp) []map[string]any {
	v, ok := r.Data["items"].([]any)
	if !ok {
		return nil
	}
	out := make([]map[string]any, 0, len(v))
	for _, e := range v {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func (c *checker) search(index, q string, extra url.Values) (*resp, error) {
	vals := url.Values{}
	vals.Set("q", q)
	for k, vs := range extra {
		for _, v := range vs {
			vals.Set(k, v)
		}
	}
	return c.do(http.MethodGet, "/v1/indices/"+index+"/search", vals, nil, false)
}

// ---------- main ----------

func main() {
	base := flag.String("base", "http://127.0.0.1:18888", "服务地址")
	index := flag.String("index", "it-articles", "语料索引名")
	scratch := flag.String("scratch", "apicheck-scratch", "临时索引名（会被创建与删除）")
	token := flag.String("token", "", "鉴权 token")
	only := flag.String("only", "", "只跑包含该子串的用例")
	flag.Parse()

	c := &checker{
		base: *base, token: *token, index: *index, scratch: *scratch,
		client: &http.Client{Timeout: 60 * time.Second},
	}

	registerHealthAndOps(c)
	registerIndexAdmin(c)
	registerDocs(c)
	registerBulk(c)
	registerSearchSyntax(c)
	registerSearchParams(c)
	registerSearchRanking(c)
	registerTermPositions(c)
	registerSuggest(c)
	registerMultiValue(c)
	registerErrors(c)
	registerConsistency(c)
	registerFacets(c)

	if *only != "" {
		filtered := c.cases[:0]
		for _, tc := range c.cases {
			if strings.Contains(tc.group+"/"+tc.name, *only) {
				filtered = append(filtered, tc)
			}
		}
		c.cases = filtered
	}

	fmt.Printf("目标: %s  语料索引: %s  临时索引: %s\n", *base, *index, *scratch)
	fmt.Printf("用例数: %d\n\n", len(c.cases))

	lastGroup := ""
	for _, tc := range c.cases {
		if tc.group != lastGroup {
			fmt.Printf("\n== %s ==\n", tc.group)
			lastGroup = tc.group
		}
		err := func() (err error) {
			defer func() {
				if p := recover(); p != nil {
					err = fmt.Errorf("用例 panic: %v", p)
				}
			}()
			return tc.run(c)
		}()
		if err != nil {
			c.failed = append(c.failed, tc.group+"/"+tc.name)
			fmt.Printf("  FAIL  %-34s %s\n        期望/实际: %v\n", tc.name, tc.desc, err)
			continue
		}
		c.passed++
		fmt.Printf("  ok    %-34s %s\n", tc.name, tc.desc)
	}

	fmt.Printf("\n结果: 通过 %d / 失败 %d / 共 %d\n", c.passed, len(c.failed), len(c.cases))
	if len(c.failed) > 0 {
		fmt.Println("失败用例:")
		for _, f := range c.failed {
			fmt.Println("  -", f)
		}
		os.Exit(1)
	}
}

// gzipBytes 把 NDJSON 压成 gzip，用于验证 Content-Encoding: gzip。
func gzipBytes(data []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(data)
	_ = zw.Close()
	return buf.Bytes()
}
