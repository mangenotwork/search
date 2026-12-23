# Knowledge-Article Corpus — API Test Cases (Manual Evaluation Edition)

> 🌐 [中文](TESTCASES-it-articles.md) | **English**

This file runs a **full API coverage test** against the `searchd` service after all articles under `D:\知识文章\知识文章` are imported.
Each case gives: purpose, a directly copyable request, the expected result, and the real response already measured in this round (for comparison).

- Corpus: **430 articles** (287 `.md` + 143 `.txt`, from 144 topics × 3 versions)
- Index: `it-articles`, 1 segment, all 430 docs live
- Fields: `title`(w3.0) / `content`(w1.0) / `topic`(keyword,w2.0) / `version`(keyword) / `file_type`(keyword) / `path`(stored only)
- Default search fields: `title,content`
- Service address: `http://127.0.0.1:18888`

> One-shot validation (two methods, both verified on this machine):
> - Go version: `go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles` → **all 99 checks passed**
> - PowerShell version: `powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\examples\it-articles-testcases.ps1` → **all 81 checks passed**

---

## 0. Environment Setup

```powershell
# 1) Start the service
.\searchd.exe -config config-it.yaml

# 2) Import all articles (-recreate deletes the index of the same name first; safe to run repeatedly)
go run ./cmd/importer -dir "D:\知识文章\知识文章" -base http://127.0.0.1:18888 -index it-articles -recreate

# 3) Confirm the import result
curl.exe http://127.0.0.1:18888/v1/indices/it-articles/stats
```

**Windows tip**: in PowerShell `curl` is an alias for `Invoke-WebRequest`; for every command in this doc, write **`curl.exe`**.
For Chinese parameters, prefer `--data-urlencode` (curl encodes automatically):

```powershell
curl.exe -s -G "http://127.0.0.1:18888/v1/indices/it-articles/search" --data-urlencode "q=泛型"
```

> How `examples/it-articles-testcases.ps1` does it: both the path and the query string are encoded with `[uri]::EscapeDataString()`,
> and the request body is written to a temp file and sent with `curl.exe --data-binary @file` (avoiding the 5.1 encoding pitfalls).

---

## 1. Health Check and Operations (6 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 1.1 | Health check | `curl.exe http://127.0.0.1:18888/healthz` | HTTP 200, `status=ok`, includes `version/uptime_ms/indices/disk_writable` | ✅ returns `{"status":"ok","version":"v1.0.6","uptime_ms":...,"indices":["it-articles"],"disk_writable":true}` (**bare response, no code/msg envelope**) |
| 1.2 | Root path | `curl.exe http://127.0.0.1:18888/` | HTTP 200, service name and version | ✅ `data={"service":"searchd","version":"v1.0.6","docs":"/healthz"}` |
| 1.3 | Index list | `curl.exe http://127.0.0.1:18888/v1/indices` | `data.indices` contains `it-articles` | ✅ |
| 1.4 | Index stats | `curl.exe http://127.0.0.1:18888/v1/indices/it-articles/stats` | `stats.docs=430`, `live_docs=430`, `segments=1`; `memory` includes heap metrics | ✅ `{"docs":430,"live_docs":430,"mem_docs":0,"segments":1}` |
| 1.5 | Index detail | `curl.exe http://127.0.0.1:18888/v1/indices/it-articles` | includes `schema.fields` and `schema.default_fields` | ✅ fields `content,file_type,path,title,topic,version`, default `title,content` |
| 1.6 | request_id | any business endpoint | response carries `request_id` | ✅ (`/healthz` is a liveness probe: no envelope and no request_id) |

---

## 2. Index Management (8 cases)

> Use a temporary index `demo` so `it-articles` is not polluted.

| # | Case | Request | Expected |
|---|---|---|---|
| 2.1 | Create (dynamic fields + multi-value + single value) | see the JSON below | HTTP 200, `data.created=true` |
| 2.2 | Duplicate create | run 2.1 again | 409 or 400 (duplicate creation under the same name is not allowed) |
| 2.3 | Invalid JSON | `-d '{"fields":'` | 400 `code=400` |
| 2.4 | Empty field name | `{"fields":{"":{"indexed":true}}}` | 400 |
| 2.5 | Invalid analyzer | `{"fields":{"t":{"analyzer":"nosuch"}}}` | **400** (validated at index creation) |
| 2.6 | Schema read-back | `curl .../indices/demo` | field attributes (weight/analyzer/multi_value/indexed) match those at creation |
| 2.7 | Dynamic field auto-registration | query the schema after writing an undeclared field | the field appears in the schema and its content is searchable |
| 2.8 | Delete index | `curl.exe -X DELETE .../indices/demo` then GET | delete returns 200; the next GET returns 404 |

