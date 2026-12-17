package httpsvc

import (
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/mangenotwork/search/internal/config"
)

// TestAdminPageServed 管理台静态页可直接访问（免鉴权），并包含关键区块。
func TestAdminPageServed(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	r, err := http.Get(ts.URL + "/admin")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Body.Close() }()
	if r.StatusCode != http.StatusOK {
		t.Fatalf("期望 200，实际 %d", r.StatusCode)
	}
	if ct := r.Header.Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("Content-Type 期望 text/html，实际 %q", ct)
	}
	body, err := ioReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"searchd 管理台",         // 标题
		"/admin/api/overview", // 概览接口
		"资源占用",                // 内存/磁盘区块
		"搜索调试",                // 搜索调试
		"文档查看",                // 文档
		"位置（B 端点）",            // B 端点
		"联想",                  // 联想
	} {
		if !strings.Contains(body, want) {
			returnErr(t, want, body)
		}
	}
	// 页面不应内联任何数据（避免把索引内容泄给未授权访问者）
	if strings.Contains(body, "it-articles") {
		t.Fatalf("静态页不应包含索引数据")
	}
}

// TestAdminOverviewShape 概览接口返回资源/运行时/磁盘/索引字段。
func TestAdminOverviewShape(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	status, body := doReq(t, http.MethodGet, ts.URL+"/admin/api/overview", nil)
	if status != http.StatusOK {
		t.Fatalf("期望 200，实际 %d (%v)", status, body)
	}
	data, _ := body["data"].(map[string]any)
	if data == nil {
		t.Fatalf("缺少 data: %v", body)
	}
	for _, k := range []string{"version", "uptime_ms", "runtime", "memory", "disk", "indices", "auth"} {
		if _, ok := data[k]; !ok {
			t.Fatalf("缺少字段 %s", k)
		}
	}
	rt, _ := data["runtime"].(map[string]any)
	for _, k := range []string{"num_cpu", "gomaxprocs", "goroutines", "go_version", "num_gc"} {
		if _, ok := rt[k]; !ok {
			t.Fatalf("runtime 缺少字段 %s", k)
		}
	}
	mem, _ := data["memory"].(map[string]any)
	if _, ok := mem["heap_alloc_mb"]; !ok {
		t.Fatalf("memory 缺少 heap_alloc_mb")
	}
	disk, _ := data["disk"].(map[string]any)
	if _, ok := disk["total_bytes"]; !ok {
		t.Fatalf("disk 缺少 total_bytes")
	}
	if _, ok := disk["data_path"]; !ok {
		t.Fatalf("disk 缺少 data_path")
	}
	// 测试里至少创建过一个索引，磁盘统计应能列出它
	idx, _ := disk["indices"].([]any)
	if len(idx) == 0 {
		t.Fatalf("disk.indices 为空")
	}
	first, _ := idx[0].(map[string]any)
	for _, k := range []string{"name", "total_bytes", "segments"} {
		if _, ok := first[k]; !ok {
			t.Fatalf("disk.indices[0] 缺少 %s", k)
		}
	}
}

// TestAdminPageOpenButAPIRefuses 开启鉴权后：静态页可访问，概览接口必须带 token。
func TestAdminPageOpenButAPIRefuses(t *testing.T) {
	ts := newAuthTestServer(t, func(c *config.Config) {
		c.Server.Token = "s3cret"
	})
	if status, _ := doReq(t, http.MethodGet, ts.URL+"/admin", nil); status != http.StatusOK {
		t.Fatalf("管理页应免鉴权，实际 %d", status)
	}
	if status, _ := doReq(t, http.MethodGet, ts.URL+"/admin/api/overview", nil); status != http.StatusUnauthorized {
		t.Fatalf("无 token 访问概览应 401，实际 %d", status)
	}
	status, body := doReq(t, http.MethodGet, ts.URL+"/admin/api/overview", map[string]string{
		"Authorization": "Bearer s3cret",
	})
	if status != http.StatusOK {
		t.Fatalf("带 token 应 200，实际 %d (%v)", status, body)
	}
	if auth, _ := body["data"].(map[string]any)["auth"].(bool); !auth {
		t.Fatalf("auth 字段应为 true")
	}
}

