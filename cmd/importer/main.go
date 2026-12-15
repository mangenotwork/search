// Command importer 把一门目录下的 Markdown/纯文本文章批量导入 searchd。
//
// 用法：
//
//	go run ./cmd/importer -dir "D:\知识文章\知识文章" -base http://127.0.0.1:18888 -index it-articles
//
// 每篇文章映射为一个文档：
//
//	key       相对路径（如 001-Go泛型编程实战v2.md）
//	url       file:// 形式的原始路径
//	title     正文首个标题（md 取 "# "，txt 取首个非空行）
//	content   标题之后的正文
//	topic     主题名（去掉编号与版本后缀）
//	version   original / v2 / v2-精简版
//	file_type md / txt
//	author    文中源码/作者行（缺省为空，不写入）
//
// 工具会先创建索引（已存在则复用），再按 -batch 分批 POST bulk。
package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

type docBody struct {
	Key       string              `json:"key"`
	URL       string              `json:"url,omitempty"`
	OrderInt  float64             `json:"order_int,omitempty"`
	Timestamp int64               `json:"timestamp,omitempty"`
	Fields    map[string][]string `json:"fields"`
}

func main() {
	dir := flag.String("dir", "", "文章根目录")
	base := flag.String("base", "http://127.0.0.1:18888", "服务地址")
	index := flag.String("index", "it-articles", "索引名")
	batch := flag.Int("batch", 50, "每批写入文档数")
	recreate := flag.Bool("recreate", false, "先删除同名索引")
	token := flag.String("token", "", "鉴权 token（服务端开启时必填）")
	dryRun := flag.Bool("dry", false, "只统计不写入")
	flag.Parse()

	if *dir == "" {
		fmt.Fprintln(os.Stderr, "缺少 -dir")
		os.Exit(2)
	}

	docs, err := collect(*dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, "扫描失败:", err)
		os.Exit(1)
	}
	fmt.Printf("扫描完成: %d 篇文章\n", len(docs))
	if *dryRun {
		for _, name := range []string{"topics", "versions", "types"} {
			fmt.Printf("  %s: %s\n", name, summary(docs, name))
		}
		return
	}

	client := &http.Client{Timeout: 120 * time.Second}
	req0 := func(method, path string, body []byte) (*http.Response, error) {
		var r io.Reader
		if body != nil {
			r = bytes.NewReader(body)
		}
		req, err := http.NewRequest(method, *base+path, r)
		if err != nil {
			return nil, err
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if *token != "" {
			req.Header.Set("Authorization", "Bearer "+*token)
		}
		return client.Do(req)
	}

	if *recreate {
		resp, err := req0(http.MethodDelete, "/v1/indices/"+*index, nil)
		if err == nil {
			_ = resp.Body.Close()
			fmt.Println("已删除旧索引:", *index)
		}
	}

	schema := map[string]any{
		"dynamic":        true,
		"default_fields": []string{"title", "content"},
		"fields": map[string]any{
			"title":     map[string]any{"indexed": true, "stored": true, "positions": true, "weight": 3.0, "analyzer": "zh"},
			"content":   map[string]any{"indexed": true, "stored": true, "positions": true, "weight": 1.0, "analyzer": "zh"},
			"topic":     map[string]any{"indexed": true, "stored": true, "weight": 2.0, "analyzer": "keyword"},
			"version":   map[string]any{"indexed": true, "stored": true, "weight": 1.0, "analyzer": "keyword"},
			"file_type": map[string]any{"indexed": true, "stored": true, "weight": 0.5, "analyzer": "keyword"},
			"path":      map[string]any{"indexed": false, "stored": true},
		},
	}
	body, _ := json.Marshal(schema)
	resp, err := req0(http.MethodPut, "/v1/indices/"+*index, body)
	if err != nil {
		fmt.Fprintln(os.Stderr, "创建索引失败:", err)
		os.Exit(1)
	}
	respBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		fmt.Fprintf(os.Stderr, "创建索引返回 %d: %s\n", resp.StatusCode, respBody)
		os.Exit(1)
	}
	fmt.Printf("索引就绪: %s\n", *index)

	total, failed := 0, 0
	for start := 0; start < len(docs); start += *batch {
		end := start + *batch
		if end > len(docs) {
			end = len(docs)
		}
		var buf bytes.Buffer
		for _, d := range docs[start:end] {
			line, err := json.Marshal(d)
			if err != nil {
				failed++
				continue
			}
			buf.Write(line)
			buf.WriteByte('\n')
		}
		resp, err := req0(http.MethodPost, "/v1/indices/"+*index+"/docs/bulk", buf.Bytes())
		if err != nil {
			fmt.Fprintf(os.Stderr, "批次 %d-%d 失败: %v\n", start, end, err)
			failed += end - start
			continue
		}
		var res struct {
			Data struct {
				Received int `json:"received"`
				Indexed  int `json:"indexed"`
				Updated  int `json:"updated"`
				Failed   int `json:"failed"`
			} `json:"data"`
		}
		raw, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err := json.Unmarshal(raw, &res); err != nil {
			fmt.Fprintf(os.Stderr, "批次 %d-%d 响应解析失败: %d %s\n", start, end, resp.StatusCode, raw)
			failed += end - start
			continue
		}
		total += res.Data.Indexed + res.Data.Updated
		failed += res.Data.Failed
		if res.Data.Failed > 0 {
			fmt.Fprintf(os.Stderr, "批次 %d-%d 有 %d 条失败\n", start, end, res.Data.Failed)
		}
	}

	// 落段，让所有文档进入段（便于后续统计与压测）。
	resp, err = req0(http.MethodPost, "/v1/indices/"+*index+"/rebuild", nil)
	if err == nil {
		_ = resp.Body.Close()
	}
	fmt.Printf("导入完成: 成功 %d / 失败 %d / 总计 %d\n", total, failed, len(docs))
}