```powershell
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title","content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false},
    "view":     {"indexed":false,"stored":true}
  }
}'
```

> Note: `multi_value` **defaults to true** (omitting it allows arrays). To forbid arrays you must explicitly write `"multi_value": false`.

---

## 3. Document CRUD (6 cases)

| # | Case | Request | Expected |
|---|---|---|---|
| 3.1 | Write | `PUT .../indices/demo/docs/d1` (with url/order_int/timestamp/multiple fields) | 200 |
| 3.2 | Read | `GET .../docs/d1` | `key=d1`, `url` as-is, `fields.tags` is an array |
| 3.3 | Fetch only some fields | `GET .../docs/d1?include_fields=title` | `fields` contains only `title` |
| 3.4 | Overwrite | write a new title under the same key | the new term is searchable, the old term is not |
| 3.5 | Delete | `DELETE .../docs/d3` | 200; the next GET returns 404; search no longer hits |
| 3.6 | Visible immediately after write | search right after writing | hit immediately (visible in the memtable, no need to wait for a segment flush) |

```powershell
# 3.1 write
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/d1 -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/doc/1",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "泛型的类型参数与约束是 Go 1.18 引入的核心能力",
    "author": "mangenotwork",
    "tags": ["Go", "泛型"]
  }
}'

# 3.2 read
curl.exe -s http://127.0.0.1:18888/v1/indices/demo/docs/d1

# 3.3 fetch title only
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/docs/d1?include_fields=title"

# 3.5 delete (a nonexistent key is an idempotent delete: 200 + deleted=false)
curl.exe -s -X DELETE http://127.0.0.1:18888/v1/indices/demo/docs/d3
```

Measured 3.5 for a nonexistent key: `{"code":0,"data":{"deleted":false,"key":"no-such-doc"}}` (**idempotent, no 404**).

---

## 4. Bulk Write (3 cases)

| # | Case | Request | Expected |
|---|---|---|---|
| 4.1 | NDJSON bulk + delete line | 3 lines (2 writes + 1 delete) | `received=3`; the deleted key is not queryable |
| 4.2 | gzip bulk | `-H 'Content-Encoding: gzip' --data-binary @x.ndjson.gz` | `received=1` |
| 4.3 | With an invalid line | the middle line is not JSON | `received=3`, `failed=1`; valid lines are still written |

```powershell
# 4.1 NDJSON (one doc per line; a delete line deletes a doc)
$lines = @(
  '{"key":"b1","fields":{"title":"批量一","content":"Kafka 消息队列"}}'
  '{"key":"b2","fields":{"title":"批量二","content":"RabbitMQ 消息队列"}}'
  '{"delete":{"key":"b1"}}'
) -join "`n"
[IO.File]::WriteAllText("$env:TEMP\b.ndjson", $lines, (New-Object Text.UTF8Encoding($false)))
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/docs/bulk `
  -H "Content-Type: application/x-ndjson" --data-binary "@$env:TEMP\b.ndjson"

# 4.2 gzip (compress with .NET in PowerShell to avoid depending on the gzip command)
$raw = [IO.File]::ReadAllBytes("$env:TEMP\b.ndjson")
$fs = [IO.File]::Create("$env:TEMP\b.ndjson.gz")
$gz = New-Object IO.Compression.GZipStream($fs, [IO.Compression.CompressionMode]::Compress)
$gz.Write($raw, 0, $raw.Length); $gz.Dispose(); $fs.Dispose()
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/docs/bulk `
  -H "Content-Encoding: gzip" --data-binary "@$env:TEMP\b.ndjson.gz"
