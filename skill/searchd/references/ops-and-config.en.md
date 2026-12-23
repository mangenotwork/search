# Deployment, Configuration, and Operations

> 🌐 [中文](ops-and-config.md) | **English**

## 1. Deployment form

Single binary, no external dependencies, no CGO. Supports Windows / Linux (container images work too).

**One-click install (recommended)**: `scripts/install.ps1` (Windows) / `scripts/install.sh` (Linux/macOS),
supporting four modes — `go` (build from source) / `binary` (prebuilt binary) / `docker` / `compose` —
and generating `config.yaml` plus running a `/healthz` smoke test automatically. See
[../recipes/install-and-deploy.md](../recipes/install-and-deploy.en.md).

Three manual paths:

```bash
# Run directly
./searchd -config config.yaml

# Version (must match the version reported by /healthz)
./searchd -version      # searchd v1.0.6 (commit xxxx, built ...)

# Docker (the data directory is fixed at /opt/searchd/data, listening on 18888 in the container)
docker build -t searchd .
docker run -d --name searchd -p 18888:18888 \
  -v searchd-data:/opt/searchd/data searchd

# docker compose (shipped with the repo)
docker compose up -d
```

The data directory is set by `data.path`; **inside the image the default is `/opt/searchd/data`** (since v1.0.2, no longer `/data`).
When changing the configuration inside a container, `data.path` must still point at `/opt/searchd/data`, otherwise data never lands in the mounted volume.

## 2. Configuration (`config.yaml`)

Only the items that directly affect integration are listed (see the comments in the project configuration file for the full set):

```yaml
server:
  addr: "0.0.0.0:18888"
  query_timeout: 5s          # query timeout; exceeding it returns 504
  ingest_timeout: 300s       # write timeout (use this for long bulks, don't tune HTTP WriteTimeout)
  max_body_bytes: 33554432   # single request body limit (exceeding it returns 413)
  token: ""                  # non-empty enables auth; alternatively use tokens: [a, b]
  rate_limit_qps: 0          # token bucket per client IP; 0 disables
  rate_burst: 0

data:
  path: "./data"
  sync: interval             # always / interval / never (WAL durability policy)
  segment_docs: 25000        # memtable-to-segment flush threshold
  merge_factor: 8
  merge_max_docs: 50000      # max docs per merge (caps memory spikes)
  docstore_cache_bytes: 67108864
  strip_html: false          # true = clean HTML in searchable fields at write time

auto_tags:                   # v1.0.4: extract tags automatically at write time (on by default)
  enabled: true
  size: 5                    # max tags per doc (1..32)
  field: "auto_tags"
  index: false               # true = tags enter the inverted index, enabling +auto_tags:词 filters
  min_df: 0                  # 0 = no df filtering (tags come from terms unique to this doc)
  min_tf: 2                  # local term-frequency floor; relaxed to 1 for title hits
  title_fields: ["title"]
  title_boost: 2.0
  min_runes: 2
  max_runes: 24
  stopwords: ""
  df_cache_seconds: 30       # corpus-wide term-frequency snapshot cache; 0 = recompute every time (slower writes)

search:
  warmup_terms: 200          # preheat popular terms at startup to cut first-query latency after a cold start
  postings_cache_blocks: 4096 # postings block cache (0 disables)

facets:                      # v1.0.6: result cache and scan cap for tag aggregation / facets
  cache_seconds: 30          # aggregation result TTL; 0 = no cache. Any write/rebuild invalidates it immediately
  max_scan_docs: 0           # >0 caps the documents scanned per full-index pass (truncation sets partial=true); 0 = unlimited

suggest:
  enabled: true
  refresh_interval: 5s       # autocomplete auto-refresh interval
  pinyin: true
  memory_bytes: 402653184    # autocomplete index memory cap (degrade beyond it)

log:
  level: info
  slow_query_ms: 50          # log slow_query beyond this threshold
  access_log: true

runtime:
  gc_percent: 50             # GOGC: lower means a tighter heap and more frequent GC
  memory_limit_mb: 0         # GOMEMLIMIT: 0 = unlimited; **do not set it close to the live heap**
```

Environment variable overrides: prefix `SEARCHD_`, e.g. `SEARCHD_DATA_PATH=/var/lib/searchd`.

## 3. Capacity reference (measured with 1M docs)

