package engine

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
)

// SegmentDisk 描述一个段的磁盘占用。
type SegmentDisk struct {
	ID       uint64 `json:"id"`
	Dir      string `json:"dir"`
	Bytes    int64  `json:"bytes"`
	MaxDoc   uint32 `json:"max_doc"`
	LiveDocs uint32 `json:"live_docs"`
}

// IndexDisk 描述一个索引的磁盘占用。
type IndexDisk struct {
	Name          string        `json:"name"`
	TotalBytes    int64         `json:"total_bytes"`
	SegmentsBytes int64         `json:"segments_bytes"`
	WALBytes      int64         `json:"wal_bytes"`
	DocStoreBytes int64         `json:"docstore_bytes"`
	PostingsBytes int64         `json:"postings_bytes"`
	Segments      []SegmentDisk `json:"segments"`
}

// DiskStats 汇总数据目录的磁盘占用。
type DiskStats struct {
	DataPath   string      `json:"data_path"`
	TotalBytes int64       `json:"total_bytes"`
	Indices    []IndexDisk `json:"indices"`
	// ScannedAt 是统计时间（用于观察数据是否为陈旧快照）。
	ScannedAt int64 `json:"scanned_at"`
}

// RuntimeStats 是 Go 运行时概况。
type RuntimeStats struct {
	NumCPU        int     `json:"num_cpu"`
	GOMAXPROCS    int     `json:"gomaxprocs"`
	Goroutines    int     `json:"goroutines"`
	GoVersion     string  `json:"go_version"`
	NumGC         uint32  `json:"num_gc"`
	LastGCMSAgo   float64 `json:"last_gc_ms_ago"`
	GCPercent     int     `json:"gc_percent"`
	MemoryLimitMB int64   `json:"memory_limit_mb"`
}

// SystemStats 是管理界面用的系统概况（内存 + 磁盘 + 运行时）。
type SystemStats struct {
	UptimeMS int64        `json:"uptime_ms"`
	Runtime  RuntimeStats `json:"runtime"`
	Memory   MemStats     `json:"memory"`
	Disk     DiskStats    `json:"disk"`
}

// SystemStats 采集一次系统概况。磁盘统计走目录扫描（每段约十几个文件，开销很小）。
func (e *Engine) SystemStats() SystemStats {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	var lastGC float64
	if ms.LastGC > 0 {
		lastGC = float64(time.Since(time.Unix(0, int64(ms.LastGC))).Microseconds()) / 1000
	}

	disk := DiskStats{DataPath: e.cfg.Data.Path, ScannedAt: time.Now().Unix()}
	indexRoot := filepath.Join(e.cfg.Data.Path, "indices")
	if entries, err := os.ReadDir(indexRoot); err == nil {
		for _, ent := range entries {
			if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
				continue
			}
			disk.Indices = append(disk.Indices, scanIndexDisk(indexRoot, ent.Name()))
		}
	}
	sort.Slice(disk.Indices, func(i, j int) bool { return disk.Indices[i].Name < disk.Indices[j].Name })
	for _, ix := range disk.Indices {
		disk.TotalBytes += ix.TotalBytes
	}
	if v, err := dirSize(indexRoot); err == nil {
		// 以索引目录总大小为准（含 .trash 等未打开目录）
		disk.TotalBytes = v
	}

	return SystemStats{
		UptimeMS: time.Since(e.started).Milliseconds(),
		Runtime: RuntimeStats{
			NumCPU:        runtime.NumCPU(),
			GOMAXPROCS:    runtime.GOMAXPROCS(0),
			Goroutines:    runtime.NumGoroutine(),
			GoVersion:     runtime.Version(),
			NumGC:         ms.NumGC,
			LastGCMSAgo:   lastGC,
			GCPercent:     e.cfg.Runtime.GCPercent,
			MemoryLimitMB: int64(e.cfg.Runtime.MemoryLimitMB),
		},
		Memory: readMemStats(),
		Disk:   disk,
	}
}

// scanIndexDisk 统计单个索引目录。
func scanIndexDisk(root, name string) IndexDisk {
	out := IndexDisk{Name: name}
	dir := filepath.Join(root, name)
	out.TotalBytes, _ = dirSize(dir)
	out.SegmentsBytes, _ = dirSize(filepath.Join(dir, "segments"))
	out.WALBytes, _ = dirSize(filepath.Join(dir, "wal"))

	segRoot := filepath.Join(dir, "segments")
	entries, err := os.ReadDir(segRoot)
	if err != nil {
		return out
	}
	for _, ent := range entries {
		if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "seg_") {
			continue
		}
		segDir := filepath.Join(segRoot, ent.Name())
		seg := SegmentDisk{Dir: ent.Name()}
		seg.Bytes, _ = dirSize(segDir)
		if meta, err := readSegmentMetaFile(segDir); err == nil {
			seg.ID = meta.ID
			seg.MaxDoc = meta.MaxDoc
			seg.LiveDocs = meta.LiveDocs
		}
		out.Segments = append(out.Segments, seg)

		// 按文件前缀归因体积：原文块 vs 倒排。
		if files, err := os.ReadDir(segDir); err == nil {
			for _, f := range files {
				if f.IsDir() {
					continue
				}
				info, err := f.Info()
				if err != nil {
					continue
				}
				switch {
				case strings.HasPrefix(f.Name(), "doc"):
					out.DocStoreBytes += info.Size()
				case strings.HasPrefix(f.Name(), "post"),
					strings.HasPrefix(f.Name(), "pos"),
					strings.HasPrefix(f.Name(), "terms"),
					strings.HasPrefix(f.Name(), "skip"):
					out.PostingsBytes += info.Size()
				}
			}
		}
	}
	sort.Slice(out.Segments, func(i, j int) bool { return out.Segments[i].ID < out.Segments[j].ID })
	return out
}

// dirSize 统计目录内普通文件总字节数（目录不存在返回 0）。
func dirSize(dir string) (int64, error) {
	var total int64
	err := filepath.Walk(dir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			return nil
		}
		total += info.Size()
		return nil
	})
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return total, err
	}
	return total, nil
}

// segmentMetaView 是页面展示所需的最小字段集。
type segmentMetaView struct {
	ID       uint64 `json:"id"`
	MaxDoc   uint32 `json:"max_doc"`
	LiveDocs uint32 `json:"live_docs"`
}

// readSegmentMetaFile 读取段目录下的 meta.json。
func readSegmentMetaFile(segDir string) (segmentMetaView, error) {
	raw, err := os.ReadFile(filepath.Join(segDir, "meta.json"))
	if err != nil {
		return segmentMetaView{}, err
	}
	var v segmentMetaView
	if err := json.Unmarshal(raw, &v); err != nil {
		return segmentMetaView{}, err
	}
	return v, nil
}
