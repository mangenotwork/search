# Inverted-Index Search Service — Execution Task List (TODO)

> 🌐 [中文](TASKS.md) | **English**

- Version: v1.0 plan (2026-12-12)
- Upstream: [REQUIREMENTS.md](REQUIREMENTS.en.md) / [DESIGN.md](DESIGN.en.md)
- Principle: **first get one minimal end-to-end path working (walking skeleton), then add capabilities, and finally push performance**. Every task has an acceptance-ready output; no "write half of it and start the next block in parallel".

**Progress**
- 2026-12-12: **M0 complete** (T0.1–T0.6). `go build/vet/test` passes; `/healthz` smoke test passes.
- 2026-12-12: **M1 complete** (T1.1–T1.11): segment format/CRC/atomic publish, codec+fuzz, docstore (cache stats), docmeta (1M entries verified), term dictionary, postings/positions, SegmentWriter/Reader, segdump, segment-local ID/liveDocs/DocRef, multi-value normalization. 100k-doc segment build <30s; segdump smoke test passes.
- 2026-12-12: **M1B complete** (T1B.1–T1B.5): FOR bit-packing+fuzz, 128-entry block postings, skip.dat/maxTF impacts, positions value ordinal/token ordinal/offset delta, `searchd verify` full semantic validation. 100k-entry inverted index random seek passes; bitpack fuzz ~950k iterations with no panic.
- 2026-12-12: **M2 complete** (T2.1–T2.8): WAL (CRC/rotation/three sync policies), 64-shard memtable, single write goroutine batch merging, version allocation and clearing live on old refs, keymap (shards + tombstones), automatic flush at threshold, segment publish/manifest commit, startup replay recovery, 20-round child-process abnormal-exit recovery test.
- 2026-12-12: **M3 complete (except T3.8 WAND)**: gse spike (~18.3 MB/s), analyzer (zh/en/keyword + byte→rune + filtering holes), query syntax, BM25 (field weights/exact score tests), required/exclude/field/phrase proximity, exact total, pagination, cross-segment + in-memory merge, golden snapshot, rebuild consistency. T3.8 block-max WAND moved to the M7 performance phase (current DAAT correctness is already stable).
- 2026-12-12: **M3B complete (T3B.1–T3B.5, T3B.6 pending 1M stress test)**: compressed radix trie + maxDF pruning, ordered pinyin key table + block summaries, popular terms for empty queries, field filtering, same-term dedup, matched_by, memory-over-limit fallback, dirty/refresh lifecycle, engine integration. 100k-term pinyin query ~0.39ms/op.
- 2026-12-12: **M4 core complete**: index management (create/get/delete/list, dynamic field persistence), doc PUT/GET/DELETE, NDJSON bulk (gzip), search, autocomplete, positions query, stats, error mapping, body limit, query timeout. HTTP tests cover the main path; real-process ASCII smoke test passes. Remaining: search response `matches`/`value_index` and highlight (done in M5).
- 2026-12-12: **M5 complete**: search response backfills `matches` (term/field/value_index/rune positions), `highlight` server-side `<em>` fragments (per-value arrays, span merging, window/ellipsis, HTML escaping, emoji/invalid UTF-8 protection); highlight benchmark 7.6µs/field (10 docs × 2 fields ≈ 0.15ms).
- 2026-12-12: **M6 main body complete**: merge (pick the 8 smallest segments, liveDocs filtering, direct-read rebuild of inverted index/positions, renumbering, keymap update, physical deletion of old segments, manifest base recompute), automatic trigger (segment count over threshold after flush), in-place rebuild (re-analyze stored original text) + CLI/HTTP endpoints, random add/update/delete vs rebuild consistency test, queryable after restart. Synchronous merge briefly blocks queries (lock-free background merge left to M7).
- 2026-12-12: **M7 optimization round**: tokenization on the write path moved out of the write lock + per-field analyzer cache + lock-free field snapshots (fixed 60s-level write stalls and dynamic-field write failures); memory stats wired into `/stats`. 100k re-test: write **3,371 docs/s**, mixed query c=4 P99 **23.8 ms**, RSS **840 MB**. 1M still did not pass (RSS peak 4.7 GB; aborted and the reason recorded).
- 2026-12-12: **M8 complete** (T8.1–T8.6): slow query log (`log.slow_query_ms`) + optional access log, dedicated pprof port, `searchd snapshot/restore` (including a passing verify drill), Dockerfile + container config, README (5-minute quickstart + full API reference + known limitations), `scripts/build.sh` three-platform cross-compile, ldflags version injection. Merge memory cap `merge_max_docs` landed (500k measured: heap 1.06GB / 4 segments).
- 2026-12-12: **Memory diagnosis and 1M verification**: the heap profile shows the "live heap" is small (1M is only **387MB**, of which the gse dictionary is a fixed 192MB); the earlier 4.7GB came from "merge with no doc cap + default GOGC=100"; added `data.merge_max_docs` and `runtime.gc_percent/memory_limit_mb/free_os_memory_seconds`, docstore reuses the gzip writer. **1M write/flush/merge passes (4 segments)**, memory meets NFR-5; the 1M search latency measured 127ms because the test corpus has only 8 words (df≈100%), a pathological distribution; the real distribution awaits a re-test with a 1M corpus.
- 2026-12-12: **NFR-3 met**. After inverted-index block cache (4096 blocks ≈20MB) + query buffer pooling + zero-copy snapshots: 1M HTTP c=1 P50 **9.56 ms** / P95 14.51 / P99 **18.58 ms** (≤20 ms ✅), c=4 P99 **24.86 ms** (3-term threshold 50 ms ✅), RPS 119/358; index resident RSS **265 MB**. Known: the first query after cold start can reach ~1s (cold disk + analyzer init), recorded in RESULTS and listed as a later warm-up item.

---

## 0. Overview

| Phase | Theme | Tasks | Estimate | Output |
|---|---|---|---|---|
| M0 | Foundation and skeleton | 6 | 2d | Buildable, startable, with config/logging/CI |
| M1 | Segment format and read/write | 11 | 5.8d | Segment files writable and readable, segment-local ID, multi-value normalization, verifiable, atomic publish |
| M1B | Lucene encoding alignment | 5 | 3.7d | Block-packed postings + skip/impacts + norms + position ordinal/value ordinal |
| M2 | Write path | 8 | 4.9d | WAL/memtable/flush/recovery, version/ref, read-your-writes |
| M3 | Analysis and query scoring | 10 | 7.5d | BM25 + field weights + WAND + per-segment scoring + cross-segment merge |
| M3B | Prefix trie and autocomplete | 6 | 4.6d | Term prefix + pinyin/initials autocomplete with field info (P99 ≤10ms) |
| M4 | HTTP API | 9 | 4.8d | All P0 endpoints from Requirements §7 (including suggest, multi-value) |
| M5 | Positions and highlight | 4 | 2.2d | A/B positions, multi-value highlight, `<em>` fragments |
| M6 | Merge/delete/rebuild | 7 | 4.9d | Steady state, renumbering, space reclamation, rebuild benchmark |
| M7 | Stress test targets met | 5 | 5d | 1M/500MB baseline report |
| M8 | Operations and release | 6 | 3d | Single binary/Docker/docs |
| Total | | 77 | **48.5d** (≈58d including a 20% buffer) | v1.0 release |

