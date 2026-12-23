# 知识文章语料 — 接口测试用例（手动评估版）

> 🌐 **中文** | [English](TESTCASES-it-articles.en.md)

本文件对 `D:\知识文章\知识文章` 下全部文章导入后的 `searchd` 服务做**全接口覆盖测试**。
每条用例给出：目的、可直接复制的请求、预期结果、以及本轮已实测到的真实返回（用于对照）。

- 语料：**430 篇**（287 个 `.md` + 143 个 `.txt`，来自 144 个主题 × 3 个版本）
- 索引：`it-articles`，1 个段，430 篇全部 live
- 字段：`title`(w3.0) / `content`(w1.0) / `topic`(keyword,w2.0) / `version`(keyword) / `file_type`(keyword) / `path`(仅存储)
- 默认检索字段：`title,content`
- 服务地址：`http://127.0.0.1:18888`

> 一键校验（两种方式，均已在本机实测通过）：
> - Go 版：`go run ./cmd/apicheck -base http://127.0.0.1:18888 -index it-articles` → **99 条全通过**
> - PowerShell 版：`powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\examples\it-articles-testcases.ps1` → **81 条全通过**

---

## 0. 环境准备

```powershell
# 1) 启动服务
.\searchd.exe -config config-it.yaml

# 2) 导入全部文章（-recreate 会先删同名索引，可重复执行）
go run ./cmd/importer -dir "D:\知识文章\知识文章" -base http://127.0.0.1:18888 -index it-articles -recreate

# 3) 确认导入结果
curl.exe http://127.0.0.1:18888/v1/indices/it-articles/stats
```

**Windows 提示**：PowerShell 里 `curl` 是 `Invoke-WebRequest` 别名，本文所有命令请写 **`curl.exe`**。
中文参数建议加 `--data-urlencode`（curl 自动编码）：

```powershell
curl.exe -s -G "http://127.0.0.1:18888/v1/indices/it-articles/search" --data-urlencode "q=泛型"
```

> `examples/it-articles-testcases.ps1` 里的写法：路径与查询串都用 `[uri]::EscapeDataString()` 编码，
> 请求体写成临时文件后用 `curl.exe --data-binary @file` 发送（避免 5.1 的编码坑）。

---

## 1. 健康检查和运维（6 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 1.1 | 健康检查 | `curl.exe http://127.0.0.1:18888/healthz` | HTTP 200，`status=ok`，含 `version/uptime_ms/indices/disk_writable` | ✅ 返回 `{"status":"ok","version":"v1.0.6","uptime_ms":...,"indices":["it-articles"],"disk_writable":true}`（**裸响应，不带 code/msg 信封**） |
| 1.2 | 根路径 | `curl.exe http://127.0.0.1:18888/` | HTTP 200，服务名与版本 | ✅ `data={"service":"searchd","version":"v1.0.6","docs":"/healthz"}` |
| 1.3 | 索引列表 | `curl.exe http://127.0.0.1:18888/v1/indices` | `data.indices` 含 `it-articles` | ✅ |
| 1.4 | 索引统计 | `curl.exe http://127.0.0.1:18888/v1/indices/it-articles/stats` | `stats.docs=430`、`live_docs=430`、`segments=1`；`memory` 含 heap 指标 | ✅ `{"docs":430,"live_docs":430,"mem_docs":0,"segments":1}` |
| 1.5 | 索引详情 | `curl.exe http://127.0.0.1:18888/v1/indices/it-articles` | 含 `schema.fields` 与 `schema.default_fields` | ✅ 字段 `content,file_type,path,title,topic,version`，默认 `title,content` |
| 1.6 | request_id | 任意业务接口 | 响应带 `request_id` | ✅ （`/healthz` 为探活接口，不带信封也不带 request_id） |

---

## 2. 索引管理（8 条）

> 用临时索引 `demo`，避免污染 `it-articles`。

