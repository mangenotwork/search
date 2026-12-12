package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// merger 在后台执行合并，避免阻塞查询与写入：
//   - 构建阶段（读源段、写新段）不持索引锁，查询正常进行；
//   - 仅在「切换段集合 + 更新 keymap + 提交 manifest」瞬间持写锁；
//   - 同一时刻只允许一个合并任务（IO 串行化）。
type merger struct {
	ix      *Index
	mu      sync.Mutex
	running bool
	doneCh  chan struct{}
	lastErr error
	lastAt  time.Time
}

func newMerger(ix *Index) *merger { return &merger{ix: ix} }

// ScheduleMerge 触发后台合并（已有任务在跑则忽略）。
func (ix *Index) ScheduleMerge() {
	if ix.merger != nil {
		ix.merger.schedule()
	}
}

func (m *merger) schedule() {
	m.mu.Lock()
	if m.running {
		m.mu.Unlock()
		return
	}
	m.running = true
	m.doneCh = make(chan struct{})
	done := m.doneCh
	m.mu.Unlock()

	go func() {
		defer func() {
			m.mu.Lock()
			m.running = false
			m.lastAt = time.Now()
			close(done)
			m.mu.Unlock()
		}()
		for {
			more, err := m.run()
			if err != nil {
				m.mu.Lock()
				m.lastErr = err
				m.mu.Unlock()
				m.ix.log.Warn("后台合并失败", "index", m.ix.name, "err", err)
				return
			}
			if !more {
				return
			}
		}
	}()
}

// Wait 等待当前后台合并结束。
func (m *merger) Wait() {
	m.mu.Lock()
	if !m.running {
		m.mu.Unlock()
		return
	}
	done := m.doneCh
	m.mu.Unlock()
	<-done
}

// LastError 返回最近一次合并错误。
func (m *merger) LastError() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.lastErr
}

