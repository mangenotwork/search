# searchd Integration and Development

> 🌐 [中文](SKILL.md) | **English**

> Note: the source file's YAML frontmatter (`name`/`description`) is omitted here; use the original `SKILL.md` for skill activation.

searchd is a **single-node HTTP inverted-index search service** (not a library, and it has no SDK). Your project
calls it over HTTP; it takes care of analysis, the inverted index, scoring, highlighting, and autocomplete. Do not
try to import its Go packages, and do not use Elasticsearch syntax.

## 0. Do the connectivity check first (mandatory, do not skip)

Before writing any business code, confirm three things: **the service is reachable, the version is right, and the
target index exists**.

```bash
# 1) Is the service alive (/healthz is a bare response, with no code/msg envelope)
curl -s http://127.0.0.1:18888/healthz
# Expected: {"status":"ok","version":"v1.0.6","uptime_ms":...,"indices":[...],"disk_writable":true}

# 2) Which indices exist
curl -s http://127.0.0.1:18888/v1/indices

# 3) Fields and size of the target index
curl -s http://127.0.0.1:18888/v1/indices/<index-name>
```

- If `version` is `dev` or does not match what you expect → first confirm which version is deployed (`searchd -version`).
- If `status=error` or `disk_writable=false` → the disk is not writable; fix the deployment first and do not continue writing business code.
- If the index does not exist → you need to create it first (see [references/schema-and-analysis.md](references/schema-and-analysis.en.md)).
- If the service has auth enabled, every `/v1/*` and `/admin/api/*` call must carry a token (see [references/ops-and-config.md](references/ops-and-config.en.md)).
  Use `curl -H "Authorization: Bearer $TOKEN"` or `-H "X-API-Token: $TOKEN"`.

If any of the above fails, **do not assume the API works**; troubleshoot first following
[references/troubleshooting.md](references/troubleshooting.en.md).

### 0.5 Not deployed yet?

If the `/healthz` probe does not get through, or the user explicitly says "it is not installed yet", **deploy first
and only then write business code**, using [recipes/install-and-deploy.md](recipes/install-and-deploy.en.md). The
least-effort route is the one-shot script shipped with the repository:

```powershell
# Windows: go mode (also -Mode binary / docker / compose); generates the config and self-checks automatically
powershell -ExecutionPolicy Bypass -File scripts/install.ps1 -Port 18888
```

```bash
# Linux / macOS
./scripts/install.sh --port 18888
```

The script does the following automatically: port preflight → directory preparation → build / fetch image →
**generate config.yaml** → start → poll `/healthz` → print the integration information.
Do not hand-write a config and guess at the fields (missing entries have defaults, but a wrong port or data
directory leads to "it started up but I cannot connect to it").

## 1. Mental model (determines how you write your code)

| Concept | Meaning | Effect on you |
|---|---|---|
| `key` | Unique doc identifier, **provided by you** (e.g. `post-123`, an article slug) | A repeated POST with the same key = full overwrite; the old content becomes invisible immediately |
| `fields` | Dynamic fields (`title`/`content`/`tags`…), field names are yours to choose | A field must first appear in the schema, or be written into an index with `dynamic:true`, before it can be searched |
| Write-then-searchable | Once the write succeeds it is searchable at once (it goes into the memtable first, without waiting for a disk flush) | No "wait for the index to refresh" sleep is needed |
| Search | Term matching + BM25 + business score, returns a list of `key`s | Results only guarantee `key` uniqueness; fetch the body from your own database by key, or get it directly with `with_fields=true` |
| `positions` | Positions of the matched terms inside the doc | Used for highlighting and for "where does this term appear"; off by default (saves overhead) |
| `auto_tags` | **Tags generated automatically at write time** (on by default) | Just read `auto_tags` from `GET doc`; do not compute tags yourself |
| `total` | Total number of matches (exact) | Can be used directly for the paging total display |

### 1.1 Tag aggregation (v1.0.6): category pages / tag clouds straight from searchd

- `GET /v1/indices/{name}/tags/top?size=20` returns the **top 20 tags across the whole index**; `field` defaults to `auto_tags`.
  **The ranking metric is fixed**: `count` = **number of live documents containing that tag** (document frequency, not term
  frequency/occurrences); sorted by count descending, ties by tag lexicographic order; `total_terms` is the candidate total;
  `ratio = count/docs`. The business side **does not** need to walk documents or scan the DB to aggregate tags itself.
- `GET /v1/indices/{name}/facets?fields=tags,category` provides generic facets;
  add `group_by=category` for grouped statistics (e.g. "top tags per category").
- Aggregation fields must be `keyword`. `auto_tags` is `index:false` by default, so it goes through a whole-index scan
  (`source=scan`); for large corpora set `auto_tags.index: true` or declare your own keyword tag field so it uses the
  inverted index (`source=index`).

## 2. Decision tree: what you want to do → which doc to read

