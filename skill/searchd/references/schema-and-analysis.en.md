# Field design, analysis, and index schema

> 🌐 [中文](schema-and-analysis.md) | **English**

## 1. Field properties at a glance

| Property | Default | Purpose | When to change |
|---|---|---|---|
| `indexed` | true | Whether the field goes into the inverted index (whether it can be searched) | Set `false` for display-only fields |
| `stored` | true | Whether the original value is stored (`GET doc` / `with_fields`) | Can be turned off if you only need hits and not the original text; but `rebuild` requires stored |
| `positions` | true | Whether positions are stored (highlight, `matches`) | Can be turned off if you don't need highlight/positions and want to save space |
| `multi_value` | **true** | Whether array values are allowed | You must explicitly set `false` to forbid arrays |
| `html` | false | Treat the value as HTML and strip it to plain text before writing | Set `true` when body text comes from rich text/crawlers; or set global `data.strip_html: true` |
| `weight` | 1.0 | BM25 field weight | Title 2–3, tags 1–1.5 |
| `analyzer` | `zh` | Analyzer | See the table below |
| `position_gap` | 100 | Position gap between multi-values | Usually no need to change |

## 2. Choosing an analyzer

| analyzer | Behavior | Best for |
|---|---|---|
| `zh` | Chinese word segmentation (dictionary + single-character fallback); English words are also split | Chinese body text, mixed content |
| `en` | Split on whitespace/punctuation and lowercase | Pure English content, code-like text |
| `keyword` | The whole string as one term (no analysis) | Exact-match fields: category, status, slug, `topic` |

**Key fact**: how `zh` splits a string depends on **whether the dictionary contains that word**, so it is unpredictable:

| Input | Result under zh | Why |
|---|---|---|
| `技术`, `编程`, `电力` | Stay intact (a single token) | In the dictionary |
| `电力负荷预测` | Split into `电力`/`负荷`/`预测` | Compound phrase is split by word |
| `泛型` | Split into `泛` + `型` | Not in the dictionary → single-character fallback |
| `LSTM` | Lowercased to `lstm` | Latin words are lowercased uniformly |

How to verify in practice: `GET /docs/{key}/terms?terms=电力负荷预测` returns empty while `terms=负荷` has positions,
which tells you the former is not a token and the latter is. You can also use `GET /suggest?q=泛型` to see whether the dictionary contains that term (no candidates = not in the dictionary).

This has three consequences:

1. **Long-word searches still work** (multiple tokens combine to match).
2. **Autocomplete prefixes must use real terms** (terms in the dictionary that start with a given prefix);
   using a long word from before it was split as a prefix will find nothing — this comes from how analysis works, not from a bug.
3. **Enum values must not use `zh`**: compound values get split and out-of-dictionary words fall back to single characters, producing
   false positives such as `category:负荷`, and the split varies with the dictionary so it is not reproducible. See the `keyword` note below.

