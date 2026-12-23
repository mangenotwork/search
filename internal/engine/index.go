package engine

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/mangenotwork/search/internal/analysis"
	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
	"github.com/mangenotwork/search/internal/suggest"
)

var (
	// ErrIndexClosed 表示索引已关闭。
	ErrIndexClosed = errors.New("索引已关闭")
	// ErrDocNotFound 表示文档不存在或已删除。
	ErrDocNotFound = errors.New("文档不存在")
	// ErrInvalidArgument 表示调用参数不合法。
	ErrInvalidArgument = errors.New("参数不合法")
	// ErrAlreadyExists 表示资源已存在。
	ErrAlreadyExists = errors.New("已存在")
	// ErrIndexNotFound 表示索引不存在。
	ErrIndexNotFound = errors.New("索引不存在")
	// ErrConflict 表示并发操作冲突（如重建期间段被替换），调用方可重试。
	ErrConflict = errors.New("并发冲突")
)

const memSegmentID uint64 = 0 // 兼容旧值；实际内存表引用用 memIDBase 以上的 ID

type writeReq struct {
	kind byte // 'u' upsert / 'd' delete
	doc  segment.DocInput
	key  string
	resp chan writeResult
}

type writeResult struct {
	deleted bool
	err     error
}

// IndexStats 是索引统计。
type IndexStats struct {
	Name        string `json:"name"`
	Docs        uint32 `json:"docs"`
	LiveDocs    uint32 `json:"live_docs"`
	MemDocs     int    `json:"mem_docs"`
	MemLiveDocs int    `json:"mem_live_docs"`
	Segments    int    `json:"segments"`
	NextVersion uint64 `json:"next_version"`
	PendingWAL  int    `json:"pending_wal"`
}

// Index 是一个索引实例：段集合 + memtable + WAL + keymap。
type Index struct {
	cfg *config.Config
	log *slog.Logger

	name string
	dir  string

	mu            sync.RWMutex
	manifest      *Manifest
	fields        []segment.FieldSpec
	fieldByID     map[uint16]segment.FieldSpec
	fieldByName   map[string]segment.FieldSpec
	analyzers     map[uint16]analysis.Analyzer
	defaultFields []uint16
	fieldSnap     *fieldRegistry

	segments []*segment.SegmentReader
	segByID  map[uint64]*segment.SegmentReader
	mem      *memtable
	km       *keyMap

	wal        *walWriter
	walSeq     uint64
	pendingWAL []string

	nextVersion uint64
	nextSegID   uint64

	writeCh  chan writeReq
	stopCh   chan struct{}
	stopOnce sync.Once
	wg       sync.WaitGroup

	closed bool

	sgMu      sync.Mutex
	sg        *suggest.Snapshot
	sgBuilt   bool
	sgBuildAt time.Time
	sgDirty   atomic.Bool

	merger     *merger
	flushing   *memtable // 正在落段的内存表（可为 nil），对查询保持可见
	nextMem    uint64
	rebuilding atomic.Bool // 重建进行中：暂停后台合并，避免源段被换掉

	// 自动标签用的全库词频快照（TTL 缓存）。
	dfMu   sync.Mutex
	dfSnap *dfSnapshot

	// 聚合（facet/标签 TopN）结果缓存：代数在每次写入/重建后递增，旧缓存立即失效。
	aggGen     atomic.Uint64
	aggMu      sync.Mutex
	aggEntries map[string]*aggCacheEntry
	aggOrder   []string
}

