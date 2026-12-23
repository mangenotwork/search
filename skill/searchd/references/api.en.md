# searchd HTTP API Reference

> 🌐 [中文](api.md) | **English**

All paths are prefixed with `/v1`. Except for `/healthz`, responses share one envelope:

```json
{"code":0,"msg":"ok","request_id":"...","data":{...}}
```

`code=0` means success; on failure the HTTP status code == `code` (400/401/404/409/413/429/504).
When auth is enabled, send `Authorization: Bearer <token>` or `X-API-Token: <token>`.

> In Windows PowerShell, `curl` is an alias for `Invoke-WebRequest`; write `curl.exe` instead.
> For CJK parameters use `-G` + `--data-urlencode` (curl encodes them correctly).

---

## 1. Health and Operations

### `GET /healthz` (no auth, **raw response**)

```json
{"status":"ok","version":"v1.0.6","uptime_ms":12345,"indices":["blog"],"disk_writable":true}
```

`status=error` + HTTP 503 signals an anomaly such as an unwritable disk; treat it as the service being unavailable.

### `GET /` (no auth)

`{"code":0,"data":{"service":"searchd","version":"v1.0.6","docs":"/healthz"}}`

### `GET /admin` (no auth, HTML)

Embedded Web admin console (resource usage / disk / indices / search debugging / docs / positions / autocomplete). The page itself carries no data.

### `GET /admin/api/overview` (**auth required**)

```json
{"code":0,"data":{
  "version":"v1.0.6 (commit ..., built ...)",
  "version_short":"v1.0.6",
  "uptime_ms":6873,
  "runtime":{"num_cpu":12,"gomaxprocs":12,"goroutines":7,"go_version":"go1.25.0",
             "num_gc":1,"last_gc_ms_ago":6864.5,"gc_percent":100,"memory_limit_mb":0},
  "memory":{"heap_alloc_mb":3.8,"heap_inuse_mb":4.9,"heap_sys_mb":7.7,
            "sys_mb":12.9,"num_gc":1,"goroutines":7,"next_gc_mb":6.6},
  "disk":{"data_path":"./data","total_bytes":12308268,
          "indices":[{"name":"blog","total_bytes":6119186,"segments_bytes":6117386,
                      "wal_bytes":0,"docstore_bytes":1787139,"postings_bytes":4306569,
                      "segments":[{"id":3,"dir":"seg_000003","bytes":6117386,
                                   "max_doc":430,"live_docs":430}]}]},
  "indices":["blog"], "auth":false}}
```

---

## 2. Indices

### `PUT /v1/indices/{name}` create an index

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false},
    "raw_path": {"indexed":false,"stored":true}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0,"time_weight":0,
               "time_half_life_days":30,"order_max":1.0}
}
```

- `fields[].indexed`: whether the field enters the inverted index (is searchable). With `false` it can only be a stored payload field.
- `fields[].stored`: whether the original text is persisted (required by `GET doc` and `with_fields`).
- `fields[].positions`: whether positions are stored (required by highlight and `matches`). Default true.
- `fields[].multi_value`: **default true**; rejecting arrays requires an explicit `false`.
- `fields[].analyzer`: `zh` (Chinese segmentation: dictionary terms are kept intact, compound phrases are split into terms, out-of-dictionary words fall back to single characters),
  `en` (split on non-alphanumeric characters and lowercased), `keyword` (the whole string is one term; **does not fold case and does not trim whitespace**).
  `zh`/`en` fold case (`Go`/`go` are equivalent), `keyword` does not (`Tech` ≠ `tech`, `" 技术"` ≠ `"技术"`).
  For enum/tag fields use `keyword`, and normalize with `trim` + case folding before writing.
- `fields[].html`: when `true`, the field value is cleaned from HTML into plain text before writing (tags/scripts/comments stripped, entities decoded, whitespace collapsed).
  Default false; the global `data.strip_html: true` applies it to every searchable non-keyword field.
- `fields[].position_gap`: the ordinal gap between multiple values, default 100.
- Invalid analyzer → **400** (validated at index creation time).
- Creating a duplicate name → **409**.
- Returns `{"name":"blog","created":true}`.

### `GET /v1/indices` list

```json
{"code":0,"data":{"indices":[{"name":"blog","docs":430}]}}
```

### `GET /v1/indices/{name}` details (schema + stats + memory)

```json
{"code":0,"data":{
  "name":"blog",
  "schema":{"dynamic":true,"default_fields":["title","content"],
            "fields":[{"id":1,"name":"content","index":true,"store":true,"positions":true,
                       "weight":1,"analyzer":"zh","multi_value":true,"position_gap":100}, ...],
            "settings":{...}},
  "stats":{"docs":430,"live_docs":430,"mem_docs":0,"segments":1,"next_version":431,"pending_wal":0},
  "memory":{...}}}
