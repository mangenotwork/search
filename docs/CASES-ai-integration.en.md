# AI Integration in Practice

> 🌐 [中文](CASES-ai-integration.md) | **English**

> Two real cases: after deploying searchd, hand [`skill/searchd/`](../skill/searchd/SKILL.en.md) to an AI coding assistant,
> and it completes the whole flow "create the index → backend proxy → frontend search page → verify".
> All screenshots in this document come from actual conversations and run results (the project was v1.0.1 at the time; the current v1.0.6 keeps the API backward compatible).
>
> Purpose: **reproduce it step by step**. You can copy the prompts, deployment commands, and acceptance criteria straight out of the cases.

---

## Contents

1. Case One: a library of 201 legal-popularization articles, turned into a searchable web reading site
2. Case Two: 15 sports-civilization-history blog posts, site search + autocomplete
3. The path both cases share (just follow it)
4. Integration checklist (just copy this)
5. Deviations the AI commonly makes, and how to counter them
6. Operations wrap-up: what to look at in the admin console
7. When it fits, and when it doesn't
8. Appendix: after v1.0.6, site-wide Top-20 tags no longer need self-aggregation

---

## Case One: a library of 201 legal-popularization articles, turned into a searchable web reading site

### Scenario

There is a local set of Markdown legal-popularization articles (201 of them, with several versions such as "WeChat Official Account edition / Xiaohongshu edition"),
and what is needed is: searchable, highlightable, autocomplete, and click through to read the full text.

### The user's exact words to the AI (reusable as-is)

> I started the search index tool locally, the address is 127.0.0.1:18888; use `D:\go\src\github.com\mangenotwork\search\skill`
> this skill to integrate with this search, write a web project, index all the articles in `C:\Users\Administrator\WorkBuddy\法律科普\文章`
> and I can search the articles directly on this web project, and clicking a search result opens the article.

### The AI's execution order (the key: read the skill first, then act)

The screenshot shows that the AI's first step is not writing code, but **reading files one by one**:

```
skill/searchd/SKILL.md
skill/searchd/references/query-and-ranking.md
skill/searchd/references/schema-and-analysis.md
skill/searchd/references/suggest.md
skill/searchd/references/ops-and-config.md
skill/searchd/references/troubleshooting.md
skill/searchd/recipes/blog-search.md
skill/searchd/recipes/frontend-integration.md
skill/searchd/recipes/backend-sync.md
skill/searchd/scripts/smoke.ps1
skill/README.md
skill/searchd/references/api.md
```

Only after that does it scan the article directory, build the index, and write code.

![The AI reads the skill file list on its own](images/cases/case1-1-ai-reads-skill.png)

> This is exactly what the skill is designed for: **standardize the "preparation work" and finish it in one pass**, instead of
> asking while writing and fixing while going wrong. The AI took 39 seconds to process it.

### Delivery shape

| Item | Result |
|---|---|
| searchd | `127.0.0.1:18888`, index name `legal` (201 docs) |
| Web service | Node, `127.0.0.1:18080`; static hosting for the articles + `/api/search`, `/api/suggest` proxies |
| Index fields | `title` (weight 3.0, `zh`), `content` (`zh`), `version` (`keyword`, to tell the WeChat Official Account edition from the Xiaohongshu edition) |
| Frontend capabilities | Autocomplete dropdown, keyword highlighting, pagination, version filter, click to read the full text |

Highlighting and autocomplete both work normally:

![Autocomplete candidates for "税" (税款 / 税费 / 税务总局 / 税率 / 税制 …)](images/cases/case1-2-suggest.png)

!["增值税" returns 10 hits, with titles and snippets highlighted](images/cases/case1-3-search-highlight.png)

![Opening a hit article enters the reading page, rendering the full text inside the browser](images/cases/case1-4-article-reader.png)

Changing the query term works just as well ("暴力犯罪" returns 2 hits, with several highlights in the snippet, and "1/1" pagination):

