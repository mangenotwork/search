# Recipe: Frontend Integration (search box, dropdown, results page, highlight rendering)

> 🌐 [中文](frontend-integration.md) | **English**

The frontend must **not** talk to searchd directly (that would expose the token, and also bring in CORS and field leakage).
Correct shape: browser → your own backend `/api/search`, `/api/suggest` → searchd.

---

## 1. Search box (with debounce and request cancellation)

```js
function debounce(fn, ms) {
  let t = null;
  const wrapped = (...args) => {
    clearTimeout(t);
    t = setTimeout(() => fn(...args), ms);
  };
  wrapped.cancel = () => clearTimeout(t);
  return wrapped;
}

let seq = 0;                       // use a sequence number to drop stale responses
let abortCtrl = null;

const doSuggest = debounce(async (prefix) => {
  if (!prefix || prefix.trim().length === 0) { renderDropdown([]); return; }
  if (abortCtrl) abortCtrl.abort();
  abortCtrl = new AbortController();
  const my = ++seq;
  try {
    const res = await fetch(`/api/suggest?q=${encodeURIComponent(prefix)}`, { signal: abortCtrl.signal });
    if (!res.ok) { renderDropdown([]); return; }
    const json = await res.json();
    if (my !== seq) return;                       // stale
    renderDropdown(json.items || []);
  } catch (e) {
    if (e.name !== "AbortError") renderDropdown([]);
  }
}, 180);

input.addEventListener("input", (e) => doSuggest(e.target.value));
input.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { doSuggest.cancel(); submitSearch(input.value); }
});
```

Key points:

- Debounce 150–250ms; with a Chinese IME, listen for `compositionend` before firing (this avoids the pinyin intermediate state).
- Require at least 1 character before requesting; empty input simply clears the dropdown.
- Use `AbortController` or a sequence number to drop stale responses, so a later request landing first doesn't cause flicker.

## 2. Dropdown rendering

```js
function renderDropdown(items) {
  if (!items.length) { dropdown.hidden = true; return; }
  dropdown.hidden = false;
  dropdown.innerHTML = items.map((it) => `
    <li class="sug-item" data-text="${escapeAttr(it.text)}">
      <span class="sug-text">${escapeHtml(it.text)}</span>
      ${(it.fields || []).includes("title") ? '<span class="sug-badge">标题</span>' : ""}
    </li>`).join("");

  dropdown.querySelectorAll(".sug-item").forEach((el) => {
    el.addEventListener("click", () => {
      input.value = el.dataset.text;
      submitSearch(el.dataset.text);
      dropdown.hidden = true;
    });
  });
}
```

- Showing `text` is enough; `df` can become a "popular" badge instead of the raw number.
- On click, set `input.value = text` and search directly. If the candidate is a term truncated by analysis (e.g. `泛`), the search uses it as `q` and usually still hits (the server analyzes it again).

## 3. Results page rendering

```js
function renderResults(data) {
  totalEl.textContent = `共 ${data.total} 条（${data.tookMs.toFixed(1)} ms）`;
  const html = data.hits.map((h) => `
    <article class="hit">
      <h3><a href="${escapeAttr(h.url || "#")}">${renderSnippet(h.title) || escapeHtml(h.key)}</a></h3>
      <p class="snippet">${renderSnippet(h.snippet)}</p>
      <footer>score ${h.score}</footer>
    </article>`).join("");
  listEl.innerHTML = html || `<div class="empty">没有找到相关内容，试试更短的关键词</div>`;
}
```

**Safe rendering** (mandatory): highlight snippets returned by the server contain only `<em>`, but you still have to prevent other HTML injection:

```js
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

> If you put an unescaped raw string into `innerHTML`, that's an XSS. **Always escape first, then restore `<em>`.**

## 4. Pagination

```js
const pageSize = 10;
const maxVisible = Math.floor(10000 / pageSize);   // server-side hard limit

function pager(total, page) {
  const pages = Math.min(Math.ceil(total / pageSize), maxVisible);
  return { pages, hasNext: page < pages, note: total > 10000 ? "仅可翻到前 10000 条" : "" };
}
```

- When deep pagination exceeds the limit the backend returns 400; the frontend needs a fallback message, not a blank page.
- For deeper browsing, switch to browsing a time-based archive instead of paging further.

## 5. Errors and degradation

```js
async function safeSearch(params) {
  try {
    const res = await fetch(`/api/search?${params}`);
    if (res.status === 400) return { error: "搜索条件过深或过多，请细化条件" };
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return await res.json();
  } catch (e) {
    return { error: "搜索服务暂时不可用，请稍后再试" };
  }
}
```

UX note: on search failure, **keep the current list** or show a clear message; don't clear it to a blank page.

## 6. Accessibility and usability

- Add `aria-label`/`placeholder` to the search box, `role="listbox"` to the dropdown, and support ↑↓ selection and Esc to close.
- Give highlight snippets a visual treatment (background color); don't rely on `<em>`'s default italics.
- On empty results, offer actionable suggestions (shorten the keyword, remove filters).

## 7. Checklist

- [ ] The browser sends no requests to searchd itself (only to your own `/api/*`)
- [ ] Input debounce + stale response dropping
- [ ] Highlight rendering escapes first, then restores `<em>`
- [ ] Both empty and error states have UI
- [ ] Pagination capped at 10000
- [ ] On mobile, the suggestion tap targets are large enough