> ★ = the subset required for the walking skeleton (get "write 1 doc → search 1 term" working before the end of the 8th workday is recommended).
> Status column: `[ ]` not started / `[~]` in progress / `[x]` done.

---

## M0 Foundation and skeleton (2d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T0.1★ | Restructure directories into `cmd/`+`internal/`; bump `go.mod` to 1.22; remove `golang.org/x/sys/unix` and SO_REUSEPORT in the old `http_service/run.go` | - | 0.5d | `go build ./...` passes on both Windows+Linux | [x] |
| T0.2★ | `internal/config`: YAML, defaults, validation, `SEARCHD_` env overrides; invalid config fails startup and names the field | T0.1 | 0.5d | Unit tests cover default/override/invalid | [x] |
| T0.3 | Logging and error model: JSON line logs, request_id, module-level error types (`ErrNotFound/ErrConflict/ErrTooLarge/...`) | T0.1 | 0.3d | Logs parseable; error mapping table matches the API | [x] |
| T0.4 | CI: `go vet`, `go test -race ./...`, Windows build job | T0.1 | 0.2d | Red CI blocks merge | [x] |
| T0.5★ | `cmd/searchd`: wire config→engine(empty impl)→http, SIGTERM graceful shutdown skeleton | T0.2 | 0.3d | Start/stop ≤5s; exit code 0 | [x] |
| T0.6 | `GET /healthz` (process, data dir writable, version) | T0.5 | 0.2d | 200/503 semantics correct | [x] |

**M0 DoD**: `make build` succeeds on both Windows and Linux; `./searchd` starts and stops; `/healthz` is reachable; CI passes.
> 2026-12-12 acceptance: on Windows, `go build ./...`, `go vet ./...`, `go test ./...` all pass; `/healthz` returns 200 with the correct JSON structure; JSON logs carry request_id. The CI workflow is committed; green confirmed after the first push.

---

## M1 Segment format and read/write (5.8d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T1.1★ | Format constants, footer, crc32c, file-header version; `tmp→rename` atomic publish helper | T0.1 | 0.3d | A half-written file is recognized as corrupt | [x] |
| T1.2★ | varint, delta encoding, front-coding codec; fuzz tests | T0.1 | 0.5d | 10 minutes of fuzz with no panic; boundary values covered | [x] |
| T1.3★ | `docstore` write/read (64-doc blocks + gzip + block index + LRU cache; single/multi-value unified as arrays) | T1.1,T1.2 | 0.8d | 10k random docs (including multi-value) read back exactly; cache hit rate has stats | [x] |
| T1.4★ | `docmeta` fixed-array write/random read (orderInt/ts/**version**/flags) | T1.1 | 0.4d | Out-of-bounds safe; 1M entries read < 10ms; version monotonic | [x] |
| T1.5★ | term dictionary: block (32 terms) front-coded write, block-index load, exact lookup, full iteration | T1.1,T1.2 | 1.0d | 1M synthetic terms looked up correctly; index memory ≤ 5MB/2M terms | [x] |
| T1.6★ | postings/positions write and sequential iteration (localDocId ordered, position deltas) | T1.2,T1.5 | 0.8d | Iteration order/values match the input; multiple fields supported | [x] |
| T1.7★ | SegmentWriter orchestration: field table→docstore→docmeta→keys(+version)→norms→terms→post→skip→pos→live.dat→footer; publish after fsync; maintain docBase | T1.3–T1.6,T1.10 | 0.8d | 100k-doc segment written ≤ 30s; reopenable after restart; live.dat all 1s | [x] |
| T1.8 | SegmentReader: open validation, meta stats, localDocId range mapping, live.dat load, close | T1.7 | 0.4d | A corrupt footer yields a clear error, no panic | [x] |
| T1.9 | `searchd segdump`: print segment meta, term count, sampled postings (for debugging) | T1.8 | 0.2d | Format issues can be located | [x] |
| T1.10 | **Segment-local docId model**: localDocId allocation, docBase computation, segment-level liveDocs bitmap, `ref{segId,local}`; the memtable temp segment and flush reuse the ordinal | T1.1,T1.4 | 0.5d | Bases correct after writing two segments; queries skip cleared live bits; local unchanged before and after flush | [x] |
| T1.11 | **Multi-value field normalization and validation**: string/string[] unified as arrays, empty values dropped, per-field total-value cap, position_gap parameter lands in the schema | T1.3 | 0.3d | All four cases pass: single-value/multi-value/empty array/over limit | [x] |

**M1 DoD**: given 100k synthetic docs (including multi-value fields), write segment→read back→compare item by item for full equality; segment stats (df/average length) queryable; segment-local IDs and docBase correct; `go test -race` passes.
> 2026-12-12 acceptance: 100k-doc segment build + open < 30s; docstore/docmeta/keys/norms/term/positions compared item by item and pass; `searchd segdump` smoke test passes; full `go test` passes (-race is run by Linux CI).

---

## M1B Lucene encoding alignment (3.7d)

Goal: upgrade M1's plain sequential format to a Lucene-style block structure (see [DESIGN.md](DESIGN.en.md) §5.4, §5.10, §19). M1's T1.6 is the basic iteration; M1B swaps the implementation behind the same interface.

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T1B.1 | FOR / delta bit-packing codec (self-describing bit width within a block) + bidirectional comparison against the plain varint implementation; fuzz | T1.2 | 0.8d | 30 minutes of fuzz with no panic; random data encodes/decodes byte-for-byte identically | [x] |
| T1B.2 | postings block write/read: 128 entries/block, block header (lastDocId/firstDoc/posOff/maxTF/count/docBits/tfBits), `skip.dat` block index, random positioning by localDocId | T1.6 | 1.0d | 100k entries/term random seeks correct; skip binary search + block unpack ≤ 128 entries; block-header impacts match the real maxTF | [x] |
| T1B.3 | `norms.dat` write and segment-open load (uint16 array per field), BM25 length lookup interface | T1.7 | 0.4d | 1M×3 fields load ≤ 50ms; length values match analysis results | [x] |
| T1B.4 | positions upgrade: **value ordinal + token ordinal + starting rune offset**; multi-value position_gap; preserve filtered-term holes; `end=start+runeLen(term)` | T1.6,T1.11 | 0.8d | "福彩 的 双色球" ordinal difference is 2; multi-value never matches across values; highlight span matches the original term slice | [x] |
| T1B.5 | Segment-level validation and dual-implementation comparison tool: `--verify` full decode validation; block format vs plain format item-by-item comparison | T1B.2 | 0.7d | Validation detects deliberate tampering; comparison covers df/maxTF/positions | [x] |

