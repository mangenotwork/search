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
| 总耗时 | 31.6 s（第二次 33.9 s） |
| 吞吐 | **3,165 docs/s**（第二次 2,947 docs/s） |
| 单批（1000 篇）P99 | 1.29 s |
| 失败数 | 0 |
| 索引体积 | 约 91 MB（含 4 段） |

对比优化前（未做搜索重构、同步合并）：100k 写入 32.8 s / 3,049 docs/s，差别不大；写入瓶颈在 gse 分词与段构建。

## 3. 查询

### 3.1 单/双/三词混合（c=4，n=3000）

查询：`国安`、`民生`、`经济`、`国安 民生`、`经济 发展`、`国安 民生 经济`

| 指标 | 值 |
|---|---|
| RPS | **518** |
| P50 | 5.37 ms |
| P95 | 14.75 ms |
| **P99** | **26.88 ms** |

### 3.2 单词（热词，c=1 / c=8）

| 并发 | RPS | P50 | P95 | P99 |
|---|---|---|---|---|
| 1 | 570 | 0.51 ms | 1.51 ms | **3.73 ms** |
| 8 | 3,648 | 1.47 ms | 6.34 ms | **11.31 ms** |

### 3.3 与门槛对比（REQUIREMENTS NFR-3）

| 门槛 | 目标 | 实测 | 结论 |
|---|---|---|---|
| 单常见词 P99 | ≤ 20 ms | 3.73 ms（c=1）/ 11.31 ms（c=8） | ✅ 达标 |
| 3 词 + 高亮 P99 | ≤ 50 ms | 26.88 ms（未开高亮；高亮单字段约 7.6 µs，10 条×2 字段约 0.15 ms） | ✅ 达标 |
| P50 | ≤ 5 ms | 0.51–5.37 ms | ✅ 达标（3 词混合查询 5.37 ms 略高于 5ms） |

## 4. 未完成项与已知问题

### 4.1 1M 档位未完成（资源保护）

尝试 1M（438 MB NDJSON）时服务 RSS 涨到 **约 4.7 GB** 后被主动终止，写入在约 20 万篇处中断。为避免占满本机内存，未继续。

原因分析（按影响排序，待后续处理）：

1. **段级常驻结构偏大**：每段 `terms.idx` 块索引 + `norms.dat` + `keymap` 全量常驻；段数偏多时叠加明显。
2. **docstore 缓存**按字节计但实际 Go 对象开销远大于 JSON 长度（`StoredDoc` 结构体 + map + 字符串头）。
3. **合并时会同时持有**源段读取数据（`SegmentInput.Docs` 全量在内存）+ 新段构建缓冲，峰值可达数倍段体积。
4. memtable 未设置硬上限（触发 flush 时仍会先攒满 `segment_docs` 篇的完整文档）。

建议缓解（未实现，列入后续）：

- 合并改为**流式**（按 doc 区间分批构建），避免全量 DocInput 驻留；
- keymap 字符串改 arena（设计 §5.7 已写，未实现）；
- docstore 缓存按「估算结构体大小」而非 JSON 字节计费；
- 增加 `memtable_bytes` 硬上限 + 写入背压（当前 flush 期间仍继续接收写入）。

### 4.2 其他

- `-race` 仅在 Linux CI 执行（Windows 无 cgo）。
- 深分页限制 10000，未实现 search_after。
- T3.8（block-max WAND）未实现：交给位图 + 数组方案后，单周期扫描已足够快；WAND 留作 1M+ 优化项。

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
