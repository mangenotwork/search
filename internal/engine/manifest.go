package engine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// Manifest 是索引级唯一真相源（M2 版本，后续扩展 schema/settings）。
type Manifest struct {
	Format        int               `json:"format"`
	Name          string            `json:"name"`
	Dynamic       bool              `json:"dynamic"`
	DefaultFields []string          `json:"default_fields"`
	Fields        []segmentField    `json:"fields"`
	Settings      ManifestSettings  `json:"settings"`
	NextSegmentID uint64            `json:"next_segment_id"`
	NextVersion   uint64            `json:"next_version"`
	Segments      []manifestSegment `json:"segments"`
	UpdatedAt     int64             `json:"updated_at"`
}

// ManifestSettings 是检索默认参数。
type ManifestSettings struct {
	K1           float64 `json:"k1"`
	B            float64 `json:"b"`
	OrderWeight  float64 `json:"order_weight"`
	TimeWeight   float64 `json:"time_weight"`
	TimeHalfLife int     `json:"time_half_life_days"`
	OrderMax     float64 `json:"order_max"`
}

func defaultSettings() ManifestSettings {
	return ManifestSettings{
		K1:           1.2,
		B:            0.75,
		TimeHalfLife: 30,
		OrderMax:     1.0,
	}
}

// segmentField 与 segment.FieldSpec 同构，直接复用。
type segmentField = segment.FieldSpec

type manifestSegment struct {
	ID       uint64 `json:"id"`
	Dir      string `json:"dir"`
	Base     uint32 `json:"base"`
	MaxDoc   uint32 `json:"max_doc"`
	LiveDocs uint32 `json:"live_docs"`
}

const manifestFile = "manifest.json"

func readManifest(indexDir string) (*Manifest, error) {
	path := filepath.Join(indexDir, manifestFile)
	buf, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 manifest 失败: %w", err)
	}
	var m Manifest
	if err := json.Unmarshal(buf, &m); err != nil {
		return nil, fmt.Errorf("解析 manifest 失败: %w", err)
	}
	if m.Format != 1 {
		return nil, fmt.Errorf("manifest 格式不支持: %d", m.Format)
	}
	if m.NextSegmentID == 0 {
		m.NextSegmentID = 1
	}
	if m.NextVersion == 0 {
		m.NextVersion = 1
	}
	if m.Settings.K1 == 0 {
		m.Settings.K1 = 1.2
	}
	if m.Settings.B == 0 {
		m.Settings.B = 0.75
	}
	if m.Settings.TimeHalfLife == 0 {
		m.Settings.TimeHalfLife = 30
	}
	if m.Settings.OrderMax == 0 {
		m.Settings.OrderMax = 1.0
	}
	for i := range m.Fields {
		if m.Fields[i].Weight <= 0 {
			m.Fields[i].Weight = 1.0
		}
		if m.Fields[i].Analyzer == "" {
			m.Fields[i].Analyzer = "zh"
		}
		if m.Fields[i].PositionGap == 0 {
			m.Fields[i].PositionGap = 100
		}
	}
	return &m, nil
}

func writeManifest(indexDir string, m *Manifest) error {
	m.UpdatedAt = time.Now().Unix()
	buf, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	tmp := filepath.Join(indexDir, manifestFile+".tmp")
	final := filepath.Join(indexDir, manifestFile)
	if err := os.WriteFile(tmp, buf, 0o644); err != nil {
		return fmt.Errorf("写 manifest 临时文件失败: %w", err)
	}
	if err := os.Rename(tmp, final); err != nil {
		return fmt.Errorf("提交 manifest 失败: %w", err)
	}
	return nil
}
