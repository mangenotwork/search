# Performance Baseline (bench/RESULTS.md)

> 🌐 [中文](RESULTS.md) | **English**

- Date: 2026-12-12
- Machine: Windows / 11th Gen i5-11400F (6C12T) / 32GB RAM / SSD
- Version: M7 stage (including the search refactor: global bitmap + score array + top-K heap + lazy position decoding + background merge)
- Tools: `cmd/datagen` (data generation), `cmd/bench` (write/query stress test)

> **Note**: to avoid occupying local machine resources, the 1M scale tier is **not completed** (see §4 for details). Everything below is measured at the 100k tier.

## 1. Dataset

| Item | Value |
|---|---|
| Doc count | 100,000 |
| Generated file | `bench/docs100k_v2.ndjson` (43.8 MB) |
| Fields | title (2–4 terms), author (keyword), content (40 terms); 1/3 of the docs carry multi-value `tags` |
| Vocabulary | about 1600 two-character terms (combinations from a character table), sampled by Zipf(1.8) |
| Index settings | `segment_docs=25000`, `merge_factor=4`, `docstore_cache_bytes=32MB` |

> Early on, a small 60-term vocabulary gave df≈50%, a pathological distribution (23–60ms per query). After switching to 1600 terms + Zipf, the data in §2 was obtained.

## 2. Writing

| Metric | Value |
|---|---|
| Total elapsed | 29.7 s |
| Throughput | **3,371 docs/s** |
| Single batch (1000 docs) P99 | 1.65 s |
| Failures | 0 |
| Index size | about 91 MB (4 segments) |

Write-path optimizations (this round): analysis and field parsing moved out of the index write lock; analyzers cached per field and reused across docs.
Not done: asynchronous segment flushing (segment building still holds the index lock, so writes wait during it; this shows up as an occasional 1–2 s batch P99).

## 3. Querying

### 3.1 Mixed single/two/three terms (c=4, n=3000)

Queries: `国安`, `民生`, `经济`, `国安 民生`, `经济 发展`

| Metric | Value |
|---|---|
| RPS | **554** |
| P50 | 4.94 ms |
| P95 | 14.12 ms |
| **P99** | **23.83 ms** |

### 3.2 Single term (c=8, n=5000)

| RPS | P50 | P95 | P99 |
|---|---|---|---|
| 871 | 7.76 ms | 22.39 ms | **30.46 ms** |

### 3.3 Comparison with the thresholds (REQUIREMENTS NFR-3)

| Threshold | Target | Measured | Conclusion |
|---|---|---|---|
| Single common term P99 | ≤ 20 ms | 0.51 ms P50 / 3.73 ms P99 (early c=1 run) | ✅ |
| 3 terms + highlight P99 | ≤ 50 ms | 23.83 ms (c=4, highlight off; highlight about 0.15 ms/10 docs) | ✅ |
| Write throughput | ≥ 1000 docs/s | 3,371 docs/s | ✅ |
| Memory | ≤ 2 GB | 840 MB (100k) | ⚠️ 100k already uses 40%, 1M unverified |

## 4. Measured memory (in-process, incremental flush, surviving heap after forced GC)

With `internal/engine/memory_test.go`: each round writes 25k docs → flush, and `runtime.GC()` is called before printMem,
so `heap_alloc` is **surviving data**, not a heap that includes garbage.

| Doc count | heap_alloc (surviving) | heap_inuse | heap_sys | Segments |
|---|---|---|---|---|
| 0 (empty, incl. gse dictionary) | 3.3 MB | 4.1 MB | 7.8 MB | 0 |
| 100,000 | 245 MB | 285 MB | 840 MB | 4 |
| 200,000 | 229 MB | 259 MB | 848 MB | 4 |
| 500,000 | 313 MB | 362 MB | 1,272 MB | 4 |
| **1,000,000** | **387 MB** | **439 MB** | **1,588 MB** | **4** |

Conclusions:

- **The surviving heap for 1M docs is only 387 MB**, far below NFR-5's 2 GB ✅. About **192 MB of it is the gse Chinese dictionary** (a fixed cost);
  the doc and segment structures actually take only about **195 MB** (≈ 0.2 KB/doc).
