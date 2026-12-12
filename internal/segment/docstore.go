package segment

import (
	"bytes"
	"compress/gzip"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

const (
	// DefaultDocBlockSize 是 docstore 每块保存的文档数。
	DefaultDocBlockSize = 64
	// docBlockIndexSize 是 docstore.idx 每条记录的字节数：Start(4)+Offset(8)+Len(4)+Count(2)+pad(2)。
	docBlockIndexSize = 20
)

type docBlockIndex struct {
	Start  uint32
	Offset int64
	Length uint32
	Count  uint16
}

// DocStoreWriter 顺序写入原文块，块大小默认 64 篇。
type DocStoreWriter struct {
	dataFile  *os.File
	idxFile   *os.File
	dataPath  string
	idxPath   string
	blockSize int
	blocks    []docBlockIndex
	buffer    []StoredDoc
	offset    int64
	total     uint32
	closed    bool
}

// NewDocStoreWriter 创建 docstore 写入器；blockSize<=0 时使用默认值。
func NewDocStoreWriter(dataPath, idxPath string, blockSize int) (*DocStoreWriter, error) {
	if blockSize <= 0 {
		blockSize = DefaultDocBlockSize
	}
	df, err := os.Create(dataPath)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", dataPath, err)
	}
	xf, err := os.Create(idxPath)
	if err != nil {
		_ = df.Close()
		return nil, fmt.Errorf("创建 %s 失败: %w", idxPath, err)
	}
	return &DocStoreWriter{
		dataFile:  df,
		idxFile:   xf,
		dataPath:  dataPath,
		idxPath:   idxPath,
		blockSize: blockSize,
		buffer:    make([]StoredDoc, 0, blockSize),
	}, nil
}

// Add 追加一篇文档。
func (w *DocStoreWriter) Add(doc *StoredDoc) error {
	if w.closed {
		return fmt.Errorf("docstore writer 已关闭")
	}
	w.buffer = append(w.buffer, *doc)
	w.total++
	if len(w.buffer) >= w.blockSize {
		return w.flushBlock()
	}
	return nil
}

// gzipWriterPool 复用压缩器，避免每块都分配 flate 状态（剖面显示其占总分配 25%）。
var gzipWriterPool = sync.Pool{
	New: func() any { return gzip.NewWriter(nil) },
}

func compressBlock(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzipWriterPool.Get().(*gzip.Writer)
	defer gzipWriterPool.Put(zw)
	zw.Reset(&buf)
	if _, err := zw.Write(raw); err != nil {
		return nil, fmt.Errorf("压缩文档块失败: %w", err)
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("关闭压缩器失败: %w", err)
	}
	return buf.Bytes(), nil
}

func (w *DocStoreWriter) flushBlock() error {
	if len(w.buffer) == 0 {
		return nil
	}
	raw, err := json.Marshal(w.buffer)
	if err != nil {
		return fmt.Errorf("序列化文档块失败: %w", err)
	}
	data, err := compressBlock(raw)
	if err != nil {
		return err
	}
	if _, err := w.dataFile.Write(data); err != nil {
		return fmt.Errorf("写入文档块失败: %w", err)
	}
	w.blocks = append(w.blocks, docBlockIndex{
		Start:  w.total - uint32(len(w.buffer)),
		Offset: w.offset,
		Length: uint32(len(data)),
		Count:  uint16(len(w.buffer)),
	})
	w.offset += int64(len(data))
	w.buffer = w.buffer[:0]
	return nil
}

// Close 刷出剩余块并写入块索引。
func (w *DocStoreWriter) Close() error {
	if w.closed {
		return nil
	}
	w.closed = true
	if err := w.flushBlock(); err != nil {
		_ = w.dataFile.Close()
		_ = w.idxFile.Close()
		return err
	}
	idx := make([]byte, 0, len(w.blocks)*docBlockIndexSize)
	for _, b := range w.blocks {
		idx = binary.LittleEndian.AppendUint32(idx, b.Start)
		idx = binary.LittleEndian.AppendUint64(idx, uint64(b.Offset))
		idx = binary.LittleEndian.AppendUint32(idx, b.Length)
		idx = binary.LittleEndian.AppendUint16(idx, b.Count)
		idx = append(idx, 0, 0)
	}
	if _, err := w.idxFile.Write(idx); err != nil {
		_ = w.dataFile.Close()
		_ = w.idxFile.Close()
		return fmt.Errorf("写入块索引失败: %w", err)
	}
	if err := w.dataFile.Close(); err != nil {
		_ = w.idxFile.Close()
		return err
	}
	return w.idxFile.Close()
}

// Count 返回已写入的文档数。
func (w *DocStoreWriter) Count() uint32 { return w.total }

// DocStoreReader 读取原文块，带 LRU 缓存。
type DocStoreReader struct {
	data   *os.File
	blocks []docBlockIndex
	cache  *blockCache
	count  uint32
}

// OpenDocStore 打开 docstore；cacheBytes<=0 表示不使用缓存。
func OpenDocStore(dataPath, idxPath string, cacheBytes int64) (*DocStoreReader, error) {
	f, err := os.Open(dataPath)
	if err != nil {
		return nil, fmt.Errorf("打开 %s 失败: %w", dataPath, err)
	}
	idx, err := readBlockIndex(idxPath)
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	r := &DocStoreReader{data: f, blocks: idx, cache: newBlockCache(cacheBytes)}
	if len(idx) > 0 {
		last := idx[len(idx)-1]
		r.count = last.Start + uint32(last.Count)
	}
	return r, nil
}

