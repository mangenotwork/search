# Inverted Index Search Service — Requirements Document v1.0 (Frozen)

> 🌐 [中文](REQUIREMENTS.md) | **English**

- Freeze date: 2026-12-12
- Basis: v0.1.8 code inventory + the user's 10 decisions (see §2)
- Related docs: [DESIGN.md](DESIGN.en.md) (design), [TASKS.md](TASKS.en.md) (execution plan)

---

## 1. Positioning

**In one sentence**: a **lightweight inverted index search service** for data at the **million-document level and below** — write `key + url + dynamic fields` over HTTP, analysis builds the inverted index automatically, and a keyword search returns the matching `key`, score, hit positions and server-side highlight; a single binary, zero external dependencies, 5-minute deployment, an order of magnitude lighter than ES.

### 1.1 Target scenarios

| Scenario | Typical usage |
|---|---|
| In-site search | article/page/product title + body, results ordered by relevance |
| Data search | full-text retrieval after exporting a table, fetch details by `key` |
| Article/content search | weighted multi-field title, author, body; time/popularity feed into ranking |
| Filter-box autocomplete | typing a word start (「福」) or pinyin/initials (`fucai`, `fc`) instantly proposes candidate terms and shows the matching fields; the search is issued only after a candidate is picked |

### 1.2 Non-goals (explicitly out of scope for v1)

| Out of scope | Explanation |
|---|---|
| Distributed/cluster/sharding | single machine; interfaces reserved, not implemented in v1 |
| Go library embedding | HTTP only; no importable SDK core |
| Old on-disk format compatibility | rebuild directly, no migration |
| Vector/semantic/image search | plain-text inverted index only |
| SQL-style aggregation/analytics | retrieval + ranking + hit positions only; v1.0.6 adds tag Top-N/facet/grouped statistics for `keyword` fields (§5.9) |
| Multi-tenant account system | optional static token auth (P2) |
| High availability/active-standby | single node; risk reduced via WAL + backup |

### 1.3 Design principles

1. **Deploy and go**: one binary + one YAML, no Java/JVM, no external DB, no CGO.
2. **Simple writes**: one POST is one document; bulk via NDJSON.
3. **Intuitive queries**: `?q=keyword` is enough to get results; positions and highlight are built-in capabilities, not plugins.
4. **Explainable failures**: error code + explicit msg; no errors swallowed silently.
5. **Controllable resources**: memory, disk and concurrency all have explicit caps and config keys.

---

## 2. Confirmed decisions (and implementation constraints)

