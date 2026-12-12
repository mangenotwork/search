package segment

import (
	"encoding/binary"
	"fmt"
	"os"
	"sort"
)

// TermFieldInfo 是 term 在某个字段上的倒排元数据。
type TermFieldInfo struct {
	FieldID uint16
	DF      uint32
	PostOff uint64
	PostLen uint32
	SkipOff uint64
	SkipLen uint32
	MaxTF   uint32
}

// TermInfo 是一个 term 的完整元数据。
type TermInfo struct {
	Term   string
	DF     uint32
	Fields []TermFieldInfo
}

// 每个 term 块包含的 term 数。
const termBlockSize = 32

const (
	termIndexMagic = "TERMIDX1"
	termIndexSize  = 20 // magic(8)+blockCount(4)+termCount(8)
)

type termBlockRef struct {
	FirstTerm string
	Offset    uint64
	Length    uint32
}

// TermDictWriter 顺序写入 term 字典（调用方保证 term 严格递增）。
type TermDictWriter struct {
	dat *os.File
	idx *os.File

	block     []TermInfo
	refs      []termBlockRef
	offset    uint64
	termCount uint64
	closed    bool
}

// NewTermDictWriter 创建 term 字典写入器。
func NewTermDictWriter(datPath, idxPath string) (*TermDictWriter, error) {
	dat, err := os.Create(datPath)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", datPath, err)
	}
	idx, err := os.Create(idxPath)
	if err != nil {
		_ = dat.Close()
		return nil, fmt.Errorf("创建 %s 失败: %w", idxPath, err)
	}
	return &TermDictWriter{dat: dat, idx: idx, block: make([]TermInfo, 0, termBlockSize)}, nil
}

// Add 追加一个 term；必须严格递增。
func (w *TermDictWriter) Add(info TermInfo) error {
	if w.closed {
		return fmt.Errorf("term 字典写入器已关闭")
	}
	if info.Term == "" {
		return fmt.Errorf("term 不能为空")
	}
	if n := len(w.block); n > 0 && w.block[n-1].Term >= info.Term {
		return fmt.Errorf("term 未严格递增: %q 之后出现 %q", w.block[n-1].Term, info.Term)
	}
	w.block = append(w.block, info)
	if len(w.block) >= termBlockSize {
		return w.flushBlock()
	}
	return nil
}

func (w *TermDictWriter) flushBlock() error {
	if len(w.block) == 0 {
		return nil
	}
	data, err := encodeTermBlock(w.block)
	if err != nil {
		return err
	}
	if _, err := w.dat.Write(data); err != nil {
		return fmt.Errorf("写入 term 块失败: %w", err)
	}
	w.refs = append(w.refs, termBlockRef{
		FirstTerm: w.block[0].Term,
		Offset:    w.offset,
		Length:    uint32(len(data)),
	})
	w.offset += uint64(len(data))
	w.termCount += uint64(len(w.block))
	w.block = w.block[:0]
	return nil
}

// Close 刷出最后一块并写入块索引。
func (w *TermDictWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if err := w.flushBlock(); err != nil {
		_ = w.dat.Close()
		_ = w.idx.Close()
		return err
	}
	if err := w.writeIndex(); err != nil {
		_ = w.dat.Close()
		_ = w.idx.Close()
		return err
	}
	if err := w.dat.Close(); err != nil {
		_ = w.idx.Close()
		return err
	}
	return w.idx.Close()
}

// TermCount 返回写入的 term 总数。
func (w *TermDictWriter) TermCount() uint64 { return w.termCount }

func (w *TermDictWriter) writeIndex() error {
	buf := make([]byte, 0, termIndexSize+len(w.refs)*32)
	buf = append(buf, termIndexMagic...)
	buf = binary.LittleEndian.AppendUint32(buf, uint32(len(w.refs)))
	buf = binary.LittleEndian.AppendUint64(buf, w.termCount)
	for _, ref := range w.refs {
		if len(ref.FirstTerm) > 1<<16-1 {
			return fmt.Errorf("首 term 过长: %d", len(ref.FirstTerm))
		}
		buf = binary.LittleEndian.AppendUint16(buf, uint16(len(ref.FirstTerm)))
		buf = append(buf, ref.FirstTerm...)
		buf = binary.LittleEndian.AppendUint64(buf, ref.Offset)
		buf = binary.LittleEndian.AppendUint32(buf, ref.Length)
	}
	if _, err := w.idx.Write(buf); err != nil {
		return fmt.Errorf("写入 term 索引失败: %w", err)
	}
	return nil
}