```

---

## 5. Search Syntax (9 cases, run against the real corpus `it-articles`)

| # | Syntax | Request | Expected | Measured |
|---|---|---|---|---|
| 5.1 | Single word | `?q=泛型` | hits > 0 | ✅ `total=56` (`泛型` is split by gse into `泛`/`型` and still hits) |
| 5.2 | Multi-word OR | `?q=泛型 约束` | total ≥ the single-word total | ✅ |
| 5.3 | Must include | `?q=+泛型` | total ≤ the total of `泛型` | ✅ |
| 5.4 | Exclude | `?q=泛型 -约束` | total drops and the excluded word is absent | ✅ |
| 5.5 | Field-qualified | `?q=topic:Go泛型编程实战` | exactly 3 versions hit | ✅ `total=3`, all three keys belong to that topic |
| 5.6 | Nonexistent field | `?q=not_a_field:泛` | **400** (not 500) | ✅ `{"code":400,"msg":"参数不合法: 未知字段: not_a_field"}` |
| 5.7 | Restrict search fields | `?q=泛型&fields=title` | total ≤ `fields=title,content` | ✅ |
| 5.8 | Phrase | `?q="类型参数"` | returns 200; total ≤ term OR (v1 approximates with AND, no adjacency check) | ✅ |
| 5.9 | Mixed | `?q=+泛型 -测试 topic:Go泛型编程实战` | 200, results satisfy all three conditions at once | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/search" --data-urlencode "q=泛型"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型 约束"
curl.exe -s -G "$B/search" --data-urlencode "q=+泛型"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型 -约束"
curl.exe -s -G "$B/search" --data-urlencode "q=topic:Go泛型编程实战"
curl.exe -s -G "$B/search" --data-urlencode "q=not_a_field:泛"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型" --data-urlencode "fields=title"
curl.exe -s -G "$B/search" --data-urlencode 'q="类型参数"'
curl.exe -s -G "$B/search" --data-urlencode "q=+泛型 -测试 topic:Go泛型编程实战"
```

> **Tokenization note (important)**: in Chinese tokenization `泛型` is split into the two terms `泛` + `型`. Therefore
> "autocomplete prefix `泛型`" does not hit (the dictionary has no term starting with "泛型"),
> but "searching `泛型`" does hit (OR of the two tokens). This is normal analyzer behavior, not a defect.

---

## 6. Search Parameters (16 cases)

| # | Parameter | Request | Expected |
|---|---|---|---|
| 6.1 | Paging | `?q=Go&size=5&page=1/2/3` | keys do not repeat across the three pages, `total` stays constant |
| 6.2 | Out-of-range page (within the limit) | `?q=Go&page=50&size=10` | 200, `hits=[]`, `total` unchanged |
| 6.3 | Deep paging limit | `?q=Go&page=2000&size=100` | **400** (`from+size > 10000`) |
| 6.4 | size cap clamping | `?q=Go&size=1000` | returned rows ≤ 100 (clamped to 100 internally) |
| 6.5 | Sort score | `?sort=score` | `score` strictly descending (default) |
| 6.6 | Sort time | `?sort=time` | `timestamp` descending |
| 6.7 | Sort rel | `?sort=rel` | `rel_score` descending (without the business score) |
| 6.8 | Sort freq | `?sort=freq` | 200 (by term frequency) |
| 6.9 | Sort order | `?sort=order` | 200 (by order_int) |
| 6.10 | Return original text | `?with_fields=true` | hits carry `fields` |
| 6.11 | Positions toggle | `?positions=true` | hits carry `matches[]` (term/field/value_index/positions) |
| 6.12 | Positions off by default | no `positions` argument | hits **do not** carry `matches` |
| 6.13 | Highlight | `?highlight=true` | hits carry `highlight` containing `<em>`; the original HTML is already escaped |
| 6.14 | Highlight field/fragments | `?highlight=true&hl_fields=content&hl_size=40&hl_gap=1&hl_fragments=1` | fragments ≤ ~40 rune |
| 6.15 | Business score override | `?w_order=5` | docs with a high `order_int` rank higher (example below) |
| 6.16 | BM25 override | `?k1=2.0&b=0.5` | 200, ordering may change but the results stay valid |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/search?q=Go&size=5&page=1"
curl.exe -s "$B/search?q=Go&page=50&size=10"
curl.exe -s "$B/search?q=Go&page=2000&size=100"     # deep paging → 400
curl.exe -s "$B/search?q=Go&size=1000"
curl.exe -s "$B/search?q=泛型&sort=score"
curl.exe -s "$B/search?q=Go&sort=time"
curl.exe -s "$B/search?q=泛型&with_fields=true"
curl.exe -s "$B/search?q=泛型&positions=true"
curl.exe -s "$B/search?q=泛型&highlight=true"
curl.exe -s "$B/search?q=泛型&highlight=true&hl_fields=content&hl_size=40&hl_gap=1&hl_fragments=1"
curl.exe -s "$B/search?q=泛型&k1=2.0&b=0.5"
```

**6.15 Business score measured** (controlled comparison on `demo`):

```powershell
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/w-low  -H 'Content-Type: application/json' \
  -d '{"order_int":0.1,"fields":{"title":"权重测试文档","content":"同样正文"}}'
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/w-high -H 'Content-Type: application/json' \
  -d '{"order_int":0.9,"fields":{"title":"权重测试文档","content":"同样正文"}}'