![Hits and pagination after changing the query term](images/cases/case1-5-search-second.png)

### Acceptance criteria (given by the AI itself; copy them as your acceptance standard)

- Service health: `searchd v1.0.1`, index **matches at 201 docs**, `live_docs=201`
- Searching "增值税"/"彩礼" returns hits normally, `<em>` highlighting works normally, autocomplete and version filtering work normally
- Out-of-range paths, illegal suffixes, deep pagination, and empty queries **all have fallbacks**
- Highlight rendering **fixed two hidden problems** (double entity escaping, XSS tag injection)
- Syntax checks of all 4 JS files pass

### Two real pitfalls (worth writing down)

**1. A browser cannot jump from an `http` page to `file://`**

The requirement said "click to open the article", and the AI initially wanted to hand out `file://` links directly — modern browsers forbid that.
The final approach: the backend reads the local md → the frontend renders the full text (main path), plus "open with a system program / reveal the file" buttons as a supplement.
Under that requirement, this is the only stable and feasible way.

**2. The two escapes in highlight rendering**

The highlighted snippet returned by the server is already "escaped HTML + `<em>`". If the frontend then treats it as ordinary HTML, you get:

- Entities escaped a second time (the page shows things like `&amp;amp;`)
- Stuffing the response straight into `innerHTML` → XSS risk

