package engine

import (
	"hash/fnv"
	"sync"

	"github.com/mangenotwork/search/internal/segment"
	"github.com/mangenotwork/search/internal/suggest"
)

const memShardCount = 64

type memPosting struct {
	LocalDocID uint32
	TF         uint32
	Positions  []segment.Position
}

type memShard struct {
	mu    sync.RWMutex
	terms map[string]map[uint16][]memPosting
}

// memIDBase 是内存表引用 ID 的起点（远大于段 ID，便于区分）。
const memIDBase uint64 = 1 << 62

// isMemID 判断引用是否指向内存表。
func isMemID(id uint64) bool { return id >= memIDBase }

// memtable 是写入即可见的内存倒排 + 文档缓冲。
type memtable struct {
	id     uint64
	shards [memShardCount]memShard

	docsMu     sync.RWMutex
	docs       []segment.DocInput
	live       []bool
	lens       []map[uint16]uint16
	fieldTotal map[uint16]uint64
	fieldDocs  map[uint16]uint32
	docBytes   int64
}

func newMemtable(id uint64) *memtable {
	m := &memtable{
		id:         id,
		fieldTotal: make(map[uint16]uint64),
		fieldDocs:  make(map[uint16]uint32),
	}
	for i := range m.shards {
		m.shards[i].terms = make(map[string]map[uint16][]memPosting)
	}
	return m
}

func memShardIndex(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() & (memShardCount - 1))
}

// Add 追加一篇文档，返回 localDocId，并写入内存倒排。
func (m *memtable) Add(doc *segment.DocInput) uint32 {
	m.docsMu.Lock()
	local := uint32(len(m.docs))
	m.docs = append(m.docs, *doc)
	m.live = append(m.live, true)
	lens := make(map[uint16]uint16, len(doc.Fields))
	for _, fi := range doc.Fields {
		lens[fi.FieldID] = uint16(len(fi.Terms))
		m.fieldTotal[fi.FieldID] += uint64(len(fi.Terms))
		m.fieldDocs[fi.FieldID]++
	}
	m.lens = append(m.lens, lens)
	m.docBytes += estimateDocBytes(doc)
	m.docsMu.Unlock()

	for _, fi := range doc.Fields {
		byText := make(map[string][]segment.Position)
		for _, t := range fi.Terms {
			if t.Text == "" {
				continue
			}
			byText[t.Text] = append(byText[t.Text], segment.Position{
				ValueIdx: t.ValueIdx, Ordinal: t.Ordinal, StartRune: t.StartRune,
			})
		}
		for text, positions := range byText {
			sh := &m.shards[memShardIndex(text)]
			sh.mu.Lock()
			fields, ok := sh.terms[text]
			if !ok {
				fields = make(map[uint16][]memPosting)
				sh.terms[text] = fields
			}
			fields[fi.FieldID] = append(fields[fi.FieldID], memPosting{
				LocalDocID: local, TF: uint32(len(positions)), Positions: positions,
			})
			sh.mu.Unlock()
		}
	}
	return local
}

func estimateDocBytes(doc *segment.DocInput) int64 {
	n := int64(len(doc.Key) + len(doc.URL))
	for _, f := range doc.Fields {
		for _, v := range f.Values {
			n += int64(len(v))
		}
		n += int64(len(f.Terms)) * 24
	}
	return n
}

// Clear 标记某文档为删除（保留 localDocId）。
func (m *memtable) Clear(local uint32) {
	m.docsMu.Lock()
	if int(local) < len(m.live) {
		m.live[local] = false
	}
	m.docsMu.Unlock()
}

// Live 返回是否存活。
func (m *memtable) Live(local uint32) bool {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	if int(local) >= len(m.live) {
		return false
	}
	return m.live[local]
}

// Doc 返回文档副本。
func (m *memtable) Doc(local uint32) (segment.DocInput, bool) {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	if int(local) >= len(m.docs) {
		return segment.DocInput{}, false
	}
	return m.docs[local], true
}

// Count 返回文档总数（含已删）。
func (m *memtable) Count() int {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	return len(m.docs)
}

// LiveCount 返回存活文档数。
func (m *memtable) LiveCount() int {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	c := 0
	for _, live := range m.live {
		if live {
			c++
		}
	}
	return c
}

// Bytes 返回估算内存字节数。
func (m *memtable) Bytes() int64 {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	return m.docBytes
}

// Snapshot 返回文档与存活状态的浅拷贝（flush 用）。
func (m *memtable) Snapshot() ([]segment.DocInput, []bool) {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	docs := make([]segment.DocInput, len(m.docs))
	copy(docs, m.docs)
	live := make([]bool, len(m.live))
	copy(live, m.live)
	return docs, live
}

// FieldLen 返回字段长度（term 数）。
func (m *memtable) FieldLen(local uint32, fieldID uint16) (uint16, bool) {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	if int(local) >= len(m.lens) {
		return 0, false
	}
	v, ok := m.lens[local][fieldID]
	return v, ok
}

// FieldStats 返回字段累计长度与文档数（用于 BM25 avgLen）。
func (m *memtable) FieldStats(fieldID uint16) (total uint64, docs uint32) {
	m.docsMu.RLock()
	defer m.docsMu.RUnlock()
	return m.fieldTotal[fieldID], m.fieldDocs[fieldID]
}

// Terms 汇总内存中的词项（用于联想索引）。
func (m *memtable) Terms() []suggest.Term {
	m.docsMu.RLock()
	live := append([]bool(nil), m.live...)
	m.docsMu.RUnlock()

	out := make([]suggest.Term, 0, 1024)
	for i := range m.shards {
		sh := &m.shards[i]
		sh.mu.RLock()
		for text, fields := range sh.terms {
			var mask uint64
			docs := make(map[uint32]struct{})
			for fieldID, entries := range fields {
				if fieldID >= 1 && fieldID <= 64 {
					mask |= 1 << uint(fieldID-1)
				}
				for _, e := range entries {
					if int(e.LocalDocID) < len(live) && live[e.LocalDocID] {
						docs[e.LocalDocID] = struct{}{}
					}
				}
			}
			if len(docs) == 0 {
				continue
			}
			out = append(out, suggest.Term{Text: text, DF: uint32(len(docs)), FieldMask: mask})
		}
		sh.mu.RUnlock()
	}
	return out
}

// PostingList 返回内存倒排（M3 搜索用）。
func (m *memtable) PostingList(term string, fieldID uint16) ([]memPosting, bool) {
	sh := &m.shards[memShardIndex(term)]
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	fields, ok := sh.terms[term]
	if !ok {
		return nil, false
	}
	entries, ok := fields[fieldID]
	return entries, ok
}
