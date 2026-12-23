# searchd — lightweight inverted-index search service

`v1.0.6` ｜ see [CHANGELOG.en.md](CHANGELOG.en.md)

> 🌐 [中文](README.md) | **English**

A single-binary, zero-dependency full-text search service for one machine. Built for **up to 1M documents**:
you send a `key` plus dynamic fields (title/author/content/tags…), and it returns the matching `key`s
with relevance scores, hit positions and server-side highlighting — plus **term-prefix / pinyin / initials autocomplete**.

An order of magnitude lighter than Elasticsearch: no JVM, no cluster, one command to start.

**One sentence to your AI, and your project gets inverted-index search** — this repo ships an
[AI integration skill](skill/searchd/SKILL.en.md): indexing, bulk import, write/update/delete sync,
search page, highlighting and autocomplete are all implemented by the AI following ready-made recipes.
See [§0](#0-let-an-ai-wire-search-into-your-project-recommended).

> Design docs: [REQUIREMENTS.en.md](REQUIREMENTS.en.md) ｜ [DESIGN.en.md](DESIGN.en.md) ｜ Tasks & progress: [TASKS.en.md](TASKS.en.md) ｜ Benchmarks: [bench/RESULTS.en.md](bench/RESULTS.en.md)

---

## 0. Let an AI wire search into your project (recommended)

**The headline workflow**: hand the repo's [`skill/searchd/`](skill/searchd/SKILL.en.md) to your AI coding
assistant and it can build the whole "inverted-index search" feature inside your own project —
without you reading the entire API first.

### Three steps

| Step | What to do |
|---|---|
| **① Start the service** | One-shot script (recommended): `powershell -File skill/searchd/scripts/install.ps1` (Windows) / `./skill/searchd/scripts/install.sh` (Linux·macOS). It generates the config and self-checks. Or `docker compose up -d`, or just run the binary |
| **② Install the skill** | Copy `skill/searchd/` into your AI tool's skills directory, or drop it into your repo (`.ai/skills/searchd/`) |
| **③ Say one sentence** | "Add site search to this blog using the searchd already running at http://127.0.0.1:18888" |

```powershell
# ② Install into the DeepSeek Harness skills directory (other tools work the same way: use their skills dir)
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"

# ③ Pre-flight self-check: 19 checks, writes only to a scratch index, cleans up afterwards
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888
```

### What you can say (concrete examples for step ③)

Once the skill is installed, any of these gets the AI working immediately:

```text
# Blog / content site
"Add site search to this blog using the searchd already running at http://127.0.0.1:18888"

# Docs site / knowledge base
"Index the articles of this docs site into searchd and build a search page with highlighting and pinyin autocomplete"

# Admin backend
"The products table has no search. Use searchd to add search over name and description, with filtering"

# Existing search that performs badly
"Searching for 泛型 returns nothing — check whether the searchd index schema and analyzer are set up correctly"
```

### What the AI does with the skill

The skill is not one long document; it is a **decision tree plus copy-ready recipes**:

| Skill content | What the AI produces from it |
|---|---|
| `SKILL.md` §0 pre-flight check | Verify `/healthz`, the version and the target index first — **no code before that** |
| `SKILL.md` §4 hard constraints (13 of them) | Deep-paging limit 10000, `size ≤ 100`, `multi_value` defaults to true, Chinese tokenization, phrase queries are AND-approximations, aggregation fields must be `keyword`, cache and scan boundaries, keys must be URL-encoded… pitfall avoidance from the start |
| `SKILL.md` §7 anti-patterns | No ES DSL, no `rebuild` on every request, no one-request-per-document, don't treat searchd as a database |
| `recipes/blog-search.md` | Index JSON → search client (6 methods) → lifecycle hooks → `/api/search` → frontend → verification commands |
| `recipes/frontend-integration.md` | Debounce + `AbortController`, dropdown rendering, **safe highlight rendering (XSS-safe)**, empty state, paging cap |
| `recipes/backend-sync.md` | Publish/edit/delete hooks, bulk backfill, retry and idempotency, reconciliation, analyzer migration |
| `references/*.md` | Endpoints/params/error codes, schema design, query syntax, autocomplete, ops config, troubleshooting tables |

### Why we let the AI modify code directly

- Every **parameter, default, error code and limit** in the skill is written against v1.0.6's **measured behaviour**, not guessed
  (e.g. deep paging returns 400, `/healthz` is a bare response, `keyword` does not fold case, `fields` values are a string for single values and an array for multi-values, aggregation `size ≤ 200`).
- It ships a **smoke-test script**: after the AI changes something, let it run once; the 19 checks cover write → search → highlight → positions → autocomplete → tag aggregation → delete → error branches.
- Run the smoke test before integration and again afterwards; any difference means the wiring is wrong.

### What you end up with

```
business DB (source of truth) ──write/update/delete──►  searchd inverted index
     │                                                        │
     │ read body by key                                       │ search (relevance + business score)
     ▼                                                        ▼
frontend search page  ◄── /api/search (highlight/autocomplete) ──  your backend (holds the token, trims fields)
```

- Site search (relevance ranking + highlighted snippets + paging)
- Search-box autocomplete (term prefix / full pinyin / initials)
- Publish/edit/delete automatically sync the index; one-shot backfill for historical data
- Optional at write time: **automatic HTML stripping**, **automatic tag extraction** (v1.0.4, enabled by default)
- **Tag aggregation / category pages** (v1.0.6): whole-index Top-N tags, facets and per-category grouped statistics, returned directly by searchd

### Real-world case studies (recommended first read)

Two shipped case studies with full prompts, deployment shape, verification data and screenshots:

| Case | Scale | Result |
|---|---|---|
| [Case 1: legal explainer article library](docs/CASES-ai-integration.en.md) | 201 Markdown files | One-sentence request; the AI read the skill and delivered a web reader with autocomplete/highlighting/paging in 39 s; `live_docs=201` reconciled |
| [Case 2: sports-civilisation blog](docs/CASES-ai-integration.en.md) | 15 long articles | AI built the site from scratch + deployed searchd + imported + frontend; `docs=15`, `q=举国体制` hits 8, smoke test 16/16 (the version at the time was v1.0.5) |

Full text: [docs/CASES-ai-integration.en.md](docs/CASES-ai-integration.en.md) (includes common AI mistakes and an integration checklist).

### Two ways to integrate

| | **AI-skill integration (recommended)** | Manual integration |
|---|---|---|
| Best for | Letting the AI change your project directly | You want to control every step / need team review |
| Starting point | [§0](#0-let-an-ai-wire-search-into-your-project-recommended) ｜ [skill/searchd/SKILL.en.md](skill/searchd/SKILL.en.md) | [§1 5-minute quickstart](#1-5-minute-quickstart) ｜ [docs/INTEGRATION-GUIDE.en.md](docs/INTEGRATION-GUIDE.en.md) |
| Output | Index / client / sync hooks / frontend shaped to your project structure | You write it step by step following the guide |
| Self-check | `scripts/smoke.ps1` (19 checks) | The same script works for both ways |

> Full developer integration guide: [docs/INTEGRATION-GUIDE.en.md](docs/INTEGRATION-GUIDE.en.md)
> (Node/Go examples, safe frontend rendering, error handling, go-live checklist).

---

## 1. 5-minute quickstart

```bash
# 1) Build (Go 1.22+)
go build -o searchd ./cmd/searchd

# 2) Start (default 0.0.0.0:18888, data directory ./data)
./searchd -config config.yaml

# 3) Create an index
curl -X PUT http://127.0.0.1:18888/v1/indices/news -d '{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true}
  }
}'

# 4) Write a document (field values may be a string or an array of strings)
curl -X PUT http://127.0.0.1:18888/v1/indices/news/docs/10086 -d '{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "福彩开奖结果",
    "author": "老王",
    "content": "本期福彩双色球开奖，福彩号码公布。",
    "tags": ["福彩", "双色球"]
  }
}'

# 5) Search (fields, highlighting, hit positions)
curl -G 'http://127.0.0.1:18888/v1/indices/news/search' \
  --data-urlencode 'q=福彩' --data-urlencode 'highlight=true' --data-urlencode 'with_fields=true'

# 6) Autocomplete: term prefix / pinyin / initials
curl -G 'http://127.0.0.1:18888/v1/indices/news/suggest' --data-urlencode 'q=福'
curl -G 'http://127.0.0.1:18888/v1/indices/news/suggest' --data-urlencode 'q=fucai'
```

Full script: [examples/quickstart.sh](examples/quickstart.sh).

## 2. Core concepts

| Concept | Description |
|---|---|
| Index | An independent index (called "theme" in older versions) |
| Key | Document business primary key, unique; writing the same key again = full overwrite (the old version becomes invisible immediately) |
| Field | Dynamic field; configurable `indexed/stored/weight/analyzer/positions/multi_value` |
| Analyzer | `zh` (gse Chinese segmentation), `en` (lowercase tokenization), `keyword` (whole string as one term) |
| Segment | Immutable index segment; writes go to a memtable first, get flushed at a threshold, and are merged in the background |
| Positions | Hit offsets, recording "value index + token ordinal + starting rune offset" |

## 2.5 Automatic HTML stripping

When your body text comes from a rich-text editor, a crawler or a CMS, you don't have to convert it to plain
text yourself — just mark the field as HTML:

```json
"content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh","html":true}
```

At write time the server removes `<script>`/`<style>` and their contents, removes comments, turns block-level
tags into spaces, deletes inline tags, decodes entities such as `&amp;` / `&lt;` / `&#x4F60;`, and collapses
consecutive whitespace. **The inverted index, `GET doc` and highlighting are all built on plain text.**

- Can also be enabled globally: `data.strip_html: true` (applies to every searchable non-`keyword` field).
- Off by default, so existing data behaviour is unchanged; a field-level `html` wins over the global switch.
- To keep the original HTML for display, use a separate field `{"indexed":false,"stored":true}` and don't set `html`.


## 2.6 Automatic tags (v1.0.4)

At write time the service extracts "the most reasonable few tags" from the body and stores them in the derived
field `auto_tags` (enabled by default):

```json
"content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}
// after writing, GET doc also contains:
// "auto_tags": ["倒排", "索引", "检索"]
```

- **Algorithm**: a TF-IDF variant (saturated tf × idf × title boost 2x); single characters, pure symbols,
  pure numbers and stopwords are filtered out, and the term must appear ≥2 times in this document
  (terms hit in the title are relaxed to 1); adjacent single Han characters are merged into bigrams
  (`泛` + `型` → `泛型`).
- **Dynamic**: idf comes from the **current corpus**, so as you keep writing, the tags of the same article change.
  Stored tags are refreshed by `POST /tags/recompute` (equivalent to an online rebuild); the real-time endpoint
  recomputes against the latest corpus on every call.
- **Config**: `auto_tags.enabled` (default true), `size` (default 5), `field`, `index` (whether tags are searchable/filterable).
- **`index: false` (default)**: stored but not indexed, so it adds no index size and does not affect search or autocomplete;
  if you want "click a tag to filter", set `index: true` and filter with `+auto_tags:Go`.
- On a non-`dynamic` index where the field is not declared, tagging is **skipped** — the schema is never changed silently.

Related endpoints:

| Method | Path | Description |
|---|---|---|
| GET | `/v1/indices/{name}/docs/{key}/tags?size=5` | Real-time tags (current corpus, not persisted) |
| POST | `/v1/indices/{name}/tags/extract` | Extract tags from arbitrary text `{title,content,size}` or `{fields}` |
| POST | `/v1/indices/{name}/tags/recompute` | Recompute stored tags against the current corpus (= online rebuild) |

## 2.7 Tag aggregation / category pages (v1.0.6)

Category features no longer have to scan the corpus and total things up themselves: searchd returns whole-index
Top-N tags, facets and grouped statistics directly.

```bash
# Top 20 tags across the whole index (field defaults to auto_tags; one call gets the result)
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"

# Whole-index facets over business tags + category
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"

# Grouped statistics: top tags inside each category
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

**Ranking contract (fixed server-side; consume it as-is)**:

- `count` = **number of live documents containing that tag** (document frequency, not term frequency/occurrences);
  a repeated value inside one document counts once.
- `count` descending; ties broken by tag value ascending; `ratio = count/docs`.
- `total_terms` is the post-filter candidate tag total (unaffected by `size` truncation).
- Fields must be `keyword`. `auto_tags` defaults to `index:false` → `source=scan` (full-index scan, O(N));
  for a large corpus set `auto_tags.index: true` or declare your own keyword tag field → `source=index` (posting fast path).
- Results are cached for 30 seconds (`facets.cache_seconds`); any write/rebuild invalidates them immediately.
- See also the [skill API reference](skill/searchd/references/api.en.md).

Related endpoints:

| Method | Path | Description |
|---|---|---|
| GET | `/v1/indices/{name}/tags/top` | Whole-index Top-N tags (`field` / `size` / `min_count` / `sort`) |
| GET | `/v1/indices/{name}/facets` | Facets (`fields`) and grouped statistics (`group_by`) |

## 3. HTTP API

> For **integration work** read [docs/INTEGRATION-GUIDE.en.md](docs/INTEGRATION-GUIDE.en.md): a complete guide from
> creating an index to production operations, with Node/Go examples, frontend integration, error handling and a
> go-live checklist. Below is the quick reference.

Uniform response: `{"code":0,"msg":"ok","request_id":"...","data":{...}}`; a non-zero code is returned together
with the matching HTTP status code.

### Indices

| Method | Path | Description |
|---|---|---|
| PUT | `/v1/indices/{name}` | Create an index (schema as above) |
| GET | `/v1/indices` | List indices |
| GET | `/v1/indices/{name}` | schema + stats + memory |
| DELETE | `/v1/indices/{name}` | Delete an index (moved into `.trash`) |
| GET | `/v1/indices/{name}/stats` | Stats + memory metrics |
| POST | `/v1/indices/{name}/rebuild` | Rebuild in place from stored text |

### Documents

| Method | Path | Description |
|---|---|---|
| PUT | `/v1/indices/{name}/docs/{key}` | Write / overwrite |
| GET | `/v1/indices/{name}/docs/{key}` | Read stored fields (multi-value fields return arrays) |
| DELETE | `/v1/indices/{name}/docs/{key}` | Delete |
| POST | `/v1/indices/{name}/docs/bulk` | NDJSON bulk (supports `Content-Encoding: gzip`) |
| GET | `/v1/indices/{name}/docs/{key}/terms` | **B endpoint**: all positions of some terms inside one document |

Each bulk line is one document; `{"delete":{"key":"..."}}` deletes:

```json
{"key":"1","url":"u1","fields":{"title":"中国 北京","content":"经济 新闻"}}
{"key":"2","url":"u2","fields":{"title":"中国 上海","content":"体育 新闻"}}
{"delete":{"key":"1"}}
```

Returns `received/indexed/updated/deleted/failed` plus per-line errors (up to 100).

### Search

`GET /v1/indices/{name}/search`

| Parameter | Default | Description |
|---|---|---|
| `q` | required | Syntax: `term`, `+must`, `-exclude`, `field:term`, `"phrase"` |
| `fields` | default_fields | Restrict the fields searched |
| `sort` | `score` | `score`/`rel`/`time`/`order`/`freq` |
| `page` / `size` | 1 / 10 | size ≤ 100; `from+size ≤ 10000` |
| `highlight` | false | Return HTML snippets |
| `hl_fields` / `hl_size` / `hl_fragments` / `hl_gap` | hit fields / 120 / 2 / 4 | Highlighting parameters |
| `positions` | true | Whether to return `matches` |
| `with_fields` / `include_fields` | false / — | Whether to return stored text |
| `w_rel` / `w_order` / `w_time` | index defaults | Weight overrides |
| `k1` / `b` | index defaults | BM25 parameter overrides |

Response:

```json
{"code":0,"msg":"ok","data":{
  "total":1,"page":1,"size":10,"took_ms":0.8,
  "hits":[{
    "key":"10086","url":"https://example.com/a/10086",
    "score":9.87,"rel_score":8.10,"order_int":0.8,"timestamp":1765400000,
    "fields":{"title":"福彩开奖结果","tags":["福彩","双色球"]},
    "highlight":{"content":"本期<em>福彩</em><em>双色球</em>开奖…","tags":["<em>福彩</em>","<em>双色球</em>"]},
    "matches":[{"term":"福彩","field":"content","value_index":0,"positions":[2]}]
  }]
}}
```

- `highlight` returns a string for single-value fields and an **array per value** for multi-value fields;
  only `<em>` is injected and the original HTML is already escaped.
- `positions` are rune start offsets; `value_index` identifies which value of a multi-value field was hit.

### Autocomplete

`GET /v1/indices/{name}/suggest?q=福&size=10&fields=title,content&type=auto&empty=true`

- Input containing Chinese → term prefix; pure ASCII → pinyin (full pinyin/initials); `type` can force `term`/`pinyin`.
- Returns `items[].text / df / fields[] / matched_by`, plus `mode` (term/pinyin/fallback), `pinyin_available`, `truncated`, `stale_ms`.

`POST /v1/indices/{name}/suggest/reload` rebuilds the autocomplete index immediately.

### Tag aggregation (v1.0.6)

| Method | Path | Description |
|---|---|---|
| GET | `/v1/indices/{name}/tags/top` | Whole-index Top-N tags; `count` = live documents, `sort=count\|term`, `size ≤ 200` |
| GET | `/v1/indices/{name}/facets` | Generic facets (`fields`, up to 8) and grouped statistics (`group_by`); fields must be `keyword` |

### Operations

`GET /healthz` → `{"status":"ok","version":"...","uptime_ms":...,"indices":[...],"disk_writable":true}`

## 3.1 Security and rate limiting

By default the service is open to everyone (intranet / single-machine use). If you expose it to the internet you must configure:

```yaml
server:
  token: "your-secret"          # or tokens: ["a","b"] to support multiple tokens
  rate_limit_qps: 50            # token bucket per client IP
  rate_burst: 50
```

Clients may send either form:

```bash
curl -H 'Authorization: Bearer your-secret' ...
curl -H 'X-API-Token: your-secret' ...
```

- Missing or wrong token → `401` (`code=401`); over the limit → `429` with a `Retry-After` header.
- `/healthz` requires no auth and is not rate limited, so it is easy to probe.
- The client IP is taken from the first `X-Forwarded-For` entry when present, otherwise the connection address
  (make sure that header is trustworthy when you run behind a proxy).
- Tokens are compared in constant time to avoid timing side channels.

## 4. Command line

```bash
searchd -config config.yaml            # start the service
searchd -version                       # print the version
searchd segdump -dir data/indices/news/segments/seg_000001 -sample 20
searchd verify  -dir <segment dir>     # full decode + semantic validation
searchd rebuild -config config.yaml -index news
searchd snapshot -config config.yaml -index news -out ./snap-news
searchd restore -snapshot ./snap-news -data ./data -index news
```

## 4.1 Web admin console

Open **`http://127.0.0.1:18888/admin`** in a browser (the page is embedded in the binary — nothing extra to deploy, no external dependencies).

| Section | What you can do |
|---|---|
| Resource usage | heap_alloc/inuse/sys, GC count and time since last GC, goroutines, `heap_alloc/next_gc` progress bar |
| Disk usage | Total data-directory size, per-index "total/segments/WAL/docstore/postings/segment count", segment-level detail |
| Runtime | Go version, NumCPU/GOMAXPROCS, GC count, GOGC and GOMEMLIMIT |
| Indices | schema table, stats, segment list, raw JSON; rebuild index / rebuild autocomplete |
| Search debugging | Query syntax, fields, sort, paging, highlight/positions/stored fields, weight overrides; results include highlighted snippets and raw JSON |
| Document / positions | Read stored fields by key; query `matches` by key+terms (B endpoint) |
| Autocomplete | q/size/type/fields, showing candidate `df` and hit fields |

- The page itself is **auth-free** and contains no data; the `/admin/api/overview` and `/v1/*` calls it makes **still need a token**.
  When auth is enabled, paste the token in the top-right corner (it is kept in browser localStorage) and subsequent requests carry it automatically.
- The overview refreshes every 15 seconds; it is read-only and very cheap.
- The overview endpoint is also usable directly: `curl -H 'Authorization: Bearer <token>' http://127.0.0.1:18888/admin/api/overview`

## 5. Configuration

See [config.yaml](config.yaml); every option has a default and a comment. Environment variables use the `SEARCHD_`
prefix, for example:

```bash
SEARCHD_SERVER_ADDR=0.0.0.0:18000 SEARCHD_DATA_PATH=/var/lib/searchd ./searchd
```

Key options:

| Option | Default | Description |
|---|---|---|
| `data.sync` | `interval` | `always` / `interval` / `never` (WAL flush policy) |
| `data.segment_docs` | 25000 | Memtable flush threshold (lower it to reduce peak memory) |
| `data.merge_factor` | 8 | Merge fanout |
| `data.merge_max_docs` | 50000 | **Doc cap per merge** (bounds merge memory) |
| `data.docstore_cache_bytes` | 64MB | Stored-text block cache |
| `auto_tags.enabled` | true | **Extract tags at write time** (written to the `auto_tags` field; see §2.6) |
| `auto_tags.size` | 5 | Maximum number of tags per document |
| `auto_tags.index` | false | Whether the tag field is indexed (when true you can filter with `+auto_tags:term`) |
| `data.strip_html` | false | **Strip HTML from searchable fields at write time** (tags/script/comments, entities, whitespace); a field-level `html: true` enables it per field |
| `search.warmup_terms` | 200 | Number of top-df terms warmed up in the background after start |
| `search.postings_cache_blocks` | 4096 | Postings block cache entries per segment (0 disables) |
| `facets.cache_seconds` | 30 | Tag-aggregation / facet result cache TTL (0 = no cache; invalidated on every write/rebuild) |
| `facets.max_scan_docs` | 0 | Cap on documents read by a full-index scan (>0 truncates and sets `partial=true`; 0 = unlimited) |
| `server.token` / `server.tokens` | empty | Static token auth (empty = no auth) |
| `server.rate_limit_qps` | 0 | Per-client-IP token-bucket QPS cap (0 = unlimited) |
| `server.rate_burst` | 0 | Token-bucket capacity |
| `runtime.gc_percent` | 50 | Maps to GOGC; smaller = tighter heap, more frequent GC |
| `runtime.memory_limit_mb` | 0 | Maps to GOMEMLIMIT; 0 = unlimited. **Never set it close to the live heap** (for 1M docs use ≥1.5GB or leave 0) |
| `runtime.free_os_memory_seconds` | 300 | Periodically return idle memory to the OS, 0 = off |
| `server.query_timeout` | 5s | Query timeout |
| `server.ingest_timeout` | 300s | Write-side timeout (replaces the HTTP WriteTimeout so long bulk writes are not cut off) |
| `log.slow_query_ms` | 50 | Anything slower is logged as a slow query |
| `suggest.pinyin` | true | Pinyin / initials autocomplete |

## 5.9 One-shot install script (since v1.0.5)

If you'd rather not hand-write a config: use the install script that ships with the skill. Four modes, automatic
`config.yaml` generation, and a `/healthz` self-check after start.

```powershell
# Windows: go mode (needs Go 1.22+); also supports -Mode binary / docker / compose
powershell -ExecutionPolicy Bypass -File .\skill\searchd\scripts\install.ps1 -Port 18888

# Different port + automatically generated token (auth enabled)
powershell -ExecutionPolicy Bypass -File .\skill\searchd\scripts\install.ps1 -Port 19000 -WithToken
```

```bash
# Linux / macOS
./skill/searchd/scripts/install.sh --port 18888
./skill/searchd/scripts/install.sh --mode docker --install-dir /opt/searchd
```

| Mode | Description |
|---|---|
| `go` (default) | `go build` from source and start it |
| `binary` | Use an existing binary (`-Binary` to point at it) |
| `docker` | Build the image + `docker run`, mounting data and config |
| `compose` | Generate a compose file, then `docker compose up -d` |

The script pre-checks the port (if an instance is already running it does not deploy again), generates the config
(port / data directory / optional token / common tuning), starts the service and polls `/healthz`; on failure it
prints the tail of the log so you can see why. Details:
[skill/searchd/recipes/install-and-deploy.en.md](skill/searchd/recipes/install-and-deploy.en.md).


## 6. Docker

### 6.1 docker compose (recommended)

```bash
docker compose up -d          # build and start
docker compose logs -f        # follow logs
docker compose down           # stop (data stays in the volume)
```

- Data directory: host volume `searchd-data` → container **`/opt/searchd/data`**
- Config: `/etc/searchd/config.yaml` inside the container (built-in [config.docker.yaml](config.docker.yaml))
- Port: `18888` by default; override with `SEARCHD_PORT=18000 docker compose up -d`
- Health check is built in (`/healthz`), `restart: unless-stopped`

### 6.2 Plain docker run

```bash
docker build -t searchd .
docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data \
  --name searchd searchd
curl http://127.0.0.1:18888/healthz
```

### 6.3 Custom configuration

```bash
docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data \
  -v ./config.docker.yaml:/etc/searchd/config.yaml:ro \
  --name searchd searchd
```

> `data.path` in a custom config must point at `/opt/searchd/data`, otherwise data will not land in the mounted volume.
> You can also override with environment variables only: `-e SEARCHD_SERVER_TOKEN=xxx -e SEARCHD_LOG_LEVEL=debug`.
>
> Data layout: `/opt/searchd/data/indices/<index name>/...`, `/opt/searchd/data/wal/...`.
> For backups, copy the whole directory or use `searchd snapshot` (see §4 command line).

## 7. Known limitations

- **Cold start**: the tokenizer dictionary (~200 MB) is loaded synchronously at startup (about 1 second), then hot terms are
  warmed up in the background; the first query after the process is ready costs about 20 ms (about 1.5 s without warm-up).
  Startup time therefore grows by about 1 second — expected behaviour.
- **Single machine**: no replicas, no distribution; risk is reduced with WAL + `snapshot` backups.
- **Memory**: the ~200 MB resident footprint is the gse Chinese dictionary (a fixed cost); for 1M documents see
  [bench/RESULTS.en.md](bench/RESULTS.en.md) §4. Prefer latency → `runtime.gc_percent` 100–200 (fewer GCs, lower latency,
  more memory); prefer memory → 50. If you set `memory_limit_mb`, it must be ≥1.5x the live heap (for 1M docs use ≥1.5GB or
  leave it at 0); setting it too tight causes GC starvation and slows bulk writes.
- **Phrase queries** are currently an "AND within the same clause" approximation and do not verify adjacency (P2).
- **Deep paging** is capped at 10000; `search_after` is not implemented.
- **Cross-process locking** is not implemented (run only one instance per data directory).
- Text inverted index only: **tag aggregation / facets / grouped statistics over `keyword` fields are supported** (v1.0.6);
  no vectors, no numeric range queries, no SQL-style arbitrary aggregation or JOINs. When the tag field is not indexed,
  aggregation falls back to a full-index scan (O(N)), so index your tag/category fields as `keyword` for a large corpus.

## 8. Development

```bash
go build ./... && go vet ./... && go test ./...
go run ./cmd/datagen -out bench/docs100k.ndjson -docs 100000 -words 40 -zipf 1.8   # generate data
go run ./cmd/bench -mode write  -base http://127.0.0.1:18888 -index news -file bench/docs100k.ndjson
go run ./cmd/bench -mode search -base http://127.0.0.1:18888 -index news -n 3000 -c 4
```

### Bulk-import articles from a directory

```bash
# Scan all .md/.txt files in the directory and map them to title/content/topic/version/file_type/path fields
go run ./cmd/importer -dir "D:\知识文章\知识文章" -base http://127.0.0.1:18888 -index it-articles -recreate
go run ./cmd/importer -dir <directory> -dry       # count only, do not write
```

### Full API self-check

```bash
go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles
go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles -only suggest   # autocomplete cases only
```

Windows has no cgo, so run `go test -race` in CI (the Linux job).

Complete test cases for the article corpus (with curl examples and expected results):
[docs/TESTCASES-it-articles.en.md](docs/TESTCASES-it-articles.en.md), executable script:
[examples/it-articles-testcases.ps1](examples/it-articles-testcases.ps1).

### The AI integration skill (quick reference)

Full usage in [§0](#0-let-an-ai-wire-search-into-your-project-recommended); directory guide in [skill/README.en.md](skill/README.en.md).

```powershell
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"   # install
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888
```

Skill structure: `SKILL.md` (entry / hard constraints / anti-patterns) + `references/` (api, schema, query, autocomplete,
ops, troubleshooting) + `recipes/` (blog integration, frontend, backend sync) + `scripts/` (install + 19-check smoke test).

### Repository conventions (what is not committed)

`.gitignore` blocks the following — **do not commit them**:

| Category | Examples |
|---|---|
| Go build output | `searchd`, `searchd.exe`, `*.test.exe`, `dist/`, `bin/` |
| Packaging / release files | `*.zip`, `*.tar.gz`, `*.tgz`, `*.7z`, `*.deb`, `*.rpm`, `*.msi` |
| Runtime data directories | `data/`, `data-*/` (e.g. `data-it-articles/`), `bench/data*/`, `snap*/`, `restore*/` |
| Corpora and logs | `*.ndjson`, `bench/*.log`, `*.log`, `*.err`, `*.out`, `*.pid` |
| Local configs | `config-it.yaml`, `cfg-*.yaml`, `smoke-*.yaml` (machine-specific paths/ports) |
| Coverage and profiles | `cover`, `cover.out`, `*.prof`, `*profile` |
| IDE / OS | `.idea/`, `.vscode/`, `.DS_Store`, `Thumbs.db` |

Before committing you can self-check with `git add -A --dry-run` (it should only list source, docs and config templates).

`.gitattributes` normalises line endings (LF in the repo, CRLF on checkout for `*.ps1`, binaries are left untouched).

> If `git push` fails with `SSL_ERROR_SYSCALL` or `Connection was reset`, the OpenSSL backend is failing the handshake
> on some networks; run `git config http.sslBackend schannel` (Windows native TLS) once.

---

## 9. Documentation

Chinese is the default language; every document also has an English edition (`*.en.md`).

| Document | 中文 | English |
|---|---|---|
| Project overview | [README.md](README.en.md) | **README.en.md** (this file) |
| Requirements | [REQUIREMENTS.md](REQUIREMENTS.en.md) | [REQUIREMENTS.en.md](REQUIREMENTS.en.md) |
| Design | [DESIGN.md](DESIGN.en.md) | [DESIGN.en.md](DESIGN.en.md) |
| Tasks & progress | [TASKS.md](TASKS.en.md) | [TASKS.en.md](TASKS.en.md) |
| Changelog | [CHANGELOG.md](CHANGELOG.en.md) | [CHANGELOG.en.md](CHANGELOG.en.md) |
| Developer integration guide | [docs/INTEGRATION-GUIDE.md](docs/INTEGRATION-GUIDE.en.md) | [docs/INTEGRATION-GUIDE.en.md](docs/INTEGRATION-GUIDE.en.md) |
| AI integration case studies | [docs/CASES-ai-integration.md](docs/CASES-ai-integration.en.md) | [docs/CASES-ai-integration.en.md](docs/CASES-ai-integration.en.md) |
| Corpus test cases (90+) | [docs/TESTCASES-it-articles.md](docs/TESTCASES-it-articles.en.md) | [docs/TESTCASES-it-articles.en.md](docs/TESTCASES-it-articles.en.md) |
| Benchmarks | [bench/RESULTS.md](bench/RESULTS.en.md) | [bench/RESULTS.en.md](bench/RESULTS.en.md) |
| AI skill (entry) | [skill/searchd/SKILL.md](skill/searchd/SKILL.en.md) | [skill/searchd/SKILL.en.md](skill/searchd/SKILL.en.md) |
| AI skill (readme) | [skill/README.md](skill/README.en.md) | [skill/README.en.md](skill/README.en.md) |

The skill's `references/` and `recipes/` also have English editions, e.g.
[`api.en.md`](skill/searchd/references/api.en.md), [`blog-search.en.md`](skill/searchd/recipes/blog-search.en.md).
