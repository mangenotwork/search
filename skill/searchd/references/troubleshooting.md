# 排错手册

> 🌐 **中文** | [English](troubleshooting.en.md)

按"现象 → 可能原因 → 动作"查。先跑一遍连通性检查，再往下对号。

```bash
curl -s http://127.0.0.1:18888/healthz
curl -s http://127.0.0.1:18888/v1/indices
```

---

## A. 连不上 / 请求全失败

| 现象 | 原因 | 动作 |
|---|---|---|
| `connection refused` | 服务没起 / 端口不对 | 确认进程在跑；看 `config.yaml` 的 `server.addr` |
| `i/o timeout` | 地址写错、防火墙、容器端口没映射 | 确认 `host:port`；容器检查 `-p` 映射 |
| 健康检查 503 + `disk_writable:false` | 数据目录不可写（权限/磁盘满） | 修权限或换 `data.path` |
| 所有请求 401 | 服务开了 token，客户端没带 | 加 `Authorization: Bearer` 或 `X-API-Token` |
| 大量 429 | 触发限流 | 看 `Retry-After` 退避；或提高 `rate_limit_qps` |

## B. 搜不到预期结果

按顺序排查（**不要一上来就改分词器**）：

1. **文档写进去了吗**：`GET /v1/indices/<name>/stats` 看 `docs`/`live_docs`。
2. **字段是 indexed 吗**：`GET /v1/indices/<name>` 看 schema 里该字段 `index:true`。
3. **字段在检索范围内吗**：`q` 默认只搜 `default_fields`。
   加上 `fields=title,content` 或显式 `field:词` 再试。
4. **词被分词切开了吗**：中文分词取决于词典——未收录词退化成单字（`泛型` → `泛`+`型`），复合短语被拆（`电力负荷预测` → `电力`/`负荷`/`预测`）。用单字（`泛`）试一下能命中，
   说明是分词粒度问题，不是索引问题。
5. **是不是被排除了**：`-词`、`+词` 组合是否让它被过滤掉。
6. **文档是否被更新覆盖**：同 key 覆盖后旧内容立刻不可见 —— 检查 key 是否重复。
7. **是否删除了**：`GET .../docs/<key>` 返回 404 说明已删。

```bash
# 一步步缩小范围
curl -s ".../search?q=%E6%B3%9B&fields=title,content"     # 单字 + 显式字段
curl -s ".../search?q=%E6%B3%9B&with_fields=true"          # 看命中了哪些
```

## C. 报错码对照

| code | 典型 msg | 原因 | 动作 |
|---|---|---|---|
| 400 | `参数不合法: 未知字段: xxx` | `q` 里写了不存在/未 indexed 的字段 | 改用 schema 里 `indexed:true` 的字段名 |
| 400 | `参数不合法: 深分页超出限制：from+size ≤ 10000` | 翻页太深 | 减小 page/size，或换游标方案 |
| 400 | `查询过长` / `查询不能为空` | `q` 空或超过 1024 字节 | 校验输入，限制前端长度 |
| 400 | `字段 subtitle 不允许多值` | 该字段 `multi_value:false` 却传了数组 | 改成单值，或改 schema |
| 400 | `analyzer 不可用` | 建索引时写了不支持的 analyzer | 用 `zh`/`en`/`keyword` |
| 400 | `字段 xxx 未存储，无法重建（需 stored=true）` | `rebuild` 需要 stored 原文 | 重建前把所有 indexed 字段设为 stored |
| 400 | `聚合字段 xxx 必须是 keyword 分析器` | 聚合只支持 keyword 字段 | 标签/分类字段改 `analyzer:"keyword"` 后重建，或另建 keyword 字段 |
| 400 | `字段 xxx 必须 stored=true 才能聚合` | 字段未进倒排，且没存原文 | 开 `stored:true`，或让字段 `indexed:true` 走倒排快路径 |
| 400 | `size 取值 1..200` / `group_size 取值 1..200` / `sort 仅支持 count / term` | 聚合参数越界或拼错 | 按 API 参考修正；`size` 不是搜索的 100 上限 |
| 404 | `索引不存在` | 索引名写错 / 未创建 / 已删除 | `GET /v1/indices` 确认 |
| 404 | `文档不存在` | key 不存在或已删 | 检查 key |
| 404 | `接口不存在: /v1/xxx` | 路径拼错 | 对照 API 参考 |
| 409 | 冲突 | 重复创建同名索引 | 复用已有索引或换名 |
| 413 | — | 请求体超过 `max_body_bytes` | 拆批或调大上限 |
| 504 | `查询超时` | 查询超过 `query_timeout` | 收窄查询、加 `size` 限制、调大超时 |
| 500 | `内部错误` | 服务端异常 | 看服务日志；若是自定义字段/异常输入导致，记录并反馈 |

## D. 高亮不对

| 现象 | 原因 | 动作 |
|---|---|---|
| `highlight` 缺失 | 没传 `highlight=true`，或该字段没有命中 | 传参；用 `positions=true` 确认命中字段 |
| 只高亮了一部分 | `hl_fields` 限定了字段；或 `hl_size` 太小 | 去掉 `hl_fields` / 调大 `hl_size` |
| 多值字段拿到数组不知道怎么渲染 | 设计如此：多值按值返回数组 | 前端按数组逐个渲染 |
| 看到 `\u003cem\u003e` | 是 JSON 转义，解析后就是 `<em>` | 先 `JSON.parse` 再渲染 |
| 高亮片段里出现 HTML 标签 | 原文本身是 HTML（写入了未清洗的正文） | 写入前把正文转成纯文本 |