// openIndex 读取 manifest、打开段、重建 keymap 并重放 WAL。
func openIndex(cfg *config.Config, log *slog.Logger, dir string) (*Index, error) {
	m, err := readManifest(dir)
	if err != nil {
		return nil, err
	}
	ix := &Index{
		cfg:         cfg,
		log:         log,
		name:        m.Name,
		dir:         dir,
		manifest:    m,
		fields:      m.Fields,
		fieldByID:   make(map[uint16]segment.FieldSpec, len(m.Fields)),
		fieldByName: make(map[string]segment.FieldSpec, len(m.Fields)),
		analyzers:   make(map[uint16]analysis.Analyzer, len(m.Fields)),
		fieldSnap:   newFieldRegistry(),
		segByID:     make(map[uint64]*segment.SegmentReader),
		mem:         newMemtable(memIDBase + 1),
		km:          newKeyMap(),
		nextVersion: m.NextVersion,
		nextSegID:   m.NextSegmentID,
		writeCh:     make(chan writeReq, 256),
		stopCh:      make(chan struct{}),
		aggEntries:  make(map[string]*aggCacheEntry),
	}
	for _, f := range m.Fields {
		ix.fieldByID[f.ID] = f
		ix.fieldByName[f.Name] = f
	}
	if len(m.DefaultFields) > 0 {
		for _, name := range m.DefaultFields {
			if spec, ok := ix.fieldByName[name]; ok && spec.Index {
				ix.defaultFields = append(ix.defaultFields, spec.ID)
			}
		}
	}
	if len(ix.defaultFields) == 0 {
		for _, f := range m.Fields {
			if f.Index {
				ix.defaultFields = append(ix.defaultFields, f.ID)
			}
		}
	}
	ix.refreshFieldRegistryLocked()
	for _, ms := range m.Segments {
		p := filepath.Join(dir, "segments", ms.Dir)
		r, err := segment.OpenSegment(p, cfg.Data.DocstoreCacheBytes, cfg.Search.PostingsCacheBlocks)
		if err != nil {
			ix.closeSegments()
			return nil, fmt.Errorf("打开段 %s 失败: %w", ms.Dir, err)
		}
		ix.segments = append(ix.segments, r)
		ix.segByID[r.Meta().ID] = r
	}

	// 从段重建 keymap：live → 正常条目；已删 → 墓碑（保留 version）。
	for _, r := range ix.segments {
		if err := r.Keys().ForEach(func(local uint32, key []byte, version uint64) error {
			k := string(key)
			entry := keyEntry{
				Ref:     segment.DocRef{SegmentID: r.Meta().ID, LocalDocID: local},
				Version: version,
				Deleted: !r.Live(local),
			}
			if old, ok := ix.km.Get(k); ok && old.Version > version {
				return nil
			}
			ix.km.Put(k, entry)
			return nil
		}); err != nil {
			ix.closeSegments()
			return nil, err
		}
	}

	walDir := filepath.Join(dir, "wal")
	if err := os.MkdirAll(walDir, 0o755); err != nil {
		ix.closeSegments()
		return nil, err
	}
	files, err := listWALFiles(walDir)
	if err != nil {
		ix.closeSegments()
		return nil, err
	}
	maxSeq := uint64(0)
	for _, f := range files {
		seq, err := walSequence(f)
		if err == nil && seq > maxSeq {
			maxSeq = seq
		}
		records, err := readWAL(f)
		if err != nil {
			ix.closeSegments()
			return nil, err
		}
		for _, rec := range records {
			if err := ix.replayRecord(rec); err != nil {
				ix.closeSegments()
				return nil, err
			}
		}
	}
	ix.pendingWAL = files

	ix.walSeq = maxSeq + 1
	walPath := filepath.Join(walDir, walFileName(ix.walSeq))
	ix.wal, err = newWALWriter(walPath, cfg.Data.Sync)
	if err != nil {
		ix.closeSegments()
		return nil, err
	}
	ix.wg.Add(1)
	go ix.writerLoop()
	ix.merger = newMerger(ix)
	// 启动时同步加载默认字段的分析器：gse 词典约 200 MB，首次加载耗时可接近 1 秒。
	// 放在启动阶段（可预期）比留到首个查询（表现为首查 1 秒）更好。
	for _, id := range ix.defaultFields {
		if _, err := ix.analyzerFor(id); err != nil {
			ix.log.Warn("预加载分析器失败", "index", ix.name, "field", id, "err", err)
		}
	}
	// 启动后在后台预热热点词的倒排块，降低冷启动首个查询延迟。
	if cfg.Search.WarmupTerms > 0 && len(ix.segments) > 0 {
		ix.WarmupAsync(cfg.Search.WarmupTerms, 2*time.Minute)
	}
	return ix, nil
}

