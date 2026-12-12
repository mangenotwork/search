package engine

import (
	"context"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

var benchWords = buildBenchWords()

// buildBenchWords 生成约 1600 个两字词，与 cmd/datagen 的语料分布接近。
func buildBenchWords() []string {
	chars := []rune("国安民生经济发展城市乡村科技教育文化卫生体育金融贸易工业农业生产生活服务消费市场投资环境能源交通旅游信息网络数据智能创新改革政策法律社会治理家庭健康医药食品安全住房汽车电影音乐游戏资源就业创业养老儿童青年妇女农村农民工人教师医生工程师艺术设计传媒广告品牌管理营销财务税务会计审计银行保险证券基金股票投资理财财富资产配置")
	words := make([]string, 0, len(chars)*len(chars))
	for i := 0; i < len(chars); i++ {
		for j := 0; j < len(chars); j++ {
			if i == j {
				continue
			}
			words = append(words, string([]rune{chars[i], chars[j]}))
		}
	}
	return words
}

func benchIndex(b *testing.B, docs int) (*Index, func()) {
	b.Helper()
	if dir, ok := os.LookupEnv("SEARCHD_BENCH_DIR"); ok && dir != "" {
		// 复用已构建的索引，便于反复跑 benchmark。
		cfg := config.Default()
		cfg.Data.Path = dir
		cfg.Suggest.Enabled = false
		eng, err := Open(cfg, testLogger())
		if err != nil {
			b.Fatal(err)
		}
		ix, err := eng.OpenIndex("bench")
		if err != nil {
			b.Fatal(err)
		}
		return ix, func() { _ = eng.Close() }
	}

	cfg := config.Default()
	var base string
	if dir := os.Getenv("SEARCHD_BENCH_BUILD_DIR"); dir != "" {
		// 把索引建到固定目录，便于随后用 SEARCHD_BENCH_DIR 复用并单独取查询剖面。
		base = dir
		if err := os.MkdirAll(base, 0o755); err != nil {
			b.Fatalf("创建目录失败: %v", err)
		}
		_ = os.RemoveAll(filepath.Join(base, "indices", "bench"))
	} else {
		var err error
		base, err = os.MkdirTemp("", "searchd-bench-*")
		if err != nil {
			b.Fatalf("创建临时目录失败: %v", err)
		}
	}
	cfg.Data.Path = base
	cfg.Data.Sync = "never"
	cfg.Data.SegmentDocs = 25000
	cfg.Data.MergeFactor = 4
	cfg.Data.MergeMaxDocs = 50000
	cfg.Data.DocstoreCacheBytes = 32 << 20
	cfg.Suggest.Enabled = false
	cfg.Runtime.GCPercent = 50
	if v := os.Getenv("SEARCHD_BENCH_GOGC"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.Runtime.GCPercent = n
		}
	}
	ApplyRuntimeConfig(cfg.Runtime)
	if err := cfg.Validate(); err != nil {
		b.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		b.Fatal(err)
	}
	ix, err := eng.CreateIndexWithSchema("bench", Schema{Dynamic: true, Fields: []segment.FieldSpec{
		{ID: 1, Name: "title", Index: true, Store: true, Positions: true, Weight: 3, Analyzer: "zh"},
		{ID: 2, Name: "content", Index: true, Store: true, Positions: true, Weight: 1, Analyzer: "zh"},
	}})
	if err != nil {
		b.Fatal(err)
	}

	// 与 datagen 一致的分布：每篇 title 2-4 词，content 40 词，按幂律取样。
	seed := uint64(12345)
	next := func(n int) int {
		seed = seed*6364136223846793005 + 1442695040888963407
		return int((seed >> 33) % uint64(n))
	}
	pick := func() string {
		u := float64(next(1000000)) / 1000000.0
		idx := int(float64(len(benchWords)) * math.Pow(u, 1.8))
		if idx >= len(benchWords) {
			idx = len(benchWords) - 1
		}
		return benchWords[idx]
	}
	for i := 0; i < docs; i++ {
		title := pick() + " " + pick() + " " + pick()
		content := ""
		for k := 0; k < 40; k++ {
			content += pick() + " "
		}
		if _, err := ix.UpsertDocument(Document{
			Key: fmt.Sprintf("k%06d", i), Timestamp: int64(i),
			Fields: map[string][]string{"title": {title}, "content": {content}},
		}); err != nil {
			b.Fatal(err)
		}
	}
	if err := ix.Flush(); err != nil {
		b.Fatal(err)
	}
	ix.WaitMerge()
	keepDir := os.Getenv("SEARCHD_BENCH_BUILD_DIR") != ""
	return ix, func() {
		_ = eng.Close()
		if !keepDir && base != "" {
			_ = os.RemoveAll(base)
		}
	}
}

func BenchmarkSearchSingleTerm(b *testing.B) {
	docs := 100000
	if v := os.Getenv("SEARCHD_BENCH_DOCS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			docs = n
		}
	}
	ix, cleanup := benchIndex(b, docs)
	defer cleanup()
	ctx := context.Background()
	queries := []string{"国安", "民生", "经济"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := ix.Search(ctx, SearchRequest{Query: queries[i%len(queries)], Page: 1, Size: 10})
		if err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSearchMultiTerm(b *testing.B) {
	docs := 100000
	if v := os.Getenv("SEARCHD_BENCH_DOCS"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			docs = n
		}
	}
	ix, cleanup := benchIndex(b, docs)
	defer cleanup()
	ctx := context.Background()
	queries := []string{"国安 民生", "经济 发展 城市"}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_, err := ix.Search(ctx, SearchRequest{Query: queries[i%len(queries)], Page: 1, Size: 10})
		if err != nil {
			b.Fatal(err)
		}
	}
}