// run 执行一次合并；返回是否还需要继续合并。
func (m *merger) run() (bool, error) {
	ix := m.ix
	if ix.rebuilding.Load() {
		return false, nil
	}

	// 阶段 1（短写锁）：快照选段信息并预留段 ID。
	ix.mu.Lock()
	if ix.closed {
		ix.mu.Unlock()
		return false, nil
	}
	if ix.rebuilding.Load() {
		ix.mu.Unlock()
		return false, nil
	}
	if !ix.needsMerge() {
		ix.mu.Unlock()
		return false, nil
	}
	sources, remaining := ix.pickMergeSourcesLocked(ix.cfg.Data.MergeFactor)
	if len(sources) < 2 {
		ix.mu.Unlock()
		return false, nil
	}
	fields := append([]segment.FieldSpec(nil), ix.fields...)
	fieldByName := make(map[string]segment.FieldSpec, len(ix.fieldByName))
	for k, v := range ix.fieldByName {
		fieldByName[k] = v
	}
	base := sumMaxDoc(remaining)
	segID := ix.reserveSegmentIDLocked()
	ix.mu.Unlock()

	// 阶段 2（无锁）：读取源段、构建新段。
	input, err := buildMergedInput(fields, fieldByName, sources, segID, base)
	if err != nil {
		return false, fmt.Errorf("读取源段失败: %w", err)
	}
	dedupeByKeyVersion(input, func(key string) (uint64, bool) {
		ix.mu.RLock()
		defer ix.mu.RUnlock()
		e, ok := ix.km.Get(key)
		return e.Version, ok && !e.Deleted
	})

	tmpRoot := filepath.Join(ix.dir, ".tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return false, err
	}
	tmp, err := os.MkdirTemp(tmpRoot, "merge-*")
	if err != nil {
		return false, err
	}
	if _, err := segment.BuildSegment(tmp, input); err != nil {
		_ = os.RemoveAll(tmp)
		return false, fmt.Errorf("构建合并段失败: %w", err)
	}
	dirName := fmt.Sprintf("seg_%06d", segID)
	finalDir := filepath.Join(ix.dir, "segments", dirName)
	if err := segment.PublishSegment(tmp, finalDir); err != nil {
		_ = os.RemoveAll(tmp)
		return false, fmt.Errorf("发布合并段失败: %w", err)
	}
	reader, err := segment.OpenSegment(finalDir, ix.cfg.Data.DocstoreCacheBytes, ix.cfg.Search.PostingsCacheBlocks)
	if err != nil {
		return false, fmt.Errorf("打开合并段失败: %w", err)
	}

	// 阶段 3（短临界区）：确认源段仍在，切换并提交。
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		_ = reader.Close()
		_ = os.RemoveAll(finalDir)
		return false, nil
	}
	for _, src := range sources {
		still := false
		for _, cur := range ix.segments {
			if cur == src {
				still = true
				break
			}
		}
		if !still {
			_ = reader.Close()
			_ = os.RemoveAll(finalDir)
			ix.log.Info("合并结果因段集合变化被丢弃", "index", ix.name, "seg", segID)
			return false, nil
		}
	}

	sourceIDs := make(map[uint64]struct{}, len(sources))
	for _, s := range sources {
		sourceIDs[s.Meta().ID] = struct{}{}
	}
	newRemaining := make([]*segment.SegmentReader, 0, len(ix.segments)-len(sources)+1)
	for _, cur := range ix.segments {
		if _, isSource := sourceIDs[cur.Meta().ID]; isSource {
			continue
		}
		newRemaining = append(newRemaining, cur)
	}
	ix.segments = append(newRemaining, reader)
	ix.segByID[segID] = reader

	for newLocal := range input.Docs {
		doc := &input.Docs[newLocal]
		if doc.Deleted {
			continue
		}
		if e, ok := ix.km.Get(doc.Key); ok && !e.Deleted {
			if _, inSource := sourceIDs[e.Ref.SegmentID]; inSource {
				ix.km.Put(doc.Key, keyEntry{
					Ref:     segment.DocRef{SegmentID: segID, LocalDocID: uint32(newLocal)},
					Version: doc.Version,
				})
			}
		}
	}
	for _, s := range sources {
		delete(ix.segByID, s.Meta().ID)
	}
	if err := ix.writeManifestLocked(); err != nil {
		return false, err
	}
	for _, s := range sources {
		oldDir := filepath.Join(ix.dir, "segments", fmt.Sprintf("seg_%06d", s.Meta().ID))
		_ = s.Close()
		if err := os.RemoveAll(oldDir); err != nil {
			ix.log.Warn("删除旧段失败", "dir", oldDir, "err", err)
		}
	}
	return ix.needsMerge(), nil
}

