# searchd 对接开发指南

> 🌐 **中文** | [English](INTEGRATION-GUIDE.en.md)

> 面向**开发人员**。读完这份文档，你可以独立完成：建索引 → 导入数据 → 实现搜索/高亮/联想 → 上线运维。
> 文档对应版本：**v1.0.6**。服务地址示例统一用 `http://127.0.0.1:18888`。
>
> 想给 AI 用的版本见 [skill/searchd/SKILL.md](../skill/searchd/SKILL.md)；
> 两个真实落地案例（提示词、验证数据、截图）见 [CASES-ai-integration.md](CASES-ai-integration.md)；
> 全量接口用例见 [TESTCASES-it-articles.md](TESTCASES-it-articles.md)。

---

## 目录

0. [这是什么](#0-这是什么)
1. [5 分钟跑通](#1-5-分钟跑通)
2. [核心概念](#2-核心概念)
3. [设计你的索引](#3-设计你的索引)
4. [写入数据](#4-写入数据)
5. [实现搜索](#5-实现搜索)
6. [实现联想](#6-实现联想)
7. [后端封装](#7-后端封装)
8. [前端接入](#8-前端接入)
9. [数据同步与运维](#9-数据同步与运维)
10. [性能与容量](#10-性能与容量)
11. [错误码与排错](#11-错误码与排错)
12. [上线检查清单](#12-上线检查清单)
13. [附录：API 速查](#13-附录api-速查)

---

## 0. 这是什么

### 0.1 一句话

**searchd 是一个单机、单二进制、零外部依赖的中文全文检索服务。**
你给它"文档"，它给回"命中的 key、相关性分数、高亮片段和命中位置"；还带词项/拼音联想。

它**不是库**，没有 SDK：你的项目通过 HTTP 调它。所以接入成本低，但也不要指望 `import` 它。

### 0.2 它是什么（能做什么）

| 能力 | 说明 |
|---|---|
| 全文检索 | 中文分词（词典 + 单字回退）、英文切词、精确匹配（`keyword`）三种模式 |
| 多字段 + 动态字段 | 字段随你定（`title`/`content`/`tags`…），可动态注册；支持多值字段 |
| 相关性排序 | 字段加权 BM25 + 可选业务分（置顶/推荐）与时间衰减 |
| 服务端高亮 | 直接返回 `<em>` 包裹的片段，多值字段按值返回数组 |
| 命中位置 | 返回命中词在文档中的偏移（可用于二次过滤或自定义渲染） |
| 联想补全 | 词项前缀 + 拼音全拼 + 首字母，返回热度与命中字段 |
| 写入即生效 | 写完立刻可搜（先进内存表，不等落盘） |
| 批量导入 | NDJSON bulk，支持 gzip，单行失败不拖累其它行 |
| 在线运维 | 在线重建索引、快照备份/恢复、Web 管理台（资源/磁盘/搜索调试/主题切换） |
| 轻量部署 | 单二进制或 Docker（compose 一键起），无 JVM、无集群、无外部存储 |
| 安全 | 静态 token 鉴权、按客户端 IP 限流、常量时间比较 |

**适用规模**：单机 **≤100 万文档**（实测 1M：写入约 2950 docs/s、单常见词 P99 约 18.6ms、
索引体积约 1.09× 原文、常驻内存约 265MB）。

### 0.3 它不是什么（先划清边界，避免走弯路）

| 它**不是** | 意味着 |
|---|---|
| **不是数据库** | 只存检索所需（倒排 + stored 字段）；业务数据仍以你的库为准，`key` 是唯一外部标识 |
| **不是 Elasticsearch** | 没有通用 DSL / 数值 facet / 向量检索；查询语法只有 `q=词 +必含 -排除 field:词 "短语"`。v1.0.6 仅补了 **keyword 字段的标签聚合**（§4.7） |
| **不是分布式** | 单机单实例，没有副本与分片；一个数据目录只能起一个进程 |
| **不是实时数仓** | 不支持 JOIN、SQL 式任意聚合、复杂分析；v1.0.6 的标签 TopN / facet / 分组统计是唯一聚合能力，更多报表请在业务库做 |
| **不支持深翻页** | 最多翻到第 10000 条（`page*size ≤ 10000`），更深要换游标方案 |
| **短语不是精确相邻** | `"类型参数"` 是"两个词都要出现"的近似，不校验相邻位置 |
| **没有结果缓存/游标** | 无 `search_after`、无查询结果缓存 |
| **不做内容加工** | 不抓取、不清洗 HTML、不做摘要；写入前请自己转成纯文本 |

### 0.4 什么时候该用 / 不该用

| 场景 | 建议 |
|---|---|
| 博客/内容站/文档站/后台的站内搜索 | ✅ 很合适：数据量小、要中文分词、要高亮与联想 |
| 需要"输入即提示"的联想 | ✅ 内置词项 + 拼音 |
| 单机、希望一条命令起服务 | ✅ 单二进制 |
| 需要多副本、高可用、水平扩展 | ❌ 换 Elasticsearch/OpenSearch 或自建分片方案 |
| 需要聚合报表、复杂过滤、向量检索 | ❌ 不在能力范围（标签/分类的 TopN 与分组统计除外，见 §4.7） |
| 数据量 >100 万且持续增长 | ⚠️ 需评估分索引或换方案 |
| 要"翻到第 10 万条结果" | ❌ 深翻页不支持 |

---

## 1. 5 分钟跑通

### 1.1 启动服务

**最省事：用一键安装脚本**（自动生成配置 + 启动后自检，支持 go/binary/docker/compose 四种模式）：

```powershell
# Windows：go 模式（需 Go 1.22+）
powershell -ExecutionPolicy Bypass -File <repo>\skill\searchd\scripts\install.ps1 -Port 18888
```

```bash
# Linux / macOS
<repo>/skill/searchd/scripts/install.sh --port 18888
```

手工启动也行：

```bash
# 单二进制，无外部依赖
./searchd -config config.yaml

# 或 Docker（数据目录固定 /opt/searchd/data）
docker build -t searchd . && docker run -d -p 18888:18888 \
  -v searchd-data:/opt/searchd/data --name searchd searchd

# 或 compose
docker compose up -d
```

> 部署细节（四种模式对比、脚本参数、容器路径约束、失败排查）见
> [../skill/searchd/recipes/install-and-deploy.md](../skill/searchd/recipes/install-and-deploy.md)。

确认活着：

```bash
curl http://127.0.0.1:18888/healthz
# {"status":"ok","version":"v1.0.6","uptime_ms":1234,"indices":[],"disk_writable":true}
```

> `/healthz` 是**裸响应**，没有 `code/msg/data` 信封。其它接口都是统一信封，别用同一个解析器。

### 1.2 建索引

```bash
curl -X PUT http://127.0.0.1:18888/v1/indices/blog \
  -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "cover":   {"indexed":false,"stored":true}
  }
}'
# {"code":0,"msg":"ok","data":{"name":"blog","created":true}}
```

### 1.3 写两篇文档

```bash
curl -X PUT http://127.0.0.1:18888/v1/indices/blog/docs/post-1 \
  -H 'Content-Type: application/json' -d '{
  "url": "https://blog.example.com/posts/go-generics",
  "order_int": 0.9,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "泛型的类型参数与约束是 Go 1.18 引入的核心能力。",
    "tags": ["Go", "泛型"],
    "category": "技术"
  }
}'
# {"code":0,"data":{"key":"post-1","result":"created"}}

curl -X PUT http://127.0.0.1:18888/v1/indices/blog/docs/post-2 \
  -H 'Content-Type: application/json' -d '{
  "url": "https://blog.example.com/posts/redis-client",
  "timestamp": 1765500000,
  "fields": {
    "title": "Redis 客户端封装",
    "content": "连接池、超时与命令封装实践。",
    "tags": ["Redis"],
    "category": "技术"
  }
}'
```

### 1.4 搜一下

```bash
curl -s -G "http://127.0.0.1:18888/v1/indices/blog/search" \
  --data-urlencode "q=泛型" \
  --data-urlencode "highlight=true" \
  --data-urlencode "with_fields=true"
```

返回（简化）：

```json
{"code":0,"msg":"ok","request_id":"...","data":{
  "total":1,"page":1,"size":10,"took_ms":0.4,
  "hits":[{
    "key":"post-1","url":"https://blog.example.com/posts/go-generics",
    "score":9.31,"rel_score":9.31,"order_int":0.9,"timestamp":1765400000,
    "fields":{"title":["Go 泛型编程实战"],"tags":["Go","泛型"],"category":["技术"]},
    "highlight":{"title":"Go <em>泛型</em>编程实战",
                 "content":"<em>泛型</em>的类型参数与约束是 Go 1.18 引入的核心能力。"}
  }]}
}
```

到这里链路就通了。剩下的是把这四步产品化。

---

## 2. 核心概念

| 概念 | 一句话解释 | 你需要关心什么 |
|---|---|---|
| **索引（Index）** | 一个独立的检索库，用名字区分（`blog`、`docs`） | 一个业务域一个索引，不要混用 |
| **文档（Document）** | 一条被检索的记录 | 一条文档 = 一个 `key` |
| **key** | 文档的唯一标识，**由你提供** | 用业务主键（`post-123`），不要用会变的标题 |
| **字段（Field）** | 文档里的可检索/可展示属性 | 字段名你自己定，但必须在 schema 里声明 |
| **schema** | 字段清单 + 每个字段的属性 | 建索引时一次性定，改动代价大（见 §3.4） |
| **analyzer** | 字段的分词方式 | 中文正文用 `zh`，精确匹配字段用 `keyword` |
| **相关性分（rel_score）** | BM25 算出的文本相关程度 | 决定"谁更相关" |
| **业务分（order_int）** | 你给的排序权重（置顶/推荐） | 默认不参与排序，需要显式开启（见 §5.7） |
| **位置（positions）** | 命中词在文档中的偏移 | 用于高亮和"这个词出现在哪" |
| **段（Segment）** | 内部存储单元，对你是透明的 | 只有看 `/stats` 的 `segments` 时才需要关心 |

> 能力边界与适用场景见 [§0.2 / §0.3](#0-这是什么)。

---

## 3. 设计你的索引

### 3.1 字段属性怎么选

| 属性 | 默认 | 什么时候要改 |
|---|---|---|
| `indexed` | true | 纯展示字段（封面图、原始 HTML）设 `false`，不进倒排更省空间 |
| `stored` | true | 只要检索不要原文可设 `false`；**但 `rebuild` 要求 indexed 字段都 stored** |
| `positions` | true | 不需要高亮/位置时设 `false` 省体积（高亮会自动用到位置） |
| `multi_value` | **true** | 要**禁止数组**必须显式 `false`（否则业务传数组也会入库） |
| `html` | false | `true` 时写入前把该字段值当 HTML 清洗成纯文本（见 §3.3） |
| `weight` | 1.0 | 标题给 2–3，正文 1，标签 1–1.5。**是相对值**，别给 10/100 |
| `analyzer` | `zh` | 见下表 |

| analyzer | 行为 | 适合字段 |
|---|---|---|
| `zh` | 中文分词（会切词） | `title`、`content`、`summary` |
| `en` | 按空白/标点切分、小写 | 纯英文正文、代码注释 |
| `keyword` | 整串当一个词，精确匹配 | `category`、`status`、`slug`、`author` |

> `keyword` 的价值：`q=category:技术` 精确命中；而 `q=category:技` 不会命中（整串不匹配）。

**大小写与空白差异（容易踩坑）**：

| analyzer | 大小写 | 空白 |
|---|---|---|
| `zh` / `en` | **折叠**（统一小写）：`title:Go` 与 `title:go` 结果相同 | 作为分隔符切分 |
| `keyword` | **不折叠**：`Tech`、`tech`、`TECH` 是三个不同值 | **不 trim**：写入 `" 技术"` 与 `"技术"` 是两个不同值 |

所以枚举字段要保证"写入值"与"查询值"逐字节一致。入索引前建议统一做 `trim` + 大小写规范化
（例如一律存小写），否则会出现"明明写入了却查不到"。

### 3.2 三个典型 schema

**博客/内容站**（见 §1.2 的完整 JSON）

- `default_fields` 只放 `title`、`content`（正文类）。
- `category`/`author`/`slug` 用 `keyword`，**不要**放进 `default_fields`（否则污染相关性）。
- `cover` 只存储不检索。

**文档站/知识库**

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":2.5,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "heading":  {"indexed":true,"stored":true,"weight":2.0,"analyzer":"zh"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "version":  {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "path":     {"indexed":true,"stored":true,"weight":0.3,"analyzer":"keyword"}
  }
}
```

**后台管理/商品表**

```json
{
  "dynamic": false,
  "default_fields": ["name", "description"],
  "fields": {
    "name":        {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "description": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "sku":         {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "brand":       {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "status":      {"indexed":true,"stored":true,"weight":0.3,"analyzer":"keyword"}
  }
}
```

> `"dynamic": false` 让"写错字段名"直接报 400，适合字段已确定的场景。

### 3.3 正文预处理（很重要）

1. **HTML 可以让服务端自动清洗**：字段声明 `"html": true` 后，写入时自动去标签/脚本/注释、
   解码实体、折叠空白，再进倒排与 stored。这样 `content` 里可以直接传富文本正文，
   搜索、`GET doc`、高亮拿到的都是纯文本。
   也可以在配置里开 `data.strip_html: true`，对所有可检索的非 `keyword` 字段一刀切清洗。
   ```json
   "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh","html":true}
   ```
   处理范围：删除 `<script>`/`<style>` 及其内容、删除注释、块级标签变空格、内联标签删除、
   解码 `&amp;`/`&lt;`/`&#x4F60;` 等实体、折叠连续空白。
   默认关闭（不改变已有数据行为）；字段级 `html` 优先于全局开关。
   > 提醒：清洗输出是**纯文本**（可能含 `<` `>` 字面量）。前端渲染时请用 `textContent`
   > 或先转义，不要直接 `innerHTML`（高亮片段则由服务端转义，可安全渲染 `<em>`）。
2. **需要保留原始 HTML**：另开一个字段（`"indexed": false, "stored": true`，不设 `html`），
   用于原文展示/审计；检索字段只放清洗后的纯文本。
3. **标签、分类这类枚举值**用 `keyword`，别用 `zh`。`zh` 的语义是"包含相关词"，不是"等于"：
   词典收录的词保持完整（`技术`、`电力` 都是词条），但**复合值会被拆开**
   （`电力负荷预测` → `电力`/`负荷`/`预测`），**词典未收录的值会退化成单字**
   （`泛型` → `泛`/`型`）。于是 `category:负荷`、`category:型` 会产生假阳性，
   而且切分结果随词典版本变化、不可复现。`keyword` 把整串当一个 token，
   保证"分类值完全等于才命中"。
4. **`order_int` 归一化**到 0–1（或与 `order_max` 匹配）：置顶 0.9、普通 0.1。跨度太大会压过相关性。

### 3.4 字段改动的代价

| 变更 | 做法 | 代价 |
|---|---|---|
| 加新字段 | `dynamic:true` 直接写；或加进 schema 后重写文档 | 低（旧文档该字段为空） |
| 改权重 / 改 analyzer / 关字段 | `POST /rebuild` 全量重分析 | 中（CPU/IO 高，在线执行但耗资源） |
| 删字段 | 需要 `rebuild` 才彻底清掉旧倒排 | 中 |

> `rebuild` 要求所有 `indexed:true` 的字段 `stored:true`，否则返回 400。
> 这也是"想要以后能改分词器，就一定要存原文"的原因。

---

## 4. 写入数据

### 4.1 单条写入 / 覆盖

```
PUT /v1/indices/{name}/docs/{key}
```

```json
{
  "url": "https://blog.example.com/posts/go-generics",
  "order_int": 0.9,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "正文纯文本……",
    "tags": ["Go", "泛型"]
  }
}
```

- **同 key 再写 = 全量覆盖**，旧版本的词立即搜不到。
- `key` 出现在 URL 路径里，**必须由客户端编码**（`encodeURIComponent` / `url.PathEscape`）：

  ```javascript
  const path = `/v1/indices/blog/docs/${encodeURIComponent(key)}`;   // 前端/Node
  ```

  ```go
  p := "/v1/indices/blog/docs/" + url.PathEscape(key)                 // Go
  ```

  服务端会把路径解码一次后得到原始 key，因此中文、空格、`#`、`%` 都能正确写入与读取。
  **key 允许包含 `/`**（层级 key，如 `2026/12/post-1`）：服务端用通配路由匹配，写/读/删都可用；
  只有 B 端点（`/docs/{key}/terms`）要求 key 不含 `/`。
  空 key（`PUT /docs/`）返回 400。
- 字段值可以是字符串，也可以是字符串数组（数组要求该字段 `multi_value != false`）。
- 单文档字段值合计上限 4MB；请求体上限看 `server.max_body_bytes`（默认 32MB，超了 413）。

返回：`{"code":0,"data":{"key":"post-1","result":"created"}}`（覆盖时为 `"updated"`）。

### 4.2 删除

```
DELETE /v1/indices/{name}/docs/{key}
```

- 立刻不可见（不用等合并）。
- **幂等**：删不存在的 key 也返回 200 + `{"deleted":false}`，不要当错误。

### 4.3 批量写入（推荐）

```
POST /v1/indices/{name}/docs/bulk
Content-Type: application/x-ndjson
```

请求体是 NDJSON，每行一个操作：

```
{"key":"post-1","url":"https://...","fields":{"title":"标题一","content":"正文"}}
{"key":"post-2","fields":{"title":"标题二","content":"正文"}}
{"delete":{"key":"post-3"}}
```

响应：

```json
{"code":0,"data":{"received":3,"indexed":2,"updated":0,"deleted":1,"failed":0,
                  "errors":[],"took_ms":11}}
```

- 单行失败不影响其它行；失败明细在 `errors[]`（`line`/`key`/`msg`，最多 100 条）。
- **批量大小建议 500–2000 行**；太大容易触发 413 或写超时。
- 支持 gzip：`Content-Encoding: gzip`，大批量导入时能明显减少传输时间。

### 4.4 历史数据导入

```python
# Python 示例（伪代码，配合你自己的 ORM）
import requests, json, time

BASE = "http://127.0.0.1:18888"
INDEX = "blog"
BATCH = 1000

def bulk(docs):
    lines = "\n".join(json.dumps({
        "key": f"post-{d.id}",
        "url": d.url,
        "timestamp": int(d.published_at.timestamp()),
        "fields": {"title": d.title, "content": d.plain_text,
                   "tags": d.tags or [], "category": d.category or ""},
    }, ensure_ascii=False) for d in docs)
    r = requests.post(f"{BASE}/v1/indices/{INDEX}/docs/bulk",
                      data=lines.encode("utf-8"),
                      headers={"Content-Type": "application/x-ndjson"}, timeout=120)
    r.raise_for_status()
    body = r.json()
    if body["data"]["failed"]:
        print("失败行:", body["data"]["errors"][:5])

offset = 0
while True:
    docs = Post.objects.filter(deleted_at__isnull=True)[offset:offset+BATCH]
    if not docs:
        break
    bulk(docs)
    offset += BATCH
    time.sleep(0.05)          # 给服务端一点喘息（可选）
```

导入完成后核对：

```bash
curl -s http://127.0.0.1:18888/v1/indices/blog/stats
# "docs" 应接近业务表计数
```

### 4.5 写入时机

- **写成功即可见**（先进内存表），不需要 sleep 等"刷新"。
- 服务端按 `data.segment_docs`（默认 25000）或内存阈值自动落段；落段后才进磁盘与联想索引（联想见 §6.4）。
- 写入是串行的：**不要并发写同一个 key**，否则业务语义取决于服务端版本序（后写覆盖前写）。

### 4.6 自动标签（v1.0.4，默认开启）

写入时自动从正文里提取「最合理的几个标签」，写进派生字段 `auto_tags`。
**你不需要在业务代码里算标签**——`PUT` 完之后 `GET doc` 就能看到。

```bash
curl -X PUT .../v1/indices/blog/docs/post-1 -d '{"fields":{
  "title":"倒排索引原理",
  "content":"倒排索引把词映射到文档，倒排结构支撑检索，倒排索引是搜索引擎的核心。"
}}'

curl -s .../v1/indices/blog/docs/post-1
# fields: {"title":[...], "content":[...], "auto_tags":["倒排","索引","检索"]}
```

#### 怎么算出来的（决定你怎么用）

| 环节 | 做法 |
|---|---|
| 候选 | 正文 token（跳过 `keyword` 字段，分类/状态不参与）+ **相邻汉字单字合并**（`泛`+`型`→`泛型`） |
| 打分 | TF-IDF 变体：`tf 饱和 × idf × 标题加权(默认 2x)` |
| 降噪 | 过滤停用词、单字、纯数字/纯符号；要求本文词频 ≥ `min_tf`（默认 2，标题命中的词放宽为 1）；**纯英文词需至少 2 篇文档出现过**（挡掉代码标识符）；汉字词不以虚词结尾（挡掉 `折叠为`） |
| idf 来源 | **全库 df**（当前语料），按 `df_cache_seconds` 缓存 |

#### 为什么"标签会动态变化"

`idf` 用的是**当前语料统计**。你持续写文章 → 某些词的 df 变高 → idf 下降 → 排序与入选会变。
这是设计意图（标签跟随语料演化），但也意味着**不要把它当固定值缓存**。

| 你要的 | 用什么 |
|---|---|
| 每次实时拿最新标签（跟随语料） | `GET /v1/indices/{name}/docs/{key}/tags?size=5` |
| 写文章前就想预估标签 | `POST /v1/indices/{name}/tags/extract`（传 `title`/`content`，文档还没入库也能算） |
| 刷新已落盘的 `auto_tags` 字段 | `POST /v1/indices/{name}/tags/recompute`（等价在线重建） |

```bash
# 实时标签
curl -s -G ".../v1/indices/blog/docs/post-1/tags" --data-urlencode "size=5"
# {"data":{"key":"post-1","tags":[{"term":"倒排","score":2.31,"tf":3,"df":7}, ...],"dynamic":true}}

# 预估标签（发布前预览）
curl -s -X POST .../v1/indices/blog/tags/extract \
  -H 'Content-Type: application/json' \
  -d '{"title":"Redis 缓存设计","content":"缓存穿透 缓存雪崩 缓存一致性","size":3}'

# 重算落盘标签
curl -s -X POST .../v1/indices/blog/tags/recompute
```

- `score` 是排序依据（不是概率，别当置信度展示）；`tf`/`df` 可用于调试。
- **已知局限**：技术文章里贴了代码时，代码标识符（如 `myint`、`vkey`）可能被提为标签
  —— 它们确实是"本文字频高且跨多篇出现过"的词。三条应对：把这类词加进 `auto_tags.stopwords`、
  提高 `auto_tags.min_tf`、或直接用实时接口按需过滤展示。
- 返回 `dynamic:true` 是提示：结果随语料变化。

#### 配置

```yaml
auto_tags:
  enabled: true            # 默认开启；关掉后写文章不再产生 auto_tags
  size: 5                  # 每篇最多几个（1..32）
  field: "auto_tags"       # 派生字段名
  index: false             # 默认只存储不检索（不占倒排、不影响检索与联想）
  min_df: 0                # 0=不按文档频率过滤（标签恰恰来自"本文独有的词"）
  min_tf: 2                # 本文最小词频；标题命中的词放宽为 1
  title_fields: ["title"]  # 标题类字段
  title_boost: 2.0
  min_runes: 2             # 最短标签长度（过滤单字）
  max_runes: 24
  stopwords: ""            # 追加停用词（逗号分隔）
  df_cache_seconds: 30     # 全库词频快照缓存；0=每次重算（写入吞吐会下降）
```

#### 想「点标签筛选文章」怎么办

默认 `index: false`——标签**不**进倒排，所以不能用 `+auto_tags:倒排` 过滤。
要这个能力，把它改成 `index: true`：

```yaml
auto_tags:
  index: true
```

- 之后 `?q=+auto_tags:倒排` 能过滤。
- 代价：标签进倒排，索引体积略增、该字段参与检索范围（若你在 `fields` 里带上它）。
- **注意**：改这个开关后，已有文档的 `auto_tags` 需要 `tags/recompute`（或重建）才会进入倒排。

> 字段名 `auto_tags` 若已在你 schema 里声明，就以你的声明为准
> （要求 `keyword` + `multi_value: true`；否则写入会被拒或行为不符）。

#### 接入建议

- **不要**把 `auto_tags` 当成唯一分类：它是"文章关键词"，不是"栏目"。栏目/分类还是你业务自己填的 `category`。
- 展示时可以直接读 `GET doc` 的 `auto_tags`；想让它随语料更新，定期跑 `tags/recompute`（低峰、按需）。
- 批量回填历史数据时，标签会在**写入时**就生成（用的是回填当时的语料统计）；
  全部回填完再跑一次 `tags/recompute` 让标签贴合最终语料。

### 4.7 标签聚合与分类页（v1.0.6）

分类页、标签云、侧边栏「热门标签」不需要你自己遍历文章汇总：searchd 直接返回统计结果。
一个前提：**标签/分类字段必须用 `analyzer: "keyword"`**（`zh` 会把值切成词，聚合出来不是业务标签）。

```bash
# 全库前 20 个标签：默认取 auto_tags，count = 包含该标签的存活文档数
curl -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
# 想要你自己写的业务标签：&field=tags

# 通用 facet（多字段）
curl -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags,category&size=10"

# 分组统计：每个分类下各有多少篇、组内 Top 标签
curl -s "http://127.0.0.1:18888/v1/indices/blog/facets?fields=tags&group_by=category&group_size=20"
```

**排序统计口径（固定，客户端不需要再算）**：

| 项 | 规则 |
|---|---|
| `count` | 包含该值的**存活文档数**（文档频率，不是词频/出现次数） |
| 同文档重复值 | 只计 1 次；多值字段每个不同值各计 1 次 |
| 排序 | `count` 降序；`count` 相同按值字典序升序 |
| `ratio` | `count / docs`；分组时组内 `ratio` 的分母是该组文档数 |
| `total_terms` / `total_groups` | 过滤后的候选总数，不受 `size` / `group_size` 截断影响 |
| 已删文档 | 不计入（聚合基于存活文档） |

**性能与路径**（响应里的 `source` 可观测）：

- `source=index`：字段已进倒排且无 `group_by`，走倒排计数，快且精确；适合大语料。
- `source=scan`：字段未进倒排（`auto_tags` 默认如此），或用了 `group_by`；全库扫描 O(N)。
  大站建议给标签/分类字段建 keyword 倒排（或 `auto_tags.index: true` 后 `tags/recompute`）。
- 结果有缓存（`facets.cache_seconds`，默认 30 秒），任何写入/重建都会立即使其失效。
- `facets.max_scan_docs > 0` 可限制单次扫描量；截断时响应 `partial=true`，计数不完整，不要当精确值展示。

后端示例（不要把这些细节暴露给浏览器）：

```js
// GET /api/home/facets → 标签云 + 分类
app.get("/api/home/facets", async (_req, res) => {
  const [top, cats] = await Promise.all([
    searchClient.tagsTop({ field: "tags", size: 20 }),       // /tags/top
    searchClient.facets({ fields: "tags", groupBy: "category", groupSize: 20, size: 10 }),
  ]);
  res.json({ tags: top.items, categories: cats.groups });    // items/groups 直接可渲染
});
```

- 分类页有「分类 -> 文章列表」需求时：列表仍用 `/search?q=+category:tech` 取 key，聚合只负责导航数字与标签。
- 聚合只支持 keyword 字段；字段不存在、非 keyword、`stored:false`（且未进倒排）、
  `size>200`、`group_size>200`、`sort` 非法都会返回 **400**（见 skill `references/troubleshooting.md`）。

---

## 5. 实现搜索

### 5.1 接口

```
GET /v1/indices/{name}/search
```

| 参数 | 必填 | 默认 | 说明 |
|---|---|---|---|
| `q` | ✅ | — | 查询串，语法见 §5.2 |
| `fields` | — | 索引 `default_fields` | 限定检索字段，逗号分隔 |
| `sort` | — | `score` | `score` / `rel` / `time` / `order` / `freq` |
| `page` | — | 1 | 从 1 开始 |
| `size` | — | 10 | 最大 100（超出夹到 100） |
| `highlight` | — | false | 返回 `<em>` 高亮片段 |
| `hl_fields` | — | 命中字段 | 限定高亮字段 |
| `hl_size` | — | 120 | 片段最大 rune 数 |
| `hl_fragments` | — | 2 | 每字段片段数上限 |
| `hl_gap` | — | 4 | 小于该间隔的命中合并 |
| `positions` | — | false | 返回 `matches`（`highlight=true` 时自动开） |
| `with_fields` | — | false | 返回 stored 原文 |
| `include_fields` | — | — | 配合 `with_fields` 只返回指定字段 |
| `w_rel` / `w_order` / `w_time` | — | 索引设置 | 权重覆盖（`>0`、`!=0` 才生效） |
| `k1` / `b` | — | 1.2 / 0.75 | BM25 参数覆盖（`>0` 才生效） |

### 5.2 查询语法

| 写法 | 含义 | 例子 |
|---|---|---|
| `词` | 普通词（空格分隔 = OR，分数累加） | `q=泛型 约束` |
| `+词` | 必须包含 | `q=+泛型 +约束` |
| `-词` | 排除 | `q=泛型 -测试` |
| `字段:词` | 限定字段 | `q=category:技术`、`q=topic:Go泛型编程实战` |
| `"短语"` | 短语（**AND 近似，不校验相邻**） | `q="类型参数"` |
| 组合 | 以上可混用 | `q=+泛型 -测试 category:技术` |

限制：`q` ≤ 1024 字节、子句 ≤ 32 个、空 `q` → 400、未知字段 → 400。

### 5.3 响应字段

| 字段 | 含义 |
|---|---|
| `total` | 精确匹配总数（可直接做"共 N 条"） |
| `page` / `size` | 回显分页 |
| `took_ms` | 服务端耗时 |
| `hits[].key` | 文档 key |
| `hits[].url` | 你写入时的 url |
| `hits[].score` | 总分（相关性 + 业务分） |
| `hits[].rel_score` | 纯相关性 |
| `hits[].order_int` / `timestamp` | 排序元数据 |
| `hits[].fields` | stored 原文（`with_fields=true`）：**单值是字符串，多值是数组** |
| `hits[].highlight` | 高亮片段（单值→字符串，多值→数组） |
| `hits[].matches` | 位置（`positions=true`） |

> 注意：搜索响应**不返回** `version` 与 `terms`（两者仅在服务端内部用于排序决胜与位置回填）。
> 想看分词结果请用 §5.9 的方法。

### 5.4 分页

- `page` 从 1 开始，`size ≤ 100`。
- **硬上限**：`(page-1)*size + size ≤ 10000`，否则返回 **400**。
- 深翻页替代方案：按时间/ID 游标浏览（例如只搜 `sort=time` 的前 N 页），不要硬翻。

```javascript
// 前端兜底：超过上限就别展示"下一页"
const MAX_OFFSET = 10000;
const canNextPage = (page + 1) * size <= MAX_OFFSET;
```

### 5.5 排序

| `sort` | 依据 | 典型用途 |
|---|---|---|
| `score`（默认） | 相关性 + 业务分 | 通用搜索 |
| `rel` | 只看相关性 | 排查"业务分是否压过了相关性" |
| `time` | `timestamp` 降序 | 最新优先 |
| `order` | `order_int` 降序 | 置顶/权重 |
| `freq` | 词频降序 | "最热"体验 |

同分时的稳定次序：`score ↓ → order_int ↓ → timestamp ↓ → version ↓ → segId ↑ → localId ↑`，**结果可复现**。

### 5.6 高亮

```bash
curl -s -G ".../search" --data-urlencode "q=泛型" \
  --data-urlencode "highlight=true" --data-urlencode "hl_size=80" \
  --data-urlencode "hl_fragments=1"
```

- 只注入 `<em>`，**原文 HTML 已转义**（不会执行脚本）。
- JSON 里看到 `\u003cem\u003e` 是转义，解析后就是 `<em>`。
- 多值字段返回**按值的数组**：`"tags": ["<em>泛型</em>", "并发"]`。
- 前端渲染必须"先转义再还原 `<em>`"（见 §8.3）。

### 5.7 业务分怎么开

| 目标 | 做法 |
|---|---|
| 只要相关性 | 保持 `settings.order_weight = 0`（默认） |
| 置顶/推荐 | 写 `order_int`（0–1），索引设 `order_weight > 0`，或查询加 `w_order=3` |
| 最新优先 | 直接用 `sort=time`（比开 `time_weight` 直观） |

验证业务分没把相关性搞坏：同一 query 分别用 `sort=score` 与 `sort=rel` 对比头部结果。

### 5.8 位置（可选）

`positions=true` 时：

```json
"matches":[{"term":"泛","field":"content","value_index":0,"positions":[12,88]}]
```

- `positions` 是**值内 rune 偏移**（不是字节、不是 token 序号）。
- `value_index` 表示多值字段第几个值。
- 只需要高亮时不用开 `positions`（高亮内部会用位置，响应不必带）。

### 5.9 调试排序与分词的推荐顺序

1. `?q=词` 看默认排序。
2. `?q=词&sort=rel` 看纯相关性。
3. `?q=词&with_fields=true` 确认命中的是哪个字段。
4. **想确认某个词有没有进倒排**：用 B 端点
   `GET /v1/indices/{name}/docs/{key}/terms?terms=泛`，能查到位置说明该 term 存在；
   或用联想 `GET .../suggest?q=泛` 看词典里有哪些 term。
5. 还不满意再调 `k1`/`b` 或字段 `weight`（改权重需要 rebuild）。

---

## 6. 实现联想

### 6.1 接口

```
GET /v1/indices/{name}/suggest?q=<前缀>&size=10
```

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | — | 前缀 |
| `size` | 10 | 最大 50 |
| `fields` | 全部 | 只返回出现在这些字段的词 |
| `type` | `auto` | `auto` / `term` / `pinyin` |
| `empty` | true | `q` 空时是否返回（热门词或空数组） |

```json
{"code":0,"data":{
  "items":[
    {"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
    {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}
  ],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

| 字段 | 用途 |
|---|---|
| `items[].text` | **显示在下拉里的文本** |
| `items[].df` | 热度（已按降序排好），可转成"热门"标记 |
| `items[].fields` | 命中字段，可显示"标题/正文"来源 |
| `items[].matched_by` | `term` / `full_pinyin` / `initials` |
| `mode` | 本次模式：`term` / `pinyin` / `fallback` |
| `pinyin_available` | 拼音是否可用（false 就别做拼音提示） |
| `truncated` | 命中太多被截断（提示用户多输入一个字） |

### 6.2 三种模式

| 用户输入 | `type=auto` | 说明 |
|---|---|---|
| 中文 `泛` | 词项前缀 | 高频场景 |
| ASCII `fucai`/`fx` | 拼音全拼/首字母 | 需要 `suggest.pinyin=true` |
| 混排 | 按 `type` 强制 | `type=term` 只看词项 |

> **关键**：词项前缀匹配的是**词典里真实存在的词**。中文分词会把 `泛型` 切成 `泛`+`型`，
> 所以 `q=泛型` 可能没有候选，而 `q=泛` 有。输入框应该用"用户输入的前 1–3 个字"发请求，
> 不要等输入完整词。

### 6.3 前端交互要点

- 防抖 150–250ms，至少 1 个字符再请求。
- 用 `AbortController` 或请求序号丢弃过期响应。
- 候选点击后把 `text` 填进输入框并直接发起搜索。
- 候选为空时**收起下拉**，不要显示错误。

### 6.4 新鲜度

- 联想索引由段内词典构建：新词落段后、且 `suggest.refresh_interval` 到期（默认 5s），下一次请求会顺带重建。
- 想立刻可见：`POST /v1/indices/{name}/suggest/reload`。
- 写入后马上联想不到，先 reload 一次确认；仍不行再查 §11。

---

## 7. 后端封装

**原则**：浏览器只调你自己的接口，searchd 的 token 留在服务端。

### 7.1 Node.js 客户端（完整示例）

```javascript
// searchd-client.js
const BASE = process.env.SEARCHD_BASE || "http://127.0.0.1:18888";
const TOKEN = process.env.SEARCHD_TOKEN || "";
const INDEX = process.env.SEARCHD_INDEX || "blog";

async function call(path, init = {}) {
  const headers = { ...(init.headers || {}) };
  if (init.body) headers["Content-Type"] = "application/json";
  if (TOKEN) headers["Authorization"] = `Bearer ${TOKEN}`;
  const res = await fetch(BASE + path, { ...init, headers });
  const text = await res.text();
  let body = null;
  try { body = JSON.parse(text); } catch (_) { /* 非 JSON */ }
  if (!res.ok || (body && body.code !== 0)) {
    const err = new Error((body && body.msg) || `HTTP ${res.status}`);
    err.status = res.status;
    err.code = body && body.code;
    err.requestId = body && body.request_id;
    throw err;
  }
  return body.data;
}

const enc = encodeURIComponent;

exports.indexDoc = (doc) => call(`/v1/indices/${INDEX}/docs/${enc(doc.key)}`, {
  method: "PUT",
  body: JSON.stringify({
    url: doc.url, order_int: doc.orderInt ?? 0, timestamp: doc.timestamp ?? 0,
    fields: doc.fields,
  }),
});

exports.deleteDoc = (key) => call(`/v1/indices/${INDEX}/docs/${enc(key)}`, { method: "DELETE" });

exports.bulk = (items) => {
  const lines = items.map((it) => it.delete
    ? JSON.stringify({ delete: { key: it.delete } })
    : JSON.stringify({ key: it.key, url: it.url, timestamp: it.timestamp, fields: it.fields })
  ).join("\n");
  return call(`/v1/indices/${INDEX}/docs/bulk`, { method: "POST", body: lines });
};

exports.search = ({ q, page = 1, size = 10, fields, sort, highlight = true }) => {
  const params = new URLSearchParams({ q, page: String(page), size: String(size),
                                       highlight: String(highlight), with_fields: "true" });
  if (fields) params.set("fields", fields);
  if (sort) params.set("sort", sort);
  return call(`/v1/indices/${INDEX}/search?${params}`);
};

exports.suggest = (prefix, size = 10) =>
  call(`/v1/indices/${INDEX}/suggest?q=${enc(prefix)}&size=${size}`);

exports.stats = async () => {
  const data = await call(`/v1/indices/${INDEX}/stats`);
  return data.stats;                    // {docs, live_docs, mem_docs, segments, ...}
};

// v1.0.6 标签聚合：全库 TopN → GET /tags/top
exports.tagsTop = ({ field = "auto_tags", size = 20, sort = "count", minCount = 1 } = {}) => {
  const params = new URLSearchParams({ field, size: String(size), sort, min_count: String(minCount) });
  return call(`/v1/indices/${INDEX}/tags/top?${params}`);
};

// v1.0.6 通用 facet / 分组统计 → GET /facets
exports.facets = ({ fields, size = 10, groupBy, groupSize = 20, minCount = 1 }) => {
  const params = new URLSearchParams({ fields, size: String(size), min_count: String(minCount) });
  if (groupBy) { params.set("group_by", groupBy); params.set("group_size", String(groupSize)); }
  return call(`/v1/indices/${INDEX}/facets?${params}`);
};
```

### 7.2 Go 客户端（核心函数）

```go
package searchd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

type Client struct {
	Base  string
	Token string
	Index string
	HC    *http.Client
}

func New(base, token, index string) *Client {
	return &Client{Base: base, Token: token, Index: index, HC: &http.Client{Timeout: 30 * time.Second}}
}

func (c *Client) do(method, path string, body []byte, out any) error {
	req, err := http.NewRequest(method, c.Base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json; charset=utf-8")
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HC.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)

	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &env); err != nil {
		return fmt.Errorf("非 JSON 响应(%d): %.200s", resp.StatusCode, raw)
	}
	if resp.StatusCode != http.StatusOK || env.Code != 0 {
		return fmt.Errorf("searchd %d: %s", env.Code, env.Msg)   // 可按 Code 分支处理
	}
	if out != nil && len(env.Data) > 0 {
		return json.Unmarshal(env.Data, out)
	}
	return nil
}

func (c *Client) Search(q string, page, size int) (*SearchResult, error) {
	v := url.Values{}
	v.Set("q", q)
	v.Set("page", fmt.Sprint(page))
	v.Set("size", fmt.Sprint(size))
	v.Set("highlight", "true")
	v.Set("with_fields", "true")
	var res SearchResult
	err := c.do(http.MethodGet, "/v1/indices/"+c.Index+"/search?"+v.Encode(), nil, &res)
	return &res, err
}

type SearchResult struct {
	Total  int     `json:"total"`
	Page   int     `json:"page"`
	Size   int     `json:"size"`
	TookMS float64 `json:"took_ms"`
	Hits   []struct {
		Key     string              `json:"key"`
		URL     string              `json:"url"`
		Score   float64             `json:"score"`
		Version uint64              `json:"version"`
		Fields  map[string][]string `json:"fields"`
		Highlight map[string]any    `json:"highlight"`
	} `json:"hits"`
}
```

### 7.3 暴露搜索代理接口

```javascript
// GET /api/search?q=&page=&size=
app.get("/api/search", async (req, res) => {
  const q = (req.query.q || "").trim();
  if (!q) return res.json({ total: 0, hits: [] });

  const page = Math.max(1, parseInt(req.query.page) || 1);
  const size = Math.min(20, Math.max(1, parseInt(req.query.size) || 10));

  try {
    const data = await client.search({ q, page, size });
    res.json({
      total: data.total, page: data.page, size: data.size, tookMs: data.took_ms,
      hits: data.hits.map((h) => ({
        key: h.key, url: h.url,
        title: pick(h.fields, "title"),
        snippet: pick(h.highlight, "content") || pick(h.highlight, "title"),
      })),
    });
  } catch (err) {
    if (err.status === 400) return res.status(400).json({ error: "搜索条件过多或翻页过深" });
    req.log?.error?.({ err, requestId: err.requestId }, "search failed");
    res.status(503).json({ error: "搜索暂时不可用" });          // 降级，别白屏
  }
});

function pick(obj, key) {                    // 兼容 单值字符串 / 多值数组
  const v = (obj || {})[key];
  if (!v) return "";
  return Array.isArray(v) ? (v[0] || "") : v;
}
```

**为什么要代理**：token 只在服务端；字段裁剪（不要把内部字段全吐给浏览器）；错误统一成业务语义；方便加缓存/限流。

---

## 8. 前端接入

### 8.1 搜索框（防抖 + 取消）

```javascript
const input = document.getElementById("q");
const dropdown = document.getElementById("sug");

function debounce(fn, ms) {
  let t = null;
  const w = (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
  w.cancel = () => clearTimeout(t);
  return w;
}

let seq = 0, ctrl = null;

const doSuggest = debounce(async (prefix) => {
  if (!prefix) { dropdown.hidden = true; return; }
  if (ctrl) ctrl.abort();
  ctrl = new AbortController();
  const my = ++seq;
  try {
    const r = await fetch(`/api/suggest?q=${encodeURIComponent(prefix)}`, { signal: ctrl.signal });
    if (!r.ok) { dropdown.hidden = true; return; }
    const j = await r.json();
    if (my !== seq) return;                       // 丢弃过期响应
    renderDropdown(j.items || []);
  } catch (e) {
    if (e.name !== "AbortError") dropdown.hidden = true;
  }
}, 180);

input.addEventListener("input", (e) => doSuggest(e.target.value.trim()));
input.addEventListener("compositionend", (e) => doSuggest(e.target.value.trim())); // 中文输入法
input.addEventListener("keydown", (e) => {
  if (e.key === "Enter") { doSuggest.cancel(); submit(input.value.trim()); }
});
```

### 8.2 下拉渲染

```javascript
function renderDropdown(items) {
  if (!items.length) { dropdown.hidden = true; return; }
  dropdown.hidden = false;
  dropdown.innerHTML = items.map((it) => `
    <li data-text="${escapeAttr(it.text)}">
      <span>${escapeHtml(it.text)}</span>
      ${(it.fields || []).includes("title") ? '<em class="badge">标题</em>' : ""}
    </li>`).join("");
  dropdown.querySelectorAll("li").forEach((el) => {
    el.onclick = () => { input.value = el.dataset.text; dropdown.hidden = true; submit(el.dataset.text); };
  });
}
```

### 8.3 高亮安全渲染（必做）

服务端返回的高亮片段只含 `<em>`，但你要**先转义再还原**：

```javascript
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

> 直接把响应塞进 `innerHTML` 而不转义 = XSS 漏洞。

### 8.4 结果渲染与空态

```javascript
function renderResults(data) {
  statusEl.textContent = `共 ${data.total} 条，用时 ${data.tookMs?.toFixed(1) ?? "-"} ms`;
  listEl.innerHTML = data.hits.length ? data.hits.map((h) => `
    <article class="hit">
      <h3><a href="${escapeAttr(h.url || "#")}">${renderSnippet(h.title) || escapeHtml(h.key)}</a></h3>
      <p>${renderSnippet(h.snippet)}</p>
    </article>`).join("")
    : `<div class="empty">没有找到相关内容，试试更短的关键词或去掉筛选</div>`;
}
```

### 8.5 分页

```javascript
const pageSize = 10;
const MAX_OFFSET = 10000;
const canNext = (page + 1) * pageSize <= MAX_OFFSET;
```

深翻页超过 10000 时后端返回 400，前端要有兜底文案（"结果过多，请细化条件"）。

---

## 9. 数据同步与运维

### 9.1 生命周期钩子

| 事件 | 调用 | 说明 |
|---|---|---|
| 发布 | `indexDoc(post)` | 用稳定 key（`post-<id>`） |
| 编辑 | `indexDoc(post)`（同 key） | 全量覆盖，旧词立即不可见 |
| 删除 | `deleteDoc(key)` | 幂等，可重试 |
| 历史迁移 | `bulk(items)` | 500–2000/批 |
| 改分词器/字段 | `POST /rebuild` | 低峰执行，**不要定时跑** |

失败处理：记日志（key、code、`request_id`），进重试队列；**400/401/404 不要重试**（确定性错误）。

### 9.2 对账（发现漏同步）

```javascript
const bizCount = await db.count("posts", { deleted_at: null });
const stats = await client.stats();          // GET /stats
const drift = Math.abs(bizCount - stats.docs);
if (drift > bizCount * 0.01) {
  logger.warn({ bizCount, indexDocs: stats.docs, drift }, "索引漂移");
  // 抽样核对单篇 → 全量重刷 → 必要时 rebuild
}
```

### 9.3 备份与恢复

```bash
searchd snapshot -config config.yaml -index blog -out ./snap-blog   # 停写或低峰
searchd restore  -snapshot ./snap-blog -data ./data -index blog     # 目标目录必须不存在
```

### 9.4 监控

| 看什么 | 怎么取 | 频率 |
|---|---|---|
| 存活 | `GET /healthz` | 10–30s |
| 资源/磁盘/段 | `GET /admin/api/overview` | 30–60s |
| 索引规模 | `GET /v1/indices/blog/stats` | 1–5min |
| 慢查询 | 日志里 `msg=slow_query`（`took_ms`、`q`、`total`） | 实时 |
| 人工排查 | 浏览器 `/admin` | 按需 |

告警建议：`healthz` 非 200；`disk.total_bytes` 增长异常；`docs` 与 `live_docs` 差距持续扩大（删除多但未合并）。

### 9.5 鉴权与限流

```yaml
server:
  token: "your-secret"        # 或 tokens: ["svc-a","svc-b"]
  rate_limit_qps: 50
  rate_burst: 50
```

- 客户端带 `Authorization: Bearer <token>` 或 `X-API-Token: <token>`。
- 缺失/错误 → 401；超限 → 429 + `Retry-After`。
- **token 只放服务端**，不要出现在前端代码或公开仓库。

---

## 10. 性能与容量

### 10.1 实测参考（1M 文档，单机 i5）

| 指标 | 实测 |
|---|---|
| 写入吞吐 | 约 2950 docs/s（bulk） |
| 索引体积 | 约 1.09× 原文 |
| 索引常驻内存 | RSS 约 265 MB（打开后未查询） |
| 单常见词 P99 | 约 18.6 ms |
| 3 词 + 高亮 P99 | 约 24.9 ms |
| 冷启动首查 | 约 21 ms（启动时预加载词典） |
| 联想 1M 词项 | 构建约 1.65 s，内存约 310 MB |

### 10.2 调参建议

| 现象 | 调整 |
|---|---|
| 内存偏高 | 降 `data.docstore_cache_bytes`；`runtime.gc_percent` 设 50 |
| 搜索延迟高 | 提高 `search.warmup_terms`（预热门词）、`search.postings_cache_blocks` |
| 写入慢 | 调大 `data.segment_docs` 减少落段次数；避免 `memory_limit_mb` 设得过低 |
| 合并内存峰值高 | 降低 `data.merge_max_docs` |
| 联想内存超限 | 降 `suggest.memory_bytes`（超限会降级/禁用拼音） |

> `runtime.memory_limit_mb`（GOMEMLIMIT）**不要设得接近存活堆**，否则 GC 饥饿、写入变慢甚至批量超时。

### 10.3 容量边界

- 设计目标是 **≤100 万文档**、单机。
- 超过后需要评估：分索引（按业务域拆）、或换分布式方案（v1 不支持分片）。

---

## 11. 错误码与排错

### 11.1 错误码

| code | HTTP | 典型场景 | 客户端应对 |
|---|---|---|---|
| 0 | 200 | 成功 | — |
| 400 | 400 | 空/超长 `q`、未知字段、深分页超限、非法 JSON、非法 analyzer、单值字段传数组 | **不重试**，修正请求 |
| 401 | 401 | token 缺失/错误 | 检查鉴权配置 |
| 404 | 404 | 索引/文档/路由不存在 | 检查名字与 key |
| 409 | 409 | 同名索引重复创建 | 复用或换名 |
| 413 | 413 | 请求体过大 | 拆批 |
| 429 | 429 | 限流 | 按 `Retry-After` 退避 |
| 504 | 504 | 查询超时 | 缩小范围或调 `query_timeout` |

失败响应体：`{"code":400,"msg":"参数不合法: 深分页超出限制：from+size ≤ 10000","request_id":"..."}`

### 11.2 常见问题

| 现象 | 原因 | 处理 |
|---|---|---|
| 搜不到刚写的文档 | 字段 `indexed:false`，或不在 `default_fields` | 检查 schema；加 `fields=` 或 `field:词` |
| 搜不到某个中文词 | 分词切断了（`泛型`→`泛`+`型`） | 用更短的词试试，或看响应 `terms` |
| 明明有数据但 `total=0` | key 被覆盖成空字段 / 文档已删 | `GET .../docs/<key>` 确认 |
| 翻到第 100 页就报错 | 10000 条上限 | 用 `sort=time` 浏览，或细化条件 |
| 高亮没有 `<em>` | 没传 `highlight=true` 或该字段没命中 | 传参；用 `positions=true` 核对字段 |
| 多值高亮是数组不会渲染 | 设计如此 | 前端按数组渲染 |
| 删除后还能搜到 | 删的是另一个 key | 检查 key 生成规则 |
| 联想没候选 | 前缀不是真实词条前缀 | 用首 1–2 个字；或 `POST /suggest/reload` |
| 写入报 413 | 批次太大 | 降到 500–1000 行 |
| 写入缓慢/超时 | `memory_limit_mb` 太低、GC 饥饿 | 设 0 或 ≥ 存活堆 1.5 倍 |
| 中文 key 报 404 | URL 未编码（客户端直接拼了原始中文） | 对 key 做 `encodeURIComponent`；服务端解码一次后即为原始 key |
| 枚举条件查不到（`category:技术`） | 值的大小写或前后空格与查询不一致（`keyword` 不折叠、不 trim） | 写入前 `trim` 并统一大小写；用 `GET .../docs/{key}` 确认实际存储值 |
| 分类值含连续空格导致 400 | 查询里连续空白被当作分隔符，产生空词项 | 查询词不要带多余空白；值里不要存前导/尾随空格 |
| key 含 `/` 时 terms 查不到 | B 端点只支持单段 key | 读写删都支持含 `/` 的 key；位置查询请把 key 改成不含 `/` 的形式，或用 `positions=true` 从搜索响应里取 |

### 11.3 收集信息再求助

1. `searchd -version` 与 `curl /healthz` 的版本
2. 出错请求的完整 URL + 响应里的 `request_id`
3. 服务日志中同 `request_id` 的记录
4. `GET /v1/indices/<name>`（schema + stats）
5. `GET /admin/api/overview`（资源与段）

---

## 12. 上线检查清单

**接入前**

- [ ] `/healthz` 返回 `status=ok`，版本符合预期
- [ ] 索引已建，字段设计符合 §3（`default_fields` 只放正文类字段）
- [ ] 所有 `indexed:true` 字段都是 `stored:true`（为将来 rebuild 留路）
- [ ] 鉴权已配置（公网必须），token 只在服务端

**数据**

- [ ] 历史数据已回填，`stats.docs` 与业务计数吻合
- [ ] 发布/编辑/删除三个钩子都已接
- [ ] 同步失败有日志 + 重试队列
- [ ] 有对账机制（`live_docs` vs 业务计数）

**搜索功能**

- [ ] 常用词返回非空结果，首屏有 key
- [ ] 高亮正常且已做 XSS 安全渲染
- [ ] 分页有 10000 上限兜底
- [ ] 空结果与错误态都有 UI
- [ ] 联想防抖 + 过期响应丢弃

**运维**

- [ ] `/healthz`、`/admin/api/overview`、`stats` 已接入监控
- [ ] 慢查询日志有阈值（`log.slow_query_ms`）
- [ ] 快照备份策略确定（`searchd snapshot`）
- [ ] 降级方案：搜索不可用时页面展示什么

---

## 13. 附录：API 速查

| 方法 | 路径 | 用途 | 鉴权 |
|---|---|---|---|
| GET | `/healthz` | 健康检查（裸响应） | 免 |
| GET | `/admin` | Web 管理台 | 免（页面） |
| GET | `/admin/api/overview` | 资源/磁盘/运行时/段 | 需要 |
| GET | `/v1/indices` | 索引列表 | 需要 |
| PUT | `/v1/indices/{name}` | 创建索引 | 需要 |
| GET | `/v1/indices/{name}` | schema + stats + memory | 需要 |
| DELETE | `/v1/indices/{name}` | 删除索引 | 需要 |
| GET | `/v1/indices/{name}/stats` | 索引统计 | 需要 |
| POST | `/v1/indices/{name}/rebuild` | 重建（在线） | 需要 |
| GET | `/v1/indices/{name}/docs/{key}/tags` | 实时自动标签（当前语料） | 需要 |
| POST | `/v1/indices/{name}/tags/extract` | 任意文本抽标签 | 需要 |
| POST | `/v1/indices/{name}/tags/recompute` | 重算落盘标签（=在线重建） | 需要 |
| GET | `/v1/indices/{name}/tags/top` | 全库标签 TopN（v1.0.6） | 需要 |
| GET | `/v1/indices/{name}/facets` | facet / 分组统计（v1.0.6） | 需要 |
| PUT | `/v1/indices/{name}/docs/{key}` | 写入/覆盖（key 由客户端编码，支持含 `/`） | 需要 |
| GET | `/v1/indices/{name}/docs/{key}` | 读 stored 字段（支持含 `/`） | 需要 |
| DELETE | `/v1/indices/{name}/docs/{key}` | 删除（幂等，支持含 `/`） | 需要 |
| POST | `/v1/indices/{name}/docs/bulk` | 批量（NDJSON/gzip） | 需要 |
| GET | `/v1/indices/{name}/docs/{key}/terms` | 位置查询（B 端点） | 需要 |
| GET | `/v1/indices/{name}/search` | 搜索 | 需要 |
| GET | `/v1/indices/{name}/suggest` | 联想 | 需要 |
| POST | `/v1/indices/{name}/suggest/reload` | 立即重建联想 | 需要 |

详细参数见 [skill/searchd/references/api.md](../skill/searchd/references/api.md)。
