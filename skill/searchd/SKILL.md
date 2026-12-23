---
name: searchd
description: 为已部署的 searchd 轻量级倒排搜索服务开发检索功能：接入全文搜索、高亮、命中位置、词项/拼音联想、分页与排序，或排查 searchd 的接口错误、性能与部署问题。适用于博客、内容站、文档站、后台管理系统把搜索能力接进自己的项目。Build search features on a running searchd service (full-text search, highlighting, hit positions, term/pinyin autocomplete, paging, sorting) or troubleshoot its API, performance and deployment. For blogs, content sites, docs sites and admin backends.
---

> 🌐 **中文** | [English](SKILL.en.md)

# searchd 接入与开发

searchd 是一个**单机 HTTP 倒排搜索服务**（不是库，没有 SDK）。你的项目通过 HTTP 调它，
它负责分词、倒排、打分、高亮和联想。不要试图 import 它的 Go 包，也不要用 Elasticsearch 的语法。

## 0. 先做连通性检查（必做，不要跳过）

在写任何业务代码前，确认三件事：**服务可达、版本正确、目标索引存在**。

```bash
# 1) 服务是否活着（/healthz 是裸响应，没有 code/msg 信封）
curl -s http://127.0.0.1:18888/healthz
# 期望：{"status":"ok","version":"v1.0.6","uptime_ms":...,"indices":[...],"disk_writable":true}

# 2) 有哪些索引
curl -s http://127.0.0.1:18888/v1/indices

# 3) 目标索引的字段与规模
curl -s http://127.0.0.1:18888/v1/indices/<索引名>
```

- `version` 是 `dev` 或与预期不符 → 先确认部署的是哪个版本（`searchd -version`）。
- `status=error` 或 `disk_writable=false` → 磁盘不可写，先修部署，不要继续写业务代码。
- 索引不存在 → 你需要先建索引（见 [references/schema-and-analysis.md](references/schema-and-analysis.md)）。
- 服务开启了鉴权时，所有 `/v1/*` 与 `/admin/api/*` 都要带 token（见 [references/ops-and-config.md](references/ops-and-config.md)）。
  用 `curl -H "Authorization: Bearer $TOKEN"` 或 `-H "X-API-Token: $TOKEN"`。

以上任意一项失败，**不要凭空假设接口可用**，先按 [references/troubleshooting.md](references/troubleshooting.md) 排查。

### 0.5 服务还没部署？

如果 `/healthz` 探测不通、或用户明确说"还没装"，**先部署再写业务代码**，用
[recipes/install-and-deploy.md](recipes/install-and-deploy.md)。最省事的是仓库自带的一键脚本：

```powershell
# Windows：go 模式（也可 -Mode binary / docker / compose），自动生成配置并自检
powershell -ExecutionPolicy Bypass -File scripts/install.ps1 -Port 18888
```

```bash
# Linux / macOS
./scripts/install.sh --port 18888
```

脚本会自动完成：端口预检 → 目录准备 → 编译/取镜像 → **生成 config.yaml** → 启动 → 轮询 `/healthz` → 输出接入信息。
不要自己手写配置去猜字段（缺项虽有默认值，但端口/数据目录写错会导致"起来了却连不上"）。

## 1. 心智模型（决定你的代码怎么写）

| 概念 | 含义 | 对你的影响 |
|---|---|---|
| `key` | 文档唯一标识，**由你提供**（如 `post-123`、文章 slug） | 重复 POST 同一个 key = 全量覆盖；旧内容立即不可见 |
| `fields` | 动态字段（`title`/`content`/`tags`…），字段名你定 | 字段必须先出现在 schema 或写到 `dynamic:true` 的索引里才能检索 |
| 写入即可见 | 写成功就立刻能搜到（先进内存表，不等落盘） | 不需要"等索引刷新"的 sleep |
| 搜索 | 词项匹配 + BM25 + 业务分，返回 `key` 列表 | 结果只保证 `key` 唯一；正文自己按 key 从数据库取，或用 `with_fields=true` 直接拿 |
| `positions` | 命中词在文档里的位置 | 用于高亮与"这个词在哪里出现"；默认关闭（省开销） |
| `auto_tags` | **写入时自动生成的标签**（默认开启） | 直接读 `GET doc` 的 `auto_tags`；不要自己再算标签 |
| `total` | 匹配总数（精确） | 可以直接做分页总数展示 |

### 1.1 标签聚合（v1.0.6）：分类页/标签云直接取 searchd

- `GET /v1/indices/{name}/tags/top?size=20` 返回**全库前 20 个标签**，默认 `field=auto_tags`。
  **排序口径固定**：`count` = **包含该标签的存活文档数**（文档频率，不是词频/出现次数），
  count 降序、相同按标签字典序；`total_terms` 是候选标签总数；`ratio = count/docs`。
  业务端**不需要**再自己遍历文档或扫 DB 汇总标签。
- `GET /v1/indices/{name}/facets?fields=tags,category` 做通用 facet；
  加 `group_by=category` 做分组统计（例如"每个分类下的 Top 标签"）。
