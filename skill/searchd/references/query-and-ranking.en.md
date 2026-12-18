# Query syntax, sorting, and highlighting

> 🌐 [中文](query-and-ranking.md) | **English**

## 1. Query syntax (the `q` parameter)

searchd has only one query syntax, all written in `q`; there is **no** ES DSL.

| Form | Meaning | Example |
|---|---|---|
| `term` | Plain term (several separated by spaces = OR semantics, scores are summed) | `q=泛型 约束` |
| `+term` | Must contain (AND) | `q=+泛型 +约束` |
| `-term` | Exclude | `q=泛型 -测试` |
| `field:term` | Field-scoped | `q=title:泛型`, `q=topic:Go泛型编程实战` |
| `"phrase"` | Phrase (**approximate AND**, no adjacency check) | `q="类型参数"` |
| Combination | The above can be mixed | `q=+泛型 -测试 topic:Go泛型编程实战` |

Rules and limits:

- Terms are separated by spaces; `+`/`-` must sit right against the term (`+ 词` is invalid).
- A single query string ≤ 1024 bytes; ≤ 32 clauses; individual term length is also limited. Exceeding → 400.
- Empty `q` → 400.
- The field name must be a field with `indexed=true` in the schema, otherwise → 400 (`参数不合法: 未知字段: xxx`).
- `keyword` fields (category/tags) match the whole string exactly and are **case- and whitespace-sensitive**:
  `q=topic:Go泛型编程实战` matches, `q=topic:go泛型编程实战` does not; values written with leading whitespace also can't be found.
  Use such fields for "equals" filtering; don't expect fuzzy matching from them.
- Field names support `.` and Chinese naming (e.g. `q=topic:Go泛型编程实战`); Chinese values need no escaping — URL encoding is enough.

### Semantic details (easy to trip over)

1. **OR / AND / exclusion**: terms without `+` are OR, `+` means must match, `-` means exclude as soon as it matches.
   When several terms hit the same doc, scores add up (it doesn't take just the first term).
2. **Phrases are approximate**: `"类型参数"` is split into `类型` and `参数`; it only requires **both to appear in the same field**,
   and **does not check adjacent positions**. When true adjacency is needed, get the positions with `positions=true` and judge for yourself, or filter in a second pass.
3. **Chinese gets analyzed**: `泛型` → `泛` + `型` (depending on the analyzer's dictionary).
   - Searching `泛型` still matches (the combination of the two tokens).
   - But **autocomplete prefixes** should not use `泛型` (the dictionary has no term starting with "泛型"); use real terms like `泛`/`泛化`.

## 2. Sorting (`sort`)

| Value | Sort basis | Typical use |
|---|---|---|
| `score` (default) | Total score = relevance + business score | General search |
| `rel` | Relevance only (no business score) | Debugging order, tracing business-score impact |
| `time` | `timestamp` descending | Timelines, newest first |
| `order` | `order_int` descending | Pinned/weight fields |
| `freq` | Term frequency descending | "Most relevant/hottest" experiences |

Tie-breaking sequence for stable ordering (on equal scores): `score ↓ → order_int ↓ → timestamp ↓ → version ↓ → segId ↑ → localDocId ↑`.
So **the order of equal-score results is reproducible**; no need to worry about jitter.

## 3. Business score (`order_int` and time decay)

Controlled in the index `settings`; queries can override:

| Setting | Meaning | Default |
|---|---|---|
| `order_weight` | Business weight (`order_int` weighted after normalization) | 0 (off) |
| `time_weight` | Time weight (half-life decay) | 0 (off) |
| `time_half_life_days` | Time half-life (days) | 30 |
| `order_max` | Normalization cap for `order_int` | 1.0 |

Query overrides: `w_rel` (takes effect when >0), `w_order` (takes effect when non-zero), `w_time` (takes effect when non-zero).

**Practical advice**:

- Start with relevance only (`order_weight=0`) and confirm result quality;
- Enable `order_weight` when you need "pinned/editorial picks", and compare with `sort=rel` to confirm relevance hasn't been crushed by the business score;
- "Newest first" is usually more intuitive with `sort=time` directly; no need to turn on `time_weight`.

## 4. Pagination

- `page` starts at 1, `size` ≤ 100.
- **Cap**: `(page-1)*size + size ≤ 10000`, otherwise 400.
- `total` is the exact match count; you can display "N results" directly.
- For deep paging (>10000) switch approaches: cursor by time/ID, or narrow the query conditions.
  The client must have a fallback (e.g. catch the 400 and prompt "too many results, please refine your conditions").

## 5. Highlight

Request: `highlight=true` (optional `hl_fields`, `hl_size`, `hl_fragments`, `hl_gap`)

- Only `<em>` tags are injected, and **the original HTML is already escaped** (`<script>` won't execute).
- In JSON, `<em>` shows up as `\u003cem\u003e`; once the frontend parses it, it's a real tag and can be rendered directly.
- Single-value fields return a string; **multi-value fields return an array** (in value order).

Example:

```json
"highlight": {
  "title": "Go <em>泛型</em>实战",
  "tags": ["<em>泛型</em>", "并发模型"]
}
```

Frontend safe rendering: allow only the `<em>`/`</em>` tags and render everything else as text (see recipes/frontend-integration.md).

## 6. Positions (`positions`)

With `positions=true`, every hit carries `matches`:

```json
[{"term":"泛","field":"content","value_index":0,"positions":[12,88]}]
```

- `positions` are **rune start offsets within the value** (not byte offsets, and not token ordinals).
- `value_index` identifies which value in a multi-value field (0 for single-value fields).
- Off by default to save overhead; `highlight=true` turns it on automatically (highlighting itself needs positions).
- If you only need highlighting and not raw positions, leave `positions` at its default (false) to reduce response size.

## 7. Weights and BM25 parameters

- Field weights live in the schema's `fields[].weight`; titles are usually 2–3, body text 1, tags 1–1.5.
  Weights are "multipliers", not "percentages"; only their relative sizes matter.
- `k1` (term-frequency saturation) defaults to 1.2; higher values reward high-frequency terms. `b` (length normalization) defaults to 0.75; 0 means no penalty for long docs.
- Override example: `?k1=1.6&b=0.6` (blogs dominated by short text can lower `b` somewhat).

## 8. Recommended workflow for debugging ranking

1. `?q=词&size=10` to see the default `score` order.
2. `?q=词&sort=rel` to see pure relevance (removing business-score interference).
3. Use `with_fields=true` to confirm the hit is in the field you think it is.
4. Use `positions=true` to confirm whether the term appears in the title or the body.
5. Cross-check the highlight fragments with `matches[].positions` plus the original text from `GET doc`.
