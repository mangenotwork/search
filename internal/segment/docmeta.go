package segment

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"math"
	"os"
)

// DocMetaSize 是每条 docmeta 记录的固定字节数。
const DocMetaSize = 32

// docmeta flags。
const (
	FlagHasFields      uint32 = 1 << 0
	FlagHasMultiValue  uint32 = 1 << 1
	FlagDeletedAtBuild uint32 = 1 << 2
)

// DocMeta 是每篇文档的定长元数据（业务分/版本/标志）。
type DocMeta struct {
	OrderInt  float64
	Timestamp int64
	Version   uint64
	Flags     uint32
}

func appendDocMeta(dst []byte, m DocMeta) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, math.Float64bits(m.OrderInt))
	dst = binary.LittleEndian.AppendUint64(dst, uint64(m.Timestamp))
	dst = binary.LittleEndian.AppendUint64(dst, m.Version)
	dst = binary.LittleEndian.AppendUint32(dst, m.Flags)
	dst = append(dst, 0, 0, 0, 0) // reserved → 共 32 字节
	return dst
}

func decodeDocMeta(b []byte) DocMeta {
	return DocMeta{
		OrderInt:  math.Float64frombits(binary.LittleEndian.Uint64(b[0:8])),
		Timestamp: int64(binary.LittleEndian.Uint64(b[8:16])),
		Version:   binary.LittleEndian.Uint64(b[16:24]),
		Flags:     binary.LittleEndian.Uint32(b[24:28]),
	}
}

// DocMetaWriter 顺序写入 docmeta（带缓冲，避免逐条系统调用）。
type DocMetaWriter struct {
	f       *os.File
	bw      *bufio.Writer
	count   uint32
	scratch [DocMetaSize]byte
}

// NewDocMetaWriter 创建写入器。
func NewDocMetaWriter(path string) (*DocMetaWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", path, err)
	}
	return &DocMetaWriter{f: f, bw: bufio.NewWriterSize(f, 64*1024)}, nil
}

// Append 追加一条记录，返回其 localDocId。
func (w *DocMetaWriter) Append(m DocMeta) (uint32, error) {
	buf := appendDocMeta(w.scratch[:0], m)
	if _, err := w.bw.Write(buf); err != nil {
		return 0, fmt.Errorf("写入 docmeta 失败: %w", err)
	}
	id := w.count
	w.count++
	return id, nil
}

// Count 返回已写入条数。
func (w *DocMetaWriter) Count() uint32 { return w.count }

// Close 刷盘并关闭文件。
func (w *DocMetaWriter) Close() error {
	if err := w.bw.Flush(); err != nil {
		_ = w.f.Close()
		return err
	}
	return w.f.Close()
}

// DocMetaReader 以内存数组方式提供随机读取。
type DocMetaReader struct {
	data  []byte
	count uint32
}

// OpenDocMetaReader 打开并载入 docmeta（1M 文档约 32MB）。
func OpenDocMetaReader(path string) (*DocMetaReader, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 docmeta 失败: %w", err)
	}
	if len(raw)%DocMetaSize != 0 {
		return nil, fmt.Errorf("docmeta 长度不合法: %d", len(raw))
	}
	return &DocMetaReader{data: raw, count: uint32(len(raw) / DocMetaSize)}, nil
}

// Len 返回文档数。
func (r *DocMetaReader) Len() uint32 { return r.count }

// Get 按 localDocId 读取元数据。
func (r *DocMetaReader) Get(localDocID uint32) (DocMeta, error) {
	if localDocID >= r.count {
		return DocMeta{}, fmt.Errorf("localDocId 越界: %d >= %d", localDocID, r.count)
	}
	off := int(localDocID) * DocMetaSize
	return decodeDocMeta(r.data[off : off+DocMetaSize]), nil
}

// Close 释放内存。
func (r *DocMetaReader) Close() error {
	r.data = nil
	return nil
}