// TestAdminOverviewReportsDiskGrowth 写入文档后磁盘占用应增长。
func TestAdminOverviewReportsDiskGrowth(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	sumBytes := func() float64 {
		status, body := doReq(t, http.MethodGet, ts.URL+"/admin/api/overview", nil)
		if status != http.StatusOK {
			t.Fatalf("overview 失败: %d", status)
		}
		disk, _ := body["data"].(map[string]any)["disk"].(map[string]any)
		v, _ := disk["total_bytes"].(float64)
		return v
	}
	before := sumBytes()

	docBody := `{"fields":{"title":"磁盘增长测试文档","content":"用于验证磁盘统计随写入增长"}}`
	if status, body := doReqBody(t, http.MethodPut, ts.URL+"/v1/indices/news/docs/disk-1", docBody); status != http.StatusOK {
		t.Fatalf("写入失败: %d (%v)", status, body)
	}
	// 落段后才会体现在磁盘上
	if status, _ := doReq(t, http.MethodPost, ts.URL+"/v1/indices/news/rebuild", nil); status != http.StatusOK {
		t.Fatalf("rebuild 失败")
	}
	after := sumBytes()
	if after <= before {
		t.Fatalf("写入并落段后磁盘占用应增长: %v -> %v", before, after)
	}
}

// TestAdminOverviewCountsSegments 段信息应反映实际段数与文档数。
func TestAdminOverviewCountsSegments(t *testing.T) {
	ts := newAuthTestServer(t, nil)
	if status, _ := doReq(t, http.MethodPost, ts.URL+"/v1/indices/news/rebuild", nil); status != http.StatusOK {
		t.Fatalf("rebuild 失败")
	}
	_, body := doReq(t, http.MethodGet, ts.URL+"/admin/api/overview", nil)
	disk, _ := body["data"].(map[string]any)["disk"].(map[string]any)
	idx, _ := disk["indices"].([]any)
	if len(idx) == 0 {
		t.Fatal("没有索引统计")
	}
	var found bool
	for _, e := range idx {
		m, _ := e.(map[string]any)
		if n, _ := m["name"].(string); n != "news" {
			continue
		}
		found = true
		segs, _ := m["segments"].([]any)
		if len(segs) == 0 {
			t.Fatalf("news 应至少有 1 个段")
		}
		s0, _ := segs[0].(map[string]any)
		if d, _ := s0["max_doc"].(float64); d == 0 {
			t.Fatalf("段 max_doc 不应为 0")
		}
		if _, ok := s0["bytes"]; !ok {
			t.Fatalf("段缺少 bytes")
		}
	}
	if !found {
		t.Fatal("disk.indices 里没有 news")
	}
}

// ---- 测试辅助 ----

func ioReadAll(r *http.Response) (string, error) {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func returnErr(t *testing.T, want, body string) {
	t.Helper()
	t.Fatalf("页面缺少关键标记 %q（页面长度 %d）", want, len(body))
}

func doReqBody(t *testing.T, method, url, body string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(method, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

// TestAdminUIReferencesResolve 静态校验前端脚本引用的元素 id 都存在。
// 前端是单文件内嵌资源，拼错 id 只会在浏览器控制台报错、页面看着"没反应"，
// 这类问题单元测试抓不到，所以在这里做一次引用完整性检查。
func TestAdminUIReferencesResolve(t *testing.T) {
	defined := map[string]bool{}
	for _, m := range regexp.MustCompile(`id="([^"]+)"`).FindAllStringSubmatch(adminHTML, -1) {
		defined[m[1]] = true
	}
	refs := regexp.MustCompile(`\$\("([^"]+)"\)`).FindAllStringSubmatch(adminHTML, -1)
	if len(refs) == 0 {
		t.Fatal("页面里没有找到元素引用，正则可能失配")
	}
	for _, m := range refs {
		if !defined[m[1]] {
			t.Fatalf("脚本引用了不存在的元素 id=%q", m[1])
		}
	}
	// data-pane 指向的容器必须存在
	for _, m := range regexp.MustCompile(`data-pane="([^"]+)"`).FindAllStringSubmatch(adminHTML, -1) {
		if !defined[m[1]] {
			t.Fatalf("tab 指向不存在的面板 id=%q", m[1])
		}
	}
	// 关键接口路径必须写在页面里
	for _, p := range []string{"/admin/api/overview", "/v1/indices/", "/search", "/suggest", "/docs/"} {
		if !strings.Contains(adminHTML, p) {
			t.Fatalf("页面未引用接口路径 %q", p)
		}
	}
}

// TestAdminThemeSupport 管理台应支持深色/浅色主题切换。
func TestAdminThemeSupport(t *testing.T) {
	for _, want := range []string{
		`:root[data-theme="light"]`, // 浅色主题变量
		`--bg:#f5f7fa`,              // 浅色背景
		`id="themeToggle"`,          // 切换按钮
		`prefers-color-scheme`,      // 首次跟随系统
		`searchd_theme`,             // 选择持久化到 localStorage
	} {
		if !strings.Contains(adminHTML, want) {
			t.Fatalf("管理台缺少主题相关标记 %q", want)
		}
	}
	// 主题按钮必须被脚本引用（否则点了没反应）
	if !strings.Contains(adminHTML, `$("themeToggle")`) {
		t.Fatal("themeToggle 按钮没有被脚本绑定")
	}
}