func walSequence(path string) (uint64, error) {
	base := strings.TrimSuffix(filepath.Base(path), ".log")
	return strconv.ParseUint(base, 10, 64)
}

func (ix *Index) replayRecord(rec walRecord) error {
	switch rec.Op {
	case opUpsert:
		u, err := decodeUpsert(rec.Payload)
		if err != nil {
			return fmt.Errorf("解析 upsert WAL 失败: %w", err)
		}
		if old, ok := ix.km.Get(u.Key); ok && old.Version >= u.Version {
			return nil
		} else if ok {
			ix.clearLive(old)
		}
		doc := segment.DocInput{
			Key: u.Key, URL: u.URL, Version: u.Version,
			OrderInt: u.OrderInt, Timestamp: u.Timestamp, Fields: u.Fields,
		}
		local := ix.mem.Add(&doc)
		ix.km.Put(u.Key, keyEntry{Ref: segment.DocRef{SegmentID: ix.mem.id, LocalDocID: local}, Version: u.Version})
		if u.Version >= ix.nextVersion {
			ix.nextVersion = u.Version + 1
		}
	case opDelete:
		d, err := decodeDelete(rec.Payload)
		if err != nil {
			return fmt.Errorf("解析 delete WAL 失败: %w", err)
		}
		if old, ok := ix.km.Get(d.Key); ok {
			if old.Version >= d.Version {
				return nil
			}
			ix.clearLive(old)
		}
		ix.km.Put(d.Key, keyEntry{Version: d.Version, Deleted: true})
		if d.Version >= ix.nextVersion {
			ix.nextVersion = d.Version + 1
		}
	default:
		return fmt.Errorf("未知 WAL 操作: %d", rec.Op)
	}
	return nil
}

func (ix *Index) clearLive(e keyEntry) {
	if e.Deleted {
		return
	}
	if isMemID(e.Ref.SegmentID) {
		ix.mem.Clear(e.Ref.LocalDocID)
		return
	}
	if r, ok := ix.segByID[e.Ref.SegmentID]; ok {
		r.MarkDeleted(e.Ref.LocalDocID)
	}
}

func (ix *Index) writerLoop() {
	defer ix.wg.Done()
	for {
		select {
		case <-ix.stopCh:
			return
		case req := <-ix.writeCh:
			batch := []writeReq{req}
		drain:
			for len(batch) < 256 {
				select {
				case r := <-ix.writeCh:
					batch = append(batch, r)
				default:
					break drain
				}
			}

			ix.mu.Lock()
			for _, r := range batch {
				var res writeResult
				switch r.kind {
				case 'u':
					res.err = ix.applyUpsertLocked(&r.doc)
				case 'd':
					res.deleted, res.err = ix.applyDeleteLocked(r.key)
				default:
					res.err = fmt.Errorf("未知写操作: %d", r.kind)
				}
				r.resp <- res
			}
			needFlush := ix.mem.Count() >= ix.cfg.Data.SegmentDocs || ix.mem.Bytes() >= ix.cfg.Data.MemtableBytes
			ix.mu.Unlock()

			if len(batch) > 0 {
				ix.sgDirty.Store(true)
			}
			if needFlush {
				if err := ix.Flush(); err != nil {
					ix.log.Error("自动 flush 失败", "index", ix.name, "err", err)
				}
			}
		}
	}
}

