// searchd 是轻量级倒排搜索服务的入口。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/http"
	_ "net/http/pprof"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/engine"
	"github.com/mangenotwork/search/internal/httpsvc"
	"github.com/mangenotwork/search/internal/logging"
	"github.com/mangenotwork/search/internal/segment"
	"github.com/mangenotwork/search/pkg/version"
)

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "segdump":
			if err := runSegdump(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "segdump 失败:", err)
				os.Exit(1)
			}
			return
		case "verify":
			if err := runVerify(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "verify 失败:", err)
				os.Exit(1)
			}
			return
		case "rebuild":
			if err := runRebuild(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "rebuild 失败:", err)
				os.Exit(1)
			}
			return
		case "snapshot":
			if err := runSnapshot(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "snapshot 失败:", err)
				os.Exit(1)
			}
			return
		case "restore":
			if err := runRestore(os.Args[2:]); err != nil {
				fmt.Fprintln(os.Stderr, "restore 失败:", err)
				os.Exit(1)
			}
			return
		}
	}

	configPath := flag.String("config", "config.yaml", "配置文件路径")
	showVersion := flag.Bool("version", false, "打印版本号后退出")
	flag.Parse()

	if *showVersion {
		fmt.Println("searchd " + version.String())
		return
	}
	if err := run(*configPath); err != nil {
		fmt.Fprintln(os.Stderr, "启动失败:", err)
		os.Exit(1)
	}
}

// runSegdump 实现 `searchd segdump -dir <段目录>`。
func runSegdump(args []string) error {
	fs := flag.NewFlagSet("segdump", flag.ContinueOnError)
	dir := fs.String("dir", "", "段目录")
	sample := fs.Int("sample", 20, "抽样 term 数")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return fmt.Errorf("缺少 -dir")
	}
	info, err := segment.Dump(*dir, *sample)
	if err != nil {
		return err
	}
	out, err := json.MarshalIndent(info, "", "  ")
	if err != nil {
		return err
	}
	fmt.Println(string(out))
	return nil
}

// runRebuild 实现 `searchd rebuild -config ... -index <name>`（离线重建）。
func runRebuild(args []string) error {
	fs := flag.NewFlagSet("rebuild", flag.ContinueOnError)
	configPath := fs.String("config", "config.yaml", "配置文件路径")
	indexName := fs.String("index", "", "索引名")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *indexName == "" {
		return fmt.Errorf("缺少 -index")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	logger, err := logging.New(cfg.Log.Level, os.Stderr)
	if err != nil {
		return err
	}

	eng, err := engine.Open(cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()
	if err := eng.RebuildIndex(*indexName); err != nil {
		return err
	}
	fmt.Printf("ok: rebuilt index %s\n", *indexName)
	return nil
}

// runSnapshot 实现 `searchd snapshot -config ... -index <name> -out <dir>`。
func runSnapshot(args []string) error {
	fs := flag.NewFlagSet("snapshot", flag.ContinueOnError)
	configPath := fs.String("config", "config.yaml", "配置文件路径")
	indexName := fs.String("index", "", "索引名")
	out := fs.String("out", "", "快照输出目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *indexName == "" || *out == "" {
		return fmt.Errorf("需要 -index 与 -out")
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	logger, err := logging.New(cfg.Log.Level, os.Stderr)
	if err != nil {
		return err
	}
	eng, err := engine.Open(cfg, logger)
	if err != nil {
		return err
	}
	// 先 flush 并关闭，保证快照一致；随后重新打开以保持服务可用。
	ix, err := eng.OpenIndex(*indexName)
	if err != nil {
		_ = eng.Close()
		return err
	}
	src := ix.Dir()
	if err := eng.Close(); err != nil {
		return err
	}
	if err := engine.Snapshot(src, *out); err != nil {
		return err
	}
	fmt.Printf("ok: snapshot %s -> %s\n", *indexName, *out)
	return nil
}

// runRestore 实现 `searchd restore -snapshot <dir> -data <path> -index <name>`。
func runRestore(args []string) error {
	fs := flag.NewFlagSet("restore", flag.ContinueOnError)
	snapshotDir := fs.String("snapshot", "", "快照目录")
	dataPath := fs.String("data", "", "数据根目录（与 configs 一致）")
	indexName := fs.String("index", "", "索引名")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *snapshotDir == "" || *dataPath == "" || *indexName == "" {
		return fmt.Errorf("需要 -snapshot、-data、-index")
	}
	target := filepath.Join(*dataPath, "indices", *indexName)
	if err := engine.Restore(*snapshotDir, target); err != nil {
		return err
	}
	fmt.Printf("ok: restored %s -> %s\n", *snapshotDir, target)
	return nil
}

// runVerify 实现 `searchd verify -dir <段目录>`，做全量语义校验。
func runVerify(args []string) error {
	fs := flag.NewFlagSet("verify", flag.ContinueOnError)
	dir := fs.String("dir", "", "段目录")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *dir == "" {
		return fmt.Errorf("缺少 -dir")
	}
	if err := segment.VerifySegment(*dir); err != nil {
		return err
	}
	fmt.Println("ok: segment verified")
	return nil
}

func run(configPath string) error {
	cfg, err := config.Load(configPath)
	if err != nil {
		return err
	}

	logger, err := logging.New(cfg.Log.Level, os.Stderr)
	if err != nil {
		return err
	}

	// 应用运行时内存参数（GOGC / GOMEMLIMIT / 周期归还 / 内存曲线日志）。
	engine.ApplyRuntimeConfig(cfg.Runtime)
	logger.Info("runtime config",
		"gc_percent", cfg.Runtime.GCPercent,
		"memory_limit_mb", cfg.Runtime.MemoryLimitMB,
		"segment_docs", cfg.Data.SegmentDocs,
		"merge_factor", cfg.Data.MergeFactor,
		"merge_max_docs", cfg.Data.MergeMaxDocs,
	)
	if cfg.Runtime.FreeOSMemorySeconds > 0 {
		d := time.Duration(cfg.Runtime.FreeOSMemorySeconds) * time.Second
		stopReclaimer := engine.StartMemoryReclaimer(d)
		defer stopReclaimer()
	}
	if cfg.Runtime.MemoryLogSeconds > 0 {
		d := time.Duration(cfg.Runtime.MemoryLogSeconds) * time.Second
		stopLogger := engine.StartMemoryLogger(logger, d)
		defer stopLogger()
	}

	eng, err := engine.Open(cfg, logger)
	if err != nil {
		return err
	}
	defer func() { _ = eng.Close() }()

	srv := httpsvc.New(cfg, eng, logger)

	// pprof：独立端口、默认关闭。
	if cfg.Server.Pprof.Enabled {
		go func() {
			logger.Info("pprof listening", "addr", cfg.Server.Pprof.Addr)
			if err := http.ListenAndServe(cfg.Server.Pprof.Addr, http.DefaultServeMux); err != nil {
				logger.Error("pprof 启动失败", "err", err)
			}
		}()
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()

	logger.Info("searchd started",
		"addr", cfg.Server.Addr,
		"data", cfg.Data.Path,
		"version", version.String(),
	)

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("http 服务异常退出: %w", err)
		}
	case <-ctx.Done():
		logger.Info("shutting down", "reason", "signal")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("优雅关闭失败", "err", err)
		}
	}
	return nil
}