| # | 用例 | 请求 | 预期 |
|---|---|---|---|
| 2.1 | 创建（动态字段+多值+单值） | 见下方 JSON | HTTP 200，`data.created=true` |
| 2.2 | 重复创建 | 同 2.1 再执行一次 | 409 或 400（不允许同名重复创建） |
| 2.3 | 非法 JSON | `-d '{"fields":'` | 400 `code=400` |
| 2.4 | 字段名为空 | `{"fields":{"":{"indexed":true}}}` | 400 |
| 2.5 | 非法 analyzer | `{"fields":{"t":{"analyzer":"nosuch"}}}` | **400**（建索引时即校验） |
| 2.6 | schema 回读 | `curl .../indices/demo` | 字段属性（weight/analyzer/multi_value/indexed）与创建时一致 |
| 2.7 | 动态字段自动注册 | 写入未声明的字段后查 schema | schema 出现该字段，且内容可被搜索 |
| 2.8 | 删除索引 | `curl.exe -X DELETE .../indices/demo` 后再 GET | 删除返回 200；再 GET 返回 404 |

```powershell
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title","content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false},
    "view":     {"indexed":false,"stored":true}
  }
}'
```

> 注意：`multi_value` **默认 true**（不写就允许数组）。要禁止数组必须显式写 `"multi_value": false`。

---

## 3. 文档增删改查（6 条）

| # | 用例 | 请求 | 预期 |
|---|---|---|---|
| 3.1 | 写入 | `PUT .../indices/demo/docs/d1`（含 url/order_int/timestamp/多字段） | 200 |
| 3.2 | 读取 | `GET .../docs/d1` | `key=d1`、`url` 原样、`fields.tags` 为数组 |
| 3.3 | 只取部分字段 | `GET .../docs/d1?include_fields=title` | `fields` 只有 `title` |
| 3.4 | 覆盖写 | 同 key 写新标题 | 新词可搜到、旧词搜不到 |
| 3.5 | 删除 | `DELETE .../docs/d3` | 200；再 GET 404；搜索不再命中 |
| 3.6 | 写后立即可见 | 写入后马上搜索 | 立刻命中（memtable 可见，无需等待落段） |

```powershell
# 3.1 写入
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/d1 -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/doc/1",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "Go 泛型编程实战",
    "content": "泛型的类型参数与约束是 Go 1.18 引入的核心能力",
    "author": "mangenotwork",
    "tags": ["Go", "泛型"]
  }
}'

# 3.2 读取
curl.exe -s http://127.0.0.1:18888/v1/indices/demo/docs/d1

# 3.3 只取标题
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/docs/d1?include_fields=title"

# 3.5 删除（不存在的 key 是幂等删除：200 + deleted=false）
curl.exe -s -X DELETE http://127.0.0.1:18888/v1/indices/demo/docs/d3
```

实测 3.5 对不存在的 key：`{"code":0,"data":{"deleted":false,"key":"no-such-doc"}}`（**幂等，不报 404**）。

---

## 4. 批量写入（3 条）

| # | 用例 | 请求 | 预期 |
|---|---|---|---|
| 4.1 | NDJSON 批量 + delete 行 | 3 行（2 写入 + 1 删除） | `received=3`；删除的 key 不可查 |
| 4.2 | gzip 批量 | `-H 'Content-Encoding: gzip' --data-binary @x.ndjson.gz` | `received=1` |
| 4.3 | 含非法行 | 中间一行非 JSON | `received=3`、`failed=1`；合法行仍写入 |

```powershell
# 4.1 NDJSON（每行一篇；delete 行用于删除）
$lines = @(
  '{"key":"b1","fields":{"title":"批量一","content":"Kafka 消息队列"}}'
  '{"key":"b2","fields":{"title":"批量二","content":"RabbitMQ 消息队列"}}'
  '{"delete":{"key":"b1"}}'
) -join "`n"
[IO.File]::WriteAllText("$env:TEMP\b.ndjson", $lines, (New-Object Text.UTF8Encoding($false)))
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/docs/bulk `
  -H "Content-Type: application/x-ndjson" --data-binary "@$env:TEMP\b.ndjson"

# 4.2 gzip（PowerShell 用 .NET 压缩，避免依赖 gzip 命令）
$raw = [IO.File]::ReadAllBytes("$env:TEMP\b.ndjson")
$fs = [IO.File]::Create("$env:TEMP\b.ndjson.gz")
$gz = New-Object IO.Compression.GZipStream($fs, [IO.Compression.CompressionMode]::Compress)
$gz.Write($raw, 0, $raw.Length); $gz.Dispose(); $fs.Dispose()
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/docs/bulk `
  -H "Content-Encoding: gzip" --data-binary "@$env:TEMP\b.ndjson.gz"