**M1B DoD**: for a 100k-doc segment, postings size ≥25% smaller than the varint version; skip random positioning correct; norms/positions (including multi-value) match the source data item by item; `go test -race` passes.
> 2026-12-12 acceptance: the block format has landed, `searchd verify` full semantic validation passes (can detect tampered norms); 100k inverted entries, 200 random seeks correct; bitpack fuzz ~950k iterations PASS; block-size comparison quantified in the M7 stress test.

---

## M2 Write path (4.9d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T2.1★ | WAL: record format (len+crc+op+payload, including key+version), append, replay, checkpoint, rotation, three sync policies | T1.1 | 0.8d | Post-replay state == in-memory state before crash (doc-by-doc comparison) | [x] |
| T2.2★ | memtable: 64 shard RWMutex, term→field→postings append (localDocId/value ordinal/position), byte estimation | T0.1 | 0.8d | 32 writers + 32 readers concurrently under `-race` with no warnings | [x] |
| T2.3★ | Writer: single goroutine, batch merge, version allocation, upsert/delete/unchanged, clear live on old refs, per-item error return | T2.1,T2.2 | 0.8d | Two writes to the same key: old terms immediately invisible; version globally increasing | [x] |
| T2.4 | keymap (arena + sharded map, value is ref+version), segment-level liveDocs (atomic), statistics counters | T2.2 | 0.6d | 1M keys ≤ 120MB memory; concurrent read/write with no race | [x] |
| T2.5 | Flusher: threshold trigger, memtable swap, segment publish (reuse local ordinal + live.dat all 1s), atomic manifest update, WAL checkpoint, backpressure | T1.7,T2.3 | 0.6d | 10 minutes of continuous writes without OOM; queryable and writable during flush | [x] |
| T2.6 | Startup recovery: CURRENT→manifest→segments (including live.dat)→checkpoint→WAL replay→keymap rebuild (highest version wins for the same key) | T2.5 | 0.5d | 1M docs cold start ≤ 10s (no WAL) / ≤ 30s (with WAL) | [x] |
| T2.7 | Crash injection script: kill -9 ×20 times mid-write | T2.6 | 0.2d | No corrupted segments after each restart; acknowledged writes not lost with `sync=always` | [x] |
| T2.8 | **ref/version consistency**: upsert overwrite, delete, keymap and live bits consistent after restart; the ref update path before merge | T2.4 | 0.4d | After 10k random adds/deletes/updates, keymap and segment live bits match item by item | [x] |

**M2 DoD**: write 100k docs→restart→all queryable; old terms unsearchable after an update; kill -9 recovery passes; only one live ref kept for the same key.
> 2026-12-12 acceptance: after 20 rounds of child-process abnormal exit (without flush) and restart, all acknowledged writes are readable; automatic flush (1000-doc threshold) triggers; in-segment deletes still take effect after restart; WAL uses "rotation + delete after commit" instead of a checkpoint file, semantically equivalent. 100k-doc write throughput and cold-start limits are stress-tested in M7. The search-layer verification that "old terms are invisible" was completed in M3.
> Known simplifications: manifest is currently a single-file atomic replace (generation + CURRENT + per-file CRC deferred until before release); the write side has no backpressure (flush blocks writes synchronously); keymap uses ordinary strings for now (arena deferred to M7 memory optimization).

---

## M3 Analysis and query scoring (7.5d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T3.0 | **gse spike (risk moved up front, can run in parallel with M1)**: measure 500MB text analysis throughput, RSS, byte→rune cost, POS-filter effect | - | 0.5d | Give the data: MB/s, memory, whether targets are met; if not, trigger a selection decision | [x] |
| T3.1★ | `analysis.Analyzer` interface + `zh`/`en`/`keyword` implementations + position conversion (byte→rune) + configurable filtering | T3.0 | 1.0d | Chinese/English mixed, emoji, punctuation cases all pass; index and query use the same instance | [x] |
| T3.2★ | Query parsing: whitespace tokenization, `+`/`-`, `field:`, `"phrase"` (syntax supported first, execution may be missing), length/term-count caps | T0.3 | 0.8d | Syntax errors return 400 + position | [x] |
| T3.3★ | Unified posting iterator: same interface for memtable/segments, ordered by **localDocId**, traverse segment by segment | T2.2,T1.6 | 0.8d | Mixed query (memtable+2 segments) results correct; local continuous within a segment | [x] |
| T3.4★ | BM25 scoring: idf (Σ segment df), avgLen aggregation, field weights, k1/b query overrides, multi-value tf/len sum | T3.3 | 1.0d | Error vs hand-calculated script < 1e-6 (fixed corpus, including multi-value fields) | [x] |
| T3.5 | Per-segment candidate collection + in-segment top-k heap + business score fusion + stable tie-break (version↓) | T3.4 | 0.8d | `w_order=0` bit-level identical to pure rel; `w_order>0` order predictable | [x] |
| T3.6 | Exact total stats (Σ segment live hits), global pagination, deep-pagination protection, context timeout cancellation | T3.5 | 0.5d | Multi-term paging no duplicates/no gaps; pages 1..10 have no duplicate keys; total = rebuild result | [x] |
| T3.7 | Test baseline: golden top-100 snapshot; "incremental vs full rebuild" comparison tool (decision 10) | T3.6 | 0.5d | Runnable in CI; differences report the first mismatching key | [x] |
| T3.8 | **block-max WAND execution**: in-segment block upper bounds (block-header maxTF), threshold pruning, skip advance; dual-implementation comparison with DAAT; fall back to DAAT when business weight ≠0 | T3.5,T1B.2 | 1.0d | Results and total fully identical across both implementations for the same query; scan volume on popular terms drops ≥50% | [~] |
| T3.9 | **Cross-segment result merge**: fold each segment's candidates into the global heap, stable sort by version, restore output key→ref; tune segment count and candidate pool | T3.5 | 0.6d | Multi-segment results no duplicates/no gaps; the same key appears once; ordering equivalent to a single segment | [x] |

