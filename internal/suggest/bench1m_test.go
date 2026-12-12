package suggest

import (
	"fmt"
	"runtime"
	"sort"
	"testing"
	"time"
)

// buildTerms 生成 n 个联想词条，模拟真实语料词表：
// 前 2/3 为中文三字词（走词项前缀 + 拼音），后 1/3 为 ASCII 词。
func buildTerms(n int) []Term {
	chars := []rune("国安民生经济发展城市乡村科技教育文化卫生体育金融贸易工业农业生产生活服务消费市场投资环境能源交通旅游信息网络数据智能创新改革政策法律社会治理家庭健康医药食品安全住房汽车资源就业创业养老儿童青年妇女农村农民工人教师医生工程艺术设计传媒广告品牌管理营销财务税务会计审计银行保险证券基金股票理财财富资产配置")
	cn := n * 2 / 3
	base := len(chars)
	out := make([]Term, n)
	for i := 0; i < n; i++ {
		if i < cn {
			a := chars[i%base]
			b := chars[(i/base)%base]
			c := chars[(i/(base*base))%base]
			out[i] = Term{Text: string([]rune{a, b, c}), DF: uint32(i%500 + 1), FieldMask: uint64(1 << (i % 4))}
			continue
		}
		out[i] = Term{Text: fmt.Sprintf("alpha%02dterm%05d", i%37, i), DF: uint32(i%500 + 1), FieldMask: uint64(1 << (i % 4))}
	}
	return out
}

func heapMB() float64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return float64(ms.HeapAlloc) / (1 << 20)
}

// BenchmarkBuild1M 对应 NFR-16：1M 词项的（前缀树 + 拼音）构建耗时应 ≤ 2s。
func BenchmarkBuild1M(b *testing.B) {
	terms := buildTerms(1000000)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		b.StopTimer()
		base := heapMB()
		b.StartTimer()
		start := time.Now()
		s, err := Build(terms, Options{
			Pinyin: true, MaxVariants: 4, KeyMaxBytes: 64,
			MemoryLimitBytes: 384 << 20, MaxVisitNodes: 200000,
		})
		if err != nil {
			b.Fatal(err)
		}
		elapsed := time.Since(start)
		b.StopTimer()
		if i == 0 {
			after := heapMB()
			b.Logf("构建 1M 词项：耗时 %v，堆增长 %.1f MB，词项数 %d，拼音可用=%v",
				elapsed.Round(time.Millisecond), after-base, len(terms), s.PinyinAvailable())
		}
		b.StartTimer()
	}
}

// BenchmarkSuggest1M 采集 trie 与拼音两种模式的延迟（NFR-13：P99 ≤ 10ms）。
func BenchmarkSuggest1M(b *testing.B) {
	terms := buildTerms(1000000)
	s, err := Build(terms, Options{
		Pinyin: true, MaxVariants: 4, KeyMaxBytes: 64,
		MemoryLimitBytes: 384 << 20, MaxVisitNodes: 200000,
	})
	if err != nil {
		b.Fatal(err)
	}
	cases := []struct {
		name  string
		query string
		typ   string
	}{
		{"term-prefix", "国", ""},
		{"term-prefix-2", "国安", ""},
		{"pinyin-full", "guoan", ""},
		{"pinyin-initial", "ga", ""},
		{"ascii-prefix", "alpha0", ""},
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		c := cases[i%len(cases)]
		_ = s.Suggest(Request{Query: c.query, Size: 10, AllowEmpty: true, Type: c.typ})
	}
}

// TestSuggestLatency1M 逐条采样并输出 P50/P95/P99（用于 RESULTS.md 数据）。
func TestSuggestLatency1M(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过 1M 联想延迟测试")
	}
	terms := buildTerms(1000000)
	base := heapMB()
	start := time.Now()
	s, err := Build(terms, Options{
		Pinyin: true, MaxVariants: 4, KeyMaxBytes: 64,
		MemoryLimitBytes: 384 << 20, MaxVisitNodes: 200000,
	})
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	buildMs := time.Since(start).Milliseconds()
	t.Logf("构建: %d ms，堆增长 %.1f MB", buildMs, heapMB()-base)

	type sample struct {
		name  string
		query string
		typ   string
	}
	cases := []sample{
		{"词项前缀1字", "国", ""},
		{"词项前缀2字", "国安", ""},
		{"全拼", "guoan", ""},
		{"首字母", "ga", ""},
		{"ascii前缀", "alpha1", ""},
		{"无结果", "zzzzzz", ""},
	}
	for _, c := range cases {
		lat := make([]time.Duration, 0, 500)
		for i := 0; i < 500; i++ {
			t0 := time.Now()
			res := s.Suggest(Request{Query: c.query, Size: 10, AllowEmpty: true, Type: c.typ})
			lat = append(lat, time.Since(t0))
			if i == 0 && len(res.Items) == 0 && c.name != "无结果" {
				t.Logf("[提示] %s 查询 %q 无结果（可能词典无此前缀）", c.name, c.query)
			}
		}
		sort.Slice(lat, func(i, j int) bool { return lat[i] < lat[j] })
		p := func(q float64) float64 {
			return float64(lat[int(float64(len(lat)-1)*q)].Microseconds()) / 1000
		}
		t.Logf("%-12s n=%d p50=%.3fms p95=%.3fms p99=%.3fms max=%.3fms",
			c.name, len(lat), p(0.50), p(0.95), p(0.99),
			float64(lat[len(lat)-1].Microseconds())/1000)
	}
}

// TestBuildCostBreakdown 拆分 trie 与拼音索引的构建成本（NFR-16 证据）。
func TestBuildCostBreakdown(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过")
	}
	terms := buildTerms(1000000)
	var trie, full time.Duration
	for _, py := range []bool{false, true} {
		start := time.Now()
		if _, err := Build(terms, Options{Pinyin: py, MaxVariants: 4, KeyMaxBytes: 64, MemoryLimitBytes: 384 << 20, MaxVisitNodes: 200000}); err != nil {
			t.Fatal(err)
		}
		if py {
			full = time.Since(start)
		} else {
			trie = time.Since(start)
		}
	}
	t.Logf("trie 构建 %v / 含拼音 %v（拼音部分 %v）", trie.Round(time.Millisecond), full.Round(time.Millisecond), (full - trie).Round(time.Millisecond))
}
