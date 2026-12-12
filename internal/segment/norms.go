package segment

import (
	"encoding/binary"
	"fmt"
	"os"
)

// normSection 记录某字段在 norms.dat 中的起点与长度。
type normSection struct {
	FieldID uint16
	Offset  int
}

// NormsWriter 写 norms.dat：按字段顺序，每字段 maxDoc 个 uint16。
type NormsWriter struct {
	f      *os.File
	maxDoc uint32
	offset int
}

// NewNormsWriter 创建写入器。
func NewNormsWriter(path string, maxDoc uint32) (*NormsWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", path, err)
	}
	return &NormsWriter{f: f, maxDoc: maxDoc}, nil
}

// WriteField 写入一个字段的长度数组。
func (w *NormsWriter) WriteField(lengths []uint16) error {
	if uint32(len(lengths)) != w.maxDoc {
		return fmt.Errorf("norms 长度 %d 与 maxDoc %d 不符", len(lengths), w.maxDoc)
	}
	buf := make([]byte, len(lengths)*2)
	for i, v := range lengths {
		binary.LittleEndian.PutUint16(buf[i*2:], v)
	}
	if _, err := w.f.Write(buf); err != nil {
		return fmt.Errorf("写入 norms 失败: %w", err)
	}
	w.offset += len(buf)
	return nil
}

// Close 关闭文件。
func (w *NormsWriter) Close() error { return w.f.Close() }

// NormsReader 读取 norms.dat（全量载入，1M×3 字段约 6MB）。
type NormsReader struct {
	data     []byte
	maxDoc   uint32
	sections map[uint16]int
	ids      []uint16
}

// OpenNorms 按 meta 中的字段顺序切片。
func OpenNorms(path string, maxDoc uint32, fields []FieldMeta) (*NormsReader, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 norms.dat 失败: %w", err)
	}
	if len(raw) != len(fields)*int(maxDoc)*2 {
		return nil, fmt.Errorf("norms 长度不符: %d（字段 %d × maxDoc %d × 2）", len(raw), len(fields), maxDoc)
	}
	r := &NormsReader{data: raw, maxDoc: maxDoc, sections: make(map[uint16]int, len(fields))}
	for i, f := range fields {
		r.sections[f.ID] = i * int(maxDoc) * 2
		r.ids = append(r.ids, f.ID)
	}
	return r, nil
}

// Get 返回字段 f 在 localDocId 处的长度；字段不存在返回 false。
func (r *NormsReader) Get(fieldID uint16, local uint32) (uint16, bool) {
	if local >= r.maxDoc {
		return 0, false
	}
	off, ok := r.sections[fieldID]
	if !ok {
		return 0, false
	}
	o := off + int(local)*2
	return binary.LittleEndian.Uint16(r.data[o : o+2]), true
}

// Close 释放内存。
func (r *NormsReader) Close() error {
	r.data = nil
	return nil
}
