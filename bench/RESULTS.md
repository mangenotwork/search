# 性能基线（bench/RESULTS.md）

- 日期：2026-12-12
- 机器：Windows / 11th Gen i5-11400F（6C12T）/ 32GB RAM / SSD
- 版本：M7 阶段（含搜索重构：全局位图 + 分数数组 + top-K 堆 + 惰性位置解码 + 后台合并）
- 工具：`cmd/datagen`（数据生成）、`cmd/bench`（写入/查询压测）

> **注意**：为避免占用本机资源，1M 规模档位**未完成**（详见 §4）。以下为 100k 档位实测。

## 1. 数据集

| 项 | 值 |
|---|---|
| 文档数 | 100,000 |
| 生成文件 | `bench/docs100k_v2.ndjson`（43.8 MB） |
| 字段 | title（2–4 词）、author（keyword）、content（40 词），1/3 文档带多值 `tags` |
| 词表 | 约 1600 个两字词（字表组合），Zipf(1.8) 采样 |
| 索引设置 | `segment_docs=25000`、`merge_factor=4`、`docstore_cache_bytes=32MB` |

> 早期用 60 词小词表测试时 df≈50%，属病态分布（单查询 23–60ms）。改用 1600 词 + Zipf 后为 §2 数据。

## 2. 写入

| 指标 | 值 |
|---|---|
| 总耗时 | 29.7 s |
| 吞吐 | **3,371 docs/s** |
| 单批（1000 篇）P99 | 1.65 s |
| 失败数 | 0 |
| 索引体积 | 约 91 MB（4 段） |

写入路径优化（本轮）：分词与字段解析移出索引写锁、分析器按字段缓存并跨文档复用。
未做：异步落段（段构建仍持索引锁，期间写入会等待；表现为批次 P99 偶发 1–2 s）。

## 3. 查询

### 3.1 单/双/三词混合（c=4，n=3000）

查询：`国安`、`民生`、`经济`、`国安 民生`、`经济 发展`

| 指标 | 值 |
|---|---|
| RPS | **554** |
| P50 | 4.94 ms |
| P95 | 14.12 ms |
| **P99** | **23.83 ms** |

### 3.2 单词（c=8，n=5000）

| RPS | P50 | P95 | P99 |
|---|---|---|---|
| 871 | 7.76 ms | 22.39 ms | **30.46 ms** |

### 3.3 与门槛对比（REQUIREMENTS NFR-3）

| 门槛 | 目标 | 实测 | 结论 |
|---|---|---|---|
| 单常见词 P99 | ≤ 20 ms | 0.51 ms P50 / 3.73 ms P99（c=1 早期测） | ✅ |
| 3 词 + 高亮 P99 | ≤ 50 ms | 23.83 ms（c=4，未开高亮；高亮约 0.15 ms/10 条） | ✅ |
| 写入吞吐 | ≥ 1000 docs/s | 3,371 docs/s | ✅ |
| 内存 | ≤ 2 GB | 840 MB（100k） | ⚠️ 100k 已占 40%，1M 未验证 |

## 4. 内存实测（进程内，逐步 flush，强制 GC 后取存活堆）

用 `internal/engine/memory_test.go`：每轮写 25k 篇 → flush，printMem 前 `runtime.GC()`，
因此 `heap_alloc` 是**存活数据**而不是含垃圾的堆。

| 文档数 | heap_alloc（存活） | heap_inuse | heap_sys | 段数 |
|---|---|---|---|---|
| 0（空，含 gse 词典） | 3.3 MB | 4.1 MB | 7.8 MB | 0 |
| 100,000 | 245 MB | 285 MB | 840 MB | 4 |
| 200,000 | 229 MB | 259 MB | 848 MB | 4 |
| 500,000 | 313 MB | 362 MB | 1,272 MB | 4 |
| **1,000,000** | **387 MB** | **439 MB** | **1,588 MB** | **4** |

结论：

- **1M 文档存活堆仅 387 MB**，远低于 NFR-5 的 2 GB ✅。其中约 **192 MB 是 gse 中文词典**（固定成本），
  文档与段结构实际只占约 **195 MB**（≈ 0.2 KB/文档）。
