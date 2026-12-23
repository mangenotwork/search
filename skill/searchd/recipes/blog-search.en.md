# Recipe: Adding Full-Text Search to a Blog/Content Site

> 🌐 [中文](blog-search.md) | **English**

Goal: integrate searchd into an existing blog project to deliver "in-site search + highlight + autocomplete + pagination".
The steps below are laid out in **launch order** with the concrete approach for each, so you can follow them as-is.

Prerequisite: searchd is already deployed and reachable at `http://127.0.0.1:18888` (or your own address).
First run the connectivity check in section 0 of [../SKILL.md](../SKILL.en.md).

---

## Step 1: Create the index (one-time)

The suggested index name is `blog`. Field design:

```bash
curl -X PUT http://127.0.0.1:18888/v1/indices/blog \
  -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "summary": {"indexed":true,"stored":true,"positions":true,"weight":1.5,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "author":  {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "slug":    {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "cover":   {"indexed":false,"stored":true}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0,"time_weight":0,"time_half_life_days":30}
}'
```

Key points:

- Put only `title`/`content`/`summary` (body-type fields) in `default_fields`; do **not** include `category`/`author`.
- `tags` is multi-value and uses `keyword` (categories/tags need exact filtering and aggregation); `category`/`author`/`slug` use `keyword` for exact filtering.
- `cover` is stored but not searched.

## Step 2: Write a search client (backend)

Concentrate the HTTP details into one file so business code only calls these methods.

```js
// search-client.js (Node example; same idea in other languages)
const BASE = process.env.SEARCHD_BASE || "http://127.0.0.1:18888";
const TOKEN = process.env.SEARCHD_TOKEN || "";
const INDEX = "blog";

async function call(path, init = {}) {
  const headers = { ...(init.headers || {}) };
  if (init.body) headers["Content-Type"] = "application/json";
  if (TOKEN) headers["Authorization"] = "Bearer " + TOKEN;
  const res = await fetch(BASE + path, { ...init, headers });
  const text = await res.text();
  let body = null;
  try { body = JSON.parse(text); } catch (_) {}
  if (!res.ok || (body && body.code !== 0)) {
    const msg = (body && body.msg) || `HTTP ${res.status}`;
    const err = new Error(msg);
    err.status = res.status;
    err.code = body && body.code;
    throw err;
  }
  return body.data;
}

// Single doc: create/overwrite
exports.indexPost = (post) => call(`/v1/indices/${INDEX}/docs/${encodeURIComponent(post.key)}`, {
  method: "PUT",
  body: JSON.stringify({
    url: post.url,
    order_int: post.pinned ? 0.9 : 0.1,       // use the business score for pinning
    timestamp: Math.floor(post.publishedAt / 1000),
    fields: {
      title: post.title,
      content: post.plainText,                 // note: plain text only, don't stuff HTML in
      summary: post.summary || "",
      tags: post.tags || [],
      category: post.category || "",
      author: post.author || "",
      slug: post.slug || "",
      cover: post.cover || ""
    }
  })
});

// Delete
exports.deletePost = (key) => call(`/v1/indices/${INDEX}/docs/${encodeURIComponent(key)}`, { method: "DELETE" });

// Full backfill (bulk, 500–2000 per batch)
exports.bulkIndex = (posts) => {
  const lines = posts.map(p => JSON.stringify({
    key: p.key, url: p.url,
    order_int: p.pinned ? 0.9 : 0.1,
    timestamp: Math.floor(p.publishedAt / 1000),
    fields: { title: p.title, content: p.plainText, tags: p.tags || [] }
  })).join("\n");
  return call(`/v1/indices/${INDEX}/docs/bulk`, { method: "POST", body: lines });
};

// Search
exports.search = async ({ q, page = 1, size = 10, category, tag, highlight = true }) => {
  // Translate "category/tag filtering" into query syntax: + means must contain
  let query = q || "";
  if (category) query += ` +category:${category}`;
  if (tag) query += ` +tags:${tag}`;
  const params = new URLSearchParams({
    q: query.trim(), page: String(page), size: String(size),
    highlight: String(highlight), with_fields: "true",
    fields: "title,content,summary"
  });
  return call(`/v1/indices/${INDEX}/search?${params}`);
};

// Autocomplete
exports.suggest = async (prefix, size = 10) => {
  const params = new URLSearchParams({ q: prefix, size: String(size) });
  return call(`/v1/indices/${INDEX}/suggest?${params}`);
};

// Tag aggregation (v1.0.6): site-wide Top-N → GET /tags/top
exports.facetTop = async ({ field = "auto_tags", size = 20, sort = "count", minCount = 1 } = {}) => {
  const params = new URLSearchParams({ field, size: String(size), sort, min_count: String(minCount) });
  return call(`/v1/indices/${INDEX}/tags/top?${params}`);
};

// Generic facet / grouped statistics → GET /facets
exports.facets = async ({ fields, size = 10, groupBy, groupSize = 20, minCount = 1 }) => {
  const params = new URLSearchParams({ fields, size: String(size), min_count: String(minCount) });
  if (groupBy) { params.set("group_by", groupBy); params.set("group_size", String(groupSize)); }
  return call(`/v1/indices/${INDEX}/facets?${params}`);
};
```

