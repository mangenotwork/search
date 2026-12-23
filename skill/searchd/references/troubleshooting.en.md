# Troubleshooting Guide

> 🌐 [中文](troubleshooting.md) | **English**

Look things up as "symptom → likely cause → action". Run the connectivity checks first, then match below.

```bash
curl -s http://127.0.0.1:18888/healthz
curl -s http://127.0.0.1:18888/v1/indices
```

---

## A. Cannot connect / every request fails

| Symptom | Cause | Action |
|---|---|---|
| `connection refused` | Service not running / wrong port | Confirm the process is up; check `server.addr` in `config.yaml` |
| `i/o timeout` | Wrong address, firewall, container port not mapped | Confirm `host:port`; in a container check the `-p` mapping |
| Health check 503 + `disk_writable:false` | Data directory not writable (permissions/disk full) | Fix permissions or change `data.path` |
| All requests 401 | The service enabled a token and the client didn't send it | Add `Authorization: Bearer` or `X-API-Token` |
| Lots of 429 | Rate limit triggered | Follow `Retry-After` and back off; or raise `rate_limit_qps` |

## B. Expected results not found

Investigate in order (**don't start by changing the analyzer**):

1. **Did the docs get written**: `GET /v1/indices/<name>/stats` to check `docs`/`live_docs`.
2. **Is the field indexed**: `GET /v1/indices/<name>` and look for `index:true` on that field in the schema.
3. **Is the field within the search scope**: `q` searches only `default_fields` by default.
   Add `fields=title,content` or an explicit `field:词` and try again.
4. **Was the term split by the analyzer**: Chinese segmentation depends on the dictionary — out-of-dictionary words degrade to single characters (`泛型` → `泛`+`型`), and compound phrases get split (`电力负荷预测` → `电力`/`负荷`/`预测`). Try a single character (`泛`); if it hits,
   it is an analysis-granularity issue, not an indexing issue.
5. **Is it being excluded**: do `-词` / `+词` combinations filter it out.
6. **Was the doc overwritten by an update**: after an overwrite with the same key the old content is immediately invisible — check whether the key is duplicated.
7. **Was it deleted**: `GET .../docs/<key>` returning 404 means it is gone.

```bash
# Narrow it down step by step
curl -s ".../search?q=%E6%B3%9B&fields=title,content"     # single character + explicit fields
curl -s ".../search?q=%E6%B3%9B&with_fields=true"          # see which docs matched
```

## C. Error code reference

| code | Typical msg | Cause | Action |
|---|---|---|---|
| 400 | `参数不合法: 未知字段: xxx` | `q` references a field that does not exist / is not indexed | Use a field name with `indexed:true` in the schema |
| 400 | `参数不合法: 深分页超出限制：from+size ≤ 10000` | Paginating too deep | Reduce page/size, or switch to a cursor approach |
| 400 | `查询过长` / `查询不能为空` | `q` is empty or exceeds 1024 bytes | Validate the input, cap the length on the frontend |
| 400 | `字段 subtitle 不允许多值` | An array was sent for a field with `multi_value:false` | Send a single value, or change the schema |
| 400 | `analyzer 不可用` | An unsupported analyzer was written at index creation | Use `zh`/`en`/`keyword` |
| 400 | `字段 xxx 未存储，无法重建（需 stored=true）` | `rebuild` needs the stored original text | Set all indexed fields to stored before rebuilding |
| 400 | `聚合字段 xxx 必须是 keyword 分析器` | Aggregation only supports keyword fields | Change the tag/category field to `analyzer:"keyword"` and rebuild, or create a separate keyword field |
| 400 | `字段 xxx 必须 stored=true 才能聚合` | The field is not in the inverted index and its raw text is not stored | Set `stored:true`, or make the field `indexed:true` so it takes the fast inverted-index path |
| 400 | `size 取值 1..200` / `group_size 取值 1..200` / `sort 仅支持 count / term` | Aggregation parameter out of range or misspelled | Fix it per the API reference; `size` here is not the search cap of 100 |
| 404 | `索引不存在` | Misspelled index name / never created / deleted | `GET /v1/indices` to confirm |
| 404 | `文档不存在` | Key does not exist or was deleted | Check the key |
| 404 | `接口不存在: /v1/xxx` | Misspelled path | Compare against the API reference |
| 409 | Conflict | An index with the same name was created twice | Reuse the existing index or pick a new name |
| 413 | — | Body exceeds `max_body_bytes` | Split into batches or raise the limit |
| 504 | `查询超时` | Query exceeded `query_timeout` | Narrow the query, add a `size` limit, raise the timeout |
| 500 | `内部错误` | Server-side exception | Check the service logs; if custom fields/unusual input caused it, record it and report back |

## D. Highlight looks wrong

| Symptom | Cause | Action |
|---|---|---|
| `highlight` missing | `highlight=true` was not passed, or the field has no hits | Pass the parameter; use `positions=true` to confirm the hit fields |
| Only part of it is highlighted | `hl_fields` restricts the fields; or `hl_size` is too small | Remove `hl_fields` / raise `hl_size` |
| A multi-value field returns an array you don't know how to render | By design: multi-values are returned as an array by value | Render each array element on the frontend |
| You see `\u003cem\u003e` | That is JSON escaping; after parsing it is `<em>` | `JSON.parse` first, then render |
| HTML tags appear inside highlight fragments | The original text is HTML (uncleaned body was written) | Convert the body to plain text before writing |

## E. Positions (B endpoint) return nothing

| Symptom | Cause | Action |
|---|---|---|
| `matches: []` | The `term` used is not a post-analysis term (e.g. `泛型` was sent while the dictionary holds `泛`) | Use a single character/an actual term; or probe with `suggest` first |
| 400 | The `terms` parameter is missing | Pass `terms=` |
| 404 | Key does not exist | Confirm the key |
| Empty after field filtering | `fields` restricts to fields not containing that term | Remove `fields` and try again |

## F. Autocomplete has no candidates

| Symptom | Cause | Action |
|---|---|---|
| Always empty | The prefix is not a prefix of a dictionary term (Chinese gets segmented) | Use a shorter prefix (the first character) |
| New terms don't show up | The autocomplete index was not rebuilt | `POST /suggest/reload`, or wait for `refresh_interval` |
| `pinyin_available:false` | Pinyin disabled / degraded due to memory | Check `suggest.pinyin`, `suggest.memory_bytes` |
| `truncated:true` | Too many nodes match the prefix | Type one more character; or raise `max_visit_nodes` |
| `mode:fallback` | The prefix tree is unavailable | Raise `suggest.memory_bytes` |

## G. Performance problems

| Symptom | Cause | Action |
|---|---|---|
| Single query slow (tens of ms+) | Very high df on common terms, many segments, cold cache | Check `slow_query` logs; confirm `search.warmup_terms`, `postings_cache_blocks` are in effect |
| First query especially slow (seconds) | Cold start: dictionary load + cold disk reads | Analyzers are loaded synchronously at startup; confirm `warmup_terms > 0` and wait until the service is ready before load testing |
| Writes get slower and slower | GC pressure / too many segments / merges can't keep up | Check GC and segment counts in `/admin/api/overview`; tune `segment_docs`, `merge_max_docs` |
| bulk times out | Batch too large / `memory_limit_mb` too low | Reduce the batch size; set `memory_limit_mb` to 0 or ≥ 1.5× the live heap |
| RSS is high but the heap is small | Reserved virtual memory (normal for Go) | Look at `heap_alloc_mb`, not just RSS |
| Query P99 jitter | Cold OS page cache, background merges | Warm up, rebuild off-peak; if needed add `runtime.free_os_memory_seconds` |

## H. Write anomalies

| Symptom | Cause | Action |
|---|---|---|
| `failed>0` but overall 200 | Some lines in the bulk are invalid | Look at `line`/`msg` in `errors[]` and fix that line |
| Writes return 200 but nothing can be searched | Field `indexed:false`, or the field is outside the search scope | Check the schema and `fields` |
| Old content is still searchable after an overwrite | A different key was used | Keys must be stable (use the business primary key) |
| After many deletes docs is far greater than live_docs | Not merged | Wait for background merging, or `rebuild` |
| Writing a CJK key returns 404 | The key was not encoded in the URL | Run `encodeURIComponent` / `url.PathEscape` on the key |

## I. Tag aggregation (`/tags/top`, `/facets`)

| Symptom | Cause | Action |
|---|---|---|
| `items: []` even though tags definitely exist | The field has no value / `auto_tags` is disabled / the index is empty | Check whether `GET doc` has that field; confirm `docs>0` |
| `count` is smaller than expected | The metric is **document count**, not term frequency: a repeated value in one document counts once; deleted docs are excluded | Use `tf` if you need term frequency; don't treat `count` as occurrences |
| `source=scan` and slow | The field is not in the inverted index, so it falls back to a whole-index raw-text scan O(N) | Give the tag/category field a `keyword` inverted index (`auto_tags.index: true` or a dedicated field) |
| `partial=true` | The `facets.max_scan_docs` truncation was hit | Raise it or set it to 0; or make the field use the inverted index |
| Aggregated values are split into single characters/words | The field uses `zh` instead of `keyword` | Use a `keyword` field (already-ingested data must be rebuilt/re-ingested) |
| `cache_hit` stays true but the data looks stale | Normal reuse within the 30-second TTL; a write should invalidate it | Confirm the write really succeeded (`code=0`); multiple cross-process instances do not share a cache |
| Grouped results are slow/numerous | `group_by` always scans the whole index; the grouping field has high cardinality | Use a low-cardinality field (`category`), not `tags` itself as `group_by` |

## J. Version and deployment mismatch

```bash
searchd -version                 # binary version
curl -s .../healthz              # version of the running process
```

If the two differ → you deployed an old binary, or you started a different instance (port/container).

## K. Collect information before reporting

For a 500 or a tricky issue, attaching this information gets it diagnosed quickly:

1. `searchd -version`
2. `curl -s .../healthz`
3. The full URL of the failing request and its `request_id` (it is in the response body)
4. Log records with the same `request_id` (or the `msg=slow_query` lines)
5. `GET /v1/indices/<name>` (schema + stats)
6. `GET /admin/api/overview` (resources and segments)
