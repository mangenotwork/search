package engine

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Snapshot 把索引目录做一次一致性拷贝（需在服务停止或停写时执行）。
// 输出目录形如 <out>/<index>/，包含 manifest、wal、segments 全部文件。
func Snapshot(indexDir, outDir string) error {
	clean := filepath.Clean(indexDir)
	if strings.HasPrefix(clean, filepath.Clean(outDir)) {
		return fmt.Errorf("快照目录不能位于索引目录内")
	}
	if _, err := os.Stat(filepath.Join(indexDir, manifestFile)); err != nil {
		return fmt.Errorf("索引目录不合法: %w", err)
	}
	// 目标已存在且非空则拒绝，避免覆盖。
	dst := outDir
	if entries, err := os.ReadDir(dst); err == nil && len(entries) > 0 {
		return fmt.Errorf("快照目标目录非空: %s", dst)
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	return copyTree(indexDir, dst)
}

func copyTree(src, dst string) error {
	return filepath.Walk(src, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if info.IsDir() {
			if strings.HasPrefix(filepath.Base(path), ".tmp") {
				return filepath.SkipDir
			}
			return os.MkdirAll(target, 0o755)
		}
		return copyFile(path, target)
	})
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}

// Restore 把快照拷贝回一个新建的索引目录（目标必须不存在）。
func Restore(snapshotDir, indexDir string) error {
	if _, err := os.Stat(filepath.Join(snapshotDir, manifestFile)); err != nil {
		return fmt.Errorf("快照目录不合法: %w", err)
	}
	if _, err := os.Stat(indexDir); err == nil {
		return fmt.Errorf("目标索引目录已存在: %s", indexDir)
	}
	if err := os.MkdirAll(indexDir, 0o755); err != nil {
		return err
	}
	return copyTree(snapshotDir, indexDir)
}
