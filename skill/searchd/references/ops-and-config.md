# 部署、配置与运维

> 🌐 **中文** | [English](ops-and-config.en.md)

## 1. 部署形态

单二进制、无外部依赖、无 CGO。支持 Windows / Linux（容器镜像也可用）。

**一键安装（推荐）**：`scripts/install.ps1`（Windows）/ `scripts/install.sh`（Linux/macOS），
支持 `go`（源码编译）/ `binary`（现成二进制）/ `docker` / `compose` 四种模式，
自动生成 `config.yaml` 并做 `/healthz` 自检。详见
[../recipes/install-and-deploy.md](../recipes/install-and-deploy.md)。

手工三条路径：

```bash
# 直接运行
./searchd -config config.yaml

# 版本（必须与 /healthz 的 version 一致）
./searchd -version      # searchd v1.0.6 (commit xxxx, built ...)

# Docker（数据目录固定 /opt/searchd/data，容器内监听 18888）
docker build -t searchd .
docker run -d --name searchd -p 18888:18888 \
  -v searchd-data:/opt/searchd/data searchd

# docker compose（仓库自带）
docker compose up -d
```

数据目录由 `data.path` 指定；**镜像内默认 `/opt/searchd/data`**（v1.0.2 起，不再是 `/data`）。
容器里改配置时，`data.path` 必须仍然指向 `/opt/searchd/data`，否则数据不会落到挂载卷。

## 2. 配置（`config.yaml`）

只列会直接影响接入的项（完整项见项目配置文件注释）：

```yaml
server:
  addr: "0.0.0.0:18888"
  query_timeout: 5s          # 查询超时，超过返回 504
  ingest_timeout: 300s       # 写入超时（长 bulk 用这个，不要调 HTTP WriteTimeout）
  max_body_bytes: 33554432   # 单请求体上限（超过 413）
  token: ""                  # 非空则开启鉴权；也可用 tokens: [a, b]
  rate_limit_qps: 0          # 每客户端 IP 令牌桶；0 关闭
  rate_burst: 0

data:
  path: "./data"
  sync: interval             # always / interval / never（WAL 落盘策略）
  segment_docs: 25000        # 内存表落段阈值
  merge_factor: 8
  merge_max_docs: 50000      # 单次合并文档上限（控内存峰值）
  docstore_cache_bytes: 67108864
  strip_html: false          # true = 写入时自动清洗可检索字段的 HTML

auto_tags:                   # v1.0.4：写入时自动提取标签（默认开启）
  enabled: true
  size: 5                    # 每篇最多标签数（1..32）
  field: "auto_tags"
  index: false               # true = 标签进倒排，可用 +auto_tags:词 过滤
  min_df: 0                  # 0=不按 df 过滤（标签来自本文独有词）
  min_tf: 2                  # 本文词频下限；标题命中的词放宽为 1
  title_fields: ["title"]
  title_boost: 2.0
  min_runes: 2
  max_runes: 24
  stopwords: ""
  df_cache_seconds: 30       # 全库词频快照缓存；0=每次重算（写入变慢）

search:
  warmup_terms: 200          # 启动后预热门词，降低冷启动首查延迟
  postings_cache_blocks: 4096 # 倒排块缓存（0 关闭）

facets:                      # v1.0.6：标签聚合 / facet 的结果缓存与扫描上限
  cache_seconds: 30          # 聚合结果 TTL；0=不缓存。任何写入/重建都会立即使其失效
  max_scan_docs: 0           # >0 时限制单次全库扫描文档数（截断时 partial=true）；0=不限

suggest:
  enabled: true
  refresh_interval: 5s       # 联想自动刷新周期
  pinyin: true
  memory_bytes: 402653184    # 联想索引内存上限（超限降级）

log:
  level: info
  slow_query_ms: 50          # 超过阈值记 slow_query 日志
  access_log: true

runtime:
  gc_percent: 50             # GOGC：越小堆越紧凑、GC 更频繁
  memory_limit_mb: 0         # GOMEMLIMIT：0 不限；**不要设得接近存活堆**
```

环境变量覆盖：前缀 `SEARCHD_`，例如 `SEARCHD_DATA_PATH=/var/lib/searchd`。

## 3. 容量参考（实测 1M 文档）