# default (order_weight=0): follows relevance/version order, so the higher order is not necessarily first
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/search?q=%E6%9D%83%E9%87%8D&size=2"
# turn on the business score: w-high must come first
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/search?q=%E6%9D%83%E9%87%8D&size=2&w_order=5"
```

---

## 7. Relevance Ranking (real corpus, 4 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 7.1 | Score descending | `?q=泛型&size=10` | `score` strictly descending | ✅ |
| 7.2 | Title weight | two controlled docs on `demo` | the title hit (weight=3) ranks first | ✅ the first hit is `tw-title` |
| 7.3 | Three-version ranking | `?q=topic:Go泛型编程实战` | 3 hits, full version score ≥ abridged version | ✅ |
| 7.4 | Zero hits | `?q=qqzzzzkk` | `total=0`, `hits=[]`, HTTP 200 | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/search?q=泛型&size=10"
curl.exe -s "$B/search?q=topic:Go泛型编程实战&with_fields=true"
curl.exe -s "$B/search?q=qqzzzzkk"
```

---

## 8. Positions Query B Endpoint (5 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 8.1 | Single-word positions | `/docs/001-Go泛型编程实战v2.md/terms?terms=泛` | `matches[]` contains `term/field/value_index/positions` | ✅ `[{"term":"泛","field":"content","value_index":0,"positions":[...]}]` |
| 8.2 | Multiple words | `?terms=泛,类型` | the positions of each word | ✅ |
| 8.3 | Field-qualified | `?terms=泛&fields=title` | only matches in `title` are returned | ✅ `positions:[3]` (`泛` is the 3rd rune in "Go 泛型编程实战") |
| 8.4 | Document does not exist | `/docs/不存在的文档.md/terms?terms=泛` | **404** | ✅ |
| 8.5 | Missing terms parameter | `/docs/.../terms` | **400** | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛"
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛,类型"
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛" --data-urlencode "fields=title"
curl.exe -s -G "$B/docs/不存在的文档.md/terms" --data-urlencode "terms=泛"
curl.exe -s "$B/docs/001-Go泛型编程实战v2.md/terms"
```

> `positions` are **rune start offsets within the value** (not token indices). Multi-value fields use `value_index` to distinguish which value.

---

## 9. Autocomplete (11 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 9.1 | Term prefix | `?q=泛` | candidates in descending `df`, all starting with "泛" | ✅ `泛(df37) / 泛化(12) / 泛洪(1) / 泛滥(1) / 泛黄(1)` |
| 9.2 | Candidate full word as prefix | `?q=泛化` | hits `泛化` itself | ✅ |
| 9.3 | Full pinyin | `?q=faxian` → `发现` | `mode=pinyin`, `matched_by=full_pinyin` | ✅ `发现(df112)`, `发现错误(df1)` |
| 9.4 | Initials | `?q=fx` | hits "发现" and others | ✅ `发现/分享/方向/分析/风险…` |
| 9.5 | Force term mode | `?q=fan&type=term` | `mode=term` | ✅ |
| 9.6 | Force pinyin mode | `?q=faxian&type=pinyin` | `mode=pinyin`, `pinyin_available=true` | ✅ |
| 9.7 | Candidate field info | any candidate | carries `df` and `fields[]` | ✅ `{"df":37,"fields":["content","title"],"matched_by":"term","text":"泛"}` |
| 9.8 | Field filter | `?q=泛&fields=title` | every candidate must appear in `title` | ✅ |
| 9.9 | size limit | `?size=100` | returns ≤ 50 items | ✅ |
| 9.10 | Empty prefix | `?q=&empty=true` | 200, with `items` (may be empty or hold popular terms) | ✅ |
| 9.11 | No-result prefix | `?q=qqzzzz` | 200, `items=[]` (not an error) | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "size=5"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛化"
curl.exe -s -G "$B/suggest" --data-urlencode "q=faxian"
curl.exe -s -G "$B/suggest" --data-urlencode "q=fx"
curl.exe -s -G "$B/suggest" --data-urlencode "q=fan" --data-urlencode "type=term"
curl.exe -s -G "$B/suggest" --data-urlencode "q=faxian" --data-urlencode "type=pinyin"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "fields=title"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "size=100"
curl.exe -s "$B/suggest?q=&empty=true"
curl.exe -s -G "$B/suggest" --data-urlencode "q=qqzzzz"
```