| # | Decision | Conclusion | Impact on implementation |
|---|---|---|---|
| 1 | Form | **HTTP service** (not a library) | service process only; internal packages are testable, but library API stability is not promised |
| 1b | Write shape | `key` + `url` + `body{title/author/content/...}` | the document primary key is `key`; `url` is stored as-is; fields are dynamic |
| 2 | "Specified positions" | **A + B**: A = hit offsets in search; B = all positions of that document by `key+term` | the inverted index must store **position lists** (per field) |
| 3 | Scoring goal | **C**: relevance + business score weighting | needs df/document length/field dimension; business score configurable, may be 0 |
| 4 | Multi-field | **B arbitrary dynamic fields** | field schema registered dynamically; field is a first-class dimension |
| 5 | Scale | baseline **1M docs / 500MB source text / millisecond level** | segmented storage + sequential writes; queries accumulate over docId arrays |
| 6 | Consistency | **A read-your-writes** | a write lands in the memtable before returning; segment merge is asynchronous |
| 7 | Old data | **B rebuild directly** | no migration code; rebuild capability provided |
| 8 | Distributed | **A single node** | no sharding/consistent hashing (the old code's skeleton is deleted) |
| 9 | Highlight | **B server returns `<em>` fragments** | requires source-text storage + positions → fragment merging + HTML escaping |
| 10 | Test baseline | **Accepted**: full rebuild output as golden | compare against the rebuild result after add/delete/update, as a CI must-pass item |
| 11 | Prefix tree / autocomplete (added 2026-12-12) | **analyzed terms stored in a prefix tree**, the input box supports **term prefix + pinyin/initials** autocomplete and returns **field info** | dictionary resident in memory (can degrade); P99 ≤ 10ms; visible ≤5s after write; popularity approximated by df |
| 12 | Segment-local docId + multi-value fields (added 2026-12-12) | internally follows Lucene's **segment-local docId + docBase**, renumbered on merge; **the same field may hold multiple values** | externally only key; multi-value fields carry a value index and position gap; highlight emitted per value |

> Decision 11 details (second confirmation on 2026-12-12): ① popularity approximated by `df`, **accepted**; ② pinyin/initials autocomplete **will be built**; ③ freshness uses the recommended value **5s**; ④ autocomplete results **must carry field info**.
> "Category" is implemented via **field** (title/author/content/dynamic field); a business-defined category dimension would require an extra schema and is listed as P2.

---

## 3. Typical usage flow

```bash
# 1) Create an index (dynamic fields: undeclared fields are auto-registered by the default rules)
curl -X PUT http://127.0.0.1:18888/v1/indices/news -d '{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}
  },
  "settings": {"order_weight":0.1,"time_weight":0.0}
}'

# 2) Write one document (key is unique; writing again = overwrite update)
curl -X PUT http://127.0.0.1:18888/v1/indices/news/docs/10086 -d '{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {"title":"福彩开奖结果","author":["老王"],"content":"本期福彩双色球开奖...",
             "tags":["福彩","双色球","开奖"]}
}'

# 3) Bulk write (NDJSON, one document per line; gzip supported)
curl -X POST http://127.0.0.1:18888/v1/indices/news/docs/bulk \
  -H 'Content-Encoding: gzip' --data-binary @docs.ndjson.gz

# 4) Search: returns key / url / score / hit positions / highlight fragments
curl 'http://127.0.0.1:18888/v1/indices/news/search?q=福彩+双色球&page=1&size=10&highlight=true'

# 5) B: all positions of a term inside one document
curl 'http://127.0.0.1:18888/v1/indices/news/docs/10086/terms?terms=福彩,双色球&fields=title,content'
```

---

## 4. Data model

### 4.1 Index

| Field | Description |
|---|---|
| `name` | `^[a-zA-Z0-9_-]{1,64}$`, also the data directory name |
| `schema.dynamic` | whether undeclared fields are auto-registered (default `true`) |
| `schema.fields` | field name → field config (see 4.3) |
| `schema.default_fields` | which fields a query without a field qualifier searches by default |
| `settings` | k1/b, business weights, memtable size, concurrency caps, etc. |
| `stats` | doc count, live count, size, segment count (read-only) |

### 4.2 Document

| Field | Type | Required | Constraint |
|---|---|---|---|
| `key` | string | yes | UTF-8, ≤ 512 bytes, unique within the index; repeated write = upsert |
| `url` | string | no | ≤ 2048 bytes, stored but not indexed (optional exact index, P1) |
| `fields` | map[string]string or map[string]string[] | yes | 1..64 fields; single-value or multi-value both allowed; field name `^[a-zA-Z0-9_.-]{1,32}$`; single value ≤1MB; single field total ≤2MB; whole document ≤4MB |
| `order_int` | float64 | no | business ranking value, default 0; normalized by the index's `order_max` |
| `timestamp` | int64 | no | second-level timestamp, defaults to the write time; used for time decay/time sorting |

Reserved words: `key/url/order_int/timestamp` cannot be used as `fields` keys.

### 4.3 FieldSchema

| Config | Default | Description |
|---|---|---|
| `indexed` | true | whether it enters the inverted index |
| `stored` | true | whether the source text is stored (needed by highlight/rebuild; `content` must be true) |
| `weight` | 1.0 | BM25 field weight, **applied at query time**, changing it needs no rebuild |
| `analyzer` | `zh` | `zh` (gse) / `en` (lowercase + split) / `keyword` (whole string as one term, no analysis) |
| `positions` | see 4.4 | whether positions are stored (A/B/phrase/highlight depend on them) |
| `multi_value` | true | whether the field may hold multiple values (allowed by default) |
| `position_gap` | 100 | token ordinal gap between values, prevents phrase false matches across values |

### 4.4 Default field rules

| Field | analyzer | weight | positions | Description |
|---|---|---|---|---|
| title | zh | 3.0 | true | indexed by default |
| author | keyword | 1.5 | false | whole-string exact match, matching the old project's setting of `nicknames are not analyzed` |
| content | zh | 1.0 | true | indexed by default, must be stored |
| New dynamic field | zh | 1.0 | true | registered and persisted on first sight |

---

## 5. Functional requirements

Format: `number | requirement | acceptance criteria | priority`. P0 = required for v1; P1 = best effort for v1; P2 = later.

### 5.1 FR-1 Index management

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-1.1 | Create an index, optionally with schema/settings | PUT create returns 0; repeated PUT with the same config is idempotent and returns already-exists; directory/manifest persisted to disk | P0 |
| FR-1.2 | Query index details and list | GET returns schema/settings/stats; the list includes doc count and size | P0 |
| FR-1.3 | Delete an index | 404 after deletion; the disk directory goes into recycling (async cleanup) | P0 |
| FR-1.4 | Modify schema: adding fields, changing weight, changing default fields allowed; changing analyzer/indexed requires a rebuild | illegal modification returns 409 with a `rebuild_required` hint | P1 |
| FR-1.5 | Dynamic fields auto-registered and persisted | after writing an undeclared field, it is visible in GET schema; still there after restart | P0 |
| FR-1.6 | Single writer per index with mutual exclusion (file lock) | a second process on the same data directory fails and exits immediately | P1 |

### 5.2 FR-2 Writing

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-2.1 | Single-document upsert: `PUT /docs/{key}` | created on first write, updated on subsequent ones; old postings immediately invisible | P0 |
| FR-2.2 | Bulk write: NDJSON, `POST /docs/bulk`, gzip supported | 1000 docs/batch; returns received/indexed/updated/failed + error details | P0 |
| FR-2.3 | Delete a document | no longer searchable after deletion; repeated delete returns deleted=false; document and positions invalidated together | P0 |
| FR-2.4 | Read-your-writes visibility | searchable immediately after POST returns 200 (within the same process), no refresh needed | P0 |
| FR-2.5 | Idempotency: identical content | returns `unchanged`, no error, no double counting | P1 |
| FR-2.6 | Repeated writes with the same key are a full replacement | no stale index entries remain from either the old field values or the new ones | P0 |
| FR-2.7 | Parameter/size validation | over-limit returns 413/400, with the field name and the cap | P0 |
| FR-2.8 | Recovery after a crash | after kill -9 and restart, writes that already returned 200 are not lost (when fsync=true) | P0 |
| FR-2.9 | Bulk atomicity | a partially failed batch does not affect already-succeeded documents; the response reports each one | P0 |

### 5.3 FR-3 Analysis (tokenization)

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-3.1 | Chinese gse analysis + stopword/punctuation/particle filtering (carry over the old rules and make them configurable) | unit tests cover mixed Chinese/English, numbers, punctuation; filter rules configurable | P0 |
| FR-3.2 | Indexing and querying use the same analysis chain | what is written and how the query is split must agree (same package, same config) | P0 |
| FR-3.3 | `en` analyzer: lowercase + split on non-alphanumerics | `Hello`/`hello` match | P0 |
| FR-3.4 | `keyword` analyzer: the whole string as one term | exact matching for author/URL etc. | P0 |
| FR-3.5 | Positions recorded as **rune offsets** (0-based, half-open interval) | the slice taken at the fetched position equals the original term for Chinese/emoji; switchable via `offset_unit=byte` | P0 |
| FR-3.6 | Custom dictionary/stopword files, hot reload | takes effect after dropping files into the dict directory and calling reload; existing segments unaffected | P1 |
| FR-3.7 | Over-long terms (>256 bytes) dropped and counted | no error, no crash; dropped_terms visible in stats | P1 |

### 5.4 FR-4 Query

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-4.1 | Keyword query, OR by default, multiple terms merged by score (not concatenated) | multi-term result scores match single-threaded recomputation | P0 |
| FR-4.2 | `+term` must be included; `-term` excluded | set semantics correct | P0 |
| FR-4.3 | `"phrase"` phrase query (positions adjacent) | syntax parsing supported in v1; execution and acceptance deferred to P2 | P2 |
| FR-4.4 | `field:term` field qualification; `fields=` limits the default field set | only matches in the specified fields | P0 |
| FR-4.5 | Paging `page`/`size` (size ≤ 100), global paging | multi-term paging has no duplicates and no gaps; `from+size ≤ 10000` | P0 |
| FR-4.6 | Returns `total` (exact live hit count) | consistent with a full rebuild result | P0 |
| FR-4.7 | Sorting: `score` (default)/`rel`/`time`/`order`/`freq` | all 5 modes correct individually; `score` = relevance + business weighting | P0 |
| FR-4.8 | Query parameters may override weights: `w_rel/w_order/w_time` | the same query with different weights gives predictable results | P0 |
| FR-4.9 | Returns `matches`: matched term, field, value index, positions | goal A: a position list per hit (can be turned off with `positions=false`); multi-value fields carry `value_index` | P0 |
| FR-4.10 | Wildcard/regex query (non-prefix, e.g. `前*后`) | not in v1 | P2 |
| FR-4.11 | **Term-prefix autocomplete (suggest)**: type a word start/term, instantly return candidate terms + document frequency df + matching fields, sorted by df descending | typing 「福」 returns 「福彩/福利/…」; `fields` labels correct; identical to a full prefix scan; P99 ≤ 10ms | P0 |
| FR-4.12 | Autocomplete details: empty input returns popular terms, `size` cap, filter by field, truncation marker `truncated` | empty q returns the top-10 popular terms; `size>50` returns 400; the `fields` filter takes effect | P1 |
| FR-4.13 | Query-time term existence check: use the prefix tree to decide quickly whether a term is indexed, skipping unindexed terms outright | unindexed-term queries do not scan disk, ≤ 0.5ms | P1 |
| FR-4.14 | **Pinyin / initials autocomplete**: full pinyin (`fucai`) or initials (`fc`) → candidate Chinese terms; polyphonic characters use the primary reading by default | both `fucai`/`fc` match 「福彩」; mixed Chinese/English terms matchable; P99 ≤ 10ms | P0 |
| FR-4.15 | Autocomplete returns **field info and match method**: `fields` (fields the term appeared in), `matched_by` (term/full_pinyin/initials) | when the term appears in both title and body, `fields=["title","content"]`; `matched_by` matches the input form | P1 |

### 5.5 FR-5 Positions and highlight

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-5.1 | A: search hits return positions | `matches[].positions` are ascending rune offsets; multi-value fields carry `value_index`; consistent with slices of the source value | P0 |
| FR-5.2 | B: `GET /docs/{key}/terms?terms=&fields=` | returns every position in every field for each term of the document (including `value_index`); nonexistent returns an empty array (not 404) | P0 |
| FR-5.3 | Server-side highlight `<em>` fragments | single-value fields return a string; multi-value fields return **an array per value**; fragment count/length configurable; fields without hits emit nothing | P0 |
| FR-5.4 | HTML escaping | `<script>` in the source text is escaped; the only tag injected is `<em>` | P0 |
| FR-5.5 | Handling of fragments with mixed Chinese/English/emoji/newlines | positions stay in bounds; fragment boundaries never cut a character in half; ellipsis correct | P0 |
| FR-5.6 | Highlight performance | with size=10, highlight adds ≤ 3ms (1M corpus) | P1 |

### 5.6 FR-6 Scoring and ranking

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-6.1 | Field-weighted BM25 | see design §8; scores reproducible under a fixed corpus + fixed parameters | P0 |
| FR-6.2 | Business score fusion: `order_int` normalization + time decay (half-life configurable) | with `w_order=0`, ranking is bit-identical to pure relevance | P0 |
| FR-6.3 | Weights, k1, b configurable, with index-level defaults and query-level overrides | weight changes need no rebuild; k1/b changes take effect immediately | P0 |
| FR-6.4 | Stable tie-break: score ↓, order_int ↓, timestamp ↓, docId ↑ | paging is stable and reproducible | P0 |
| FR-6.5 | Two-phase ranking (relevance first for a candidate pool, then business score) | candidate pool size configurable; with `w_order=0` it degrades to pure relevance | P0 |
| FR-6.6 | `sort=score` by default; the legacy semantics `t/o/f` kept via time/order/freq | compatible with old interface habits | P0 |
| FR-6.7 | Score explanation (explain) | returns idf/tf/field contribution per term | P2 |
| FR-6.8 | Scorer replaceable (internal interface) | new formulas without touching the query main path | P2 |

### 5.7 FR-7 Operations and statistics

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-7.1 | `GET /healthz` | process/index/disk-writable checks; 200/503 | P0 |
| FR-7.2 | `GET /v1/indices/{name}/stats` | doc count, live, segment count, size, term count, average field length, memtable/WAL size, autocomplete mode/term count | P0 |
| FR-7.3 | Graceful shutdown | SIGTERM → stop accepting new requests → flush → close segments → exit ≤ 5s | P0 |
| FR-7.4 | Config: YAML + environment-variable overrides | an invalid config fails at startup with an explanation | P0 |
| FR-7.5 | pprof (off by default, can be enabled) | `/debug/pprof` on a separate port | P1 |
| FR-7.6 | Index rebuild `POST /v1/indices/{name}/rebuild` | regenerate the index from docstore; the old index stays queryable during the rebuild; atomic switch on completion | P1 |
| FR-7.7 | Backup/restore | a stop-write snapshot (or document-level backup) can be restored to a new instance; steps documented | P1 |
| FR-7.8 | Single binary + Docker image | scratch/alpine, ≤ 30MB (excluding dictionaries); health check | P1 |
| FR-7.9 | Logging: structured, leveled, slow-query log | `took_ms > threshold` logs query/elapsed/hit count | P1 |

### 5.8 FR-8 Security and rate limiting

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-8.1 | Request body cap, read timeout, query timeout | over-limit 413/408; query timeout returns 504 and cancels the scan | P0 |
| FR-8.2 | Optional static token auth | 401 without a token once enabled; multiple tokens supported | P2 |
| FR-8.3 | Simple rate limiting | per-IP/global QPS caps; over-limit 429 | P2 |
| FR-8.4 | Read-only mode | write endpoints 403, queries normal | P2 |

### 5.9 FR-9 Tag aggregation (v1.0.6 addition)

| Number | Requirement | Acceptance criteria | Priority |
|---|---|---|---|
| FR-9.1 | Site-wide Top-N tags | `GET /tags/top` returns `items[].{term,count,ratio}`; defaults `field=auto_tags`, `size=20`, `sort=count`; `size` 1..200 | P1 |
| FR-9.2 | Generic facet | `GET /facets?fields=a,b` returns `[{value,count,ratio}]` per field; at most 8 `fields` | P1 |
| FR-9.3 | Grouped statistics | when `group_by` is present, returns `groups[].{value,count,facets}` and `total_groups`; the in-group ratio denominator is the group's document count | P1 |
| FR-9.4 | Metric definition | `count` = number of live documents containing that value (document frequency, not term frequency); count desc, ties by value asc; deleted documents not counted; a repeated value inside one document counts once | P0 |
| FR-9.5 | Field constraints | aggregation fields must be `analyzer:keyword`; without grouping, `stored:true` or already in the inverted index; with grouping, all participating fields and the group field are `stored:true`; violations return 400 | P0 |
| FR-9.6 | Two paths | already in the inverted index and no grouping → fast posting path (`source=index`); otherwise full scan (`source=scan`); `facets.max_scan_docs` configurable, truncation marked `partial=true` | P1 |
| FR-9.7 | Cache and invalidation | default TTL 30 seconds (`facets.cache_seconds`); any write/rebuild invalidates immediately; truncated results are not cached | P1 |

---

## 6. Non-functional requirements (NFR)

| Number | Metric | Target | Verification |
|---|---|---|---|
| NFR-1 | Data scale | 1M docs / 500MB source text (single index), up to 2M without crashing | generator stress test |
| NFR-2 | Single-node index size | ≤ 2× source text (including positions) | measured after the stress test |
| NFR-3 | Query latency (1M) | single common term P50 ≤ 5ms, P99 ≤ 20ms; 3 hot terms P99 ≤ 50ms (including highlight, size=10) | 10k samples |
| NFR-4 | Bulk write | ≥ 1000 docs/s (8C16G, 500B/doc average) → 1M ≤ 17min | stress test |
| NFR-5 | Memory | RSS ≤ 2GB (1M docs, default memtable 128MB, excluding OS page cache from the measurement basis) | stress test |
| NFR-6 | Startup | cold start ≤ 10s (1M docs, segments ≤ 20, WAL already checkpointed) | timing |
| NFR-7 | Crash recovery | serviceable again within ≤ 30s after kill -9; confirmed writes not lost | fault injection test |
| NFR-8 | Portability | `go build ./...` passes on Windows/Linux; no CGO | CI |
| NFR-9 | Dependencies | no external services at runtime; Go dependencies ≤ 5 direct dependencies | `go list` |
| NFR-10 | Testability | core package unit-test coverage ≥ 70%; golden ranking snapshots in CI | CI |
| NFR-11 | Concurrency | default 16 concurrent queries; writes serialized; no data races (`-race` passes) | CI + stress test |
| NFR-12 | Observability | request log includes request_id/took/hit count; slow-query threshold configurable | manual check |
| NFR-13 | Autocomplete latency | 1M corpus, `size=10`: P99 ≤ 10ms in both term and pinyin modes, typically ≤ 2ms | 10k samples |
| NFR-14 | Autocomplete memory | prefix tree + pinyin index ≤ 384MB combined (configurable); on overflow auto-degrade/disable pinyin and alert | stress test + stats check |
| NFR-15 | Autocomplete freshness | appears in autocomplete results ≤ 5s after a write (default `refresh_interval=5s`, manual reload supported) | timing test |
| NFR-16 | Pinyin build cost | building the pinyin index for 1M terms ≤ 2s (same rebuild cycle as the prefix tree); total startup still meets NFR-6 | stress test report |
| NFR-17 | Multi-value field cost | index size grows linearly with total token count; the baseline (single-value 500MB source text) is unaffected; multi-value scenarios are stress-tested separately by actual value count | stress test report |
| NFR-18 | Merge stability | before and after a merge: search results, positions and total are identical for the same key (externally only key is relied on) | consistency regression (acceptance 16) |

---

## 7. API contract (summary, see [DESIGN.md](DESIGN.en.md#10-http-api) for details)

Unified response:

```json
{"code":0,"msg":"ok","request_id":"...","data":{}}
```

| Method | Path | Description | Priority |
|---|---|---|---|
| PUT | `/v1/indices/{name}` | create/update an index | P0 |
| GET | `/v1/indices` | index list | P0 |
| GET | `/v1/indices/{name}` | index details (including stats) | P0 |
| DELETE | `/v1/indices/{name}` | delete an index | P0 |
| PUT | `/v1/indices/{name}/docs/{key}` | write/update one document | P0 |
| POST | `/v1/indices/{name}/docs/bulk` | bulk NDJSON | P0 |
| DELETE | `/v1/indices/{name}/docs/{key}` | delete one document | P0 |
| GET | `/v1/indices/{name}/docs/{key}` | fetch a document (stored fields) | P0 |
| GET | `/v1/indices/{name}/docs/{key}/terms` | B: term positions | P0 |
| GET | `/v1/indices/{name}/search` | search | P0 |
| GET | `/v1/indices/{name}/suggest` | autocomplete (term prefix / full pinyin / initials) | P0 |
| POST | `/v1/indices/{name}/suggest/reload` | rebuild the prefix tree immediately (operations / autocomplete right after a write) | P2 |
| GET | `/v1/indices/{name}/tags/top` | site-wide Top-N tags (v1.0.6) | P1 |
| GET | `/v1/indices/{name}/facets` | facet / grouped statistics (v1.0.6) | P1 |
| GET | `/v1/indices/{name}/stats` | statistics | P0 |
| POST | `/v1/indices/{name}/rebuild` | rebuild | P1 |
| GET | `/healthz` | health check | P0 |

Error codes: `0` success, `400` parameter, `401` unauthorized, `403` read-only, `404` not found, `409` conflict, `413` too large, `429` rate limited, `500` internal, `504` timeout.

---

## 8. Acceptance criteria

### 8.1 Functional acceptance (all P0 must pass before v1.0 ships)

1. Create an index → write 100k docs → search 20 keywords; the `key` results match manual labelling.
2. Change the title of the same key: old terms no longer found, new terms found, `total` changes correctly.
3. Delete a document: immediately unsearchable; `GET` 404; the B endpoint returns empty.
4. Multi-term OR: score = sum of the single-term scores (verified with explain under the same query; a recompute script is used before P2).
5. Paging: page 1..10 has no duplicate keys; `total` consistent with a rebuild.
6. Positions: slicing `matches[].positions` returns the query term (Chinese/English/emoji).
7. Highlight: `<em>` wrapping correct, source HTML escaped.
8. Business score: with `w_order>0`, documents with a higher `order_int` rank higher; with `w_order=0`, bit-identical to pure relevance.
9. Restart: data, index, schema and dynamic fields are all recovered.
10. Crash: kill -9 during writing; after recovery no corrupted segments, and confirmed writes are queryable.
11. Autocomplete (term): typing 「福」 returns 「福彩/福利/…」 in descending df order; a nonexistent prefix returns an empty array; 1M corpus P99 ≤ 10ms; a newly written term becomes suggestable within ≤ 5s (or immediately via reload).
12. Autocomplete (pinyin): both `fucai` and `fc` match 「福彩」; mixed Chinese/English terms are matchable; single-character polyphones use the primary reading; P99 ≤ 10ms.
13. Autocomplete field info: when the same term appears in both title and body, `fields=["title","content"]`; `matched_by` agrees with the actual match method; the `fields` filter parameter takes effect.
14. Autocomplete consistency: the top-N of the prefix tree/pinyin index == the top-N of the corresponding filter + df sort over the full dictionary (brute-force comparison in tests).
15. Multi-value fields: when `fields` receives an array, all values are indexed; the same term hits separately in different values; highlight returns an array per value; phrases do not falsely match across values (position_gap).
16. Segment-local docId: externally only key; after multiple merge/renumber rounds, search results, B-endpoint positions and `total` are exactly identical to before the merge.

### 8.2 Performance acceptance (1M synthetic corpus, see TASKS M7)

| Metric | Threshold |
|---|---|
| Indexing 1M docs time | ≤ 20 min |
| Single common term P99 | ≤ 20 ms |
| 3 hot terms + highlight P99 | ≤ 50 ms |
| Index size | ≤ 2× source text |
| RSS | ≤ 2 GB |
| Cold start | ≤ 10 s |

### 8.3 Correctness baseline (decision 10)

- "Query results after add/delete/update" == "query results after a full rebuild from docstore", compared key by key + score by score (float tolerance 1e-6).
- Ranking golden snapshot: fixed corpus + fixed parameters, CI compares the top-100 order.

### 8.4 v1.0.6 additional acceptance (tag aggregation)

1. 5-doc corpus (2 docs in the same category + multi-value tags): the counts from `/tags/top?field=tags` match manual counting and are sorted by count desc.
2. When the same field goes through the inverted index (`indexed:true`) and a scan (an `indexed:false` copy), aggregation results match value by value.
3. After deleting one document: `docs` drops by 1, and tags that appeared only in that document disappear.
4. `group_by=category`: group document counts and in-group tag counts match manual counting; the in-group ratio denominator is the group's document count.
5. A second request after the first aggregation returns `cache_hit=true`; after writing one document, the next request returns `cache_hit=false` and the counts are updated.
6. Non-keyword field, `stored:false` (and not in the inverted index), `size>200`, `group_size>200`, invalid `sort` → 400.
7. With `max_scan_docs=2`: `partial=true`, `docs=2`.

---

## 9. Version plan

| Version | Content | Corresponding tasks |
|---|---|---|
| v0.2.0 | index management + writing + search + field-weighted ranking + positions + highlight + **prefix autocomplete + pinyin/initials autocomplete** (usable version) | M0–M5 (incl. M3B) |
| v0.2.1 | merge/delete/rebuild/stats/graceful shutdown (steady-state version) | M6, M8 |
| v1.0.0 | 1M stress test passed + crash recovery + docs + Docker (release version) | M7–M8 |
| v1.0.6 | tag aggregation: site-wide Top-N tags / facet / grouped statistics (category pages, tag clouds) | M9 (§5.9) |
| v1.1+ | prefix query, auth, rate limiting, admin console, distributed reservation | P2 |

---

## 10. Glossary

| Term | Meaning |
|---|---|
| Index | one independent index (formerly theme) |
| Key | the document's external primary key (business ID) |
| docId | internal auto-increment ID (uint32), the index into position/score arrays |
| Term | an index term after analysis |
| Posting | `(term, field) → [docId, tf, positions]` |
| Segment | immutable index segment, the product of flush/merge |
| Memtable | in-memory write buffer awaiting a segment, the source of read-your-writes |
| Tombstone | document deletion marker (bitmap), physically purged on merge |
| df | number of documents containing a term (used by idf) |
| BM25 | relevance scoring formula (tf saturation + document length normalization + idf) |
| prefix tree | in-memory index over the term dictionary, supporting fast enumeration by prefix / top-K retrieval (autocomplete) |
| autocomplete (suggest) | word start → candidate terms + popularity (df), feeding the input-box dropdown |
| pinyin autocomplete | full pinyin/initials → candidate Chinese terms; pinyin keys are pre-generated when terms are built |
| matched_by | how autocomplete matched: term (term prefix) / full_pinyin / initials |
| segment-local docId | numbering 0..maxDoc-1 within a segment, renumbered on merge; externally only key |
| docBase | the segment's starting point in global order, used only for sorting/debugging, not for lookup |
| multi-value field | one field may hold multiple values (array), with position_gap between values; highlight output per value |
| popularity | approximated here by `df` (the number of documents containing the term); click logs are not included |

---

## 11. Open items to confirm (not blocking design, but affecting delivery)

1. **Is 500MB the source text or the index size?** The design budgets "500MB source text → index ≤ 1GB"; if 500MB is the total disk budget, some field position storage must be turned off or stronger compression used.
2. **Must the body source text be kept** (`content.stored=true`)? Highlight and rebuild both depend on it; if it can be turned off, about 40% of disk can be saved, but highlight can then only return offsets.
3. **Data safety**: single node, no HA. Is the P1 scheduled snapshot backup needed? (Recommended: yes)
4. **Do auth/rate limiting need to go into v1?** (currently listed as P2)
5. **Polyphonic characters**: by default only the primary reading is used (covering common terms like 「福彩」). Should full reading combinations be used? Enabling them raises memory/build time and increases candidate noise (recommended: keep the default).
6. **"Category"** is implemented via fields (title/author/content/dynamic field); is a business-defined category needed (e.g. product/article/Q&A)? That would require additional schema and storage, listed as P2.
