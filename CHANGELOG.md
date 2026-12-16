# 变更记录

## v1.0.1 — 2026-12-16

新增**Web 管理台**：浏览器打开 `http://<host>:<port>/admin` 即可调试查询、查看数据与资源占用。
单文件内嵌（`go:embed`）、无外部依赖、离线可用。

### 新增

- **管理台页面** `GET /admin`（免鉴权，页面本身不含数据）
  - **资源占用**：heap_alloc / heap_inuse / heap_sys / sys、GC 次数与距上次 GC、goroutines，
    以及 `heap_alloc / next_gc` 进度条（直观看出离下次 GC 有多近）。
  - **磁盘占用**：数据目录总量、每个索引的「总计 / 段 / WAL / 原文 / 倒排 / 段数」，
    段级明细（段目录、文档数、存活数、体积）。
  - **运行时**：Go 版本、NumCPU/GOMAXPROCS、GC 次数、GOGC 与 GOMEMLIMIT。
  - **索引视图**：schema 表（字段 id/可检索/存储/位置/多值/权重/分析器）、stats、段列表、原始 JSON。
  - **搜索调试**：查询语法、fields、sort、分页、高亮/位置/原文、hl_fields、w_order/w_time 覆盖；
    结果区展示分数、key、高亮片段、`matches` 条数，并附完整原始 JSON。
  - **文档查看**：按 key 读取 stored 字段（支持 `include_fields`）。
  - **位置查询**：按 key + terms 查 `matches`（B 端点）。
  - **联想调试**：q/size/type/fields，展示候选的 df 与命中字段。
  - **运维操作**：重建索引、重建联想索引（带确认）。
- **概览接口** `GET /admin/api/overview`（**受 token 保护**）：版本、运行时长、内存、运行时、
  磁盘（含段级明细）、索引清单、是否开启鉴权。
- engine 新增 `SystemStats()`：目录扫描统计磁盘占用（数据目录 / 索引 / 段 / 原文块 / 倒排），
  并采集运行时与内存指标。

### 变更

- 鉴权放行范围新增 `/admin`（仅静态页）；`/admin/api/*` 与 `/v1/*` 仍需 token。
  页面右上角填 token 后保存在浏览器 `localStorage`，前端请求自动带 `Authorization`。
- 管理台每 15 秒自动刷新一次概览（只读接口，压力很小）。

### 测试

- `internal/httpsvc/admin_test.go`：页面可达性与关键区块、概览字段结构、
  「静态页放行但接口拒绝无 token 请求」、写入+落段后磁盘占用增长、段统计正确，
  以及前端脚本引用的元素 id 完整性静态校验（防单文件 UI 拼错 id 导致点击无响应）。

## v1.0.0 — 2026-12-15

首个正式发布版。定位：**轻量级单机倒排搜索服务**（HTTP 服务，非库），面向 100 万以内数据。

### 功能

- **索引管理**：动态字段、schema 回读、删除、`rebuild`（在线重建，重建期间可查可写）。
- **文档写入**：按 `key` 覆盖写、读、删（幂等删除）、NDJSON `bulk`（支持 gzip、坏行隔离、`delete` 行）。
- **检索**：`词` / `+必须` / `-排除` / `field:词` / `"短语"`（AND 近似）混合语法；`fields`、`sort`（score/rel/time/order/freq）、`page/size`（深分页 10000 上限）、`w_rel/w_order/w_time`、`k1/b` 覆盖。
- **评分**：字段加权 BM25 + 业务分（`order_int` 归一 + 时间半衰），两阶段计算。
- **位置与高亮**：`positions=true` 返回 `matches`（term/field/value_index/positions）；服务端 `<em>` 高亮，多值字段按值返回数组，原文 HTML 转义。
- **多值字段**：同字段多值入索引，`position_gap` 防跨值误匹配。
- **联想补全**：词项前缀 + 全拼 + 首字母，返回 `df`、命中字段、`matched_by`；`type` 强制模式、`fields` 过滤、`refresh_interval` 自动刷新与手动 `reload`。
- **安全**：静态 token（`Bearer` / `X-API-Token`，常量时间比较）、按客户端 IP 令牌桶限流（429 + `Retry-After`）、`/healthz` 免鉴权。
- **运维**：`/healthz`、`/stats`（含 heap 指标）、慢查询日志（阈值可配）、可选 pprof、`runtime.gc_percent/memory_limit_mb` 运行时参数、`snapshot`/`restore` CLI、`verify` 段校验、`-version`。

### 索引结构（对齐 Lucene）

不可变段 + 段局部 `docId`/`docBase`、合并重编号；每字段独立倒排 `(term, fieldId)`；term 字典前端编码分块 + 块索引；
postings 为 FOR 位打包块 + 单级块 skip + 块级 `maxTF` impacts；norms 为独立 `uint16` 数组；
位置为 `(valueIdx, ordinal, startRune)`；WAL + memtable + tombstones + 分层合并 + manifest 原子切换。

### 实测（1M 文档，本机 11 代 i5）

| 指标 | 结果 |
|---|---|
| 写入吞吐 | 2,952 docs/s（≥1,000 要求） |
| 索引体积 | 438.9 MB 原文 → 478 MB（1.09×，≤2× 要求） |
| 单常见词 P99 | 18.58 ms（≤20 ms 要求） |
| 3 词 + 高亮 P99 | 24.86 ms（≤50 ms 要求） |
| 索引常驻内存 | RSS 265 MB（≤2 GB 要求） |
| 冷启动首查 | 20.7 ms（修复前 1,511 ms） |
| 联想 1M 词项 | 构建 1.65 s、内存 ~310 MB、P99 0.5–4.1 ms |

详细数据与测量方法：`bench/RESULTS.md`。

### 已知限制

- 单机，无副本/无分片；跨进程锁未实现（同一数据目录只应起一个实例）。
- `block-max WAND` 未实现（T3.8 延期），执行路径为位图 + 分数数组 + top-K 堆；实测已满足延迟门槛。
- 短语查询为「同子句内 AND」近似，不校验相邻位置。
- 深分页上限 10000，无 `search_after`。
- 管理界面、查询结果缓存、同义词、通配查询未实现（P2）。

### 本次发布

- `pkg/version` 默认版本号定为 `v1.0.0`（未注入 ldflags 时也自报该版本）。
- Docker 构建默认 `ARG VERSION=v1.0.0`。
- 打 tag `v1.0.0`。
