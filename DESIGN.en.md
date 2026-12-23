# Inverted Search Service — Design Document v1.0 (v1.0.6 adds tag aggregation)

> 🌐 [中文](DESIGN.md) | **English**

- Date: 2026-12-12
- Upstream requirements: [REQUIREMENTS.md](REQUIREMENTS.en.md) (decisions frozen)
- Execution plan: [TASKS.md](TASKS.en.md)

---

## 1. Design goals and constraints

| Constraint | Source | Implication for design |
|---|---|---|
| Single node, 1M docs, 500MB raw text | Decision 5 | Segment storage; no distribution needed; memory budget designed at GB scale |
| Millisecond queries | Decision 5 | Scoring scans postings only; positions/raw text read only for top-k; **per-segment score array (≤200k per segment)** |
| Write-to-visible | Decision 6 | memtable is visible to queries; write completes before returning |
| Dynamic fields + field weight | Decisions 3, 4 | Inverted key is `(term, field)`; field config takes effect at query time |
| Positions A + B | Decision 2 | Position lists stored separately, randomly readable |
| Server-side highlighting | Decision 9 | Raw text must be storable and readable; snippets generated on the server |
| Autocomplete | Decision 11 | Term prefix tree + pinyin key table resident in memory (degradable / pinyin can be disabled); second-level freshness; P99 ≤ 10ms |
| Multi-value field | Decision 12 | Field value may be an array; valueIdx + position_gap; highlight output per value |
| Segment-local docId | Decision 12 | 0..maxDoc-1 + docBase within a segment, renumbered on merge; only key used externally |
| Legacy data rebuild | Decision 7 | No migration; index version number + rebuild |
| Windows/Linux build | NFR-8 | No `unix` package, no mmap, paths via `filepath` |
| No external dependencies | NFR-9 | Single binary; Go dependencies ≤ 5 direct dependencies |

**Core trade-off**: give up the complex features of a "general-purpose search engine" (distributed, SQL-style complex aggregation, near-real-time indexer, complex DSL) in exchange for "single node, 1M docs, deploy-and-use, millisecond responses". v1.0.6 only adds keyword-field aggregation that directly serves category/tag scenarios (Top-N / facets / grouped statistics); it is not a general-purpose aggregation engine.

---

## 2. Overall architecture

```
                     ┌──────────────────────── HTTP API (net/http) ────────────────────────┐
                     │  middleware: request-id / recover / access-log / timeout / body-limit │
                     └───────────────┬──────────────────────────────┬───────────────────────┘
                                     │                              │
                          ┌──────────▼──────────┐        ┌──────────▼──────────┐
                          │   Index Manager     │        │  Search/Suggest Svc  │
                          │  (schema/开闭/锁)    │        │ (解析/打分/高亮/联想) │
                          └──────────┬──────────┘        └──────────┬──────────┘
                                     │                              │
        ┌────────────────────────────▼──────────────────────────────▼────────────────────────┐
        │                                  Engine (per index)                                │
        │  ┌───────────────┐   ┌────────────────┐   ┌──────────────┐   ┌──────────────────┐   │
        │  │ Writer (单协程)│   │  Memtable      │   │ Segment 集合 │   │ KeyMap / Bitmap  │   │
        │  │ WAL → apply   │──▶│  64 shard RWM  │   │ 不可变+引用计数│   │ key→ref/live     │   │
        │  └───────────────┘   └────────────────┘   └──────────────┘   └──────────────────┘   │
        │         │                      ▲                  ▲                                │
        │  ┌──────▼──────┐        ┌──────┴──────┐    ┌──────┴───────┐                        │
        │  │ WAL / 恢复   │        │ Flusher     │    │  Merger      │                        │
        │  └─────────────┘        └─────────────┘    └──────────────┘                        │
        └────────────────────────────────────────────────────────────────────────────────────┘
                                     │
                          ┌──────────▼──────────┐
                          │  磁盘: data/indices  │
                          └─────────────────────┘
```

### 2.1 Package layout (planned)

```
cmd/searchd/              main: read config, start indices, start HTTP, graceful shutdown
internal/config/          config parsing + validation + defaults
internal/engine/          Engine, IndexManager, Writer, Flusher, Merger, recovery
internal/analysis/        Analyzer interface, zh(gse)/en/keyword, position conversion
internal/segment/         segment writer/reader, term dictionary, postings, docstore, docmeta
internal/postings/        inverted iterator, BM25, scoring
internal/query/           query parsing (term/+/-/"phrase"/field:) and execution plan
internal/docstore/        raw text block storage, key index
internal/searchsvc/       search orchestration: recall→rank→paginate→highlight
internal/suggest/         prefix tree build/query, async rebuild, fallback path
internal/httpsvc/         routing, DTO, validation, error model, middleware
internal/stats/           counters, slow queries
pkg/version/              version number (ldflags injection)
```

Dependencies flow one way only: `httpsvc → searchsvc → engine → segment/postings`, `suggest → segment + memtable`, and `analysis` is shared by engine, searchsvc and suggest (so that "a term returned by autocomplete is always searchable").

### 2.2 Request flow

**Write**: HTTP → validate → analyze (in parallel on a worker pool) → writer channel (per batch) → WAL append → memtable apply → update keymap/bitmap → return 200.

**Search**: HTTP → parse query → take a segment snapshot (immutable) → scan postings per term, accumulating rel score → take candidates → fuse business score → sort and paginate → fetch raw text/positions → highlight → return.

---

## 3. Capacity budget (1M docs / 500MB raw text)

### 3.1 Assumptions

| Item | Value |
|---|---|
| Number of docs | 1,000,000 |
| Total raw text | 500 MB (before gzip) |
| Average per doc | 500 B ≈ 166 Chinese characters |
| Fields | title 40 B, author 12 B, content 448 B |
| `(term,field)` entries per doc | ~60 |
| Positions per doc | ~72 (average tf 1.2) |

### 3.2 Index size estimate

| Component | Calculation | Estimate |
|---|---|---|
| postings | 60M entries × ~5 B (FOR-packed docId delta ~2 + packed tf 1 + block header amortized, fieldLen removed) | ~300 MB |
| positions | 72M × ~3 B (token ordinal delta 1 + start rune offset delta 2) | ~216 MB |
| skip / impacts | 60M/128 ≈ 470k blocks × 12 B | ~6 MB |
| norms | 1M × 3 fields × 2 B (exact uint16 length) | ~6 MB |
| term dictionary | ~2M terms × ~30 B (term string + metadata + skip pointer) | ~60 MB |
| docstore (raw text) | 500 MB of text, gzip ≈ 50–60% | ~250 MB |
| docmeta | 1M × 32 B (incl. version) | ~32 MB |
| keys | 1M × ~20 B | ~20 MB |
| Total | | **~872 MB ≈ 1.75× raw text** |

> Gains after aligning with Lucene: postings drop the redundant fieldLen and switch to block packing, cutting space by about 40%; the new value ordinal/offset, skip, norms and version add about +100 MB, leaving the net value still below the original estimate.
> NFR-2 cap is 2×; if 500MB means the "total index budget", then position storage for some fields must be turned off or zstd adopted (see §16 risk 1).

### 3.3 Memory budget

| Component | Estimate |
|---|---|
| memtable (default 128 MB budget) | ~150 MB (incl. map overhead) |
| keymap (interned key strings) | ~60–80 MB |
| live bitmap (summed across segments) | ~128 KB |
| docstore block cache (default 64 MB) | 64 MB |
| term block index (~2 MB per segment × ≤20 segments) | ≤ 40 MB |
| norms (segment-level uint16 arrays, resident) | ~8 MB |
| **term prefix tree (autocomplete)** | **80–120 MB** (1M terms) |
| **pinyin key table (autocomplete)** | **30–60 MB** (~2M keys) |
| Autocomplete total cap | 384 MB (configurable; over the cap, degrade the trie first, then disable pinyin) |
| gse dictionary + pinyin dictionary | 150–300 MB (to be settled after measurement) |
| Other (goroutines, pools) | ~50 MB |
| **RSS** | **~0.8–1.4 GB, 2 GB cap met** |

### 3.4 Segment size

- memtable trigger threshold: **100k docs or 96 MB of encoded data** (whichever comes first).
- 1M docs at steady state: at most 8 L0 segments, about 5–10 segments after tiered merge.
- Each segment holds about 100–200k docs and ~100–200 MB.

---

## 4. Index model

### 4.1 Identity system (segment-local docId + docBase)

| Concept | Type | Description |
|---|---|---|
| `key` | string | Business primary key, the only external identifier; stored in files as data only, **never enters paths** |
| `segmentId` | uint64 | Unique segment ID, allocated in increasing order by the manifest; segments are immutable |
| `localDocId` | uint32 | **Within the segment** 0..maxDoc-1, in write order; **renumbered on merge** |
| `docBase` | uint32 | Start of this segment in global order = sum of the maxDoc of all preceding segments; recomputed after merge |
| `ref` | `{segmentId, localDocId}` | Internal doc locator; the keymap value |
| `version` | uint64 | Globally increasing write sequence number; used at startup to decide which version of the same key is newer |
| `fieldId` | uint16 | Field registration order, stable within a schema version |
| `term` | string | Analyzer output, ordered by byte order |

- **Only `key` is exposed externally** (endpoint B and doc reads both locate by key); `localDocId` exists only inside a segment.
- **Renumbering on merge**: source segments are concatenated in ascending docBase order and within a segment in localDocId order; docs of the new segment are renumbered 0..K-1, docBase is recomputed, and the keymap is updated in bulk.
- **flush does not renumber**: the memtable is itself a temporary segment (localDocId = insertion order); flush turns that local numbering directly into a segment.
- **Per-segment queries**: each segment gets its own score array (maxDoc sized), its own liveDocs and its own top-k; results are merged across segments at the end.
- Gains: the score array drops from 1M to ≤200k per segment; the delete bitmap and norms are managed per segment; fully isomorphic to Lucene.
- Cost: merges must renumber and update the keymap (O(docs in the segment)); anything external that wants to reference "the Nth doc" must use key, not docId.

### 4.2 Inverted key: why field must be part of it

The requirement is "title weight 3, body weight 1", and the response must say "which field and which position was hit". The old implementation wrote title/author/content into one `term` space, so for the same `(term,docId)` a later write overwrote an earlier one, and positions and term frequencies were both corrupted.

New model:

```
(term, fieldId) → posting list: [ (localDocId, tf, posOffset), ... ]
```

- `localDocId` is segment-local numbering; `tf` counts occurrences only within that field (across all values of a multi-value field);
- `posOffset` points at the position block of §5.4 (value ordinal + token ordinal + start rune offset);
- the field length is **not** in the posting; it lives uniformly in the segment-level `norms.dat` (§5.4, §5.10), consistent with Lucene.

When the same term appears in title and content it becomes two independent posting lists that never overwrite each other.

### 4.3 Document model (storage side)

```
DocRecord {
  Key       string
  URL       string
  OrderInt  float64
  Timestamp int64
  Fields    map[string][]string // multi-value field: a single value is also stored with length 1; stored decides whether it is written to docstore
}
```

- The write API accepts `"title":"..."` or `"tags":["a","b"]`; the server normalizes both to `[]string`.
- An empty array = the field has no value (not indexed, not stored).
- With `stored=true`, values are echoed in their original type: a single value returns a string, multiple values return an array.

### 4.4 In-segment statistics (required by BM25)

