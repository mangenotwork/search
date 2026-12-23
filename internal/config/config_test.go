package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultIsValid(t *testing.T) {
	if err := Default().Validate(); err != nil {
		t.Fatalf("默认配置应合法，实际: %v", err)
	}
}

func TestLoadFileKeepsDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, `
server:
  addr: "127.0.0.1:18888"
data:
  path: "`+filepath.ToSlash(filepath.Join(dir, "data"))+`"
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Addr != "127.0.0.1:18888" {
		t.Fatalf("addr 未覆盖: %q", cfg.Server.Addr)
	}
	if got := cfg.Server.ReadTimeout.Std(); got != 30*time.Second {
		t.Fatalf("默认 read_timeout 丢失: %v", got)
	}
	if cfg.Search.Concurrency != 16 {
		t.Fatalf("默认 concurrency 丢失: %d", cfg.Search.Concurrency)
	}
	if cfg.Facets.CacheSeconds != 30 {
		t.Fatalf("默认 facets.cache_seconds 丢失: %d", cfg.Facets.CacheSeconds)
	}
}

func TestEnvOverride(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, "data:\n  path: \""+filepath.ToSlash(filepath.Join(dir, "data"))+"\"\n")

	t.Setenv("SEARCHD_SERVER_ADDR", "127.0.0.1:19999")
	t.Setenv("SEARCHD_SERVER_QUERY_TIMEOUT", "1s")
	t.Setenv("SEARCHD_SEARCH_CONCURRENCY", "32")
	t.Setenv("SEARCHD_SUGGEST_PINYIN", "false")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("加载失败: %v", err)
	}
	if cfg.Server.Addr != "127.0.0.1:19999" {
		t.Fatalf("env addr 未生效: %q", cfg.Server.Addr)
	}
	if cfg.Server.QueryTimeout.Std() != time.Second {
		t.Fatalf("env query_timeout 未生效: %v", cfg.Server.QueryTimeout.Std())
	}
	if cfg.Search.Concurrency != 32 {
		t.Fatalf("env concurrency 未生效: %d", cfg.Search.Concurrency)
	}
	if cfg.Suggest.Pinyin {
		t.Fatalf("env pinyin 未生效")
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	if err == nil {
		t.Fatal("缺失配置文件应报错")
	}
}

func TestLoadBadDuration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, "server:\n  read_timeout: \"abc\"\ndata:\n  path: \""+filepath.ToSlash(filepath.Join(dir, "data"))+"\"\n")
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "非法时长") {
		t.Fatalf("非法时长应报错，实际: %v", err)
	}
}

func TestValidateErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*Config)
		want   string
	}{
		{"addr", func(c *Config) { c.Server.Addr = "nope" }, "server.addr"},
		{"read_timeout", func(c *Config) { c.Server.ReadTimeout = 0 }, "server.read_timeout"},
		{"max_body", func(c *Config) { c.Server.MaxBodyBytes = 10 }, "server.max_body_bytes"},
		{"pprof_addr", func(c *Config) { c.Server.Pprof.Enabled = true; c.Server.Pprof.Addr = "bad" }, "server.pprof.addr"},
		{"sync", func(c *Config) { c.Data.Sync = "foo" }, "data.sync"},
		{"memtable", func(c *Config) { c.Data.MemtableBytes = 1 }, "data.memtable_bytes"},
		{"segment", func(c *Config) { c.Data.SegmentDocs = 1 }, "data.segment_docs"},
		{"merge", func(c *Config) { c.Data.MergeFactor = 1 }, "data.merge_factor"},
		{"concurrency", func(c *Config) { c.Search.Concurrency = 0 }, "search.concurrency"},
		{"pool", func(c *Config) { c.Search.CandidatePool = 10 }, "search.candidate_pool"},
		{"level", func(c *Config) { c.Log.Level = "trace" }, "log.level"},
		{"suggest_size", func(c *Config) { c.Suggest.DefaultSize = 100 }, "suggest.default_size"},
		{"variants", func(c *Config) { c.Suggest.PinyinMaxVariants = 0 }, "suggest.pinyin_max_variants"},
		{"facet_cache", func(c *Config) { c.Facets.CacheSeconds = -1 }, "facets.cache_seconds"},
		{"facet_scan", func(c *Config) { c.Facets.MaxScanDocs = -1 }, "facets.max_scan_docs"},
		{"dict", func(c *Config) { c.Analyzer.Dict = filepath.Join(t.TempDir(), "nope.txt") }, "analyzer.dict"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg := Default()
			tc.mutate(cfg)
			err := cfg.Validate()
			if err == nil {
				t.Fatalf("期望报错，实际通过")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误信息应包含 %q，实际: %v", tc.want, err)
			}
		})
	}
}

func TestEnvInvalidValue(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	writeFile(t, path, "data:\n  path: \""+filepath.ToSlash(filepath.Join(dir, "data"))+"\"\n")
	t.Setenv("SEARCHD_SEARCH_CONCURRENCY", "abc")
	if _, err := Load(path); err == nil {
		t.Fatal("非法环境变量应报错")
	}
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