```

---

## 5. 搜索语法（9 条，跑在真实语料 `it-articles`）

| # | 语法 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 5.1 | 单词 | `?q=泛型` | 命中 > 0 | ✅ `total=56`（`泛型` 被 gse 切成 `泛`/`型`，仍能命中） |
| 5.2 | 多词 OR | `?q=泛型 约束` | total ≥ 单词 total | ✅ |
| 5.3 | 必须包含 | `?q=+泛型` | total ≤ `泛型` 的 total | ✅ |
| 5.4 | 排除 | `?q=泛型 -约束` | total 下降且不含被排除词 | ✅ |
| 5.5 | 字段限定 | `?q=topic:Go泛型编程实战` | 精确命中 3 个版本 | ✅ `total=3`，三个 key 均为该主题 |
| 5.6 | 字段不存在 | `?q=not_a_field:泛` | **400**（不是 500） | ✅ `{"code":400,"msg":"参数不合法: 未知字段: not_a_field"}` |
| 5.7 | 限定检索字段 | `?q=泛型&fields=title` | total ≤ `fields=title,content` | ✅ |
| 5.8 | 短语 | `?q="类型参数"` | 返回 200；total ≤ 词项 OR（v1 为 AND 近似，不校验相邻） | ✅ |
| 5.9 | 混合 | `?q=+泛型 -测试 topic:Go泛型编程实战` | 200，结果同时满足三个条件 | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/search" --data-urlencode "q=泛型"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型 约束"
curl.exe -s -G "$B/search" --data-urlencode "q=+泛型"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型 -约束"
curl.exe -s -G "$B/search" --data-urlencode "q=topic:Go泛型编程实战"
curl.exe -s -G "$B/search" --data-urlencode "q=not_a_field:泛"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型" --data-urlencode "fields=title"
curl.exe -s -G "$B/search" --data-urlencode 'q="类型参数"'
curl.exe -s -G "$B/search" --data-urlencode "q=+泛型 -测试 topic:Go泛型编程实战"
```

> **分词说明（重要）**：`泛型` 在中文分词里被切成 `泛` + `型` 两个 term。所以
> 「联想前缀 `泛型`」不会命中（词典里没有以「泛型」开头的 term），
> 但「搜索 `泛型`」能命中（两个 token 的 OR）。这是分词器的正常行为，不是缺陷。

---

## 6. 搜索参数（16 条）