## E. 位置（B 端点）查不到

| 现象 | 原因 | 动作 |
|---|---|---|
| `matches: []` | 用的 `term` 不是分词后的 term（如传 `泛型` 而词典里是 `泛`） | 换单字/真实词条；或先用 `suggest` 探词 |
| 400 | 缺 `terms` 参数 | 传 `terms=` |
| 404 | key 不存在 | 确认 key |
| 字段过滤后为空 | `fields` 限定到了不含该词的字段 | 去掉 `fields` 再试 |

## F. 联想没候选

| 现象 | 原因 | 动作 |
|---|---|---|
| 恒空 | 前缀不是词典 term 的前缀（中文被切词） | 用更短前缀（首 1 个字） |
| 新词不出现 | 联想索引未重建 | `POST /suggest/reload`，或等 `refresh_interval` |
| `pinyin_available:false` | 拼音被禁用/超内存降级 | 检查 `suggest.pinyin`、`suggest.memory_bytes` |
| `truncated:true` | 前缀命中太多节点 | 多输入一个字；或调大 `max_visit_nodes` |
| `mode:fallback` | 前缀树不可用 | 提高 `suggest.memory_bytes` |

## G. 性能问题

| 现象 | 原因 | 动作 |
|---|---|---|
| 单查询慢（几十 ms+） | 热词 df 极高、段数多、缓存冷 | 看日志 `slow_query`；确认 `search.warmup_terms`、`postings_cache_blocks` 生效 |
| 首查特别慢（秒级） | 冷启动：词典加载 + 磁盘冷读 | 启动时已同步加载分析器；确认 `warmup_terms > 0`，等服务就绪再压测 |
| 写入越来越慢 | GC 压力 / 段太多 / 合并跟不上 | 看 `/admin/api/overview` 的 GC 与段数；调 `segment_docs`、`merge_max_docs` |
| bulk 超时 | 单批太大 / `memory_limit_mb` 过低 | 降批量；把 `memory_limit_mb` 设为 0 或 ≥ 存活堆 1.5 倍 |
| RSS 很高但堆不大 | 虚拟内存保留（Go 正常现象） | 看 `heap_alloc_mb`，不要只看 RSS |
| 查询 P99 抖动 | OS 页缓存冷、背景合并 | 预热、错峰重建；必要时加 `runtime.free_os_memory_seconds` |

## H. 写入异常

| 现象 | 原因 | 动作 |
|---|---|---|
| `failed>0` 但整体 200 | bulk 里个别行非法 | 看 `errors[]` 的 `line`/`msg`，修那一行 |
| 写入 200 但搜不到 | 字段 `indexed:false`，或该字段不在检索范围 | 检查 schema 与 `fields` |
| 覆盖后旧内容仍能搜到 | 用了不同的 key | key 必须稳定（用业务主键） |
| 大量删除后 docs 远大于 live_docs | 未合并 | 等待后台合并，或 `rebuild` |
| 写中文 key 报 404 | URL 里 key 未编码 | 对 key 做 `encodeURIComponent` / `url.PathEscape` |

## I. 标签聚合（`/tags/top`、`/facets`）

| 现象 | 原因 | 动作 |
|---|---|---|
| `items: []`，但确实有标签 | 字段没值 / `auto_tags` 被关闭 / 索引为空 | 查 `GET doc` 是否有该字段；确认 `docs>0` |
| `count` 比预期小 | 口径是**文档数**不是词频：同一文档重复值只算 1 次；已删文档不计 | 需要词频请用 `tf`，别拿 `count` 当出现次数 |
| `source=scan` 且很慢 | 字段未进倒排，走全库原文扫描 O(N) | 给标签/分类字段建 `keyword` 倒排（`auto_tags.index: true` 或自建字段） |
| `partial=true` | 命中了 `facets.max_scan_docs` 截断 | 调大/设 0；或让字段走倒排 |
| 聚合值被拆成单个字/词 | 字段用了 `zh` 而不是 `keyword` | 用 `keyword` 字段（已入库数据需重建/重刷） |
| `cache_hit` 长期 true 但数据像旧的 | 30 秒 TTL 内的正常复用；写入后应自动失效 | 确认写入确实成功（`code=0`）；跨进程多实例不支持共享缓存 |
| 分组结果很慢/很多 | `group_by` 总是全库扫描；分组字段基数过高 | 用低基数字段（`category`），别用 `tags` 本身做 `group_by` |

## J. 版本与部署不一致

```bash
searchd -version                 # 二进制版本
curl -s .../healthz              # 运行中进程版本
```

两者不一致 → 部署的是旧二进制，或启动的是另一个实例（端口/容器）。

## K. 收集信息再反馈

遇到 500 或疑难时，附上这些信息能快速定位：

1. `searchd -version`
2. `curl -s .../healthz`
3. 出错请求的完整 URL 与 `request_id`（响应体里有）
4. 服务日志里同 `request_id` 的记录（或 `msg=slow_query` 行）
5. `GET /v1/indices/<name>`（schema + stats）
6. `GET /admin/api/overview`（资源与段）
