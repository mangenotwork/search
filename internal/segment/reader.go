package segment

import (
	"fmt"
	"time"
)

// DocRef 是外部定位一篇文档的内部引用：段 + 段内编号。
// 合并会重编号，因此 DocRef 只在段生命周期内有效；对外统一使用 key。
type DocRef struct {
	SegmentID  uint64
	LocalDocID uint32
}

// SegmentReader 打开一个段并提供读取能力。
type SegmentReader struct {
	dir      string
	meta     *SegmentMeta
	docstore *DocStoreReader
	docmeta  *DocMetaReader
	terms    *TermDictReader
	postings *PostingsReader
	norms    *NormsReader
	live     *LiveBitmap
	keys     *KeysReader
	openedAt time.Time
}

// OpenSegment 打开段：先做完整性校验，再载入各文件。
// OpenSegment 打开一个段；cacheBytes 是 docstore 块缓存上限，
// postingsCacheBlocks 是倒排块缓存条数（0 表示不缓存，适合 dump/verify 等一次性读取）。
func OpenSegment(dir string, cacheBytes int64, postingsCacheBlocks int) (*SegmentReader, error) {
	if err := ValidateSegment(dir); err != nil {
		return nil, err
	}
	meta, err := readMeta(dir)
	if err != nil {
		return nil, err
	}
	docstore, err := OpenDocStore(dir+"/docstore.dat", dir+"/docstore.idx", cacheBytes)
	if err != nil {
		return nil, err
	}
	if got := docstore.Len(); got != meta.MaxDoc {
		_ = docstore.Close()
		return nil, fmt.Errorf("docstore 文档数 %d 与 meta.max_doc %d 不符", got, meta.MaxDoc)
	}
	docmeta, err := OpenDocMetaReader(dir + "/docmeta.dat")
	if err != nil {
		_ = docstore.Close()
		return nil, err
	}
	if got := docmeta.Len(); got != meta.MaxDoc {
		_ = docstore.Close()
		_ = docmeta.Close()
		return nil, fmt.Errorf("docmeta 条数 %d 与 max_doc %d 不符", got, meta.MaxDoc)
	}
	terms, err := OpenTermDict(dir+"/terms.idx", dir+"/terms.dat")
	if err != nil {
		_ = docstore.Close()
		_ = docmeta.Close()
		return nil, err
	}
	postings, err := OpenPostings(dir+"/post.dat", dir+"/pos.dat", dir+"/skip.dat", postingsCacheBlocks)
	if err != nil {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		return nil, err
	}
	norms, err := OpenNorms(dir+"/norms.dat", meta.MaxDoc, meta.Fields)
	if err != nil {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		_ = postings.Close()
		return nil, err
	}
	live, err := OpenLiveBitmap(dir + "/live.dat")
	if err != nil {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		_ = postings.Close()
		_ = norms.Close()
		return nil, err
	}
	if live.Len() != meta.MaxDoc {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		_ = postings.Close()
		_ = norms.Close()
		return nil, fmt.Errorf("live 位图长度 %d 与 max_doc %d 不符", live.Len(), meta.MaxDoc)
	}
	keys, err := OpenKeysReader(dir + "/keys.dat")
	if err != nil {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		_ = postings.Close()
		_ = norms.Close()
		return nil, err
	}
	if keys.Len() != int(meta.MaxDoc) {
		_ = docstore.Close()
		_ = docmeta.Close()
		_ = terms.Close()
		_ = postings.Close()
		_ = norms.Close()
		return nil, fmt.Errorf("keys 条数 %d 与 max_doc %d 不符", keys.Len(), meta.MaxDoc)
	}
	return &SegmentReader{
		dir:      dir,
		meta:     meta,
		docstore: docstore,
		docmeta:  docmeta,
		terms:    terms,
		postings: postings,
		norms:    norms,
		live:     live,
		keys:     keys,
		openedAt: time.Now(),
	}, nil
}

// Meta 返回段元数据。
func (r *SegmentReader) Meta() *SegmentMeta { return r.meta }

// Fields 返回字段元数据。
func (r *SegmentReader) Fields() []FieldMeta { return r.meta.Fields }

// Doc 读取原文。
func (r *SegmentReader) Doc(local uint32) (*StoredDoc, error) {
	return r.docstore.Get(local)
}

// DocMeta 读取业务元数据。
func (r *SegmentReader) DocMeta(local uint32) (DocMeta, error) {
	return r.docmeta.Get(local)
}

// Term 查找 term。
func (r *SegmentReader) Term(term string) (*TermInfo, bool, error) {
	return r.terms.Get(term)
}

// List 读取 term 在某字段上的倒排列表。
func (r *SegmentReader) List(fieldID uint16, term string) (*PostingList, bool, error) {
	info, ok, err := r.terms.Get(term)
	if err != nil || !ok {
		return nil, false, err
	}
	for _, f := range info.Fields {
		if f.FieldID != fieldID {
			continue
		}
		list, err := r.postings.List(ListInfo{
			PostOff: f.PostOff,
			PostLen: f.PostLen,
			SkipOff: f.SkipOff,
			SkipLen: f.SkipLen,
			MaxTF:   f.MaxTF,
		})
		if err != nil {
			return nil, false, err
		}
		return list, true, nil
	}
	return nil, false, nil
}

// Norm 返回字段长度。
func (r *SegmentReader) Norm(fieldID uint16, local uint32) (uint16, bool) {
	return r.norms.Get(fieldID, local)
}

// Live 返回文档是否存活。
func (r *SegmentReader) Live(local uint32) bool { return r.live.Get(local) }

// LiveCount 返回段内存活文档数。
func (r *SegmentReader) LiveCount() uint32 { return r.live.Count() }

// MarkDeleted 清除某文档的 live 位；返回是否发生变化。
func (r *SegmentReader) MarkDeleted(local uint32) bool {
	if !r.live.Get(local) {
		return false
	}
	r.live.Clear(local)
	r.meta.LiveDocs = r.live.Count()
	return true
}

// Persist 把 live 位图与 meta 的变化落盘，并重写 footer。
func (r *SegmentReader) Persist() error {
	if err := r.live.Write(r.dir + "/live.dat"); err != nil {
		return err
	}
	if err := writeMeta(r.dir, r.meta); err != nil {
		return err
	}
	if _, err := WriteFooter(r.dir); err != nil {
		return err
	}
	return nil
}

// Key 返回 localDocId 的 key。
func (r *SegmentReader) Key(local uint32) (string, bool) { return r.keys.Key(local) }

// Version 返回 localDocId 的 version。
func (r *SegmentReader) Version(local uint32) (uint64, bool) { return r.keys.Version(local) }

// Keys 暴露 keys 读取器（供启动时重建 keymap）。
func (r *SegmentReader) Keys() *KeysReader { return r.keys }

// Terms 暴露 term 字典读取器。
func (r *SegmentReader) Terms() *TermDictReader { return r.terms }

// Postings 暴露倒排读取器。
func (r *SegmentReader) Postings() *PostingsReader { return r.postings }

// Elapsed 返回段打开耗时（调试用）。
func (r *SegmentReader) Elapsed() time.Duration { return time.Since(r.openedAt) }

// Close 关闭所有打开的文件。
func (r *SegmentReader) Close() error {
	var firstErr error
	closeOne := func(err error) {
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	closeOne(r.docstore.Close())
	closeOne(r.docmeta.Close())
	closeOne(r.terms.Close())
	closeOne(r.postings.Close())
	closeOne(r.norms.Close())
	closeOne(r.keys.Close())
	return firstErr
}
