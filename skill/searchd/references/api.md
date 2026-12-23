# searchd HTTP API 参考

> 🌐 **中文** | [English](api.en.md)

所有路径以 `/v1` 开头。除 `/healthz` 外，响应统一为：

```json
{"code":0,"msg":"ok","request_id":"...","data":{...}}
```

`code=0` 成功；失败时 HTTP 状态码 == `code`（400/401/404/409/413/429/504）。
鉴权开启时需带 `Authorization: Bearer <token>` 或 `X-API-Token: <token>`。

> Windows PowerShell 里 `curl` 是 `Invoke-WebRequest` 别名，请写 `curl.exe`。
> 中文参数用 `-G` + `--data-urlencode`（curl 会正确编码）。

---

## 1. 健康与运维

### `GET /healthz` （免鉴权，**裸响应**）

```json
{"status":"ok","version":"v1.0.6","uptime_ms":12345,"indices":["blog"],"disk_writable":true}
```

`status=error` + HTTP 503 表示磁盘不可写等异常，应视为服务不可用。

### `GET /` （免鉴权）

`{"code":0,"data":{"service":"searchd","version":"v1.0.6","docs":"/healthz"}}`

### `GET /admin` （免鉴权，HTML）

内嵌 Web 管理台（资源占用 / 磁盘 / 索引 / 搜索调试 / 文档 / 位置 / 联想）。页面本身不含数据。

### `GET /admin/api/overview` （**需要鉴权**）

```json
{"code":0,"data":{
  "version":"v1.0.6 (commit ..., built ...)",
  "version_short":"v1.0.6",
  "uptime_ms":6873,
  "runtime":{"num_cpu":12,"gomaxprocs":12,"goroutines":7,"go_version":"go1.25.0",
             "num_gc":1,"last_gc_ms_ago":6864.5,"gc_percent":100,"memory_limit_mb":0},
  "memory":{"heap_alloc_mb":3.8,"heap_inuse_mb":4.9,"heap_sys_mb":7.7,
            "sys_mb":12.9,"num_gc":1,"goroutines":7,"next_gc_mb":6.6},
  "disk":{"data_path":"./data","total_bytes":12308268,
          "indices":[{"name":"blog","total_bytes":6119186,"segments_bytes":6117386,
                      "wal_bytes":0,"docstore_bytes":1787139,"postings_bytes":4306569,
                      "segments":[{"id":3,"dir":"seg_000003","bytes":6117386,
                                   "max_doc":430,"live_docs":430}]}]},
  "indices":["blog"], "auth":false}}
```

---

## 2. 索引

### `PUT /v1/indices/{name}` 创建索引

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false},
    "raw_path": {"indexed":false,"stored":true}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0,"time_weight":0,
               "time_half_life_days":30,"order_max":1.0}
}
```

- `fields[].indexed`：是否进倒排（可检索）。`false` 只能作为 stored 附带字段。
- `fields[].stored`：是否保存原文（`GET doc` 与 `with_fields` 需要它）。
- `fields[].positions`：是否存位置（高亮与 `matches` 需要它）。默认 true。
- `fields[].multi_value`：**默认 true**；要拒绝数组必须显式 `false`。
- `fields[].analyzer`：`zh`（中文分词，词典收录词保持完整、复合短语按词拆、未收录词单字回退）、
  `en`（按非字母数字切分并小写）、`keyword`（整串一个 term，**不折叠大小写、不 trim 空白**）。
  `zh`/`en` 折叠大小写（`Go`/`go` 等价），`keyword` 不折叠（`Tech` ≠ `tech`，`" 技术"` ≠ `"技术"`）。
  枚举/标签字段请用 `keyword`，并在写入前统一 `trim` + 大小写。
- `fields[].html`：`true` 时写入前把该字段值当 HTML 清洗成纯文本（去标签/脚本/注释、解码实体、折叠空白）。
  默认 false；全局 `data.strip_html: true` 可对所有可检索的非 keyword 字段生效。
- `fields[].position_gap`：多值之间的序号空洞，默认 100。
- 非法 analyzer → **400**（建索引时就校验）。
- 同名重复创建 → **409**。
- 返回 `{"name":"blog","created":true}`。

### `GET /v1/indices` 列表

```json
{"code":0,"data":{"indices":[{"name":"blog","docs":430}]}}
```

### `GET /v1/indices/{name}` 详情（schema + stats + memory）

```json
{"code":0,"data":{
  "name":"blog",
  "schema":{"dynamic":true,"default_fields":["title","content"],
            "fields":[{"id":1,"name":"content","index":true,"store":true,"positions":true,
                       "weight":1,"analyzer":"zh","multi_value":true,"position_gap":100}, ...],
            "settings":{...}},
  "stats":{"docs":430,"live_docs":430,"mem_docs":0,"segments":1,"next_version":431,"pending_wal":0},
  "memory":{...}}}
