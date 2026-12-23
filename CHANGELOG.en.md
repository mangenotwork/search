# Changelog

> 🌐 [中文](CHANGELOG.md) | **English**

## v1.0.6 — 2026-12-23

Added **whole-index tag aggregation / Top-N tags / facets / grouped statistics** for category pages, tag clouds and the
sidebar "popular tags" widget: such needs no longer force the site backend to walk documents or scan the index itself —
searchd returns the statistics directly.

### New endpoints

- `GET /v1/indices/{name}/tags/top`: whole-index Top-N tags.
  Parameters `field` (default `auto_tags`), `size` (default 20, 1..200), `min_count` (default 1),
  `sort` (`count` by default / `term`). The response carries `docs`, `total_terms`, `items[].{term,count,ratio}`,
  `order_by`, `source`, `partial`, `cache_hit`, `took_ms`.
- `GET /v1/indices/{name}/facets`: generic facets and grouped statistics.
  Parameters `fields` (required, at most 8), `size` (default 10 per field/group, 1..200), `min_count`,
  `group_by`, `group_size` (default 20, 1..200). Without `group_by` it returns a `facets` object;
  with `group_by` it returns `groups[]` (each group holding `value/count/facets`) plus `total_groups`.

**Ranking contract (fixed, so every site counts the same way)**:

- `count` = **number of live documents containing that value** (document frequency), not term frequency/occurrences;
  a repeated value inside one document counts once, and deleted documents are excluded.
- `count` descending; equal `count` sorted by value ascending (reproducible); `ratio = count/docs`
  (for grouped facets the denominator of the group's `ratio` is the group's document count).
- `total_terms` / `total_groups` are the post-filter candidate totals and are not affected by `size` / `group_size` truncation.

### Engine and configuration

- Added `internal/facet` (pure functions: Top-N / group ordering and truncation, deterministic tie-break) and
  `internal/engine/facet.go` (the aggregation implementation).
- Two counting paths: when the field is `indexed:true` and there is no grouping, take the posting fast path
  (per-term postings + live-bit counting, `source=index`); when the field is not in the postings or `group_by`
  co-occurrence is required, take a full-index raw-text scan (`source=scan`, O(N)).
- Aggregation field rules: must be `analyzer:"keyword"`; without grouping it must be `stored:true` or indexed;
  with grouping all participating fields and the group field must be `stored:true`.
- Result cache: added `facets.cache_seconds` (default 30) and `facets.max_scan_docs` (default 0 = unlimited).
  The cache expires on "write generation + TTL": any upsert/delete/rebuild invalidates old results immediately;
  results truncated by `max_scan_docs` are not cached, and the response is marked `partial=true`.

### Tests and self-check

- Added `internal/facet` unit tests, engine aggregation tests (fast path/scan path agreement, delete exclusion,
  duplicate-value dedupe, grouping, cache invalidation, truncation, validation) and HTTP API tests
  (including cache, URL encoding and 400 branches).
- `cmd/apicheck` adds an **M. Tag aggregation** group (11 cases on an independent scratch index `apicheck-facet`,
  cleaned up afterwards).
- `skill/searchd/scripts/smoke.ps1` adds 3 tag-aggregation checks (16 → **19** in total); the scratch index's
  `tags`/`category` fields are now `keyword`.

### Docs and skill (Chinese and English in sync)

- `skill/searchd`: `SKILL.md` gains the tag-aggregation mental model, hard constraints and verification items;
  `references/api.md` adds §3.5 aggregation endpoints; `references/schema-and-analysis.md`,
  `recipes/blog-search.md`, `references/troubleshooting.md`, `references/ops-and-config.md` and
  `scripts/smoke.ps1` are updated in step.
- Repository docs: `README.md`, `DESIGN.md`, `REQUIREMENTS.md`, `TASKS.md`, `docs/INTEGRATION-GUIDE.md`,
  `docs/CASES-ai-integration.md`, `docs/TESTCASES-it-articles.md`, `TODO_List.md`.

### Version

- The code default version, `Dockerfile` and `docker-compose.yml` are unified at `v1.0.6`;
  `/healthz` and the root path return `v1.0.6`.

### Compatibility