**9.12 Manual autocomplete refresh** (new terms are visible immediately after a write):

```powershell
# write a single-token English word (Chinese would be split into several terms, so prefix matching cannot hit the whole word)
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/reload-1 -H 'Content-Type: application/json' \
  -d '{"fields":{"title":"zreloadtest999","content":"用于验证联想刷新"}}'
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/suggest/reload
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/suggest?q=zreloadtest&size=5"
```

Expected: after reload, `zreloadtest999` appears among the candidates. ✅
(Without calling reload, it becomes visible automatically after the default `refresh_interval=2s`.)

---

## 10. Multi-Value Fields (5 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 10.1 | Every value indexed | write `tags:["Go语言","泛型编程","并发模型"]`, then search with `tags:Go语言` / `tags:泛型` / `tags:并发` respectively | all three searches hit the same doc | ✅ |
| 10.2 | Highlight returns an array per value | `?q=泛型编程&fields=tags&highlight=true&hl_fields=tags` | `highlight.tags` is an **array** whose elements contain `<em>` | ✅ `{"tags":["<em>泛型编程</em>", ...]}` |
| 10.3 | value_index distinguishes values | `/docs/mv1/terms?terms=泛&fields=tags` | `value_index=1` (the 2nd value) | ✅ |
| 10.4 | Different values hit separately | `/docs/mv2/terms?terms=并发,模型&fields=tags` | the two words have different `value_index` | ✅ |
| 10.5 | Single-value field rejects arrays | write `["a","b"]` to `subtitle` with `multi_value:false` | **400** | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/demo
curl.exe -s -X PUT "$B/docs/mv1" -H 'Content-Type: application/json' \
  -d '{"fields":{"title":"多值字段验证","tags":["Go语言","泛型编程","并发模型"]}}'
curl.exe -s -G "$B/search" --data-urlencode "q=tags:Go语言"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型编程" --data-urlencode "fields=tags" \
     --data-urlencode "highlight=true" --data-urlencode "hl_fields=tags"
curl.exe -s -G "$B/docs/mv1/terms" --data-urlencode "terms=泛" --data-urlencode "fields=tags"
curl.exe -s -X PUT "$B/docs/sv1" -H 'Content-Type: application/json' -d '{"fields":{"subtitle":["a","b"]}}'
```

> `position_gap` (the ordinal gap between multiple values) is an **internal** mechanism; the `positions` returned by the API are rune offsets,
> so it cannot be observed through the API. It is covered by the unit tests `TestPositionsJumpValue` / `TestPositionsValueSwitch`.

---

## 11. Errors and Boundaries (8 cases)

| # | Case | Request | Expected | Measured response |
|---|---|---|---|---|
| 11.1 | Index does not exist | `GET /v1/indices/nope/stats` | 404 | `{"code":404,"msg":"索引不存在"}` |
| 11.2 | Document does not exist | `GET /v1/indices/demo/docs/no-such` | 404 | `{"code":404,"msg":"文档不存在"}` |
| 11.3 | Delete a nonexistent document | `DELETE .../docs/no-such` | 200 with `deleted=false` (idempotent) | ✅ |
| 11.4 | Unknown route | `GET /v1/nope` | 404 | `{"code":404,"msg":"接口不存在: /v1/nope"}` |
| 11.5 | Wrong method | `POST .../search` | 405 | ✅ |
| 11.6 | Invalid write body | `PUT .../docs/x` + invalid JSON | 400 | ✅ |
| 11.7 | Invalid analyzer | `analyzer:"nosuch"` at index creation | 400 | ✅ (fixed this round: previously it created successfully with 200) |
| 11.8 | Empty query | `GET .../search` without q | 400 | ✅ |

```powershell
curl.exe -s http://127.0.0.1:18888/v1/indices/nope/stats
curl.exe -s http://127.0.0.1:18888/v1/indices/demo/docs/no-such
curl.exe -s -X DELETE http://127.0.0.1:18888/v1/indices/demo/docs/no-such
curl.exe -s http://127.0.0.1:18888/v1/nope
curl.exe -s -X POST "http://127.0.0.1:18888/v1/indices/it-articles/search?q=x"
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/bad1 -H 'Content-Type: application/json' -d '{"fields":'
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/bad-analyzer -H 'Content-Type: application/json' \
  -d '{"fields":{"t":{"indexed":true,"stored":true,"analyzer":"nosuch"}}}'
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search"
```

---

## 11.9 Tag aggregation (v1.0.6, 3 cases)

| # | Case | Command | Expected |
|---|---|---|---|
| 11.9.1 | Top-N tags (topic) | `.../tags/top?field=topic&size=20` | 200; `order_by=count`; `docs=430`, `total_terms=144`, `source=index`; the first 3 topics all have `count=3` (measured on the current corpus) |
| 11.9.2 | Multi-field facet | `.../facets?fields=topic,file_type&size=10` | 200; `docs=430`; `file_type` is md=287 / txt=143 (measured on the current corpus); the `topic` array is sorted by count desc |
| 11.9.3 | Grouped statistics | `.../facets?fields=topic&group_by=file_type&group_size=18` | 200; `group_by=file_type`; `total_groups=2`; the md group has `count=287` and the txt group `count=143`; `source=scan` |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/tags/top?field=topic&size=20"
curl.exe -s "$B/facets?fields=topic,file_type&size=10"
curl.exe -s "$B/facets?fields=topic&group_by=file_type&group_size=18"
```