// collect 遍历目录，读取全部 .md/.txt 文章。
func collect(root string) ([]docBody, error) {
	var files []string
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".md", ".txt":
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)

	docs := make([]docBody, 0, len(files))
	for _, path := range files {
		raw, err := os.ReadFile(path)
		if err != nil {
			fmt.Fprintf(os.Stderr, "读取失败 %s: %v\n", path, err)
			continue
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = filepath.Base(path)
		}
		rel = filepath.ToSlash(rel)
		info, _ := os.Stat(path)

		title, content := splitTitle(string(raw))
		if title == "" {
			title = strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		}
		if !utf8.ValidString(content) {
			content = strings.ToValidUTF8(content, "")
		}
		if strings.TrimSpace(content) == "" {
			content = title
		}
		base := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
		topic := topicOf(base)
		version := versionOf(base)
		var ts int64
		if info != nil {
			ts = info.ModTime().Unix()
		}
		docs = append(docs, docBody{
			Key:       rel,
			URL:       "file:///" + filepath.ToSlash(path),
			Timestamp: ts,
			Fields: map[string][]string{
				"title":     {title},
				"content":   {content},
				"topic":     {topic},
				"version":   {version},
				"file_type": {strings.TrimPrefix(strings.ToLower(filepath.Ext(path)), ".")},
				"path":      {rel},
			},
		})
	}
	return docs, nil
}

// splitTitle 取标题与正文：md 用首个 "# " 行，txt 用首个非空行。
func splitTitle(text string) (title, content string) {
	text = strings.TrimPrefix(text, "\ufeff")
	sc := bufio.NewScanner(strings.NewReader(text))
	sc.Buffer(make([]byte, 1024*1024), 4*1024*1024)
	var rest strings.Builder
	found := false
	for sc.Scan() {
		line := sc.Text()
		if !found {
			trimmed := strings.TrimSpace(line)
			if trimmed == "" {
				continue
			}
			if strings.HasPrefix(trimmed, "# ") {
				title = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
				found = true
				continue
			}
			// 纯文本：首行即标题
			title = trimmed
			found = true
			continue
		}
		rest.WriteString(line)
		rest.WriteByte('\n')
	}
	return title, rest.String()
}

// topicOf 去掉编号前缀与版本后缀，得到主题名。
func topicOf(baseName string) string {
	s := baseName
	if i := strings.IndexByte(s, '-'); i == 3 && i+1 < len(s) {
		prefix := s[:3]
		if prefix >= "000" && prefix <= "999" {
			s = s[i+1:]
		}
	}
	s = strings.TrimSuffix(s, "v2-精简版")
	s = strings.TrimSuffix(s, "-精简版")
	s = strings.TrimSuffix(s, "v2")
	return s
}

// versionOf 判定版本：original / v2 / v2-精简版。
func versionOf(baseName string) string {
	switch {
	case strings.HasSuffix(baseName, "v2-精简版"):
		return "v2-精简版"
	case strings.HasSuffix(baseName, "v2"):
		return "v2"
	default:
		return "original"
	}
}

func summary(docs []docBody, kind string) string {
	counter := map[string]int{}
	for _, d := range docs {
		var v string
		switch kind {
		case "topics":
			v = strings.Join(d.Fields["topic"], "")
		case "versions":
			v = strings.Join(d.Fields["version"], "")
		case "types":
			v = strings.Join(d.Fields["file_type"], "")
		}
		counter[v]++
	}
	keys := make([]string, 0, len(counter))
	for k := range counter {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, 4)
	for i, k := range keys {
		if i >= 4 {
			parts = append(parts, fmt.Sprintf("… 共 %d 种", len(keys)))
			break
		}
		parts = append(parts, fmt.Sprintf("%s=%d", k, counter[k]))
	}
	return strings.Join(parts, " ")
}