func (ix *Index) applyUpsertLocked(doc *segment.DocInput) error {
	version := ix.nextVersion
	ix.nextVersion++

	u := walUpsert{
		Key: doc.Key, URL: doc.URL, Version: version,
		OrderInt: doc.OrderInt, Timestamp: doc.Timestamp, Fields: doc.Fields,
	}
	payload, err := encodeUpsert(u)
	if err != nil {
		return err
	}
	if err := ix.wal.append(opUpsert, payload); err != nil {
		return err
	}
	old, hasOld := ix.km.Get(doc.Key)
	if hasOld {
		ix.clearLive(old)
	}
	doc.Version = version
	local := ix.mem.Add(doc)
	ix.km.Put(doc.Key, keyEntry{
		Ref:     segment.DocRef{SegmentID: ix.mem.id, LocalDocID: local},
		Version: version,
	})
	// 文档内容（含 auto_tags）变化 → 聚合缓存全部失效。
	ix.aggGen.Add(1)
	return nil
}

func (ix *Index) applyDeleteLocked(key string) (bool, error) {
	old, ok := ix.km.Get(key)
	if !ok || old.Deleted {
		return false, nil
	}
	version := ix.nextVersion
	ix.nextVersion++
	payload, err := encodeDelete(walDelete{Key: key, Version: version})
	if err != nil {
		return false, err
	}
	if err := ix.wal.append(opDelete, payload); err != nil {
		return false, err
	}
	ix.clearLive(old)
	ix.km.Put(key, keyEntry{Version: version, Deleted: true})
	ix.aggGen.Add(1)
	return true, nil
}

// Upsert 写入/覆盖一篇文档（同 key 全量替换）。
func (ix *Index) Upsert(doc segment.DocInput) error {
	res, err := ix.submit(writeReq{kind: 'u', doc: doc})
	if err != nil {
		return err
	}
	return res.err
}

// Delete 删除一篇文档；返回是否真的删除了。
func (ix *Index) Delete(key string) (bool, error) {
	res, err := ix.submit(writeReq{kind: 'd', key: key})
	if err != nil {
		return false, err
	}
	return res.deleted, res.err
}

func (ix *Index) submit(req writeReq) (writeResult, error) {
	ix.mu.Lock()
	closed := ix.closed
	ix.mu.Unlock()
	if closed {
		return writeResult{}, ErrIndexClosed
	}
	req.resp = make(chan writeResult, 1)
	select {
	case ix.writeCh <- req:
	case <-ix.stopCh:
		return writeResult{}, ErrIndexClosed
	}
	select {
	case res := <-req.resp:
		return res, nil
	case <-ix.stopCh:
		return writeResult{}, ErrIndexClosed
	}
}

// Flush 把当前 memtable 落成段。
func (ix *Index) Flush() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.flushLocked()
}

func (ix *Index) base() uint32 {
	var base uint32
	for _, s := range ix.segments {
		base += s.Meta().MaxDoc
	}
	return base
}