| Metric | Measured |
|---|---|
| Write throughput | ~2950 docs/s (HTTP + bulk) |
| Index size | ~1.09× the original text |
| Index resident memory | RSS ~265 MB (after opening, before querying) |
| Single common-term query | P99 ~18.6 ms (1M) |
| 3 terms + highlight | P99 ~24.9 ms |
| Autocomplete over 1M terms | build ~1.65 s, memory ~310 MB |

Planning advice: for up to 1M docs on a single machine, the default parameters in the README are enough. Beyond that scale you need a different design.

## 4. Auth and rate limiting

```yaml
server:
  token: "your-secret"       # or tokens: ["svc-a", "svc-b"]
  rate_limit_qps: 50
  rate_burst: 50
```

- How to pass it: `Authorization: Bearer <token>` or `X-API-Token: <token>`.
- Missing/wrong → 401; rate limited → 429 + a `Retry-After` header.
- Auth-exempt paths: `/healthz`, `/admin` (static page).
- Tokens are compared in constant time; the client IP is taken from the first `X-Forwarded-For` entry.
- **Server-side proxy pattern**: your business backend holds the token, and the browser only calls your own endpoints.

## 5. Backup and restore

```bash
# Snapshot (stop writes or run during off-peak hours)
searchd snapshot -config config.yaml -index blog -out ./snap-blog

# Restore into a new data directory
searchd restore -snapshot ./snap-blog -data ./data -index blog
```

- A snapshot is a complete copy of the index directory (manifest / segments / WAL included).
- The restore target must not exist, to avoid overwriting.
- You can also stop the service and copy the whole directory (simple and reliable).

## 6. Health checks and diagnostics

```bash
# Version
searchd -version

# Segment structure verification (full decode + semantic checks)
searchd verify -dir data/indices/blog/segments/seg_000001

# Dump segment contents (for debugging)
searchd segdump -dir data/indices/blog/segments/seg_000001 -sample 20

# Force a rebuild (after changing analyzers/fields)
searchd rebuild -config config.yaml -index blog
# or call the API: curl -X POST .../v1/indices/blog/rebuild
```

## 7. Monitoring

- **Health**: `GET /healthz` (`status=ok` / 503)
- **Resources**: `GET /admin/api/overview` (memory, runtime, disk, index list, segment-level details)
  - Scraping every 30–60s is recommended; `disk` is a directory scan, so calling it too often is unnecessary.
- **Business**: `GET /v1/indices/<name>/stats` (docs / live_docs / segments / pending_wal)
  - A growing gap between `docs` and `live_docs` → many deletes without merges; consider a rebuild or wait for merging.
- **Slow queries**: log lines with `msg=slow_query`, carrying `q`, `total`, `took_ms` (threshold `log.slow_query_ms`).
- **Admin console**: open `/admin` in a browser to inspect resources and search behavior manually.

## 8. Safety boundaries of operational actions

| Action | Impact | Advice |
|---|---|---|
| `POST /rebuild` | Full re-analysis, high CPU/IO, produces new segments | Run off-peak; per-index granularity; don't schedule it |
| `DELETE /v1/indices/<name>` | Index becomes unavailable (directory moved to `.trash`) | Confirm the business can accept it first |
| Changing `data.path` | Equivalent to switching databases; data must be migrated | Migrate after stopping the service |
| Changing `analyzer` / field weights | Takes effect only after `rebuild` | Do it inside a change window |
| Setting `memory_limit_mb` too low | GC starvation, slower writes (even bulk timeouts) | Keep it 0 or ≥ 1.5× the live heap |
| Stopping the service | Search unavailable | The business side needs a fallback (empty results/cache) |

## 9. Known limitations (write these into your architecture decisions)

- **Single machine**: no replicas, no sharding. Failure recovery relies on WAL + snapshots.
- **One instance per data directory** (there is no cross-process lock).
- **Deep pagination 10000**, `size ≤ 100`.
- **Phrases are AND approximation**, adjacency is not verified.
- **Aggregation has boundaries**: v1.0.6 supports whole-index Top-N tags / facets / grouped statistics over keyword fields;
  there is no SQL-style arbitrary aggregation, no JOIN, no vectors, and no numeric range queries. When a field is not in the
  inverted index, aggregation is a whole-index scan O(N); for large corpora give tag/category fields a keyword inverted index
  (or set `auto_tags.index: true`).
- **No `search_after` cursor**.
- WAND-style advanced pruning is not implemented (it does not affect correctness, only peak performance in high-df scenarios).
