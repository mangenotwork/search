// Package engine 是索引内核的装配层：管理索引、写入路径与恢复。
package engine

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

var indexNameRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Engine 持有所有索引的运行时状态。
type Engine struct {
	cfg     *config.Config
	log     *slog.Logger
	dataDir string
	started time.Time

	mu      sync.RWMutex
	indexes map[string]*Index
}

// Open 初始化数据目录并做一次可写检查。
func Open(cfg *config.Config, log *slog.Logger) (*Engine, error) {
	e := &Engine{
		cfg:     cfg,
		log:     log,
		dataDir: cfg.Data.Path,
		started: time.Now(),
		indexes: make(map[string]*Index),
	}
	if err := os.MkdirAll(e.dataDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据目录 %s 失败: %w", e.dataDir, err)
	}
	if err := os.MkdirAll(e.indexDir(), 0o755); err != nil {
		return nil, fmt.Errorf("创建索引目录 %s 失败: %w", e.indexDir(), err)
	}
	if err := e.HealthCheck(); err != nil {
		return nil, fmt.Errorf("数据目录不可写: %w", err)
	}
	return e, nil
}

// StartedAt 返回启动时间。
func (e *Engine) StartedAt() time.Time { return e.started }

// DataPath 返回数据目录。
func (e *Engine) DataPath() string { return e.dataDir }

func (e *Engine) indexDir() string { return filepath.Join(e.dataDir, "indices") }

func (e *Engine) indexPath(name string) string { return filepath.Join(e.indexDir(), name) }

// CreateIndex 创建并打开一个索引。
func (e *Engine) CreateIndex(name string, fields []segment.FieldSpec) (*Index, error) {
	if !indexNameRe.MatchString(name) {
		return nil, fmt.Errorf("非法索引名 %q（仅允许字母数字 _ -，长度 1..64）", name)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.indexes[name]; ok {
		return nil, fmt.Errorf("索引已打开: %s", name)
	}
	dir := e.indexPath(name)
	if _, err := os.Stat(filepath.Join(dir, manifestFile)); err == nil {
		return nil, fmt.Errorf("索引已存在: %s", name)
	}
	if err := os.MkdirAll(filepath.Join(dir, "wal"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "segments"), 0o755); err != nil {
		return nil, err
	}
	m := &Manifest{
		Format:        1,
		Name:          name,
		Fields:        normalizeFields(fields),
		Settings:      defaultSettings(),
		NextSegmentID: 1,
		NextVersion:   1,
		Segments:      []manifestSegment{},
	}
	if err := writeManifest(dir, m); err != nil {
		return nil, err
	}
	ix, err := openIndex(e.cfg, e.log, dir)
	if err != nil {
		return nil, err
	}
	e.indexes[name] = ix
	return ix, nil
}

// OpenIndex 打开已存在的索引。
func (e *Engine) OpenIndex(name string) (*Index, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if ix, ok := e.indexes[name]; ok {
		return ix, nil
	}
	if !indexNameRe.MatchString(name) {
		return nil, fmt.Errorf("非法索引名 %q", name)
	}
	dir := e.indexPath(name)
	if _, err := os.Stat(filepath.Join(dir, manifestFile)); err != nil {
		return nil, fmt.Errorf("%w: %s", ErrIndexNotFound, name)
	}
	ix, err := openIndex(e.cfg, e.log, dir)
	if err != nil {
		return nil, err
	}
	e.indexes[name] = ix
	return ix, nil
}

// Index 返回已打开的索引。
func (e *Engine) Index(name string) (*Index, bool) {
	e.mu.RLock()
	defer e.mu.RUnlock()
	ix, ok := e.indexes[name]
	return ix, ok
}

// normalizeFields 填充字段默认权重/分析器/位置间隔。
func normalizeFields(fields []segment.FieldSpec) []segment.FieldSpec {
	out := make([]segment.FieldSpec, len(fields))
	copy(out, fields)
	for i := range out {
		if out[i].Weight <= 0 {
			out[i].Weight = 1.0
		}
		if out[i].Analyzer == "" {
			out[i].Analyzer = "zh"
		}
		if out[i].PositionGap == 0 {
			out[i].PositionGap = 100
		}
	}
	return out
}

// HealthCheck 验证数据目录可写（创建并删除临时文件）。
func (e *Engine) HealthCheck() error {
	f, err := os.CreateTemp(e.dataDir, ".health-*")
	if err != nil {
		return err
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(name)
		return err
	}
	return os.Remove(name)
}

// IndexNames 返回已存在的索引目录名。
func (e *Engine) IndexNames() []string {
	entries, err := os.ReadDir(e.indexDir())
	if err != nil {
		e.log.Error("读取索引目录失败", "dir", e.indexDir(), "err", err)
		return []string{}
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() && !strings.HasPrefix(ent.Name(), ".") {
			names = append(names, ent.Name())
		}
	}
	return names
}

// CloneIndex 便于测试/未来多实例；当前不支持。
// DeleteIndex 关闭并删除索引（目录移入 .trash）。
func (e *Engine) DeleteIndex(name string) error {
	e.mu.Lock()
	ix := e.indexes[name]
	delete(e.indexes, name)
	e.mu.Unlock()
	if ix != nil {
		_ = ix.Close()
	}
	dir := e.indexPath(name)
	if _, err := os.Stat(filepath.Join(dir, manifestFile)); err != nil {
		return fmt.Errorf("%w: %s", ErrIndexNotFound, name)
	}
	trash := filepath.Join(e.indexDir(), ".trash")
	if err := os.MkdirAll(trash, 0o755); err != nil {
		return err
	}
	dest := filepath.Join(trash, fmt.Sprintf("%s-%d", name, time.Now().UnixNano()))
	if err := os.Rename(dir, dest); err != nil {
		return fmt.Errorf("删除索引失败: %w", err)
	}
	return nil
}

// Close 关闭所有索引（flush + 持久化），并释放资源。
func (e *Engine) Close() error {
	e.mu.Lock()
	indexes := make([]*Index, 0, len(e.indexes))
	for _, ix := range e.indexes {
		indexes = append(indexes, ix)
	}
	e.indexes = make(map[string]*Index)
	e.mu.Unlock()

	var firstErr error
	for _, ix := range indexes {
		if err := ix.Close(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}
