# searchd — 轻量级倒排搜索服务

> 🌐 **中文** | [English](README.en.md) ｜ 英文文档入口：[README.en.md](README.en.md) ｜ 全部文档的中英对照见 [§9 文档](#9-文档中英对照)

`v1.0.6` ｜ 详见 [CHANGELOG.md](CHANGELOG.md)

单机、单二进制、零外部依赖的全文搜索服务。面向 **100 万以内**数据：输入 `key` + 动态字段（title/author/content/tags…），
返回关键词命中的 `key`、相关性得分、命中位置与服务端高亮，并支持**词项前缀 / 拼音 / 首字母联想**。

比 Elasticsearch 轻一个数量级：不需要 JVM、不需要集群、一条命令起服务。

**给 AI 一句话，就能给你的项目加上倒排索引搜索** —— 自带 [AI 接入 Skill](skill/searchd/SKILL.md)，
建索引、批量导入、增删改同步、搜索页、高亮、联想都由 AI 照配方落地，见 [§0](#0-让-ai-帮你的项目接上搜索推荐)。

> 设计文档：[REQUIREMENTS.md](REQUIREMENTS.md) ｜ [DESIGN.md](DESIGN.md) ｜ 任务与进度：[TASKS.md](TASKS.md) ｜ 压测：[bench/RESULTS.md](bench/RESULTS.md)

---

## 0. 让 AI 帮你的项目接上搜索（推荐）

**主打用法**：把仓库里的 [`skill/searchd/`](skill/searchd/SKILL.md) 交给你的 AI 编码助手，
它就能直接在你自己的项目里把「倒排索引搜索」做出来——不需要你先读完全部 API。

### 三步接入

| 步骤 | 做什么 |
|---|---|
| **① 起服务** | 一键脚本（推荐）：`powershell -File skill/searchd/scripts/install.ps1`（Windows）/ `./skill/searchd/scripts/install.sh`（Linux·macOS），自动生成配置并自检；也可 `docker compose up -d` 或直接跑二进制 |
| **② 装 Skill** | 把 `skill/searchd/` 复制到 AI 工具的 skills 目录，或放进你的项目仓库（`.ai/skills/searchd/`） |
| **③ 说一句话** | 「给这个博客加站内搜索，用已部署的 searchd（http://127.0.0.1:18888）」 |

```powershell
# ② 安装到 DeepSeek Harness 的 skills 目录（Claude Code 等工具同理，放各自的 skills 目录）
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"

# ③ 接入前自检：19 项，只写临时索引，跑完自动清理
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888
```

### 你可以这样说（③ 的具体例子）

装上 Skill 后，下面任意一句都能让 AI 直接开工：

```text
# 博客/内容站
「给这个博客加站内搜索，用已部署的 searchd（http://127.0.0.1:18888）」

# 文档站/知识库
「把 docs 站的文章索引进 searchd，做一个带高亮和拼音联想的搜索页」

# 后台管理
「商品表现在没有搜索，用 searchd 给后台加一个按名称和描述搜的功能，支持筛选」

# 已有搜索但效果差
「现在搜"泛型"搜不到，帮我看下 searchd 的索引 schema 和分词配置对不对」
```

### AI 会照着做什么

Skill 不是一篇长文档，而是**决策树 + 可照抄的配方**：

| Skill 内容 | AI 据此产出 |
|---|---|
| `SKILL.md` §0 前置检查 | 先验 `/healthz`、版本、目标索引是否存在，**不确认就不写代码** |
| `SKILL.md` §4 硬约束（13 条） | 深分页 10000、`size≤100`、`multi_value` 默认 true、中文切词、短语是 AND 近似、聚合字段必须 keyword、缓存与扫描边界…… 一开始就避开坑 |
| `SKILL.md` §7 反模式 | 不用 ES DSL、不每次 `rebuild`、不一条一请求、不把 searchd 当数据库 |
| `recipes/blog-search.md` | 建索引 JSON → search client（6 个方法）→ 生命周期钩子 → `/api/search` → 前端 → 验证命令 |
| `recipes/frontend-integration.md` | 防抖 + `AbortController`、下拉渲染、**高亮安全渲染（防 XSS）**、空态、分页上限 |
| `recipes/backend-sync.md` | 发布/编辑/删除钩子、批量回填、重试与幂等、对账、换分词器的迁移流程 |
| `references/*.md` | 端点/参数/错误码、schema 设计、查询语法、联想、运维配置、排错表 |

### 为什么敢让 AI 直接改代码

- Skill 里的**参数、默认值、错误码、限制**全部按 v1.0.6 的**实测行为**写的，不是猜的
  （例：深分页 400、`/healthz` 裸响应、`keyword` 不折叠大小写、`fields` 单值是字符串多值是数组、聚合 `size≤200`）。
- 自带**冒烟脚本**：AI 改完可以让它跑一遍，19 项覆盖 写入→搜索→高亮→位置→联想→标签聚合→删除→错误分支。
- 接入前先跑冒烟，接入后再跑一次，结果不一致就是接线错了。

### 接入后你会得到什么

```
业务库（真相）──写入/更新/删除──►  searchd 倒排索引
     │                                   │
     │ 按 key 读正文                      │ 检索（相关性 + 业务分）
     ▼                                   ▼
前端搜索页  ◄── /api/search（高亮/联想）──  你的后端（持 token，做字段裁剪）
```

- 站内搜索（相关性排序 + 高亮片段 + 分页）
- 搜索框联想（词项前缀 / 拼音全拼 / 首字母）
- 发布/编辑/删除自动同步索引，历史数据一键回填
- 写入时可选：**HTML 正文自动清洗**、**自动提取标签**（v1.0.4，默认开启）
- **标签聚合 / 分类页**（v1.0.6）：全库 TopN 标签、facet、按分类分组统计，由 searchd 直接返回

### 看真实案例（推荐先读）

两个已落地的案例，含完整提示词、部署形态、验证数据与截图：

| 案例 | 规模 | 结果 |
|---|---|---|
| [案例一：法律科普文章库](docs/CASES-ai-integration.md#案例一201-篇法律科普文章库做成可搜索的-web-阅读站) | 201 篇 Markdown | 一句话需求，AI 在 39 秒内读完 skill 并交付带联想/高亮/分页的 Web 阅读站，`live_docs=201` 对账通过 |
| [案例二：体育文明史博客](docs/CASES-ai-integration.md#案例二15-篇体育文明史博客站内搜索--联想) | 15 篇长文 | AI 从零建站 + 部署 searchd + 导入 + 前端，`docs=15`，`q=举国体制` 命中 8 篇，冒烟 16/16（当时版本 v1.0.5） |

全文：[docs/CASES-ai-integration.md](docs/CASES-ai-integration.md)（含 AI 常犯偏差与接入清单）

### 两种接入方式任选

| | **AI Skill 接入（推荐）** | 手工接入 |
|---|---|---|
| 适合 | 想让 AI 直接改项目代码 | 想自己控制每一步 / 需团队评审 |
| 起点 | [§0](#0-让-ai-帮你的项目接上搜索推荐) ｜ [skill/searchd/SKILL.md](skill/searchd/SKILL.md) | [§1 5 分钟上手](#1-5-分钟上手) ｜ [docs/INTEGRATION-GUIDE.md](docs/INTEGRATION-GUIDE.md) |
| 产出 | 建索引 / 客户端 / 同步钩子 / 前端都按你项目结构落地 | 你按指南逐步自己写 |
| 自检 | `scripts/smoke.ps1`（19 项） | 同一个脚本，两种方式都适用 |

> 开发人员完整接入指南：[docs/INTEGRATION-GUIDE.md](docs/INTEGRATION-GUIDE.md)
> （含 Node/Go 客户端示例、前端安全渲染、错误处理与上线检查清单）。

---

## 1. 5 分钟上手

```bash
# 1) 构建（Go 1.22+）
go build -o searchd ./cmd/searchd

# 2) 启动（默认 0.0.0.0:18888，数据目录 ./data）
./searchd -config config.yaml

# 3) 建索引
curl -X PUT http://127.0.0.1:18888/v1/indices/news -d '{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true}
  }
}'

# 4) 写文档（字段值可为字符串或字符串数组）
curl -X PUT http://127.0.0.1:18888/v1/indices/news/docs/10086 -d '{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "福彩开奖结果",
    "author": "老王",
    "content": "本期福彩双色球开奖，福彩号码公布。",
    "tags": ["福彩", "双色球"]
  }
}'

# 5) 搜索（带字段、高亮、命中位置）
curl -G 'http://127.0.0.1:18888/v1/indices/news/search' \
  --data-urlencode 'q=福彩' --data-urlencode 'highlight=true' --data-urlencode 'with_fields=true'

# 6) 联想：词项前缀 / 拼音 / 首字母
curl -G 'http://127.0.0.1:18888/v1/indices/news/suggest' --data-urlencode 'q=福'
curl -G 'http://127.0.0.1:18888/v1/indices/news/suggest' --data-urlencode 'q=fucai'
```

完整脚本：[examples/quickstart.sh](examples/quickstart.sh)。

## 2. 核心概念

| 概念 | 说明 |
|---|---|
| Index | 一个独立索引（旧版叫 theme） |
| Key | 文档业务主键，唯一；重复写 = 全量覆盖（旧版本立即不可见） |
| Field | 动态字段，可配 `indexed/stored/weight/analyzer/positions/multi_value` |
| Analyzer | `zh`（gse 中文分词）、`en`（小写切分）、`keyword`（整串） |
| Segment | 不可变索引段；写入先进内存表，按阈值落段，后台合并 |
| 位置 | 命中偏移，同时记录「值序号 + token 序号 + 起始 rune 偏移」 |

## 2.5 HTML 正文自动清洗

正文来自富文本编辑器、爬虫或 CMS 时不必自己转纯文本——把字段标记为 HTML 即可：

```json
"content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh","html":true}
```

写入时服务端会：删除 `<script>`/`<style>` 及其内容、删除注释、块级标签转空格、内联标签删除、
解码 `&amp;` / `&lt;` / `&#x4F60;` 等实体、折叠连续空白。**倒排、`GET doc`、高亮全部基于纯文本。**

- 也可全局开启：`data.strip_html: true`（作用于所有可检索的非 `keyword` 字段）。
- 默认关闭，不改变已有数据行为；字段级 `html` 优先于全局开关。
- 想保留原始 HTML 用于展示：另开一个字段 `{"indexed":false,"stored":true}`，不要设 `html`。


## 2.6 自动标签（v1.0.4）

写入时自动从正文提取「最合理的几个标签」，写到派生字段 `auto_tags`（默认开启）：

```json
"content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"}
// 写入后 GET doc 会多出：
// "auto_tags": ["倒排", "索引", "检索"]
```

- **算法**：TF-IDF 变体（tf 饱和 × idf × 标题加权 2x）；过滤单字/纯符号/纯数字/停用词，
  并要求本文词频 ≥2（标题命中的词放宽为 1）；相邻汉字单字会合并成二元词（"泛"+"型"→"泛型"）。
- **动态**：idf 来自**当前语料**，所以随着你持续写作，同一篇文章的标签会变化。
  落盘标签由 `POST /tags/recompute`（等价在线重建）刷新；实时接口每次都按最新语料算。
- **配置**：`auto_tags.enabled`（默认 true）、`size`（默认 5）、`field`、`index`（是否可检索过滤）。
- **`index: false`（默认）**：只存储不检索，不增加倒排体积、不影响检索与联想；
  需要「点标签筛选」时设 `index: true` 后用 `+auto_tags:Go` 过滤。
- 非 `dynamic` 索引且未声明该字段时**跳过**，不会擅自改 schema。

相关接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/v1/indices/{name}/docs/{key}/tags?size=5` | 实时标签（当前语料，不落盘） |
| POST | `/v1/indices/{name}/tags/extract` | 对任意文本抽取 `{title,content,size}` 或 `{fields}` |
| POST | `/v1/indices/{name}/tags/recompute` | 按当前语料重算落盘标签（= 在线重建） |

## 2.7 标签聚合 / 分类页（v1.0.6）

分类功能不需要自己扫库汇总：searchd 直接返回全库标签 TopN、facet 与分组统计。

```bash
# 全库前 20 个标签（默认 field=auto_tags，一行拿到结果）
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"

# 业务标签 + 分类的全库 facet
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"

# 分组统计：每个分类下的 Top 标签
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

**排序统计口径（固定，直接取用）**：

- `count` = **包含该标签的存活文档数**（文档频率，不是词频/出现次数）；同一文档重复值只算 1 次。
- `count` 降序；相同 `count` 按标签字典序升序；`ratio = count/docs`。
- `total_terms` 是过滤后的候选标签总数（不受 `size` 截断）。
- 字段必须是 `keyword`。`auto_tags` 默认 `index:false` → `source=scan`（全库扫描 O(N)）；
  大语料建议 `auto_tags.index: true` 或自建 keyword 标签字段 → `source=index`（倒排快路径）。
- 结果缓存 30 秒（`facets.cache_seconds`），任何写入/重建立即失效。
- 另见 [skill 聚合接口说明](skill/searchd/references/api.md)（§3.5 标签聚合 / facet / 分组统计）。

相关接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/v1/indices/{name}/tags/top` | 全库标签 TopN（`field` / `size` / `min_count` / `sort`） |
| GET | `/v1/indices/{name}/facets` | facet（`fields`）与分组统计（`group_by`） |

## 3. HTTP API
> **对接开发**请看 [docs/INTEGRATION-GUIDE.md](docs/INTEGRATION-GUIDE.md)：从建索引到上线运维的完整接入指南，
> 含 Node/Go/Python 客户端示例、前端接入、错误处理与上线检查清单。下面是速查。

统一响应：`{"code":0,"msg":"ok","request_id":"...","data":{...}}`，非 0 code 同时返回对应 HTTP 状态码。

### 索引

| 方法 | 路径 | 说明 |
|---|---|---|
| PUT | `/v1/indices/{name}` | 创建索引（schema 见上） |
| GET | `/v1/indices` | 索引列表 |
| GET | `/v1/indices/{name}` | schema + stats + memory |
| DELETE | `/v1/indices/{name}` | 删除索引（移入 `.trash`） |
| GET | `/v1/indices/{name}/stats` | 统计 + 内存指标 |
| POST | `/v1/indices/{name}/rebuild` | 按 stored 原文原地重建 |

### 文档

| 方法 | 路径 | 说明 |
|---|---|---|
| PUT | `/v1/indices/{name}/docs/{key}` | 写入/覆盖 |
| GET | `/v1/indices/{name}/docs/{key}` | 读取 stored 字段（多值返回数组） |
| DELETE | `/v1/indices/{name}/docs/{key}` | 删除 |
| POST | `/v1/indices/{name}/docs/bulk` | NDJSON 批量（支持 `Content-Encoding: gzip`） |
| GET | `/v1/indices/{name}/docs/{key}/terms` | **B 端点**：某文档中若干词的全部位置 |

bulk 每行一篇，`{"delete":{"key":"..."}}` 表示删除：

```json
{"key":"1","url":"u1","fields":{"title":"中国 北京","content":"经济 新闻"}}
{"key":"2","url":"u2","fields":{"title":"中国 上海","content":"体育 新闻"}}
{"delete":{"key":"1"}}
```

返回 `received/indexed/updated/deleted/failed` + 逐行错误（最多 100 条）。

### 搜索

`GET /v1/indices/{name}/search`

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | 必填 | 语法：`词`、`+必须`、`-排除`、`field:词`、`"短语"` |
| `fields` | default_fields | 限定字段 |
| `sort` | `score` | `score`/`rel`/`time`/`order`/`freq` |
| `page` / `size` | 1 / 10 | size ≤ 100；`from+size ≤ 10000` |
| `highlight` | false | 返回 HTML 片段 |
| `hl_fields` / `hl_size` / `hl_fragments` / `hl_gap` | 命中字段 / 120 / 2 / 4 | 高亮参数 |
| `positions` | true | 是否返回 `matches` |
| `with_fields` / `include_fields` | false / — | 是否返回 stored 原文 |
| `w_rel` / `w_order` / `w_time` | 索引默认 | 权重覆盖 |
| `k1` / `b` | 索引默认 | BM25 参数覆盖 |

响应：

```json
{"code":0,"msg":"ok","data":{
  "total":1,"page":1,"size":10,"took_ms":0.8,
  "hits":[{
    "key":"10086","url":"https://example.com/a/10086",
    "score":9.87,"rel_score":8.10,"order_int":0.8,"timestamp":1765400000,
    "fields":{"title":"福彩开奖结果","tags":["福彩","双色球"]},
    "highlight":{"content":"本期<em>福彩</em><em>双色球</em>开奖…","tags":["<em>福彩</em>","<em>双色球</em>"]},
    "matches":[{"term":"福彩","field":"content","value_index":0,"positions":[2]}]
  }]
}}
```

- `highlight` 单值字段返回字符串，多值字段返回**按值的数组**；只注入 `<em>`，原文 HTML 已转义。
- `positions` 为 rune 起始偏移；`value_index` 标识多值字段中的第几个值。

### 联想

`GET /v1/indices/{name}/suggest?q=福&size=10&fields=title,content&type=auto&empty=true`

- 含中文 → 词项前缀；纯 ASCII → 拼音（全拼/首字母），`type` 可强制 `term`/`pinyin`。
- 返回 `items[].text / df / fields[] / matched_by`，以及 `mode`（term/pinyin/fallback）、`pinyin_available`、`truncated`、`stale_ms`。

`POST /v1/indices/{name}/suggest/reload` 立即重建联想索引。

### 标签聚合（v1.0.6）

| 方法 | 路径 | 说明 |
---|---|---|
| GET | `/v1/indices/{name}/tags/top` | 全库标签 TopN；`count`=存活文档数，`sort=count\|term`，`size≤200` |
| GET | `/v1/indices/{name}/facets` | 通用 facet（`fields`，最多 8 个）与分组统计（`group_by`）；字段必须 `keyword` |

### 运维

`GET /healthz` → `{"status":"ok","version":"...","uptime_ms":...,"indices":[...],"disk_writable":true}`

## 3.1 安全与限流

服务默认对所有人开放（内网/单机场景）。对公网暴露时必须配置：

```yaml
server:
  token: "your-secret"          # 或 tokens: ["a","b"] 支持多 token
  rate_limit_qps: 50            # 每客户端 IP 的令牌桶
  rate_burst: 50
```

客户端任选一种传法：

```bash
curl -H 'Authorization: Bearer your-secret' ...
curl -H 'X-API-Token: your-secret' ...
```

- 缺失或错误 → `401`（`code=401`）；超限 → `429`，并带 `Retry-After` 头。
- `/healthz` 不鉴权、不限流，便于探活。
- 客户端 IP 优先取 `X-Forwarded-For` 首个，否则用连接地址（前置代理时请确保该头可信）。
- token 用常量时间比较，避免计时侧信道。

## 4. 命令行

```bash
searchd -config config.yaml            # 启动服务
searchd -version                       # 打印版本
searchd segdump -dir data/indices/news/segments/seg_000001 -sample 20
searchd verify  -dir <段目录>            # 全量解码 + 语义校验
searchd rebuild -config config.yaml -index news
searchd snapshot -config config.yaml -index news -out ./snap-news
searchd restore -snapshot ./snap-news -data ./data -index news
```

## 4.1 Web 管理台

浏览器打开 **`http://127.0.0.1:18888/admin`**（页面内嵌在二进制里，无需额外部署、无外部依赖）。

| 区块 | 能做什么 |
|---|---|
| 资源占用 | heap_alloc/inuse/sys、GC 次数与距上次 GC、goroutines，`heap_alloc/next_gc` 进度条 |
| 磁盘占用 | 数据目录总量、每个索引的「总计/段/WAL/原文/倒排/段数」、段级明细 |
| 运行时 | Go 版本、NumCPU/GOMAXPROCS、GC 次数、GOGC 与 GOMEMLIMIT |
| 索引 | schema 表、stats、段列表、原始 JSON；重建索引 / 重建联想 |
| 搜索调试 | 查询语法、fields、sort、分页、高亮/位置/原文、权重覆盖；结果含高亮片段与原始 JSON |
| 文档 / 位置 | 按 key 读取 stored 字段；按 key+terms 查 `matches`（B 端点） |
| 联想 | q/size/type/fields，展示候选 `df` 与命中字段 |

- 页面本身**免鉴权**且不含任何数据；它调用的 `/admin/api/overview` 与 `/v1/*` **仍需 token**。
  服务开启鉴权时，在页面右上角填入 token（保存在浏览器 localStorage），之后请求自动带上。
- 概览每 15 秒自动刷新，只读接口，开销很小。
- 概览接口也可直接用：`curl -H 'Authorization: Bearer <token>' http://127.0.0.1:18888/admin/api/overview`

## 5. 配置

见 [config.yaml](config.yaml)，每项都有默认值与注释；环境变量用 `SEARCHD_` 前缀覆盖，例如：

```bash
SEARCHD_SERVER_ADDR=0.0.0.0:18000 SEARCHD_DATA_PATH=/var/lib/searchd ./searchd
```

关键项：

| 配置 | 默认 | 说明 |
|---|---|---|
| `data.sync` | `interval` | `always` / `interval` / `never`（WAL 落盘策略） |
| `data.segment_docs` | 25000 | 内存表落段阈值（调小可降低内存峰值） |
| `data.merge_factor` | 8 | 合并 fanout |
| `data.merge_max_docs` | 50000 | **单次合并文档上限**（控制合并内存） |
| `data.docstore_cache_bytes` | 64MB | 原文块缓存 |
| `auto_tags.enabled` | true | **写入时自动提取标签**（写到 `auto_tags` 字段；详见 §2.6） |
| `auto_tags.size` | 5 | 每篇最多标签数 |
| `auto_tags.index` | false | 标签字段是否进入倒排（true 时可用 `+auto_tags:词` 过滤） |
| `data.strip_html` | false | **写入时自动清洗可检索字段的 HTML**（去标签/脚本/注释、解码实体、折叠空白）；字段级 `html: true` 可单独开启 |
| `search.warmup_terms` | 200 | 启动后在后台预热的词数（按 df 取前 N） |
| `search.postings_cache_blocks` | 4096 | 每段倒排块缓存条数（0 关闭） |
| `facets.cache_seconds` | 30 | 标签聚合/facet 结果缓存时间（0=不缓存；写入/建立即失效） |
| `facets.max_scan_docs` | 0 | 全库扫描文档数上限（>0 时截断，响应 `partial=true`；0=不限） |
| `server.token` / `server.tokens` | 空 | 静态 token 鉴权（空=不鉴权） |
| `server.rate_limit_qps` | 0 | 按客户端 IP 的令牌桶 QPS 上限（0=不限流） |
| `server.rate_burst` | 0 | 令牌桶容量 |
| `runtime.gc_percent` | 50 | 对应 GOGC；越小堆越紧凑、GC 更频繁 |
| `runtime.memory_limit_mb` | 0 | 对应 GOMEMLIMIT；0 = 不限制。**不要设得接近存活堆**（1M 语料建议 ≥1.5GB 或留 0） |
| `runtime.free_os_memory_seconds` | 300 | 周期性把空闲内存归还操作系统，0 = 关闭 |
| `server.query_timeout` | 5s | 查询超时 |
| `server.ingest_timeout` | 300s | 写入侧超时（替代 HTTP WriteTimeout，避免长 bulk 被断连） |
| `log.slow_query_ms` | 50 | 超过即记录慢查询 |
| `suggest.pinyin` | true | 拼音/首字母联想 |

## 5.9 一键安装脚本（v1.0.5 起）

不想手写配置：用 skill 自带的安装脚本，四种模式 + 自动生成 `config.yaml` + 启动后自检 `/healthz`。

```powershell
# Windows：go 模式（需 Go 1.22+）；也可 -Mode binary / docker / compose
powershell -ExecutionPolicy Bypass -File .\skill\searchd\scripts\install.ps1 -Port 18888

# 换端口 + 自动生成 token（开鉴权）
powershell -ExecutionPolicy Bypass -File .\skill\searchd\scripts\install.ps1 -Port 19000 -WithToken
```

```bash
# Linux / macOS
./skill/searchd/scripts/install.sh --port 18888
./skill/searchd/scripts/install.sh --mode docker --install-dir /opt/searchd
```

| 模式 | 说明 |
|---|---|
| `go`（默认） | 从源码 `go build` 并启动 |
| `binary` | 用现成二进制（`-Binary` 指定） |
| `docker` | 构建镜像 + `docker run`，挂载数据与配置 |
| `compose` | 生成 compose 文件后 `docker compose up -d` |

脚本会做端口预检（已在跑则不重复部署）、自动生成配置（端口/数据目录/可选 token/常用调参）、
启动并轮询 `/healthz`，失败时打印日志尾部告诉你原因。详见
[skill/searchd/recipes/install-and-deploy.md](skill/searchd/recipes/install-and-deploy.md)。


## 6. Docker

### 6.1 docker compose（推荐）

```bash
docker compose up -d          # 构建并启动
docker compose logs -f        # 看日志
docker compose down           # 停止（数据保留在 volume）
```

- 数据目录：宿主机 volume `searchd-data` → 容器 **`/opt/searchd/data`**
- 配置：容器内 `/etc/searchd/config.yaml`（镜像内置 [config.docker.yaml](config.docker.yaml)）
- 端口：默认 `18888`，可用 `SEARCHD_PORT=18000 docker compose up -d` 覆盖
- 健康检查已内置（`/healthz`），`restart: unless-stopped`

### 6.2 直接 docker run

```bash
docker build -t searchd .
docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data \
  --name searchd searchd
curl http://127.0.0.1:18888/healthz
```

### 6.3 用自定义配置

```bash
docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data \
  -v ./config.docker.yaml:/etc/searchd/config.yaml:ro \
  --name searchd searchd
```

> 自定义配置里的 `data.path` 必须指向 `/opt/searchd/data`，否则数据不会落在挂载卷里。
> 也可以只用环境变量覆盖：`-e SEARCHD_SERVER_TOKEN=xxx -e SEARCHD_LOG_LEVEL=debug`。
>
> 数据目录布局：`/opt/searchd/data/indices/<索引名>/...`、`/opt/searchd/data/wal/...`。
> 备份时整目录拷贝，或用 `searchd snapshot`（见 §4 命令行）。

## 7. 已知限制

- **冷启动**：启动时会同步加载分词词典（约 200 MB，耗时约 1 秒），随后在后台预热门词；
  进程就绪后首个查询约 20 ms（未预加载时约 1.5 秒）。启动耗时因此约增加 1 秒，属可预期行为。
- **单机**：无副本、无分布式；靠 WAL + `snapshot` 备份降低风险。
- **内存**：常驻约 200 MB 是 gse 中文词典（固定成本）；100 万文档实测见 [bench/RESULTS.md](bench/RESULTS.md) §4。
  搜索优先时 `runtime.gc_percent` 建议 100–200（GC 更少、延迟更低，代价是内存上升）；内存优先时用 50。`memory_limit_mb` 若要设，必须 ≥ 存活堆的 1.5 倍（1M 语料建议 ≥1.5GB 或留 0），设得过紧会导致 GC 饥饿、批量写入变慢。
- **短语查询**目前是「同子句内 AND」的近似，不校验相邻位置（P2）。
- **深分页**上限 10000，未实现 `search_after`。
- **跨进程锁**未实现（同一数据目录请只起一个实例）。
- 只支持文本倒排：**支持 keyword 字段的标签聚合 / facet / 分组统计**（v1.0.6）；
  无向量、无数值范围查询、无 SQL 式任意聚合与 JOIN。标签字段未进倒排时聚合会全库扫描（O(N)），
  大语料请给标签/分类字段建 keyword 倒排。

## 8. 开发

```bash
go build ./... && go vet ./... && go test ./...
go run ./cmd/datagen -out bench/docs100k.ndjson -docs 100000 -words 40 -zipf 1.8   # 造数据
go run ./cmd/bench -mode write  -base http://127.0.0.1:18888 -index news -file bench/docs100k.ndjson
go run ./cmd/bench -mode search -base http://127.0.0.1:18888 -index news -n 3000 -c 4
```

### 把目录里的文章批量导入

```bash
# 扫描目录下全部 .md/.txt，映射为 title/content/topic/version/file_type/path 字段
go run ./cmd/importer -dir "D:\知识文章\知识文章" -base http://127.0.0.1:18888 -index it-articles -recreate
go run ./cmd/importer -dir <目录> -dry       # 只统计不写入
```

### 接口全量自检

```bash
go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles
go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles -only suggest   # 只跑联想相关
```

Windows 无 cgo，`go test -race` 请用 CI（Linux job）执行。

知识文章语料的完整测试用例（含 curl 示例与预期结果）：[docs/TESTCASES-it-articles.md](docs/TESTCASES-it-articles.md)，
可执行脚本：[examples/it-articles-testcases.ps1](examples/it-articles-testcases.ps1)。

### 给 AI 用的接入 Skill（速查）

完整用法见 [§0 让 AI 帮你的项目接上搜索](#0-让-ai-帮你的项目接上搜索推荐)，目录说明见 [skill/README.md](skill/README.md)。

```powershell
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"   # 安装
powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888
```

Skill 结构：`SKILL.md`（入口/硬约束/反模式）+ `references/`（api、schema、查询、联想、运维、排错）
+ `recipes/`（博客接入、前端、后端同步）+ `scripts/smoke.ps1`（19 项冒烟）。

### 仓库约定（哪些不入库）

`.gitignore` 已屏蔽以下内容，**请勿提交**：

| 类别 | 示例 |
|---|---|
| Go 构建产物 | `searchd`、`searchd.exe`、`*.test.exe`、`dist/`、`bin/` |
| 打包/发布文件 | `*.zip`、`*.tar.gz`、`*.tgz`、`*.7z`、`*.deb`、`*.rpm`、`*.msi` |
| 运行期数据目录 | `data/`、`data-*/`（如 `data-it-articles/`）、`bench/data*/`、`snap*/`、`restore*/` |
| 语料与日志 | `*.ndjson`、`bench/*.log`、`*.log`、`*.err`、`*.out`、`*.pid` |
| 本地配置 | `config-it.yaml`、`cfg-*.yaml`、`smoke-*.yaml`（含本机路径/端口） |
| 覆盖率与剖面 | `cover`、`cover.out`、`*.prof`、`*profile` |
| IDE / OS | `.idea/`、`.vscode/`、`.DS_Store`、`Thumbs.db` |

提交前可自检：`git add -A --dry-run`（应只列出源码/文档/配置模板）。

`.gitattributes` 统一了换行（仓库内 LF、`*.ps1` 检出 CRLF、二进制不参与转换）。

> 若 `git push` 报 `SSL_ERROR_SYSCALL` 或 `Connection was reset`，是 OpenSSL 后端在部分网络环境下握手失败，
> 执行一次 `git config http.sslBackend schannel`（Windows 原生 TLS）即可。

---

## 9. 文档（中英对照）

中文是默认语言，每份文档都有英文版（`*.en.md`）；英文入口：[README.en.md](README.en.md)。

| 文档 | 中文 | English |
|---|---|---|
| 项目总览 | **README.md**（本文件） | [README.en.md](README.en.md) |
| 需求 | [REQUIREMENTS.md](REQUIREMENTS.md) | [REQUIREMENTS.en.md](REQUIREMENTS.en.md) |
| 设计 | [DESIGN.md](DESIGN.md) | [DESIGN.en.md](DESIGN.en.md) |
| 任务与进度 | [TASKS.md](TASKS.md) | [TASKS.en.md](TASKS.en.md) |
| 变更记录 | [CHANGELOG.md](CHANGELOG.md) | [CHANGELOG.en.md](CHANGELOG.en.md) |
| 对接开发指南 | [docs/INTEGRATION-GUIDE.md](docs/INTEGRATION-GUIDE.md) | [docs/INTEGRATION-GUIDE.en.md](docs/INTEGRATION-GUIDE.en.md) |
| AI 对接落地案例 | [docs/CASES-ai-integration.md](docs/CASES-ai-integration.md) | [docs/CASES-ai-integration.en.md](docs/CASES-ai-integration.en.md) |
| 语料测试用例（90+） | [docs/TESTCASES-it-articles.md](docs/TESTCASES-it-articles.md) | [docs/TESTCASES-it-articles.en.md](docs/TESTCASES-it-articles.en.md) |
| 压测结果 | [bench/RESULTS.md](bench/RESULTS.md) | [bench/RESULTS.en.md](bench/RESULTS.en.md) |
| AI Skill 入口 | [skill/searchd/SKILL.md](skill/searchd/SKILL.md) | [skill/searchd/SKILL.en.md](skill/searchd/SKILL.en.md) |
| AI Skill 说明 | [skill/README.md](skill/README.md) | [skill/README.en.md](skill/README.en.md) |

Skill 的 `references/` 与 `recipes/` 同样有英文版，例如
[`api.en.md`](skill/searchd/references/api.en.md)、[`blog-search.en.md`](skill/searchd/recipes/blog-search.en.md)。

### 维护约定（双语）

- 中文文档是**唯一事实来源**，英文版是它的翻译；改内容先改中文，再同步英文。
- 新增文档时**同时**提供同目录的 `X.en.md`，并在本表登记。
- 英文版首行统一带切换条：`> 🌐 [中文](X.md) | **English**`；中文版首行带 `> 🌐 **中文** | [English](X.en.md)`。
- 代码块、命令、JSON、字段名、URL、版本号在两种语言里**逐字一致**，不翻译。
