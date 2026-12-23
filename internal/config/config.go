// Package config 负责加载、校验配置并提供默认值。
package config

import (
	"fmt"
	"net"
	"os"
	"reflect"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// Duration 让 YAML 支持 "30s" 这类时长写法。
type Duration time.Duration

// Std 返回标准库时长。
func (d Duration) Std() time.Duration { return time.Duration(d) }

// UnmarshalYAML 解析时长字符串（如 "5s"、"200ms"）。
func (d *Duration) UnmarshalYAML(node *yaml.Node) error {
	var s string
	if err := node.Decode(&s); err != nil {
		return fmt.Errorf("时长必须是字符串（如 30s）: %w", err)
	}
	v, err := time.ParseDuration(strings.TrimSpace(s))
	if err != nil {
		return fmt.Errorf("非法时长 %q: %w", s, err)
	}
	*d = Duration(v)
	return nil
}

// Config 是 searchd 的全部配置。
type Config struct {
	Server   ServerConfig   `yaml:"server"`
	Data     DataConfig     `yaml:"data"`
	Search   SearchConfig   `yaml:"search"`
	Suggest  SuggestConfig  `yaml:"suggest"`
	Facets   FacetConfig    `yaml:"facets"`
	Log      LogConfig      `yaml:"log"`
	Analyzer AnalyzerConfig `yaml:"analyzer"`
	AutoTags AutoTagsConfig `yaml:"auto_tags"`
	Runtime  RuntimeConfig  `yaml:"runtime"`
}

// RuntimeConfig 控制 Go 运行时内存行为。
type RuntimeConfig struct {
	// GCPercent 对应 GOGC：越小越频繁回收、堆越紧凑（默认 50）。
	GCPercent int `yaml:"gc_percent"`
	// MemoryLimitMB 对应 GOMEMLIMIT：0 表示不限制，建议设为可用内存的 70~80%。
	MemoryLimitMB int `yaml:"memory_limit_mb"`
	// FreeOSMemorySeconds >0 时周期性把空闲内存归还操作系统。
	FreeOSMemorySeconds int `yaml:"free_os_memory_seconds"`
	// MemoryLogSeconds >0 时周期性输出内存曲线（运维/排查用）。
	MemoryLogSeconds int `yaml:"memory_log_seconds"`
}

type ServerConfig struct {
	Addr          string      `yaml:"addr"`
	ReadTimeout   Duration    `yaml:"read_timeout"`
	WriteTimeout  Duration    `yaml:"write_timeout"`
	QueryTimeout  Duration    `yaml:"query_timeout"`
	IngestTimeout Duration    `yaml:"ingest_timeout"`
	MaxBodyBytes  int64       `yaml:"max_body_bytes"`
	Pprof         PprofConfig `yaml:"pprof"`
	Token         string      `yaml:"token"`
	Tokens        []string    `yaml:"tokens"`
	RateLimitQPS  int         `yaml:"rate_limit_qps"`
	RateBurst     int         `yaml:"rate_burst"`
}

// AuthTokens 返回生效的 token 列表（token 与 tokens 合并）。
func (s ServerConfig) AuthTokens() []string {
	out := make([]string, 0, len(s.Tokens)+1)
	if s.Token != "" {
		out = append(out, s.Token)
	}
	for _, t := range s.Tokens {
		if t != "" {
			out = append(out, t)
		}
	}
	return out
}

type PprofConfig struct {
	Enabled bool   `yaml:"enabled"`
	Addr    string `yaml:"addr"`
}

type DataConfig struct {
	Path               string `yaml:"path"`
	Sync               string `yaml:"sync"`
	MemtableBytes      int64  `yaml:"memtable_bytes"`
	SegmentDocs        int    `yaml:"segment_docs"`
	MergeFactor        int    `yaml:"merge_factor"`
	MergeMaxDocs       int    `yaml:"merge_max_docs"`
	DocstoreCacheBytes int64  `yaml:"docstore_cache_bytes"`
	// StripHTML 为 true 时，写入阶段对所有可检索的非 keyword 字段自动做 HTML 清洗。
	// 字段级 html 属性可单独开启（优先级更高）。
	StripHTML bool `yaml:"strip_html"`
}

// AutoTagsConfig 控制"写入时自动提取标签"。默认开启；
// 标签写入派生字段（默认 auto_tags，仅存储不检索；需要点击筛选时把 index 设为 true）。
type AutoTagsConfig struct {
	Enabled bool `yaml:"enabled"`
	// Size 是每篇文档最多保留的标签数。
	Size int `yaml:"size"`
	// Field 是写入派生标签的字段名（已存在则复用，要求 keyword + multi_value）。
	Field string `yaml:"field"`
	// Index 为 true 时该字段进入倒排，可用于 +auto_tags:Go 过滤。
	Index bool `yaml:"index"`
	// MinDF 是候选词的最小"全库文档频率"，默认 0=不过滤（标签恰恰来自本文独有的词）。
	MinDF uint32 `yaml:"min_df"`
	// MinTF 是候选词的最小"本文词频"，默认 2；出现在标题的词放宽为 1。
	MinTF uint32 `yaml:"min_tf"`
	// TitleFields 视为"标题类"的字段名（命中加权）。
	TitleFields []string `yaml:"title_fields"`
	TitleBoost  float64  `yaml:"title_boost"`
	MinRunes    int      `yaml:"min_runes"`
	MaxRunes    int      `yaml:"max_runes"`
	// Stopwords 追加停用词（逗号或空白分隔）。
	Stopwords string `yaml:"stopwords"`
	// DFCacheSeconds 是全库词频快照的缓存时间（0 表示每次重新统计）。
	DFCacheSeconds int `yaml:"df_cache_seconds"`
}

type SearchConfig struct {
	Concurrency   int `yaml:"concurrency"`
	CandidatePool int `yaml:"candidate_pool"`
	// WarmupTerms >0 时启动后在后台预热 df 最高的若干个词的倒排块。
	WarmupTerms int `yaml:"warmup_terms"`
	// PostingsCacheBlocks 是每段缓存的倒排块数量（≈ blocks × 128 × 8B）。
	PostingsCacheBlocks int `yaml:"postings_cache_blocks"`
}

type SuggestConfig struct {
	Enabled           bool     `yaml:"enabled"`
	RefreshInterval   Duration `yaml:"refresh_interval"`
	MaxSize           int      `yaml:"max_size"`
	DefaultSize       int      `yaml:"default_size"`
	MaxVisitNodes     int      `yaml:"max_visit_nodes"`
	MemoryBytes       int64    `yaml:"memory_bytes"`
	EmptyQueryTop     bool     `yaml:"empty_query_top"`
	Pinyin            bool     `yaml:"pinyin"`
	PinyinPolyphonic  bool     `yaml:"pinyin_polyphonic"`
	PinyinMaxVariants int      `yaml:"pinyin_max_variants"`
	PinyinKeyMaxBytes int      `yaml:"pinyin_key_max_bytes"`
}

// FacetConfig 控制聚合（facet / 标签 TopN / 分组统计）行为。
type FacetConfig struct {
	// CacheSeconds 是聚合结果的缓存时间；0 表示不缓存（每次请求都重新统计）。
	// 任何写入或重建都会立即使缓存失效，因此这里的值只影响重复请求的复用。
	CacheSeconds int `yaml:"cache_seconds"`
	// MaxScanDocs >0 时限制单次全库扫描的文档数（防御超大索引的长时间扫描）；
	// 截断时响应会带 partial=true 且计数不完整。0 表示不限制。
	MaxScanDocs int `yaml:"max_scan_docs"`
}

type LogConfig struct {
	Level       string `yaml:"level"`
	SlowQueryMS int    `yaml:"slow_query_ms"` // 超过该耗时记录慢查询
	AccessLog   bool   `yaml:"access_log"`    // 是否打印访问日志
}

type AnalyzerConfig struct {
	Dict      string   `yaml:"dict"`
	Stopwords string   `yaml:"stopwords"`
	FilterPos []string `yaml:"filter_pos"`
}

// Default 返回与 DESIGN §13.1 一致的默认配置。
func Default() *Config {
	return &Config{
		Server: ServerConfig{
			Addr:          "0.0.0.0:18888",
			ReadTimeout:   Duration(30 * time.Second),
			WriteTimeout:  Duration(30 * time.Second),
			QueryTimeout:  Duration(5 * time.Second),
			IngestTimeout: Duration(300 * time.Second),
			MaxBodyBytes:  32 << 20,
			Pprof:         PprofConfig{Enabled: false, Addr: "127.0.0.1:6060"},
		},
		Data: DataConfig{
			Path:               "./data",
			Sync:               "interval",
			MemtableBytes:      96 << 20,
			SegmentDocs:        25000,
			MergeFactor:        8,
			MergeMaxDocs:       50000,
			DocstoreCacheBytes: 64 << 20,
		},
		Search: SearchConfig{
			Concurrency:         16,
			CandidatePool:       2000,
			WarmupTerms:         200,
			PostingsCacheBlocks: 4096,
		},
		Suggest: SuggestConfig{
			Enabled:           true,
			RefreshInterval:   Duration(5 * time.Second),
			MaxSize:           50,
			DefaultSize:       10,
			MaxVisitNodes:     200000,
			MemoryBytes:       384 << 20,
			EmptyQueryTop:     true,
			Pinyin:            true,
			PinyinMaxVariants: 4,
			PinyinKeyMaxBytes: 64,
		},
		Facets: FacetConfig{
			CacheSeconds: 30,
			MaxScanDocs:  0,
		},
		Log: LogConfig{
			Level:       "info",
			SlowQueryMS: 50,
			AccessLog:   true,
		},
		AutoTags: AutoTagsConfig{
			Enabled:        true,
			Size:           5,
			Field:          "auto_tags",
			Index:          false,
			MinDF:          0,
			MinTF:          2,
			TitleFields:    []string{"title"},
			TitleBoost:     2.0,
			MinRunes:       2,
			MaxRunes:       24,
			DFCacheSeconds: 30,
		},
		Runtime: RuntimeConfig{GCPercent: 50, MemoryLimitMB: 0, FreeOSMemorySeconds: 300},
		Analyzer: AnalyzerConfig{
			FilterPos: []string{"w", "u", "uj", "y", "a", "e", "d"},
		},
	}
}

// Load 读取 YAML、应用环境变量覆盖并校验。
func Load(path string) (*Config, error) {
	cfg := Default()

	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取配置文件 %s 失败: %w", path, err)
	}
	if err := yaml.Unmarshal(b, cfg); err != nil {
		return nil, fmt.Errorf("解析配置文件 %s 失败: %w", path, err)
	}
	if err := applyEnv(cfg); err != nil {
		return nil, err
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// applyEnv 用 SEARCHD_ 前缀的环境变量覆盖配置，例如 SEARCHD_SERVER_ADDR。
func applyEnv(cfg *Config) error {
	return walkEnv(reflect.ValueOf(cfg).Elem(), "SEARCHD")
}

func walkEnv(v reflect.Value, prefix string) error {
	t := v.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("yaml"), ",")[0]
		if name == "" || name == "-" {
			continue
		}
		key := prefix + "_" + strings.ToUpper(name)
		fv := v.Field(i)

		if fv.Kind() == reflect.Struct {
			if err := walkEnv(fv, key); err != nil {
				return err
			}
			continue
		}
		// 切片暂不支持环境变量覆盖（当前没有必须以环境变量配置的切片项）。
		if fv.Kind() == reflect.Slice {
			continue
		}

		raw, ok := os.LookupEnv(key)
		if !ok {
			continue
		}
		if err := yaml.Unmarshal([]byte(raw), fv.Addr().Interface()); err != nil {
			return fmt.Errorf("环境变量 %s=%q 解析失败: %w", key, raw, err)
		}
	}
	return nil
}