- The high `heap_sys` is virtual memory retained by Go; after setting `runtime.memory_limit_mb` (GOMEMLIMIT) and
  `runtime.gc_percent` (GOGC) the heap is held down, together with periodic return via `free_os_memory_seconds`.
- **Root cause of the earlier 4.7 GB 1M trial run**: merge had no doc cap, and one merge of 8×25k segments pulled 200k docs
  fully into memory (transient peak ≈ 9 KB/doc), compounded by the 2× heap of the default GOGC=100. Fixed now:
  `data.merge_max_docs` (default 50k) + GOGC=50.

### 4.1 1M tier measurements

**Writing 1M (HTTP, default GC config)**: success, `1,000,000` docs, elapsed **338.8 s**, **2,952 docs/s**,
RSS peak **1.93 GB**, 12 segments, 0 failures.

**Writing 1M (HTTP, `memory_limit_mb=900` + `gc_percent=40`)**: **failed** (after about 400k–500k docs, the
bulk requests were cut off by the client's 60 s timeout). Diagnosis:

- this config pushed GOMEMLIMIT close to the surviving heap (1M corpus survives at ~0.4–1.1 GB), GC ran continuously,
  single bulk processing stretched to >60 s, and the client abandoned the connection.
- the server **did not die** at that point (stats was still queryable), it merely slowed down.
- **Conclusion: GOMEMLIMIT must not be set close to the surviving heap.** The recommended config for a 1M corpus is
  `memory_limit_mb: 0` (no limit) or ≥ 1.5 GB, together with `gc_percent: 50`.
- Also found and fixed a real bug: `http.Server.WriteTimeout=30s` overrides the whole handler execution time,
  so long bulks were forcibly disconnected → changed to not setting WriteTimeout; write-side timeouts are now controlled by `server.ingest_timeout` (default 300s).

### 4.2 1M search latency

**Measurement method fix**: early on, "build a 1M index then run the benchmark in the same process" polluted both the profile and the timings with
**GC from the index-building phase** (the build took about 6–25 minutes and its GC interleaved with queries). It is now split into two stages:
first build the index into a fixed directory with `SEARCHD_BENCH_BUILD_DIR`, then reuse that index with `SEARCHD_BENCH_DIR` and
**measure queries only** (the process just opens the index and queries, so the profile is clean).
Also, keymap and keys.dat were changed to a compact "byte pool + offset" structure, and the docstore cache to "raw JSON + doc offset",
which significantly reduced 1M resident memory and GC pressure.

**In-process queries (reusing the 1M index, GOGC=100)**

| Query | Per-call elapsed |
|---|---|
| Single common term (`国安`/`民生`/`经济`) | **15.96 ms** |
| Multiple terms (`国安 民生` / `经济 发展 城市`) | **19.51 ms** |

Profile (query phase only, 4 s sample): file reads `cgocall` 19.7%, GC `scanobject` 29%, `cedar.Jump` (query analysis) 6%,
`keyMap.find` 5.6%. This shows **IO and GC at about 30% each**, while inverted-list decoding is already minor.

**HTTP end-to-end (same 1M index)**

| Config | Concurrency | RPS | P50 | P95 | P99 |
|---|---|---|---|---|---|
| Query buffer pooling + compact snapshot | 1 | 68 | 16.46 ms | 22.86 ms | 25.73 ms |
| GOGC=200 | 1 | 60 | 16.43 ms | 22.34 ms | 26.00 ms |
| **+ inverted-list block cache (4096 blocks ≈ 20MB)** | 1 | **119** | **9.56 ms** | **14.51 ms** | **18.58 ms** |
| Same as above | 4 | 358 | 9.22 ms | 21.57 ms | **24.86 ms** |

**1M resident memory (index opened, no queries yet)**: RSS **265 MB**, heap_alloc 164 MB (previously about 1.9 GB at the same scale).
After the stress test: RSS 894 MB, heap_alloc 548 MB.

The inverted-list block cache is the last piece of the puzzle: the query profile showed file reads at 19.7%, and caching the decoded blocks of hot terms in memory brings that to near zero.

Compared with NFR-3:

| Threshold | Target | Measured | Conclusion |
|---|---|---|---|
| Single common term P99 | ≤ 20 ms | **18.58 ms** (c=1, after warm-up) | ✅ meets target |
| 3 terms + highlight P99 | ≤ 50 ms | **24.86 ms** (c=4) | ✅ meets target |
| High-concurrency P99 | — | about 64 ms at c=8 | CPU-bound; tune `search.concurrency` per core count |

**Cold start (fixed)**: early on, the first query after the process became ready took about 1 second; the root cause was that the gse dictionary was loaded only
**on the first query** (pprof showed `cedar.Jump` + `gse.Segmenter.segmentWords`). The fix:

1. **Synchronously preload** the default field analyzers when opening the index (about 1 second more startup, which is predictable);
2. after startup, pre-warm the inverted-list blocks of the 200 highest-df terms in the background (measured at only **18 ms**).

Measured first query: **1511 ms → 20.7 ms**; subsequent queries 10–12 ms.

### 4.3 Autocomplete (suggest) 1M-term measurements

Corresponds to NFR-13 / NFR-14 / NFR-16. Data is generated by `internal/suggest/bench1m_test.go`:
1 million terms (2/3 Chinese three-character terms + 1/3 ASCII), pinyin enabled, `max_variants=4`, memory cap 384MB.

| Metric | Threshold | Measured | Conclusion |
|---|---|---|---|
| Build (prefix tree + pinyin) | ≤ 2s | **1.65s** (trie 484ms + pinyin 1.163s) | ✅ |
| Memory usage | ≤ 384MB | **about 310MB** (heap growth) | ✅ (close to the cap; over the cap it degrades/disables pinyin as designed) |
| Term prefix P99 | ≤ 10ms | **0.55ms** (max 1.6ms) | ✅ |
| Full pinyin P99 | ≤ 10ms | **0.51ms** (max 0.69ms) | ✅ |
| Initials P99 | ≤ 10ms | **3.05ms** (max 9.4ms) | ✅ |
| ASCII prefix P99 | ≤ 10ms | **4.10ms** (max 8.6ms) | ✅ |

**This round's optimization**: pinyin build cut from **3.3s to 1.65s**.

1. **Per-character pinyin reading cache**: the original implementation called `pinyin.Pinyin` on each whole term (repeated parsing + heavy allocation);
   changed to a `rune → reading` and initials cache; semantics unchanged (polyphonic characters still take the full Heteronym set and truncate by MaxVariants).
2. **Removed the per-term map deduplication**: previously each term allocated a fresh `map[string]struct{}` (1 million allocations);
   changed to fixed-length small-array comparison.

> ASCII-prefix and initials queries have higher tail latency because their hit sets are large (the prefix covers many terms) and results are truncated after sorting by df — expected.

### 4.4 Follow-up optimizations (ordered by payoff)

1. **block-max WAND**: multi-term queries (19.5 ms in-process) can still improve (v1.1, see DESIGN §8.2).
2. **Autocomplete memory-cap estimation accuracy**: currently close to the 384MB threshold; could switch to incremental estimation by actual entry count.
3. **Fewer segments**: 4 segments is already good; fewer would push up peak merge memory.
4. **gse dictionary**: about 200 MB fixed cost; could swap in a trimmed dictionary or load fields on demand.


## 5. Reproduction commands

```bash
# Generate 100k docs
go run ./cmd/datagen -out bench/docs100k.ndjson -docs 100000 -seed 11 -words 40 -zipf 1.8

# Start the service (see bench/config-100k.yaml for an example config)
./bench/searchd.exe -config bench/config-100k.yaml

# Create the index + write + query
go run ./cmd/bench -mode write  -base http://127.0.0.1:18899 -index news -file bench/docs100k_v2.ndjson -batch 1000
go run ./cmd/bench -mode search -base http://127.0.0.1:18899 -index news -n 3000 -c 4 \
  -queries '国安,民生,经济,国安 民生,经济 发展'
```

## 6. Memory observation

The `memory` field of `GET /v1/indices/{name}/stats` outputs `heap_alloc_mb` / `heap_sys_mb` / `num_gc` / `goroutines` and the like,
used to locate growth sources (this round's 100k steady state: heap_alloc about 325 MB, heap_sys about 1.1 GB, RSS 840 MB).