// TermDictReader 读取 term 字典。
type TermDictReader struct {
	dat       *os.File
	refs      []termBlockRef
	termCount uint64
}

// OpenTermDict 打开 term 字典（索引全量载入内存）。
func OpenTermDict(idxPath, datPath string) (*TermDictReader, error) {
	raw, err := os.ReadFile(idxPath)
	if err != nil {
		return nil, fmt.Errorf("读取 term 索引失败: %w", err)
	}
	if len(raw) < termIndexSize || string(raw[:8]) != termIndexMagic {
		return nil, fmt.Errorf("term 索引魔数不符")
	}
	blockCount := int(binary.LittleEndian.Uint32(raw[8:12]))
	termCount := binary.LittleEndian.Uint64(raw[12:20])
	refs := make([]termBlockRef, 0, blockCount)
	off := termIndexSize
	for i := 0; i < blockCount; i++ {
		if off+2 > len(raw) {
			return nil, fmt.Errorf("term 索引第 %d 块截断", i)
		}
		nameLen := int(binary.LittleEndian.Uint16(raw[off : off+2]))
		off += 2
		if off+nameLen+12 > len(raw) {
			return nil, fmt.Errorf("term 索引第 %d 块截断", i)
		}
		name := string(raw[off : off+nameLen])
		off += nameLen
		offset := binary.LittleEndian.Uint64(raw[off : off+8])
		off += 8
		length := binary.LittleEndian.Uint32(raw[off : off+4])
		off += 4
		refs = append(refs, termBlockRef{FirstTerm: name, Offset: offset, Length: length})
	}
	if off != len(raw) {
		return nil, fmt.Errorf("term 索引有多余字节: %d/%d", off, len(raw))
	}
	dat, err := os.Open(datPath)
	if err != nil {
		return nil, fmt.Errorf("打开 terms.dat 失败: %w", err)
	}
	return &TermDictReader{dat: dat, refs: refs, termCount: termCount}, nil
}

// TermCount 返回 term 总数。
func (r *TermDictReader) TermCount() uint64 { return r.termCount }

// Get 精确查找 term。
func (r *TermDictReader) Get(term string) (*TermInfo, bool, error) {
	if len(r.refs) == 0 {
		return nil, false, nil
	}
	bi := sort.Search(len(r.refs), func(i int) bool {
		return r.refs[i].FirstTerm > term
	}) - 1
	if bi < 0 {
		return nil, false, nil
	}
	infos, err := r.readBlock(bi)
	if err != nil {
		return nil, false, err
	}
	for i := range infos {
		if infos[i].Term == term {
			return &infos[i], true, nil
		}
		if infos[i].Term > term {
			break
		}
	}
	return nil, false, nil
}