```

### `GET /v1/indices/{name}/stats`

```json
{"code":0,"data":{"stats":{"name":"blog","docs":430,"live_docs":430,"mem_docs":0,
                           "segments":1,"next_version":431,"pending_wal":0},
                  "memory":{...}}}
```

### `DELETE /v1/indices/{name}`

返回 `{"deleted":true}`；不存在 → 404。删除后 `GET` 该索引 → 404。

### `POST /v1/indices/{name}/rebuild` 重建

按 stored 原文重新分析，产出一个新段。**在线执行**（重建期间可查可写）。

```json
{"code":0,"data":{"docs":430,"rebuilt":true,"took_ms":0}}
```

- 需要索引所有 `indexed=true` 的字段都 `stored=true`，否则 **400**。
- 重建会 flush 内存表并合并段，**不要频繁调用**（换分词器/字段后才需要）。

---

## 3. 文档

### `PUT /v1/indices/{name}/docs/{key}` 写入/覆盖

```json
{
  "url": "https://blog.example.com/posts/hello",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型实战",
    "content": "长正文……",
    "tags": ["Go", "泛型"]
  }
}
```

- `key` 由你定（建议 `post-<id>`）；URL 路径里的 key **必须由客户端编码**
  （`encodeURIComponent` / `url.PathEscape`），服务端解码一次后得到原始 key。
- **key 允许包含 `/`**（层级 key）：PUT/GET/DELETE 用通配路由支持；空 key → 400。
  B 端点（`/docs/{key}/terms`）只支持单段 key。
- 同 key 再写 = **全量覆盖**，旧版本立即不可见。
- `fields` 值可以是字符串或字符串数组（数组需该字段 `multi_value != false`）。
- 单文档体积上限 4MB（字段值合计）；请求体上限由 `server.max_body_bytes` 控制（默认 32MB）。
- 返回 `{"key":"post-1","result":"created"}`（覆盖时 `"updated"`）。

### `GET /v1/indices/{name}/docs/{key}` 读 stored 字段

```json
{"code":0,"data":{"key":"post-1","url":"https://...",
                  "fields":{"title":["Go 泛型实战"],"tags":["Go","泛型"]}}}
```

- `fields` 的值：**单值为字符串，多值为数组**（前端要兼容两种形态）。
- `?include_fields=title` 只返回指定字段（逗号分隔）。
- 不存在 → 404。

### `DELETE /v1/indices/{name}/docs/{key}`

`{"deleted":true}`；**不存在也是 200** 且 `deleted:false`（幂等）。

### `POST /v1/indices/{name}/docs/bulk` 批量

请求体是 NDJSON（每行一个 JSON），`Content-Type: application/x-ndjson`（服务端不强制校验）。
支持 `Content-Encoding: gzip`。

```
{"key":"post-1","url":"https://...","fields":{"title":"标题一","content":"正文"}}
{"key":"post-2","fields":{"title":"标题二","content":"正文"}}
{"delete":{"key":"post-1"}}
```

```json
{"code":0,"data":{"received":3,"indexed":2,"updated":0,"deleted":1,"failed":0,
                  "errors":[{"line":2,"key":"","msg":"JSON 解析失败: ..."}],"took_ms":12}}
