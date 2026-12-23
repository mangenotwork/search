package engine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// Rebuild 原地重建索引：按 stored 原文重新分析，生成单个新段。
//
// 在线重建：重活（读原文、重分析、构建段文件）全部在锁外完成，
// 只有最后的「切换段集」持写锁，因此重建期间查询与写入都不受影响（T6.5）。
// 切换时按 version 校验：重建期间被改写/删除的文档不会被旧数据覆盖。
// 重建期间后台合并被暂停；若源段仍被替换，返回 ErrConflict 并自动重试一次。
func (ix *Index) Rebuild() error {
	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		err := ix.rebuildOnce()
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrConflict) {
			return err
		}
		lastErr = err
		ix.log.Warn("重建遇到并发冲突，重试", "index", ix.name, "attempt", attempt+1)
	}
	return lastErr
}

func (ix *Index) rebuildOnce() error {
	if err := ix.CheckRebuildable(); err != nil {
		return err
	}
	// 重建期间暂停后台合并，避免源段被替换。
	ix.rebuilding.Store(true)
	defer ix.rebuilding.Store(false)

	// 0) 先把内存表落段：否则「只在内存里的文档」不会被重建，
	// 重建会变成空操作（曾因漏掉这一步导致 430 篇全在内存时 rebuild 返回成功但没产出段）。
	// 落段本身只需一次写锁，随后所有重活都在锁外。
	ix.mu.Lock()
	if ix.closed {
		ix.mu.Unlock()
		return ErrIndexClosed
	}
	if err := ix.flushLocked(); err != nil {
		ix.mu.Unlock()
		return err
	}
	ix.mu.Unlock()

	// 1) 短锁快照：源段、字段、version 基线。
	ix.mu.RLock()
	if ix.closed {
		ix.mu.RUnlock()
		return ErrIndexClosed
	}
	srcSegs := append([]*segment.SegmentReader(nil), ix.segments...)
	fields := append([]segment.FieldSpec(nil), ix.fields...)
	fieldByName := make(map[string]segment.FieldSpec, len(ix.fieldByName))
	for k, v := range ix.fieldByName {
		fieldByName[k] = v
	}
	baseVersion := ix.nextVersion
	ix.mu.RUnlock()

	if len(srcSegs) == 0 {
		return nil
	}

	// 2) 锁外读取原文（段不可变）。只重建已有段：
	// memtable 里的文档本来就在内存且是新鲜的，重建期间落段后会进入新段，
	// 把它们也塞进重建段会造成重复计数。
	type rebuildDoc struct {
		doc     Document
		version uint64
	}
	items := make([]rebuildDoc, 0, 1024)
	for _, r := range srcSegs {
		for local := uint32(0); local < r.Meta().MaxDoc; local++ {
			if !r.Live(local) {
				continue
			}
			stored, err := r.Doc(local)
			if err != nil {
				return err
			}
			dm, err := r.DocMeta(local)
			if err != nil {
				return err
			}
			items = append(items, rebuildDoc{
				doc: Document{
					Key: stored.Key, URL: stored.URL,
					OrderInt: dm.OrderInt, Timestamp: dm.Timestamp,
					Fields: stored.Fields,
				},
				version: dm.Version,
			})
		}
	}
	// 按 key 排序保证重建段内布局稳定（version 必须跟着一起排）。
	sort.Slice(items, func(i, j int) bool { return items[i].doc.Key < items[j].doc.Key })

	// 3) 锁外重分析并构建新段。
	inputs := make([]segment.DocInput, 0, len(items))
	for i := range items {
		input, err := ix.buildDocInput(&items[i].doc, fieldByName)
		if err != nil {
			return err
		}
		input.Version = items[i].version
		// 重建时按当前语料重新抽取标签（自动标签依赖全库 df，重建即"重算"）。
		ix.appendAutoTags(input, fieldByName)
		inputs = append(inputs, *input)
	}
	segID := ix.reserveSegmentID()
	newInput := &segment.SegmentInput{
		ID: segID, Base: 0, CreatedAt: time.Now().Unix(),
		Fields: fields, Docs: inputs,
	}
	tmpRoot := filepath.Join(ix.dir, ".tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(tmpRoot, "rebuild-*")
	if err != nil {
		return err
	}
	if _, err := segment.BuildSegment(tmp, newInput); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("重建段构建失败: %w", err)
	}
	dirName := fmt.Sprintf("seg_%06d", segID)
	finalDir := filepath.Join(ix.dir, "segments", dirName)
	if err := segment.PublishSegment(tmp, finalDir); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("发布重建段失败: %w", err)
	}
	reader, err := segment.OpenSegment(finalDir, ix.cfg.Data.DocstoreCacheBytes, ix.cfg.Search.PostingsCacheBlocks)
	if err != nil {
		return fmt.Errorf("打开重建段失败: %w", err)
	}

	// 4) 短锁切换：只替换来源段，保留重建期间新增的段。
	ix.mu.Lock()
	if ix.closed {
		ix.mu.Unlock()
		_ = reader.Close()
		return ErrIndexClosed
	}
	// 重建期间 memtable 可能已被落段/替换；此时其内容已在新增段中，
	// 但为避免丢失重建期间的新写入，只把「快照来源段」替换掉。
	replaced := make(map[uint64]struct{}, len(srcSegs))
	for _, s := range srcSegs {
		replaced[s.Meta().ID] = struct{}{}
	}
	// 源段必须仍然全部存在（期间被合并/删除则本次重建结果失效，丢弃重试）。
	for _, s := range srcSegs {
		found := false
		for _, cur := range ix.segments {
			if cur.Meta().ID == s.Meta().ID {
				found = true
				break
			}
		}
		if !found {
			ix.mu.Unlock()
			_ = reader.Close()
			_ = os.RemoveAll(finalDir)
			return fmt.Errorf("%w: 重建期间源段被替换，请重试", ErrConflict)
		}
	}
	kept := make([]*segment.SegmentReader, 0, len(ix.segments)+1)
	for _, s := range ix.segments {
		if _, ok := replaced[s.Meta().ID]; !ok {
			kept = append(kept, s)
		}
	}
	kept = append(kept, reader)

	// 以 keymap 为真相源：仅当文档仍指向被替换的源段、且版本未被后续写入超越时才改指向。
	applied := 0
	for i := range inputs {
		key := inputs[i].Key
		e, ok := ix.km.Get(key)
		if !ok {
			reader.MarkDeleted(uint32(i))
			continue
		}
		if _, still := replaced[e.Ref.SegmentID]; !still {
			// 重建期间已迁到新段或仍在内存表：保留新位置，重建段里这份作废。
			reader.MarkDeleted(uint32(i))
			continue
		}
		if e.Version != inputs[i].Version || e.Deleted {
			reader.MarkDeleted(uint32(i))
			continue
		}
		ix.km.Put(key, keyEntry{
			Ref:     segment.DocRef{SegmentID: segID, LocalDocID: uint32(i)},
			Version: inputs[i].Version,
		})
		applied++
	}
	ungroupedSegments := ix.segments
	ix.segments = kept
	ix.segByID[segID] = reader
	// 重建会按当前语料重新抽取 auto_tags，聚合缓存必须失效。
	ix.aggGen.Add(1)
	if err := reader.Persist(); err != nil {
		ix.log.Warn("持久化重建段 live 位图失败", "err", err)
	}
	if err := ix.writeManifestLocked(); err != nil {
		ix.mu.Unlock()
		return fmt.Errorf("重建后写 manifest 失败: %w", err)
	}
	nextVersion := ix.nextVersion
	ix.mu.Unlock()

	// 5) 锁外清理被替换的旧段目录（保留非来源段）。
	for _, s := range ungroupedSegments {
		if _, ok := replaced[s.Meta().ID]; !ok {
			continue
		}
		oldDir := filepath.Join(ix.dir, "segments", fmt.Sprintf("seg_%06d", s.Meta().ID))
		_ = s.Close()
		if err := os.RemoveAll(oldDir); err != nil && !os.IsNotExist(err) {
			ix.log.Warn("重建后删除旧段失败", "dir", oldDir, "err", err)
		}
	}
	if ix.merger != nil {
		ix.ScheduleMerge()
	}
	ix.log.Info("重建完成", "index", ix.name, "docs", applied,
		"replaced_segments", len(srcSegs), "base_version", baseVersion, "next_version", nextVersion)
	return nil
}

// CheckRebuildable 校验字段是否都存储了原文（重建依赖 stored 字段）。
func (ix *Index) CheckRebuildable() error {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	for _, f := range ix.fields {
		if f.Index && !f.Store {
			return fmt.Errorf("%w: 字段 %s 未存储，无法重建（需 stored=true）", ErrInvalidArgument, f.Name)
		}
	}
	return nil
}

// collectStoredFields 从内存表文档中取回 stored 字段。
func collectStoredFields(doc *segment.DocInput, fieldByName map[string]segment.FieldSpec) map[string][]string {
	out := make(map[string][]string, len(doc.Fields))
	for _, fi := range doc.Fields {
		for name, spec := range fieldByName {
			if spec.ID == fi.FieldID && spec.Store && len(fi.Values) > 0 {
				out[name] = append([]string(nil), fi.Values...)
			}
		}
	}
	return out
}

// RebuildIndex 打开索引并原地重建。
func (e *Engine) RebuildIndex(name string) error {
	ix, err := e.OpenIndex(name)
	if err != nil {
		return err
	}
	return ix.Rebuild()
}
