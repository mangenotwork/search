# 配方：给博客/内容站接全文搜索

> 🌐 **中文** | [English](blog-search.en.md)

目标：在已有博客项目里接入 searchd，实现"站内搜索 + 高亮 + 联想 + 分页"。
下面按**上线顺序**给出每一步的具体做法，可直接照做。

前提：searchd 已部署并可通过 `http://127.0.0.1:18888` 访问（或你自己的地址）。
先按 [../SKILL.md](../SKILL.md) 第 0 节做连通性检查。

---

## 步骤 1：建索引（一次性）

索引名建议 `blog`。字段设计：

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

要点：

- `default_fields` 只放 `title`/`content`/`summary`（正文类），**不要**把 `category`/`author` 放进去。
- `tags` 多值且用 `keyword`（分类/标签要精确筛选与聚合）；`category`/`author`/`slug` 用 `keyword` 做精确过滤。
- `cover` 只存储不检索。

## 步骤 2：写一个 search client（后端）

把 HTTP 细节收敛到一个文件，业务代码只调这几个方法。

```js
// search-client.js（Node 例；其他语言同理）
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

// 单篇：创建/覆盖
exports.indexPost = (post) => call(`/v1/indices/${INDEX}/docs/${encodeURIComponent(post.key)}`, {
  method: "PUT",
  body: JSON.stringify({
    url: post.url,
    order_int: post.pinned ? 0.9 : 0.1,       // 置顶用业务分
    timestamp: Math.floor(post.publishedAt / 1000),
    fields: {
      title: post.title,
      content: post.plainText,                 // 注意：纯文本，别塞 HTML
      summary: post.summary || "",
      tags: post.tags || [],
      category: post.category || "",
      author: post.author || "",
      slug: post.slug || "",
      cover: post.cover || ""
    }
  })
});

// 删除
exports.deletePost = (key) => call(`/v1/indices/${INDEX}/docs/${encodeURIComponent(key)}`, { method: "DELETE" });

// 全量回填（批量，500–2000/批）
exports.bulkIndex = (posts) => {
  const lines = posts.map(p => JSON.stringify({
    key: p.key, url: p.url,
    order_int: p.pinned ? 0.9 : 0.1,
    timestamp: Math.floor(p.publishedAt / 1000),
    fields: { title: p.title, content: p.plainText, tags: p.tags || [] }
  })).join("\n");
  return call(`/v1/indices/${INDEX}/docs/bulk`, { method: "POST", body: lines });
};

// 搜索
exports.search = async ({ q, page = 1, size = 10, category, tag, highlight = true }) => {
  // 把"分类/标签过滤"翻译成查询语法：+必含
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

// 联想
exports.suggest = async (prefix, size = 10) => {
  const params = new URLSearchParams({ q: prefix, size: String(size) });
  return call(`/v1/indices/${INDEX}/suggest?${params}`);
};

// 标签聚合（v1.0.6）：全库 TopN → GET /tags/top
exports.facetTop = async ({ field = "auto_tags", size = 20, sort = "count", minCount = 1 } = {}) => {
  const params = new URLSearchParams({ field, size: String(size), sort, min_count: String(minCount) });
  return call(`/v1/indices/${INDEX}/tags/top?${params}`);
};

// 通用 facet / 分组统计 → GET /facets
exports.facets = async ({ fields, size = 10, groupBy, groupSize = 20, minCount = 1 }) => {
  const params = new URLSearchParams({ fields, size: String(size), min_count: String(minCount) });
  if (groupBy) { params.set("group_by", groupBy); params.set("group_size", String(groupSize)); }
  return call(`/v1/indices/${INDEX}/facets?${params}`);
};
```

## 步骤 3：接入生命周期钩子

| 事件 | 动作 | 注意 |
|---|---|---|
| 发布文章 | `indexPost(post)` | 用稳定 key（`post-<id>`），不要用标题做 key |
| 编辑文章 | `indexPost(post)`（同 key） | 全量覆盖，旧内容立即不可见 |
| 删除文章 | `deletePost(key)` | 幂等，重复删不报错 |
| 历史数据迁移 | `bulkIndex(posts)` 分批 | 500–2000/批，失败行看 `errors[]` |
| 改了分词器/字段 | 刷完数据后 `POST /rebuild` | 低峰一次，别定时跑 |
| 定期校准 | 全量对比 DB 与 `stats.docs` | 差异大时重刷 |

写入失败要**可观测**：把异常记日志并带 `request_id`，不要静默吞掉。

## 步骤 4：后端暴露搜索接口

```js
// GET /api/search?q=&page=&size=
app.get("/api/search", async (req, res) => {
  const q = (req.query.q || "").trim();
  if (!q) return res.json({ total: 0, hits: [] });        // 空查询直接返回空，别打 searchd
  const page = Math.max(1, parseInt(req.query.page) || 1);
  const size = Math.min(20, Math.max(1, parseInt(req.query.size) || 10));

  try {
    const data = await searchClient.search({ q, page, size, highlight: true });
    // 裁剪：只回给前端需要的字段，不要把内部字段全吐出去
    const hits = data.hits.map(h => ({
      key: h.key,
      url: h.url,
      title: pickField(h, "title"),
      snippet: pickHighlight(h, "content") || pickHighlight(h, "summary"),
      score: Math.round(h.score * 100) / 100
    }));
    res.json({ total: data.total, page: data.page, size: data.size, tookMs: data.took_ms, hits });
  } catch (err) {
    // 深分页 400 要单独给友好提示
    if (err.status === 400) return res.status(400).json({ error: "条件过多或翻页过深，请细化搜索" });
    req.log?.error({ err, requestId: err.requestId }, "search failed");
    res.status(503).json({ error: "搜索暂时不可用" });   // 降级，不要让页面白屏
  }
});
```