```

### `GET /v1/indices/{name}/stats`

```json
{"code":0,"data":{"stats":{"name":"blog","docs":430,"live_docs":430,"mem_docs":0,
                           "segments":1,"next_version":431,"pending_wal":0},
                  "memory":{...}}}
```

### `DELETE /v1/indices/{name}`

Returns `{"deleted":true}`; if it does not exist → 404. After deletion, `GET` on that index → 404.

### `POST /v1/indices/{name}/rebuild` rebuild

Re-analyzes the stored original text and produces a new segment. **Runs online** (queries and writes stay available during the rebuild).

```json
{"code":0,"data":{"docs":430,"rebuilt":true,"took_ms":0}}
```

- Requires every `indexed=true` field to also be `stored=true`, otherwise **400**.
- A rebuild flushes the memtable and merges segments; **do not call it often** (only needed after changing the analyzer/fields).

---

## 3. Docs

### `PUT /v1/indices/{name}/docs/{key}` write/overwrite

```json
{
  "url": "https://blog.example.com/posts/hello",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型实战",
    "content": "长正文……",
    "tags": ["Go", "泛型"]
  }
}
```

- `key` is yours to choose (recommending `post-<id>`); the key in the URL path **must be encoded by the client**
  (`encodeURIComponent` / `url.PathEscape`); the server decodes it once to obtain the original key.
- **A key may contain `/`** (hierarchical keys): PUT/GET/DELETE support them through a wildcard route; an empty key → 400.
  The B endpoint (`/docs/{key}/terms`) supports single-segment keys only.
- Writing the same key again = **full overwrite**; the previous version becomes invisible immediately.
- `fields` values may be a string or an array of strings (arrays require the field to have `multi_value != false`).
- Single-doc size limit is 4MB (sum of field values); the request body limit is controlled by `server.max_body_bytes` (default 32MB).
- Returns `{"key":"post-1","result":"created"}` (`"updated"` on overwrite).

### `GET /v1/indices/{name}/docs/{key}` read stored fields

```json
{"code":0,"data":{"key":"post-1","url":"https://...",
                  "fields":{"title":["Go 泛型实战"],"tags":["Go","泛型"]}}}
```

- `fields` values: **a string for single values, an array for multi-values** (the frontend must handle both shapes).
- `?include_fields=title` returns only the specified fields (comma-separated).
- Not found → 404.

### `DELETE /v1/indices/{name}/docs/{key}`

`{"deleted":true}`; **a missing doc also returns 200** with `deleted:false` (idempotent).

### `POST /v1/indices/{name}/docs/bulk` batch

The body is NDJSON (one JSON object per line), `Content-Type: application/x-ndjson` (the server does not enforce it).
`Content-Encoding: gzip` is supported.

```
{"key":"post-1","url":"https://...","fields":{"title":"标题一","content":"正文"}}
{"key":"post-2","fields":{"title":"标题二","content":"正文"}}
{"delete":{"key":"post-1"}}
```

```json
{"code":0,"data":{"received":3,"indexed":2,"updated":0,"deleted":1,"failed":0,
                  "errors":[{"line":2,"key":"","msg":"JSON 解析失败: ..."}],"took_ms":12}}
