# 配方：前端接入（搜索框、下拉、结果页、高亮渲染）

> 🌐 **中文** | [English](frontend-integration.en.md)

前端**不要**直连 searchd（避免 token 暴露、也避免 CORS 与字段泄漏）。
正确形态：浏览器 → 你自己的后端 `/api/search`、`/api/suggest` → searchd。

---

## 1. 搜索框（带防抖与请求取消）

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

let seq = 0;                       // 用序号丢弃过期响应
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
    if (my !== seq) return;                       // 已过期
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

要点：

- 防抖 150–250ms；中文输入法建议监听 `compositionend` 再触发（避免拼音中间态）。
- 至少 1 个字符再请求；空输入直接清空下拉。
- 用 `AbortController` 或序号丢弃过期响应，避免"后发先至"造成闪烁。

## 2. 下拉渲染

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

- 展示 `text` 即可；`df` 可转成"热门"标记，别显示原始数字。
- 候选点击后 `input.value = text` 并直接搜索；若候选是被分词切短的词（如 `泛`），
  搜索会以该词为 `q`，通常仍能命中（服务端会再分词）。

## 3. 结果页渲染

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

**安全渲染**（必须）：服务端返回的高亮片段只含 `<em>`，但要防止其它 HTML 注入：

```js
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

> 如果你把一个"未转义"的原文塞进 `innerHTML`，XSS 就成立了。**永远先转义，再还原 `<em>`。**

## 4. 分页

```js
const pageSize = 10;
const maxVisible = Math.floor(10000 / pageSize);   // 服务端硬限制

function pager(total, page) {
  const pages = Math.min(Math.ceil(total / pageSize), maxVisible);
  return { pages, hasNext: page < pages, note: total > 10000 ? "仅可翻到前 10000 条" : "" };
}
```

- 深翻页超限时后端会返回 400，前端要有兜底提示，不要白屏。
- 更深的浏览建议改用"按时间归档"而不是继续翻页。

## 5. 错误与降级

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

体验要点：搜索失败时**保留当前列表**或显示明确提示，不要清空成空白页。

## 6. 无障碍与可用性

- 搜索框加 `aria-label`/`placeholder`，下拉用 `role="listbox"`，支持 ↑↓ 选择、Esc 关闭。
- 高亮片段要做视觉区分（背景色），不要只靠 `<em>` 默认斜体。
- 结果为空时给出可操作建议（缩短关键词、去掉筛选条件）。

## 7. 检查清单

- [ ] 浏览器不发请求到 searchd 本体（只打自己的 `/api/*`）
- [ ] 输入防抖 + 过期响应丢弃
- [ ] 高亮渲染先转义再还原 `<em>`
- [ ] 空结果与错误态都有 UI
- [ ] 分页不超过 10000
- [ ] 移动端点候选区域够大
