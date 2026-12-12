package segment

import (
	"errors"
	"fmt"
	"time"
)

// DumpInfo 是 segdump 的输出。
type DumpInfo struct {
	Dir         string       `json:"dir"`
	Meta        *SegmentMeta `json:"meta"`
	TermCount   uint64       `json:"term_count"`
	SampleTerms []string     `json:"sample_terms"`
	OpenMS      float64      `json:"open_ms"`
}

var errStopIterate = errors.New("stop")

// Dump 读取段概要（用于 `searchd segdump`）。
func Dump(dir string, sample int) (*DumpInfo, error) {
	if sample < 0 {
		sample = 0
	}
	start := time.Now()
	r, err := OpenSegment(dir, 0, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()

	info := &DumpInfo{
		Dir:       dir,
		Meta:      r.Meta(),
		TermCount: r.Terms().TermCount(),
	}
	_ = r.Terms().Iterate(func(ti *TermInfo) error {
		info.SampleTerms = append(info.SampleTerms, ti.Term)
		if len(info.SampleTerms) >= sample {
			return errStopIterate
		}
		return nil
	})
	info.OpenMS = float64(time.Since(start).Microseconds()) / 1000.0
	return info, nil
}

// Summary 返回一行人类可读摘要。
func (d *DumpInfo) Summary() string {
	return fmt.Sprintf("segment %d: docs=%d live=%d terms=%d fields=%d",
		d.Meta.ID, d.Meta.MaxDoc, d.Meta.LiveDocs, d.TermCount, len(d.Meta.Fields))
}