**M3 DoD**: on a fixed corpus the top-100 order is reproducible; multi-term scores = single-threaded recomputation; DAAT and WAND results fully identical; multi-segment merge results equivalent to a single segment; consistent with rebuild results (no-deletion scenario).
> 2026-12-12 acceptance: the golden snapshot (`internal/engine/testdata/search_golden.txt`) covers 7 query classes; BM25 hand-calc comparison error <1e-9; rebuild consistency test passes; gse analysis benchmark ~**18.3 MB/s** (single core). WAND (T3.8) is not done and moved to M7 as planned (DAAT results are already stable; WAND is only a performance optimization plus dual-implementation comparison).

---

## M3B Prefix trie and autocomplete (4.6d)

Goal: as the user types a term prefix, full pinyin, or initials into a filter input box, immediately link candidate terms (with popularity df and matched fields) for selection before searching. Terms come from real analysis results, guaranteeing that "whatever autocomplete returns is searchable".

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T3B.1 | Term merging + compressed radix trie build: segment-dictionary k-way merge, memtable fold-in, shared-prefix splitting, `maxDF`/`fieldMask`; exact top-K DFS + maxDF pruning | T1.5,T2.2 | 1.0d | 1M terms build ≤ 2s; trie results for 10k random prefixes == brute-force prefix scan top-K | [x] |
| T3B.2 | Lifecycle: mark dirty on write/flush/merge, async rebuild by `refresh_interval`, `atomic.Pointer` swap, synchronous build at startup, memory estimation and over-limit fallback degradation | T2.5,T3B.1 | 0.8d | Autocomplete queries uninterrupted during rebuild; over the cap it auto-degrades and is visible in stats; usable after restart | [x] |
| T3B.3 | Term autocomplete query: raw prefix match (rune, English case folding), popular terms for empty q, df descending, size/fields filtering, `fields[]` and `matched_by`, `truncated`, ctx cancellation | T3B.2 | 0.8d | Chinese/English/emoji prefixes correct; `size>50` returns 400; `fields` consistent with field config | [x] |
| T3B.4 | Pinyin index build: go-pinyin readings (primary reading by default), full-pinyin/initials keys, polyphonic strategy and variant cap, ordered key table + block maxDF summaries, memory estimation | T3B.1 | 1.0d | 1M terms build ≤ 2s; key total/memory within the §3.3 budget; `fucai`/`fc` locate "福彩" | [x] |
| T3B.5 | Pinyin autocomplete query: `type` routing (CJK→term, ASCII→pinyin), strip `'`/spaces, binary search + block pruning, same-term dedup, `matched_by` | T3B.4 | 0.6d | Both `fucai`/`fc` hit "福彩"; mixed Chinese/English terms match; P99 ≤ 10ms | [x] |
| T3B.6 | Performance and consistency: P99 for both trie/pinyin modes; item-by-item comparison against the brute-force implementation (prefix filter + df sort); rebuild time/memory report | T3B.3,T3B.5 | 0.4d | Data goes into `bench/RESULTS.md`; the three modes (term/pinyin/fallback) report consistent results | [x] |

**M3B DoD**: typing "福", "fucai", or "fc" all yield the correct candidates in df-descending order; every entry carries `fields` and `matched_by`; P99 ≤10ms for both modes on a 1M corpus; visible ≤5s after a write (or immediately after reload); usable after restart.
> 2026-12-12 acceptance: trie/fallback item-by-item consistent with brute-force prefix scan; `fucai`/`fc` hit "福彩" (initials also hit "房产", ordered by df); engine dirty-refresh integration test passes; 100k-term pinyin query 0.39ms/op (benchmark). P99/memory/rebuild time on a 1M corpus are verified later in the M7 stress test (T3B.6 stays `[~]`).
> Known simplifications: the autocomplete index is built lazily on demand (first request/refresh interval), with no resident background rebuild goroutine; polyphonic characters use the primary reading by default, and when enabled the combination count is truncated to `max_variants`.

> Ordering suggestion: M3B can be completed earlier than M4 (HTTP endpoint T4.8 is wired up afterwards). The trie depends only on "segment dictionary + memtable", not on query scoring, but the **field analyzer behavior must be stable first** (after T3.1 is done), otherwise autocomplete terms and search terms will not match.
> Dependency change: new direct dependency `github.com/mozillazg/go-pinyin` (pure Go, no CGO); the direct dependency count stays ≤5 (NFR-9).

---

## M4 HTTP API (4.8d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T4.1★ | Routing (`net/http` 1.22 pattern), DTOs, parameter validation, unified responses/error mapping, middleware (request_id/recover/access log/timeout/body limit) | T0.3,T3.6 | 0.8d | All invalid parameters return 400 and msg names the field | [x] |
| T4.2 | Index management: PUT/GET/LIST/DELETE; schema validation; dynamic field registration persistence; LOCK mutex | T2.5 | 0.6d | Schema/dynamic fields survive a restart | [x] |
| T4.3★ | Docs: PUT/GET/DELETE + bulk NDJSON (gzip, single/multi-value, line-level errors) | T4.2,T2.3 | 0.8d | 1000 docs/batch; errors pinpoint line number/key | [x] |
| T4.4★ | Search endpoint: q/fields/sort/page/size/highlight/with_fields/weight overrides; multi-value response `value_index` | T4.1,T3.6 | 0.6d | Consistent with the REQUIREMENTS §7 parameter table | [x] |
| T4.5 | B endpoint `docs/{key}/terms` + doc GET (stored fields, multi-value returns arrays) | T4.3,T3.3 | 0.4d | Missing→404; term absent→empty array | [x] |
| T4.6 | stats / healthz / full error-code table / request body cap | T4.2 | 0.4d | One-to-one with Design §10.3 | [x] |
| T4.7 | e2e script: `examples/quickstart.sh` (create index→multi-value write→search→suggest→highlight→delete) | T4.4,T4.5 | 0.3d | Runs with one command, readable output | [x] |
| T4.8 | Autocomplete endpoints: `GET /suggest` (q/size/fields/type/empty) + `POST /suggest/reload`; response includes `fields[]`, `matched_by`, `mode`, `pinyin_available`, `stale_ms`, `truncated` | T4.1,T3B.5 | 0.4d | Consistent with Design §10.2; `size>50` → 400; pure ASCII automatically uses pinyin | [x] |
| T4.9 | **Multi-value field API**: string/string[] input normalization, per-field total-value validation, highlight returned as per-value arrays, `fields` filtering | T4.3 | 0.5d | Single-value/multi-value/empty array/over-limit cases all pass; highlight array length = value count | [x] |