| # | 参数 | 请求 | 预期 |
|---|---|---|---|
| 6.1 | 翻页 | `?q=Go&size=5&page=1/2/3` | 三页 key 不重复，`total` 恒定 |
| 6.2 | 超范围页（限额内） | `?q=Go&page=50&size=10` | 200，`hits=[]`，`total` 不变 |
| 6.3 | 深分页上限 | `?q=Go&page=2000&size=100` | **400**（`from+size > 10000`） |
| 6.4 | size 上限夹取 | `?q=Go&size=1000` | 返回条数 ≤ 100（内部夹到 100） |
| 6.5 | 排序 score | `?sort=score` | `score` 严格降序（默认） |
| 6.6 | 排序 time | `?sort=time` | `timestamp` 降序 |
| 6.7 | 排序 rel | `?sort=rel` | `rel_score` 降序（不含业务分） |
| 6.8 | 排序 freq | `?sort=freq` | 200（按词频） |
| 6.9 | 排序 order | `?sort=order` | 200（按 order_int） |
| 6.10 | 返回原文 | `?with_fields=true` | 命中里带 `fields` |
| 6.11 | 位置开关 | `?positions=true` | 命中带 `matches[]`（term/field/value_index/positions） |
| 6.12 | 位置默认关 | 不传 `positions` | 命中**不带** `matches` |
| 6.13 | 高亮 | `?highlight=true` | 命中带 `highlight`，含 `<em>`；原文 HTML 已转义 |
| 6.14 | 高亮字段/片段 | `?highlight=true&hl_fields=content&hl_size=40&hl_gap=1&hl_fragments=1` | 片段 ≤ ~40 rune |
| 6.15 | 业务分覆盖 | `?w_order=5` | `order_int` 高的文档排名上升（示例见下） |
| 6.16 | BM25 覆盖 | `?k1=2.0&b=0.5` | 200，排序可能变化但结果合法 |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/search?q=Go&size=5&page=1"
curl.exe -s "$B/search?q=Go&page=50&size=10"
curl.exe -s "$B/search?q=Go&page=2000&size=100"     # 深分页 → 400
curl.exe -s "$B/search?q=Go&size=1000"
curl.exe -s "$B/search?q=泛型&sort=score"
curl.exe -s "$B/search?q=Go&sort=time"
curl.exe -s "$B/search?q=泛型&with_fields=true"
curl.exe -s "$B/search?q=泛型&positions=true"
curl.exe -s "$B/search?q=泛型&highlight=true"
curl.exe -s "$B/search?q=泛型&highlight=true&hl_fields=content&hl_size=40&hl_gap=1&hl_fragments=1"
curl.exe -s "$B/search?q=泛型&k1=2.0&b=0.5"
```

**6.15 业务分实测**（在 `demo` 上做受控对比）：

```powershell
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/w-low  -H 'Content-Type: application/json' \
  -d '{"order_int":0.1,"fields":{"title":"权重测试文档","content":"同样正文"}}'
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/w-high -H 'Content-Type: application/json' \
  -d '{"order_int":0.9,"fields":{"title":"权重测试文档","content":"同样正文"}}'
# 默认（order_weight=0）：按相关性/版本先后，不一定 order 高者在前
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/search?q=%E6%9D%83%E9%87%8D&size=2"
# 打开业务分：w-high 必须排第一
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/search?q=%E6%9D%83%E9%87%8D&size=2&w_order=5"
```

---

## 7. 相关性排序（真实语料，4 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 7.1 | 分数降序 | `?q=泛型&size=10` | `score` 严格降序 | ✅ |
| 7.2 | 标题权重 | `demo` 上两篇受控文档 | 标题命中(weight=3) 排第一 | ✅ 首条为 `tw-title` |
| 7.3 | 三版本排序 | `?q=topic:Go泛型编程实战` | 3 条，完整版分数 ≥ 精简版 | ✅ |
| 7.4 | 零命中 | `?q=qqzzzzkk` | `total=0`，`hits=[]`，HTTP 200 | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/search?q=泛型&size=10"
curl.exe -s "$B/search?q=topic:Go泛型编程实战&with_fields=true"
curl.exe -s "$B/search?q=qqzzzzkk"
```

---