| What you want to do | Read |
|---|---|
| Call the API, look up endpoints/params/responses/error codes | [references/api.md](references/api.en.md) |
| Design fields, choose an analyzer, tune weights, multi-value fields | [references/schema-and-analysis.md](references/schema-and-analysis.en.md) |
| Write queries, sorting, pagination, highlight, positions | [references/query-and-ranking.md](references/query-and-ranking.en.md) |
| Build search-box autocomplete (term / pinyin / initials) | [references/suggest.md](references/suggest.en.md) |
| Use or tune auto tags | [references/api.md](references/api.en.md), auto tags chapter |
| **Tag clouds/category pages (whole-index Top-N, facet, grouped statistics)** | [references/api.md](references/api.en.md) §3.5 tag aggregation |
| Deployment, config, backup, monitoring, auth, rate limiting | [references/ops-and-config.md](references/ops-and-config.en.md) |
| **Not deployed yet / installing on a new machine** | [recipes/install-and-deploy.md](recipes/install-and-deploy.en.md) (includes `scripts/install.ps1` / `install.sh`) |
| Something went wrong | [references/troubleshooting.md](references/troubleshooting.en.md) |
| **Blog/content site getting search from scratch** | [recipes/blog-search.md](recipes/blog-search.en.md) ← first choice |
| Frontend search box and results page | [recipes/frontend-integration.md](recipes/frontend-integration.en.md) |
| Syncing the index on publish/update/delete | [recipes/backend-sync.md](recipes/backend-sync.en.md) |

## 3. Minimal integration path (follow this order)

1. **Create the index**: one-time, `PUT /v1/indices/<name>` with a schema. The fields must include at least `title` and `content`,
   both with `analyzer: "zh"` (Chinese) or `"en"` (English), and give `title` a high weight (e.g. 3.0).
   Category/tag fields (`category`/`tags`) use `analyzer: "keyword"`.
2. **Backfill historical data**: use `POST /v1/indices/<name>/docs/bulk` with bulk NDJSON (500–2000 docs per batch).
3. **Wire in incremental updates**: publish/update goes through `PUT /v1/indices/<name>/docs/<key>`, delete goes through `DELETE .../docs/<key>`.
4. **Implement search**: `GET /v1/indices/<name>/search?q=...`, adding `highlight=true` / `with_fields=true` as needed.
5. **Implement autocomplete**: `GET /v1/indices/<name>/suggest?q=<prefix>`, wired to the search-box dropdown.
6. **Implement category/tag pages**: `GET .../tags/top?size=20` (tag cloud) and `GET .../facets?fields=tags,category`
   (category page); do not scan the whole index yourself to aggregate them.
7. **Verify**: run `<SKILL_DIR>/scripts/smoke.ps1` (or go through it manually per [references/api.md](references/api.en.md)).

## 4. Hard constraints (must know before writing code; violating them causes bugs outright)

1. **Deep pagination cap**: `page*size ≤ 10000`; anything above returns **400** directly. To page deeper you must change approach (filter yourself with a time/ID cursor).
2. **The `size` cap is 100**; values above it are clamped to 100 (not an error).
3. **`multi_value` defaults to true**: leave this attribute off a field and arrays are allowed. To forbid arrays you must set `"multi_value": false` explicitly,
   otherwise an array sent by the business side is accepted and stored.
4. **Chinese analysis results depend on the dictionary**: dictionary entries stay whole (`技术`/`编程`), compound phrases are split (`电力负荷预测`→`电力`/`负荷`/`预测`), and words missing from the dictionary degrade to single characters (`泛型`→`泛`/`型`). Therefore **use `keyword` for enum/tag fields** (the whole string is one term, and it is case- and whitespace-sensitive: not folded, not trimmed), **use real terms as autocomplete prefixes** (`泛`/`泛化`), and **long words are fine for search** (multiple tokens hit in combination).
5. **Phrase queries are an AND approximation**: `"类型参数"` only guarantees that both terms appear; **adjacency is not checked**. If you need true adjacency, post-filter it yourself.
6. **`positions` are rune offsets inside the value**, not token ordinals; for multi-value fields, `value_index` tells you which value it is.
7. **Deletes are idempotent**: deleting a key that does not exist returns `200 + deleted:false`; do not treat that as an error. `key` must be encoded by the client (`encodeURIComponent` / `url.PathEscape`); the server decodes it once, and hierarchical keys containing `/` are supported (except on the B endpoint).
8. **`/healthz` is a bare response**: no `code/msg/data` envelope and no `request_id`. Do not parse it with the shared envelope parser.
9. **Do not write the same key concurrently**: the version is whatever the server's monotonically increasing counter says, and a later write overwrites an earlier one; concurrent overwrites make the business semantics incoherent.
10. **Do not send a separate PUT for every doc**: use bulk, otherwise both latency and throughput look terrible.
11. **Auto tags are "keywords", not "categories"**: `auto_tags` drift as the corpus changes (idf uses the current full-index df), so do not cache them as fixed values; for sections/categories keep using your own `category` (`keyword`). `index` defaults to `false`; to filter with `+auto_tags:term` you must change the config and run `tags/recompute` once.
12. **Aggregation fields must be `keyword`**: `tags/top` and `facets` only accept keyword fields (anything else → **400**). With no `group_by` the field must be `stored:true` or already in the inverted index; with `group_by`, every participating field plus the grouping field must be `stored:true` (grouping reads the raw text to compute co-occurrence). `field` defaults to `auto_tags`; `size` defaults to 20 (`tags/top`) / 10 (`facets`), both capped at 200 and out-of-range values return 400; `group_size` is capped at 200.
13. **Aggregation results are cached**: `facets.cache_seconds` defaults to 30 seconds; any write or rebuild invalidates the cache immediately (observable through `cache_hit` in the response). `source=index` means the fast inverted-index path (fast and exact), `source=scan` means a whole-index scan (O(N); for large corpora give the tag field a keyword inverted index). `partial=true` means the result was truncated by `facets.max_scan_docs`, so the counts are incomplete; do not present them as exact values.