```

- 单行失败不影响其它行，计入 `failed` 与 `errors`（最多 100 条）。
- 建议每批 500–2000 行；请求体别超过 `server.max_body_bytes`。

### `GET /v1/indices/{name}/docs/{key}/terms` 位置查询（B 端点）

`?terms=泛,类型&fields=title,content`

```json
{"code":0,"data":{"key":"post-1","matches":[
  {"term":"泛","field":"content","value_index":0,"positions":[12,88]},
  {"term":"类型","field":"title","value_index":0,"positions":[3]}
]}}
```

- `term` 必须是**分词后**的 term（中文被切开后是单字/词，如 `泛`）。
- `positions` 是**值内 rune 起始偏移**；`value_index` 表示多值字段的第几个值。
- 缺 `terms` → 400；key 不存在 → 404。

### 自动标签（v1.0.4，默认开启）

写入时自动从正文提取标签，写进派生字段 `auto_tags`（配置 `auto_tags.enabled`，默认 true）。

- 算法：TF-IDF 变体（tf 饱和 × idf × 标题加权）；跳过 `keyword` 字段；相邻汉字单字合并成二元词
 （`泛`+`型`→`泛型`）；本文词频 ≥ `min_tf`（默认 2，标题命中放宽为 1）；纯英文词需 ≥2 篇文档出现过（挡代码标识符）；汉字词不以虚词结尾。已知局限：代码里的标识符可能仍被提为标签，用 `auto_tags.stopwords` 或调高 `min_tf` 应对。
- **idf 来自当前语料**，所以标签随写作持续变化（这是设计意图，不要当固定值缓存）。
- `auto_tags.index` 默认 **false**：只存储不检索；设 true 后可用 `+auto_tags:词` 过滤。

#### `GET /v1/indices/{name}/docs/{key}/tags?size=5` 实时标签（不落盘）

```json
{"code":0,"data":{"key":"post-1","dynamic":true,"tags":[
  {"term":"倒排","score":2.31,"tf":3,"df":7},
  {"term":"索引","score":1.98,"tf":3,"df":12}]}}
```

- 每次都按**当前语料**计算；`score` 是排序依据（不是概率）。
- `size` 取值 0..32（0 = 用配置默认）；key 不存在 → 404。

#### `POST /v1/indices/{name}/tags/extract` 任意文本抽标签

body: `{"title":"...","content":"...","size":3}` 或 `{"fields":{"title":[".."],"content":[".."]}}`

```json
{"code":0,"data":{"tags":[{"term":"缓存","score":3.1,"tf":4,"df":9}],"dynamic":true,"size":1}}
```

- 文档还没入库也能算（适合"发布前预览标签"）。
- 空 body / 无 title+content+fields → 400；`size>32` → 400。

#### `POST /v1/indices/{name}/tags/recompute` 重算落盘标签

等价于在线重建（读 stored 原文 → 重新分析 → 按最新 df 抽取 → 写新段）。

```json
{"code":0,"data":{"docs":430,"rebuilt":true,"took_ms":812.4}}
```

- **不要频繁调用**：与 `rebuild` 同代价，低峰按需。
- 改 `auto_tags.index` 后必须调用一次（否则旧标签不进倒排）。

---

## 3.5 标签聚合 / facet / 分组统计（v1.0.6）

> 用途：分类页、标签云、侧边栏「热门标签」、按分类分组统计。
> **统计由服务端完成**，业务端不要遍历文档或扫自己的库再汇总。

### `GET /v1/indices/{name}/tags/top` 全库标签 TopN

| 参数 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `field` | 否 | `auto_tags`（配置 `auto_tags.field`） | 聚合字段，必须是 `keyword` |
| `size` | 否 | 20 | 返回条数，1..200（越界 400） |
| `min_count` | 否 | 1 | 只返回文档数 ≥ 该值的标签 |
| `sort` | 否 | `count` | `count`（文档数降序）/ `term`（标签字典序） |

```bash
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
# 想要业务标签而不是自动标签时：&field=tags
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