## 8. 位置查询 B 端点（5 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 8.1 | 单词位置 | `/docs/001-Go泛型编程实战v2.md/terms?terms=泛` | `matches[]` 含 `term/field/value_index/positions` | ✅ `[{"term":"泛","field":"content","value_index":0,"positions":[...]}]` |
| 8.2 | 多词 | `?terms=泛,类型` | 两个词各自的位置 | ✅ |
| 8.3 | 限定字段 | `?terms=泛&fields=title` | 只返回 `title` 的匹配 | ✅ `positions:[3]`（「Go 泛型编程实战」中「泛」在第 3 个 rune） |
| 8.4 | 文档不存在 | `/docs/不存在的文档.md/terms?terms=泛` | **404** | ✅ |
| 8.5 | 缺 terms 参数 | `/docs/.../terms` | **400** | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛"
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛,类型"
curl.exe -s -G "$B/docs/001-Go泛型编程实战v2.md/terms" --data-urlencode "terms=泛" --data-urlencode "fields=title"
curl.exe -s -G "$B/docs/不存在的文档.md/terms" --data-urlencode "terms=泛"
curl.exe -s "$B/docs/001-Go泛型编程实战v2.md/terms"
```

> `positions` 是**值内 rune 起始偏移**（不是 token 序号）。多值字段用 `value_index` 区分第几个值。

---

## 9. 联想补全（11 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 9.1 | 词项前缀 | `?q=泛` | 候选按 `df` 降序，全部以「泛」开头 | ✅ `泛(df37) / 泛化(12) / 泛洪(1) / 泛滥(1) / 泛黄(1)` |
| 9.2 | 用候选整词做前缀 | `?q=泛化` | 命中 `泛化` 自身 | ✅ |
| 9.3 | 全拼 | `?q=faxian` → `发现` | `mode=pinyin`，`matched_by=full_pinyin` | ✅ `发现(df112)`、`发现错误(df1)` |
| 9.4 | 首字母 | `?q=fx` | 命中「发现」等 | ✅ `发现/分享/方向/分析/风险…` |
| 9.5 | 强制词项模式 | `?q=fan&type=term` | `mode=term` | ✅ |
| 9.6 | 强制拼音模式 | `?q=faxian&type=pinyin` | `mode=pinyin`，`pinyin_available=true` | ✅ |
| 9.7 | 候选字段信息 | 任意候选 | 带 `df` 与 `fields[]` | ✅ `{"df":37,"fields":["content","title"],"matched_by":"term","text":"泛"}` |
| 9.8 | 字段过滤 | `?q=泛&fields=title` | 每个候选都必须出现在 `title` | ✅ |
| 9.9 | size 上限 | `?size=100` | 返回 ≤ 50 条 | ✅ |
| 9.10 | 空前缀 | `?q=&empty=true` | 200，带 `items`（可能为空或热门词） | ✅ |
| 9.11 | 无结果前缀 | `?q=qqzzzz` | 200，`items=[]`（不是错误） | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "size=5"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛化"
curl.exe -s -G "$B/suggest" --data-urlencode "q=faxian"
curl.exe -s -G "$B/suggest" --data-urlencode "q=fx"
curl.exe -s -G "$B/suggest" --data-urlencode "q=fan" --data-urlencode "type=term"
curl.exe -s -G "$B/suggest" --data-urlencode "q=faxian" --data-urlencode "type=pinyin"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "fields=title"
curl.exe -s -G "$B/suggest" --data-urlencode "q=泛" --data-urlencode "size=100"
curl.exe -s "$B/suggest?q=&empty=true"
curl.exe -s -G "$B/suggest" --data-urlencode "q=qqzzzz"
```

**9.12 手动刷新联想**（写入新词后立即可见）：

```powershell
# 写一个单 token 的英文词（中文会被分词成多个 term，前缀匹配不到整词）
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/reload-1 -H 'Content-Type: application/json' \
  -d '{"fields":{"title":"zreloadtest999","content":"用于验证联想刷新"}}'
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/demo/suggest/reload
curl.exe -s "http://127.0.0.1:18888/v1/indices/demo/suggest?q=zreloadtest&size=5"
```

预期：reload 后 `zreloadtest999` 出现在候选里。✅
（不调用 reload 时，默认 `refresh_interval=2s` 后自动可见。）

---