```

- A failing line does not affect the other lines; it is counted in `failed` and `errors` (at most 100 entries).
- 500–2000 lines per batch is recommended; keep the body under `server.max_body_bytes`.

### `GET /v1/indices/{name}/docs/{key}/terms` positions query (B endpoint)

`?terms=泛,类型&fields=title,content`

```json
{"code":0,"data":{"key":"post-1","matches":[
  {"term":"泛","field":"content","value_index":0,"positions":[12,88]},
  {"term":"类型","field":"title","value_index":0,"positions":[3]}
]}}
```

- `term` must be a term **after analysis** (Chinese is split into single characters/words, e.g. `泛`).
- `positions` are **rune start offsets within the value**; `value_index` says which value of a multi-value field it is.
- Missing `terms` → 400; key not found → 404.

### Auto tags (v1.0.4, enabled by default)

At write time tags are extracted automatically from the body and written into the derived field `auto_tags` (config `auto_tags.enabled`, default true).

- Algorithm: a TF-IDF variant (saturated tf × idf × title weighting); `keyword` fields are skipped; adjacent single CJK characters are merged into bigrams
  (`泛`+`型`→`泛型`); local term frequency ≥ `min_tf` (default 2, relaxed to 1 for a title hit); pure-English terms must appear in ≥2 docs (this blocks code identifiers); CJK terms must not end in a function word. Known limitation: identifiers in code may still be extracted as tags; use `auto_tags.stopwords` or raise `min_tf` to cope.
- **idf comes from the current corpus**, so tags keep shifting as content is written (that is the design intent; do not cache them as fixed values).
- `auto_tags.index` defaults to **false**: tags are stored but not searchable; set it to true to filter with `+auto_tags:词`.

#### `GET /v1/indices/{name}/docs/{key}/tags?size=5` live tags (not persisted)

```json
{"code":0,"data":{"key":"post-1","dynamic":true,"tags":[
  {"term":"倒排","score":2.31,"tf":3,"df":7},
  {"term":"索引","score":1.98,"tf":3,"df":12}]}}
```

- Computed against the **current corpus** on every call; `score` is the ranking basis (not a probability).
- `size` ranges over 0..32 (0 = use the configured default); key not found → 404.

#### `POST /v1/indices/{name}/tags/extract` extract tags from arbitrary text

body: `{"title":"...","content":"...","size":3}` or `{"fields":{"title":[".."],"content":[".."]}}`

```json
{"code":0,"data":{"tags":[{"term":"缓存","score":3.1,"tf":4,"df":9}],"dynamic":true,"size":1}}
```

- Works even before the doc is ingested (suited to "previewing tags before publishing").
- Empty body / no title+content+fields → 400; `size>32` → 400.

#### `POST /v1/indices/{name}/tags/recompute` recompute persisted tags

Equivalent to an online rebuild (read stored original text → re-analyze → extract by the latest df → write a new segment).

```json
{"code":0,"data":{"docs":430,"rebuilt":true,"took_ms":812.4}}
```

- **Do not call it frequently**: it costs as much as `rebuild`; run it off-peak as needed.
- After changing `auto_tags.index` you must call it once (otherwise the old tags never enter the inverted index).

---

## 3.5 Tag aggregation / facet / grouped statistics (v1.0.6)

> Use cases: category pages, tag clouds, a "popular tags" sidebar, and grouped statistics per category.
> **The aggregation is computed server-side**; do not walk documents or scan your own database to aggregate on the business side.

### `GET /v1/indices/{name}/tags/top` whole-index Top-N tags

| Parameter | Required | Default | Notes |
|---|---|---|---|
| `field` | no | `auto_tags` (config `auto_tags.field`) | Aggregation field; must be `keyword` |
| `size` | no | 20 | Number of entries, 1..200 (out of range → 400) |
| `min_count` | no | 1 | Only return tags whose document count ≥ this value |
| `sort` | no | `count` | `count` (document count descending) / `term` (tag lexicographic order) |

```bash
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
# To aggregate business tags instead of auto tags: &field=tags
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

