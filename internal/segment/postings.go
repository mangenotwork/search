package segment

import (
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"sort"
)

const (
	postingBlockSize    = 128
	postBlockHeaderSize = 24
	skipEntrySize       = 12
)

// Position 是一次命中位置：值序号 + token 序号 + 起始 rune 偏移。
type Position struct {
	ValueIdx  uint32
	Ordinal   uint32
	StartRune uint32
}

// PostingEntry 是倒排表中的一条：(localDocId, tf, 位置列表)。
type PostingEntry struct {
	LocalDocID uint32
	TF         uint32
	Positions  []Position
}

// ListInfo 描述一个 (term, field) 倒排列表在文件中的位置。
type ListInfo struct {
	PostOff uint64
	PostLen uint32
	SkipOff uint64
	SkipLen uint32
	MaxTF   uint32
}

// Posting 是读取侧的一条倒排记录。
type Posting struct {
	LocalDocID uint32
	TF         uint32
}

type blockHeader struct {
	lastDocID uint32
	firstDoc  uint32
	posOff    uint64
	maxTF     uint16
	count     uint16
	docBits   uint8
	tfBits    uint8
}

type skipEntry struct {
	lastDocID uint32
	postOff   uint32
	maxTF     uint16
	count     uint16
}

func appendBlockHeader(dst []byte, h blockHeader) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, h.lastDocID)
	dst = binary.LittleEndian.AppendUint32(dst, h.firstDoc)
	dst = binary.LittleEndian.AppendUint64(dst, h.posOff)
	dst = binary.LittleEndian.AppendUint16(dst, h.maxTF)
	dst = binary.LittleEndian.AppendUint16(dst, h.count)
	dst = append(dst, h.docBits, h.tfBits, 0, 0)
	return dst
}

func decodeBlockHeader(b []byte) (blockHeader, error) {
	if len(b) < postBlockHeaderSize {
		return blockHeader{}, fmt.Errorf("块头过短: %d", len(b))
	}
	return blockHeader{
		lastDocID: binary.LittleEndian.Uint32(b[0:4]),
		firstDoc:  binary.LittleEndian.Uint32(b[4:8]),
		posOff:    binary.LittleEndian.Uint64(b[8:16]),
		maxTF:     binary.LittleEndian.Uint16(b[16:18]),
		count:     binary.LittleEndian.Uint16(b[18:20]),
		docBits:   b[20],
		tfBits:    b[21],
	}, nil
}

func appendSkipEntry(dst []byte, e skipEntry) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, e.lastDocID)
	dst = binary.LittleEndian.AppendUint32(dst, e.postOff)
	dst = binary.LittleEndian.AppendUint16(dst, e.maxTF)
	dst = binary.LittleEndian.AppendUint16(dst, e.count)
	return dst
}

func decodeSkipEntry(b []byte) skipEntry {
	return skipEntry{
		lastDocID: binary.LittleEndian.Uint32(b[0:4]),
		postOff:   binary.LittleEndian.Uint32(b[4:8]),
		maxTF:     binary.LittleEndian.Uint16(b[8:10]),
		count:     binary.LittleEndian.Uint16(b[10:12]),
	}
}

// PostingsWriter 按 128 条/块写 post.dat，块索引写 skip.dat，位置写 pos.dat。
type PostingsWriter struct {
	post    *os.File
	pos     *os.File
	skip    *os.File
	postOff uint64
	posOff  uint64
	skipOff uint64
	skipBuf []byte
}

// NewPostingsWriter 创建倒排写入器。
func NewPostingsWriter(postPath, posPath, skipPath string) (*PostingsWriter, error) {
	post, err := os.Create(postPath)
	if err != nil {
		return nil, fmt.Errorf("创建 %s 失败: %w", postPath, err)
	}
	pos, err := os.Create(posPath)
	if err != nil {
		_ = post.Close()
		return nil, fmt.Errorf("创建 %s 失败: %w", posPath, err)
	}
	skip, err := os.Create(skipPath)
	if err != nil {
		_ = post.Close()
		_ = pos.Close()
		return nil, fmt.Errorf("创建 %s 失败: %w", skipPath, err)
	}
	return &PostingsWriter{post: post, pos: pos, skip: skip}, nil
}