## 10. 多值字段（5 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 10.1 | 每个值都入索引 | 写入 `tags:["Go语言","泛型编程","并发模型"]`，分别按 `tags:Go语言` / `tags:泛型` / `tags:并发` 搜索 | 三次都命中同一篇 | ✅ |
| 10.2 | 高亮按值返回数组 | `?q=泛型编程&fields=tags&highlight=true&hl_fields=tags` | `highlight.tags` 是**数组**，元素含 `<em>` | ✅ `{"tags":["<em>泛型编程</em>", ...]}` |
| 10.3 | value_index 区分值 | `/docs/mv1/terms?terms=泛&fields=tags` | `value_index=1`（第 2 个值） | ✅ |
| 10.4 | 不同值各自命中 | `/docs/mv2/terms?terms=并发,模型&fields=tags` | 两个词 `value_index` 不同 | ✅ |
| 10.5 | 单值字段拒绝数组 | 对 `multi_value:false` 的 `subtitle` 写 `["a","b"]` | **400** | ✅ |

```powershell
B=http://127.0.0.1:18888/v1/indices/demo
curl.exe -s -X PUT "$B/docs/mv1" -H 'Content-Type: application/json' \
  -d '{"fields":{"title":"多值字段验证","tags":["Go语言","泛型编程","并发模型"]}}'
curl.exe -s -G "$B/search" --data-urlencode "q=tags:Go语言"
curl.exe -s -G "$B/search" --data-urlencode "q=泛型编程" --data-urlencode "fields=tags" \
     --data-urlencode "highlight=true" --data-urlencode "hl_fields=tags"
curl.exe -s -G "$B/docs/mv1/terms" --data-urlencode "terms=泛" --data-urlencode "fields=tags"
curl.exe -s -X PUT "$B/docs/sv1" -H 'Content-Type: application/json' -d '{"fields":{"subtitle":["a","b"]}}'
```

> `position_gap`（多值之间的序号空洞）是**内部**机制，API 返回的 `positions` 是 rune 偏移，
> 因此无法从接口观测；它由单元测试 `TestPositionsJumpValue` / `TestPositionsValueSwitch` 覆盖。

---

## 11. 错误与边界（8 条）

| # | 用例 | 请求 | 预期 | 实测返回 |
|---|---|---|---|---|
| 11.1 | 索引不存在 | `GET /v1/indices/nope/stats` | 404 | `{"code":404,"msg":"索引不存在"}` |
| 11.2 | 文档不存在 | `GET /v1/indices/demo/docs/no-such` | 404 | `{"code":404,"msg":"文档不存在"}` |
| 11.3 | 删除不存在的文档 | `DELETE .../docs/no-such` | 200 且 `deleted=false`（幂等） | ✅ |
| 11.4 | 未知路由 | `GET /v1/nope` | 404 | `{"code":404,"msg":"接口不存在: /v1/nope"}` |
| 11.5 | 方法错误 | `POST .../search` | 405 | ✅ |
| 11.6 | 写入 body 非法 | `PUT .../docs/x` + 非法 JSON | 400 | ✅ |
| 11.7 | 非法 analyzer | 建索引时 `analyzer:"nosuch"` | 400 | ✅（本轮修复：此前会 200 建成功） |
| 11.8 | 空查询 | `GET .../search` 不带 q | 400 | ✅ |

```powershell
curl.exe -s http://127.0.0.1:18888/v1/indices/nope/stats
curl.exe -s http://127.0.0.1:18888/v1/indices/demo/docs/no-such
curl.exe -s -X DELETE http://127.0.0.1:18888/v1/indices/demo/docs/no-such
curl.exe -s http://127.0.0.1:18888/v1/nope
curl.exe -s -X POST "http://127.0.0.1:18888/v1/indices/it-articles/search?q=x"
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/demo/docs/bad1 -H 'Content-Type: application/json' -d '{"fields":'
curl.exe -s -X PUT http://127.0.0.1:18888/v1/indices/bad-analyzer -H 'Content-Type: application/json' \
  -d '{"fields":{"t":{"indexed":true,"stored":true,"analyzer":"nosuch"}}}'
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search"
```

---

## 11.9 标签聚合（v1.0.6，3 条）