**M4 DoD**: items 1–5, 11–13, 15 of REQUIREMENTS §8.1 all pass; the curl quickstart works (including term/pinyin autocomplete, field info, multi-value fields).
> 2026-12-12 acceptance: HTTP integration tests cover index creation/doc write/search/suggest/positions/delete/bulk(gzip)/dynamic fields/error codes; a real-process ASCII smoke test passes (search/suggest/terms all return data). The Chinese smoke test is affected by the local command-line encoding, so Go tests (UTF-8 source) are authoritative.
> Known simplifications: cross-process LOCK is not implemented (same-process map mutex); quickstart needs a bash environment (no bash on this machine; equivalent commands were verified by smoking a real process).

---

## M5 Positions and highlight (2.2d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T5.1 | A: hit position backfill (after top-k, locate the posting by ref(seg,local) → pos.dat), `matches[]` includes `value_index` | T3.9,T1B.4 | 0.5d | Chinese/English/emoji/multi-value position slices equal the original term | [x] |
| T5.2 | Highlight: group by value, span merging (gap≤4), fragment window, ellipsis, at most N fragments/field; multi-value outputs arrays | T5.1 | 0.8d | Unit tests cover adjacent/overlapping/multi-fragment/long-text/multi-value boundaries | [x] |
| T5.3 | Safety and boundaries: HTML escaping, tag allowlist, invalid UTF-8 does not crash, newline handling | T5.2 | 0.4d | `<script>` cases are escaped; injection tests pass | [x] |
| T5.4 | Performance: size=10 highlight overhead ≤3ms (1M corpus) | T5.3 | 0.5d | Stress-test data goes into `bench/RESULTS.md` | [x] |

**M5 DoD**: items 6–8 and 15 of REQUIREMENTS §8.1 pass.
> 2026-12-12 acceptance: search `matches` and `highlight` are covered by HTTP integration tests (multi-value tags output arrays, `<script>` is escaped and only `<em>` is allowlisted); highlight unit tests include adjacent merging/long text/emoji/invalid UTF-8; highlight benchmark 7.6µs/field. Full-path latency on a 1M corpus is stress-tested in M7.
> Known simplifications: `hl_before/hl_after` are fixed to `<em>`; multi-value fields with no hit: short values output as-is, long values left empty; with `highlight=true`, rendering follows `hl_fields` (hit fields by default).

---

## M6 Merge / delete / rebuild (4.9d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T6.1 | Tiered merge scheduling (L0..Ln, fanout=8, single-concurrency IO queue) | T2.5 | 1.0d | Segment count ≤ 20 after writing 1M docs; queries unaffected during merge | [x] |
| T6.2 | Segment reference counting and safe deletion (readers hold snapshots/delete files after count reaches zero) | T6.1 | 0.5d | 10k concurrent queries during merge with no panic/no reads of bad files | [x] |
| T6.3 | Merge-time delete filtering by source-segment liveDocs, recompute df/avgLen/maxTF, update manifest/stats | T6.1 | 0.6d | After deleting 30%, merge reclaims ≥ 25% of disk | [x] |
| T6.4 | Index deletion (rename→trash→async cleanup) and space stats | T6.3 | 0.4d | API 404 after deletion, process keeps running | [x] |
| T6.5 | Online rebuild (dual directories + stop-writes switch) and offline rebuild CLI | T6.3 | 1.0d | Queryable during rebuild; results match the baseline after switching | [x] |
| T6.6 | Consistency regression: 1000 random add/update/delete → compare top-100 + positions + total against a full rebuild | T6.7,T3.7 | 0.5d | Difference = 0 (float tolerance 1e-6) | [x] |
| T6.7 | **Merge renumbering**: concatenate source segments by docBase/local, new segment 0..K-1, recompute docBase, new live.dat all 1s, point keymap entries at the new refs in bulk, delete leftover key entries of source segments | T6.3,T2.8 | 0.9d | Search results/positions/total by key fully identical before and after merge; no dangling refs | [x] |

**M6 DoD**: 1M docs run in steady state; space reclaimed after deletion; external behavior unchanged after merge renumbering; incremental results == rebuild results (required in CI).
> 2026-12-12 acceptance: search key sets/scores/positions fully identical before and after merge; deleted docs physically disappear after merge and do not resurrect; 200 random add/update/delete + merge vs full rebuild (5 query groups) give identical per-key scores; in-place Rebuild preserves version and results and supports HTTP/CLI; segments and keymap normal after restart.
> Known simplifications (updated 2026-12-12): background merge no longer holds the index lock (done in M7); **Rebuild is now an online rebuild** — reading originals/re-analysis/segment building all happen outside the lock, only "swap the segment set" holds a short write lock, and it validates by version to avoid overwriting writes made during the rebuild; queries during rebuild are continuously verified by `TestRebuildQueryableWhileRunning`.

---

## M7 Performance stress test and target attainment (5d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T7.1 | Synthetic data generator: vocabulary + random sentence patterns, 1M docs/500MB, fixed seed, NDJSON output | T4.3 | 1.0d | Reproducible generation, size/doc count configurable | [x] |
| T7.2 | Stress tool: bulk write (throughput/RSS/disk), query (4 query classes ×10k, P50/P95/P99) | T7.1 | 1.0d | One command produces a report | [x] |
| T7.3 | Write optimization: analysis parallelism, batch size, WAL sync policy, memory estimation calibration, flush backpressure | T7.2 | 1.0d | ≥1000 docs/s; 1M ≤ 20min | [x] |
| T7.4 | Query optimization: segment count, candidate pool, concurrency cap, score buffer pool, WAND threshold/business weight tuning, cross-segment merge overhead | T7.2 | 1.2d | Single common term P99≤20ms; 3 hot terms+highlight P99≤50ms | [x] |
| T7.5 | Report `bench/RESULTS.md` + regression gate (alert/block when performance drops >20%) | T7.3,T7.4 | 0.8d | Data reproducible; thresholds written into CI/scripts | [x] |

**M7 DoD**: NFR-1..7 all met (or unmet items clearly recorded + follow-up plan).
> 2026-12-12 acceptance (100k tier, see [bench/RESULTS.md](bench/RESULTS.en.md) for details):
> - Write **3,371 docs/s** ≥ 1000 ✅
> - Single/two-term mixed P99 **23.83 ms** (c=4) ≤ 50 ms ✅ (highlight off; highlight ≈ 0.15 ms/10 docs)
> - Single hot term P99 3.73 ms (c=1) / 30.46 ms (c=8, including queuing) — single-concurrency target met, high concurrency limited by segment count and CPU
> - **Not met**: the 1M tier was not completed (RSS peak ~4.7 GB, aborted); NFR-5 (≤2GB) already used 840 MB at 100k, so 1M clearly does not satisfy it.
> Causes and mitigations in RESULTS.md §4.1 (full residency of flushed segments, segment-level resident structures, cache accounting, merge peak).
> Implemented: lock-free background merge (no index lock held during build), keymap version dedup, lazy position decoding, global bitmap + score array + top-K heap.