func (ix *Index) flushLocked() error {
	if ix.closed {
		return ErrIndexClosed
	}
	docs, live := ix.mem.Snapshot()
	if len(docs) == 0 {
		return nil
	}

	segID := ix.nextSegID
	base := ix.base()
	input := &segment.SegmentInput{
		ID:        segID,
		Base:      base,
		CreatedAt: time.Now().Unix(),
		Fields:    ix.fields,
		Docs:      docs,
	}
	for i := range input.Docs {
		input.Docs[i].Deleted = !live[i]
	}

	// 先构建并发布段；失败时旧 memtable/WAL 保持不变。
	tmpRoot := filepath.Join(ix.dir, ".tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(tmpRoot, "seg-*")
	if err != nil {
		return err
	}
	meta, err := segment.BuildSegment(tmp, input)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("构建段失败: %w", err)
	}
	dirName := fmt.Sprintf("seg_%06d", segID)
	finalDir := filepath.Join(ix.dir, "segments", dirName)
	if err := segment.PublishSegment(tmp, finalDir); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("发布段失败: %w", err)
	}
	reader, err := segment.OpenSegment(finalDir, ix.cfg.Data.DocstoreCacheBytes, ix.cfg.Search.PostingsCacheBlocks)
	if err != nil {
		return fmt.Errorf("打开新段失败: %w", err)
	}
	_ = meta

	// 切换 memtable 与 WAL。
	oldWAL := ix.wal
	ix.walSeq++
	newWAL, err := newWALWriter(filepath.Join(ix.dir, "wal", walFileName(ix.walSeq)), ix.cfg.Data.Sync)
	if err != nil {
		_ = reader.Close()
		return err
	}
	ix.wal = newWAL
	ix.mem = newMemtable(ix.nextMemID())
	ix.pendingWAL = append(ix.pendingWAL, oldWAL.path)
	if err := oldWAL.close(); err != nil {
		ix.log.Warn("关闭旧 WAL 失败", "err", err)
	}

	// 持久化所有段的 live 位图（旧段可能有删除）。
	for _, s := range ix.segments {
		if err := s.Persist(); err != nil {
			return fmt.Errorf("持久化段失败: %w", err)
		}
	}
	ix.segments = append(ix.segments, reader)
	ix.segByID[segID] = reader
	ix.nextSegID = segID + 1

	// 更新 keymap：旧 memtable 中存活文档指向新段。
	for local := range docs {
		if !live[local] {
			continue
		}
		doc := docs[local]
		ix.km.Put(doc.Key, keyEntry{
			Ref:     segment.DocRef{SegmentID: segID, LocalDocID: uint32(local)},
			Version: doc.Version,
		})
	}

	ix.manifest.NextSegmentID = ix.nextSegID
	ix.manifest.NextVersion = ix.nextVersion
	ix.manifest.Segments = ix.manifestSegments()
	if err := writeManifest(ix.dir, ix.manifest); err != nil {
		return fmt.Errorf("写 manifest 失败: %w", err)
	}
	for _, p := range ix.pendingWAL {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			ix.log.Warn("删除旧 WAL 失败", "path", p, "err", err)
		}
	}
	ix.pendingWAL = nil
	if len(ix.segments) > ix.cfg.Data.MergeFactor {
		ix.ScheduleMerge()
	}
	return nil
}

func (ix *Index) manifestSegments() []manifestSegment {
	out := make([]manifestSegment, 0, len(ix.segments))
	var base uint32
	for _, s := range ix.segments {
		m := s.Meta()
		out = append(out, manifestSegment{
			ID:       m.ID,
			Dir:      fmt.Sprintf("seg_%06d", m.ID),
			Base:     base,
			MaxDoc:   m.MaxDoc,
			LiveDocs: m.LiveDocs,
		})
		base += m.MaxDoc
	}
	return out
}

// reserveSegmentID 预留一个段 ID，避免后台合并与手动合并撞号。
func (ix *Index) reserveSegmentID() uint64 {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.reserveSegmentIDLocked()
}

// nextMemID 分配新的内存表 ID。
func (ix *Index) nextMemID() uint64 {
	ix.nextMem++
	return memIDBase + ix.nextMem
}

// memtableByID 按 ID 查找内存表（含正在落段的那张）。
func (ix *Index) memtableByID(id uint64) *memtable {
	if ix.mem != nil && ix.mem.id == id {
		return ix.mem
	}
	if ix.flushing != nil && ix.flushing.id == id {
		return ix.flushing
	}
	return nil
}

// allMemtables 返回对查询可见的内存表（当前 + 落段中）。
func (ix *Index) allMemtables() []*memtable {
	out := make([]*memtable, 0, 2)
	if ix.flushing != nil {
		out = append(out, ix.flushing)
	}
	if ix.mem != nil {
		out = append(out, ix.mem)
	}
	return out
}