| 编号 | 用例 | 命令 | 预期 |
|---|---|---|---|
| 11.9.1 | 标签 TopN（topic） | `.../tags/top?field=topic&size=20` | 200；`order_by=count`；`docs=430`、`total_terms=144`、`source=index`，前 3 个 topic 均 `count=3`（当前语料实测） |
| 11.9.2 | 多字段 facet | `.../facets?fields=topic,file_type&size=10` | 200；`docs=430`；`file_type` 为 md=287 / txt=143（当前语料实测）；`topic` 数组按 count 降序 |
| 11.9.3 | 分组统计 | `.../facets?fields=topic&group_by=file_type&group_size=18` | 200；`group_by=file_type`；`total_groups=2`；md 组 `count=287`、txt 组 `count=143`；`source=scan` |

```powershell
B=http://127.0.0.1:18888/v1/indices/it-articles
curl.exe -s "$B/tags/top?field=topic&size=20"
curl.exe -s "$B/facets?fields=topic,file_type&size=10"
curl.exe -s "$B/facets?fields=topic&group_by=file_type&group_size=18"
```

> 本语料没有 `auto_tags` 字段；`/tags/top` 默认取 `auto_tags` 时会 400（`聚合字段不存在`），
> 所以这里显式传 `field=topic`。扫描路径（字段 `indexed:false` + keyword）见 `examples/it-articles-testcases.ps1` 的 `tags_raw` 用例。

---

## 12. 一致性（3 条）

| # | 用例 | 请求 | 预期 | 实测 |
|---|---|---|---|---|
| 12.1 | 重建前后一致 | `POST .../rebuild` 前后同一查询 | total、key 顺序、分数（1e-9 内）完全一致 | ✅ `q=泛型` 前后均 `total=37`，首条 `001-Go泛型编程实战.md` |
| 12.2 | 重建后落段 | 重建后 `GET stats` | `mem_docs=0`、`segments=1` | ✅ |
| 12.3 | 删除即时生效 | 写→删→搜 | 删除后不在结果里、`total` 下降 | ✅ |

```powershell
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search?q=%E6%B3%9B&size=10"
curl.exe -s -X POST http://127.0.0.1:18888/v1/indices/it-articles/rebuild
curl.exe -s "http://127.0.0.1:18888/v1/indices/it-articles/search?q=%E6%B3%9B&size=10"
curl.exe -s http://127.0.0.1:18888/v1/indices/it-articles/stats
```

---

## 13. 鉴权与限流（需另起一个带 token 的实例）

当前运行的实例**未开启**鉴权与限流（`config-it.yaml` 里没配 `token` / `rate_limit_qps`）。
要验证这两项，用下面的配置另起一个实例（换端口或停掉当前实例）：

```yaml
server:
  addr: "127.0.0.1:18889"
  token: "test-token-123"      # 也可用 tokens: ["a","b"]
  rate_limit_qps: 5
  rate_burst: 5
```

| # | 用例 | 请求 | 预期 |
|---|---|---|---|
| 13.1 | 无 token | `curl .../v1/indices` | 401 `code=401` |
| 13.2 | Bearer | `-H 'Authorization: Bearer test-token-123'` | 200 |
| 13.3 | X-API-Token | `-H 'X-API-Token: test-token-123'` | 200 |
| 13.4 | 错误 token | `-H 'Authorization: Bearer wrong'` | 401 |
| 13.5 | healthz 免鉴权 | `curl .../healthz` | 200 |
| 13.6 | 限流 | 连发 12 次 | 前 5 次 200，之后 429，带 `Retry-After` |