The correct approach (written in the skill's `recipes/frontend-integration.md`): **escape the whole thing first, then restore `<em>`/`</em>`**:

```javascript
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

### Reusable takeaways

- **Only body-text fields go into the index fields**: `title`/`content` go into `default_fields`; an enumeration like `version` uses `keyword` for filtering and stays out of the default search fields.
- **Keep the web port and the searchd port apart** (18080 / 18888); the frontend only calls its own `/api/*`, and the token stays in the backend.
- When the articles are Markdown, convert them to plain text before ingesting (in this case the body went into `content` as-is; if it carries Markdown markup, clean it first).
- For acceptance, reconcile `live_docs` from `stats` against the article count directly; it is more reliable than "it looks searchable".

---

## Case Two: 15 sports-civilization-history blog posts, site search + autocomplete

### Scenario

A "sports civilization history" long-form series (15 posts, about 7000 characters each), to be turned from scratch into a blog site with search.

### The user's exact words to the AI

> Write a blog for my articles (`C:\Users\Administrator\WorkBuddy\体育历史`); the blog's search feature uses the open-source project
> `https://github.com/mangenotwork/search`, which has already been downloaded to this machine at `D:\go\src\github.com\mangenotwork\search`;
> follow the skill inside search, deploy search and use its capabilities.

![Input screen of the one-sentence request](images/cases/case2-1-prompt.png)

### Delivery shape

The directory structure the AI delivered:

```
blog/
├── index.html          # home page (category filter)
├── search.html         # full-text search page
├── posts/p01–p15.html  # 15 article pages
├── server.js           # static hosting + /api/search, /api/suggest proxies
├── build_blog.py       # regenerates the pages and the import data from Markdown
├── ingest.py           # creates the index + bulk backfill
├── config-blog.yaml    # searchd-specific config (index name blog, data directory data-sports-blog)
└── ai/skills/searchd/  # the skill copied into the project by "method B", so later conversations can keep maintaining it
```

A few decisions that stand out immediately:

| Decision | Why this way |
|---|---|
| Standalone `config-blog.yaml` + standalone data directory | Doesn't mix with the other indices in the repo; dropping the index doesn't affect other data |
| `server.js` does both static hosting and `/api/*` proxying | The browser never talks to searchd directly, so the token doesn't leak |
| `build_blog.py` / `ingest.py` kept as scripts | Adding an article no longer requires the AI to rewrite the whole flow |
| The skill copied into `blog/ai/skills/searchd` | Lets the AI still understand this blog project **in later conversations** (long-term maintenance) |
| `启动博客.bat` brings both services up in one click | You can restart them yourself after the session ends, without the AI being online |

![Deployment notes and the startup script](images/cases/case2-2-delivery-summary.png)

What the home page looks like (the row under the search box — "Popular: 蹴鞠 / 世界杯 / 举国体制 / 乒乓球" — is not hard-coded,
it is the candidates the AI got from the `suggest` API):

![Blog home page: search box + popular terms](images/cases/case2-3-blog-home.png)

### Verification data (measured by the AI)

| Check | Result |
|---|---|
| The skill's built-in smoke test | `通过 16 / 失败 0` (v1.0.5 at the time; 19 items since v1.0.6) |
| Index statistics | `docs=15`, `live_docs=15` |
| `q=橄榄` | 1 hit |
| `q=举国体制` | 8 hits |
| `q=世界杯` | 6 hits |
| Highlight | snippets contain `<em>` |
| `q=足` autocomplete | returns candidates such as 「足球 / 足球史 / 足球学校」 |

Home page and search page (the autocomplete dropdown also carries "heat", which is just the `df` returned by the server; the AI uses it directly as the heat display):

![Blog home page + autocomplete dropdown (heat comes from df)](images/cases/case2-4-suggest-hot.png)

![Site search results: 6 hits in total, with several keyword highlights](images/cases/case2-5-search-highlight.png)

This set of numbers says the most: **with a 15-post corpus, "举国体制" hits 8 posts and "世界杯" hits 6** —
for a Chinese technical blog this recall is good enough, and it also shows that Chinese segmentation + field weighting needs no extra tuning at this scale.

![Article reading page (with a table of contents, about 7225 characters)](images/cases/case2-6-article-page.png)

### Reusable takeaways

- **Even a small corpus (<100 docs) is worth putting on searchd**: zero dependencies, a single binary, and less hassle than maintaining SQLite FTS or ES.
- Have the AI generate the **import/rebuild scripts** along the way; that is more reliable than "asking the AI to re-import every time".
- Putting the skill into the project (`.ai/skills/` or `ai/skills/`) is the key to "maintainable long term" —
  in the next conversation the AI still knows how this project uses searchd.
- The one-click startup script (Windows `.bat` / Unix-like `.sh`) has to be in the deliverables, otherwise the user cannot bring the services up after rebooting the machine.

---

## The path both cases share (just follow it)

Both times the request was one sentence, and the AI walked the same path. You can treat it as the "standard AI integration flow":

| Step | What the AI specifically does | What you should check |
|---|---|---|
| ① Read the skill | Reads `SKILL.md` first, then works through `references/` and `recipes/` along the decision tree | Whether it really read them (visible in screenshots/logs) |
| ② Probe the service | Checks `/healthz`, `/v1/indices`, the target index's schema | Whether the version, index name, and fields match expectations |
| ③ Create the index | `PUT /v1/indices/<name>` with a schema (`default_fields` holds only body-text fields) | `GET /v1/indices/<name>` reads the schema back |
| ④ Backfill data | Batched `docs/bulk` (500–2000 per batch) or `ingest.py` | Reconcile `stats.live_docs` against the source file count |
| ⑤ Write the backend | Static hosting + `/api/search`, `/api/suggest` proxies (holds the token, trims fields) | Browser requests never hit searchd directly |
| ⑥ Write the frontend | Debounce, `AbortController`, safe highlight rendering, 10000 pagination fallback, empty state | Searching "税" yields autocomplete, and clicking opens the full text |
| ⑦ Verify | Run `smoke.ps1` (16 checks at the time; 19 since v1.0.6) + sample searches | `通过 16 / 失败 0` + sampled hits match expectations |

Both cases **additionally did self-correction** after ⑦: Case One fixed highlight escaping and XSS, Case Two added the startup script.
This shows that the AI's output still needs one round of "acceptance + correction", rather than being done the moment it is delivered.

---

## Integration checklist (just copy this)

A checklist derived backward from the two cases; tick it in order:

**Deployment**

- [ ] `docker compose up -d` or a binary start; `curl /healthz` returns `status=ok`
- [ ] The version is explicit (`searchd -version` matches `/healthz`)
- [ ] The data directory is standalone (when several projects share one machine, keep each `data.path` separate)
- [ ] If auth is enabled, the token lives only in backend environment variables

**Index**

- [ ] The index name matches the business domain (`blog`/`docs`/`legal`); don't mix several businesses into one index
- [ ] `default_fields` holds only body-text fields (`title`/`content`/`summary`)
- [ ] Enum fields (category, version, author, slug) use `keyword` and do **not** go into `default_fields`
- [ ] Multi-value fields (tags) explicitly set `"multi_value": true`
- [ ] If the analyzer may change later → every `indexed` field needs `stored: true`

**Data**

- [ ] Historical data is backfilled, and `stats.live_docs` matches the source file / business table count
- [ ] All three hooks — publish/edit/delete — are wired (or at least a replayable script such as `ingest.py` exists)
- [ ] Writes are batched at 500–2000 per batch; check `errors[]` for failed rows

**Frontend and backend**

- [ ] The browser only calls its own `/api/*`; searchd is not exposed to the browser directly
- [ ] Highlighting "escape first, then restore `<em>`"
- [ ] Autocomplete debounced + stale responses discarded
- [ ] Pagination `page*size ≤ 10000` has a fallback
- [ ] When search is unavailable the page degrades (empty state/hint, no blank screen)

**Acceptance**

- [ ] `smoke.ps1` → `通过 19 / 失败 0` (19 checks since v1.0.6; 16 before that)
- [ ] Sample 3–5 high-frequency business terms; the hit counts match manual expectations
- [ ] The highlighted snippets contain `<em>`, with no garbled tags/entities
- [ ] After deleting one doc, it is unsearchable immediately

---

## Deviations the AI commonly makes, and how to counter them

Problems that really occurred in the two cases, and the corresponding prevention:

| Deviation | Symptom | Countermeasure |
|---|---|---|
| Assuming ES syntax | Writes `query_string` / `match` DSL | The skill's `SKILL.md` §7 anti-patterns already call this out; running one search at acceptance tells you |
| Handing out `file://` links | The browser blocks it, clicking does nothing | Tell the AI explicitly "the full text must render inside the browser" (this is what Case One did) |
| Highlighting straight into `innerHTML` | XSS / double entity escaping | Use the `renderSnippet` from `recipes/frontend-integration.md` |
| One PUT per doc | 201 docs took half an hour to import | Require `docs/bulk`, 500–2000 per batch |
| Cramming categories into `default_fields` | Ordinary-term searches get polluted by metadata | Check the schema, and keep only body-text fields in `default_fields` |
| Forgetting the restart script | The service is gone when the session ends | Require a one-click startup script (Case Two's `启动博客.bat`) |
| Shipping without verification | "It should be fine by now" | Force a `smoke.ps1` run + sample searches, and give the data |

---

## Operations wrap-up: what to look at in the admin console

Both cases wrapped up with one pass over `/admin` to "confirm the service really is running normally". For day-to-day troubleshooting, look here first.

![Admin console overview: resource usage, disk, index list, schema](images/cases/admin-1-overview.png)

![Admin console index panel: doc count / live docs / segment count / schema field table](images/cases/admin-2-index.png)

![Admin console debug area: doc view, B endpoint position lookup, autocomplete](images/cases/admin-3-debug.png)

Three common judgements:

- **`docs` vs `live_docs`**: if the gap keeps growing → many deletions not yet merged; consider `rebuild` or wait for the background merge.
- **`heap_alloc` and the `next_gc` progress bar**: approaching 100% and triggering GC is normal; if RSS keeps climbing while the heap stays small, it is mostly OS cache.
- **Search debug area**: you can directly verify "where a term hits, whether the positions are right, whether autocomplete has candidates", without writing a script.

---

## When it fits, and when it doesn't

**Both of these scenario types have been proven end to end, so you can follow suit**:

| Scenario | Scale | Notes |
|---|---|---|
| Personal blog / content site | 10–1000 docs | Chinese segmentation + autocomplete + highlighting is enough |
| Knowledge base / docs site / article library | 100–100k | Case One had 201 docs and was no strain at all |
| Admin-panel search | ≤1M | You need to define the fields and the filtering logic yourself |

**Scenarios it does not fit**:

- Needs multiple replicas, high availability, horizontal scaling → switch to Elasticsearch/OpenSearch
- Needs SQL-style aggregate reports, vector search, numeric range filtering → outside its capabilities;
  tag/category Top-N and grouped statistics are now covered by v1.0.6's `/tags/top` and `/facets` (see the appendix at the end)
- Needs to page to the 100,000th result → deep pagination tops out at 10000; switch to a cursor-based scheme
- Several machines sharing one data directory → single machine, single instance; one data directory can only back one process

---

## Appendix: after v1.0.6, site-wide Top-20 tags no longer need self-aggregation

This case exposed the gap early: **searchd had no site-wide tag summary endpoint**, so category pages / tag clouds
could only be put together by the site backend walking every article and counting for itself. The conclusion at the time was:

> searchd v1.0.5 had only per-document tags and extraction endpoints, with no site-wide tag aggregation / Top-N / facet / grouped statistics;
> `/search` also returned only hits and highlights, so "the site's top 20 category tags" could only be aggregated by the site itself.

v1.0.6 closes that gap: one request now returns it, and the metric definition is fixed by the server:

```bash
# The site's top 20 tags (default field=auto_tags; use &field=tags for business tags)
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count","docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

- **Metric**: `count` = number of live documents containing that tag (not term frequency); count desc, ties by tag lexicographic order;
  `ratio = count/docs`. Clients no longer need to sort or reconcile on their own.
- **Category pages**: `/facets?fields=tags,category` gives site-wide facets;
  `/facets?fields=tags&group_by=category` gives "the document count per category + the group's top tags".
- **Prerequisite**: tag/category fields must be `keyword`; `auto_tags` is `index:false` by default, so aggregation uses a full scan
  (`source=scan`); large sites can set `auto_tags.index: true` or build their own keyword tag field to use the fast posting path.

---

## Appendix: the raw material used in the cases

If you want to do it exactly like the cases, follow this order:

1. Deploy: `docker compose up -d` (or `./searchd -config config.yaml`), then confirm `/healthz`
2. Install the skill: `Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"` (or copy it into the project's `ai/skills/`)
3. Run the smoke test once: `powershell -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888` → 19/19 (since v1.0.6)
4. Tell the AI clearly: your article directory + the target outcome + the service address (see the two original quotes above)
5. Acceptance: reconcile `stats.live_docs` + sample searches + highlight checks + deleted docs are invisible
6. Wrap-up: check `/admin`, and put the startup script and the import script into the deliverables

> Related docs: README's [§0 Let the AI connect search to your project](../README.en.md#0-让-ai-帮你的项目接上搜索推荐) ｜
> developer integration guide [INTEGRATION-GUIDE.md](INTEGRATION-GUIDE.en.md) ｜
> skill entry [SKILL.md](../skill/searchd/SKILL.en.md)

The project repository and the skill directory used in these cases:

![The searchd repository home page and the skill directory](images/cases/github-repo.png)

> Image note: all screenshots in this document come from real conversations and run results, and are distributed with the repository under `docs/images/cases/`
> (scaled proportionally to 1100px and palette-compressed; for the original size, see your local screenshots).
