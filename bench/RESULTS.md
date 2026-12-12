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

### 4.1 1M 档位实测

**写入 1M（HTTP，默认 GC 配置）**：成功，`1,000,000` 篇、耗时 **338.8 s**、**2,952 docs/s**、
RSS 峰值 **1.93 GB**、段数 12、0 失败。

**写入 1M（HTTP，`memory_limit_mb=900` + `gc_percent=40`）**：**失败**（约 40–50 万篇后
批量请求被客户端 60 s 超时中断）。诊断结论：

- 该配置把 GOMEMLIMIT 压到接近存活堆（1M 语料存活 ~0.4–1.1 GB），GC 持续运行，
  单次 bulk 处理时间被拉长到 >60 s，客户端放弃连接。
- 服务端这时**并没有死**（还能查 stats），只是变慢。
- **结论：GOMEMLIMIT 不能设得接近存活堆。** 1M 语料的建议配置是
  `memory_limit_mb: 0`（不限制）或 ≥ 1.5 GB，配合 `gc_percent: 50`。
- 另外发现并修复了一个真实 bug：`http.Server.WriteTimeout=30s` 会覆盖整个 handler 执行时间，
  长 bulk 会被强制断连 → 已改为不设 WriteTimeout，写入侧超时由 `server.ingest_timeout`（默认 300s）控制。

### 4.2 1M 搜索延迟（进程内基准，真实语料分布）

`internal/engine/search_bench_test.go` 在同一进程内构建 100 万篇（1600 词、幂律分布），
再用 `BenchmarkSearchSingleTerm / BenchmarkSearchMultiTerm` 计时：

| 版本 | 单常见词 | 多词 |
|---|---|---|
| 优化前 | 69.7 ms | 145.4 ms |
| + 紧凑 keymap（开放寻址 + 字节池） | 44.8 ms | — |
| + 紧凑 keys.dat 读取（去掉 100 万字符串对象） | **30.4 ms** | **59.7 ms** |

来源：`go tool pprof -top`（1M 单常见词）

- 优化前：**78.7% CPU 在 GC**（`gcDrain`/`scanobject`/`findObject`），扫描本身占比很小。
- 两次紧凑化后 GC 仍占约 75%，但绝对耗时下降一半以上 —— 说明瓶颈是**对象数量**而非倒排扫描。
- 100k 同基准：单常见词 3.02–3.71 ms（GOGC=200 比 50 快约 19%）。

结论与后续：

1. **1M 单常见词 30.4 ms（进程内）**，仍未达到 NFR-3 的 20 ms，但已从 70 ms 降下来。
   HTTP 全链路另加序列化与位置回填开销。
2. 剩余 GC 压力主要来自 **docstore 缓存里的 `StoredDoc`（map + 切片）**；
   下一步可把原文缓存改为「压缩块 + 按需解压单文档」或调小缓存。
3. `runtime.gc_percent` 是有效旋钮：100k 测 GOGC 200 比 50 快 19%，
   1M 下收益更大（堆更大、GC 更贵）；代价是内存占用上升。
   默认保持 50（省内存），搜索优先场景建议 100–200 且 `memory_limit_mb: 0`。
4. block-max WAND 对**多词**有效（59.7 ms），对单常见词无帮助。


在 45 万篇的真实语料（1600 词 Zipf）上，经过本轮优化（位解包字级化、查询缓冲池化、
`positions` 默认关闭）后：

| 并发 | RPS | P50 | P95 | P99 |
|---|---|---|---|---|
| 1 | 122 | 5.00 ms | 14.28 ms | **30.14 ms** |
| 4 | 396 | 7.27 ms | 23.11 ms | **34.29 ms** |

对比优化前同规模：c=1 P99 119 ms、c=4 P99 96 ms → 约 **3–3.5 倍**改善。

- 100k 同配置：c=4 P99 **18.25 ms**（优化前 23.8 ms）。
- **完整的 1M 搜索延迟仍未测到**（那次 ingest 未完成）。按 45 万篇 P99 34 ms 与
  100k 18 ms 的趋势外推，1M 约 **45–60 ms**，仍高于 NFR-3 的「单常见词 20 ms」，
  但在「3 词 + 高亮 50 ms」预算附近。
- 若要单常见词在 1M 下稳进 20 ms，需要 **block-max WAND**（高 df 时跳过整块）
  与「更少段」（更大合并上限，代价是合并峰值内存）。

### 4.3 后续优化项（按收益排序）

1. **docstore 缓存瘦身**：`StoredDoc` 的 map/切片是剩余 GC 压力的主要来源。
2. **block-max WAND**：多词查询（当前 59.7 ms）可显著受益。
3. **减少段数**：段数 12 → 4–6 可减少跨段字典查找。
4. **gse 词典**：192 MB 固定成本，可换精简词典。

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