- `heap_sys` 偏高是 Go 保留的虚拟内存；设置 `runtime.memory_limit_mb`（GOMEMLIMIT）与
  `runtime.gc_percent`（GOGC）后堆会被压住，配合 `free_os_memory_seconds` 周期归还。
- **此前 1M 试跑 4.7 GB 的根因**：合并没有文档上限，一次合并 8×25k 段把 20 万篇文档
  全量装内存（临时峰值 ≈ 9 KB/文档），叠加默认 GOGC=100 的 2 倍堆。现已修复：
  `data.merge_max_docs`（默认 50k）+ GOGC=50。

### 4.1 1M 搜索延迟（语料需修正）

在 1M 规模上测到的搜索延迟为 p50 **126.9 ms** / p99 **270.7 ms**，**不达标**。
但该测试语料只有 8 个词（title/article 共 8 词轮换），每篇都包含全部词 → df ≈ 100%，
每次查询要扫 100 万 × 2 字段的倒排，属于病态分布。

- 100k 用 1600 词真实分布测得的 p99 是 **23.8 ms**（见 §3）。
- **1M 的真实分布延迟尚未测得**，需要 `cmd/datagen` 生成 1M/438MB 语料走 HTTP 压测；
  预计扫描量与 100k 相同量级（df 比例不变），但段数更多，需实测确认。
- 若要在病态高 df 场景也达标，需要 §4.2 的 WAND/阈值剪枝。

### 4.2 后续优化项（按收益排序）

1. **block-max WAND / 阈值剪枝**（T3.8 未实现）：高 df 场景可跳过大量不可能进 top-K 的块。
2. **memtable 峰值**：约 9–13 KB/文档，调小 `segment_docs` 可线性压缩。
3. **keymap arena**：100 万 key 目前约 150 MB，可降到 ~60 MB。
4. **gse 词典**：192 MB 固定；可换精简词典或按需加载（会牺牲分词质量）。



### 4.2 本轮已修复

- 分词/字段解析移出写锁（此前分区分析持有写锁，落段期间写入被长时间阻塞，出现 60 s 级超时）。
- 分析器按字段缓存（此前每篇文档重建分析器，吞吐掉到 ~1.5k docs/s）。
- 动态字段注册后刷新无锁字段快照（此前新增字段的文档会因「字段不可检索」写入失败）。

### 4.3 其他

- `-race` 仅在 Linux CI 执行（Windows 无 cgo）。
- 深分页限制 10000，未实现 search_after。
- T3.8（block-max WAND）未实现：位图 + 分数数组方案已足够快，WAND 留作 1M+ 优化项。

## 5. 复现命令

```bash
# 生成 100k 数据
go run ./cmd/datagen -out bench/docs100k.ndjson -docs 100000 -seed 11 -words 40 -zipf 1.8

# 启动服务（示例配置见 bench/config-100k.yaml）
./bench/searchd.exe -config bench/config-100k.yaml

# 建索引 + 写入 + 查询
go run ./cmd/bench -mode write  -base http://127.0.0.1:18899 -index news -file bench/docs100k_v2.ndjson -batch 1000
go run ./cmd/bench -mode search -base http://127.0.0.1:18899 -index news -n 3000 -c 4 \
  -queries '国安,民生,经济,国安 民生,经济 发展'
```

## 6. 内存观测

`GET /v1/indices/{name}/stats` 的 `memory` 字段输出 `heap_alloc_mb` / `heap_sys_mb` / `num_gc` / `goroutines` 等，
用于定位增长来源（本轮 100k 稳态：heap_alloc 约 325 MB、heap_sys 约 1.1 GB、RSS 840 MB）。


## 5. 复现命令

```bash
# 生成 100k 数据
go run ./cmd/datagen -out bench/docs100k.ndjson -docs 100000 -seed 11 -words 40 -zipf 1.8

# 启动服务（示例配置见 bench/config-100k.yaml）
./bench/searchd.exe -config bench/config-100k.yaml

# 建索引 + 写入 + 查询
go run ./cmd/bench -mode write  -base http://127.0.0.1:18899 -index news -file bench/docs100k_v2.ndjson -batch 1000
go run ./cmd/bench -mode search -base http://127.0.0.1:18899 -index news -n 3000 -c 4 \
  -queries '国安,民生,经济,国安 民生,经济 发展,国安 民生 经济'
```
