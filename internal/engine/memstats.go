package engine

import (
	"log/slog"
	"math"
	"runtime"
	"runtime/debug"
	"time"

	"github.com/mangenotwork/search/internal/config"
)

// ApplyRuntimeConfig 应用 GOGC / GOMEMLIMIT。
func ApplyRuntimeConfig(cfg RuntimeConfig) {
	debug.SetGCPercent(cfg.GCPercent)
	if cfg.MemoryLimitMB > 0 {
		debug.SetMemoryLimit(int64(cfg.MemoryLimitMB) << 20)
	}
}

// RuntimeConfig 是 config.RuntimeConfig 的别名，便于调用方书写。
type RuntimeConfig = config.RuntimeConfig

// StartMemoryReclaimer 周期把空闲内存归还操作系统（0 表示不启动）。
func StartMemoryReclaimer(interval time.Duration) (stop func()) {
	if interval <= 0 {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				runtime.GC()
				debug.FreeOSMemory()
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}

// StartMemoryLogger 周期性输出内存曲线（定位增长来源用）。
func StartMemoryLogger(log *slog.Logger, interval time.Duration) (stop func()) {
	if interval <= 0 || log == nil {
		return func() {}
	}
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				m := readMemStats()
				log.Warn("mem_sample",
					"heap_alloc_mb", math.Round(m.HeapAllocMB),
					"heap_inuse_mb", math.Round(m.HeapInuseMB),
					"heap_sys_mb", math.Round(m.HeapSysMB),
					"sys_mb", math.Round(m.SysMB),
					"num_gc", m.NumGC,
					"goroutines", m.Goroutines,
				)
			case <-done:
				return
			}
		}
	}()
	return func() { close(done) }
}

// MemStats 暴露进程内存概况，便于压测时定位增长来源。
type MemStats struct {
	HeapAllocMB  float64 `json:"heap_alloc_mb"`
	HeapInuseMB  float64 `json:"heap_inuse_mb"`
	HeapSysMB    float64 `json:"heap_sys_mb"`
	StackMB      float64 `json:"stack_mb"`
	AllocMB      float64 `json:"alloc_mb"`
	TotalAllocMB float64 `json:"total_alloc_mb"`
	SysMB        float64 `json:"sys_mb"`
	NumGC        uint32  `json:"num_gc"`
	Goroutines   int     `json:"goroutines"`
	NextGC       float64 `json:"next_gc_mb"`
}

func readMemStats() MemStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	const mb = 1024 * 1024
	return MemStats{
		HeapAllocMB:  float64(ms.HeapAlloc) / mb,
		HeapInuseMB:  float64(ms.HeapInuse) / mb,
		HeapSysMB:    float64(ms.HeapSys) / mb,
		StackMB:      float64(ms.StackSys) / mb,
		AllocMB:      float64(ms.Alloc) / mb,
		TotalAllocMB: float64(ms.TotalAlloc) / mb,
		SysMB:        float64(ms.Sys) / mb,
		NumGC:        ms.NumGC,
		Goroutines:   runtime.NumGoroutine(),
		NextGC:       float64(ms.NextGC) / mb,
	}
}

// MemoryStats 返回当前内存统计。
func (e *Engine) MemoryStats() MemStats { return readMemStats() }

// FreeOSMemory 触发一次 GC 并把空闲内存归还操作系统（运维/测试用）。
func (e *Engine) FreeOSMemory() {
	runtime.GC()
	debug.FreeOSMemory()
}