| Statistic | Granularity | Storage |
|---|---|---|
| tf | (term, field, doc) | posting packed block (multi-value fields summed over all values) |
| Field length (term count) | (doc, field) | segment-level `norms.dat`, exact uint16 value (multi-value summed), resident in memory |
| In-segment df | (term, field) | term record |
| In-segment average field length | (segment, field) | segment meta |
| In-segment N (live) | segment | segment-level liveDocs count |
| Global N (live) | index | Σ segment live counts |
| Global df | Σ in-segment df at query time | not persisted (approximate, see §8.4) |
| Version number | (doc) | docmeta uint64 (decides key freshness at startup) |
| Number of values | (doc, field) | docmeta flags + docstore |
| Block-level max tf (impact) | (term, field, block) | `skip.dat` |
| Term-level max tf | (term, field) | term record (WAND upper bound) |
| Business values | (doc) | docmeta fixed array (equivalent to numeric doc values) |

> **Aligning with Lucene**: length normalization is not stuffed into the posting but kept in a separate norms array; **the tf/len of multi-value fields are summed over all values**, with `position_gap` (default 100) ordinal holes inserted between values so that phrases cannot match across values by mistake. Lucene uses 1-byte quantization to save space; this design keeps **exact uint16 lengths** (1M × 3 fields ≈ 6 MB, resident), which both saves ~1.5 B per posting entry and avoids the BM25 precision loss caused by quantization — this is a deliberate **optimization rather than a compromise** relative to Lucene.

---

## 5. On-disk format (format v1)

### 5.1 Directory layout

```
data/
  LOCK                          # process mutual exclusion
  indices/
    news/
      manifest.<gen>.json       # write-only commit manifest (equivalent to segments_N)
      CURRENT                   # current generation number (atomically replaced)
      wal/
        000001.log
        checkpoint              # LSN of data already flushed to a segment
      segments/
        seg_000042/
          meta.json             # segment id, docBase, maxDoc, live count, average field length
          live.dat              # in-segment liveDocs bitmap (atomically rewritten at checkpoint)
          terms.idx             # term block index (loaded fully into memory)
          terms.dat             # prefix-encoded term records (block compressed)
          post.dat              # posting blocks (FOR packing + block header impacts)
          pos.dat               # positions (value ordinal + token ordinal + start rune offset)
          skip.dat              # block index (skip + impacts)
          norms.dat             # field lengths as uint16 (one run per field)
          docmeta.dat           # fixed 32B/doc
          docstore.idx          # raw text block index
          docstore.dat          # raw text blocks (gzip/zstd)
          keys.dat              # ordered key + version (builds the keymap at startup)
          footer                # magic + lengths of each file + crc
        seg_000043/
      .trash/                   # segments/indices pending deletion
  tmp/                          # temporary build directory (protects rename across disks)
```

### 5.2 manifest.json

```json
{
  "format": 1,
  "name": "news",
  "schema": {
    "dynamic": true,
    "default_fields": ["title","author","content"],
    "fields": [
      {"id":1,"name":"title","indexed":true,"stored":true,"weight":3.0,"analyzer":"zh",
       "positions":true,"multi_value":true,"position_gap":100},
      {"id":2,"name":"author","indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword",
       "positions":false,"multi_value":true},
      {"id":3,"name":"content","indexed":true,"stored":true,"weight":1.0,"analyzer":"zh",
       "positions":true,"multi_value":false}
    ]
  },
  "settings": {
    "k1": 1.2, "b": 0.75,
    "order_weight": 0.0, "time_weight": 0.0, "time_half_life_days": 30,
    "order_max": 1.0,
    "memtable_bytes": 100663296, "segment_docs": 100000,
    "search_concurrency": 16, "candidate_pool": 2000
  },
  "next_seg_id": 43,
  "next_version": 1000001,
  "live_docs": 990000,
  "max_order": 1.0,
  "segments": [
    {"id":42,"dir":"seg_000042","base":0,"max_doc":100000,"docs":100000,
     "live_docs":99000,"live":"live.dat","bytes":{...},"created_at":1765400000,"crc":"..."}
  ],
  "updated_at": 1765400000,
  "checksum": "sha256(canonical json without this field)"
}
```

- `base` = sum of the maxDoc of all preceding segments; recomputed after merge, **used only for global ordering/debugging**, never for locating a doc.
- `next_version` increases globally; each upsert takes one and writes it to docmeta and WAL.
- Manifest write: `manifest.<gen>.json.tmp` → fsync → rename to `manifest.<gen>.json` (the new file is written exactly once) → atomically replace `CURRENT` → fsync(dir). At any instant, disk holds either the old generation or the new one.

### 5.3 Term dictionary

- Block size is 32 terms.
- `terms.idx`: one entry per block: `firstTerm`, `fileOffset`, `blockLen`; loaded fully when the segment is opened (2M terms → 62.5k blocks, about 2 MB).
- Inside a `terms.dat` block: the first term is stored in full; subsequent terms are **prefix-encoded** (sharedPrefixLen + suffixLen + suffix), followed by that term's metadata:

```
term block:
  [uvarint n]
  [uvarint firstTermLen][firstTerm bytes]
  meta(first)
  repeat (n-1):
    [uvarint sharedPrefix][uvarint suffixLen][suffix bytes]
    meta

meta:
  [uvarint totalDF]
  [uvarint nFields]
  for each field:
    [uvarint fieldId]
    [uvarint fieldDF]
    [uvarint postOff]     // absolute offset in post.dat (start of the block area)
    [uvarint postLen]     // byte count
    [uvarint skipOff]     // offset in skip.dat (block index)
    [uvarint skipLen]     // byte count
    [uvarint maxTF]       // maximum tf within the field (WAND upper bound)
```

Lookup: binary search the block index → decode prefix encoding sequentially within the block (≤32 entries) → compare. Prefix query: binary search for the first block ≥ the prefix, then scan sequentially — this is also the fallback path for autocomplete when memory is over budget (see §8.7).

> Note: the on-disk dictionary serves "recall" only; the **online fast path** for autocomplete is the in-memory prefix tree of §8.7; both use the same term set and the same df convention.

### 5.4 postings and positions (block packing + skip + impacts)

In `post.dat`, each `(term,field)` is a contiguous **sequence of blocks** of 128 entries, ordered by ascending localDocId:

```
block header (24 B):
  [u32 lastDocId]     // max localDocId in the block (absolute), used by skip/seek
  [u32 firstDoc]      // first localDocId in the block (absolute)
  [u64 posOff]        // absolute offset of this block's position area in pos.dat
  [u16 maxTF]         // impact: max tf in the block (WAND upper bound)
  [u16 count]         // entry count 1..128
  [u8 docBits]        // bit width of the packed doc deltas 1..32
  [u8 tfBits]         // bit width of the packed tf 1..16
  [u16 reserved]

block payload:
  [packed doc deltas] // FOR: bit width b ∈ 1..32, self-describing within the block
  [packed tf]         // bit width bt ∈ 1..16

logical entry: (localDocId, tf)      // tf also determines posCount
```

- **FOR (frame-of-reference) packing**: within a block, doc deltas are packed uniformly at the maximum bit width while tf is packed separately. Compared with per-entry varint, in-block doc deltas are usually 1–2 bytes, saving 30–40%.
- `skip.dat` holds one 12-byte entry per block:

```
skip entry:
  [u32 lastDocId][u32 postOff][u16 maxTF][u16 count]
```

  The term record's `skipOff/skipLen` point at the skip area of that (term,field). **Single-level block skip is enough** at 1M scale (300k entries = 2344 blocks, a linear skip scan is only 28 KB); multi-level skip lists are left for 10M+ (§19).
- Random positioning at localDocId: binary search the skip → block header → unpack ≤128 entries. Endpoint B (§9.3) takes this path.
- **impacts**: the block header `maxTF` together with the term record `maxTF` gives WAND its upper bound. BM25's k1/b remain query-time parameters, and the bound is taken as `tfScore(maxTF, len=1)` (larger tf and shorter docs score higher, so this is a safe upper bound).

`pos.dat`: an independent area per (term,field), written in localDocId order, one doc at a time:

```
position entry (per occurrence):
  [uvarint valueDelta]    // value ordinal delta; 0 = continuation within the same value, 1 = next value; the first entry of a doc is absolute
  [uvarint ordinalDelta]  // global token ordinal delta (crossing values includes position_gap); the first entry of a doc is absolute
  [uvarint startRuneDelta]// start rune offset delta within the value; relative within the same value, absolute for this item when switching values
```

- Position = **value ordinal + token ordinal** (Lucene semantics, preserving the holes left by filtered terms and multi-value gaps) + **start rune offset** (used for highlighting; Lucene usually does not store it and re-analyzes instead).
- Multi-value fields: each value numbers its tokens independently (from 0 within the value); across values `ordinal += position_gap` (default 100), preventing phrases from matching across values by mistake.
- `end = start + runeLen(term)`: the analyzer performs no stemming or synonym transformation, so the length is reliable; if transformations are introduced later, switch to storing `end` explicitly.
- Phrase queries test for an ordinal difference == 1 (P2); highlighting uses start/end directly, **with no need to re-analyze the raw text**.
- Ordinals are numbered by the **original token order emitted by the tokenizer**: part-of-speech filtering only drops tokens and never reorders them. Example: in "福彩 的 双色球" the ordinals of 「福彩」 and 「双色球」 differ by 2, so they are not mistaken for adjacent.
- `posCount == tf`, so the position area needs no extra count.

### 5.5 docmeta.dat

Fixed 32 bytes per doc, offset = `localDocId × 32`:

```
[8] orderInt (float64)
[8] timestamp (int64)
[8] version (uint64)      // global write sequence number, decides key freshness at startup
[4] flags (bit0=hasFields, bit1=hasMultiValue, bit2=deletedAtBuild ...)
[4] reserved
```

Business score is computed directly at query time, with no docstore read.

### 5.6 docstore

- Block = 64 docs; the block's JSON array is compressed with gzip (default) / zstd (configurable).
- The doc JSON keeps field types as-is (string / string[]), and reads restore them according to the stored config; multi-value fields return arrays.
- `docstore.idx`: `{startLocalDocId u32, offset u64, len u32, count u16}`, located by binary search.
- Read: LRU block cache (default 64 MB). Only blocks hit by top-k are fetched.

### 5.7 keys.dat, keymap and segment-level liveDocs

- `keys.dat`: in localDocId order, `[uvarint len][key bytes][uvarint version]`; read sequentially once when the segment is opened.
- Building the keymap at startup: walk the `keys.dat` of **all** segments, `key → {ref(segId, localDocId), version}`, **keeping the largest version for the same key**; version increases globally and a merge never changes it.
  - Freshness cannot be judged by "segment creation time / manifest order": a merged segment is created later but may contain older versions inside. You must compare version.
- **liveDocs per segment**: each segment has one bitmap `live.dat`; a delete/overwrite clears the matching local bit; a query looks only at its own segment's bitmap.
  - Whether a doc in a segment is live is consistent with the keymap: `live[seg][local] == 1` and `keymap[key].ref == ref of this doc`.
  - At startup, `live.dat` is read and bits are set first, then docs whose bit is 1 are written into the keymap (largest version wins for the same key).