func readBlockIndex(path string) ([]docBlockIndex, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取块索引失败: %w", err)
	}
	if len(raw)%docBlockIndexSize != 0 {
		return nil, fmt.Errorf("块索引长度不合法: %d", len(raw))
	}
	blocks := make([]docBlockIndex, 0, len(raw)/docBlockIndexSize)
	for off := 0; off < len(raw); off += docBlockIndexSize {
		rec := raw[off : off+docBlockIndexSize]
		blocks = append(blocks, docBlockIndex{
			Start:  binary.LittleEndian.Uint32(rec[0:4]),
			Offset: int64(binary.LittleEndian.Uint64(rec[4:12])),
			Length: binary.LittleEndian.Uint32(rec[12:16]),
			Count:  binary.LittleEndian.Uint16(rec[16:18]),
		})
	}
	return blocks, nil
}

// Len 返回文档数。
func (r *DocStoreReader) Len() uint32 { return r.count }

// Get 按 localDocId 取文档。
func (r *DocStoreReader) Get(localDocID uint32) (*StoredDoc, error) {
	if localDocID >= r.count {
		return nil, fmt.Errorf("localDocId 越界: %d >= %d", localDocID, r.count)
	}
	bi := sort.Search(len(r.blocks), func(i int) bool {
		b := r.blocks[i]
		return b.Start+uint32(b.Count) > localDocID
	})
	if bi >= len(r.blocks) {
		return nil, fmt.Errorf("找不到 localDocId %d 所在块", localDocID)
	}
	block := r.blocks[bi]
	entry, err := r.loadBlock(bi, block)
	if err != nil {
		return nil, err
	}
	idx := int(localDocID - block.Start)
	if idx >= len(entry.starts) {
		return nil, fmt.Errorf("块内下标越界: %d >= %d", idx, len(entry.starts))
	}
	var doc StoredDoc
	if err := json.Unmarshal(entry.raw[entry.starts[idx]:entry.ends[idx]], &doc); err != nil {
		return nil, fmt.Errorf("解析文档块 %d 第 %d 篇失败: %w", bi, idx, err)
	}
	return &doc, nil
}

// blockEntry 是缓存里的块：只保存原始 JSON 字节与每篇文档的起止偏移。
// 不缓存解析后的 StoredDoc（其 map/切片是指针大户，1M 语料下显著拖慢 GC）。
type blockEntry struct {
	raw    []byte
	starts []int32
	ends   []int32
}

func (r *DocStoreReader) loadBlock(bi int, block docBlockIndex) (*blockEntry, error) {
	if entry, ok := r.cache.get(bi); ok {
		return entry, nil
	}
	raw := make([]byte, block.Length)
	if _, err := r.data.ReadAt(raw, block.Offset); err != nil {
		return nil, fmt.Errorf("读取文档块 %d 失败: %w", bi, err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("解压文档块 %d 失败: %w", bi, err)
	}
	decoded, err := io.ReadAll(zr)
	_ = zr.Close()
	if err != nil {
		return nil, fmt.Errorf("读取文档块 %d 内容失败: %w", bi, err)
	}
	starts, ends, err := jsonArrayOffsets(decoded, int(block.Count))
	if err != nil {
		return nil, fmt.Errorf("解析文档块 %d 结构失败: %w", bi, err)
	}
	entry := &blockEntry{raw: decoded, starts: starts, ends: ends}
	r.cache.put(bi, entry, int64(len(decoded)))
	return entry, nil
}

// jsonArrayOffsets 扫描 JSON 数组，返回每篇文档的起止偏移。
// 只做括号计数并跳过字符串内部，避免为每篇文档分配结构体。
func jsonArrayOffsets(data []byte, expect int) ([]int32, []int32, error) {
	starts := make([]int32, 0, expect)
	ends := make([]int32, 0, expect)
	i := 0
	for i < len(data) && data[i] != '[' {
		i++
	}
	if i >= len(data) {
		return nil, nil, fmt.Errorf("不是 JSON 数组")
	}
	i++
	depth := 0
	inString := false
	escaped := false
	start := -1
	for ; i < len(data); i++ {
		c := data[i]
		if inString {
			if escaped {
				escaped = false
				continue
			}
			switch c {
			case '\\':
				escaped = true
			case '"':
				inString = false
			}
			continue
		}
		switch c {
		case '"':
			inString = true
		case '{', '[':
			if depth == 0 && c == '{' {
				start = i
			}
			depth++
		case '}', ']':
			if depth == 0 {
				if c == ']' {
					if len(starts) != expect {
						return nil, nil, fmt.Errorf("文档数与索引不符: 解析 %d，期望 %d", len(starts), expect)
					}
					return starts, ends, nil
				}
				continue
			}
			depth--
			if depth == 0 && start >= 0 {
				starts = append(starts, int32(start))
				ends = append(ends, int32(i+1))
				start = -1
			}
		}
	}
	if len(starts) != expect {
		return nil, nil, fmt.Errorf("文档数与索引不符: 解析 %d，期望 %d", len(starts), expect)
	}
	return starts, ends, nil
}

// CacheStats 返回 docstore 块缓存的命中/未命中次数。
func (r *DocStoreReader) CacheStats() (hits, misses uint64) {
	return r.cache.Stats()
}

// Close 关闭底层文件。
func (r *DocStoreReader) Close() error {
	if r.data == nil {
		return nil
	}
	err := r.data.Close()
	r.data = nil
	return err
}