- Purely additive endpoints; existing endpoints/responses are unchanged, and existing data and config need no migration.
- Tags already indexed with the `zh` analyzer cannot be aggregated (the request returns 400): switch the tag/category
  fields to `keyword` and rebuild, or add separate keyword fields.
- `auto_tags.index` is still `false` by default: aggregation defaults to `source=scan`; for the posting fast path set it
  to `true` and, for existing data, run `tags/recompute` once or rebuild.

## v1.0.5 — 2026-12-17

Added the **AI integration case-study document**: [docs/CASES-ai-integration.md](docs/CASES-ai-integration.en.md)

- Case one: a library of 201 legal-popular-science articles → a web reading site with autocomplete/highlight/pagination/version filtering
  (the AI read all 12 skill files before starting; reconciled `live_docs=201`; fixed two hidden issues: XSS and double escaping of entities)
- Case two: 15 sports-civilization-history blog posts → site built from scratch + searchd deployed + bulk import + frontend
  (`docs=15`; `q=举国体制` returned 8 hits; `q=世界杯` returned 6; smoke 16/16; includes build_blog.py / ingest.py / a one-shot startup script)
- Contains: the reusable prompt text verbatim, deployment shape, verification criteria, the AI's seven-step execution path, an integration checklist,
  a table of common AI deviations and countermeasures, how to use the admin console's three screenshots, and where it applies and where it does not
- 15 real screenshots live in `docs/images/cases/` (uniformly scaled to 1100px + palette compression, about 1.7 MB in total)
- Entry points: README §0 "see real cases", the start of the integration guide, skill/README.md

### Added: one-shot install scripts (closing the skill's deployment gap)

Previously the skill only had scattered "deployment shape" commands, with no install/deploy capability. This release adds it:

- `skill/searchd/scripts/install.ps1` (Windows) / `install.sh` (Linux/macOS): four modes
  `go` (build from source) / `binary` (prebuilt binary) / `docker` / `compose`, automatically doing
  port preflight → directory preparation → fetch binary/image → **generate config.yaml** → start → `/healthz` self-check → print integration information;
  supports `-Port` / `-Bind` / `-WithToken` (random token) / `-Force` / `-NoStart` / `-WaitSeconds`;
  if an instance already listens on the port it is detected and returned directly, without deploying again; on failure it prints the tail of the container or process log plus common causes.
- `skill/searchd/recipes/install-and-deploy.md`: the AI-facing deployment recipe (mode selection, parameter table, what the script does,
  a per-item explanation of the generated config, post-deploy verification, the three manual paths, the three container constraints, failure troubleshooting, upgrade/multi-instance/uninstall).
- SKILL.md adds §0.5 "Not deployed yet?" and a decision-tree row; ops-and-config corrects the container data directory since v1.0.2 to
  `/opt/searchd/data` (the old doc still said `/data`, and the version number was outdated).

Actually measured (Windows): go mode builds and starts → `/healthz` 200, write/read doc includes `auto_tags`; binary mode preparation and repeated execution (config retained);
  `-WithToken` after generating a token gives `401/200/200` (no token / Bearer / X-API-Token), with `/admin` 200;
  already-running detection exits 0; docker/compose without Docker reports a clear failure plus an alternative.
  `install.sh` passes a bash syntax check, `--help`, and `--mode binary --no-start` generating a config (there is no Linux environment on this machine, so no start-up test was done).

### Bilingual documentation (all documents)

All 22 documents now ship an English edition (`X.en.md` beside the Chinese original); Chinese stays the default:

- Every Chinese doc starts with `> 🌐 **中文** | [English](X.en.md)`; every English doc starts with `> 🌐 [中文](X.md) | **English**`.
- `README.md` links to the English entry point (`README.en.md`) and has a section 9 documentation matrix; `README.en.md` carries the same matrix.
- Coverage: README, REQUIREMENTS, DESIGN, TASKS, TODO_List, CHANGELOG, docs/INTEGRATION-GUIDE, docs/CASES-ai-integration, docs/TESTCASES-it-articles, bench/RESULTS, plus every skill file (SKILL, README, 6 references, 4 recipes).
- Links inside English docs point at the English counterpart when one exists, otherwise at the Chinese original.
- Only prose is translated: code blocks, commands, JSON/YAML, field names, paths, URLs, version numbers, numbers and screenshots are preserved verbatim.
- `SKILL.md`'s frontmatter `description` gained an English sentence so English prompts also trigger the skill; SKILL.en.md deliberately has no frontmatter so it is not registered as a second skill.