- 聚合字段必须是 `keyword`。`auto_tags` 默认 `index:false`，此时走全库扫描（`source=scan`）；
  大语料建议 `auto_tags.index: true` 或自建 keyword 标签字段，走倒排（`source=index`）。

## 2. 决策树：要做这件事 → 读哪份文档

| 你要做 | 读 |
|---|---|
| 调接口、看端点/参数/响应/错误码 | [references/api.md](references/api.md) |
| 设计字段、选分词器、调权重、多值字段 | [references/schema-and-analysis.md](references/schema-and-analysis.md) |
| 写查询、排序、分页、高亮、位置 | [references/query-and-ranking.md](references/query-and-ranking.md) |
| 做搜索框联想（词项/拼音/首字母） | [references/suggest.md](references/suggest.md) |
| 用/调自动标签 | [references/api.md](references/api.md) 自动标签章 |
| **标签云/分类页（全库 TopN、facet、分组统计）** | [references/api.md](references/api.md) §3.5 聚合 |
| 部署、配置、备份、监控、鉴权、限流 | [references/ops-and-config.md](references/ops-and-config.md) |
| **还没部署 / 要装到新机器** | [recipes/install-and-deploy.md](recipes/install-and-deploy.md)（含 `scripts/install.ps1` / `install.sh`） |
| 报错了 | [references/troubleshooting.md](references/troubleshooting.md) |
| **博客/内容站从零接搜索** | [recipes/blog-search.md](recipes/blog-search.md) ← 首选 |
| 前端搜索框与结果页 | [recipes/frontend-integration.md](recipes/frontend-integration.md) |
| 发布/更新/删除时同步索引 | [recipes/backend-sync.md](recipes/backend-sync.md) |

## 3. 最小接入路径（照这个顺序做）

1. **建索引**：一次性，`PUT /v1/indices/<name>` 带 schema。字段至少要有 `title` 和 `content`，
   两者都用 `analyzer: "zh"`（中文）或 `"en"`（英文），`title` 权重给高（如 3.0）。
   分类/标签字段（`category`/`tags`）用 `analyzer: "keyword"`。
2. **回填历史数据**：用 `POST /v1/indices/<name>/docs/bulk` 批量 NDJSON（每批 500–2000 条）。
3. **接入增量**：发布/更新走 `PUT /v1/indices/<name>/docs/<key>`，删除走 `DELETE .../docs/<key>`。
4. **实现搜索**：`GET /v1/indices/<name>/search?q=...`，按需加 `highlight=true` / `with_fields=true`。
5. **实现联想**：`GET /v1/indices/<name>/suggest?q=<前缀>`，接搜索框下拉。
6. **实现分类/标签页**：`GET .../tags/top?size=20`（标签云）与 `GET .../facets?fields=tags,category`（分类页），
   不要再自己扫全库汇总。
7. **验证**：跑 `<SKILL_DIR>/scripts/smoke.ps1`（或按 [references/api.md](references/api.md) 手工跑一遍）。

## 4. 硬约束（写代码前必须知道，违反会直接出 bug）

1. **深分页上限**：`page*size ≤ 10000`，超过直接 **400**。要翻更深必须换方案（按时间/ID 游标自己筛）。
2. **`size` 上限 100**，超过会被夹到 100（不是报错）。
3. **`multi_value` 默认 true**：字段不写这个属性就允许数组。要禁止数组必须显式 `"multi_value": false`，
   否则业务方传数组会被接受并入库。
4. **中文分词结果取决于词典**：收录词保持完整（`技术`/`编程`），复合短语被拆（`电力负荷预测`→`电力`/`负荷`/`预测`），未收录词退化成单字（`泛型`→`泛`/`型`）。因此**枚举/标签字段用 `keyword`**（整串一个 term，且大小写与空白敏感：不折叠、不 trim），**联想前缀用真实词条**（`泛`/`泛化`），**搜索可用长词**（多 token 组合命中）。
5. **短语查询是 AND 近似**：`"类型参数"` 只保证两个词都出现，**不校验相邻**。需要真正相邻匹配请自己二次过滤。
6. **`positions` 是值内 rune 偏移**，不是 token 序号；多值字段用 `value_index` 区分第几个值。
7. **删除是幂等的**：删不存在的 key 返回 `200 + deleted:false`，不要当错误处理。`key` 必须由客户端编码（`encodeURIComponent` / `url.PathEscape`）；服务端解码一次，支持含 `/` 的层级 key（B 端点除外）。
8. **`/healthz` 是裸响应**：没有 `code/msg/data` 信封，也不带 `request_id`。别用统一的信封解析器解它。
9. **不要并发写同一个 key**：版本以服务端单调递增为准，后写覆盖前写；并发覆盖会导致业务语义混乱。
10. **不要为每条文档单独发一次 PUT**：用 bulk，否则延迟与吞吐都会很难看。
11. **自动标签是"关键词"不是"分类"**：`auto_tags` 随语料变化（idf 用当前全库 df），别当固定值缓存；栏目/分类仍用你自己的 `category`（`keyword`）。默认 `index:false`，要 `+auto_tags:词` 过滤需改配置并跑一次 `tags/recompute`。
12. **聚合字段必须是 `keyword`**：`tags/top`、`facets` 只接受 keyword 字段（否则 400）。无 `group_by` 时字段需 `stored:true` 或已进倒排；有 `group_by` 时参与字段与分组字段都必须 `stored:true`（分组要读原文算共现）。`field` 默认是 `auto_tags`；`size` 默认 20（`tags/top`）/ 10（`facets`），上限均为 200，越界 400；`group_size` 上限 200。
13. **聚合结果带缓存**：`facets.cache_seconds` 默认 30 秒；任何写入/重建都会立即使缓存失效（响应 `cache_hit` 可观测）。`source=index` 表示走倒排快路径（快、精确），`source=scan` 表示全库扫描（O(N)，大语料请给标签字段建 keyword 倒排）。`partial=true` 表示被 `facets.max_scan_docs` 截断，计数不完整，不要当精确值展示。