**排序与统计口径（固定，客户端不要另算）**：

- `count` = **包含该标签的存活文档数**（文档频率），不是词频/出现次数；同一篇文档重复出现的同一值只算 1 次。
- 默认 `count` 降序；`count` 相同按 `term` 字典序升序（结果可复现）。
- `ratio = count / docs`；`docs` = 参与统计的存活文档数。
- `total_terms` = 通过 `min_count` 过滤后的候选标签总数（**不受 `size` 截断影响**）。
- `source=index`：走倒排快路径（精确、快）；`source=scan`：全库原文扫描（O(N)）。
  `auto_tags` 默认 `index:false`，所以默认是 `scan`；大语料建议 `auto_tags.index: true` 或自建 `keyword` 标签字段。
- `partial=true`：被 `facets.max_scan_docs` 截断，计数不完整。
- 空索引返回 `docs=0`、`items=[]`，不是错误。

### `GET /v1/indices/{name}/facets` 通用 facet / 分组统计

```bash
# 全库 facet
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"
# 分组统计（每个分类下的 Top 标签）
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

| 参数 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `fields` | 是 | — | 逗号分隔，最多 8 个；必须是 `keyword` 字段 |
| `size` | 否 | 10 | 每个字段/每组返回条数，1..200 |
| `min_count` | 否 | 1 | facet 值的最小文档数 |
| `group_by` | 否 | — | 分组字段（`keyword` + `stored:true`）；不传=全库 facet |
| `group_size` | 否 | 20 | 返回分组数上限，1..200 |

全库 facet 响应：

```json
{"code":0,"data":{
  "fields":["tags","category"],"docs":430,"size":10,
  "facets":{
    "tags":[{"value":"Go","count":55,"ratio":0.1279}],
    "category":[{"value":"tech","count":210,"ratio":0.4884}]
  },
  "source":"index","partial":false,"cache_hit":false,"took_ms":2.2
}}
```

分组统计响应（有 `group_by` 时不返回 `facets`，只返回 `groups`）：

```json
{"code":0,"data":{
  "fields":["tags"],"docs":430,"size":10,"group_by":"category","group_size":20,
  "total_groups":6,
  "groups":[{"value":"tech","count":210,
             "facets":{"tags":[{"value":"Go","count":42,"ratio":0.2}]}}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":12.4
}}
```

- 分组按 `count` 降序、相同按组值升序；`total_groups` 是分组总数（不受 `group_size` 截断影响）。
- **组内 `ratio` 的分母是该组文档数**（`groups[].count`），不是全库 `docs`。
- 多值字段：一篇文档按每个不同值各计 1 次；分组字段若多值，文档会进入多个分组。
- `group_by` 需要读原文算共现，因此**总是走 `source=scan`**；字段必须 `stored:true`。
- 缓存：`facets.cache_seconds`（默认 30）内重复请求复用结果；任何写入/重建立即失效。
- 聚合字段规则：必须是 `keyword`；无 `group_by` 时需 `stored:true` 或已进倒排；有 `group_by` 时所有参与字段都必须 `stored:true`。

常见 400：字段不存在、非 `keyword`、`stored=false`、`size`/`group_size` 越界、`sort` 非法、缺少 `fields`。

---

## 4. 搜索

### `GET /v1/indices/{name}/search`

| 参数 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `q` | 是 | — | 查询串，语法见 [query-and-ranking.md](query-and-ranking.md) |
| `fields` | 否 | 索引 default_fields | 限定检索字段（逗号分隔） |
| `sort` | 否 | `score` | `score`/`rel`/`time`/`order`/`freq` |
| `page` | 否 | 1 | 从 1 开始 |
| `size` | 否 | 10 | 最大 100（超出被夹到 100） |
| `highlight` | 否 | false | 返回 `<em>` 高亮片段 |
| `hl_fields` | 否 | 命中字段 | 限定高亮字段 |
| `hl_size` | 否 | 120 | 片段最大 rune 数 |
| `hl_fragments` | 否 | 2 | 每字段最多片段数 |
| `hl_gap` | 否 | 4 | 小于该间隔的命中合并成一个片段 |
| `positions` | 否 | **false** | 返回 `matches`（`highlight=true` 时自动开启） |
| `with_fields` | 否 | false | 返回 stored 原文 |
| `include_fields` | 否 | — | 配合 `with_fields` 只返回这些字段 |
| `w_rel` `w_order` `w_time` | 否 | 索引设置 | 权重覆盖（`w_rel>0`、`w_order!=0`、`w_time!=0` 才生效） |
| `k1` `b` | 否 | 1.2 / 0.75 | BM25 参数覆盖（>0 才生效） |

响应：

```json
{"code":0,"data":{
  "total":37,"page":1,"size":10,"took_ms":1.2,
  "hits":[{
    "key":"post-1","url":"https://blog.example.com/posts/hello",
    "score":18.247,"rel_score":18.247,"order_int":0.8,"timestamp":1765400000,
    "fields":{"title":["Go 泛型实战"],"tags":["Go","泛型"]},
    "highlight":{"content":"……引入<em>泛型</em>……","title":"Go <em>泛型</em>实战"},
    "matches":[{"term":"泛","field":"content","value_index":0,"positions":[12,88]}]
  }]}
```

- 搜索响应**不含** `version` 与 `terms`（内部用于排序决胜与位置回填，不对外返回）。
- `highlight` 的单值字段是字符串，**多值字段是按值的数组**；只注入 `<em>`，原文 HTML 已转义
  （JSON 里会看到 `\u003cem\u003e`）。
- 深分页：`(page-1)*size + size > 10000` → **400**。
- 空 `q` → 400；`q` 超过 1024 字节 → 400；子句超过 32 个 → 400。

---

## 5. 联想

### `GET /v1/indices/{name}/suggest`

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | — | 前缀（中文→词项前缀，ASCII→拼音全拼/首字母，`type` 可强制） |
| `size` | 10 | 最大 50 |
| `fields` | 全部 | 只在这些字段出现过的词（逗号分隔） |
| `type` | auto | `term` / `pinyin` / `auto` |
| `empty` | true | `q` 为空时是否返回（热门词/空数组） |

```json
{"code":0,"data":{
  "items":[{"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
           {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

- `mode`：`term`（前缀）/`pinyin`（拼音）/`fallback`（词典降级扫描）。
- `matched_by`：`term` / `full_pinyin` / `initials`。
- `stale_ms`：联想索引距上次构建的时间；超过 `refresh_interval` 会在下次请求时重建。
- `truncated`：命中节点过多被截断（可调 `suggest.max_visit_nodes`）。

### `POST /v1/indices/{name}/suggest/reload`

立即重建联想索引（绕过 `refresh_interval` 节流）。写入新词后想立刻可联想时用。

---

## 6. 错误码总表

| code | HTTP | 场景 | 客户端应对 |
|---|---|---|---|
| 0 | 200 | 成功 | — |
| 400 | 400 | 参数不合法：空 q、超长 q、未知字段、深分页超限、非法 JSON、非法 analyzer、单值字段传数组、聚合字段非 keyword、`size`/`group_size` 越界 | 修正请求，不要重试 |
| 401 | 401 | token 缺失/错误 | 检查鉴权配置 |
| 404 | 404 | 索引/文档/路由不存在 | 检查 key 与索引名 |
| 409 | 409 | 索引已存在 | 改为复用或换名 |
| 413 | 413 | 请求体超过 `server.max_body_bytes` | 拆批 |
| 429 | 429 | 触发限流 | 按 `Retry-After` 退避重试 |
| 504 | 504 | 查询超时（`server.query_timeout`） | 缩小查询范围或调大超时 |

失败响应体：

```json
{"code":400,"msg":"参数不合法: 深分页超出限制：from+size ≤ 10000","request_id":"..."}
```