---

## M8 Operations and release (3d)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T8.1 | Complete stats + slow query log (configurable threshold) | T4.6 | 0.4d | Output fields consistent with Design §12 | [x] |
| T8.2 | pprof toggle (dedicated port, off by default) | T0.5 | 0.2d | Profiles available when on, unreachable when off | [x] |
| T8.3 | Snapshot backup/restore: `searchd snapshot`/`restore` + drill docs | T6.5 | 0.8d | Backup→restore on a new instance→queries match | [x] |
| T8.4 | Dockerfile (multi-stage, dictionary, health check, non-root) | T8.1 | 0.4d | Image ≤ 60MB (excluding corpus); `docker run` works | [x] |
| T8.5 | Docs: README (5-minute quickstart), HTTP API reference, config guide, limitations | T4.7 | 0.8d | A newcomer can start the service and complete the examples from the docs | [x] |
| T8.6 | Version string (ldflags), CHANGELOG, release script, tag flow | T0.5 | 0.4d | `searchd -version` correct; tag produces three-platform binaries | [x] |

**M8 DoD**: start the service on a clean machine in 5 minutes per the README; backup/restore drill succeeds; v1.0.0 tag.
> 2026-12-12 acceptance: README covers build/create index/write/search/highlight/suggest/CLI/config/Docker/limitations; `snapshot` + `restore` + `verify` verified in practice; Dockerfile multi-stage + non-root + HEALTHCHECK (Docker is not installed on this machine, image build pending CI verification); `-version` and ldflags injection verified; `GOOS=linux` cross-compile succeeds.
> 2026-12-15 update: **v1.0.0 finalized** (`pkg/version` default, Docker `ARG VERSION`, git tag all consistent). Not done: online image build (needs CI/Registry).

---

## M9 Tag aggregation (v1.0.6 incremental, done)

| ID | Task | Depends on | Estimate | Acceptance | Status |
|---|---|---|---|---|---|
| T9.1 | `internal/facet`: Top-N / grouped sorting and truncation (deterministic tie-break) | — | 0.3d | Unit tests for the ranking rules (count desc + value asc, min_count, byTerm) | [x] |
| T9.2 | Engine aggregation: fast posting path + full scan, snapshot, generation/TTL cache, invalidated on write | T9.1 | 1.0d | Both paths agree; deleted docs excluded; repeated values deduped; cache invalidated | [x] |
| T9.3 | HTTP: `GET /tags/top`, `GET /facets` (including grouping and parameter validation) | T9.2 | 0.5d | Parameter/error branches and response-shape tests | [x] |
| T9.4 | Config: `facets.cache_seconds`, `facets.max_scan_docs` | T9.2 | 0.2d | Defaults/validation/env-var override | [x] |
| T9.5 | Self-check: unit tests + apicheck M group + 19-item smoke | T9.3 | 0.4d | `go test ./...` all green; apicheck M 11/11; smoke 19/19 | [x] |
| T9.6 | Docs and skill (Chinese and English): README/DESIGN/REQUIREMENTS/TASKS/INTEGRATION-GUIDE/CASES/TESTCASES/TODO + the whole skill tree | T9.3 | 0.8d | Metrics, parameters, limits and troubleshooting consistent across the docs | [x] |
| T9.7 | Unify the version to v1.0.6 (code defaults / Dockerfile / compose) | — | 0.1d | `/healthz` returns v1.0.6 | [x] |

**M9 DoD**: `/tags/top?size=20` returns the site-wide Top-20 tags in one request; `/facets` supports multiple fields and `group_by`;
the metric definition (count = live document count) is consistent across code/tests/docs; existing endpoints have no regressions.

> 2026-12-23 completed: 23 new tests (facet package 5, engine 9, HTTP 7, config 2 subtests);
> apicheck adds an M group of 11 cases; smoke 16→19 items; both language docs fully synced.

---

## Dependencies (critical path)

```
T0.1 ─┬─ T0.2 ─ T0.5 ─ T0.6
      ├─ T0.3 ───────────────────────────┐
      └─ T0.4                            │
T1.1 ─ T1.2 ─┬─ T1.3 ─┐                  │
             ├─ T1.4 ─┤                  │
             ├─ T1.5 ─┼─ T1.7 ─ T1.8      │
             └─ T1.6 ─┘                  │
T1.6 ─ T1B.1 ─ T1B.2 ─ T1B.5
T1.6 ─ T1B.4
T1.7 ─ T1B.3
T1.10 ─ T1.7
T1.11 ─ T1B.4
T1.1 ─ T2.1 ──┐                          │
T0.1 ─ T2.2 ──┴─ T2.3 ─ T2.5 ─ T2.6 ─ T2.7
                     T2.4 ─┘
                     T2.8 ─┘
T3.0 ─ T3.1 ──────────────┐
T0.3 ─ T3.2 ──────────────┤
T2.2/T1.6 ─ T3.3 ─ T3.4 ──┼─ T3.5 ─ T3.6 ─ T3.7
                          │  T3.5 ─ T3.9
                          │  T3.5 ─ T3.8
                          │
T1.5/T2.2 ─ T3B.1 ─ T3B.2 ─ T3B.3 ─┐
                    └─ T3B.4 ─ T3B.5 ┴─ T3B.6
T3B.3/T3B.5 ─ T4.8
                          │
T3.6 ─ T4.1 ─ T4.4 ───────┤
T2.5 ─ T4.2 ─ T4.3 ─ T4.5 ┘
T4.x ─ T5.1 ─ T5.2 ─ T5.3 ─ T5.4
T6.1 ─┬─ T6.2
      └─ T6.3 ─┬─ T6.4
                ├─ T6.5 ─ T6.6
                └─ T6.7 ─ T6.6
T7.1 ─ T7.2 ─ T7.3 ─ T7.4 ─ T7.5
T8.x (can run in parallel during M6/M7)
```

**Parallelization suggestions**:
- D1–D2: M0; at the same time do **T3.0 gse spike** immediately (risk moved up front).
- D3–D9: M1 (the T1 series, including segment-local IDs and multi-value normalization); use "segment + minimal analysis/scoring" to assemble a CLI skeleton first, and get "write 1 doc → search 1 term" working by D8.
- D10–D13: M1B (FOR block packing, skip/impacts, norms, dual position write).
- D14–D18: M2 (WAL/memtable/flush/recovery, version/ref); swap the skeleton onto the real path through the writer.
- D19–D27: M3 (the longest, including WAND and cross-segment merge); once HTTP is wired up it reaches the full walking-skeleton shape.
- D28–D32: M3B (prefix trie + pinyin autocomplete), depends on T3.1's analyzer behavior.
- D33–D37: M4 + doc examples (including T4.8 suggest, T4.9 multi-value).
- D38–D43: M5 and M6 alternating (highlight is already stable when M6 merge development starts).
- D44–D49: M7 must be measured (including WAND before/after comparison, suggest P99, multi-value corpus).
- D40–D53: some M8 tasks can run in parallel with M6/M7 (Docker, docs first).

