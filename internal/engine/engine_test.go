package engine

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/mangenotwork/search/internal/config"
)

func testLogger() *slog.Logger {
	return slog.New(slog.NewJSONHandler(io.Discard, nil))
}

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = filepath.Join(t.TempDir(), "data")
	if err := cfg.Validate(); err != nil {
		t.Fatalf("测试配置非法: %v", err)
	}
	return cfg
}

func TestOpenCreatesDirsAndHealthPasses(t *testing.T) {
	cfg := testConfig(t)
	e, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if err := e.HealthCheck(); err != nil {
		t.Fatalf("HealthCheck 失败: %v", err)
	}
	if _, err := os.Stat(e.indexDir()); err != nil {
		t.Fatalf("indices 目录未创建: %v", err)
	}
	if names := e.IndexNames(); len(names) != 0 {
		t.Fatalf("空目录应无索引，实际: %v", names)
	}
}

func TestIndexNames(t *testing.T) {
	cfg := testConfig(t)
	e, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if err := os.MkdirAll(filepath.Join(e.indexDir(), "news"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(e.indexDir(), ".tmp"), 0o755); err != nil {
		t.Fatal(err)
	}
	names := e.IndexNames()
	if len(names) != 1 || names[0] != "news" {
		t.Fatalf("索引名不符: %v", names)
	}
}

func TestHealthCheckFailsWhenDirRemoved(t *testing.T) {
	cfg := testConfig(t)
	e, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatalf("Open 失败: %v", err)
	}
	if err := os.RemoveAll(cfg.Data.Path); err != nil {
		t.Fatal(err)
	}
	if err := e.HealthCheck(); err == nil {
		t.Fatal("目录被删后 HealthCheck 应失败")
	}
}