Scale: 7,506 Chinese lines / 7,530 English lines across 22 pairs, none missing.
### Version numbers unified to v1.0.5

All version references across the project are aligned to `v1.0.5` (previously the code reported v1.0.4 while the CHANGELOG already said v1.0.5, which was inconsistent):

- Code default: `pkg/version.Version = "v1.0.5"` (it reports that version even when ldflags are not injected)
- Build: `Dockerfile`'s `ARG VERSION=v1.0.5`; the default image tag in `docker-compose.yml` is `v1.0.5`
- Repo front page: the version line of `README.md`
- Doc examples (all representing "current service output"): the healthz/doc version in `docs/INTEGRATION-GUIDE.md`,
  the healthz and root-path echo in `docs/TESTCASES-it-articles.md`, "current version" in `docs/CASES-ai-integration.md`,
  the expected healthz value in `skill/searchd/SKILL.md`, the healthz/root path/admin console version in `references/api.md`,
  the `-version` output in `references/ops-and-config.md`, the healthz example in `recipes/install-and-deploy.md`
- git tag `v1.0.5`

> Functional statements ("auto tags since v1.0.4", "container data directory changed to /opt/searchd/data since v1.0.2") keep the original version numbers,
> because those are the **versions that introduced the feature**, not the current version. The same applies to v1.0.1 in the case screenshots (historical record).

## v1.0.4 — 2026-12-17

**Added automatic extraction and categorization tags**: at write time, "the few most reasonable tags" are automatically extracted from the body text and written to a derived field.
Configurable switch, **on by default**.

### Added

- **Automatic tagging at write time**: after a `PUT/bulk` write, `GET doc`'s `fields` carries an extra `auto_tags`
  (e.g. `["倒排","索引","检索"]`). The algorithm is a TF-IDF variant: `tf saturation × idf × title boost (default 2x)`.
  - `keyword` fields are skipped (categories/status/business tags do not participate), so enum values are not treated as keywords.
  - **Adjacent Chinese characters are merged into bigrams** (`泛`+`型`→`泛型`): when the Chinese dictionary does not contain the word, its single characters are filtered out, and the merge rescues it.
  - Noise reduction: stopwords, single characters, and pure numbers/symbols are filtered; a term's frequency in this doc must be ≥ `min_tf` (default 2; words hit in the title are relaxed to 1).
  - **idf uses the current full-index df** (TTL cache `df_cache_seconds`), so tags keep changing as the corpus evolves.
- **Three endpoints**
  - `GET /v1/indices/{name}/docs/{key}/tags?size=N` real-time tags (computed against the current corpus each time, not persisted)
  - `POST /v1/indices/{name}/tags/extract` extract tags from arbitrary text (you can estimate even before the doc is indexed)
  - `POST /v1/indices/{name}/tags/recompute` recompute the persisted tags (equivalent to an online rebuild)
- **Config section `auto_tags:`**: `enabled` (default true), `size` (5), `field` (auto_tags), `index` (false),
  `min_df`, `min_tf`, `title_fields`, `title_boost`, `min_runes`, `max_runes`, `stopwords`, `df_cache_seconds`.
- **`auto_tags.index` defaults to false**: store only, do not search; it takes no space in the inverted index and does not affect search or autocomplete;
  once set to true you can filter with `+auto_tags:term` (after the change you need `tags/recompute` so old tags enter the inverted index).
- Indices that are not `dynamic` and do not declare the field **skip** automatic tagging; the schema is never changed on its own.

### Compatibility

- With no config, `enabled: true` (on by default per the requirement). `auto_tags.enabled: false` turns it off completely,
  with behavior back to v1.0.3 (no derived field produced).
- `rebuild` and `tags/recompute` **re-extract** tags from the current corpus, so the persisted tags can be refreshed.
- New package `internal/autotag` (pure functions, independently testable); on the engine side `internal/engine/autotag.go` handles
  term-frequency statistics, the df snapshot cache, and derived-field injection.

### Tests

- `internal/autotag`: 11 cases (ordering, filtering, relaxation for a small corpus, stable ordering, title boost, down-weighting at high df,
  stopword merging, over-long terms, mixed scripts, empty input, `size` cap).