// WriteList 写入一个 (term, field) 的倒排列表。
func (w *PostingsWriter) WriteList(entries []PostingEntry) (ListInfo, error) {
	if len(entries) == 0 {
		return ListInfo{}, fmt.Errorf("倒排列表不能为空")
	}
	var overallMaxTF uint32
	for i, e := range entries {
		if i > 0 && e.LocalDocID <= entries[i-1].LocalDocID {
			return ListInfo{}, fmt.Errorf("localDocId 未严格递增: %d 之后 %d", entries[i-1].LocalDocID, e.LocalDocID)
		}
		if e.TF == 0 {
			return ListInfo{}, fmt.Errorf("tf 不能为 0")
		}
		if e.TF > 65535 {
			return ListInfo{}, fmt.Errorf("tf %d 超过 65535", e.TF)
		}
		if len(e.Positions) > 0 && uint32(len(e.Positions)) != e.TF {
			return ListInfo{}, fmt.Errorf("位置数量 %d 与 tf %d 不符", len(e.Positions), e.TF)
		}
		if e.TF > overallMaxTF {
			overallMaxTF = e.TF
		}
	}

	startPost := w.postOff
	startSkip := w.skipOff
	totalBlocks := 0

	for bi := 0; bi < len(entries); bi += postingBlockSize {
		end := bi + postingBlockSize
		if end > len(entries) {
			end = len(entries)
		}
		block := entries[bi:end]
		count := len(block)

		var blockMaxTF uint32
		var posData []byte
		for _, e := range block {
			if e.TF > blockMaxTF {
				blockMaxTF = e.TF
			}
			pd, err := encodePositions(e.Positions)
			if err != nil {
				return ListInfo{}, err
			}
			posData = append(posData, pd...)
		}

		// 位置区：[u32 长度][数据]
		h := blockHeader{
			lastDocID: block[count-1].LocalDocID,
			firstDoc:  block[0].LocalDocID,
			posOff:    w.posOff,
			maxTF:     uint16(blockMaxTF),
			count:     uint16(count),
		}
		posRegion := make([]byte, 4+len(posData))
		binary.LittleEndian.PutUint32(posRegion[0:4], uint32(len(posData)))
		copy(posRegion[4:], posData)
		if _, err := w.pos.Write(posRegion); err != nil {
			return ListInfo{}, fmt.Errorf("写入位置失败: %w", err)
		}
		w.posOff += uint64(len(posRegion))

		deltas := make([]uint32, count)
		tfs := make([]uint32, count)
		var maxDelta uint32
		for i, e := range block {
			tfs[i] = e.TF
			if i > 0 {
				deltas[i] = e.LocalDocID - block[i-1].LocalDocID
				if deltas[i] > maxDelta {
					maxDelta = deltas[i]
				}
			}
		}
		h.docBits = bitWidth(maxDelta)
		h.tfBits = bitWidth(blockMaxTF)

		if w.postOff > math.MaxUint32 {
			return ListInfo{}, fmt.Errorf("post.dat 超过 4GB，无法写入 skip 偏移")
		}
		payload := PackBits(deltas, h.docBits)
		payload = append(payload, PackBits(tfs, h.tfBits)...)
		blockBytes := appendBlockHeader(nil, h)
		blockBytes = append(blockBytes, payload...)
		if _, err := w.post.Write(blockBytes); err != nil {
			return ListInfo{}, fmt.Errorf("写入倒排块失败: %w", err)
		}
		w.skipBuf = appendSkipEntry(w.skipBuf, skipEntry{
			lastDocID: h.lastDocID,
			postOff:   uint32(w.postOff),
			maxTF:     h.maxTF,
			count:     uint16(count),
		})
		w.postOff += uint64(len(blockBytes))
		w.skipOff += skipEntrySize
		totalBlocks++
	}

	if totalBlocks == 0 {
		return ListInfo{}, fmt.Errorf("没有写入任何块")
	}
	return ListInfo{
		PostOff: startPost,
		PostLen: uint32(w.postOff - startPost),
		SkipOff: startSkip,
		SkipLen: uint32(w.skipOff - startSkip),
		MaxTF:   overallMaxTF,
	}, nil
}