字段取值要兼容"单值返回字符串、多值返回数组"：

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

## 步骤 4.5：分类页 / 标签云（v1.0.6，不要再自己扫库）

标签 TopN 与分类 facet 直接调 searchd，业务端不要遍历文章自己汇总：

```js
// GET /api/tags          → 标签云/侧边栏
app.get("/api/tags", async (req, res) => {
  const size = Math.min(50, Math.max(1, parseInt(req.query.size) || 20));
  const data = await searchClient.facetTop({ field: "tags", size }); // /tags/top
  res.json({ docs: data.docs, tags: data.items });  // items: [{term,count,ratio}]
});

// GET /api/categories    → 分类页（每个分类的文档数 + 组内 Top 标签）
app.get("/api/categories", async (req, res) => {
  const data = await searchClient.facets({
    fields: "tags", groupBy: "category", groupSize: 20, size: 10,
  });
  // groups: [{value,count,facets:{tags:[{value,count,ratio}]}}]
  res.json({ groups: data.groups, totalGroups: data.total_groups });
});
```

- 统计口径由服务端固定：`count` = 包含该标签的存活文档数，count 降序、同 count 按标签字典序；
  `ratio = count/docs`（组内 `ratio` 的分母是该组文档数）。
- 结果有 30 秒缓存，写入后自动失效，不需要手动刷新。
- 响应里的 `source`：`index`=倒排快路径，`scan`=全库扫描；大站建议给 `tags` 建 keyword 倒排
  （`auto_tags` 也可设 `index: true`）。
- 分类/标签字段必须是 `keyword`，否则聚合接口会 400。

## 步骤 5：前端搜索页

```js
// 只在"安全标签"上渲染：仅允许 <em>，其余全部转义
function renderSnippet(html) {
  const escaped = (html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

- 输入框：200ms 防抖，**至少 1 个字符**再请求搜索；联想用更短的防抖（120–200ms）。
- 结果页：`total` 展示"共 N 条"；分页只在 `page*size ≤ 10000` 范围内展示"下一页"。
- 空结果：展示引导（换个关键词、去掉筛选），不要空白页。

## 步骤 6：验证（必须做）

```bash
# 1) 索引存在且数量对得上
curl -s http://127.0.0.1:18888/v1/indices/blog/stats

# 2) 写一篇后立刻可搜（验证"写后可见"）
curl -s -X PUT .../v1/indices/blog/docs/post-test -H 'Content-Type: application/json' -d '{
  "url":"https://blog.example.com/p/test","timestamp":1765400000,
  "fields":{"title":"接口联调测试","content":"这是一篇用于验证搜索接入的测试文章"}}'
curl -s ".../v1/indices/blog/search?q=联调测试&size=5"

# 3) 高亮
curl -s ".../search?q=联调测试&highlight=true&with_fields=true"

# 4) 联想
curl -s ".../suggest?q=联调&size=5"

# 5) 删除后不可见
curl -s -X DELETE .../v1/indices/blog/docs/post-test
curl -s ".../search?q=联调测试&size=5"      # total 应减少

# 6) 标签聚合（分类页/标签云）
curl -s ".../tags/top?field=tags&size=20"
curl -s ".../facets?fields=tags,category&size=10"
curl -s ".../facets?fields=tags&group_by=category&group_size=20"

# 7) 一键（推荐）
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
```

## 常见调整

| 需求 | 做法 |
|---|---|
| "最新优先"排序 | `sort=time`，不要开 `time_weight` |
| 置顶文章 | 写 `order_int: 0.9`，索引设 `order_weight > 0`，或直接 `sort=order` |
| 只搜标题 | `fields=title` |
| 按分类筛 | `q=关键词 +category:技术` |
| 按标签筛 | `q=关键词 +tags:Go` |
| 标签云 / Top 标签 | `GET .../tags/top?size=20`（不要自己扫库） |
| 分类页 / 分组统计 | `GET .../facets?fields=tags&group_by=category` |
| 排除某类 | `q=关键词 -category:广告` |
| 摘要太短 | 调 `hl_size=160`、`hl_fragments=2` |
| 结果重复（同一文章多版本） | 检查 key 是否唯一；同 key 覆盖写 |

## 边界与降级

| 场景 | 建议 |
|---|---|
| searchd 不可用 | 后端返回 503 + 空结果页；前端显示"搜索暂不可用" |
| 深翻页 | 只允许前 10000 条；更深的用"按时间浏览" |
| 超大索引 | 保持 ≤100 万文档；超出要评估分片方案（v1 不支持） |
| 索引与 DB 不一致 | 定期对账 `stats.docs` 与 DB 计数；差异大就重刷 |