- **Explicit deletes cannot be derived**, so they must be persisted: deletes/overwrites clear the live bit, and `live.dat` is atomically rewritten (tmp+rename) at checkpoint / merge; changes between two snapshots are filled in by WAL replay.
- In-memory representation: key strings go into an arena (carved from large `[]byte` slabs), and the map stores only the `string` header + `{uint64 segId, uint32 local, uint64 version}`, about 40–60 B per entry.

### 5.8 WAL

- File `wal/000001.log`, records:

```
[u32 length][u32 crc32c][u8 op][payload]
op: 1=upsert, 2=delete, 3=schema, 4=checkpoint
payload: JSON of {key, version, doc?} (delete carries only key)
```

- Written once per batch; `sync` strategy: `always` (fsync per batch) / `interval` (default 200ms) / `never`.
- After a segment is flushed, write a checkpoint (recording the segment id) and rotate away the old WAL.
- The WAL cap (default 512 MB) triggers a synchronous flush.

### 5.9 Verification, commit and atomicity

- Segment `footer`: magic, lengths of each file, segment-level crc32c; the footer is verified when opening a segment, but the data is not verified in full (optional `--verify`).
- Manifest is **generational** (aligned with Lucene's `segments_N`): each commit writes `manifest.<gen>.json` (a new file, written once) → fsync → atomically replace `CURRENT` (whose content is the gen) → fsync(dir). Old generations are cleaned up later.
- The manifest records `(name, len, crc32c)` for every segment file; on open, each file's length + crc is verified and, if it fails, that segment is refused (recovery path).
- Segment construction happens entirely under `tmp/`; after all files are written + fsynced, the directory is renamed as a whole to `segments/seg_xxx`, and then the manifest is committed. A crash midway leaves only tmp garbage (cleaned at startup).
- After being written, segment files are **never modified** (write-once); deletion happens only after merge/index deletion, triggered by refcount reaching zero.

### 5.10 norms.dat

- Within each segment, each field has a contiguous run of `uint16`: layout `[fieldId][localDocId × 2]`, where `localDocId` is the segment-local number.
- The whole run is loaded into memory when the segment is opened (1M docs × 3 fields ≈ 6 MB); the BM25 denominator indexes the array directly, with no random IO.
- For a multi-value field, norm = total token count over all values (the gap between values is not counted in the length, it only affects ordinals); tf is summed.
- Difference from Lucene: Lucene uses 1-byte quantization (SmallFloat) to save space; this design keeps **exact uint16 lengths**, so BM25 has no quantization error (an optimization).
- Norms of deleted docs retain their original values (scoring of live docs is unaffected); they are rewritten from live docs during merge.

---

## 6. Write path

### 6.1 Flow

```
HTTP validate → analysis pool (N=CPU) → [batch] → Index.Writer goroutine
  1. Resolve key: absent → allocate a new version; present and content changed → version++, clear the live bit of the old ref
  2. WAL append (key + version + DocRecord, + optional fsync)
  3. Apply to memtable: localDocId = insertion order within this memtable;
     append term→field→(localDocId, tf, positions{valueIdx, ordinal, startRune})
  4. keymap[key] = ref{memSegId, localDocId}; the old ref is now invalid
  5. Increment statistics
  6. Return 200 (searches can see it already; the memtable participates in queries as a temporary segment)
```

### 6.2 upsert semantics

| Case | Behavior |
|---|---|
| key absent | new version, new memtable doc, created |
| key present, content MD5 identical | index not written, returns unchanged (P1) |
| key present, content changed | new version, the old ref's live bit cleared, keymap points at the new ref, updated |
| full replacement | all fields of the doc (including multi-value) are rebuilt from the new values; old fields/old terms are no longer visible |

- "The old ref becomes invalid immediately" is the key to read-your-writes and "old terms are unsearchable after a title change" holding at the same time: queries consult the segment live bitmap first and do not depend on segment merge.
- **Renumbering on merge does not affect the outside world**: only key is exposed; after a merge the refs in the keymap are updated and endpoint B still hits by key.
- **version increases globally**: at startup the largest version wins for the same key, so freshness can still be decided after a merge.

### 6.3 memtable structure

```
shard[0..63]
  map[string]*termEntry      // term
    fields map[uint16]*fieldPostings
      []memPosting{localDocId, tf, positions []memPos{valueIdx, ordinal, startRune}}
  the map string key stores only the term; fieldId is supplied by the schema
```

- Write: take the shard write lock → append to the slice.
- Read (query): take the shard read lock → read-only traversal.
- Each shard has its own lock, spreading hot spots; a single batch is automatically scattered by term hash.
- The memory cap is counted in "estimated encoded bytes" (approx docLen + entry count × 12 + position count × 12), not actual Go heap usage; threshold default 96 MB.

### 6.4 Analysis pipeline

- HTTP receives a batch → each doc is dispatched to an analysis worker (`runtime.NumCPU()`), producing `parsedDoc`: field → `[]Term{text, ordinal, runeStart, runeLen}`.
- `ordinal` increments in the tokenizer's original token order (including tokens dropped by part-of-speech filtering), preserving hole semantics.
- **Multi-value fields**: each value is analyzed independently and produces its own tokens; between values `ordinal += position_gap` (default 100); `startRune` records the offset inside the value and carries `valueIdx`.
- **Ordering guarantee**: multiple docs with the same key (duplicated within one batch) — the last one in the batch takes effect; the writer is a single goroutine, so writes are serial by nature.
- Analysis failures (overlong, invalid UTF-8) fail one by one and do not affect other docs in the same batch.

### 6.5 flush

Triggers: `memtableDocs ≥ segment_docs` or `memtableBytes ≥ memtable_bytes` or `WAL ≥ cap` or graceful shutdown.

1. Atomically swap the memtable (new empty table); the old table is handed to the flusher.
2. Write the segment synchronously (sequential IO): docstore (multi-value arrays) → docmeta (incl. version) → keys (key+version) → norms → terms → postings → skip → positions → live.dat → footer. **localDocId keeps the memtable insertion order**.
3. fsync the segment files → rename into `segments/`.
4. Update the manifest (append the segment, recompute `base` in segment order) → write a checkpoint (including a live.dat snapshot of each segment) → rotate the WAL.
5. Add the segment to the query view (atomically replace the segment list).
6. Trigger a merge check.

Writes continue into the new memtable during flush without blocking (they only consume extra memory; there is backpressure: if the new table hits the threshold while the old one is unfinished, writers wait).

### 6.6 Visibility vs durability

| sync strategy | visible after 200 | confirmed writes after kill -9 | Throughput |
|---|---|---|---|
| `always` | yes | not lost | low (one fsync per batch, acceptable with batching) |
| `interval` (default) | yes | may lose the last ≤200ms | high |
| `never` | yes | may lose everything up to the last flush | highest |

The default is `interval`, documented; use `always` when strong durability is required.

---

## 7. Merge, delete, recovery, rebuild

### 7.1 Tiered merge

- Segments are divided by "generation" into L0..Ln; the segment cap per level is `merge_factor` (default 8).
- Once a level reaches its cap, the background merges all of that level (or the oldest N) into one new segment.
- Merge content: docstore, docmeta, keys, norms, term dictionary, postings (re-pack blocks), skip, positions are all rewritten; **deleted docs are filtered out using the source segments' liveDocs**, and df, maxTF and average field length are recomputed.
- **Renumbering**: source segments are concatenated in ascending docBase order, within a segment by localDocId; docs in the new segment are renumbered 0..K-1; the new segment's `live.dat` is all 1s; `docBase` is recomputed (the merged segment is appended to the manifest and then accumulated in order).
- **Bulk keymap update**: each doc of the new segment makes `keymap[key]` point at `{new segId, new local}`; keymap entries for docs deleted from the source segments are removed at the same time (avoiding references to docs that no longer exist).
- Write amplification: `O(log_8(number of segments))`, about 2 rewrites at 1M docs steady state, acceptable.
- Concurrency safety: segments are immutable; queries hold segment references (refcount); when the merge completes, the manifest + segment list are replaced atomically, and the old segment is deleted once its refcount reaches zero.
- Writes are not blocked during a merge; a global "merge concurrency = 1" limit avoids saturating IO.

### 7.2 Delete

- `DELETE /docs/{key}`: keymap finds `ref` → clear `live[local]` in that segment → record in WAL → return; if the key does not exist, `deleted:false`.
- Persistence: each segment's `live.dat` is snapshotted atomically to disk at checkpoint / merge; changes after the checkpoint are restored by WAL replay (§5.7, §7.3).
- Query side: when a posting scan reaches a `localDocId`, it checks that segment's live bitmap first (`atomic.Load` + bit op) and skips it.
- Space reclamation: physical deletion happens at merge (deleted docs never enter the new segment); `stats` exposes `deleted_docs` and `space_reclaim_ratio`.

### 7.3 Recovery

Startup order:

1. Read `CURRENT` → the matching `manifest.<gen>.json`; verify the checksum and the segment file CRCs; if missing/corrupt → try the previous generation, and if that also fails, refuse to start with a clear message (never delete data automatically).
2. Clean up leftovers in `tmp/`.
3. Open segments one by one: verify the footer, load the `terms.idx` block index, load `norms.dat`, load `live.dat`; then read `keys.dat` and write into the keymap **only docs whose live bit is 1** (largest version wins for the same key, §5.7).
4. Read `wal/checkpoint` and replay the WAL records after it into the memtable (filling in deletes/overwrites, updating the keymap, rebuilding statistics).
5. If the WAL exceeds the cap → flush once synchronously before serving (so the next startup does not replay for too long).
6. Start HTTP.

Target: cold start of 1M docs ≤ 10s (segments ≤ 20; keys read sequentially 1M × ~20B ≈ 20MB).

### 7.4 Rebuild (reindex)

- Precondition: the raw text of all `stored=true` fields is complete (content must be stored by default).
- Implementation: `POST /v1/indices/{name}/rebuild`
  1. Create a new directory `indices/.rebuild-<ts>/` (double disk usage).
  2. Walk current live docs (docstore) → re-analyze → write segments.
  3. On completion, stop writes → atomically replace the manifest (pointing at the new segment set) → old segments go to `.trash`.
  4. Queries keep using the old index meanwhile; the write-stop window is only the milliseconds of the manifest switch.
- When disk is insufficient: provide the offline CLI `searchd rebuild --index news` (writes stopped, single copy of space, in-place rebuild), and document it.
- rebuild is also the **correctness baseline**: compare against "the result after daily inserts/updates/deletes" (NFR-10, Decision 10).

### 7.5 Index deletion and backup

- Delete an index: stop writes for that index → rename the directory to `.trash` → delete asynchronously. HTTP returns 404 meanwhile.
- Backup: `searchd snapshot --index news --out ./news.snap` (copy with writes stopped + manifest), with restore steps documented (P1).

---

## 8. Query and scoring

### 8.1 Query parsing

Supported syntax (v1):

| Syntax | Semantics |
|---|---|
| `term1 term2` | OR, merged by score (default) |
| `+term` | must appear (AND) |
| `-term` | exclude |
| `"term1 term2"` | phrase: positions adjacent within the same field (P2; v1 only parses the syntax) |
| `field:term` | field qualification |
| empty / stopwords only | empty result + `msg` hint |

- A query string is tokenized by the **same analyzer** as the index (`analyzer` is taken per field; when no field is qualified, terms are generated by each `default_fields` field's own analyzer and deduplicated).
- Input length cap (default 1024 bytes); term count cap (default 32).
- `fields` parameter: restricts the set of fields participating in recall/scoring.

### 8.2 Execution plan (per-segment postings + impacts + block-max WAND)

```
Phase 0: term preparation
  for each query term t, field f:
    merge term records from each segment → df(t,f), Σdf → idf(t)
    ub(t,f) = idf(t) * w_f * tfScore(maxTF(t,f), len=1)   // safe upper bound
    ub(t)   = Σ_f ub(t,f)

Phase A: exact total (decode doc deltas only, no tf/positions read)
  for each segment, each (t,f) scan blocks, count the **union of live hits within the segment**
  total = Σ count of each segment (including the memtable temporary segment)

Phase B: per-segment scoring (isomorphic to Lucene's per-segment scorer)
  for each segment (including the memtable temporary segment):
    rel array size = segment maxDoc (pooled and reused)
    v1 implementation: single-pass DAAT accumulation (a global bitmap also records hits)
      block-max WAND see "implementation status" below
    accumulate: rel[local] += idf(t) * w_f * tfScore(tf, norms[f][local], avgLen_f)
    skip when live[seg][local]==0; check ctx.Done() every 256 entries
    merge the segment's top candidate_pool into the global heap

Phase C: merge candidates across segments → business score → stable sort → paginate (§8.5)
```

- The `rel` array is pooled **per segment**: ≤200k × 4 B ≈ 0.8 MB for a single segment, far below the previous global 4 MB; the concurrency cap bounds the total.
- **total is exact**: the bitmap union is exact by nature and unaffected by any pruning (satisfies FR-4.6).
- **Implementation status (v1)**: block-max WAND is **not implemented** (T3.8 deferred). Reason:
  the v1 execution path is "global bitmap + score array + bounded top-K heap" — an exact total requires scanning all postings,
  and the bitmap is filled by exactly this scan, so the only thing WAND can save is the BM25 computation per posting,
  whose gain is far smaller than its correctness risk (handling of upper bounds where threshold θ is combined with business weights).
  Measured on 1M docs, a single common term has P99 of 18.6 ms, already meeting NFR-3; WAND's payoff lies in the 10M+ or very long posting range,
  so it is left for v1.1 (done together with multi-level skip lists).
- **norms reads**: segment-level resident array, `O(1)`, no random IO.
- **No dedup needed across segments**: the old ref's live bit is cleared at upsert, so a key has at most one live doc at any instant.
- Accumulating multiple terms is "score merging", not the old implementation's "first term wins and concatenate".
- AND: intersect within a segment first, then merge across segments; exclusion: locals hit by `-term` are dropped from the segment result.

### 8.3 Scoring formula (field-weighted BM25 + business score)

**Relevance** (for doc d, query q):

```
rel(d,q) = Σ_{t∈q} idf(t) · Σ_{f∈F} w_f · ───────────────────────────────
                                              tf_{t,d,f} · (k1 + 1)
                                            ─────────────────────────────────────────
                                            tf_{t,d,f} + k1 · (1 − b + b·len_{d,f}/avgLen_f)

idf(t) = ln( 1 + (N − df_t + 0.5) / (df_t + 0.5) )
```

- `N`: number of live docs (exact bitmap count).
- `df_t`: number of **live** docs containing t (implemented as Σ segment df, then corrected by the deletion ratio; see 8.4).
- `len_{d,f}`: term count of doc d in field f (multi-value summed; segment-level `norms.dat`, exact uint16, read in `O(1)`).
- `avgLen_f`: global average term count for that field (weighted Σ of segment statistics).
- `k1=1.2, b=0.75` by default, index-level config, **overridable at query time** (affects the score but not recall).
- `w_f`: field weight, read from the schema at query time → **retuning weights requires no rebuild**.

**Business score**:

```
biz(d) = order_weight · clamp(order_int / order_max, 0, 1)
       + time_weight  · 0.5^(age_days / half_life_days)     // age_days ≥ 0
```

**Fusion**:

```
final(d) = w_rel · rel(d,q) + biz(d)
```

Defaults `w_rel=1`, `order_weight=0`, `time_weight=0` → the default is pure relevance ranking; once enabled, this is the "C weighting" of Decision 3.

Query parameter override precedence: query params > index settings > built-in defaults.
With `sort=rel` the business score is ignored; with `sort=time/order/freq` ranking is purely business (compatible with old habits, no BM25).

### 8.4 Effect of df and deletes (explicitly approximate)

- In-segment df includes docs that existed at build time; after deletions df is too large → idf too small (a mild underestimation overall).
- df is recomputed when a merge rewrites segments, so the error converges; `stats` exposes `df_accuracy=approx`.
- `total` is **unaffected**: it is counted from the live hits actually scanned, hence exact.

### 8.5 Two-phase ranking and pagination

```
candidate_pool = max(2000, (page·size)·4)
1) each segment takes its own rel top candidate_pool, merged into the global candidate heap
2) compute biz → final for the global candidates
3) stable sort (score↓, order_int↓, timestamp↓, version↓, segId↑, local↑)
4) slice page/size
```

- Why two phases: biz requires a docmeta read, so it is done only for candidates; with `order_weight=0` the second phase is an identity transform and can be bit-for-bit identical to pure relevance (acceptance FR-6.2).
- **Cross-segment sort key**: docIds from different segments are not comparable, so `version` (globally increasing) guarantees stability; `segId/local` are only the final fallback.
- `candidate_pool` is configurable; raise it when business-score weights are large (the doc gives recommended values).
- Deep-pagination guard: `from+size ≤ 10000`; beyond that return 400 with a hint to narrow the range or use P2's search_after.

### 8.6 Status of the Lucene alignment items

| Item | v1 | Notes |
|---|---|---|
| Block-packed postings (FOR) | ✅ Implemented | §5.4; saves 30–40% over per-entry varint |
| Block skip + impacts | ✅ Implemented | block header `maxTF` + `skip.dat` block index |
| block-max WAND | ⏳ Not implemented (T3.8) | v1 substitutes "global bitmap + score array + top-K heap"; measured already compliant (1M single common term P99 18.6ms); WAND's payoff is mainly at 10M+ or very long postings |
| Exact total | ✅ Implemented | bitmap union count, exact by nature |
| Early termination | ✅ Implemented | threshold pruning once the candidate pool is full + query timeout/cancel checks |
| Multi-level skip list | ⏳ v1.1 | for 10M+ or very long postings; at 1M single-level block skip is enough |
| PFOR / better compression | ⏳ v1.1 | the current FOR already meets the size and decode-speed targets |
| term vectors (per-doc term list with offsets) | ⏳ v1.1 | accelerates B (§9.3) and highlighting without re-analysis; off by default (size traded for speed) |
| Query result cache | ⏳ P2 | query hash + weights + pagination, needs an invalidation policy |

### 8.7 Prefix tree / pinyin and autocomplete (suggest)

**Goal**: as the user types the first characters of a word, or pinyin/initials, in a filter input box, return candidate terms, their popularity and the fields they hit within ≤10ms, and only then fire the search.

The key difference from search: autocomplete **does not go through the query analysis chain**; it does raw prefix matching directly against dictionary terms (case folding, rune level), while pinyin goes through a **pre-generated pinyin key index**. Otherwise a user typing "福" might be swallowed by tokenization/stopword rules and autocomplete would fail.

**Semantics**

| Rule | Description |
|---|---|
| Prefix unit | rune; English is folded to lowercase before comparison; no tokenization, no stopword removal |
| Input routing | contains CJK → term prefix; pure ASCII → pinyin index (full pinyin/initials); `type=term\|pinyin` can force either |
| Pinyin matching | full pinyin `fucai` and initials `fc` both match; `'` and spaces are stripped automatically; polyphonic characters default to the primary reading |
| Ordering | `df` descending; equal df ordered by term byte order ascending (stable) |
| size | default 10, max 50; over the limit → 400 |
| Empty q | return the global top-N (popular terms); `empty=false` turns this off |
| fields | keep only candidates whose `fieldMask` intersects the requested fields; filtered during collection (exact), while K is still taken by df |
| Default fields | **exclude fields with `analyzer=keyword`** from `default_fields` (to avoid a whole author name polluting autocomplete); an explicit `fields` overrides |
| Field info | each item returns `fields` (array of field names) and `matched_by` (term/full_pinyin/initials) |
| Field cap | indexed fields ≤ 64 (`fieldMask` is 64 bits; fields beyond that need a separate index) |
| Popularity definition | approximated by `df` (number of docs containing the term); click logs are not included |
| Freshness | the prefix tree/pinyin index is an asynchronous snapshot of "segments + memtable", rebuilt every 5s by default; `suggest/reload` rebuilds immediately (NFR-15) |
| Degradation | when the estimated memory exceeds the cap, fall back to a prefix scan over the on-disk ordered term dictionary (§5.3) and mark the response `mode=fallback`; the pinyin index can be disabled separately |

**Data structure: compressed radix trie (read-only snapshot)**

```
node {
  label     []byte   // compressed path (edge), not a single character
  children  []*node  // by label byte order, immutable after build
  terminal  bool     // this node is a complete term
  df        uint32   // doc count when terminal
  fieldMask uint64   // bitset of fields in which this term appeared (≤64 indexed fields)
  maxDF     uint32   // max df in the subtree (key to pruning)
}
```

- 1M terms, average term length ~3 runes: about 1.1M nodes, ~48–64 B per node (including label) → **80–120 MB**.
- The pinyin index takes another **30–60 MB** (see below).
- Combined cap `suggest.memory_bytes` defaults to **384 MB** (NFR-14).
- A rebuild produces a **new immutable snapshot**, swapped in via `atomic.Pointer`; the old snapshot is reclaimed by GC and queries stay lock-free.
- Over the estimate: do not build the trie first (`mode=fallback`); if it still overflows, disable pinyin and raise a warning.

**Build (completed within one rebuild cycle)**

1. k-way merge the term dictionaries of all segments by byte order, aggregating df and fieldMask; memtable terms are collected, sorted and merged in, yielding a unified `(term, df, mask)` stream.
2. Stream-insert into the compressed radix trie: share prefix L with the previous entry → split the node → form a compressed path; a post-order traversal computes `maxDF`.
3. Generate pinyin keys (full pinyin/initials) from the same stream → ordered key table + block summaries (this can run in parallel with step 2).
4. Publish the snapshot (trie + pinyin) at once, switch via `atomic.Pointer`, queries stay lock-free.
- Complexity O(total term characters + total pinyin key length): about 1.5–3s for 1M terms (including pinyin); peak build memory is about 2×, released afterwards.
- Build once synchronously at startup (counted in the cold-start budget NFR-6).

**Query: prefix → exact top-K**

```
locate the prefix end node p (if the prefix breaks in the middle of an edge, temporarily split that edge into "matched part + remaining subtree")
DFS the subtree of p:
  maintain a small root heap of size=k
  node.maxDF <= heap.min and the heap is full → prune
  visited node count > max_visit_nodes (default 200k) → stop, return the current best and mark truncated
  check ctx cancellation every 1024 nodes
```

- Pruning with `maxDF`: the result is an **exact top-K** when `max_visit` is not triggered; when truncation is hit, the current best is returned and flagged.
- Empty q: equivalent to a DFS from the root (popular terms).
- Prefix absent: O(term length), returns empty.
- Complexity: a typical prefix is O(visited subtree nodes + K log K), ≤ 2ms; extreme single-character prefixes are bounded by `max_visit`.

**Pinyin / initials index (same source as the trie, stored separately)**

- Key generation: take the pinyin of every CJK rune of every term (`github.com/mozillazg/go-pinyin`, pure Go, no CGO); the full pinyin key = concatenated syllables (no tone, lowercase); the initials key = first letter of each syllable. Non-CJK characters (letters/digits) pass through lowercased as-is.
- Polyphonic characters: by default each character takes its **primary reading** (`polyphonic=false`); when enabled, keys are generated per combination of readings, with a per-term variant cap `pinyin_max_variants` (default 4), trading memory for recall.
- No second trie: instead an **ordered key table + block summaries** (less memory, faster to build):

```
entry:  key(comparable ASCII prefix) | termRef(uint32) | df(uint32) | fieldMask(uint64) | kind(1B)
block(64 entries): maxDF (max df in the block, used for pruning)
```

  - 1M terms × 2 kinds of keys ≈ 2M entries × ~20 B ≈ **40 MB** + block summaries ~2 MB.
- Query: strip `'`/spaces from the input and lowercase it → binary-search the key range → prune by per-block `maxDF` + filter by `fieldMask` to collect top-K → deduplicate by `termRef` (the same term may match both full pinyin and initials; keep the more precise `matched_by`) → order by df.
- Consistency: pinyin keys are generated entirely from term text and **do not depend on user input history**; `fields` come from the same source as the term path.
- Boundaries: pinyin key length is capped at 64 bytes (over-long terms keep only the initials key); non-CJK terms (e.g. `iPhone`) also generate an `iphone` key.
- Degradation: if pinyin building exceeds its budget, degrade per configuration: `full+initials` → `initials only` → off; the response carries `pinyin_available=false` and term autocomplete is unaffected.

**Lifecycle and consistency**

| Event | Behavior |
|---|---|
| Startup | built once synchronously when the index is opened (trie + pinyin key table) |
| A new term is written | mark dirty; the scheduler rebuilds asynchronously per `refresh_interval` |
| flush / merge | mark dirty (df must converge) |
| During rebuild | the old snapshot keeps serving; queries are unaffected |
| Index deleted | stop the scheduler, release the snapshot |
| Manual | `POST /suggest/reload` rebuilds synchronously (needs rate-limit protection) |

- Autocomplete **does not promise write-to-visible** (unlike search): ≤5s delay by default. If instant visibility is required, set `refresh_interval: 0` (synchronous rebuild on every write, lowering write throughput) or call reload after writing.

**Degradation path (fallback)**

- Trigger: build estimate > `memory_bytes`, or build failure.
- Behavior: binary-search the term-dictionary blocks to locate the block where the prefix starts → sequentially decode front-coding → collect top-K with block-level `maxDF` pruning.
- The latency target is still ≤10ms; `stats` exposes `suggest_mode` and the reason.
- Shares the same ordering/filtering logic as the trie path, and the results must be identical (acceptance §8.1 item 14).

**Same semantics as search**

- Terms come from the **same analyzer** (same index, same field config), so "anything autocomplete returns is searchable".
- `df` follows the same approximate semantics as §8.4 (slightly too large while deletes are unmerged).
- `fields` come from the term's `fieldMask` and match the search-side field config (indexed fields ≤64).
- At query time the trie can optionally be used for "term existence" checks (FR-4.13): nonexistent terms are skipped directly, saving pointless disk scans; this check is an internal optimization and does not change results.

### 8.8 Aggregation: tag Top-N / facets / grouped statistics (added in v1.0.6)

**Goal**: category pages, tag clouds, sidebar "popular tags", per-category grouped statistics. Until now such needs
had to be totalled up by the site walking the documents itself; from v1.0.6 searchd returns them, with the counting
contract fixed server-side.

**Counting contract**:

- `count` = **number of live documents containing that value** (document frequency), not term frequency/occurrences;
  a repeated value inside one document counts once; deleted documents are excluded;
- sorted by `count` descending, ties by value ascending (reproducible and pageable);
- `ratio = count / docs`; for grouped facets the denominator of the group's `ratio` is the group's document count;
- `total_terms` / `total_groups` are the post-filter candidate totals and are not affected by `size` / `group_size` truncation.

**Two counting paths**:

| Path | Trigger | Implementation | Complexity | Response marker |
|---|---|---|---|---|
| Posting fast path | field `indexed:true`, `analyzer:keyword`, no `group_by` | walk the term dictionary → fetch the `(term, field)` postings → check each entry against the segment-level live bitmap and count | O(term-dictionary size + Σdf); no docstore decompression | `source=index` |
| Full-index scan | field is only stored (such as `auto_tags` by default), or `group_by` co-occurrence is required | read stored text document by document, dedupe the field values and count; `facets.max_scan_docs` can truncate it | O(N) (docstore decompression required) | `source=scan`; `partial=true` when truncated |

- The fast path **must not simply sum the term dictionary's `DF`**: `DF` includes deleted documents, so live-bitmap filtering is mandatory;
- Grouped statistics depend on the co-occurrence of values of different fields inside one document, so they always take the scan path; the group field should be low-cardinality (e.g. `category`), never a high-cardinality multi-value field such as `tags`;
- Multi-value fields: a document counts once per distinct value; if the group field is multi-value, the document enters several groups.

**Why no facet summaries in the segment format**: it would introduce a format version and full-rebuild cost. The term
dictionary already provides candidate values and postings, and live-bitmap filtering yields exact counts; fields that are
not indexed only have raw text, so scanning is the only option.

**Cache and invalidation**:

- Each index keeps a write generation `aggGen`: any upsert / delete / rebuild increments it;
- Results are cached per `(field set, group_by)`; an entry hits when the generation is unchanged and `facets.cache_seconds`
  (default 30 s) has not elapsed; results truncated by `max_scan_docs` are not cached;
- Only complete counts are cached; `size` / `min_count` / `sort` are applied when building the response, so requests with
  different parameters can reuse the same entry.

**Field constraints**:

- Aggregation fields must be `analyzer:"keyword"`: `zh` splits tags/categories into words, so what is aggregated would not be the business value;
- Without `group_by` a field must be `stored:true` or indexed; with `group_by` all participating fields and the group field must be `stored:true`.

**Explicitly not doing** (keeping the lightweight positioning): SQL-style arbitrary aggregation, JOINs, numeric-range
facets, vectors/KNN, and filtered facets with a `q` filter (to be evaluated for v1.1).

---

## 9. Positions and highlighting

### 9.1 Position semantics

- **Internally**: position = `(valueIdx, tokenOrdinal, startRune)`.
  - `valueIdx`: the value ordinal of a multi-value field (always 0 for a single value).
  - `tokenOrdinal`: the original ordinal emitted by the tokenizer within that value (from 0); filtered words create gaps; across values `position_gap` (default 100) is added, so phrases never match across values.
  - `startRune`: the start rune offset of that token **within this value's text** (from 0).
- **Externally**: `positions` returns **rune start offsets**; with `offset_unit=byte` they switch to UTF-8 byte offsets; the hit interval is `[start, start+runeLen(term))`. Multi-value fields also return `value_index`.
- Conversion: gse emits byte offsets; at segment-write time a one-off byte→rune mapping table converts them (O(n), once per value).
- Why store all three:
  - Only character offsets → after a filtered word, "福彩 的 双色球" would be misjudged as adjacent (wrong phrase matches);
  - Only ordinals → the highlight/position endpoints must re-analyze the raw text every time (what Lucene's highlighter does, slow);
  - Only offsets without the value ordinal → a multi-value field cannot tell which value the hit is in and cannot locate the highlight text.
  - This is **a deliberate optimization** relative to Lucene: spend +2~3 B/occurrence (value ordinal + offset) to eliminate query-time re-analysis.

### 9.2 A: positions of search hits

- The scoring phase **does not read positions** (they live in the separate `pos.dat` and are fetched only for top-k).
- For the hits on a page, by `(segmentId, localDocId, term, field)`: binary-search skip to locate the block → unpack the block (≤128 entries) → read that doc's position block → return `matches[]`.
- `matches[]` for a single-value field: `{term, field, positions:[rune starts], value_index}`; for a multi-value field: the same term + the same value form one group of `positions`, with `value_index` distinguishing values.
- Positions ascending; duplicate entries of the same term are merged after deduplication.
- With `with_ordinal=true` the ordinals are returned too (for debugging/phrases, P2).

### 9.3 B: term positions of a given doc

`GET /v1/indices/{name}/docs/{key}/terms?terms=a,b&fields=title,content`

- Implementation: key→`ref(segId, localDocId)` → within that segment: for each term × field binary-search the block with `skip.dat` → unpack → read positions.
- Complexity O(#fields × (log block count + 128 + tf)), **no longer linear in df**; even popular terms drop from O(df) to O(blocks).
- The response structure includes `value_index` (0 for a single-value field).
- Doc not found → 404; doc found but term absent → `positions: []` (not 404).
- If that field has `positions=false` (e.g. keyword), an empty array is returned and `fields` marks it as having no positions.

### 9.4 Highlighting

```
1. Fetch the stored raw text: single value string / multi-value []string
2. Take (valueIdx, startRune, endRune=startRune+runeLen(term)) straight from the position block, no re-analysis needed
3. Merge overlapping/adjacent spans within each value (gap ≤ hl_gap, default 4 runes)
4. Choose fragments: one window per group, window length hl_size (default 120 runes),
   centred on the hit, keeping ctx before and after; at most hl_fragments (default 2)
5. HTML-escape the raw text (& < > " '), then insert <em>…</em> inside the spans
6. Mark truncation with … at both ends
7. Output: single value {field: "html"}; multi-value {field: ["html0","html1", ...]} (one fragment per value)
```

- Tags are configurable: `hl_before`/`hl_after` (default `<em>`/`</em>`), so the front end can apply custom styling.
- Escaping first, tag insertion afterwards, guarantees no injection beyond the whitelisted tags.
- emoji/combining characters are counted by rune and are never cut in half.
- Generated only for hit fields with `stored=true` and `positions=true`; `hl_fields` in the request can narrow this.
- Highlighting of a multi-value field outputs an array per value, avoiding the semantic confusion of concatenating several values into one fragment.
- If the field does not store positions (keyword), highlighting degrades to one exact substring match per value (case-folded), marking the hit directly; with no hit that value is skipped.

---

## 10. HTTP API

### 10.1 General conventions

- Base: `http://host:18888`; all business endpoints are under `/v1`.
- JSON UTF-8; requests use `Content-Type: application/json`; batch endpoints use `application/x-ndjson` and may use `Content-Encoding: gzip`.
- Unified response: `{"code":0,"msg":"ok","request_id":"...","data":{...}}`.
- A non-zero code also returns the corresponding HTTP status code; `msg` must contain actionable information.
- Request body cap 32 MB (configurable for batches); a single doc 2 MB.
- Timeouts: read 30s, write 30s, query `query_timeout` (default 5s).

### 10.2 Endpoints

#### Index

`PUT /v1/indices/{name}` (create/update schema)

```json
{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh","positions":true},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword","positions":false},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","positions":true},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","positions":false,
                "multi_value":true,"position_gap":100}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0.0,"time_weight":0.0,
               "memtable_bytes":100663296,"segment_docs":100000}
}
```

- Newly created → `data.existed=false`; already exists with a compatible config → `existed=true`; a change that requires a rebuild → 409 + `rebuild_required`.

`GET /v1/indices` → `{"indices":[{"name","docs","live_docs","size_bytes"}]}`
`GET /v1/indices/{name}` → schema + settings + stats
`DELETE /v1/indices/{name}` → `{"deleted":true}`

#### Docs

`PUT /v1/indices/{name}/docs/{key}`

```json
{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "福彩开奖结果",
    "author": ["老王"],
    "content": "本期福彩双色球开奖...",
    "tags": ["福彩", "双色球", "开奖"]
  }
}
```

- Field values accept **string or string[]**; single and multi-value are uniformly normalized to arrays.
- Between the values of a multi-value field, `position_gap` (default 100) ordinal holes are inserted.
- → `{"key":"10086","result":"created|updated|unchanged"}`

`POST /v1/indices/{name}/docs/bulk` (NDJSON, one doc per line, the line type is optional at the start)

```
{"key":"1","url":"...","fields":{...}}
{"key":"2","url":"...","fields":{...}}
{"delete":{"key":"3"}}
```

→

```json
{"received":1000,"indexed":990,"updated":5,"deleted":3,"failed":2,
 "errors":[{"line":17,"key":"x","msg":"field too large"}],
 "took_ms":812.4}
```

`DELETE /v1/indices/{name}/docs/{key}` → `{"key":"...","deleted":true|false}`
`GET /v1/indices/{name}/docs/{key}` → doc + stored fields

#### Positions (B)

`GET /v1/indices/{name}/docs/{key}/terms?terms=福彩,双色球&fields=title,content&offset_unit=rune`

```json
{"key":"10086",
 "matches":[{"term":"福彩","field":"title","value_index":0,"positions":[2]},
            {"term":"福彩","field":"tags","value_index":0,"positions":[0]},
            {"term":"福彩","field":"content","value_index":0,"positions":[0,17]}]}
```

- `value_index` identifies which value the hit is in (0 for a single-value field).

#### Search

`GET /v1/indices/{name}/search`

| Parameter | Default | Description |
|---|---|---|
| `q` | required | query syntax, see §8.1 |
| `fields` | default_fields | restrict fields, comma-separated |
| `sort` | `score` | score/rel/time/order/freq |
| `page` | 1 | starts from 1 |
| `size` | 10 | 1..100 |
| `highlight` | false | whether to generate HTML snippets |
| `hl_fields` | hit fields | restrict the highlight fields |
| `hl_size` | 120 | snippet length in runes |
| `hl_fragments` | 2 | fragments per field |
| `with_fields` | false | whether to return the stored raw text |
| `include_fields` | - | field names to return (comma-separated) |
| `offset_unit` | rune | rune/byte |
| `w_rel` `w_order` `w_time` `k1` `b` | index settings | query-level overrides |
| `explain` | false | return scoring details (P2) |

Response:

```json
{"code":0,"msg":"ok","data":{
  "total":321, "page":1, "size":10, "took_ms":4.2,
  "hits":[{
    "key":"10086",
    "url":"https://example.com/a/10086",
    "score":9.87, "rel_score":8.10,
    "order_int":0.8, "timestamp":1765400000,
    "fields":{"title":"福彩开奖结果","tags":["福彩","双色球","开奖"]},
    "highlight":{"content":"本期<em>福彩</em><em>双色球</em>开奖…",
                 "tags":["<em>福彩</em>","<em>双色球</em>","开奖"]},
    "matches":[{"term":"福彩","field":"content","value_index":0,"positions":[2]},
               {"term":"双色球","field":"content","value_index":0,"positions":[4]},
               {"term":"福彩","field":"tags","value_index":0,"positions":[0]}]
  }]
}}
```

#### Autocomplete (input-box completion)

`GET /v1/indices/{name}/suggest?q=fc&size=10&fields=title,content&type=auto&empty=true`

```json
{"q":"fc","items":[
   {"text":"福彩","df":1287,"fields":["title","content"],"matched_by":"initials"},
   {"text":"房产","df":864,"fields":["title"],"matched_by":"initials"}
 ],
 "took_ms":0.7,"mode":"pinyin","pinyin_available":true,"stale_ms":2100,"truncated":false}
```

| Parameter | Default | Description |
|---|---|---|
| `q` | empty | term prefix / full pinyin / initials; empty = popular terms (empty result when `empty=false`) |
| `size` | 10 | 1..50 |
| `fields` | default fields (keyword excluded) | fields in which the term must have appeared, comma-separated |
| `type` | auto | auto (CJK→term, pure ASCII→pinyin) / term / pinyin |
| `empty` | true | whether an empty q returns popular terms |

Response fields: `items[].text` the term, `df` popularity, `fields` the names of the fields it appeared in, `matched_by` (term/full_pinyin/initials); `mode` is term/pinyin/fallback.

`POST /v1/indices/{name}/suggest/reload` → `{"rebuilt":true,"terms":1023456,"pinyin_entries":1834210,"took_ms":1420,"mode":"trie","pinyin_available":true}`

#### Tag aggregation (v1.0.6)

`GET /v1/indices/{name}/tags/top?field=auto_tags&size=20&min_count=1&sort=count`

| Parameter | Default | Description |
|---|---|---|
| `field` | `auto_tags` | field to aggregate; must be `analyzer:keyword` |
| `size` | 20 | 1..200 (out of range → 400) |
| `min_count` | 1 | only return tags whose document count is ≥ this value |
| `sort` | `count` | `count` (document count descending) / `term` (lexicographic) |

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

`GET /v1/indices/{name}/facets?fields=tags,category&size=10&min_count=1&group_by=&group_size=20`

| Parameter | Default | Description |
|---|---|---|
| `fields` | required | comma-separated, at most 8; must be keyword |
| `size` | 10 | entries per field / per group, 1..200 |
| `min_count` | 1 | minimum document count for a facet value |
| `group_by` | — | group field (keyword + stored); empty = whole-index facets |
| `group_size` | 20 | cap on the number of groups, 1..200 |

Without `group_by`:

```json
{"code":0,"data":{
  "fields":["tags","category"],"docs":430,"size":10,
  "facets":{"tags":[{"value":"Go","count":55,"ratio":0.1279}],
            "category":[{"value":"tech","count":210,"ratio":0.4884}]},
  "source":"index","partial":false,"cache_hit":false,"took_ms":2.2
}}
```

With `group_by` (returns no `facets`, only `groups`):

```json
{"code":0,"data":{
  "fields":["tags"],"docs":430,"size":10,"group_by":"category","group_size":20,
  "total_groups":6,
  "groups":[{"value":"tech","count":210,
             "facets":{"tags":[{"value":"Go","count":42,"ratio":0.2}]}}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":12.4
}}
```

- `count` is the number of live documents containing that value (document frequency), descending by default;
  `ratio = count/docs`; for grouped facets the denominator of the group's `ratio` is the group's document count.
- `source=index` is the posting fast path; `source=scan` is a full-index scan (field not indexed, or `group_by`).
- `partial=true` means the scan was truncated by `facets.max_scan_docs`, so the counts are incomplete.

#### Operations

`GET /healthz` → `{"status":"ok","indices":["news"],"disk_writable":true}`
`GET /v1/indices/{name}/stats` → docs/live/deletes/segments/size/term count/average length/memtable/WAL
`POST /v1/indices/{name}/rebuild` → the task is asynchronous, `{"task_id":"...","status":"running"}`; `GET /v1/tasks/{id}` queries progress (P1)

### 10.3 Error model

| code | HTTP | Scenario |
|---|---|---|
| 0 | 200 | success |
| 400 | 400 | parameters/schema/query syntax/deep pagination |
| 401 | 401 | missing/wrong token (P2) |
| 403 | 403 | write while in read-only mode |
| 404 | 404 | index/doc not found |
| 409 | 409 | index already exists conflict, schema requires a rebuild |
| 413 | 413 | doc/request body over the limit |
| 429 | 429 | rate limited (P2) |
| 500 | 500 | internal error (internal paths are never leaked) |
| 504 | 504 | query timeout |

---

## 11. Concurrency model

| Component | Concurrency strategy |
|---|---|
| HTTP | one goroutine per request; `http.Server` sets Read/Write/Idle timeout |
| Index writes | **1 writer goroutine per index** (batches merged through a channel), inherently serial |
| memtable | 64 shard × RWMutex; the write lock covers only the append to a single shard |
| Segment set | `atomic.Value` holds an immutable snapshot; flush/merge swap the pointer |
| Segment lifecycle | reference counting; a query taking the snapshot +1, -1 when it finishes; files are deleted once the count reaches zero after a merge |
| Delete bitmap | **segment-level liveDocs**: `[]atomic.Uint64` per segment; CAS clears the bit, reads are ordinary atomic loads |
| keymap | sharded RWMutex map (shard=64), value = `{ref, version}` |
| Query | semaphore cap `search_concurrency` (default 16); queue when exceeded |
| Query cancellation | `context` propagation; the scan loop checks periodically |
| Merge | single concurrency globally; serialized with flush through a task queue for heavy IO work |
| Shutdown | stop HTTP accept → wait for in-flight requests → stop writer → flush → close segments |

go 1.22+, `GOMAXPROCS` default; `SO_REUSEPORT` is not used (Windows does not support it, and a single listener is enough).

---

## 12. Observability

| Category | Content |
|---|---|
| Logging | JSON line format; levels debug/info/warn/error; fields `ts,level,request_id,index,op,took_ms,msg` |
| Slow queries | `took_ms > slow_threshold` (default 50ms) logs the query, hit count, scanned entry count, candidate count |
| Metrics (P2) | `/metrics` (reuses expvar or the prometheus client): QPS, P50/P99, segment count, flush count, merge count, WAL size, error count |
| pprof | separate port, off by default, `pprof: {enabled, addr}` |
| stats | index level: docs, live_docs, deleted_docs, space_bytes, terms, segments, avg_len, memtable_bytes, wal_bytes, df_accuracy, **suggest_mode, suggest_terms, suggest_build_ms, suggest_memory_bytes, suggest_stale_ms, suggest_pinyin_entries, suggest_pinyin_available** |

---

## 13. Deployment and portability

### 13.1 Configuration (config.yaml)

```yaml
server:
  addr: "0.0.0.0:18888"
  read_timeout: 30s
  write_timeout: 30s
  query_timeout: 5s
  max_body_bytes: 33554432
  pprof: {enabled: false, addr: "127.0.0.1:6060"}
  token: ""                 # enable Bearer auth when non-empty (P2)
data:
  path: "./data"
  sync: interval            # always|interval|never
  memtable_bytes: 100663296
  segment_docs: 100000
  merge_factor: 8
  docstore_cache_bytes: 67108864
search:
  concurrency: 16
  candidate_pool: 2000
facets:                      # v1.0.6: tag aggregation / facets
  cache_seconds: 30          # aggregation result TTL; 0 = no cache; invalidated by any write/rebuild
  max_scan_docs: 0           # >0 limits the documents read by a full-index scan; truncation sets partial=true
suggest:
  enabled: true
  refresh_interval: 5s      # 0 = synchronous rebuild on every write (slow, but immediate)
  max_size: 50
  default_size: 10
  max_visit_nodes: 200000
  memory_bytes: 402653184   # 384MB (trie + pinyin)
  empty_query_top: true
  pinyin: true
  pinyin_polyphonic: false  # true = full combination of polyphonic readings (more memory/noise)
  pinyin_max_variants: 4
  pinyin_key_max_bytes: 64
log:
  level: info
analyzer:
  dict: ""                  # user dictionary path (empty = built-in)
  stopwords: ""
  filter_pos: ["w","u","uj","y","a","e","d"]
```

Environment variable overrides: `SEARCHD_SERVER_ADDR` etc. (`SEARCHD_` prefix + underscore-separated path).

### 13.2 Startup and shutdown

```bash
./searchd -config config.yaml
# First run: data/ and LOCK are created automatically
# SIGTERM: graceful shutdown (≤5s), flush memtable, write checkpoint
```

### 13.3 Portability

| Issue | Handling |
|---|---|
| `golang.org/x/sys/unix` (SO_REUSEPORT in the old run.go) | **removed**; single listener, works on both Windows/Linux |
| mmap | not used; uniformly `os.File.ReadAt` + block cache/OS page cache |
| Path separators | all through `filepath.Join/ToSlash` |
| File locking | LOCK file `O_CREATE\|O_EXCL` + pid + validation at startup; on Unix flock is additionally available (build tag, P1) |
| Illegal filename characters | index-name whitelist regex; terms never enter paths |
| Long paths | directory depth is fixed and shallow; terms are never used as directories |

### 13.4 Release artifacts

- Binary: `searchd` (linux/amd64, linux/arm64, windows/amd64).
- Docker: multi-stage build, distroless/scratch + dictionary files; `HEALTHCHECK` calls `/healthz`.
- Default port 18888; data volume `/data`.

---

## 14. Technology choices and alternatives

| Choice | Selected | Reason | Alternative |
|---|---|---|---|
| Language/runtime | Go 1.22+ | single binary, concurrency, simple deployment | Rust (better performance but slower iteration) |
| Tokenization | gse (already present) | acceptable Chinese quality, pure Go | sego, jiebago (need CGO) |
| HTTP | standard library `net/http` + `ServeMux` (1.22 routing) | zero extra dependencies, sufficient | gin (old implementation; many dependencies) |
| JSON | `jsoniter` (already present) or the standard library | fast batch parsing | standard library (simple first, swap later) |
| Compression | standard library gzip; can switch to `klauspost/compress/zstd` | zero-dependency start | zstd (20–30% smaller) |
| Dictionary structure | front-coding block + block index | simple to implement, supports exact/prefix lookup | FST (less memory, complex to build) |
| Document model | multi-value fields unified as `map[string][]string`, incl. valueIdx | isomorphic to Lucene multi-value fields; zero cost for single values | single-value only (saves a little normalization code, but not extensible) |
| Segment format | in-house (this design) | lightweight, controllable | Bleve/Lucene (heavy, and the goal is explicitly not "use an off-the-shelf engine") |
| Position storage | separate `pos.dat` (value ordinal + token ordinal + start offset) | scoring does not read positions; sufficient for phrases/highlighting/multi-value | ordinals only (highlighting needs re-analysis); offsets only (phrases misjudge adjacency) |
| postings encoding | FOR packed blocks + single-level skip + block-level impacts | space/decode balance; skip is tiny at 1M | PForDelta, multi-level skip list (v1.1) |
| Length normalization | separate `norms.dat` (exact uint16, resident) | aligned with Lucene's structure, with no quantization error | Lucene's byte quantization (saves 4MB, loses precision) |
| Score accumulation | in-segment array + cross-segment candidate heap | aligned with Lucene's per-segment scorer; the per-segment array is small and poolable | one big global array (shared across segments, simple but memory-heavy) |
| Prefix tree (autocomplete) | compressed radix trie (in-house, read-only snapshot) | supports top-K pruning, controllable memory, no extra dependencies | DAT/Cedar (gse already depends on it indirectly, but subtree enumeration is weak), ordered dictionary scan (as the fallback) |
| Pinyin conversion | `github.com/mozillazg/go-pinyin` (pure Go) | no CGO, built-in dictionary, per-character readings | build our own common-character table (size controllable but needs maintenance); call an external service (not available offline) |
| Distribution | not done | Decision 8 | consistent-hash sharding (old code skeleton, removed) |

---

## 15. Performance budget and tuning order

### 15.1 Budget breakdown (3-term popular query, 1M docs)

| Phase | Budget |
|---|---|
| Parse + analyze the query | 0.2 ms |
| Dictionary lookup (3 terms × 2 fields × ≤20 segments) | 0.3 ms |
| Inverted scan + scoring (600k entries; effective scan drops markedly after WAND pruning; accumulated per segment) | 4–10 ms |
| top-k (candidates ≤ 2000 + docmeta) | 1 ms |
| Raw text/position reads (10 hits per page) | 1–2 ms |
| Highlight generation (10 hits × 2 fields) | 1–2 ms |
| **Total P99 target** | **≤ 50 ms** |

A single common term (df ≤ 50k): ≤ 3 ms.
Autocomplete (prefix + top-10): ≤ 2 ms (trie); ≤ 3 ms (pinyin key table); ≤ 5 ms (fallback).

### 15.2 Tuning order (try in this order when the target is missed)

1. Lower the query concurrency cap / reuse score buffers (memory for stability).
2. Control the segment count: merge down to ≤ 10 segments to reduce per-term cross-segment traversal (a cross-segment candidate merge also happens once).
3. Lower `candidate_pool` (when business weights are low).
4. Turn off positions for non-essential fields (saves IO/disk at the cost of highlight granularity).
5. Confirm WAND is active (it is on by default when business weight is 0); tune `candidate_pool` and `max_visit`; if still slow, move to a multi-level skip list / PFOR (v1.1).
6. Keep the terms block cache resident; watch the docstore cache hit rate.
7. Switch compression to zstd (CPU for disk).
8. Tune analysis parallelism and batch size.
9. Autocomplete: tune `memory_bytes` (decides whether the trie/fallback/pinyin are usable), `refresh_interval` (freshness vs CPU), `max_visit_nodes` (the time cap for extreme prefixes); if necessary cache the results for high-frequency prefixes. In fallback mode use block-level `maxDF` pruning to reduce block decoding. On the pinyin side, prefer keeping the initials keys (smaller and with a decent hit rate).

### 15.3 Verification method

- Data set: synthetic Chinese corpus generator (word list + random sentences), 1M docs, 500 MB, reproducible with a fixed random seed.
- Writes: `bulk` NDJSON, 1000 docs per batch, recording total time, throughput, RSS, disk.
- Queries: 4 preconfigured query classes (common terms, rare terms, 3 popular terms, multi-field + highlight), 10k each, recording P50/P95/P99 and the number of scanned entries.
- Results are written to `bench/RESULTS.md` as the basis for the v1.0 release.

---

## 16. Risks and mitigations

| # | Risk | Impact | Mitigation |
|---|---|---|---|
| 1 | The 500 MB meaning is ambiguous (raw text vs index budget) | disk over budget | the design assumes "500MB of raw text"; if instead it is the total budget, disable some positions, switch to zstd, and do not store the raw content (store offsets only, highlight on the front end) |
| 2 | gse throughput/memory misses the target | slow writes, high RSS | **run a spike test before M1**; if it misses, switch to sego/a custom dictionary; analysis can degrade to indexing "title + first N characters of the body" (needs product confirmation) |
| 3 | Slow queries for popular terms (df 300k+) | P99 over target | control segment count, candidate pool, WAND, concurrency cap; after measurement follow the order in §15.2 |
| 4 | Position storage bloat | index > 2× | per-field positions switch; cap `max_positions` (unlimited by default, configurable); B's completeness is stated explicitly in the docs |
| 5 | No HA on a single node | unavailable during downtime / data risk | WAL `always` option, snapshot backup, README explicitly states "not high availability" |
| 6 | Windows file lock/delete semantics differ | abnormal development environment | LOCK via O_EXCL; retry failed deletes + delayed cleanup of `.trash`; run CI on Windows |
| 7 | Dynamic field explosion (a different field name on every doc) | segment field tables bloat, schema becomes huge | limit to 64 fields/doc; **indexed fields ≤64** (`fieldMask` limit); total index fields ≤256 (non-indexed fields do not consume the mask); reject beyond the limit |
| 8 | Very large batches saturate disk/memory | OOM or IO jitter | backpressure: write requests queue when the memtable is full; batch size cap; the WAL cap triggers a flush |
| 9 | Scores not reproducible (float/concurrency) | flaky tests | single-threaded scoring baseline; fixed parameters; tolerance 1e-6; a stable tie-break chain |
| 10 | rebuild doubles disk usage | cannot rebuild | provide an offline in-place rebuild CLI; document the required space clearly |
| 11 | Prefix tree over the memory budget / extreme single-character prefixes ("的", "中") scan too much | autocomplete timeouts, RSS increase | `memory_bytes` cap + fallback ordered dictionary; `max_visit_nodes` truncation marked `truncated`; tune K/pruning after load testing; reduce the `refresh_interval` frequency if necessary |
| 12 | Autocomplete results inconsistent with search (different analyzer/field semantics) | the user clicks but cannot find it | share the same analyzer and field config; acceptance §8.1 item 14 compares against a brute-force prefix scan |
| 13 | Pinyin polyphonic/rare characters are inaccurate, pinyin building costs CPU | lower autocomplete hit rate or slower rebuilds | primary reading by default; skip unknown readings of that character (keep the initials); cap the number of variants; measure the hit rate; pinyin can be disabled entirely (`suggest.pinyin=false`) |
| 14 | Block packing/front-coding implementation bugs | wrong data reads, abnormal search | fuzz the varint/FOR codecs; byte-by-byte comparison with a naive encoding; `--verify` full validation after segment writes |
| 15 | A wrong WAND upper bound drops results | results differ from DAAT | compare DAAT and WAND implementations in full for the same query (CI gate); automatically disable WAND when business weight ≠ 0 |
| 16 | norms resident memory growth | RSS increase | 1M×3×2B is only ~6 MB; indexed fields ≤64; released when the index is deleted |

---

## 17. Architecture decision records (ADR)

| ADR | Decision | Reason |
|---|---|---|
| ADR-1 | **No mmap; uniformly ReadAt + block cache** | Windows compatibility, no extra dependencies, controllable behavior |
| ADR-2 | **No FST; front-coding blocks + block index** | memory is acceptable at the 2M-term scale (~2MB index), simple to implement |
| ADR-3 | **No Bleve/ES; in-house segment format** | the goal is lightweight and controllable; Bleve would bring heavier dependencies and a memory model |
| ADR-4 | **In-segment array accumulation + cross-segment candidate heap (modelled on Lucene's per-segment scorer)** | the per-segment array is ≤0.8 MB, saving memory; the WAND threshold is also computed per segment |
| ADR-5 | **Two-phase ranking (rel candidates → biz fusion)** | avoids reading docmeta for every candidate; degrades to pure relevance when `w_order=0` |
| ADR-6 | **Deletes only set the bitmap; physical removal at merge** | guarantees that old terms become invalid immediately after an upsert (read-your-writes) |
| ADR-7 | **Positions in a separate file, not read during scoring** | the scoring scan is large; positions are needed only for top-k |
| ADR-8 | **Dynamic fields registered automatically** | satisfies "arbitrary content"; the cost is that the schema has an upper-bound guard |
| ADR-9 | **Single writer goroutine + WAL** | concurrency correctness comes first; batch merging offsets the throughput loss |
| ADR-10 | **Rewrite the old core layer entirely** | the old implementation had 100 entries/file + read-modify-write + global state, unable to meet 1M and scoring |
| ADR-11 | **Autocomplete uses a compressed radix trie + maxDF pruning; over the limit it degrades to a disk dictionary scan** | balances ms-level latency with the 384MB memory cap; introduces no DAT/FST dependency; guarantees consistency by sharing the disk dictionary |
| ADR-12 | **Autocomplete popularity uses df first, no click logs** | zero extra storage; click popularity is P2 (needs a log pipeline) |
| ADR-13 | **Pinyin uses go-pinyin (pure Go), primary reading by default, at most 4 variants, indexed as an ordered key table rather than a second trie** | no CGO, controllable memory (~40MB); full combinations of polyphonic readings are costly, so off by default; an ordered key table is more compact than a trie and faster to build |
| ADR-14 | **postings use FOR block packing + single-level skip + block-level impacts** | aligned with Lucene's inverted block structure, saves space and supports WAND/random access; PFOR and multi-level skip lists are left to v1.1 |
| ADR-15 | **Length normalization as a separate uint16 norms array, resident in memory** | aligned with Lucene's norms file; exact lengths replace byte quantization, so BM25 has no error |
| ADR-16 | **Positions store both the token ordinal and the start rune offset** | ordinals keep phrase/stopword-gap semantics correct; offsets avoid re-analyzing the raw text for highlighting (Lucene's approach) |
| ADR-17 | **Segment-local docId + docBase, renumbered on merge (consistent with Lucene)** | isomorphic to Lucene; the per-segment score array is smaller; externally only key is used, so renumbering does not affect the API |
| ADR-18 | **Multi-value fields use valueIdx + position_gap (default 100)** | several values of the same field are analyzed independently; phrases do not cross values; highlighting outputs an array per value |

---

## 18. Correspondence with the old implementation (migration notes)

| Old | New | Description |
|---|---|---|
| Theme | Index | conceptually equivalent, with a fuller configuration |
| Doc (fixed title/author/content) | DocRecord (dynamic fields) | compatible with the old field names |
| `.plt/.plo/.plf` three inverted files | a single inverted file + sorting at query time | the old design stored one copy per sort order, 3× the space |
| `i.pli` info file | `manifest.json` + `terms.idx` | single source of truth |
| 100 entries/file, read-modify-write | immutable segments + merge | write amplification drops from O(N) to sequential writes |
| consistent-hash 10-shard skeleton | removed | unnecessary on a single node |
| global path variables + init | Engine instance + explicit config | testable |
| URL result cache for 10s | optional query cache (P2) | no caching by default, to avoid stale reads |

---

## 19. Comparison against Lucene's inverted index principles (review conclusions)

### 19.1 Conclusions

- **The skeleton is aligned**: segment-based immutable index, per-field independent inverted lists, term dictionary, postings, positions, BM25, deletes, merges, commit point, NRT — the core mechanisms of Lucene's inverted index all have a corresponding implementation in this design.
- **The review found 5 key structural gaps + 1 additional capability**, all filled in this round (§19.3): postings block packing, skip + impacts, independent norms, position ordinals, the two-phase protocol for WAND and exact total; plus multi-value fields (valueIdx + position gap).
- **4 optimizations aimed at this scenario** (§19.4): exact uint16 norms, positions carrying start offsets, an in-memory block index instead of FST, single-level skip (enough at 1M).
- **4 classes of Lucene features explicitly not done** (§19.5): payloads, BKD/vectors, compound files/index sorting, a general query DSL.
- Segment-local docId + docBase and renumbering on merge have been changed to match Lucene (§4.1, §7.1, ADR-17).
- After the additions the index size is ~**872 MB** (§3.2); the schedule adds **+8.5d** cumulatively over the initial design (4.5d for encoding alignment + 4d for segment-local IDs/multi-value fields).

### 19.2 Item-by-item comparison

| # | Lucene principle | Lucene implementation | This design | Verdict | Location |
|---|---|---|---|---|---|
| 1 | Segment-based immutable index + segment list | `SegmentInfos` + `segments_N` | immutable segments + manifest generation + CURRENT | ✅ Implemented | §5.1, §5.9, §7 |
| 2 | In-segment docId (0..maxDoc-1) + docBase | renumbered on merge | **segment-local + docBase, renumbered on merge** | ✅ Implemented (ADR-17) | §4.1, §7.1 |
| 3 | Per-field independent inverted lists | FieldInfos + per-field postings | `(term, field)` independent lists | ✅ Implemented | §4.2 |
| 4 | term dictionary: ordered prefix blocks + index | BlockTree + FST terms index | front-coding blocks + in-memory block index | ✅ Equivalent (FST saves only ~2MB) | §5.3, ADR-2 |
| 5 | postings: docId delta + block packing | PForDelta / FOR | **FOR bit-width packed blocks** | ✅ Added this round | §5.4 |
| 6 | skip data | skip interval 128 + multi-level skip list | **single-level block skip** | ✅ Added this round (enough at 1M) | §5.4 |
| 7 | impacts (block-level max tf) | ImpactsDISI | **block-header maxTF + term maxTF** | ✅ Added this round | §5.4, §8.2 |
| 8 | Term frequency packing | freq packed with docs | tf packed separately | ✅ Implemented | §5.4 |
| 9 | Positions: token ordinal + delta | packed positions | **value ordinal + ordinal + start offset delta** | ✅ Added this round | §5.4, §9.1 |
| 10 | Length normalization norms | per-field byte-quantized array | **exact uint16 array, resident** | ✅ Added this round (better precision) | §5.10 |
| 11 | Deletes | per-segment liveDocs bitset | **segment-level liveDocs + physical removal at merge** | ✅ Implemented | §5.7, §7.2 |
| 12 | Merge policy | TieredMergePolicy | tiered fanout=8 | ✅ Basically aligned (expunge deletes left to v1.1) | §7.1 |
| 13 | Commit point / write-once / checksums | `segments_N` + CRC + write-once | **manifest generation + CURRENT + per-file CRC + write-once segments** | ✅ Added this round | §5.9 |
| 14 | Near-real-time (NRT) | `IndexWriter.getReader()` | memtable immediately visible (stronger) | ✅ Superset | §6 |
| 15 | Compressed stored-fields blocks | chunked LZ4/deflate | 64-doc gzip blocks + block index | ✅ Equivalent | §5.6 |
| 16 | doc values (columnar) | numeric/sorted/sortedset | docmeta fixed-length array (numeric) | ✅ Covers what is needed | §5.5 |
| 17 | term vectors (optional) | doc→terms+positions+offsets | docTerm term string only | ⏳ v1.1 optional | §8.6 |
| 18 | Analysis chain + position increments | CharFilter/Tokenizer/TokenFilter | gse + POS filtering, **original token ordinals preserved** | ✅ Clarified this round | §9.1 |
| 19 | BM25 / Similarity | BM25Similarity | field-weighted BM25 + business score | ✅ Superset | §8.3 |
| 20 | WAND / BlockMaxWAND | ImpactsDISI + WAND | **two phases: exact total + block-max WAND** | ✅ Added this round | §8.2 |
| 21 | Multi-value fields | supported, separated by positionIncrementGap | **valueIdx + position_gap, highlighting per value** | ✅ Added this round | §4.3, §5.4, §9.4 |
| 22 | payloads | supported | not supported | ❌ Not implemented | §19.5 |
| 23 | BKD numeric index / vectors / SQL-style aggregation | points, KNN, generic facets | not done (text inverted index only; v1.0.6 supports tag facets on `keyword` fields only) | ❌ Out of scope | §19.5, §8.8 |
| 24 | Index sorting / compound files / multi-level skip list | optional | v1.1 | ⏳ Deferred | §8.6 |

> Verdict legend: ✅ implemented/aligned; ⚖️ deliberate optimization (deviates but fits this scenario better); ⏳ explicitly deferred; ❌ explicitly not done.

### 19.3 The 5 key gaps filled in this round + 1 additional capability

| # | Gap (original design) | After filling | Benefit |
|---|---|---|---|
| 1 | postings per-entry varint (~8 B/entry) | FOR block packing (~5 B/entry, self-describing bit width within the block) | space -30~40%, faster block-wise decoding |
| 2 | no skip, only term-level maxTF | block-level skip (12 B/block) + block-header maxTF + term maxTF | supports WAND pruning and O(blocks) positioning for the B endpoint |
| 3 | field length inlined in every posting (~1.5 B/entry) | separate `norms.dat` (uint16, resident once the segment is opened) | aligned with Lucene; postings become thinner; BM25 has no quantization error |
| 4 | positions store only character offsets | value ordinal + token ordinal + start offset | phrases are not misjudged by stopword gaps; highlighting needs no re-analysis; multi-value can be located |
| 5 | single-phase query accumulation, total conflicts with pruning | phase A exact total + phase B per-segment WAND | P99 improves while total stays exact (FR-4.6) |
| 6 | single-value fields, global docId | multi-value (valueIdx + gap); segment-local docId + docBase, renumbered on merge | isomorphic to Lucene; the score array drops from 1M to ≤200k per segment; multi-value highlighting output per value |

### 19.4 The 4 deliberate optimizations relative to Lucene (kept)

| Optimization | Lucene's approach | This design | Cost/benefit |
|---|---|---|---|
| Exact norms | 1-byte quantization (SmallFloat) | exact uint16 length | +4 MB, zero BM25 error |
| Positions with offsets | ordinals only, re-analyze the raw text when highlighting | ordinal + start offset (+value ordinal) | +2~3 B/occurrence, eliminates query-time re-analysis (the key to highlighting ≤3ms) |
| In-memory block index instead of FST | FST terms index | front-coding blocks + in-memory block index | ~2–4 MB at 2M terms, only ~2 MB more than FST, and it removes FST build complexity |
| Single-level skip | multi-level skip list | single-level block skip | at 1M, 300k postings are only 2344 blocks, a linear scan over skip costs 28 KB, no multi-level needed |

### 19.5 Lucene features explicitly not implemented

| Feature | Reason for not doing it |
|---|---|
| payloads (term-attached data) | no business need |
| BKD / points (numeric range queries) | text inverted index only |
| vectors / KNN / SQL-style arbitrary aggregation | out of scope (the positioning is a lightweight full-text search); v1.0.6 only does tag facets on `keyword` fields |
| compound files (CFS), index sorting | no benefit for single-node deployment |
| general query DSL / scoring plugin ecosystem | not building a general-purpose search engine |

> Multi-value fields are no longer in the "not done" list; see §19.3 item 6 and §9.4.

### 19.6 Impact on schedule, capacity and risk

- **Capacity**: the §3.2 total estimate is ~**872 MB** (docmeta grows to 32B with the new version field; postings become thinner; norms/skip/live are tiny).
- **Schedule**: **+8.5d** cumulatively over the initial design: 4.5d for encoding alignment (M1B + T3.8); about 4d for segment-local docId (T1.10, T3.9, T6.7) and multi-value fields (T1.11, T4.9).
- **Risks**:
  - Block packing/front-coding implementation bugs → fuzz + byte-by-byte comparison with a naive encoding + `--verify`;
  - A wrong WAND upper bound drops results → compare DAAT and WAND implementations in full for the same query (CI gate);
  - **Renumbering bugs on merge** → after keymap updates compare the B endpoint/search results with a "full rebuild"; validate doc counts/live counts before and after the merge;
  - **Misplaced multi-value positions/highlighting** → unit tests covering value boundaries, position_gap, empty values, over-long values;
  - norms resident memory → 1M×3×2B is only ~6 MB, manageable.