| 指标 | 实测 |
|---|---|
| 写入吞吐 | 约 2950 docs/s（HTTP + bulk） |
| 索引体积 | 约 1.09× 原文 |
| 索引常驻内存 | RSS 约 265 MB（打开后未查询） |
| 单常见词延迟 | P99 约 18.6 ms（1M） |
| 3 词 + 高亮 | P99 约 24.9 ms |
| 联想 1M 词项 | 构建约 1.65 s，内存约 310 MB |

规划建议：数据 ≤100 万文档、单机、README 里的默认参数即可。超出这个量级需要换方案。

## 4. 鉴权与限流

```yaml
server:
  token: "your-secret"       # 或 tokens: ["svc-a", "svc-b"]
  rate_limit_qps: 50
  rate_burst: 50
```

- 传法：`Authorization: Bearer <token>` 或 `X-API-Token: <token>`。
- 缺失/错误 → 401；限流 → 429 + `Retry-After` 头。
- 免鉴权路径：`/healthz`、`/admin`（静态页）。
- token 用常量时间比较；客户端 IP 优先取 `X-Forwarded-For` 首个。
- **服务端代理模式**：业务项目后端持有 token，浏览器只调你自己的接口。

## 5. 备份与恢复

```bash
# 快照（建议停写或低峰执行）
searchd snapshot -config config.yaml -index blog -out ./snap-blog

# 恢复到一个新数据目录
searchd restore -snapshot ./snap-blog -data ./data -index blog
```

- 快照是索引目录的完整拷贝（含 manifest / 段 / WAL）。
- 恢复目标必须不存在，避免覆盖。
- 也可以直接停服务后整目录拷贝（简单可靠）。

## 6. 体检与诊断

```bash
# 版本
searchd -version

# 段结构校验（全量解码 + 语义校验）
searchd verify -dir data/indices/blog/segments/seg_000001

# 段内容查看（调试用）
searchd segdump -dir data/indices/blog/segments/seg_000001 -sample 20

# 强制重建（换分词器/字段后）
searchd rebuild -config config.yaml -index blog
# 或者调接口：curl -X POST .../v1/indices/blog/rebuild
```

## 7. 监控

- **健康**：`GET /healthz`（`status=ok` / 503）
- **资源**：`GET /admin/api/overview`（内存、运行时、磁盘、索引清单、段级明细）
  - 采集建议 30–60s 一次；`disk` 是目录扫描，频繁调用没必要。
- **业务**：`GET /v1/indices/<name>/stats`（docs / live_docs / segments / pending_wal）
  - `docs` 与 `live_docs` 差得越来越多 → 删除多但没有合并，考虑重建或等合并。
- **慢查询**：日志里 `msg=slow_query`，字段含 `q`、`total`、`took_ms`（阈值 `log.slow_query_ms`）。
- **管理台**：浏览器打开 `/admin`，人工检查资源与搜索行为。

## 8. 运维动作的安全边界

| 动作 | 影响 | 建议 |
|---|---|---|
| `POST /rebuild` | 全量重分析，CPU/IO 高，产出新段 | 低峰执行；单索引粒度；不要定时跑 |
| `DELETE /v1/indices/<name>` | 索引不可用（目录移入 `.trash`） | 先确认业务可接受 |
| 改 `data.path` | 等同换库，需要迁移数据 | 停服务后迁移 |
| 改 `analyzer` / 字段权重 | 需要 `rebuild` 才生效 | 变更窗口内做 |
| 调 `memory_limit_mb` 过低 | GC 饥饿、写入变慢（甚至批量超时） | 保持 0 或 ≥ 存活堆 1.5 倍 |
| 停服务 | 搜索不可用 | 业务侧要有降级（空结果/缓存） |

## 9. 已知限制（写进你的架构决策）

- **单机**：无副本、无分片。故障恢复靠 WAL + 快照。
- **同一数据目录只能起一个实例**（没有跨进程锁）。
- **深分页 10000**、`size ≤ 100`。
- **短语是 AND 近似**，不校验相邻。
- **聚合能力有边界**：v1.0.6 支持 keyword 字段的全库标签 TopN / facet / 分组统计；
  无 SQL 式任意聚合、无 JOIN、无向量、无数值范围查询。字段未进倒排时聚合是全库扫描 O(N)，
  大语料请给标签/分类字段建 keyword 倒排（或 `auto_tags.index: true`）。
- **无 `search_after` 游标**。
- WAND 类高级剪枝未实现（不影响正确性，只是高 df 场景的极限性能）。