// Validate 做启动期校验；错误信息包含字段路径，便于定位。
func (c *Config) Validate() error {
	if err := validateAddr("server.addr", c.Server.Addr); err != nil {
		return err
	}
	if c.Server.ReadTimeout.Std() <= 0 {
		return fmt.Errorf("server.read_timeout: 必须大于 0")
	}
	if c.Server.WriteTimeout.Std() <= 0 {
		return fmt.Errorf("server.write_timeout: 必须大于 0")
	}
	if c.Server.QueryTimeout.Std() <= 0 {
		return fmt.Errorf("server.query_timeout: 必须大于 0")
	}
	if c.Server.IngestTimeout.Std() <= 0 {
		return fmt.Errorf("server.ingest_timeout: 必须大于 0")
	}
	if c.Server.MaxBodyBytes < 1024 {
		return fmt.Errorf("server.max_body_bytes: 至少 1024，当前 %d", c.Server.MaxBodyBytes)
	}
	if c.Server.Pprof.Enabled {
		if err := validateAddr("server.pprof.addr", c.Server.Pprof.Addr); err != nil {
			return err
		}
	}

	if strings.TrimSpace(c.Data.Path) == "" {
		return fmt.Errorf("data.path: 不能为空")
	}
	switch c.Data.Sync {
	case "always", "interval", "never":
	default:
		return fmt.Errorf("data.sync: 非法值 %q（可选 always/interval/never）", c.Data.Sync)
	}
	if c.Data.MemtableBytes < 1<<20 {
		return fmt.Errorf("data.memtable_bytes: 至少 1MiB，当前 %d", c.Data.MemtableBytes)
	}
	if c.Data.SegmentDocs < 1000 {
		return fmt.Errorf("data.segment_docs: 至少 1000，当前 %d", c.Data.SegmentDocs)
	}
	if c.Data.MergeFactor < 2 || c.Data.MergeFactor > 64 {
		return fmt.Errorf("data.merge_factor: 取值 2..64，当前 %d", c.Data.MergeFactor)
	}
	if c.Data.MergeMaxDocs < 1000 {
		return fmt.Errorf("data.merge_max_docs: 至少 1000，当前 %d", c.Data.MergeMaxDocs)
	}
	if c.Data.DocstoreCacheBytes < 0 {
		return fmt.Errorf("data.docstore_cache_bytes: 不能为负")
	}

	if c.Search.Concurrency < 1 || c.Search.Concurrency > 1024 {
		return fmt.Errorf("search.concurrency: 取值 1..1024，当前 %d", c.Search.Concurrency)
	}
	if c.Search.CandidatePool < 100 {
		return fmt.Errorf("search.candidate_pool: 至少 100，当前 %d", c.Search.CandidatePool)
	}
	if c.Search.WarmupTerms < 0 {
		return fmt.Errorf("search.warmup_terms: 不能为负")
	}
	if c.Search.PostingsCacheBlocks < 0 {
		return fmt.Errorf("search.postings_cache_blocks: 不能为负")
	}

	if c.Server.RateLimitQPS < 0 {
		return fmt.Errorf("server.rate_limit_qps: 不能为负")
	}
	if c.Server.RateBurst < 0 {
		return fmt.Errorf("server.rate_burst: 不能为负")
	}
	if c.Server.RateBurst == 0 {
		c.Server.RateBurst = 1
	}
	if c.Server.RateLimitQPS > 0 && c.Server.RateBurst < c.Server.RateLimitQPS {
		c.Server.RateBurst = c.Server.RateLimitQPS
	}

	if c.Facets.CacheSeconds < 0 {
		return fmt.Errorf("facets.cache_seconds: 不能为负")
	}
	if c.Facets.MaxScanDocs < 0 {
		return fmt.Errorf("facets.max_scan_docs: 不能为负")
	}

	if c.Suggest.Enabled {
		if c.Suggest.MaxSize < 1 || c.Suggest.MaxSize > 1000 {
			return fmt.Errorf("suggest.max_size: 取值 1..1000，当前 %d", c.Suggest.MaxSize)
		}
		if c.Suggest.DefaultSize < 1 || c.Suggest.DefaultSize > c.Suggest.MaxSize {
			return fmt.Errorf("suggest.default_size: 取值 1..max_size(%d)，当前 %d", c.Suggest.MaxSize, c.Suggest.DefaultSize)
		}
		if c.Suggest.RefreshInterval.Std() < 0 {
			return fmt.Errorf("suggest.refresh_interval: 不能为负")
		}
		if c.Suggest.MaxVisitNodes < 1000 {
			return fmt.Errorf("suggest.max_visit_nodes: 至少 1000，当前 %d", c.Suggest.MaxVisitNodes)
		}
		if c.Suggest.MemoryBytes < 1<<20 {
			return fmt.Errorf("suggest.memory_bytes: 至少 1MiB，当前 %d", c.Suggest.MemoryBytes)
		}
		if c.Suggest.PinyinMaxVariants < 1 || c.Suggest.PinyinMaxVariants > 16 {
			return fmt.Errorf("suggest.pinyin_max_variants: 取值 1..16，当前 %d", c.Suggest.PinyinMaxVariants)
		}
		if c.Suggest.PinyinKeyMaxBytes < 8 || c.Suggest.PinyinKeyMaxBytes > 256 {
			return fmt.Errorf("suggest.pinyin_key_max_bytes: 取值 8..256，当前 %d", c.Suggest.PinyinKeyMaxBytes)
		}
	}

	switch strings.ToLower(c.Log.Level) {
	case "debug", "info", "warn", "warning", "error":
	default:
		return fmt.Errorf("log.level: 非法值 %q（可选 debug/info/warn/error）", c.Log.Level)
	}
	if c.Log.SlowQueryMS < 0 {
		return fmt.Errorf("log.slow_query_ms: 不能为负")
	}

	if c.AutoTags.Enabled {
		if c.AutoTags.Size < 1 || c.AutoTags.Size > 32 {
			return fmt.Errorf("auto_tags.size: 取值 1..32，当前 %d", c.AutoTags.Size)
		}
		if strings.TrimSpace(c.AutoTags.Field) == "" {
			return fmt.Errorf("auto_tags.field: 不能为空")
		}
		if c.AutoTags.MinRunes < 1 {
			return fmt.Errorf("auto_tags.min_runes: 至少 1")
		}
		if c.AutoTags.MaxRunes < c.AutoTags.MinRunes {
			return fmt.Errorf("auto_tags.max_runes: 不能小于 min_runes")
		}
	}
	if c.AutoTags.DFCacheSeconds < 0 {
		return fmt.Errorf("auto_tags.df_cache_seconds: 不能为负")
	}

	if c.Runtime.GCPercent < 10 || c.Runtime.GCPercent > 1000 {
		return fmt.Errorf("runtime.gc_percent: 取值 10..1000，当前 %d", c.Runtime.GCPercent)
	}
	if c.Runtime.MemoryLimitMB < 0 {
		return fmt.Errorf("runtime.memory_limit_mb: 不能为负")
	}
	if c.Runtime.FreeOSMemorySeconds < 0 {
		return fmt.Errorf("runtime.free_os_memory_seconds: 不能为负")
	}
	if c.Runtime.MemoryLogSeconds < 0 {
		return fmt.Errorf("runtime.memory_log_seconds: 不能为负")
	}

	if c.Analyzer.Dict != "" {
		if _, err := os.Stat(c.Analyzer.Dict); err != nil {
			return fmt.Errorf("analyzer.dict: 文件不可读 %q: %w", c.Analyzer.Dict, err)
		}
	}
	if c.Analyzer.Stopwords != "" {
		if _, err := os.Stat(c.Analyzer.Stopwords); err != nil {
			return fmt.Errorf("analyzer.stopwords: 文件不可读 %q: %w", c.Analyzer.Stopwords, err)
		}
	}
	return nil
}

func validateAddr(field, addr string) error {
	if strings.TrimSpace(addr) == "" {
		return fmt.Errorf("%s: 不能为空", field)
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("%s: 非法地址 %q（需要 host:port）: %w", field, addr, err)
	}
	if port == "" {
		return fmt.Errorf("%s: 缺少端口 %q", field, addr)
	}
	_ = host
	return nil
}
