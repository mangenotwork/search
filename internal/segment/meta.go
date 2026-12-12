package segment

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
)

// FieldMeta 是段内字段统计。
type FieldMeta struct {
	ID     uint16  `json:"id"`
	Name   string  `json:"name"`
	AvgLen float64 `json:"avg_len"`
	Docs   uint32  `json:"docs"` // 该字段有值的文档数
}

// SegmentMeta 是 meta.json 的内容。
type SegmentMeta struct {
	ID        uint64      `json:"id"`
	Base      uint32      `json:"base"`
	MaxDoc    uint32      `json:"max_doc"`
	LiveDocs  uint32      `json:"live_docs"`
	TermCount uint64      `json:"term_count"`
	CreatedAt int64       `json:"created_at"`
	Fields    []FieldMeta `json:"fields"`
}

// FieldByID 查找字段元数据。
func (m *SegmentMeta) FieldByID(id uint16) (FieldMeta, bool) {
	for _, f := range m.Fields {
		if f.ID == id {
			return f, true
		}
	}
	return FieldMeta{}, false
}

// FieldByName 查找字段元数据。
func (m *SegmentMeta) FieldByName(name string) (FieldMeta, bool) {
	for _, f := range m.Fields {
		if f.Name == name {
			return f, true
		}
	}
	return FieldMeta{}, false
}

func writeMeta(dir string, meta *SegmentMeta) error {
	buf, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 meta 失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(dir, MetaFile), buf, 0o644); err != nil {
		return fmt.Errorf("写入 meta 失败: %w", err)
	}
	return nil
}

func readMeta(dir string) (*SegmentMeta, error) {
	buf, err := os.ReadFile(filepath.Join(dir, MetaFile))
	if err != nil {
		return nil, fmt.Errorf("读取 meta 失败: %w", err)
	}
	var meta SegmentMeta
	if err := json.Unmarshal(buf, &meta); err != nil {
		return nil, fmt.Errorf("解析 meta 失败: %w", err)
	}
	return &meta, nil
}