## Step 3: Wire up lifecycle hooks

| Event | Action | Notes |
|---|---|---|
| Post published | `indexPost(post)` | Use a stable key (`post-<id>`), not the title |
| Post edited | `indexPost(post)` (same key) | Full overwrite; the old content is immediately invisible |
| Post deleted | `deletePost(key)` | Idempotent; repeated deletes don't error |
| Historical data migration | `bulkIndex(posts)` in batches | 500–2000 per batch; check `errors[]` for failed rows |
| Changed analyzer/fields | `POST /rebuild` after re-ingesting data | Run once at low traffic; don't run it on a schedule |
| Periodic calibration | Compare the DB against `stats.docs` in full | Re-ingest when the gap is large |

Ingest failures must be **observable**: log the exception with a `request_id`; never swallow it silently.

## Step 4: Expose a search endpoint from the backend

```js
// GET /api/search?q=&page=&size=
app.get("/api/search", async (req, res) => {
  const q = (req.query.q || "").trim();
  if (!q) return res.json({ total: 0, hits: [] });        // empty query: return empty, don't hit searchd
  const page = Math.max(1, parseInt(req.query.page) || 1);
  const size = Math.min(20, Math.max(1, parseInt(req.query.size) || 10));

  try {
    const data = await searchClient.search({ q, page, size, highlight: true });
    // Trim: return only the fields the frontend needs, don't dump all internal fields
    const hits = data.hits.map(h => ({
      key: h.key,
      url: h.url,
      title: pickField(h, "title"),
      snippet: pickHighlight(h, "content") || pickHighlight(h, "summary"),
      score: Math.round(h.score * 100) / 100
    }));
    res.json({ total: data.total, page: data.page, size: data.size, tookMs: data.took_ms, hits });
  } catch (err) {
    // Deep pagination returns 400; give it a dedicated friendly message
    if (err.status === 400) return res.status(400).json({ error: "条件过多或翻页过深，请细化搜索" });
    req.log?.error({ err, requestId: err.requestId }, "search failed");
    res.status(503).json({ error: "搜索暂时不可用" });   // degrade gracefully; don't leave the page blank
  }
});
```

Field extraction must handle both "single value returns a string, multi-value returns an array":

```js
function pickField(hit, name) {
  const v = (hit.fields || {})[name];
  if (!v) return "";
  return Array.isArray(v) ? (v[0] || "") : v;
}
function pickHighlight(hit, name) {
  const v = (hit.highlight || {})[name];
  if (!v) return "";
  return Array.isArray(v) ? (v[0] || "") : v;
}
```

## Step 4.5: Category pages / tag cloud (v1.0.6: don't scan your own database)

Call searchd directly for Top-N tags and category facets; do not walk posts on the business side to aggregate them:

```js
// GET /api/tags          → tag cloud / sidebar
app.get("/api/tags", async (req, res) => {
  const size = Math.min(50, Math.max(1, parseInt(req.query.size) || 20));
  const data = await searchClient.facetTop({ field: "tags", size }); // /tags/top
  res.json({ docs: data.docs, tags: data.items });  // items: [{term,count,ratio}]
});

// GET /api/categories    → category page (doc count per category + top tags inside each group)
app.get("/api/categories", async (req, res) => {
  const data = await searchClient.facets({
    fields: "tags", groupBy: "category", groupSize: 20, size: 10,
  });
  // groups: [{value,count,facets:{tags:[{value,count,ratio}]}}]
  res.json({ groups: data.groups, totalGroups: data.total_groups });
});
```

- The metric is fixed server-side: `count` = number of live documents containing that tag, count descending, ties by tag
  lexicographic order; `ratio = count/docs` (for a group, the denominator is that group's document count).
- Results are cached for 30 seconds and invalidated automatically on write; no manual refresh is needed.
- `source` in the response: `index` = fast inverted-index path, `scan` = whole-index scan; for a large site give `tags` a
  keyword inverted index (`auto_tags` can also be set to `index: true`).
- Category/tag fields must be `keyword`; otherwise the aggregation endpoints return 400.

## Step 5: Frontend search page

```js
// Render only on "safe tags": allow <em> only, escape everything else
function renderSnippet(html) {
  const escaped = (html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

- Input box: 200ms debounce; require **at least 1 character** before requesting a search. Autocomplete uses a shorter debounce (120–200ms).
- Results page: `total` renders "N results"; only show "Next page" while `page*size ≤ 10000`.
- Empty results: show guidance (try another keyword, remove filters); don't show a blank page.

## Step 6: Verification (mandatory)

```bash
# 1) the index exists and the doc count matches
curl -s http://127.0.0.1:18888/v1/indices/blog/stats

# 2) a doc is searchable right after ingest (verify "visible after write")
curl -s -X PUT .../v1/indices/blog/docs/post-test -H 'Content-Type: application/json' -d '{
  "url":"https://blog.example.com/p/test","timestamp":1765400000,
  "fields":{"title":"接口联调测试","content":"这是一篇用于验证搜索接入的测试文章"}}'
curl -s ".../v1/indices/blog/search?q=联调测试&size=5"

# 3) highlight
curl -s ".../search?q=联调测试&highlight=true&with_fields=true"

# 4) autocomplete
curl -s ".../suggest?q=联调&size=5"

# 5) invisible after delete
curl -s -X DELETE .../v1/indices/blog/docs/post-test
curl -s ".../search?q=联调测试&size=5"      # total should decrease

# 6) tag aggregation (category pages / tag cloud)
curl -s ".../tags/top?field=tags&size=20"
curl -s ".../facets?fields=tags,category&size=10"
curl -s ".../facets?fields=tags&group_by=category&group_size=20"

# 7) one-shot (recommended)
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
```

## Common adjustments

| Requirement | Approach |
|---|---|
| "Newest first" sorting | `sort=time`; don't enable `time_weight` |
| Pinned posts | Write `order_int: 0.9` and set `order_weight > 0` on the index, or just use `sort=order` |
| Title-only search | `fields=title` |
| Filter by category | `q=关键词 +category:技术` |
| Filter by tag | `q=关键词 +tags:Go` |
| Tag cloud / Top tags | `GET .../tags/top?size=20` (don't scan your own database) |
| Category page / grouped statistics | `GET .../facets?fields=tags&group_by=category` |
| Exclude a category | `q=关键词 -category:广告` |
| Snippet too short | Adjust `hl_size=160`, `hl_fragments=2` |
| Duplicate results (several versions of one post) | Check that the key is unique; overwrite on the same key |

## Limits and degradation

| Scenario | Recommendation |
|---|---|
| searchd unavailable | Backend returns 503 + an empty results page; frontend shows "search temporarily unavailable" |
| Deep pagination | Only the first 10000 results are allowed; for deeper browsing use "browse by time" |
| Oversized index | Keep it at ≤1 million docs; beyond that, evaluate a sharding plan (v1 does not support it) |
| Index out of sync with the DB | Reconcile `stats.docs` against the DB count regularly; re-ingest when the gap is large |