## 5. Unified response format (except `/healthz`)

```json
{"code":0,"msg":"ok","request_id":"...","data":{...}}
```

- `code=0` means success; when it is non-zero, **the HTTP status code equals the code**.
- Common ones: `400` invalid params, `401` unauthorized, `404` not found, `409` conflict, `413` request body too large, `429` rate limited, `504` timeout.
- **When writing a client, branch on the code, not just on the HTTP status** (the two agree, but the code is more explicit).

## 6. Verification checklist (run it after every change)

- [ ] `GET /healthz` returns `status=ok`
- [ ] The `docs` reported by `GET /v1/indices/<name>/stats` on the target index is in the same order of magnitude as the business data (not 0, and not obviously too high)
- [ ] After writing one doc it is searchable **immediately** (verifies "write-then-searchable")
- [ ] Searching a common word returns `total>0`, and the first page's `hits` carry a `key`
- [ ] With `highlight=true`, `highlight` contains `<em>`
- [ ] With `positions=true`, `matches[].positions` is non-empty
- [ ] The autocomplete prefix (the first character the user types) produces candidates
- [ ] `GET .../tags/top?size=20` returns `items` with `count` descending and `docs > 0`
- [ ] `GET .../facets?fields=tags,category` returns a facet per field; `group_by=category` returns `groups`
- [ ] The aggregation response's `source` is what you expect (large corpora should report `index`; when it reports `scan`, evaluate whether the tag field needs an inverted index)
- [ ] After a delete it is no longer searchable
- [ ] Deep pagination past 10000 returns **400** (confirm the client has a fallback instead of a blank screen)

Running the script once and getting a full pass is less work:

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
```

## 7. Anti-patterns (what explicitly not to do)

| Anti-pattern | Why it is wrong | Correct approach |
|---|---|---|
| Using ES's `match` / `query_string` DSL | searchd only has the `q` string syntax | Use `q=term +must -exclude field:term "phrase"` |
| `POST /rebuild` before every search | a rebuild re-analyzes everything; extremely expensive | Normal writes are enough; rebuild once only after "changing the analyzer/fields" |
| One HTTP request per doc for a full import | an order of magnitude slower | `docs/bulk` in batches, 500–2000 per batch |
| Treating searchd as a database | it only returns `key` and stored fields | Your DB is the source of truth for business data; searchd only does retrieval |
| Relying on `total` for deep paging | the 10000 cap | Use `total` for the first page, switch to a cursor for deep pages |
| Rolling your own Chinese analysis/pinyin | the service has it built in | Use `analyzer: zh` and `suggest` with `type=auto` |
| Scanning the whole index / fetching every doc with `GET doc` just to aggregate tags | O(N) HTTP calls: slow and error-prone | Use `GET .../tags/top` or `GET .../facets` (v1.0.6) |
| Aggregating tags/categories over a `zh` field | Compound values get split, so what you aggregate is not the business tag | Use `analyzer: "keyword"` for tag/category fields |
| Treating `auto_tags` as fixed categories | They drift as the corpus changes | Use your own `category` (keyword) for categories; use `/tags/top` for a live tag cloud |
| Storing a token in plaintext in a public repository on the client | leaks it | Put search behind a backend proxy and keep the token on the server |

## 8. Integration shape with each kind of project

- **Recommended**: wrap a search client in the project backend (create index, write, search, autocomplete, tag aggregation); the frontend calls only your own `/api/search`,
  and the backend adds the token and trims fields (so internal fields are not leaked to the browser). Category pages and tag clouds are served by the backend after it calls
  `/tags/top` and `/facets`; there is no second aggregation pass in the frontend or in the database.
- The frontend should **not** call searchd directly (unless it is on an intranet and has no auth); otherwise the token is exposed in the browser.
- The admin console (`/admin`) is for ops only; do not wire it into business pages.

For concrete code snippets see [recipes/frontend-integration.md](recipes/frontend-integration.en.md) and
[recipes/backend-sync.md](recipes/backend-sync.en.md).
