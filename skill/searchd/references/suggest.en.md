# Autocomplete (suggest)

> 🌐 [中文](suggest.md) | **English**

The search box's "type-ahead" uses this API. Its key difference from search: **it skips the query-analysis chain**,
matching directly against terms in the dictionary by prefix (Chinese), or against pre-generated pinyin keys (English/pinyin).

## 1. API

```bash
curl -s -G "http://127.0.0.1:18888/v1/indices/blog/suggest" \
  --data-urlencode "q=泛" --data-urlencode "size=10" --data-urlencode "fields=title"
```

| Parameter | Default | Description |
|---|---|---|
| `q` | — | The prefix the user has typed so far |
| `size` | 10 | Number of results, max 50 (clamped to 50 when exceeded) |
| `fields` | all | Only terms that appeared in the specified fields (comma-separated) |
| `type` | auto | `auto`: contains Chinese → term prefix; pure ASCII → pinyin. You can also force `term` / `pinyin` |
| `empty` | true | Whether to return anything when `q` is empty (top terms or an empty array) |

Response:

```json
{"code":0,"data":{
  "items":[
    {"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
    {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}
  ],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

| Field | Meaning |
|---|---|
| `items[].text` | Candidate term (**this is the text you display under the input box**) |
| `items[].df` | Doc frequency (a proxy for popularity). Candidates are already sorted by df descending |
| `items[].fields` | Which fields the term appears in (for "comes from title/body" hints) |
| `items[].matched_by` | `term` / `full_pinyin` / `initials` (tells you how it matched when pinyin hit) |
| `mode` | Mode used for this request: `term` / `pinyin` / `fallback` |
| `pinyin_available` | Whether the pinyin index is available (false when disabled or degraded for exceeding the memory limit) |
| `stale_ms` | Milliseconds since the autocomplete index was last built |
| `truncated` | Traversal truncated because too many nodes were visited (results may be incomplete) |

## 2. Choosing among the three match modes

| User input | `type=auto` behavior | Recommendation |
|---|---|---|
| Chinese (`泛`, `北`) | Term prefix | Just use auto |
| Pure ASCII (`fucai`, `fx`) | Pinyin (full pinyin or initials) | Just use auto |
| Mixed / want to force | As specified by `type` | `type=term` when you want "terms only" |

**Important**: term-prefix matching targets **terms that actually exist in the dictionary**. After Chinese analysis, `泛型` may be split into `泛`+`型`,
so `q=泛型` may have no candidates while `q=泛` does. When designing the input box:

- Use the **first 1–3 characters** the user typed as the prefix (don't wait for the user to finish the word);
- With a Chinese IME, you can request as soon as the first complete character is entered;
- If a prefix has no candidates, show an empty dropdown (don't show an error).

## 3. Pinyin support

- **Full pinyin**: `fucai` → `福彩`
- **Initials**: `fc` → `福彩` (may also match `房产` etc. at the same time, sorted by df)
- Polyphonic characters: the primary reading is used by default; enabling `suggest.pinyin_polyphonic` generates variants (the count is limited by `pinyin_max_variants`)
- Pinyin term length cap: `suggest.pinyin_key_max_bytes` (default 64 bytes); overly long terms get no pinyin key

To check whether pinyin is supported, look at `pinyin_available` in the response. When it is false, don't build pinyin hints into the UI.

## 4. Freshness and refresh

- The autocomplete index is built from the **in-segment dictionary**, so a write needs one build before it shows up.
- Once `suggest.refresh_interval` elapses (2s–5s is common in config examples), the next request rebuilds it along the way.
- To make it visible **immediately**: `POST /v1/indices/<name>/suggest/reload`.
- `stale_ms` can be used by the frontend to hint that "candidates may lag slightly"; generally it doesn't need to be shown.

> Note: the autocomplete index includes the dictionaries of segments already flushed plus memtable terms;
> a term just written that hasn't been flushed to a segment but is still in the memtable shows up once the autocomplete index is rebuilt (reload takes a consistent snapshot).

## 5. Frontend integration essentials

```js
// Debounce 200ms; request only after at least 1 character
const suggest = debounce(async (prefix) => {
  const url = `/api/suggest?q=${encodeURIComponent(prefix)}`;   // go through your own backend proxy
  const res = await fetch(url);
  const json = await res.json();
  renderDropdown(json.data.items, json.data.mode);
}, 200);
```

- **Go through your own backend proxy**; don't let the browser talk to searchd directly (to avoid exposing the token).
- Requests must be cancellable: drop stale responses when the user keeps typing (use `AbortController` or compare sequence numbers).
- After clicking a candidate, **don't** use the candidate word directly as `q` if it was cut apart by analysis (e.g. the candidate `泛`) —
  a more robust approach: after the click, search with the `text` as-is (`q=泛`), or have the backend expand it into a full phrase.
- Showing `df` in the dropdown can serve as a "popularity" hint, but don't show raw numbers to end users; turn it into a "hot" badge instead.

## 6. Empty input and top terms

With an empty `q` and `empty=true`, the service may return top terms (per the `suggest.empty_query_top` config)
or it may return an empty array. **Don't assume there is always content**; handle both cases.

## 7. Troubleshooting

| Symptom | Likely cause | Fix |
|---|---|---|
| `items` always empty | The prefix isn't a term prefix in the dictionary (Chinese got split) | Use a shorter prefix; confirm the term is really in the index |
| `mode=fallback` | The prefix tree is unavailable (degraded for exceeding the memory limit) | Raise `suggest.memory_bytes`, or accept the degradation |
| `pinyin_available=false` | Pinyin is disabled or out of memory | Check `suggest.pinyin` / the memory cap |
| New terms not found | The autocomplete index hasn't been rebuilt yet | `POST /suggest/reload` or wait for `refresh_interval` |
| `truncated=true` | The prefix covers too many terms | Ask the user to type one more character, or raise `suggest.max_visit_nodes` |
