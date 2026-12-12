package segment

import (
	"bufio"
	"fmt"
	"os"
)

// KeysWriter 顺序写 keys.dat：[uvarint len][key][uvarint version]。
type KeysWriter struct {
	f  *os.File
	bw *bufio.Writer
}

// NewKeysWriter 创建写入器。
func NewKeysWriter(path string) (*KeysWriter, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", path, err)
	}
	return &KeysWriter{f: f, bw: bufio.NewWriterSize(f, 64*1024)}, nil
}

// Append 追加一篇文档的 key 与 version。
func (w *KeysWriter) Append(key string, version uint64) error {
	buf := make([]byte, 0, len(key)+16)
	buf = AppendUvarint(buf, uint64(len(key)))
	buf = append(buf, key...)
	buf = AppendUvarint(buf, version)
	if _, err := w.bw.Write(buf); err != nil {
		return fmt.Errorf("写入 keys.dat 失败: %w", err)
	}
	return nil
}

// Close 刷盘并关闭。
func (w *KeysWriter) Close() error {
	if err := w.bw.Flush(); err != nil {
		_ = w.f.Close()
		return err
	}
	return w.f.Close()
}

// KeysReader 以「字节池 + 偏移」保存 key，避免为每个文档分配独立字符串对象。
// 100 万文档时若用 []string，会产生 100 万个指针对象，显著拖慢 GC（实测占 1M 查询 CPU 的大头）。
type KeysReader struct {
	arena    []byte
	offsets  []int32
	lengths  []uint16
	versions []uint64
}

// OpenKeysReader 读取 keys.dat。
func OpenKeysReader(path string) (*KeysReader, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 keys.dat 失败: %w", err)
	}
	r := &KeysReader{}
	off := 0
	arena := make([]byte, 0, len(raw)/2)
	for off < len(raw) {
		keyLen, err := readUvarintAt(raw, &off)
		if err != nil {
			return nil, fmt.Errorf("解析 key 长度失败: %w", err)
		}
		if uint64(off)+keyLen > uint64(len(raw)) {
			return nil, fmt.Errorf("key 越界")
		}
		r.offsets = append(r.offsets, int32(len(arena)))
		r.lengths = append(r.lengths, uint16(keyLen))
		arena = append(arena, raw[off:off+int(keyLen)]...)
		off += int(keyLen)
		version, err := readUvarintAt(raw, &off)
		if err != nil {
			return nil, fmt.Errorf("解析 version 失败: %w", err)
		}
		r.versions = append(r.versions, version)
	}
	r.arena = arena
	return r, nil
}

// Len 返回文档数。
func (r *KeysReader) Len() int { return len(r.offsets) }

// Key 返回 localDocId 对应的 key（会分配一个小字符串，仅用于输出）。
func (r *KeysReader) Key(local uint32) (string, bool) {
	if int(local) >= len(r.offsets) {
		return "", false
	}
	off := r.offsets[local]
	return string(r.arena[off : off+int32(r.lengths[local])]), true
}

// KeyNoAlloc 以字节切片返回 key（调用方不得修改）。
func (r *KeysReader) KeyNoAlloc(local uint32) ([]byte, bool) {
	if int(local) >= len(r.offsets) {
		return nil, false
	}
	off := r.offsets[local]
	return r.arena[off : off+int32(r.lengths[local])], true
}

// Version 返回 localDocId 的 version。
func (r *KeysReader) Version(local uint32) (uint64, bool) {
	if int(local) >= len(r.versions) {
		return 0, false
	}
	return r.versions[local], true
}

// ForEach 顺序遍历 key/version。
func (r *KeysReader) ForEach(fn func(local uint32, key []byte, version uint64) error) error {
	for i := range r.offsets {
		off := r.offsets[i]
		key := r.arena[off : off+int32(r.lengths[i])]
		if err := fn(uint32(i), key, r.versions[i]); err != nil {
			return err
		}
	}
	return nil
}

// Close 释放内存。
func (r *KeysReader) Close() error {
	r.arena = nil
	r.offsets = nil
	r.lengths = nil
	r.versions = nil
	return nil
}