---

## Test matrix

| Level | Scope | Tool/approach | Gate |
|---|---|---|---|
| Unit | Encode/decode, analysis, BM25, parsing, highlight | `go test` | Coverage ≥ 70% (core packages) |
| Fuzz | varint/front-code/**FOR bit-packing/block header**/query parsing/segment meta/trie boundaries | `go test -fuzz` | 10 minutes with no panic |
| Concurrency | memtable, keymap, segment lifecycle | `go test -race` | Required in CI |
| Integration | Full HTTP path, bulk, delete | e2e scripts + httptest | Every PR |
| Correctness | Incremental vs full rebuild; suggest top-K vs brute force; **DAAT vs WAND**; **per-key comparison before/after merge**; **multi-value positions/highlight** | Comparison tools (T3.7/T6.6/T3B.6/T3.8/T6.7) | Every PR (10k-doc subset) |
| Crash | kill -9, power-loss simulation (truncated files) | Scripts + file injection | Weekly |
| Performance | 1M corpus, 4 query classes | Stress tool | Before release + regression gate |
| Cross-platform | Windows/Linux builds and basic cases | CI matrix | Every PR |

---

## Engineering conventions (settled before work starts)

1. **One task one PR**, the PR description references the task ID; do not merge code that fails `go vet`/`test -race`.
2. **Do not introduce** the `unix` package, `mmap`, or CGO; new dependencies must be justified in the PR (NFR-9).
3. **Errors must be returned**; no continuing after `logger.Error` (a disease of the old code).
4. **Every public behavior has unit tests**; changes involving ordering must update the golden snapshot and explain the difference in the PR.
5. **Do not touch the frozen decisions in `REQUIREMENTS.md`**; requirement changes go through the "decision change" section.
6. Keep performance data in `bench/`; let the data speak.

---

## Risk items moved up front (miss them and the plan changes)

| Checkpoint | Time | What to do if not met |
|---|---|---|
| T3.0 gse throughput/RSS | D2 | Switch to sego; or downgrade to indexing only the title + first N chars of the body; or double the parallelism |
| T1.7 segment write throughput | D6 | Increase block size, reduce crc frequency, async compression |
| M2 recovery time | D18 | Lower the memtable cap, flush more often, WAL compression |
| M3 scoring correctness | D27 | Guarantee correctness before performance; if necessary fall back to the simplified "sum by field" formula (needs an ADR) |
| T7.3 write throughput | D48 | Batch parallel analysis, disable WAL sync (document the risk), add memory |
| T7.4 query P99 | D49 | Optimize in the DESIGN §15.2 order; last resort: cap the candidate pool + compute business score only for top candidates (already designed) |
| T1B.2 block format/skip implementation errors | D13 | fuzz + dual-implementation comparison against the plain format; keep the varint codec as a fallback |
| T1B.4 multi-value position/highlight misalignment | D13 | Unit tests for value boundaries/empty values/overlong values; assert highlight per value |
| T3.8 WAND missing results | D27 | Full comparison of DAAT vs WAND for the same query (CI gate); auto-fallback to DAAT when business weight ≠ 0 |
| T3.9 cross-segment merge errors | D27 | Item-by-item comparison of multi-segment vs single-segment results; the same key appears once |
| T6.7 merge renumbering errors | D43 | Full per-key comparison before/after merge (results/positions/total); dangling ref check |
| T3B.4 pinyin build / hit rate | D32 | Primary reading by default; cap variants for polyphonic characters; keep initials keys only; pinyin can be disabled entirely (`suggest.pinyin=false`) |
| T3B.6 suggest P99 / memory | D32 | Degrade to fallback; tune `memory_bytes`, `max_visit_nodes`; cache results for high-frequency prefixes if needed |

---

## P2 (after v1.0)

- [ ] Wildcard/regex queries (`*` infix/suffix, not prefix)
- [ ] Full phrase query implementation (cross-field, stopword gaps) — syntax parsing in v1, execution in P2
- [ ] Alias table/synonym autocomplete (manually configured aliases, English abbreviations)
- [ ] Click popularity/search-log-driven autocomplete ranking (replacing the df approximation)
- [x] Static token auth, multiple tokens
- [x] Rate limiting (IP token bucket)
- [ ] Read-only mode
- [ ] `/metrics` (Prometheus)
- [ ] search_after deep pagination
- [ ] Query result cache (with invalidation)
- [ ] Admin console (index/doc/query debugging)
- [ ] Synonyms, custom dictionary hot reload refinement
- [ ] Distributed sharding reserved (interface layer, not implemented)
- [ ] v1.1: multi-level postings skip lists / PFOR compression (at 10M+ or very long postings)
- [ ] v1.1: merge's expungeDeletes / deletion budget (proactive reclaim after bulk deletes)
- [ ] v1.1: term vectors (per-doc term list + positions/offsets), speeding up B and analysis-free highlighting

- 2026-12-12: **Security and operations hardening**: static token auth (`server.token`/`tokens`, Bearer or X-API-Token, constant-time comparison, 401), per-IP token-bucket rate limiting (`rate_limit_qps`/`rate_burst`, 429 + Retry-After), configurable `search.postings_cache_blocks`, background startup warm-up via `search.warmup_terms`; **first query after cold start 1511ms → 20.7ms** (synchronously preload the gse analyzer at startup). All with unit tests (`auth_test.go`, `warmup_test.go`) and end-to-end verification.

- 2026-12-12: **T6.5 online rebuild complete**. All the heavy work of Rebuild (read originals/re-analyze/build segments) moved outside the index lock; only swapping the segment set holds a short write lock; background merge is paused during the rebuild; the swap validates by version + source-segment existence (conflict returns 409 `ErrConflict` and automatically retries once). Measured: rebuild 20k docs in 1.65s, with 80 concurrent queries during it **0 failures and total constantly 1653**; after rebuild `docs=live=20000`, segments 7→1, hit order identical. Added 5 tests (including a "non-sequential key" regression — fixing a real bug where version was not carried along after sorting, causing 40% of docs to be wrongly deleted).
- 2026-12-12: **Doc consistency fix**: DESIGN §8.2/§19 originally claimed "block-max WAND implemented", which did not match reality; changed to "not implemented (T3.8), replaced with bitmap + score array, with measurements and deferral rationale attached"; T3.8 marked `[~]` deferred, T6.5 marked `[x]`; the "static token auth" and "rate limiting" items in P2 are checked off.