// Close 写入 skip.dat 并关闭文件。
func (w *PostingsWriter) Close() error {
	if _, err := w.skip.Write(w.skipBuf); err != nil {
		_ = w.post.Close()
		_ = w.pos.Close()
		_ = w.skip.Close()
		return fmt.Errorf("写入 skip.dat 失败: %w", err)
	}
	err1 := w.skip.Close()
	err2 := w.post.Close()
	err3 := w.pos.Close()
	if err1 != nil {
		return err1
	}
	if err2 != nil {
		return err2
	}
	return err3
}

// PostingsReader 读取块化倒排与 skip 索引。
type PostingsReader struct {
	post    *os.File
	pos     *os.File
	skipRaw []byte
	cache   *postingsCache
}

// OpenPostings 打开 post.dat / pos.dat / skip.dat；cacheBlocks<=0 表示不缓存。
func OpenPostings(postPath, posPath, skipPath string, cacheBlocks int) (*PostingsReader, error) {
	post, err := os.Open(postPath)
	if err != nil {
		return nil, fmt.Errorf("打开 %s 失败: %w", postPath, err)
	}
	pos, err := os.Open(posPath)
	if err != nil {
		_ = post.Close()
		return nil, fmt.Errorf("打开 %s 失败: %w", posPath, err)
	}
	skipRaw, err := os.ReadFile(skipPath)
	if err != nil {
		_ = post.Close()
		_ = pos.Close()
		return nil, fmt.Errorf("读取 skip.dat 失败: %w", err)
	}
	if len(skipRaw)%skipEntrySize != 0 {
		_ = post.Close()
		_ = pos.Close()
		return nil, fmt.Errorf("skip.dat 长度不合法: %d", len(skipRaw))
	}
	return &PostingsReader{
		post: post, pos: pos, skipRaw: skipRaw,
		cache: newPostingsCache(cacheBlocks),
	}, nil
}

// List 读取一个倒排列表（按块惰性解码，缓存最近一块）。
func (r *PostingsReader) List(info ListInfo) (*PostingList, error) {
	if info.SkipLen%skipEntrySize != 0 {
		return nil, fmt.Errorf("skip 区长度不合法: %d", info.SkipLen)
	}
	count := int(info.SkipLen) / skipEntrySize
	if int(info.SkipOff)+int(info.SkipLen) > len(r.skipRaw) {
		return nil, fmt.Errorf("skip 区越界")
	}
	entries := make([]skipEntry, 0, count)
	cum := make([]uint32, 0, count)
	var total uint32
	for i := 0; i < count; i++ {
		off := int(info.SkipOff) + i*skipEntrySize
		e := decodeSkipEntry(r.skipRaw[off : off+skipEntrySize])
		entries = append(entries, e)
		total += uint32(e.count)
		cum = append(cum, total)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("倒排列表为空")
	}
	return &PostingList{r: r, info: info, entries: entries, cum: cum, cacheBlock: -1}, nil
}

// PostingList 是一个按块惰性解码的倒排列表。
type PostingList struct {
	r            *PostingsReader
	info         ListInfo
	entries      []skipEntry
	cum          []uint32
	cacheBlock   int
	postings     []Posting
	positions    [][]Position
	cacheOffBase uint32
	posLoaded    bool
	posData      []byte
}

// Len 返回条目数。
func (l *PostingList) Len() int { return int(l.cum[len(l.cum)-1]) }

