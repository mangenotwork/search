# searchd Integration Development Guide

> 🌐 [中文](INTEGRATION-GUIDE.md) | **English**

> For **developers**. After reading this guide you can complete it all on your own: create an index → ingest data → implement search/highlight/autocomplete → go live and operate.
> Doc version: **v1.0.6**. All service address examples use `http://127.0.0.1:18888`.
>
> For the AI-facing version see [skill/searchd/SKILL.md](../skill/searchd/SKILL.en.md);
> for two real-world case studies (prompts, validation data, screenshots) see [CASES-ai-integration.md](CASES-ai-integration.en.md);
> for the full API test cases see [TESTCASES-it-articles.md](TESTCASES-it-articles.en.md).

---

## Contents

0. What This Is
1. Five-Minute Quick Start
2. Core Concepts
3. Designing Your Index
4. Writing Data
5. Implementing Search
6. Implementing Autocomplete
7. Backend Wrapper
8. Frontend Integration
9. Data Sync and Operations
10. Performance and Capacity
11. Error Codes and Troubleshooting
12. Go-Live Checklist
13. Appendix: API Quick Reference

---

## 0. What This Is

### 0.1 In One Sentence

**searchd is a single-machine, single-binary, zero-external-dependency Chinese full-text search service.**
You hand it a "doc", it hands back "the keys that hit, the relevance scores, the highlight fragments and the hit positions"; it also comes with term/pinyin autocomplete.

It is **not a library**, and there is no SDK: your project calls it over HTTP. So integration is cheap, but don't expect to `import` it.

### 0.2 What It Is (What It Can Do)

| Capability | Description |
|---|---|
| Full-text search | Three modes: Chinese tokenization (dictionary + single-character fallback), English tokenization, exact match (`keyword`) |
| Multi-field + dynamic fields | Fields are yours to define (`title`/`content`/`tags`…), can be registered dynamically; multi-value fields supported |
| Relevance ranking | Field-weighted BM25 + optional business score (pin/recommend) and time decay |
| Server-side highlight | Returns `<em>`-wrapped fragments directly; multi-value fields return an array per value |
| Hit positions | Returns the offsets of hit terms in the doc (usable for post-filtering or custom rendering) |
| Autocomplete | Term prefix + full pinyin + initials, returns popularity and the hit fields |
| Write takes effect immediately | Searchable right after the write (goes into the in-memory table first, no waiting for flush to disk) |
| Bulk import | NDJSON bulk, gzip supported, a failed line doesn't hold back the others |
| Online operations | Online index rebuild, snapshot backup/restore, Web admin console (resources/disk/search debug/theme switch) |
| Lightweight deployment | Single binary or Docker (one command with compose), no JVM, no cluster, no external storage |
| Security | Static token auth, rate limiting per client IP, constant-time comparison |

**Applicable scale**: single machine, **≤1 million docs** (measured at 1M: writes ~2950 docs/s, P99 for one common term ~18.6ms,
index size ~1.09× the raw text, resident memory ~265MB).

### 0.3 What It Is Not (Draw the Boundaries First to Avoid Detours)

| It is **not** | Which means |
|---|---|
| **Not a database** | Only stores what search needs (inverted index + stored fields); business data still lives in your DB, `key` is the only external identifier |
| **Not Elasticsearch** | No universal DSL / numeric facets / vector search; the query syntax is only `q=term +must -exclude field:term "phrase"`. v1.0.6 adds only **tag aggregation for keyword fields** (§4.7) |
| **Not distributed** | Single machine, single instance, no replicas and no shards; one data directory can only back one process |
| **Not a real-time data warehouse** | No JOIN, no SQL-style arbitrary aggregation, no complex analytics; v1.0.6 tag aggregation (Top-N tags / facet / grouped statistics) is the only aggregation capability — do any further reporting in your business DB |
| **No deep paging** | At most to the 10000th hit (`page*size ≤ 10000`); anything deeper needs a cursor approach |
| **Phrases are not exactly adjacent** | `"类型参数"` means "both terms must appear", an approximation; adjacency is not verified |
| **No result cache/cursor** | No `search_after`, no query result cache |
| **No content processing** | No crawling, no HTML cleaning, no summaries; convert to plain text yourself before writing |

### 0.4 When to Use It / When Not To

| Scenario | Recommendation |
|---|---|
| Site search for a blog/content site/docs site/back office | ✅ A good fit: small data volume, Chinese tokenization needed, highlight and autocomplete needed |
| Autocomplete that behaves like "type and see suggestions" | ✅ Term + pinyin built in |
| Single machine, want the service up with one command | ✅ Single binary |
| Need multiple replicas, high availability, horizontal scaling | ❌ Switch to Elasticsearch/OpenSearch or build your own sharding |
| Need aggregate reports, complex filtering, vector search | ❌ Out of scope (except tag/category Top-N and grouped statistics, see §4.7) |
| Data volume >1 million and still growing | ⚠️ Evaluate index splitting or switching solutions |
| Need to "page to the 100,000th result" | ❌ Deep paging unsupported |

---

## 1. Five-Minute Quick Start

### 1.1 Start the Service

**Easiest: use the one-shot install script** (generates config + self-checks after start, supports go/binary/docker/compose modes):

```powershell
# Windows: go mode (requires Go 1.22+)
powershell -ExecutionPolicy Bypass -File <repo>\skill\searchd\scripts\install.ps1 -Port 18888
```

```bash
# Linux / macOS
<repo>/skill/searchd/scripts/install.sh --port 18888
```

Starting manually works too:

```bash
# single binary, no external dependencies
./searchd -config config.yaml

# or Docker (data directory fixed at /opt/searchd/data)
docker build -t searchd . && docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data --name searchd searchd

# or compose
docker compose up -d
```

> Deployment details (comparison of the four modes, script arguments, container path constraints, failure troubleshooting) see
> [../skill/searchd/recipes/install-and-deploy.md](../skill/searchd/recipes/install-and-deploy.en.md).

Confirm it's alive:

```bash
curl http://127.0.0.1:18888/healthz
# {"status":"ok","version":"v1.0.6","uptime_ms":1234,"indices":[],"disk_writable":true}
```

> `/healthz` is a **bare response**, with no `code/msg/data` envelope. Every other endpoint uses the unified envelope, so don't parse them with the same code path.

### 1.2 Create an Index

```bash
curl -X PUT http://127.0.0.1:18888/v1/indices/blog \
  -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "cover":   {"indexed":false,"stored":true}
  }
}'
# {"code":0,"msg":"ok","data":{"name":"blog","created":true}}
```

### 1.3 Write Two Docs

```bash
curl -X PUT http://127.0.0.1:18888/v1/indices/blog/docs/post-1 \
  -H 'Content-Type: application/json' -d '{
  "url": "https://blog.example.com/posts/go-generics",
  "order_int": 0.9,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "泛型的类型参数与约束是 Go 1.18 引入的核心能力。",
    "tags": ["Go", "泛型"],
    "category": "技术"
  }
}'
# {"code":0,"data":{"key":"post-1","result":"created"}}

curl -X PUT http://127.0.0.1:18888/v1/indices/blog/docs/post-2 \
  -H 'Content-Type: application/json' -d '{
  "url": "https://blog.example.com/posts/redis-client",
  "timestamp": 1765500000,
  "fields": {
    "title": "Redis 客户端封装",
    "content": "连接池、超时与命令封装实践。",
    "tags": ["Redis"],
    "category": "技术"
  }
}'
```