```powershell
$H = "Authorization: Bearer test-token-123"
curl.exe -s -o NUL -w "%{http_code}`n" http://127.0.0.1:18889/v1/indices                       # 401
curl.exe -s -H $H           http://127.0.0.1:18889/v1/indices                                    # 200
curl.exe -s -H "X-API-Token: test-token-123" http://127.0.0.1:18889/v1/indices                   # 200
curl.exe -s -H "Authorization: Bearer wrong" http://127.0.0.1:18889/v1/indices                   # 401
curl.exe -s http://127.0.0.1:18889/healthz                                                       # 200
1..12 | ForEach-Object { curl.exe -s -o NUL -w "%{http_code} " -H $H http://127.0.0.1:18889/v1/indices }
Write-Output ""
# 期望: 200 200 200 200 200 429 429 429 429 429 429 429
```

---

## 14. CLI 与备份恢复（4 条）

| # | 用例 | 命令 | 预期 |
|---|---|---|---|
| 14.1 | 版本 | `searchd.exe -version` | 打印版本/commit/构建时间 |
| 14.2 | 段校验 | `searchd.exe verify -dir data-it-articles/indices/it-articles/segments/seg_000001` | `ok: segment verified` |
| 14.3 | 快照 | `searchd.exe snapshot -config config-it.yaml -index it-articles -out ./snap-it` | 生成完整目录（需先停服务或停写） |
| 14.4 | 恢复 | `searchd.exe restore -snapshot ./snap-it -data ./restore-data -index it-articles` | 目标目录生成 manifest，可重新打开 |

```powershell
.\searchd.exe -version
.\searchd.exe verify -dir data-it-articles\indices\it-articles\segments\seg_000001
```

---

## 覆盖矩阵

| 能力 | 用例编号 |
|---|---|
| 健康/运维/可观测 | 1.1–1.6 |
| 索引生命周期（建/读/删/重建/动态字段） | 2.1–2.8、12.1–12.2 |
| 文档 CRUD（含 include_fields、幂等删除） | 3.1–3.6 |
| 批量写入（NDJSON / gzip / 坏行） | 4.1–4.3 |
| 查询语法（单词/OR/+/−/字段/短语/混合/超长/空） | 5.1–5.9 |
| 查询参数（翻页/深分页/排序5种/原文/位置/高亮4参数/权重/BM25） | 6.1–6.16 |
| 相关性排序与标题权重 | 7.1–7.4 |
| 位置查询 B 端点（单词/多词/字段/错误） | 8.1–8.5 |
| 联想（词项/全拼/首字母/type/字段/上限/空/无结果/刷新） | 9.1–9.12 |
| 多值字段（入索引/高亮数组/value_index/单值校验） | 10.1–10.5 |
| 标签聚合（TopN/facet/分组） | 11.9.1–11.9.3 |
| 错误码（400/404/405/401/429） | 11.1–11.8、13.1–13.6 |
| 一致性（重建/删除） | 12.1–12.3 |
| 鉴权与限流 | 13.1–13.6 |
| CLI 与备份 | 14.1–14.4 |

---

## 已知行为（评估时请按此预期判断）

1. **`/healthz` 是裸响应**：`{"status":"ok",...}`，不带 `code/msg/data` 信封，也不带 `request_id`（探活接口）。
2. **删除是幂等的**：删除不存在的 key 返回 `200 + deleted:false`，不报 404。
3. **深分页**：`from+size > 10000` 直接 **400**；`size > 100` 自动夹到 100。
4. **`multi_value` 默认 true**：字段不写该属性就允许数组；要禁止必须显式 `false`。
5. **短语查询是 AND 近似**：`"类型参数"` 会被当成「同子句内必须都出现」，**不校验相邻位置**（P2 待实现）。
6. **`positions` 是 rune 偏移**，不是 token 序号；多值用 `value_index` 区分。
7. **中文分词结果取决于词典**：收录词保持完整（`技术`/`编程`），未收录词退化成单字（`泛型` → `泛`+`型`），复合短语被拆（`电力负荷预测` → `电力`/`负荷`/`预测`）。因此联想前缀要用真实词条（如 `泛`/`泛化`），
   而搜索 `泛型` 仍然命中。
8. **联想刷新**：默认 2s 自动刷新（`suggest.refresh_interval`），`POST /suggest/reload` 立即生效。
9. **`/v1/indices/{name}` 的 `schema.fields` 里 `path` 字段 `indexed:false`**（只存原文，不参与检索）。
10. **标签聚合口径（v1.0.6）**：`count` = 包含该值的存活文档数（不是词频），同 count 按值升序；
    聚合字段必须 `keyword`；`auto_tags` 默认未进倒排，故 `source=scan`。本语料无 `auto_tags` 字段。
