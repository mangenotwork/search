package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"github.com/mangenotwork/search/internal/segment"
)

// Merge 手动触发一次分层合并（测试/运维用）。会先等待后台合并结束。
func (ix *Index) Merge() error {
	if ix.merger != nil {
		ix.merger.Wait()
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.mergeLocked()
}

// MergeAll 把所有段合并为一个（optimize，测试/维护用）。
func (ix *Index) MergeAll() error {
	if ix.merger != nil {
		ix.merger.Wait()
	}
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if len(ix.segments) < 2 {
		return nil
	}
	sources := append([]*segment.SegmentReader(nil), ix.segments...)
	return ix.mergeSourcesLocked(sources)
}

// WaitMerge 等待后台合并结束。
func (ix *Index) WaitMerge() {
	if ix.merger != nil {
		ix.merger.Wait()
	}
}

// reserveSegmentIDLocked 在调用方已持写锁时预留段 ID。
func (ix *Index) reserveSegmentIDLocked() uint64 {
	id := ix.nextSegID
	ix.nextSegID++
	ix.manifest.NextSegmentID = ix.nextSegID
	return id
}

func (ix *Index) mergeLocked() error {
	for len(ix.segments) > ix.cfg.Data.MergeFactor {
		sources, _ := ix.pickMergeSourcesLocked(ix.cfg.Data.MergeFactor)
		if len(sources) < 2 {
			return nil
		}
		if err := ix.mergeSourcesLocked(sources); err != nil {
			return err
		}
	}
	return nil
}

// needsMerge 判断是否需要合并。
func (ix *Index) needsMerge() bool {
	return len(ix.segments) > ix.cfg.Data.MergeFactor
}

// pickMergeSourcesLocked 选最小的若干个段（tiered 的简化版）。
// 同时受 merge_factor 与 merge_max_docs 约束：合并会把源段文档全量装入内存，
// 因此必须限制单次合并的文档总量，否则 100 万级语料会出现 GB 级峰值。
func (ix *Index) pickMergeSourcesLocked(factor int) (sources []*segment.SegmentReader, remaining []*segment.SegmentReader) {
	if factor > len(ix.segments) {
		factor = len(ix.segments)
	}
	if factor < 2 {
		return nil, nil
	}
	bySize := append([]*segment.SegmentReader(nil), ix.segments...)
	sort.SliceStable(bySize, func(i, j int) bool {
		return bySize[i].Meta().MaxDoc < bySize[j].Meta().MaxDoc
	})

	maxDocs := ix.cfg.Data.MergeMaxDocs
	var picked, docs uint32
	for _, s := range bySize {
		if picked >= uint32(factor) || len(sources) >= factor {
			break
		}
		next := docs + s.Meta().MaxDoc
		if len(sources) >= 2 && maxDocs > 0 && next > uint32(maxDocs) {
			break
		}
		sources = append(sources, s)
		docs = next
		picked++
	}
	if len(sources) < 2 {
		return nil, nil
	}
	for _, s := range ix.segments {
		isSource := false
		for _, src := range sources {
			if src == s {
				isSource = true
				break
			}
		}
		if !isSource {
			remaining = append(remaining, s)
		}
	}
	return sources, remaining
}

// mergeSourcesLocked 把 sources 合并为新段；必须在 ix.mu 持有下调用。
func (ix *Index) mergeSourcesLocked(sources []*segment.SegmentReader) error {
	remaining := make([]*segment.SegmentReader, 0, len(ix.segments)-len(sources))
	for _, s := range ix.segments {
		isSource := false
		for _, src := range sources {
			if src == s {
				isSource = true
				break
			}
		}
		if !isSource {
			remaining = append(remaining, s)
		}
	}

	merged, err := ix.buildMergedInputLocked(sources)
	if err != nil {
		return err
	}
	// 以 keymap 为准去重，避免同一 key 出现多份存活副本。
	dedupeByKeyVersion(merged, func(key string) (uint64, bool) {
		e, ok := ix.km.Get(key)
		return e.Version, ok && !e.Deleted
	})
	segID := ix.reserveSegmentIDLocked()
	merged.ID = segID
	merged.Base = sumMaxDoc(remaining)
	merged.CreatedAt = 0

	tmpRoot := filepath.Join(ix.dir, ".tmp")
	if err := os.MkdirAll(tmpRoot, 0o755); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(tmpRoot, "merge-*")
	if err != nil {
		return err
	}
	if _, err := segment.BuildSegment(tmp, merged); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("合并构建段失败: %w", err)
	}
	dirName := fmt.Sprintf("seg_%06d", segID)
	finalDir := filepath.Join(ix.dir, "segments", dirName)
	if err := segment.PublishSegment(tmp, finalDir); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("发布合并段失败: %w", err)
	}
	reader, err := segment.OpenSegment(finalDir, ix.cfg.Data.DocstoreCacheBytes, ix.cfg.Search.PostingsCacheBlocks)
	if err != nil {
		return fmt.Errorf("打开合并段失败: %w", err)
	}

	ix.segments = append(remaining, reader)
	ix.segByID[segID] = reader

	sourceIDs := make(map[uint64]struct{}, len(sources))
	for _, s := range sources {
		sourceIDs[s.Meta().ID] = struct{}{}
		delete(ix.segByID, s.Meta().ID)
	}
	for newLocal, doc := range merged.Docs {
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

	if err := ix.writeManifestLocked(); err != nil {
		return err
	}

	for _, s := range sources {
		oldDir := filepath.Join(ix.dir, "segments", fmt.Sprintf("seg_%06d", s.Meta().ID))
		_ = s.Close()
		if err := os.RemoveAll(oldDir); err != nil {
			ix.log.Warn("删除旧段失败", "dir", oldDir, "err", err)
		}
	}
	return nil
}

func (ix *Index) buildMergedInputLocked(sources []*segment.SegmentReader) (*segment.SegmentInput, error) {
	var totalDocs int
	for _, s := range sources {
		totalDocs += int(s.Meta().MaxDoc)
	}
	input := &segment.SegmentInput{Fields: ix.fields, Docs: make([]segment.DocInput, 0, totalDocs)}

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
				spec, ok := ix.fieldByName[name]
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

	// 从各段倒排读出词项/位置，按新 docId 归并（不重新分词，保留精确位置）。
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

	// 组装每篇文档的字段（stored 值 + 词项）。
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
		fields := make([]segment.FieldInput, 0, len(fieldMap))
		for _, fi := range fieldMap {
			fields = append(fields, *fi)
		}
		sort.Slice(fields, func(i, j int) bool { return fields[i].FieldID < fields[j].FieldID })
		doc.Fields = fields
	}
	return input, nil
}

func sumMaxDoc(segments []*segment.SegmentReader) uint32 {
	var base uint32
	for _, s := range segments {
		base += s.Meta().MaxDoc
	}
	return base
}

func sortedKeys(m map[string][]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (ix *Index) writeManifestLocked() error {
	ix.manifest.NextSegmentID = ix.nextSegID
	ix.manifest.NextVersion = ix.nextVersion
	ix.manifest.Segments = ix.manifestSegments()
	return writeManifest(ix.dir, ix.manifest)
}