// At 返回第 i 条（i 从 0 开始）。
func (l *PostingList) At(i int) (Posting, error) {
	if err := l.loadFor(i); err != nil {
		return Posting{}, err
	}
	base := int(l.cacheOffBase)
	return l.postings[i-base], nil
}

// ForEach 按 docId 升序顺序遍历全部条目（块级顺序解码，用于打分扫描）。
// fn 返回 false 时提前终止。
func (l *PostingList) ForEach(fn func(p Posting) bool) error {
	for bi := range l.entries {
		e := l.entries[bi]
		block, err := l.r.blockAt(e.postOff)
		if err != nil {
			return err
		}
		for i := range block.entries {
			if !fn(block.entries[i]) {
				return nil
			}
		}
	}
	return nil
}

// blockAt 取解码后的倒排块（优先命中缓存）。
func (r *PostingsReader) blockAt(postOff uint32) (*postBlock, error) {
	if b, ok := r.cache.get(postOff); ok {
		return b, nil
	}
	h, err := r.readBlockHeader(postOff)
	if err != nil {
		return nil, err
	}
	docsLen := (int(h.count)*int(h.docBits) + 7) / 8
	tfLen := (int(h.count)*int(h.tfBits) + 7) / 8
	raw := make([]byte, postBlockHeaderSize+docsLen+tfLen)
	if _, err := r.post.ReadAt(raw, int64(postOff)); err != nil {
		return nil, fmt.Errorf("读取倒排块失败: %w", err)
	}
	deltas, err := UnpackBits(raw[postBlockHeaderSize:postBlockHeaderSize+docsLen], int(h.count), h.docBits)
	if err != nil {
		return nil, err
	}
	tfs, err := UnpackBits(raw[postBlockHeaderSize+docsLen:], int(h.count), h.tfBits)
	if err != nil {
		return nil, err
	}
	entries := make([]Posting, h.count)
	doc := h.firstDoc
	for i := 0; i < int(h.count); i++ {
		if i > 0 {
			doc += deltas[i]
		}
		entries[i] = Posting{LocalDocID: doc, TF: tfs[i]}
	}
	b := &postBlock{entries: entries}
	r.cache.put(postOff, b)
	return b, nil
}

// Positions 返回第 i 条的位置列表；positions=false 时返回 nil。
// 打分阶段不调用本方法，位置解码在此才发生（DESIGN §8.2）。
func (l *PostingList) Positions(i int) ([]Position, error) {
	if err := l.loadFor(i); err != nil {
		return nil, err
	}
	if !l.posLoaded {
		if err := l.loadPositions(); err != nil {
			return nil, err
		}
	}
	base := int(l.cacheOffBase)
	idx := i - base
	if idx < 0 || idx >= len(l.positions) {
		return nil, fmt.Errorf("位置下标越界: %d", i)
	}
	return l.positions[idx], nil
}

// loadPositions 解码当前块的全部位置（仅在需要位置时调用）。
func (l *PostingList) loadPositions() error {
	l.positions = make([][]Position, len(l.postings))
	if len(l.posData) == 0 {
		l.posLoaded = true
		return nil
	}
	off := 0
	for i := range l.postings {
		ps, err := decodePositions(l.posData, &off, l.postings[i].TF)
		if err != nil {
			return fmt.Errorf("解析第 %d 条位置失败: %w", i, err)
		}
		l.positions[i] = ps
	}
	if off != len(l.posData) {
		return fmt.Errorf("位置区有多余字节: %d/%d", off, len(l.posData))
	}
	l.posLoaded = true
	return nil
}