- 2026-12-12: **T3B.6 suggest data completed (1M terms)**: build **1.65s** ≤2s (trie 484ms + pinyin 1.163s), memory **~310MB** ≤384MB, latency P99 term 0.55ms / full pinyin 0.51ms / initials 3.05ms / ASCII 4.10ms, all ≤10ms. Optimizations: per-character pinyin caching + dropping the per-term map dedup, cutting build time 3.3s→1.65s. Data in `bench/RESULTS.md` §4.3.

---

## Acceptance matrix (v1.0)

### 16 functional acceptance items (REQUIREMENTS §8.1)

| # | Acceptance point | Status | Evidence |
|---|---|---|---|
| 1 | Create index→write→search, key results correct | ✅ | `TestIndexLifecycleAndDocs`, `TestSearchGolden` (golden snapshot of 7 query classes) |
| 2 | Change the title of the same key, old terms invisible | ✅ | `TestSearchReadYourWritesFlushAndDelete`, `TestIndexWriteDeleteFlushReopen` |
| 3 | Delete: immediately unsearchable, GET 404, B endpoint empty | ✅ | `TestSearchReadYourWritesFlushAndDelete`, `TestIndexLifecycleAndDocs` |
| 4 | Multi-term score = sum of single terms | ✅ | `TestSearchBM25Exact` (hand-calc error <1e-9), `TestSearchSingleTermAndWeights` |
| 5 | Pagination without duplicates/gaps, total matches rebuild | ✅ | `TestSearchPagination`, `TestRebuildConsistency` |
| 6 | positions slices equal the query term (Chinese/English emoji) | ✅ | `TestSearchHighlightAndPositions`, `TestZHAnalyzerEmojiAndPunct`, `TestRenderEmoji` |
| 7 | highlight `<em>` correct and HTML escaped | ✅ | `TestSearchHighlightEscapesHTML`, `TestRenderEscapesHTML` |
| 8 | Business score ascending/descending; w_order=0 identical to pure relevance | ✅ | `TestSearchBusinessWeightFlips`, `TestSearchTimeWeight` |
| 9 | Data/schema/dynamic fields restored after restart | ✅ | `TestIndexWriteDeleteFlushReopen`, `TestDynamicFieldRegistration`, `TestRecoveryFromWAL` |
| 10 | No corrupted segments after kill -9 and writes searchable | ✅ | `TestCrashRecovery` (subprocess injection), `TestWALCorrupt`/`TestWALTruncated` |
| 11 | Term autocomplete in df-descending order, empty prefix empty array, P99≤10ms, 5s freshness | ✅ | `TestEngineSuggestTermAndPinyin`, `TestEngineSuggestStale`, `TestEngineSuggestDirtyRefresh`, RESULTS §4.3 |
| 12 | Pinyin/initials hits, mixed text, primary reading for polyphonic characters, P99≤10ms | ✅ | `TestPinyin`, `TestSuggestLatency1M` |
| 13 | fields aggregation and filtering, accurate matched_by | ✅ | `TestEngineSuggestFieldFilter`, `TestFieldFilter` |
| 14 | Autocomplete top-N == brute-force filtering+df sort | ✅ | `TestTrieMatchesBruteForce`, `TestFallbackMode` |
| 15 | Multi-value fields: all indexed, highlight per value, phrases don't cross values | ✅ | `TestRenderMultiValue`, `TestPositionsValueSwitch`, `TestPositionsJumpValue` |
| 16 | Segment-local docId: results/positions/total consistent after multiple merges | ✅ | `TestMergeAllPreservesSearchAndPositions`, `TestRandomOpsMatchRebuild` |

### NFR comparison (1M measured data in `bench/RESULTS.md`)

| NFR | Threshold | Measured/evidence | Conclusion |
|---|---|---|---|
| 1 Scale | 1M docs | 1M written successfully, 12 segments converge to 4 | ✅ |
| 2 Index size | ≤2× original text | 438.9MB original → 478MB index (**1.09×**) | ✅ |
| 3 Query latency | Single common term P99≤20ms; 3-term P99≤50ms | **18.58ms** / **24.86ms** (HTTP, 1M) | ✅ |
| 4 Write throughput | ≥1000 docs/s | **2952 docs/s** (HTTP 1M); 100k 3371–4467 | ✅ |
| 5 Memory | RSS ≤2GB | Index resident **265MB**; during stress test 894–1082MB | ✅ |
| 6 Cold start | ≤10s | Index open ~1s + dictionary 1s; first query **20.7ms** | ✅ |
| 7 Crash recovery | ≤30s servable and no loss | `TestCrashRecovery`, WAL corruption/truncation cases | ✅ |
| 8 Portability | Win/Linux build, no CGO | `.github/workflows/ci.yml` both platforms; local Windows all green | ✅ |
| 9 Dependencies | ≤5 direct dependencies | **3** (gse, go-pinyin, yaml.v3) | ✅ |
| 10 Testability | Coverage ≥70% | All packages **74%–100%** (lowest engine 74.1%) | ✅ |
| 11 Concurrency | 16 concurrent, no data races | Default 16; `-race` runs on Linux CI | ✅ (no cgo on local Windows) |
| 12 Observability | request_id/took/hit count, slow query threshold configurable | `log.slow_query_ms`; `/stats` includes memory | ✅ |
| 13 Autocomplete latency | P99 ≤10ms | Term **0.55ms**, full pinyin **0.51ms**, initials 3.05ms, ASCII 4.10ms | ✅ |
| 14 Autocomplete memory | ≤384MB | **~310MB** (1M terms, including pinyin) | ✅ |
| 15 Autocomplete freshness | Writes visible ≤5s | `refresh_interval=5s` + `TestEngineSuggestDirtyRefresh` | ✅ |
| 16 Pinyin build | ≤2s | **1.65s** (trie 484ms + pinyin 1.163s) | ✅ |
| 17 Multi-value cost | Linear growth | Linear in value count; `position_gap` takes effect | ✅ |
| 18 Merge stability | Consistent before/after merge | `TestMergeAllPreservesSearchAndPositions` | ✅ |

> The only core algorithm item not met/not implemented: **T3.8 block-max WAND** (v1 substitutes a bitmap + score array, and measurements already satisfy NFR-3; deferral rationale in DESIGN §8.2).


- 2026-12-15: **v1.0.0 finalized**. `pkg/version.Version` default changed from `dev` to `v1.0.0` (consistent even without ldflags injection), Dockerfile `ARG VERSION` synced, `CHANGELOG.md` added, annotated tag `v1.0.0` created. Both `searchd -version` and `/healthz.version` return `v1.0.0`.