`keyword` fields are suited to "exact match": `q=topic:Go泛型编程实战` matches that category exactly,
while `q=topic:泛型` does not (the whole-string token doesn't match). The tradeoff is that there is **no fuzzy matching**:
`q=topic:技` doesn't match `技术`, and autocomplete can only match whole-string prefixes.

**`keyword` performs no normalization at all**: it doesn't fold case or trim whitespace. `"Tech"`, `"tech"`, and `" tech"` are three different values
(measured: after writing `"  技术"`, `cat:技术` matches 0). Normalize with `TrimSpace` + case folding (lowercase across the board is recommended) before writing.
For comparison: `zh`/`en` lowercase Latin words, so `title:Go` and `title:go` return the same results.

When you need "exact filtering + fuzzy search", split the same semantic into two fields: use `keyword` for the enum field to filter with,
and `zh` for body text to carry natural language (in commands write `+category:技术` to filter and `q=技术` for full-text search).
`keyword` is also the prerequisite for v1.0.6 tag aggregation: only keyword fields can be used with `/tags/top` and `/facets`.

## 3. Recommended schema (content site/blog)

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":      {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":    {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "summary":    {"indexed":true,"stored":true,"positions":true,"weight":1.5,"analyzer":"zh"},
    "tags":       {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":   {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "author":     {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "slug":       {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "cover":      {"indexed":false,"stored":true},
    "raw_html":   {"indexed":false,"stored":false}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0,"time_weight":0,"time_half_life_days":30}
}
```

Design rationale:

- `default_fields` should hold only **body-text** fields (`title`, `content`): with no field qualifier, `q` searches these;
  don't put **metadata** like category/author/tags into the default fields, or it will pollute relevance (query them explicitly with `category:技术`).
- `cover` is stored but not indexed (`indexed:false`); even so, you can use it if you want `with_fields` to return the cover.
- `raw_html` is neither indexed nor stored: when the body contains HTML, you can set `"html": true` on the field so the server strips it automatically,
  or convert it to plain text yourself before writing `content` (HTML tags in the inverted index add size and interfere with highlighting).
- **Don't hand-write tag fields anymore**: since v1.0.4, `auto_tags` is generated automatically at write time (on by default).
  Your own declared `tags` are business tags (filled in by users), while `auto_tags` are machine-extracted keywords; the two can coexist and serve different purposes.
- **Tag/category fields use `keyword`**: the v1.0.6 `/tags/top` and `/facets` endpoints only accept keyword fields;
  storing tags with `zh` splits them into terms, so what you aggregate is terms rather than business tags. If you also want tags to be
  full-text fuzzy-searchable, add a separate `tags_text` (`analyzer: zh`) for display/search and keep `tags` (keyword) for filtering and aggregation.

## 4. Multi-value fields

```json
"tags": {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true}
```

Write: `"tags": ["Go", "泛型", "并发"]`

Behavior:

- Each value is analyzed independently into the inverted index; the same term occurring in different values gets separate positions.
- `tf`/doc length are summed over all values (BM25 treats multi-value docs as longer).
- `position_gap` (default 100) sequence-number holes are inserted between values so phrase matching doesn't wrongly treat values as adjacent.
- Highlight returns **an array per value**: `"tags":["<em>泛型</em>","并发"]`.
- `value_index` in `positions` indicates which value it is.

To forbid arrays (e.g. `title` allows only a single value) you must be explicit:

```json
"title": {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh","multi_value":false}
```

Otherwise passing `["a","b"]` is also accepted and stored.

## 5. Dynamic fields

With `"dynamic": true`, writing a new field not declared in the schema registers it automatically (defaults: `indexed/stored/multi_value` all true, `weight=1`, `analyzer=zh`).

- Convenience: you can get going even before you've thought through every field.
- Cost: **implicit field properties are out of your control** (e.g. you don't want it in default search, but there it is).
- Production advice: declare all fields explicitly and use `dynamic` only as a fallback; once live you can set it to `false` so a mistyped field name errors out immediately.

## 6. The cost of field changes

searchd's schema-change strategy is "**rebuild**" rather than "online migration":

| Change | How |
|---|---|
| Adding a **new** field | Write directly (`dynamic:true`) or write after a rebuild; the field is empty for old docs |
| Changing weight / changing analyzer / disabling a field | `POST /rebuild` re-analyzes everything (from the stored original text) |
| Deleting a field | Requires a rebuild (old segments still hold the inverted index for that field, but queries no longer reference it, so you can leave it for now) |

> `rebuild` requires every `indexed=true` field to be `stored=true`, otherwise 400. That's why "if you want to change analysis, you must store the original text".

## 7. `order_int` and `timestamp`

- `order_int`: business weight (e.g. "featured slot 0.9, ordinary 0.1"); combined with `order_weight` it contributes to the total score,
  or you can sort with `sort=order` directly. **Normalize it to 0–1 or match `order_max`**; too wide a range of values will overpower relevance.
- `timestamp`: Unix seconds. Used for `sort=time` and `time_weight` time decay.
- Both are doc-level attributes and do not belong to `fields`.

## 8. Common field-design mistakes

| Mistake | Consequence | Fix |
|---|---|---|
| Putting `category`/`author` into `default_fields` | Metadata pollutes ordinary term searches | Only put body-text fields there |
| Storing slug or English IDs with `zh` | Gets split, exact matching breaks | Use `keyword` |
| Using `zh` for enum fields | Compound values get split, out-of-dictionary words fall back to single chars → false positives and non-reproducible | Use `keyword` |
| `keyword` values not trimmed/case-normalized | `" Tech"` and `"tech"` are two values, so lookups miss | `TrimSpace` + uniform lowercase before writing |
| Forgetting `multi_value: false` | Arrays passed by business code still get written, producing dirty data | Declare it explicitly |
| Writing HTML straight into body text | Tags enter the inverted index, highlight fragments turn dirty | Convert to plain text first |
| Weights arbitrarily set to 10, 100 | One field overpowers everything else | Keep relative weights within 1–3 |
| All fields `stored=true` + `positions=true` | Larger size | Cover/display-only fields: `stored=true` only |
