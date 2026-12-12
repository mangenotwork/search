package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// Rebuild 原地重建索引：按 stored 原文重新分析，生成单个新段。
// 重建期间会阻塞读写（离线重建）；完成后原子替换段集。
func (ix *Index) Rebuild() error {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.closed {
		return ErrIndexClosed
	}
	// 先把 memtable 落段，保证所有文档都在段里。
	if err := ix.flushLocked(); err != nil {
		return err
	}
	for _, f := range ix.fields {
		if f.Index && !f.Store {
			return fmt.Errorf("%w: 字段 %s 未存储，无法重建（需 stored=true）", ErrInvalidArgument, f.Name)
		}
	}

	docs := make([]Document, 0, 1024)
	for _, r := range ix.segments {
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
			docs = append(docs, Document{
				Key: stored.Key, URL: stored.URL,
				OrderInt: dm.OrderInt, Timestamp: dm.Timestamp,
				Fields: stored.Fields,
			})
		}
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i].Key < docs[j].Key })

	inputs := make([]segment.DocInput, 0, len(docs))
	for i := range docs {
		doc := &docs[i]
		input, err := ix.buildDocInput(doc, ix.fieldByName)
		if err != nil {
			return err
		}
		// 保留 version，避免重建后 tie-break 顺序变化。
		if _, ok := ix.km.Get(doc.Key); ok {
			if e, ok := ix.km.Get(doc.Key); ok {
				input.Version = e.Version
			}
		}
		inputs = append(inputs, *input)
	}

	segID := ix.reserveSegmentIDLocked()
	newInput := &segment.SegmentInput{
		ID: segID, Base: 0, CreatedAt: time.Now().Unix(),
		Fields: ix.fields, Docs: inputs,
	}
	// 重建同样以 keymap 为准去重。
	dedupeByKeyVersion(newInput, func(key string) (uint64, bool) {
		e, ok := ix.km.Get(key)
		return e.Version, ok && !e.Deleted
	})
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

	oldSegments := ix.segments
	ix.segments = []*segment.SegmentReader{reader}
	ix.segByID = map[uint64]*segment.SegmentReader{segID: reader}

	for newLocal := range inputs {
		key := inputs[newLocal].Key
		version := inputs[newLocal].Version
		ix.km.Put(key, keyEntry{
			Ref:     segment.DocRef{SegmentID: segID, LocalDocID: uint32(newLocal)},
			Version: version,
		})
	}
	if err := ix.writeManifestLocked(); err != nil {
		return fmt.Errorf("重建后写 manifest 失败: %w", err)
	}

	for _, s := range oldSegments {
		oldDir := filepath.Join(ix.dir, "segments", fmt.Sprintf("seg_%06d", s.Meta().ID))
		_ = s.Close()
		if err := os.RemoveAll(oldDir); err != nil {
			ix.log.Warn("重建后删除旧段失败", "dir", oldDir, "err", err)
		}
	}
	return nil
}

// RebuildIndex 打开索引并原地重建。
func (e *Engine) RebuildIndex(name string) error {
	ix, err := e.OpenIndex(name)
	if err != nil {
		return err
	}
	return ix.Rebuild()
}