> This corpus has no `auto_tags` field; calling `/tags/top` with its default `auto_tags` returns 400
> (`aggregation field does not exist`), so pass `field=topic` explicitly. The scan path
> (keyword field with `indexed:false`) is covered by the `tags_raw` case in `examples/it-articles-testcases.ps1`.

---

## 12. Consistency (3 cases)

| # | Case | Request | Expected | Measured |
|---|---|---|---|---|
| 12.1 | Identical before and after rebuild | the same query before and after `POST .../rebuild` | total, key order, and scores (within 1e-9) are exactly identical | ✅ `q=泛型` gives `total=37` both before and after; the first hit is `001-Go泛型编程实战.md` |
| 12.2 | Segment written after rebuild | `GET stats` after the rebuild | `mem_docs=0`, `segments=1` | ✅ |
| 12.3 | Deletes take effect immediately | write → delete → search | gone from the results after deletion, `total` drops | ✅ |

```powershell
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search?q=%E6%B3%9B&size=10"
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/it-articles/rebuild
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search?q=%E6%B3%9B&size=10"
curl.exe -s http://127.0.0.1:18888/v1/indices/it-articles/stats
```

---

## 13. Auth and Rate Limiting (requires a separate instance with a token)

The instance currently running **has not enabled** auth or rate limiting (no `token` / `rate_limit_qps` configured in `config-it.yaml`).
To verify these two, start another instance with the config below (change the port or stop the current instance):

```yaml
server:
  addr: "127.0.0.1:18889"
  token: "test-token-123"      # you can also use tokens: ["a","b"]
  rate_limit_qps: 5
  rate_burst: 5
```

| # | Case | Request | Expected |
|---|---|---|---|
| 13.1 | No token | `curl .../v1/indices` | 401 `code=401` |
| 13.2 | Bearer | `-H 'Authorization: Bearer test-token-123'` | 200 |
| 13.3 | X-API-Token | `-H 'X-API-Token: test-token-123'` | 200 |
| 13.4 | Wrong token | `-H 'Authorization: Bearer wrong'` | 401 |
| 13.5 | healthz exempt from auth | `curl .../healthz` | 200 |
| 13.6 | Rate limiting | 12 requests in a row | the first 5 return 200, the rest 429 with `Retry-After` |