// FindDoc 在列表中定位 docId（用于 B 端点），返回全局下标。
func (l *PostingList) FindDoc(docID uint32) (int, bool, error) {
	bi := sort.Search(len(l.entries), func(i int) bool {
		return l.entries[i].lastDocID >= docID
	})
	if bi >= len(l.entries) {
		return 0, false, nil
	}
	if err := l.loadBlock(bi); err != nil {
		return 0, false, err
	}
	base := l.cacheOffBase
	lo := 0
	hi := len(l.postings) - 1
	idx := -1
	for lo <= hi {
		mid := (lo + hi) / 2
		if l.postings[mid].LocalDocID == docID {
			idx = mid
			break
		}
		if l.postings[mid].LocalDocID < docID {
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if idx < 0 {
		return 0, false, nil
	}
	return int(base) + idx, true, nil
}

func (l *PostingList) loadFor(i int) error {
	if i < 0 || i >= l.Len() {
		return fmt.Errorf("下标越界: %d/%d", i, l.Len())
	}
	bi := sort.Search(len(l.cum), func(k int) bool { return l.cum[k] > uint32(i) })
	return l.loadBlock(bi)
}

func (l *PostingList) loadBlock(bi int) error {
	if l.cacheBlock == bi {
		return nil
	}
	e := l.entries[bi]
	h, err := l.r.readBlockHeader(e.postOff)
	if err != nil {
		return err
	}
	if h.count != e.count || h.lastDocID != e.lastDocID {
		return fmt.Errorf("块头与 skip 不一致: block=%d", bi)
	}
	docsLen := (int(h.count)*int(h.docBits) + 7) / 8
	tfLen := (int(h.count)*int(h.tfBits) + 7) / 8
	raw := make([]byte, postBlockHeaderSize+docsLen+tfLen)
	if _, err := l.r.post.ReadAt(raw, int64(e.postOff)); err != nil {
		return fmt.Errorf("读取倒排块失败: %w", err)
	}
	deltas, err := UnpackBits(raw[postBlockHeaderSize:postBlockHeaderSize+docsLen], int(h.count), h.docBits)
	if err != nil {
		return err
	}
	tfs, err := UnpackBits(raw[postBlockHeaderSize+docsLen:], int(h.count), h.tfBits)
	if err != nil {
		return err
	}
	if len(deltas) > 0 && deltas[0] != 0 {
		return fmt.Errorf("块首 doc 增量应为 0: %d", deltas[0])
	}
	postings := make([]Posting, h.count)
	doc := h.firstDoc
	posCounts := make([]uint32, h.count)
	for i := 0; i < int(h.count); i++ {
		if i > 0 {
			doc += deltas[i]
		}
		postings[i] = Posting{LocalDocID: doc, TF: tfs[i]}
		posCounts[i] = tfs[i]
	}

	// 位置区：[u32 长度][数据]
	posLenBuf := make([]byte, 4)
	if _, err := l.r.pos.ReadAt(posLenBuf, int64(h.posOff)); err != nil {
		return fmt.Errorf("读取位置长度失败: %w", err)
	}
	posLen := binary.LittleEndian.Uint32(posLenBuf)
	posData := make([]byte, posLen)
	if posLen > 0 {
		if _, err := l.r.pos.ReadAt(posData, int64(h.posOff)+4); err != nil {
			return fmt.Errorf("读取位置数据失败: %w", err)
		}
	}
	// 位置区：[u32 长度][数据]。打分阶段不读取，留到 Positions() 时解码。
	l.cacheBlock = bi
	l.postings = postings
	l.cacheOffBase = l.cum[bi] - uint32(h.count)
	l.positions = nil
	l.posLoaded = false
	l.posData = nil
	if posLen > 0 {
		l.posData = posData
	}
	return nil
}

func (r *PostingsReader) readBlockHeader(postOff uint32) (blockHeader, error) {
	buf := make([]byte, postBlockHeaderSize)
	if _, err := r.post.ReadAt(buf, int64(postOff)); err != nil {
		return blockHeader{}, fmt.Errorf("读取倒排块头失败: %w", err)
	}
	return decodeBlockHeader(buf)
}

// Close 关闭文件。
func (r *PostingsReader) Close() error {
	err1 := r.post.Close()
	err2 := r.pos.Close()
	if err1 != nil {
		return err1
	}
	return err2
}