- `internal/engine`: 5 cases (derived-field generation, turning the switch off, tags changing dynamically with the corpus, `auto_tags.index` filtering taking effect, the field still present after recompute with the body unchanged).
- `internal/httpsvc`: 4 cases (real-time tags endpoint, arbitrary-text extraction, derived field visible after a write, recompute endpoint).

### Docs

- README adds "2.6 Automatic tags" + config table + API table.
- Integration guide §4.6 "Automatic tags": how they are computed, why they are dynamic, the three ways to consume them, configuration, how to enable tag filtering, integration advice.
- The skill's `api.md` (three endpoints), `ops-and-config.md` (config section), `schema-and-analysis.md` (derived field note),
  and `SKILL.md` (mental model + decision tree + hard constraint no. 11) were updated in step.
- **README structure reorganized**: "Quick start with the AI skill" was moved up to **§0** as the flagship path
  (three-step integration / phrases you can say / what the AI will produce / why it is trustworthy / comparison of the two integration modes), while manual integration now starts at §1.

## v1.0.3 — 2026-12-17

**Support automatic handling of HTML in the body text**: at write time, HTML is stripped down to plain text per field configuration, for rich-text/CMS/crawler bodies.

### Added

- **Field-level switch**: the schema gains `"html": true`. That field is cleaned before writing:
  - Remove `<script>` / `<style>` and their contents (script content cannot be searched and does not reach summaries)
  - Remove HTML comments
  - Block-level tags (`<p>`/`<div>`/`<br>`/`<h1>`/`<li>`…) are replaced with a space, and inline tags (`<b>`/`<a>`/`<span>`…) are removed directly
  - Decode common entities (`&amp;` `&lt;` `&gt;` `&quot;` `&#39;` `&nbsp;` `&mdash;` and the numeric entities `&#123;`/`&#x4F60;`)
  - Collapse runs of whitespace (newlines/tabs/multiple spaces → a single space)
  - Angle brackets that are not tags, such as `a < b` and `<3`, are kept as-is so body text is not swallowed by mistake
- **Global switch**: `data.strip_html: true` applies to all searchable non-`keyword` fields (field level wins).
- **Cleaning happens before analysis**: the inverted index, the stored original, `matches` positions, and highlight snippets are all based on plain text,
  so tags never enter the inverted index, highlighting never cuts through the middle of `</p>`, and `GET doc` returns clean text.
- New package `internal/htmlstrip`: a single-pass linear-scan state machine, with no HTML parsing dependency introduced.

### Compatibility and defaults

- **Off by default** (`html` defaults to false, `strip_html` defaults to false); existing indices and write behavior are unchanged.
- The schema's `html` field uses `omitempty`, so old manifests load directly.
- The index manifest records `html`, and a rebuild (`POST /rebuild`) follows the same cleaning rules; cleaning already-clean plain text is idempotent.

### Tests

- `internal/htmlstrip`: 24 assertions covering basic tags, script/style, comments, entities (including decimal/hex), whitespace collapsing, unclosed tags, a real full-page HTML document, preservation of Chinese punctuation, and the no-tag fast path.
- `internal/engine`: field-level cleaning, global switch, no cleaning by default, per-value cleaning for multi-value, plain text unchanged after rebuild,
  body words searchable while script content is not, positions based on plain text.
- `internal/httpsvc`: the schema `html` attribute is passed through and read back, `GET doc` returns plain text after a write, search hit behavior, off by default.

### Docs

- README adds "2.5 Automatic cleaning of HTML body text"; the config table gains `data.strip_html`.
- Integration guide §3.1 gains the `html` field attribute, and §3.3 was rewritten as "the server can clean automatically + keep the original-text field".
- The skill's schema/api/ops references were updated in step.
- One doc error fixed along the way: the value of `fields` is not "always an array"; it is actually **a single string for one value and an array for multiple values**.

## v1.0.2 — 2026-12-17

Small iteration: key encoding on the write path, the Docker data-directory convention, compose deployment, admin console theme, docs gaining a project introduction.

### Fixes and enhancements