// Iterate 顺序遍历所有 term。
func (r *TermDictReader) Iterate(fn func(*TermInfo) error) error {
	for bi := range r.refs {
		infos, err := r.readBlock(bi)
		if err != nil {
			return err
		}
		for i := range infos {
			if err := fn(&infos[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *TermDictReader) readBlock(bi int) ([]TermInfo, error) {
	ref := r.refs[bi]
	buf := make([]byte, ref.Length)
	if _, err := r.dat.ReadAt(buf, int64(ref.Offset)); err != nil {
		return nil, fmt.Errorf("读取 term 块 %d 失败: %w", bi, err)
	}
	infos, err := decodeTermBlock(buf)
	if err != nil {
		return nil, fmt.Errorf("解析 term 块 %d 失败: %w", bi, err)
	}
	return infos, nil
}

// Close 关闭底层文件。
func (r *TermDictReader) Close() error {
	if r.dat == nil {
		return nil
	}
	err := r.dat.Close()
	r.dat = nil
	return err
}

func encodeTermBlock(infos []TermInfo) ([]byte, error) {
	buf := make([]byte, 0, len(infos)*32)
	buf = AppendUvarint(buf, uint64(len(infos)))
	var prev []byte
	for i := range infos {
		info := &infos[i]
		if info.Term == "" {
			return nil, fmt.Errorf("第 %d 个 term 为空", i)
		}
		term := []byte(info.Term)
		if i > 0 && string(prev) >= info.Term {
			return nil, fmt.Errorf("term 未严格递增: %q 之后 %q", prev, info.Term)
		}
		shared := commonPrefixLen(prev, term)
		buf = AppendUvarint(buf, uint64(shared))
		buf = AppendUvarint(buf, uint64(len(term)-shared))
		buf = append(buf, term[shared:]...)

		buf = AppendUvarint(buf, uint64(info.DF))
		buf = AppendUvarint(buf, uint64(len(info.Fields)))
		for _, f := range info.Fields {
			buf = AppendUvarint(buf, uint64(f.FieldID))
			buf = AppendUvarint(buf, uint64(f.DF))
			buf = AppendUvarint(buf, f.PostOff)
			buf = AppendUvarint(buf, uint64(f.PostLen))
			buf = AppendUvarint(buf, f.SkipOff)
			buf = AppendUvarint(buf, uint64(f.SkipLen))
			buf = AppendUvarint(buf, uint64(f.MaxTF))
		}
		prev = term
	}
	return buf, nil
}

func decodeTermBlock(data []byte) ([]TermInfo, error) {
	count, n := binary.Uvarint(data)
	if n <= 0 {
		return nil, fmt.Errorf("term 块头损坏")
	}
	off := n
	if count > uint64(len(data)) {
		return nil, fmt.Errorf("term 数量异常: %d", count)
	}
	infos := make([]TermInfo, 0, count)
	var prev []byte
	for i := uint64(0); i < count; i++ {
		shared, n := binary.Uvarint(data[off:])
		if n <= 0 {
			return nil, fmt.Errorf("第 %d 个 term 共享前缀损坏", i)
		}
		off += n
		suffixLen, n := binary.Uvarint(data[off:])
		if n <= 0 {
			return nil, fmt.Errorf("第 %d 个 term 后缀损坏", i)
		}
		off += n
		if shared > uint64(len(prev)) || suffixLen > uint64(len(data)-off) {
			return nil, fmt.Errorf("第 %d 个 term 越界", i)
		}
		term := make([]byte, int(shared)+int(suffixLen))
		copy(term, prev[:shared])
		copy(term[shared:], data[off:off+int(suffixLen)])
		off += int(suffixLen)

		df, err := readUvarintAt(data, &off)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个 term 的 DF 损坏", i)
		}
		nFields, err := readUvarintAt(data, &off)
		if err != nil {
			return nil, fmt.Errorf("第 %d 个 term 的字段数损坏", i)
		}
		if nFields > 64 {
			return nil, fmt.Errorf("第 %d 个 term 字段数异常: %d", i, nFields)
		}
		fields := make([]TermFieldInfo, 0, nFields)
		for j := uint64(0); j < nFields; j++ {
			fieldID, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, fmt.Errorf("第 %d 个 term 的字段元数据损坏", i)
			}
			fieldDF, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			postOff, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			postLen, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			skipOff, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			skipLen, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			maxTF, err := readUvarintAt(data, &off)
			if err != nil {
				return nil, err
			}
			fields = append(fields, TermFieldInfo{
				FieldID: uint16(fieldID),
				DF:      uint32(fieldDF),
				PostOff: postOff,
				PostLen: uint32(postLen),
				SkipOff: skipOff,
				SkipLen: uint32(skipLen),
				MaxTF:   uint32(maxTF),
			})
		}
		infos = append(infos, TermInfo{Term: string(term), DF: uint32(df), Fields: fields})
		prev = term
	}
	if off != len(data) {
		return nil, fmt.Errorf("term 块有多余字节: %d/%d", off, len(data))
	}
	return infos, nil
}

func readUvarintAt(data []byte, off *int) (uint64, error) {
	if *off >= len(data) {
		return 0, fmt.Errorf("越界")
	}
	v, n := binary.Uvarint(data[*off:])
	if n <= 0 {
		return 0, fmt.Errorf("uvarint 损坏")
	}
	*off += n
	return v, nil
}