// buildMergedInput 在不持锁的情况下读取源段并构造新段输入。
func buildMergedInput(fields []segment.FieldSpec, fieldByName map[string]segment.FieldSpec, sources []*segment.SegmentReader, segID uint64, base uint32) (*segment.SegmentInput, error) {
	var totalDocs int
	for _, s := range sources {
		totalDocs += int(s.Meta().MaxDoc)
	}
	input := &segment.SegmentInput{
		ID: segID, Base: base, CreatedAt: time.Now().Unix(),
		Fields: fields, Docs: make([]segment.DocInput, 0, totalDocs),
	}

	mapping := make(map[uint64][]int32, len(sources))
	for _, s := range sources {
		byLocal := make([]int32, s.Meta().MaxDoc)
		for i := range byLocal {
			byLocal[i] = -1
		}
		mapping[s.Meta().ID] = byLocal
		for local := uint32(0); local < s.Meta().MaxDoc; local++ {
			if !s.Live(local) {
				continue
			}
			dm, err := s.DocMeta(local)
			if err != nil {
				return nil, err
			}
			key, _ := s.Key(local)
			stored, err := s.Doc(local)
			if err != nil {
				return nil, fmt.Errorf("读取段 %d 文档 %d 失败: %w", s.Meta().ID, local, err)
			}
			doc := segment.DocInput{
				Key: key, URL: stored.URL, OrderInt: dm.OrderInt,
				Timestamp: dm.Timestamp, Version: dm.Version,
			}
			for _, name := range sortedKeys(stored.Fields) {
				spec, ok := fieldByName[name]
				if !ok || !spec.Store {
					continue
				}
				doc.Fields = append(doc.Fields, segment.FieldInput{
					FieldID: spec.ID, Values: append([]string(nil), stored.Fields[name]...),
				})
			}
			byLocal[local] = int32(len(input.Docs))
			input.Docs = append(input.Docs, doc)
		}
	}

	termsByField := make(map[uint16]map[int]*segment.FieldInput)
	for _, s := range sources {
		err := s.Terms().Iterate(func(info *segment.TermInfo) error {
			for _, f := range info.Fields {
				list, err := s.Postings().List(segment.ListInfo{
					PostOff: f.PostOff, PostLen: f.PostLen,
					SkipOff: f.SkipOff, SkipLen: f.SkipLen, MaxTF: f.MaxTF,
				})
				if err != nil {
					return err
				}
				for i := 0; i < list.Len(); i++ {
					p, err := list.At(i)
					if err != nil {
						return err
					}
					if !s.Live(p.LocalDocID) {
						continue
					}
					dst := mapping[s.Meta().ID][p.LocalDocID]
					if dst < 0 {
						continue
					}
					positions, err := list.Positions(i)
					if err != nil {
						return err
					}
					if termsByField[f.FieldID] == nil {
						termsByField[f.FieldID] = make(map[int]*segment.FieldInput)
					}
					fi := termsByField[f.FieldID][int(dst)]
					if fi == nil {
						fi = &segment.FieldInput{FieldID: f.FieldID}
						termsByField[f.FieldID][int(dst)] = fi
					}
					for _, position := range positions {
						fi.Terms = append(fi.Terms, segment.TermInput{
							Text: info.Term, ValueIdx: position.ValueIdx,
							Ordinal: position.Ordinal, StartRune: position.StartRune,
						})
					}
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	for docIdx := range input.Docs {
		doc := &input.Docs[docIdx]
		fieldMap := make(map[uint16]*segment.FieldInput, len(doc.Fields)+4)
		for _, fi := range doc.Fields {
			fi := fi
			fieldMap[fi.FieldID] = &fi
		}
		for fieldID, byDoc := range termsByField {
			if termFI := byDoc[docIdx]; termFI != nil {
				if existing := fieldMap[fieldID]; existing != nil {
					existing.Terms = termFI.Terms
				} else {
					fieldMap[fieldID] = termFI
				}
				delete(byDoc, docIdx)
			}
		}
		fieldList := make([]segment.FieldInput, 0, len(fieldMap))
		for _, fi := range fieldMap {
			fieldList = append(fieldList, *fi)
		}
		sortFieldInputs(fieldList)
		doc.Fields = fieldList
	}
	return input, nil
}

func sortFieldInputs(list []segment.FieldInput) {
	for i := 1; i < len(list); i++ {
		for j := i; j > 0 && list[j].FieldID < list[j-1].FieldID; j-- {
			list[j], list[j-1] = list[j-1], list[j]
		}
	}
}

// dedupeByKeyVersion 保证合并结果中每个 key 最多一份存活文档：
// 若 keymap 记录的当前版本不同（更新或已删除），则丢弃本次合并到的副本。
func dedupeByKeyVersion(input *segment.SegmentInput, current func(key string) (uint64, bool)) {
	seen := make(map[string]struct{}, len(input.Docs))
	for i := range input.Docs {
		doc := &input.Docs[i]
		if doc.Deleted {
			continue
		}
		want, live := current(doc.Key)
		if !live || want != doc.Version {
			doc.Deleted = true
			continue
		}
		if _, dup := seen[doc.Key]; dup {
			doc.Deleted = true
			continue
		}
		seen[doc.Key] = struct{}{}
	}
}