**Ranking metric (fixed; do not recompute it on the client)**:

- `count` = **number of live documents containing that value** (document frequency), not term frequency/occurrences;
  a repeated value inside one document counts once.
- `count` descending by default; equal `count` values are ordered by `term` ascending (results are reproducible).
- `ratio = count / docs`; `docs` = number of live documents participating in the aggregation.
- `total_terms` = candidate total after the `min_count` filter (**not affected by the `size` truncation**).
- `source=index`: fast inverted-index path (exact and fast); `source=scan`: whole-index raw-text scan (O(N)).
  `auto_tags` is `index:false` by default, so the default is `scan`; for large corpora prefer `auto_tags.index: true` or your own `keyword` tag field.
- `partial=true`: truncated by `facets.max_scan_docs`, so the counts are incomplete.
- An empty index returns `docs=0`, `items=[]`; that is not an error.

### `GET /v1/indices/{name}/facets` generic facet / grouped statistics

```bash
# Whole-index facets
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"
# Grouped statistics (top tags per category)
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

| Parameter | Required | Default | Notes |
|---|---|---|---|
| `fields` | yes | — | Comma-separated, at most 8; must be `keyword` fields |
| `size` | no | 10 | Entries per field/per group, 1..200 |
| `min_count` | no | 1 | Minimum document count for a facet value |
| `group_by` | no | — | Grouping field (`keyword` + `stored:true`); omit it for whole-index facets |
| `group_size` | no | 20 | Max number of groups returned, 1..200 |

Whole-index facet response:

```json
{"code":0,"data":{
  "fields":["tags","category"],"docs":430,"size":10,
  "facets":{
    "tags":[{"value":"Go","count":55,"ratio":0.1279}],
    "category":[{"value":"tech","count":210,"ratio":0.4884}]
  },
  "source":"index","partial":false,"cache_hit":false,"took_ms":2.2
}}
```

Grouped statistics response (with `group_by` there is no `facets`, only `groups`):

```json
{"code":0,"data":{
  "fields":["tags"],"docs":430,"size":10,"group_by":"category","group_size":20,
  "total_groups":6,
  "groups":[{"value":"tech","count":210,
             "facets":{"tags":[{"value":"Go","count":42,"ratio":0.2}]}}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":12.4
}}
```

- Groups are sorted by `count` descending, ties by group value ascending; `total_groups` is the number of groups
  (**not affected by the `group_size` truncation**).
- **The denominator of a group's `ratio` is that group's document count** (`groups[].count`), not the whole-index `docs`.
- Multi-value fields: a document counts once per distinct value; if the grouping field is multi-value, the document joins several groups.
- `group_by` needs the raw text to compute co-occurrence, so it **always uses `source=scan`**; the field must be `stored:true`.
- Cache: repeated requests within `facets.cache_seconds` (default 30) reuse the result; any write or rebuild invalidates it immediately.
- Field rules: must be `keyword`; with no `group_by` the field must be `stored:true` or already in the inverted index;
  with `group_by`, every participating field plus the grouping field must be `stored:true`.

Common 400s: field does not exist, not `keyword`, `stored=false`, `size`/`group_size` out of range, invalid `sort`, missing `fields`.

---

## 4. Search

### `GET /v1/indices/{name}/search`

| Parameter | Required | Default | Notes |
|---|---|---|---|
| `q` | yes | — | Query string; syntax in [query-and-ranking.md](query-and-ranking.en.md) |
| `fields` | no | index `default_fields` | Restrict the searched fields (comma-separated) |
| `sort` | no | `score` | `score`/`rel`/`time`/`order`/`freq` |
| `page` | no | 1 | 1-based |
| `size` | no | 10 | Max 100 (larger values are clamped to 100) |
| `highlight` | no | false | Return `<em>` highlight fragments |
| `hl_fields` | no | hit fields | Restrict the highlighted fields |
| `hl_size` | no | 120 | Max fragment length in runes |
| `hl_fragments` | no | 2 | Max fragments per field |
| `hl_gap` | no | 4 | Hits separated by less than this gap merge into one fragment |
| `positions` | no | **false** | Return `matches` (turned on automatically when `highlight=true`) |
| `with_fields` | no | false | Return the stored original text |
| `include_fields` | no | — | With `with_fields`, return only these fields |
| `w_rel` `w_order` `w_time` | no | index settings | Weight overrides (effective only when `w_rel>0`, `w_order!=0`, `w_time!=0`) |
| `k1` `b` | no | 1.2 / 0.75 | BM25 parameter overrides (effective only when >0) |

Response:

```json
{"code":0,"data":{
  "total":37,"page":1,"size":10,"took_ms":1.2,
  "hits":[{
    "key":"post-1","url":"https://blog.example.com/posts/hello",
    "score":18.247,"rel_score":18.247,"order_int":0.8,"timestamp":1765400000,
    "fields":{"title":["Go 泛型实战"],"tags":["Go","泛型"]},
    "highlight":{"content":"……引入<em>泛型</em>……","title":"Go <em>泛型</em>实战"},
    "matches":[{"term":"泛","field":"content","value_index":0,"positions":[12,88]}]
  }]}
```

- Search responses **do not contain** `version` or `terms` (those are internal, used for ranking tie-breaks and position backfill, and are not returned).
- `highlight` is a string for a single-value field, and **an array by value for a multi-value field**; only `<em>` is injected, and original HTML is escaped
  (you will see `\u003cem\u003e` in the JSON).
- Deep pagination: `(page-1)*size + size > 10000` → **400**.
- Empty `q` → 400; `q` longer than 1024 bytes → 400; more than 32 clauses → 400.

---

## 5. Autocomplete

### `GET /v1/indices/{name}/suggest`

| Parameter | Default | Notes |
|---|---|---|
| `q` | — | Prefix (CJK→term prefix, ASCII→full pinyin/initials, `type` can force) |
| `size` | 10 | Max 50 |
| `fields` | all | Only terms that appear in these fields (comma-separated) |
| `type` | auto | `term` / `pinyin` / `auto` |
| `empty` | true | Whether to return something when `q` is empty (popular terms/empty array) |

```json
{"code":0,"data":{
  "items":[{"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
           {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

- `mode`: `term` (prefix) / `pinyin` / `fallback` (degraded dictionary scan).
- `matched_by`: `term` / `full_pinyin` / `initials`.
- `stale_ms`: how long ago the autocomplete index was built; once it exceeds `refresh_interval` it is rebuilt on the next request.
- `truncated`: too many matching nodes were truncated (tune `suggest.max_visit_nodes`).

### `POST /v1/indices/{name}/suggest/reload`

Rebuilds the autocomplete index immediately (bypassing the `refresh_interval` throttle). Use it when newly written terms should be suggestable right away.

---

## 6. Error Code Reference

| code | HTTP | Scenario | Client action |
|---|---|---|---|
| 0 | 200 | Success | — |
| 400 | 400 | Invalid parameter: empty q, oversized q, unknown field, deep pagination over the limit, invalid JSON, invalid analyzer, array passed for a single-value field, non-keyword aggregation field, `size`/`group_size` out of range | Fix the request; do not retry |
| 401 | 401 | Token missing/wrong | Check the auth configuration |
| 404 | 404 | Index/doc/route not found | Check the key and index name |
| 409 | 409 | Index already exists | Reuse it or pick a new name |
| 413 | 413 | Body exceeds `server.max_body_bytes` | Split into batches |
| 429 | 429 | Rate limit triggered | Back off and retry per `Retry-After` |
| 504 | 504 | Query timeout (`server.query_timeout`) | Narrow the query or raise the timeout |

Failure response body:

```json
{"code":400,"msg":"参数不合法: 深分页超出限制：from+size ≤ 10000","request_id":"..."}
```