## 5. 统一响应格式（除 `/healthz` 外）

```json
{"code":0,"msg":"ok","request_id":"...","data":{...}}
```

- `code=0` 成功；非 0 时 **HTTP 状态码与 code 同值**。
- 常见：`400` 参数不合法、`401` 未授权、`404` 不存在、`409` 冲突、`413` 请求体过大、`429` 限流、`504` 超时。
- **写客户端时按 code 分支，不要只看 HTTP 状态**（两者一致，但 code 更明确）。

## 6. 验证清单（每次改完都跑）

- [ ] `GET /healthz` 返回 `status=ok`
- [ ] 目标索引 `GET /v1/indices/<name>/stats` 的 `docs` 与业务数据量量级一致（不是 0，也不是明显偏多）
- [ ] 写入一篇文档后**立即**能搜到（验证"写后可见"）
- [ ] 搜索常用词返回 `total>0`，首屏 `hits` 有 `key`
- [ ] 开 `highlight=true` 时 `highlight` 里含 `<em>`
- [ ] 开 `positions=true` 时 `matches[].positions` 非空
- [ ] 联想前缀（用户输入的第一个字）能出候选
- [ ] `GET .../tags/top?size=20` 能返回 `items`，`count` 降序且 `docs > 0`
- [ ] `GET .../facets?fields=tags,category` 能返回各字段 facet；`group_by=category` 能返回 `groups`
- [ ] 聚合响应 `source` 符合预期（大语料应为 `index`；`scan` 时评估是否需要给标签字段建倒排）
- [ ] 删除后立刻搜不到
- [ ] 深分页超过 10000 时得到 **400**（确认客户端有兜底而不是白屏）

跑脚本一次全绿更省事：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
```

## 7. 反模式（明确不要做）

| 反模式 | 为什么错 | 正确做法 |
|---|---|---|
| 用 ES 的 `match` / `query_string` DSL | searchd 只有 `q` 字符串语法 | 用 `q=词 +必含 -排除 field:词 "短语"` |
| 每次搜索前 `POST /rebuild` | 重建是全量重分析，代价极大 | 正常写入即可；只在"换分词器/字段"后重建一次 |
| 每条文档一个 HTTP 请求做全量导入 | 慢一个数量级 | `docs/bulk` 批量，500–2000/批 |
| 把 searchd 当数据库 | 它只返回 `key` 与 stored 字段 | 业务数据以你的 DB 为准，searchd 只做检索 |
| 依赖 `total` 做深翻页 | 10000 上限 | 首屏用 `total`，深翻页换游标 |
| 自己拼中文分词/拼音 | 服务已内置 | 用 `analyzer: zh` 与 `suggest` 的 `type=auto` |
| 自己扫全库/逐篇 `GET doc` 汇总标签 | O(N) 次 HTTP，慢且易错 | 用 `GET .../tags/top` 或 `GET .../facets`（v1.0.6） |
| 用 `zh` 字段做标签/分类聚合 | 复合值被切分，聚合出来的不是业务标签 | 标签/分类字段用 `analyzer: "keyword"` |
| 把 `auto_tags` 当固定分类 | 它随语料动态变化 | 分类用自有 `category`（keyword）；标签云用 `/tags/top` 实时聚合 |
| 在客户端存 token 明文到公开仓库 | 泄露 | 走后端代理搜索接口，token 留在服务端 |

## 8. 与各个项目的集成形态

- **推荐**：项目后端封装一个 search client（建索引、写入、搜索、联想、标签聚合），前端只调你自己的 `/api/search`，
  由后端加 token 并做字段裁剪（不把内部字段泄给浏览器）。分类页/标签云由后端调 `/tags/top`、`/facets` 后直接返回，
  不需要在前端或数据库里二次汇总。
- 前端**不要**直接调 searchd（除非内网且无鉴权）；否则 token 会暴露在浏览器。
- 管理台（`/admin`）只给运维用，不要接进业务页面。

具体代码片段见 [recipes/frontend-integration.md](recipes/frontend-integration.md) 与
[recipes/backend-sync.md](recipes/backend-sync.md)。