```powershell
$H = "Authorization: Bearer test-token-123"
curl.exe -s -o NUL -w "%{http_code}`n" http://127.0.0.1:18889/v1/indices                       # 401
curl.exe -s -H $H           http://127.0.0.1:18889/v1/indices                                    # 200
curl.exe -s -H "X-API-Token: test-token-123" http://127.0.0.1:18889/v1/indices                   # 200
curl.exe -s -H "Authorization: Bearer wrong" http://127.0.0.1:18889/v1/indices                   # 401
curl.exe -s http://127.0.0.1:18889/healthz                                                       # 200
1..12 | ForEach-Object { curl.exe -s -o NUL -w "%{http_code} " -H $H http://127.0.0.1:18889/v1/indices }
Write-Output ""
# expected: 200 200 200 200 200 429 429 429 429 429 429 429
```

---

## 14. CLI and Backup/Restore (4 cases)

| # | Case | Command | Expected |
|---|---|---|---|
| 14.1 | Version | `searchd.exe -version` | prints version/commit/build time |
| 14.2 | Segment verification | `searchd.exe verify -dir data-it-articles/indices/it-articles/segments/seg_000001` | `ok: segment verified` |
| 14.3 | Snapshot | `searchd.exe snapshot -config config-it.yaml -index it-articles -out ./snap-it` | a complete directory is produced (stop the service or stop writes first) |
| 14.4 | Restore | `searchd.exe restore -snapshot ./snap-it -data ./restore-data -index it-articles` | a manifest is produced in the target directory and it can be reopened |

```powershell
.\searchd.exe -version
.\searchd.exe verify -dir data-it-articles\indices\it-articles\segments\seg_000001
```

---

## Coverage Matrix

| Capability | Case IDs |
|---|---|
| Health/operations/observability | 1.1–1.6 |
| Index lifecycle (create/read/delete/rebuild/dynamic fields) | 2.1–2.8, 12.1–12.2 |
| Document CRUD (incl. include_fields, idempotent delete) | 3.1–3.6 |
| Bulk write (NDJSON / gzip / bad lines) | 4.1–4.3 |
| Query syntax (single word/OR/+/−/field/phrase/mixed/overlong/empty) | 5.1–5.9 |
| Query parameters (paging/deep paging/5 sort modes/original text/positions/4 highlight params/weights/BM25) | 6.1–6.16 |
| Relevance ranking and title weight | 7.1–7.4 |
| Positions query B endpoint (single word/multiple words/field/errors) | 8.1–8.5 |
| Autocomplete (term/full pinyin/initials/type/field/limit/empty/no result/refresh) | 9.1–9.12 |
| Multi-value fields (indexing/highlight array/value_index/single-value validation) | 10.1–10.5 |
| Tag aggregation (Top-N/facet/grouped) | 11.9.1–11.9.3 |
| Error codes (400/404/405/401/429) | 11.1–11.8, 13.1–13.6 |
| Consistency (rebuild/delete) | 12.1–12.3 |
| Auth and rate limiting | 13.1–13.6 |
| CLI and backup | 14.1–14.4 |

---

## Known Behaviors (judge by these expectations when evaluating)

1. **`/healthz` is a bare response**: `{"status":"ok",...}`, without the `code/msg/data` envelope and without `request_id` (it is a liveness probe).
2. **Deletes are idempotent**: deleting a nonexistent key returns `200 + deleted:false`, not 404.
3. **Deep paging**: `from+size > 10000` is an immediate **400**; `size > 100` is automatically clamped to 100.
4. **`multi_value` defaults to true**: a field without this attribute accepts arrays; to forbid them you must explicitly set `false`.
5. **Phrase queries are an AND approximation**: `"类型参数"` is treated as "all must appear in the same clause", with **no adjacency check** (P2, to be implemented).
6. **`positions` are rune offsets**, not token indices; multi-value fields use `value_index` to distinguish values.
7. **Chinese tokenization depends on the dictionary**: recognized words stay whole (`技术`/`编程`), unrecognized words degrade to single characters (`泛型` → `泛`+`型`), and compound phrases are split (`电力负荷预测` → `电力`/`负荷`/`预测`). So autocomplete prefixes must use real terms (e.g. `泛`/`泛化`),
   while searching `泛型` still hits.
8. **Autocomplete refresh**: 2s automatic refresh by default (`suggest.refresh_interval`); `POST /suggest/reload` takes effect immediately.
9. **In `schema.fields` of `/v1/indices/{name}`, the `path` field is `indexed:false`** (it stores the original text only and takes no part in retrieval).
10. **Tag aggregation metric (v1.0.6)**: `count` = number of live documents containing that value (not term frequency), ties sorted by value asc;
    aggregation fields must be `keyword`; `auto_tags` is not in the inverted index by default, hence `source=scan`.
    This corpus has no `auto_tags` field.