// GetDoc 按 key 读取 stored 文档。
func (ix *Index) GetDoc(key string) (*segment.StoredDoc, error) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	e, ok := ix.km.Get(key)
	if !ok || e.Deleted {
		return nil, ErrDocNotFound
	}
	if isMemID(e.Ref.SegmentID) {
		doc, ok := ix.mem.Doc(e.Ref.LocalDocID)
		if !ok || !ix.mem.Live(e.Ref.LocalDocID) {
			return nil, ErrDocNotFound
		}
		return ix.storedFromInput(&doc), nil
	}
	r, ok := ix.segByID[e.Ref.SegmentID]
	if !ok || !r.Live(e.Ref.LocalDocID) {
		return nil, ErrDocNotFound
	}
	return r.Doc(e.Ref.LocalDocID)
}

func (ix *Index) storedFromInput(doc *segment.DocInput) *segment.StoredDoc {
	out := &segment.StoredDoc{Key: doc.Key, URL: doc.URL, Fields: map[string][]string{}}
	for _, fi := range doc.Fields {
		spec, ok := ix.fieldByID[fi.FieldID]
		if !ok || !spec.Store || len(fi.Values) == 0 {
			continue
		}
		out.Fields[spec.Name] = append([]string(nil), fi.Values...)
	}
	if len(out.Fields) == 0 {
		out.Fields = nil
	}
	return out
}

// Version 返回 key 当前版本（含墓碑）。
func (ix *Index) Version(key string) (uint64, bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.km.Get(key)
	return e.Version, ok
}

// Live 返回 key 是否存活。
func (ix *Index) Live(key string) bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	e, ok := ix.km.Get(key)
	return ok && !e.Deleted
}

// Stats 返回索引统计。
func (ix *Index) Stats() IndexStats {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	var docs, live uint32
	for _, s := range ix.segments {
		docs += s.Meta().MaxDoc
		live += s.LiveCount()
	}
	return IndexStats{
		Name:        ix.name,
		Docs:        docs + uint32(ix.mem.Count()),
		LiveDocs:    live + uint32(ix.mem.LiveCount()),
		MemDocs:     ix.mem.Count(),
		MemLiveDocs: ix.mem.LiveCount(),
		Segments:    len(ix.segments),
		NextVersion: ix.nextVersion,
		PendingWAL:  len(ix.pendingWAL),
	}
}

// Dir 返回索引目录。
func (ix *Index) Dir() string { return ix.dir }

// Name 返回索引名。
func (ix *Index) Name() string { return ix.name }

func (ix *Index) closeSegments() {
	for _, s := range ix.segments {
		_ = s.Close()
	}
	ix.segments = nil
	ix.segByID = map[uint64]*segment.SegmentReader{}
}

// Close 停止写协程、flush、持久化并关闭资源。
func (ix *Index) Close() error {
	ix.stopOnce.Do(func() {
		close(ix.stopCh)
		ix.wg.Wait()
	})
	if ix.merger != nil {
		ix.merger.Wait()
	}

	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return nil
	}

	if err := ix.flushLocked(); err != nil {
		ix.log.Error("关闭时 flush 失败", "index", ix.name, "err", err)
	}
	for _, s := range ix.segments {
		if err := s.Persist(); err != nil {
			ix.log.Error("关闭时持久化段失败", "err", err)
		}
	}
	ix.manifest.NextVersion = ix.nextVersion
	ix.manifest.NextSegmentID = ix.nextSegID
	ix.manifest.Segments = ix.manifestSegments()
	if err := writeManifest(ix.dir, ix.manifest); err != nil {
		ix.log.Error("关闭时写 manifest 失败", "err", err)
	}

	// memtable 已为空时，剩余 WAL 记录必然已持久化或被跳过，可安全清理。
	if ix.mem.Count() == 0 {
		for _, p := range ix.pendingWAL {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				ix.log.Warn("清理 WAL 失败", "path", p, "err", err)
			}
		}
		ix.pendingWAL = nil
	}

	if ix.wal != nil {
		walPath := ix.wal.path
		_ = ix.wal.close()
		if info, err := os.Stat(walPath); err == nil && info.Size() == 0 {
			_ = os.Remove(walPath)
		}
	}
	ix.closeSegments()
	ix.closed = true
	return nil
}