### 1.4 Search

```bash
curl -s -G "http://127.0.0.1:18888/v1/indices/blog/search" \
  --data-urlencode "q=泛型" \
  --data-urlencode "highlight=true" \
  --data-urlencode "with_fields=true"
```

Response (simplified):

```json
{"code":0,"msg":"ok","request_id":"...","data":{
  "total":1,"page":1,"size":10,"took_ms":0.4,
  "hits":[{
    "key":"post-1","url":"https://blog.example.com/posts/go-generics",
    "score":9.31,"rel_score":9.31,"order_int":0.9,"timestamp":1765400000,
    "fields":{"title":["Go 泛型编程实战"],"tags":["Go","泛型"],"category":["技术"]},
    "highlight":{"title":"Go <em>泛型</em>编程实战",
                 "content":"<em>泛型</em>的类型参数与约束是 Go 1.18 引入的核心能力。"}
  }]}
}
```

The whole path works end to end at this point. What's left is turning these four steps into a product.

---

## 2. Core Concepts

| Concept | One-line explanation | What you need to care about |
|---|---|---|
| **Index** | An independent search library, distinguished by name (`blog`, `docs`) | One index per business domain, don't mix |
| **Document** | A record that gets searched | One doc = one `key` |
| **key** | The doc's unique identifier, **provided by you** | Use a business primary key (`post-123`), not a title that changes |
| **Field** | A searchable/displayable attribute of the doc | Field names are yours to choose, but they must be declared in the schema |
| **schema** | The field list + the attributes of each field | Fixed once at index creation, expensive to change (see §3.4) |
| **analyzer** | How a field is tokenized | `zh` for Chinese body text, `keyword` for exact-match fields |
| **rel_score** | Text relevance computed by BM25 | Decides "who is more relevant" |
| **order_int** | The sort weight you supply (pin/recommend) | By default it doesn't take part in sorting, it must be enabled explicitly (see §5.7) |
| **positions** | Offsets of hit terms in the doc | Used for highlight and for "where this term appears" |
| **Segment** | Internal storage unit, transparent to you | Only matters when you look at `segments` in `/stats` |

> Capability boundaries and applicable scenarios see §0.2 / §0.3.

---

## 3. Designing Your Index

### 3.1 How to Choose Field Attributes

| Attribute | Default | When to change it |
|---|---|---|
| `indexed` | true | For display-only fields (cover image, raw HTML) set `false`; keeping them out of the inverted index saves space |
| `stored` | true | Set `false` if you only need search and not the original text; **but `rebuild` requires indexed fields to be stored** |
| `positions` | true | Set `false` to save space when you don't need highlight/positions (highlight uses positions internally) |
| `multi_value` | **true** | To **forbid arrays** you must set `false` explicitly (otherwise an array sent by the business still gets stored) |
| `html` | false | When `true`, the field value is cleaned from HTML to plain text before the write (see §3.3) |
| `weight` | 1.0 | Title 2–3, body 1, tags 1–1.5. **It's a relative value**, don't use 10/100 |
| `analyzer` | `zh` | See the table below |

| analyzer | Behavior | Suitable fields |
|---|---|---|
| `zh` | Chinese tokenization (splits terms) | `title`, `content`, `summary` |
| `en` | Splits on whitespace/punctuation, lowercases | English-only body text, code comments |
| `keyword` | Treats the whole string as one term, exact match | `category`, `status`, `slug`, `author` |