1. **The write path accepts encoded keys, and hierarchical keys containing `/` are supported**
   - Doc routes changed to the `{key...}` wildcard: `PUT/GET/DELETE /v1/indices/{name}/docs/{key}` supports keys such as `2026/12/post-1`.
   - The server **decodes once** following Go path semantics to obtain the original key: Chinese, spaces, `#`, and `%` can all be written and read correctly.
   - An empty key (`PUT /docs/`) explicitly returns **400** (previously it fell through the wildcard to key="").
   - The B endpoint (`/docs/{key}/terms`) keeps a single-segment key and **is not stolen by the wildcard route** (a dedicated test pins this down).
   - Docs and the skill make it explicit: **encoding is still the client's job** (`encodeURIComponent` / `url.PathEscape`).

2. **Docker data directory standardized**
   - The data directory changed from `/data` to **`/opt/searchd/data`** (the `VOLUME`, `config.docker.yaml`'s `data.path`, and the README agree).
   - The working directory is `WORKDIR /opt/searchd`, and the config stays at `/etc/searchd/config.yaml`.

3. **Added `docker-compose.yml`**
   - One command `docker compose up -d`; the port, image tag, and timezone can be overridden by environment variables.
   - Volume `searchd-data` → `/opt/searchd/data`; built-in healthcheck and `restart: unless-stopped`.
   - The comments show how to mount a custom config and set resource limits.

4. **Admin console supports a light theme**
   - A "light / dark" toggle at the top right; the choice is persisted to `localStorage`.
   - On first open it follows the system `prefers-color-scheme`.
   - All hard-coded colors were collected into CSS variables, both themes (dark/light) are fully defined, and the highlight background color is distinguished too.

5. **Integration guide gains a "What is this" chapter**
   - New §0 before §1: a one-sentence positioning, what it is (12 capabilities), what it is not (8 boundaries), when to use it and when not to.
   - The "what it is not" part of the old §2 was merged into §0 to avoid duplication.

### Tests

- Added `internal/httpsvc/dockey_test.go`: encoding/decoding round-trips for Chinese keys, spaces, `%`, `#`; read/write/delete of hierarchical keys containing `/`; the terms route not being preempted by the wildcard; empty key → 400.
- Added `TestAdminThemeSupport`: light-theme variables, the toggle button, `prefers-color-scheme`, the persistence key is present, and the button is bound by the script.
- The existing 88 `cmd/apicheck` cases and the 16-item skill smoke script all pass on regression.

## v1.0.1 — 2026-12-16

Added a **web admin console**: open `http://<host>:<port>/admin` in a browser to debug queries and inspect data and resource usage.
Single inlined file (`go:embed`), no external dependencies, works offline.

### Added

- **Admin console page** `GET /admin` (exempt from auth; the page itself carries no data)
  - **Resource usage**: heap_alloc / heap_inuse / heap_sys / sys, GC count and time since the last GC, goroutines,
    plus a `heap_alloc / next_gc` progress bar (shows at a glance how close the next GC is).
  - **Disk usage**: total size of the data directory, per-index "total / segment / WAL / original text / inverted index / segment count",
    and segment-level detail (segment directory, doc count, live count, size).
  - **Runtime**: Go version, NumCPU/GOMAXPROCS, GC count, GOGC and GOMEMLIMIT.
  - **Index view**: schema table (field id / searchable / stored / positions / multi-value / weight / analyzer), stats, segment list, raw JSON.
  - **Search debugging**: query syntax, fields, sort, pagination, highlight/positions/original text, hl_fields, w_order/w_time overrides;
    the results area shows the score, key, highlight snippets, and the number of `matches`, together with the full raw JSON.
  - **Doc inspection**: read the stored fields of a key (supports `include_fields`).
  - **Position lookup**: query `matches` by key + terms (the B endpoint).
  - **Autocomplete debugging**: q/size/type/fields, showing each candidate's df and the fields it hit.
  - **Ops actions**: rebuild the index, rebuild the autocomplete index (with confirmation).
- **Overview endpoint** `GET /admin/api/overview` (**token-protected**): version, uptime, memory, runtime,
  disk (including segment-level detail), index list, whether auth is enabled.
- engine gains `SystemStats()`: scans directories to compute disk usage (data directory / index / segment / original-text block / inverted index),
  and collects runtime and memory metrics.

### Changed

- `/admin` was added to the auth exemption scope (static page only); `/admin/api/*` and `/v1/*` still require a token.
  After a token is entered at the top right of the page it is saved in browser `localStorage`, and frontend requests carry `Authorization` automatically.
- The admin console refreshes the overview every 15 seconds (read-only endpoints, very light load).

### Tests

- `internal/httpsvc/admin_test.go`: page reachability and the key sections, the overview field structure,
  "the static page is exempt but the API rejects requests without a token", disk usage growing after a write plus segment flush, correct segment stats,
  plus a static check that every element id referenced by the frontend script exists (so a typo in the single-file UI cannot leave a click doing nothing).

## v1.0.0 — 2026-12-15

First official release. Positioning: **a lightweight single-node inverted-index search service** (an HTTP service, not a library), targeting data sets of up to about 1 million docs.

### Features

- **Index management**: dynamic fields, schema read-back, deletion, `rebuild` (online rebuild; searchable and writable during the rebuild).
- **Doc writes**: overwrite/read/delete by `key` (idempotent delete), NDJSON `bulk` (gzip supported, bad-line isolation, `delete` lines).
- **Retrieval**: mixed syntax `term` / `+must` / `-exclude` / `field:term` / `"phrase"` (AND approximation); `fields`, `sort` (score/rel/time/order/freq), `page/size` (deep pagination cap 10000), `w_rel/w_order/w_time`, `k1/b` overrides.
- **Scoring**: field-weighted BM25 + business score (`order_int` normalization + time half-life), computed in two stages.
- **Positions and highlighting**: `positions=true` returns `matches` (term/field/value_index/positions); server-side `<em>` highlighting, multi-value fields returned as an array per value, original text HTML-escaped.
- **Multi-value fields**: multiple values in the same field enter the index, and `position_gap` prevents cross-value false matches.
- **Autocomplete**: term prefix + full pinyin + initials, returning `df`, the hit fields, and `matched_by`; `type` forces a mode, `fields` filters, `refresh_interval` auto-refresh and manual `reload`.
- **Security**: static token (`Bearer` / `X-API-Token`, constant-time comparison), per-client-IP token-bucket rate limiting (429 + `Retry-After`), `/healthz` exempt from auth.
- **Ops**: `/healthz`, `/stats` (with heap metrics), slow-query log (configurable threshold), optional pprof, `runtime.gc_percent/memory_limit_mb` runtime parameters, `snapshot`/`restore` CLI, `verify` segment check, `-version`.

### Index structure (aligned with Lucene)

Immutable segments + segment-local `docId`/`docBase`, merge with renumbering; a per-field inverted index `(term, fieldId)`; term dictionary with front-coded blocks + block index;
postings as FOR bit-packed blocks + single-level block skip + block-level `maxTF` impacts; norms as a separate `uint16` array;
positions as `(valueIdx, ordinal, startRune)`; WAL + memtable + tombstones + tiered merge + atomic manifest switch.

### Measured (1M docs, 11th-gen i5 on this machine)

| Metric | Result |
|---|---|
| Write throughput | 2,952 docs/s (requirement ≥1,000) |
| Index size | 438.9 MB original → 478 MB (1.09×, requirement ≤2×) |
| Single common term P99 | 18.58 ms (requirement ≤20 ms) |
| 3 terms + highlight P99 | 24.86 ms (requirement ≤50 ms) |
| Index resident memory | RSS 265 MB (requirement ≤2 GB) |
| Cold-start first query | 20.7 ms (1,511 ms before the fix) |
| Autocomplete over 1M terms | build 1.65 s, memory ~310 MB, P99 0.5–4.1 ms |

Detailed data and measurement method: `bench/RESULTS.md`.

### Known limitations

- Single-node, no replicas and no sharding; no cross-process lock (only one instance should run per data directory).
- `block-max WAND` not implemented (T3.8 deferred); the execution path is bitmap + score array + top-K heap; the measured latency threshold is already met.
- Phrase queries are an "AND within the same clause" approximation and do not check adjacency.
- The deep-pagination cap is 10000, with no `search_after`.
- Admin UI, query result cache, synonyms, and wildcard queries are not implemented (P2).

### In this release

- The `pkg/version` default version is set to `v1.0.0` (it reports that version even when ldflags are not injected).
- Docker build defaults to `ARG VERSION=v1.0.0`.
- Tagged `v1.0.0`.