> The value of `keyword`: `q=category:技术` hits exactly; while `q=category:技` does not hit (the whole string doesn't match).

**Case and whitespace differences (easy pitfalls)**:

| analyzer | Case | Whitespace |
|---|---|---|
| `zh` / `en` | **Folded** (lowercased): `title:Go` and `title:go` give the same result | Split as a separator |
| `keyword` | **Not folded**: `Tech`, `tech`, `TECH` are three different values | **Not trimmed**: writing `" 技术"` and `"技术"` yields two different values |

So for enum fields make sure the "value written" and the "value queried" are byte-for-byte identical. It's advisable to normalize `trim` + case before indexing
(for example, always store lowercase), otherwise you get "I clearly wrote it, but I can't find it".

### 3.2 Three Typical Schemas

**Blog/content site** (see the full JSON in §1.2)

- `default_fields` contains only `title` and `content` (the body-type fields).
- `category`/`author`/`slug` use `keyword`, and must **not** be put in `default_fields` (otherwise they pollute relevance).
- `cover` is stored only, not searchable.

**Docs site/knowledge base**

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":2.5,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "heading":  {"indexed":true,"stored":true,"weight":2.0,"analyzer":"zh"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "version":  {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "path":     {"indexed":true,"stored":true,"weight":0.3,"analyzer":"keyword"}
  }
}
```

**Back office/product table**

```json
{
  "dynamic": false,
  "default_fields": ["name", "description"],
  "fields": {
    "name":        {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "description": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "sku":         {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "brand":       {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "status":      {"indexed":true,"stored":true,"weight":0.3,"analyzer":"keyword"}
  }
}
```

> `"dynamic": false` makes a "misspelled field name" fail with 400 directly, which suits scenarios where the fields are settled.

### 3.3 Body Preprocessing (Very Important)

1. **HTML can be cleaned automatically by the server**: after a field declares `"html": true`, tags/scripts/comments are
   stripped on write, entities are decoded, whitespace is folded, and then it enters the inverted index and stored.
   That way you can pass rich-text body content straight into `content`, and search, `GET doc`, and highlight all see plain text.
   You can also enable `data.strip_html: true` in the config to clean every searchable non-`keyword` field across the board.
   ```json
   "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh","html":true}
   ```
   Processing scope: removes `<script>`/`<style>` and their contents, removes comments, turns block-level tags into spaces,
   removes inline tags, decodes entities such as `&amp;`/`&lt;`/`&#x4F60;`, and folds consecutive whitespace.
   Off by default (existing data behavior is unchanged); the field-level `html` takes precedence over the global switch.
   > Reminder: the cleaned output is **plain text** (it may contain literal `<` `>`). When rendering on the frontend use `textContent`
   > or escape first, never `innerHTML` directly (highlight fragments, on the other hand, are escaped by the server and safe to render with `<em>`).
2. **Need to keep the original HTML**: open another field (`"indexed": false, "stored": true`, without `html`),
   for original-text display/auditing; the searchable field holds only the cleaned plain text.
3. **Enum values like tags and categories** use `keyword`, not `zh`. `zh` means "contains related terms", not "equals":
   terms in the dictionary stay intact (`技术`、`电力` are both entries), but **compound values get split apart**
   (`电力负荷预测` → `电力`/`负荷`/`预测`), and **values not in the dictionary degrade to single characters**
   (`泛型` → `泛`/`型`). Hence `category:负荷` and `category:型` produce false positives,
   and the split depends on the dictionary version and is not reproducible. `keyword` treats the whole string as one token,
   guaranteeing "a category is only hit when the value matches exactly".
4. **Normalize `order_int`** to 0–1 (or match `order_max`): pinned 0.9, normal 0.1. Too wide a span overwhelms relevance.

### 3.4 The Cost of Field Changes

| Change | Approach | Cost |
|---|---|---|
| Add a new field | with `dynamic:true` just write it; or add it to the schema and rewrite the docs | Low (the field is empty for old docs) |
| Change weight / change analyzer / disable a field | `POST /rebuild` re-analyzes everything | Medium (high CPU/IO, runs online but consumes resources) |
| Delete a field | needs `rebuild` to fully purge the old inverted index | Medium |

> `rebuild` requires every `indexed:true` field to be `stored:true`, otherwise it returns 400.
> That is also why "if you ever want to change the analyzer later, you must store the original text".

---

## 4. Writing Data

### 4.1 Single Write / Overwrite

```
PUT /v1/indices/{name}/docs/{key}
```

```json
{
  "url": "https://blog.example.com/posts/go-generics",
  "order_int": 0.9,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "正文纯文本……",
    "tags": ["Go", "泛型"]
  }
}
```

- **Writing the same key again = full overwrite**; the old version's terms become unsearchable immediately.
- `key` appears in the URL path and **must be encoded by the client** (`encodeURIComponent` / `url.PathEscape`):

  ```javascript
  const path = `/v1/indices/blog/docs/${encodeURIComponent(key)}`;   // frontend/Node
  ```

  ```go
  p := "/v1/indices/blog/docs/" + url.PathEscape(key)                 // Go
  ```

  The server decodes the path once to get the original key, so Chinese, spaces, `#`, `%` all write and read back correctly.
  **A key may contain `/`** (hierarchical key, e.g. `2026/12/post-1`): the server matches with a wildcard route, so write/read/delete all work;
  only endpoint B (`/docs/{key}/terms`) requires the key to contain no `/`.
  An empty key (`PUT /docs/`) returns 400.
- A field value may be a string or an array of strings (arrays require `multi_value != false` on that field).
- Per-doc field values total at most 4MB; the request body limit is `server.max_body_bytes` (default 32MB, exceeding gives 413).

Returns: `{"code":0,"data":{"key":"post-1","result":"created"}}` (`"updated"` on overwrite).

### 4.2 Delete

```
DELETE /v1/indices/{name}/docs/{key}
```

- Immediately invisible (no need to wait for merge).
- **Idempotent**: deleting a nonexistent key also returns 200 + `{"deleted":false}`; don't treat it as an error.

### 4.3 Bulk Write (Recommended)

```
POST /v1/indices/{name}/docs/bulk
Content-Type: application/x-ndjson
```

The request body is NDJSON, one operation per line:

```
{"key":"post-1","url":"https://...","fields":{"title":"标题一","content":"正文"}}
{"key":"post-2","fields":{"title":"标题二","content":"正文"}}
{"delete":{"key":"post-3"}}
```

Response:

```json
{"code":0,"data":{"received":3,"indexed":2,"updated":0,"deleted":1,"failed":0,
                  "errors":[],"took_ms":11}}
```

- A failed line doesn't affect the other lines; failure details are in `errors[]` (`line`/`key`/`msg`, up to 100 entries).
- **Recommended batch size is 500–2000 lines**; too large easily triggers 413 or a write timeout.
- gzip is supported: `Content-Encoding: gzip`, which noticeably cuts transfer time on large imports.

### 4.4 Importing Historical Data

```python
# Python example (pseudocode, paired with your own ORM)
import requests, json, time

BASE = "http://127.0.0.1:18888"
INDEX = "blog"
BATCH = 1000

def bulk(docs):
    lines = "\n".join(json.dumps({
        "key": f"post-{d.id}",
        "url": d.url,
        "timestamp": int(d.published_at.timestamp()),
        "fields": {"title": d.title, "content": d.plain_text,
                   "tags": d.tags or [], "category": d.category or ""},
    }, ensure_ascii=False) for d in docs)
    r = requests.post(f"{BASE}/v1/indices/{INDEX}/docs/bulk",
                      data=lines.encode("utf-8"),
                      headers={"Content-Type": "application/x-ndjson"}, timeout=120)
    r.raise_for_status()
    body = r.json()
    if body["data"]["failed"]:
        print("失败行:", body["data"]["errors"][:5])

offset = 0
while True:
    docs = Post.objects.filter(deleted_at__isnull=True)[offset:offset+BATCH]
    if not docs:
        break
    bulk(docs)
    offset += BATCH
    time.sleep(0.05)          # give the server a breather (optional)
```

Check after the import:

```bash
curl -s http://127.0.0.1:18888/v1/indices/blog/stats
# "docs" should be close to the business table count
```

### 4.5 When Writes Take Effect

- **Visible as soon as the write succeeds** (it goes into the in-memory table first), no sleep waiting for a "refresh".
- The server flushes to segments automatically based on `data.segment_docs` (default 25000) or a memory threshold; only after the segment flush does it reach disk and the autocomplete index (see §6.4 for autocomplete).
- Writes are serialized: **don't write the same key concurrently**, otherwise the business semantics depend on the server's version order (a later write overwrites an earlier one).

### 4.6 Automatic Tags (v1.0.4, on by default)

On write, the "most reasonable few tags" are extracted from the body automatically and written into the derived field `auto_tags`.
**You don't need to compute tags in your business code** — `GET doc` after the `PUT` shows them.

```bash
curl -X PUT .../v1/indices/blog/docs/post-1 -d '{"fields":{
  "title":"倒排索引原理",
  "content":"倒排索引把词映射到文档，倒排结构支撑检索，倒排索引是搜索引擎的核心。"
}}'

curl -s .../v1/indices/blog/docs/post-1
# fields: {"title":[...], "content":[...], "auto_tags":["倒排","索引","检索"]}
```

#### How They Are Computed (This Determines How You Use Them)

| Step | Approach |
|---|---|
| Candidates | body tokens (skipping `keyword` fields, category/status don't participate) + **merging adjacent single CJK characters** (`泛`+`型`→`泛型`) |
| Scoring | TF-IDF variant: `tf saturation × idf × title weighting (2x by default)` |
| Denoising | filters stopwords, single characters, pure digits/pure symbols; requires in-doc term frequency ≥ `min_tf` (default 2, relaxed to 1 for terms hit in the title); **English-only terms must appear in at least 2 docs** (blocks code identifiers); CJK terms must not end with a function word (blocks `折叠为`) |
| idf source | **whole-corpus df** (the current corpus), cached per `df_cache_seconds` |

#### Why "Tags Change Dynamically"

`idf` uses **current corpus statistics**. As you keep writing articles → the df of some terms rises → idf drops → ranking and selection change.
This is by design (tags evolve with the corpus), but it also means **don't cache them as fixed values**.

| What you want | What to use |
|---|---|
| Latest tags in real time (following the corpus) | `GET /v1/indices/{name}/docs/{key}/tags?size=5` |
| Estimate tags before publishing | `POST /v1/indices/{name}/tags/extract` (pass `title`/`content`; works even before the doc is indexed) |
| Refresh the persisted `auto_tags` field | `POST /v1/indices/{name}/tags/recompute` (equivalent to an online rebuild) |

```bash
# live tags
curl -s -G ".../v1/indices/blog/docs/post-1/tags" --data-urlencode "size=5"
# {"data":{"key":"post-1","tags":[{"term":"倒排","score":2.31,"tf":3,"df":7}, ...],"dynamic":true}}

# estimated tags (preview before publishing)
curl -s -X POST .../v1/indices/blog/tags/extract \
  -H 'Content-Type: application/json' \
  -d '{"title":"Redis 缓存设计","content":"缓存穿透 缓存雪崩 缓存一致性","size":3}'

# recompute the persisted tags
curl -s -X POST .../v1/indices/blog/tags/recompute
```

- `score` is the ranking basis (not a probability, don't present it as confidence); `tf`/`df` are useful for debugging.
- **Known limitation**: when a technical article embeds code, code identifiers (such as `myint`, `vkey`) may be extracted as tags
  — they genuinely are "terms frequent in this text and appearing across multiple docs". Three ways to handle it: add such terms to `auto_tags.stopwords`,
  raise `auto_tags.min_tf`, or use the live endpoint and filter at display time.
- Returning `dynamic:true` is a hint: the result changes with the corpus.

#### Configuration

```yaml
auto_tags:
  enabled: true            # on by default; turning it off stops auto_tags from being produced on writes
  size: 5                  # max per doc (1..32)
  field: "auto_tags"       # derived field name
  index: false             # by default store only, not searchable (no inverted index, no effect on search or autocomplete)
  min_df: 0                # 0 = no document-frequency filtering (tags come precisely from "terms unique to this doc")
  min_tf: 2                # minimum in-doc term frequency; terms hit in the title are relaxed to 1
  title_fields: ["title"]  # title-like fields
  title_boost: 2.0
  min_runes: 2             # shortest tag length (filters out single characters)
  max_runes: 24
  stopwords: ""            # extra stopwords (comma-separated)
  df_cache_seconds: 30     # whole-corpus term-frequency snapshot cache; 0 = recompute every time (write throughput drops)
```

#### What If You Want "Click a Tag to Filter Articles"

By default `index: false` — tags do **not** enter the inverted index, so you can't filter with `+auto_tags:倒排`.
To get that ability, change it to `index: true`:

```yaml
auto_tags:
  index: true
```

- Afterwards `?q=+auto_tags:倒排` can filter.
- Cost: tags enter the inverted index, the index grows slightly and that field joins the search scope (if you include it in `fields`).
- **Note**: after flipping this switch, the existing docs' `auto_tags` need `tags/recompute` (or a rebuild) to enter the inverted index.

> If the field name `auto_tags` is already declared in your schema, your declaration wins
> (it requires `keyword` + `multi_value: true`; otherwise writes are rejected or the behavior doesn't match).

#### Integration Advice

- **Don't** treat `auto_tags` as the only categorization: they are "article keywords", not "sections". Sections/categories are still the `category` your business fills in itself.
- For display you can read `auto_tags` from `GET doc` directly; to let them follow the corpus, run `tags/recompute` periodically (off-peak, on demand).
- When bulk-backfilling historical data, tags are generated **at write time** (using the corpus statistics of that moment);
  run `tags/recompute` once after the whole backfill so the tags match the final corpus.

### 4.7 Tag aggregation and category pages (v1.0.6)

Category pages, tag clouds and the sidebar's "popular tags" no longer require you to walk every article and aggregate:
searchd returns the statistics directly. One prerequisite: **tag/category fields must use `analyzer: "keyword"`**
(`zh` would split a value into terms, so what you aggregate would not be a business tag).

```bash
# Site-wide top 20 tags: defaults to auto_tags; count = number of live documents containing the tag
curl -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
# Want the business tags you write yourself: &field=tags

# Generic facet (multiple fields)
curl -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"

# Grouped statistics: how many articles per category, plus the top tags in each group
curl -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

**Defaults and limits**: `/tags/top` `size=20` (max 200), `/facets` `size=10` (max 200); `group_size=20` (1..200);
`min_count=1`; out-of-range `size`/`group_size` returns 400; `sort=count` by default, accepts `count` or `term`.

**Ranking and metric definition (fixed; clients no longer need to compute)**:

| Item | Rule |
|---|---|
| `count` | **number of live documents** containing that value (document frequency, not term frequency/occurrences) |
| Repeated value inside one document | counts once; for multi-value fields each distinct value counts once |
| Sorting | `count` desc, ties by value asc (lexicographic) |
| `ratio` | `count / docs`; when grouped, the in-group `ratio` denominator is the group's document count |
| `total_terms` / `total_groups` | candidate totals after filtering, not affected by `size` / `group_size` truncation |
| Deleted documents | not counted (aggregation is over live documents) |

**Performance and paths** (`source` is observable in the response):

- `source=index`: the field is already in the inverted index and there is no `group_by`; counts come from postings, fast and exact; suitable for large corpora.
- `source=scan`: the field is not in the inverted index (the `auto_tags` default), or `group_by` is used; a full scan O(N).
  For large sites, build keyword inverted indexes for tag/category fields (or set `auto_tags.index: true` and run `tags/recompute`).
- Results are cached (`facets.cache_seconds`, default 30 seconds); any write/rebuild invalidates the cache immediately.
- `facets.max_scan_docs > 0` caps how many docs one scan may touch; when truncated the response has `partial=true`, and the counts are incomplete — do not present them as exact.

Backend example (don't expose these details to the browser):

```js
// GET /api/home/facets → tag cloud + categories
app.get("/api/home/facets", async (_req, res) => {
  const [top, cats] = await Promise.all([
    searchClient.tagsTop({ field: "tags", size: 20 }),       // /tags/top
    searchClient.facets({ fields: "tags", groupBy: "category", groupSize: 20, size: 10 }),
  ]);
  res.json({ tags: top.items, categories: cats.groups });    // items/groups are directly renderable
});
```

- For a category page that also needs a "category → article list": keep using `/search?q=+category:tech` to fetch keys; aggregation only supplies navigation counts and tags.
- Aggregation supports keyword fields only; a missing field, a non-keyword field, `stored:false` (and not in the inverted index),
  `size>200`, `group_size>200`, or an invalid `sort` all return **400** (see the skill's `references/troubleshooting.md`).

---

## 5. Implementing Search

### 5.1 Endpoint

```
GET /v1/indices/{name}/search
```

| Parameter | Required | Default | Description |
|---|---|---|---|
| `q` | ✅ | — | Query string, syntax see §5.2 |
| `fields` | — | index `default_fields` | Restricts the search fields, comma-separated |
| `sort` | — | `score` | `score` / `rel` / `time` / `order` / `freq` |
| `page` | — | 1 | Starts at 1 |
| `size` | — | 10 | Max 100 (clamped to 100 above that) |
| `highlight` | — | false | Returns `<em>` highlight fragments |
| `hl_fields` | — | hit fields | Restricts the highlight fields |
| `hl_size` | — | 120 | Max runes per fragment |
| `hl_fragments` | — | 2 | Max fragments per field |
| `hl_gap` | — | 4 | Hits closer than this gap are merged |
| `positions` | — | false | Returns `matches` (turned on automatically when `highlight=true`) |
| `with_fields` | — | false | Returns the stored original values |
| `include_fields` | — | — | With `with_fields`, returns only the listed fields |
| `w_rel` / `w_order` / `w_time` | — | index settings | Weight overrides (take effect only when `>0`, `!=0`) |
| `k1` / `b` | — | 1.2 / 0.75 | BM25 parameter overrides (take effect only when `>0`) |

### 5.2 Query Syntax

| Form | Meaning | Example |
|---|---|---|
| `term` | Plain term (space-separated = OR, scores accumulate) | `q=泛型 约束` |
| `+term` | Must contain | `q=+泛型 +约束` |
| `-term` | Exclude | `q=泛型 -测试` |
| `field:term` | Restrict to a field | `q=category:技术`、`q=topic:Go泛型编程实战` |
| `"phrase"` | Phrase (**AND approximation, adjacency not verified**) | `q="类型参数"` |
| Combination | The above can be mixed | `q=+泛型 -测试 category:技术` |

Limits: `q` ≤ 1024 bytes, ≤ 32 clauses, empty `q` → 400, unknown field → 400.

### 5.3 Response Fields

| Field | Meaning |
|---|---|
| `total` | Exact total number of matches (usable directly as "N results") |
| `page` / `size` | Echoes the paging |
| `took_ms` | Server-side elapsed time |
| `hits[].key` | Doc key |
| `hits[].url` | The url you supplied on write |
| `hits[].score` | Total score (relevance + business score) |
| `hits[].rel_score` | Pure relevance |
| `hits[].order_int` / `timestamp` | Sort metadata |
| `hits[].fields` | Stored original values (`with_fields=true`): **a string for single values, an array for multi-values** |
| `hits[].highlight` | Highlight fragments (single value → string, multi-value → array) |
| `hits[].matches` | Positions (`positions=true`) |

> Note: the search response does **not** return `version` or `terms` (both are used server-side only for tie-breaking and position backfill).
> To see the tokenization result use the method in §5.9.

### 5.4 Paging

- `page` starts at 1, `size ≤ 100`.
- **Hard limit**: `(page-1)*size + size ≤ 10000`, otherwise **400**.
- Deep-paging alternative: browse by time/ID cursor (for example search only the first N pages with `sort=time`), don't force deep pages.

```javascript
// frontend guard: don't show "next page" beyond the limit
const MAX_OFFSET = 10000;
const canNextPage = (page + 1) * size <= MAX_OFFSET;
```

### 5.5 Sorting

| `sort` | Basis | Typical use |
|---|---|---|
| `score` (default) | Relevance + business score | General search |
| `rel` | Relevance only | Diagnosing "whether the business score overwhelms relevance" |
| `time` | `timestamp` descending | Newest first |
| `order` | `order_int` descending | Pinning/weight |
| `freq` | Term frequency descending | "Hottest" experience |

Stable order on ties: `score ↓ → order_int ↓ → timestamp ↓ → version ↓ → segId ↑ → localId ↑`, **results are reproducible**.

### 5.6 Highlight

```bash
curl -s -G ".../search" --data-urlencode "q=泛型" \
  --data-urlencode "highlight=true" --data-urlencode "hl_size=80" \
  --data-urlencode "hl_fragments=1"
```

- Only `<em>` is injected, and **the original HTML is already escaped** (no script can execute).
- Seeing `\u003cem\u003e` in the JSON is escaping; after parsing it is `<em>`.
- Multi-value fields return **an array per value**: `"tags": ["<em>泛型</em>", "并发"]`.
- Frontend rendering must "escape first, then restore `<em>`" (see §8.3).

### 5.7 How to Turn On the Business Score

| Goal | Approach |
|---|---|
| Relevance only | Keep `settings.order_weight = 0` (the default) |
| Pin/recommend | Write `order_int` (0–1), set the index's `order_weight > 0`, or add `w_order=3` to the query |
| Newest first | Just use `sort=time` (more intuitive than enabling `time_weight`) |

To verify the business score hasn't broken relevance: for the same query, compare the top results with `sort=score` versus `sort=rel`.

### 5.8 Positions (Optional)

With `positions=true`:

```json
"matches":[{"term":"泛","field":"content","value_index":0,"positions":[12,88]}]
```

- `positions` are **rune offsets within the value** (not bytes, not token indices).
- `value_index` indicates which value of a multi-value field.
- If you only need highlight you don't have to enable `positions` (highlight uses positions internally, the response doesn't need to carry them).

### 5.9 Recommended Order for Debugging Ranking and Tokenization

1. `?q=term` to see the default ranking.
2. `?q=term&sort=rel` to see pure relevance.
3. `?q=term&with_fields=true` to confirm which field actually hit.
4. **To confirm whether a term made it into the inverted index**: use endpoint B
   `GET /v1/indices/{name}/docs/{key}/terms?terms=泛`; if a position is found the term exists;
   or use autocomplete `GET .../suggest?q=泛` to see which terms are in the dictionary.
5. Still dissatisfied? Then tune `k1`/`b` or the field `weight` (changing weights needs a rebuild).

---

## 6. Implementing Autocomplete

### 6.1 Endpoint

```
GET /v1/indices/{name}/suggest?q=<prefix>&size=10
```

| Parameter | Default | Description |
|---|---|---|
| `q` | — | Prefix |
| `size` | 10 | Max 50 |
| `fields` | all | Return only terms appearing in these fields |
| `type` | `auto` | `auto` / `term` / `pinyin` |
| `empty` | true | Whether to return when `q` is empty (hot terms or an empty array) |

```json
{"code":0,"data":{
  "items":[
    {"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
    {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}
  ],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

| Field | Purpose |
|---|---|
| `items[].text` | **The text to show in the dropdown** |
| `items[].df` | Popularity (already sorted descending), can be turned into a "hot" badge |
| `items[].fields` | The hit fields, can show whether the source is "title/body" |
| `items[].matched_by` | `term` / `full_pinyin` / `initials` |
| `mode` | Mode of this call: `term` / `pinyin` / `fallback` |
| `pinyin_available` | Whether pinyin is available (if false, don't enable pinyin hints) |
| `truncated` | Too many hits and the list was cut off (hint the user to type one more character) |

### 6.2 The Three Modes

| User input | `type=auto` | Description |
|---|---|---|
| Chinese `泛` | Term prefix | The high-frequency case |
| ASCII `fucai`/`fx` | Full pinyin/initials | Requires `suggest.pinyin=true` |
| Mixed | Forced by `type` | `type=term` looks at terms only |

> **Key point**: term prefix matching matches **terms that really exist in the dictionary**. Chinese tokenization splits `泛型` into `泛`+`型`,
> so `q=泛型` may have no candidates while `q=泛` does. The input box should send the request with "the first 1–3 characters the user typed",
> not wait for the complete word.

### 6.3 Frontend Interaction Essentials

- Debounce 150–250ms, and require at least 1 character before requesting.
- Use `AbortController` or a request sequence number to discard stale responses.
- After clicking a candidate, put `text` into the input box and fire the search directly.
- When there are no candidates **collapse the dropdown**, don't show an error.

### 6.4 Freshness

- The autocomplete index is built from the dictionary inside segments: after new terms land in a segment and once `suggest.refresh_interval` expires (default 5s), the next request rebuilds it along the way.
- To make it visible immediately: `POST /v1/indices/{name}/suggest/reload`.
- If autocomplete doesn't show a newly written term, reload once to confirm; if that doesn't help check §11.

---

## 7. Backend Wrapper

**Principle**: the browser only calls your own endpoints; searchd's token stays on the server.

### 7.1 Node.js Client (Complete Example)

```javascript
// searchd-client.js
const BASE = process.env.SEARCHD_BASE || "http://127.0.0.1:18888";
const TOKEN = process.env.SEARCHD_TOKEN || "";
const INDEX = process.env.SEARCHD_INDEX || "blog";

async function call(path, init = {}) {
  const headers = { ...(init.headers || {}) };
  if (init.body) headers["Content-Type"] = "application/json";
  if (TOKEN) headers["Authorization"] = `Bearer ${TOKEN}`;
  const res = await fetch(BASE + path, { ...init, headers });
  const text = await res.text();
  let body = null;
  try { body = JSON.parse(text); } catch (_) { /* not JSON */ }
  if (!res.ok || (body && body.code !== 0)) {
    const err = new Error((body && body.msg) || `HTTP ${res.status}`);
    err.status = res.status;
    err.code = body && body.code;
    err.requestId = body && body.request_id;
    throw err;
  }
  return body.data;
}

const enc = encodeURIComponent;

exports.indexDoc = (doc) => call(`/v1/indices/${INDEX}/docs/${enc(doc.key)}`, {
  method: "PUT",
  body: JSON.stringify({
    url: doc.url, order_int: doc.orderInt ?? 0, timestamp: doc.timestamp ?? 0,
    fields: doc.fields,
  }),
});

exports.deleteDoc = (key) => call(`/v1/indices/${INDEX}/docs/${enc(key)}`, { method: "DELETE" });

exports.bulk = (items) => {
  const lines = items.map((it) => it.delete
    ? JSON.stringify({ delete: { key: it.delete } })
    : JSON.stringify({ key: it.key, url: it.url, timestamp: it.timestamp, fields: it.fields })
  ).join("\n");
  return call(`/v1/indices/${INDEX}/docs/bulk`, { method: "POST", body: lines });
};

exports.search = ({ q, page = 1, size = 10, fields, sort, highlight = true }) => {
  const params = new URLSearchParams({ q, page: String(page), size: String(size),
                                       highlight: String(highlight), with_fields: "true" });
  if (fields) params.set("fields", fields);
  if (sort) params.set("sort", sort);
  return call(`/v1/indices/${INDEX}/search?${params}`);
};

exports.suggest = (prefix, size = 10) =>
  call(`/v1/indices/${INDEX}/suggest?q=${enc(prefix)}&size=${size}`);

exports.stats = async () => {
  const data = await call(`/v1/indices/${INDEX}/stats`);
  return data.stats;                    // {docs, live_docs, mem_docs, segments, ...}
};

// v1.0.6 tag aggregation: site-wide Top-N → GET /tags/top
exports.tagsTop = ({ field = "auto_tags", size = 20, sort = "count", minCount = 1 } = {}) => {
  const params = new URLSearchParams({ field, size: String(size), sort, min_count: String(minCount) });
  return call(`/v1/indices/${INDEX}/tags/top?${params}`);
};

// v1.0.6 generic facet / grouped statistics → GET /facets
exports.facets = ({ fields, size = 10, groupBy, groupSize = 20, minCount = 1 }) => {
  const params = new URLSearchParams({ fields, size: String(size), min_count: String(minCount) });
  if (groupBy) { params.set("group_by", groupBy); params.set("group_size", String(groupSize)); }
  return call(`/v1/indices/${INDEX}/facets?${params}`);
};
```

### 7.2 Go Client (Core Functions)

```go
package searchd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	Base  string
	Token string
	Index string
	HC    *http.Client
}

func New(base, token, index string) *Client {
	return &Client{Base: base, Token: token, Index: index, HC: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) do(method, path string, body []byte, out any) error {
	req, err := http.NewRequest(method, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("非 JSON 响应(%d): %.200s", resp.StatusCode, raw)
	}
	if resp.StatusCode != http.StatusOK || env.Code != 0 {
		return fmt.Errorf("searchd %d: %s", env.Code, env.Msg)   // you can branch on Code
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

func (c *Client) Search(q string, page, size int) (*SearchResult, error) {
	v := url.Values{}
	v.Set("q", q)
	v.Set("page", fmt.Sprint(page))
	v.Set("size", fmt.Sprint(size))
	v.Set("highlight", "true")
	v.Set("with_fields", "true")
	var res SearchResult
	err := c.do(http.MethodGet, "/v1/indices/"+c.Index+"/search?"+v.Encode(), nil, &res)
	return &res, err
}

type SearchResult struct {
	Total  int     `json:"total"`
	Page   int     `json:"page"`
	Size   int     `json:"size"`
	TookMS float64 `json:"took_ms"`
	Hits   []struct {
		Key     string              `json:"key"`
		URL     string              `json:"url"`
		Score   float64             `json:"score"`
		Version uint64              `json:"version"`
		Fields  map[string][]string `json:"fields"`
		Highlight map[string]any    `json:"highlight"`
	} `json:"hits"`
}
```

### 7.3 Exposing a Search Proxy Endpoint

```javascript
// GET /api/search?q=&page=&size=
app.get("/api/search", async (req, res) => {
  const q = (req.query.q || "").trim();
  if (!q) return res.json({ total: 0, hits: [] });

  const page = Math.max(1, parseInt(req.query.page) || 1);
  const size = Math.min(20, Math.max(1, parseInt(req.query.size) || 10));

  try {
    const data = await client.search({ q, page, size });
    res.json({
      total: data.total, page: data.page, size: data.size, tookMs: data.took_ms,
      hits: data.hits.map((h) => ({
        key: h.key, url: h.url,
        title: pick(h.fields, "title"),
        snippet: pick(h.highlight, "content") || pick(h.highlight, "title"),
      })),
    });
  } catch (err) {
    if (err.status === 400) return res.status(400).json({ error: "搜索条件过多或翻页过深" });
    req.log?.error?.({ err, requestId: err.requestId }, "search failed");
    res.status(503).json({ error: "搜索暂时不可用" });          // degrade, don't show a blank page
  }
});

function pick(obj, key) {                    // handles a single-value string / multi-value array
  const v = (obj || {})[key];
  if (!v) return "";
  return Array.isArray(v) ? (v[0] || "") : v;
}
```

**Why proxy**: the token lives only on the server; field trimming (don't dump every internal field to the browser); errors are unified into business semantics; and it makes caching/rate limiting easy.

---

## 8. Frontend Integration

### 8.1 Search Box (Debounce + Cancel)

```javascript
const input = document.getElementById("q");
const dropdown = document.getElementById("sug");

function debounce(fn, ms) {
  let t = null;
  const w = (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
  w.cancel = () => clearTimeout(t);
  return w;
}

let seq = 0, ctrl = null;

const doSuggest = debounce(async (prefix) => {
  if (!prefix) { dropdown.hidden = true; return; }
  if (ctrl) ctrl.abort();
  ctrl = new AbortController();
  const my = ++seq;
  try {
    const r = await fetch(`/api/suggest?q=${encodeURIComponent(prefix)}`, { signal: ctrl.signal });
    if (!r.ok) { dropdown.hidden = true; return; }
    const j = await r.json();
    if (my !== seq) return;                       // discard the stale response
    renderDropdown(j.items || []);
  } catch (e) {
    if (e.name !== "AbortError") dropdown.hidden = true;
  }
}, 180);

input.addEventListener("input", (e) => doSuggest(e.target.value.trim()));
input.addEventListener("compositionend", (e) => doSuggest(e.target.value.trim())); // Chinese IME
input.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { doSuggest.cancel(); submit(input.value.trim()); }
});
```

### 8.2 Dropdown Rendering

```javascript
function renderDropdown(items) {
  if (!items.length) { dropdown.hidden = true; return; }
  dropdown.hidden = false;
  dropdown.innerHTML = items.map((it) => `
    <li data-text="${escapeAttr(it.text)}">
      <span>${escapeHtml(it.text)}</span>
      ${(it.fields || []).includes("title") ? '<em class="badge">标题</em>' : ""}
    </li>`).join("");
  dropdown.querySelectorAll("li").forEach((el) => {
    el.onclick = () => { input.value = el.dataset.text; dropdown.hidden = true; submit(el.dataset.text); };
  });
}
```

### 8.3 Safe Highlight Rendering (Mandatory)

The highlight fragments returned by the server contain only `<em>`, but you must **escape first, then restore**:

```javascript
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

> Pushing the response straight into `innerHTML` without escaping = an XSS vulnerability.

### 8.4 Result Rendering and Empty State

```javascript
function renderResults(data) {
  statusEl.textContent = `共 ${data.total} 条，用时 ${data.tookMs?.toFixed(1) ?? "-"} ms`;
  listEl.innerHTML = data.hits.length ? data.hits.map((h) => `
    <article class="hit">
      <h3><a href="${escapeAttr(h.url || "#")}">${renderSnippet(h.title) || escapeHtml(h.key)}</a></h3>
      <p>${renderSnippet(h.snippet)}</p>
    </article>`).join("")
    : `<div class="empty">没有找到相关内容，试试更短的关键词或去掉筛选</div>`;
}
```

### 8.5 Paging

```javascript
const pageSize = 10;
const MAX_OFFSET = 10000;
const canNext = (page + 1) * pageSize <= MAX_OFFSET;
```

When deep paging exceeds 10000 the backend returns 400, and the frontend needs fallback copy ("too many results, please narrow the criteria").

---

## 9. Data Sync and Operations

### 9.1 Lifecycle Hooks

| Event | Call | Description |
|---|---|---|
| Publish | `indexDoc(post)` | Use a stable key (`post-<id>`) |
| Edit | `indexDoc(post)` (same key) | Full overwrite, the old terms are immediately invisible |
| Delete | `deleteDoc(key)` | Idempotent, safe to retry |
| Historical migration | `bulk(items)` | 500–2000 per batch |
| Changing the analyzer/fields | `POST /rebuild` | Run off-peak, **never on a schedule** |

Failure handling: log it (key, code, `request_id`) and put it in a retry queue; **don't retry 400/401/404** (deterministic errors).

### 9.2 Reconciliation (Finding Missed Syncs)

```javascript
const bizCount = await db.count("posts", { deleted_at: null });
const stats = await client.stats();          // GET /stats
const drift = Math.abs(bizCount - stats.docs);
if (drift > bizCount * 0.01) {
  logger.warn({ bizCount, indexDocs: stats.docs, drift }, "索引漂移");
  // sample-check a single doc → full re-sync → rebuild if needed
}
```

### 9.3 Backup and Restore

```bash
searchd snapshot -config config.yaml -index blog -out ./snap-blog   # stop writes or run off-peak
searchd restore  -snapshot ./snap-blog -data ./data -index blog     # the target directory must not exist
```

### 9.4 Monitoring

| What to watch | How to get it | Frequency |
|---|---|---|
| Liveness | `GET /healthz` | 10–30s |
| Resources/disk/segments | `GET /admin/api/overview` | 30–60s |
| Index size | `GET /v1/indices/blog/stats` | 1–5min |
| Slow queries | `msg=slow_query` in the logs (`took_ms`, `q`, `total`) | Real time |
| Manual investigation | `/admin` in the browser | On demand |

Alerting suggestions: `healthz` not 200; abnormal growth of `disk.total_bytes`; the gap between `docs` and `live_docs` keeps widening (lots of deletes not yet merged).

### 9.5 Auth and Rate Limiting

```yaml
server:
  token: "your-secret"        # or tokens: ["svc-a","svc-b"]
  rate_limit_qps: 50
  rate_burst: 50
```

- The client sends `Authorization: Bearer <token>` or `X-API-Token: <token>`.
- Missing/wrong → 401; over the limit → 429 + `Retry-After`.
- **The token goes on the server only**, never into frontend code or a public repo.

---

## 10. Performance and Capacity

### 10.1 Measured Reference (1M docs, single machine i5)

| Metric | Measured |
|---|---|
| Write throughput | ~2950 docs/s (bulk) |
| Index size | ~1.09× the raw text |
| Index resident memory | RSS ~265 MB (after opening, before any query) |
| P99 for one common term | ~18.6 ms |
| 3 terms + highlight P99 | ~24.9 ms |
| First query after a cold start | ~21 ms (dictionary preloaded at startup) |
| Autocomplete over 1M terms | builds in ~1.65 s, ~310 MB memory |

### 10.2 Tuning Advice

| Symptom | Adjustment |
|---|---|
| Memory too high | lower `data.docstore_cache_bytes`; set `runtime.gc_percent` to 50 |
| High search latency | raise `search.warmup_terms` (preloads hot terms), `search.postings_cache_blocks` |
| Slow writes | raise `data.segment_docs` to reduce segment flushes; avoid setting `memory_limit_mb` too low |
| High merge memory peak | lower `data.merge_max_docs` |
| Autocomplete memory over limit | lower `suggest.memory_bytes` (over the limit it degrades/disables pinyin) |

> `runtime.memory_limit_mb` (GOMEMLIMIT) **must not be set close to the live heap**, otherwise GC starvation, slower writes and even bulk timeouts follow.

### 10.3 Capacity Boundaries

- The design target is **≤1 million docs** on a single machine.
- Beyond that you need to evaluate: index splitting (by business domain), or switching to a distributed solution (v1 does not support sharding).

---

## 11. Error Codes and Troubleshooting

### 11.1 Error Codes

| code | HTTP | Typical scenario | Client response |
|---|---|---|---|
| 0 | 200 | Success | — |
| 400 | 400 | Empty/over-long `q`, unknown field, deep paging beyond the limit, invalid JSON, invalid analyzer, array sent to a single-value field | **Don't retry**, fix the request |
| 401 | 401 | Missing/wrong token | Check the auth config |
| 404 | 404 | Index/doc/route does not exist | Check the name and key |
| 409 | 409 | Creating an index with the same name again | Reuse it or pick another name |
| 413 | 413 | Request body too large | Split the batch |
| 429 | 429 | Rate limited | Back off per `Retry-After` |
| 504 | 504 | Query timeout | Narrow the scope or tune `query_timeout` |

Failure response body: `{"code":400,"msg":"参数不合法: 深分页超出限制：from+size ≤ 10000","request_id":"..."}`

### 11.2 Common Issues

| Symptom | Cause | Fix |
|---|---|---|
| A doc just written can't be found | The field is `indexed:false`, or it isn't in `default_fields` | Check the schema; add `fields=` or use `field:term` |
| A Chinese term can't be found | Tokenization split it (`泛型`→`泛`+`型`) | Try a shorter term, or check `terms` in the response |
| Data exists but `total=0` | The key was overwritten with empty fields / the doc was deleted | Confirm with `GET .../docs/<key>` |
| Paging to page 100 errors out | The 10000-hit limit | Browse with `sort=time`, or narrow the criteria |
| Highlight has no `<em>` | `highlight=true` not passed, or the field didn't hit | Pass the param; verify the field with `positions=true` |
| Multi-value highlight is an array and doesn't render | By design | Render as an array on the frontend |
| Still searchable after deletion | A different key was deleted | Check the key generation rule |
| Autocomplete has no candidates | The prefix isn't a prefix of a real term | Use the first 1–2 characters; or `POST /suggest/reload` |
| Writes return 413 | The batch is too large | Drop to 500–1000 lines |
| Writes are slow/timing out | `memory_limit_mb` too low, GC starvation | Set 0, or ≥ 1.5× the live heap |
| Chinese key returns 404 | The URL wasn't encoded (the client concatenated raw Chinese) | `encodeURIComponent` the key; the server decodes once and that is the original key |
| Enum condition doesn't match (`category:技术`) | The value's case or surrounding whitespace differs from the query (`keyword` doesn't fold and doesn't trim) | `trim` and normalize case before writing; confirm the stored value with `GET .../docs/{key}` |
| A category value with consecutive spaces causes 400 | Consecutive whitespace in the query is treated as a separator and produces empty terms | Don't put extra whitespace in query terms; don't store leading/trailing spaces in values |
| `terms` lookup fails when the key contains `/` | Endpoint B only supports single-segment keys | Write/read/delete all support keys with `/`; for position lookup change the key to a form without `/`, or take positions from the search response with `positions=true` |

### 11.3 Collect Information Before Asking for Help

1. `searchd -version` and the version from `curl /healthz`
2. The full URL of the failing request + the `request_id` in the response
3. Service log records with the same `request_id`
4. `GET /v1/indices/<name>` (schema + stats)
5. `GET /admin/api/overview` (resources and segments)

---

## 12. Go-Live Checklist

**Before integration**

- [ ] `/healthz` returns `status=ok` and the version is as expected
- [ ] The index is created and the field design follows §3 (`default_fields` holds body-type fields only)
- [ ] Every `indexed:true` field is `stored:true` (leaving the door open for a future rebuild)
- [ ] Auth is configured (mandatory on the public internet), the token is server-side only

**Data**

- [ ] Historical data is backfilled, `stats.docs` matches the business count
- [ ] All three hooks — publish/edit/delete — are wired up
- [ ] Sync failures have logs + a retry queue
- [ ] A reconciliation mechanism exists (`live_docs` vs business count)

**Search features**

- [ ] Common terms return non-empty results, the first screen has a key
- [ ] Highlight works and XSS-safe rendering is in place
- [ ] Paging has the 10000-limit guard
- [ ] Empty and error states both have UI
- [ ] Autocomplete is debounced + stale responses are discarded

**Operations**

- [ ] `/healthz`, `/admin/api/overview`, `stats` are wired into monitoring
- [ ] The slow-query log has a threshold (`log.slow_query_ms`)
- [ ] A snapshot backup policy is decided (`searchd snapshot`)
- [ ] Degradation plan: what the page shows when search is unavailable

---

## 13. Appendix: API Quick Reference

| Method | Path | Purpose | Auth |
|---|---|---|---|
| GET | `/healthz` | Health check (bare response) | Exempt |
| GET | `/admin` | Web admin console | Exempt (page) |
| GET | `/admin/api/overview` | Resources/disk/runtime/segments | Required |
| GET | `/v1/indices` | Index list | Required |
| PUT | `/v1/indices/{name}` | Create an index | Required |
| GET | `/v1/indices/{name}` | schema + stats + memory | Required |
| DELETE | `/v1/indices/{name}` | Delete an index | Required |
| GET | `/v1/indices/{name}/stats` | Index statistics | Required |
| POST | `/v1/indices/{name}/rebuild` | Rebuild (online) | Required |
| GET | `/v1/indices/{name}/docs/{key}/tags` | Live auto tags (current corpus) | Required |
| POST | `/v1/indices/{name}/tags/extract` | Extract tags from arbitrary text | Required |
| POST | `/v1/indices/{name}/tags/recompute` | Recompute persisted tags (= online rebuild) | Required |
| GET | `/v1/indices/{name}/tags/top` | Site-wide Top-N tags (v1.0.6) | Required |
| GET | `/v1/indices/{name}/facets` | Facet / grouped statistics (v1.0.6) | Required |
| PUT | `/v1/indices/{name}/docs/{key}` | Write/overwrite (key encoded by the client, `/` supported) | Required |
| GET | `/v1/indices/{name}/docs/{key}` | Read stored fields (`/` supported) | Required |
| DELETE | `/v1/indices/{name}/docs/{key}` | Delete (idempotent, `/` supported) | Required |
| POST | `/v1/indices/{name}/docs/bulk` | Bulk (NDJSON/gzip) | Required |
| GET | `/v1/indices/{name}/docs/{key}/terms` | Position lookup (endpoint B) | Required |
| GET | `/v1/indices/{name}/search` | Search | Required |
| GET | `/v1/indices/{name}/suggest` | Autocomplete | Required |
| POST | `/v1/indices/{name}/suggest/reload` | Rebuild autocomplete immediately | Required |

For detailed parameters see [skill/searchd/references/api.md](../skill/searchd/references/api.en.md).
