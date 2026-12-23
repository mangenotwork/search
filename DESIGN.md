# 倒排搜索服务 — 设计文档 v1.0（v1.0.6 增补标签聚合）

> 🌐 **中文** | [English](DESIGN.en.md)

- 日期：2026-12-12
- 上游需求：[REQUIREMENTS.md](REQUIREMENTS.md)（决策已冻结）
- 执行计划：[TASKS.md](TASKS.md)

---

## 1. 设计目标与约束

| 约束 | 来源 | 对设计的含义 |
|---|---|---|
| 单机、1M 文档、500MB 原文 | 决策 5 | 段式存储；不需要分布式；内存预算按 GB 级设计 |
| 毫秒级查询 | 决策 5 | 打分只扫倒排；位置/原文仅 top-k 读取；**逐段打分数组（≤20 万/段）** |
| 写入即可见 | 决策 6 | memtable 对查询可见，返回前完成写入 |
| 动态字段 + 字段权重 | 决策 3、4 | 倒排键是 `(term, field)`；字段配置查询时生效 |
| 位置 A + B | 决策 2 | 位置列表独立存储，可随机读取 |
| 服务端高亮 | 决策 9 | 原文必须可存可读；片段生成在服务端 |
| 联想补全 | 决策 11 | 词项前缀树 + 拼音键表常驻内存（可降级/可关拼音）；秒级新鲜度；P99 ≤ 10ms |
| 多值字段 | 决策 12 | 字段值可为数组；valueIdx + position_gap；高亮按值输出 |
| 段局部 docId | 决策 12 | 段内 0..maxDoc-1 + docBase，合并重编号；对外只用 key |
| 旧数据重建 | 决策 7 | 不做迁移；index 版本号 + rebuild |
| Windows/Linux 构建 | NFR-8 | 不用 `unix` 包、不用 mmap、路径用 `filepath` |
| 无外部依赖 | NFR-9 | 单二进制；Go 依赖 ≤ 5 个直接依赖 |

**核心取舍**：放弃「通用搜索引擎」的复杂特性（分布式、SQL 式复杂聚合、近实时索引器、复杂 DSL），换取「单机 1M 文档、部署即用、毫秒级」。v1.0.6 只补了与分类/标签场景直接相关的 keyword 字段聚合（TopN / facet / 分组统计），不做通用聚合引擎。

---

## 2. 总体架构

```
                     ┌──────────────────────── HTTP API (net/http) ────────────────────────┐
                     │  middleware: request-id / recover / access-log / timeout / body-limit │
                     └───────────────┬──────────────────────────────┬───────────────────────┘
                                     │                              │
                          ┌──────────▼──────────┐        ┌──────────▼──────────┐
                          │   Index Manager     │        │  Search/Suggest Svc  │
                          │  (schema/开闭/锁)    │        │ (解析/打分/高亮/联想) │
                          └──────────┬──────────┘        └──────────┬──────────┘
                                     │                              │
        ┌────────────────────────────▼──────────────────────────────▼────────────────────────┐
        │                                  Engine (per index)                                │
        │  ┌───────────────┐   ┌────────────────┐   ┌──────────────┐   ┌──────────────────┐   │
        │  │ Writer (单协程)│   │  Memtable      │   │ Segment 集合 │   │ KeyMap / Bitmap  │   │
        │  │ WAL → apply   │──▶│  64 shard RWM  │   │ 不可变+引用计数│   │ key→ref/live     │   │
        │  └───────────────┘   └────────────────┘   └──────────────┘   └──────────────────┘   │
        │         │                      ▲                  ▲                                │
        │  ┌──────▼──────┐        ┌──────┴──────┐    ┌──────┴───────┐                        │
        │  │ WAL / 恢复   │        │ Flusher     │    │  Merger      │                        │
        │  └─────────────┘        └─────────────┘    └──────────────┘                        │
        └────────────────────────────────────────────────────────────────────────────────────┘
                                     │
                          ┌──────────▼──────────┐
                          │  磁盘: data/indices  │
                          └─────────────────────┘
```

### 2.1 包结构（计划）

```
cmd/searchd/              main：读配置、起索引、起 HTTP、优雅退出
internal/config/          配置解析 + 校验 + 默认值
internal/engine/          Engine、IndexManager、Writer、Flusher、Merger、recovery
internal/analysis/        Analyzer 接口、zh(gse)/en/keyword、位置换算
internal/segment/         段写入器/读取器、term 字典、postings、docstore、docmeta
internal/postings/        倒排迭代器、BM25、打分
internal/query/           查询解析（term/+/-/"phrase"/field:）与执行计划
internal/docstore/        原文块存储、key 索引
internal/searchsvc/       搜索编排：召回→排序→分页→高亮
internal/suggest/         前缀树构建/查询、异步重建、降级路径
internal/httpsvc/         路由、DTO、校验、错误模型、middleware
internal/stats/           计数、慢查询
pkg/version/              版本号（ldflags 注入）
```

依赖方向单向：`httpsvc → searchsvc → engine → segment/postings`，`suggest → segment + memtable`，`analysis` 被 engine、searchsvc、suggest 共用（保证「联想得到的词一定搜得到」）。

### 2.2 请求流

**写**：HTTP → 校验 → 分析（worker 池并行）→ writer channel（按批）→ WAL append → memtable apply → 更新 keymap/bitmap → 返回 200。

**搜**：HTTP → 解析 query → 取段快照（不可变）→ 逐 term 扫倒排累加 rel 分 → 取候选 → 业务分融合 → 排序分页 → 拉原文/位置 → 高亮 → 返回。

---

## 3. 容量预算（1M 文档 / 500MB 原文）

### 3.1 假设

| 项 | 值 |
|---|---|
| 文档数 | 1,000,000 |
| 原文总量 | 500 MB（gzip 前） |
| 平均每篇 | 500 B ≈ 166 汉字 |
| 字段 | title 40 B、author 12 B、content 448 B |
| 每篇 `(term,field)` 条目 | ~60 |
| 每篇位置数 | ~72（tf 平均 1.2） |

### 3.2 索引体积估算

| 组成 | 计算 | 估算 |
|---|---|---|
| postings | 60M 条 × ~5 B（FOR 打包的 docId 增量 ~2 + tf 打包 1 + 块头摊销，fieldLen 已移出） | ~300 MB |
| positions | 72M × ~3 B（token 序号增量 1 + 起始 rune 偏移增量 2） | ~216 MB |
| skip / impacts | 60M/128 ≈ 47 万块 × 12 B | ~6 MB |
| norms | 1M × 3 字段 × 2 B（uint16 精确长度） | ~6 MB |
| term 字典 | ~2M 词 × ~30 B（词串 + 元数据 + skip 指针） | ~60 MB |
| docstore（原文） | 500 MB 文本 gzip ≈ 50–60% | ~250 MB |
| docmeta | 1M × 32 B（含 version） | ~32 MB |
| keys | 1M × ~20 B | ~20 MB |
| 合计 | | **~872 MB ≈ 1.75× 原文** |

> 与 Lucene 对齐后的收益：postings 去掉冗余 fieldLen、改用块打包，空间下降约 40%；新增的值序号/偏移、skip、norms、version 合计约 +100 MB，净值仍比原估算低。
> NFR-2 上限 2×；若 500MB 指「索引总预算」，需关闭部分字段位置存储或改 zstd（见 §16 风险 1）。

### 3.3 内存预算

| 组成 | 估算 |
|---|---|
| memtable（默认 128 MB 预算） | ~150 MB（含 map 开销） |
| keymap（interned key 字符串） | ~60–80 MB |
| live bitmap（段级合计） | ~128 KB |
| docstore 块缓存（默认 64 MB） | 64 MB |
| term 块索引（每段 ~2 MB × ≤20 段） | ≤ 40 MB |
| norms（段级 uint16 数组，常驻） | ~8 MB |
| **term 前缀树（联想）** | **80–120 MB**（1M 词项） |
| **拼音键表（联想）** | **30–60 MB**（~2M 键） |
| 联想合计上限 | 384 MB（可配；超限先降级 trie，再禁用拼音） |
| gse 词典 + 拼音词典 | 150–300 MB（实测后定） |
| 其他（goroutine、池） | ~50 MB |
| **RSS** | **~0.8–1.4 GB，上限 2 GB 达标** |

### 3.4 段规模

- memtable 触发阈值：**100k 文档或 96 MB 编码后数据**（取先到）。
- 1M 文档稳态：L0 最多 8 段，经 tiered merge 后约 5–10 段。
- 每段约 10–20 万文档、~100–200 MB。

---

## 4. 索引模型

### 4.1 标识体系（段局部 docId + docBase）

| 概念 | 类型 | 说明 |
|---|---|---|
| `key` | string | 业务主键、对外唯一标识；文件里只作为数据存储，**绝不进路径** |
| `segmentId` | uint64 | 段唯一 ID，manifest 递增分配；段不可变 |
| `localDocId` | uint32 | **段内** 0..maxDoc-1，写入顺序；**合并时重新编号** |
| `docBase` | uint32 | 该段在全局顺序中的起点 = 前面所有段 maxDoc 之和；合并后重算 |
| `ref` | `{segmentId, localDocId}` | 内部分档定位；keymap 的 value |
| `version` | uint64 | 全局递增写入序号；启动时判定同一 key 的新旧 |
| `fieldId` | uint16 | 字段注册顺序，schema 版本内稳定 |
| `term` | string | 分析产物，按字节序排列 |

- **对外只用 `key`**（B 端点、文档读取都以 key 定位）；`localDocId` 只在段内出现。
- **合并重编号**：源段按 docBase 升序、段内按 localDocId 顺序拼接，新段文档重新编号为 0..K-1，docBase 重算，keymap 批量更新。
- **flush 不重编号**：memtable 本身就是一个临时段（localDocId = 插入序），flush 时沿用该局部序号直接成段。
- **查询逐段**：每段独立打分数组（maxDoc 大小）、独立 liveDocs、独立 top-k，最后跨段归并。
- 收益：打分数组从 1M 降到 ≤20 万/段；删除位图与 norms 都按段管理；与 Lucene 完全同构。
- 代价：合并要重编号并更新 keymap（O(段内文档数)）；外部若要引用「第几篇」需用 key，不能用 docId。

### 4.2 倒排键：为什么必须带 field

需求是「标题权重 3、正文权重 1」，且要返回「命中在哪个字段、哪个位置」。旧实现把 title/author/content 写进同一个 `term` 空间，同一 `(term,docId)` 后写覆盖前写，位置和词频全部错乱。

新模型：

```
(term, fieldId) → posting list: [ (localDocId, tf, posOffset), ... ]
```

- `localDocId` 是段内编号；`tf` 只统计该字段（含多值的所有值）内的出现次数；
- `posOffset` 指向 §5.4 的位置块（值序号 + token 序号 + 起始 rune 偏移）；
- 字段长度**不在 posting 里**，统一放到段级 `norms.dat`（§5.4、§5.10），与 Lucene 一致。

同一 term 出现在 title 与 content 时是两条独立 posting list，互不覆盖。

### 4.3 文档模型（存储侧）

```
DocRecord {
  Key       string
  URL       string
  OrderInt  float64
  Timestamp int64
  Fields    map[string][]string // 多值字段：单值也存成长度 1；按 stored 决定是否写入 docstore
}
```

- 写入 API 接受 `"title":"..."` 或 `"tags":["a","b"]`，服务端统一归一为 `[]string`。
- 空数组 = 该字段无值（不索引、不存储）。
- `stored=true` 时按原类型回显：单值回字符串，多值回数组。

### 4.4 段内统计（BM25 需要）

| 统计 | 粒度 | 存放 |
|---|---|---|
| tf | (term, field, doc) | posting 打包块（多值字段按所有值合计） |
| 字段长度（term 数） | (doc, field) | 段级 `norms.dat`，uint16 精确值（多值合计），常驻内存 |
| 段内 df | (term, field) | term 记录 |
| 段内平均字段长度 | (segment, field) | segment meta |
| 段内 N（live） | segment | 段级 liveDocs 计数 |
| 全库 N（live） | index | Σ 段 live 计数 |
| 全库 df | 查询时 Σ 段内 df | 不落盘（近似，见 §8.4） |
| 版本号 | (doc) | docmeta uint64（启动判定 key 新旧） |
| 多值个数 | (doc, field) | docmeta flags + docstore |
| 块级 max tf（impact） | (term, field, block) | `skip.dat` |
| term 级 max tf | (term, field) | term 记录（WAND 上界） |
| 业务值 | (doc) | docmeta 固定数组（等价于数值 doc values） |

> **对齐 Lucene**：长度归一不塞进 posting，而是独立 norms 数组；**多值字段的 tf/len 按所有值合计**，值之间插入 `position_gap`（默认 100）个序号空洞，避免短语跨值误匹配。Lucene 用 1 字节量化以省空间；本设计保留 **uint16 精确长度**（1M×3 字段 ≈ 6 MB，常驻），既把 posting 每条省下 ~1.5 B，又避免量化带来的 BM25 精度损失——这是相对 Lucene 的一处**优化而非妥协**。

---

## 5. 磁盘格式（format v1）

### 5.1 目录

```
data/
  LOCK                          # 进程互斥
  indices/
    news/
      manifest.<gen>.json       # 只写的提交清单（等价 segments_N）
      CURRENT                   # 当前代际号（原子替换）
      wal/
        000001.log
        checkpoint              # 已落段的 LSN
      segments/
        seg_000042/
          meta.json             # 段 id、docBase、maxDoc、live 数、字段平均长度
          live.dat              # 段内 liveDocs 位图（checkpoint 时原子重写）
          terms.idx             # term 块索引（全量载入内存）
          terms.dat             # 前编码 term 记录（块压缩）
          post.dat              # 倒排块（FOR 打包 + 块头 impacts）
          pos.dat               # 位置（值序号 + token 序号 + 起始 rune 偏移）
          skip.dat              # 块索引（skip + impacts）
          norms.dat             # 字段长度 uint16（每字段一段）
          docmeta.dat           # 固定 32B/doc
          docstore.idx          # 原文块索引
          docstore.dat          # 原文块（gzip/zstd）
          keys.dat              # 顺序 key + version（启动建 keymap）
          footer                # 魔数 + 各文件长度 + crc
        seg_000043/
      .trash/                   # 待删段/索引
  tmp/                          # 构建临时目录（跨盘 rename 保护）
```

### 5.2 manifest.json

```json
{
  "format": 1,
  "name": "news",
  "schema": {
    "dynamic": true,
    "default_fields": ["title","author","content"],
    "fields": [
      {"id":1,"name":"title","indexed":true,"stored":true,"weight":3.0,"analyzer":"zh",
       "positions":true,"multi_value":true,"position_gap":100},
      {"id":2,"name":"author","indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword",
       "positions":false,"multi_value":true},
      {"id":3,"name":"content","indexed":true,"stored":true,"weight":1.0,"analyzer":"zh",
       "positions":true,"multi_value":false}
    ]
  },
  "settings": {
    "k1": 1.2, "b": 0.75,
    "order_weight": 0.0, "time_weight": 0.0, "time_half_life_days": 30,
    "order_max": 1.0,
    "memtable_bytes": 100663296, "segment_docs": 100000,
    "search_concurrency": 16, "candidate_pool": 2000
  },
  "next_seg_id": 43,
  "next_version": 1000001,
  "live_docs": 990000,
  "max_order": 1.0,
  "segments": [
    {"id":42,"dir":"seg_000042","base":0,"max_doc":100000,"docs":100000,
     "live_docs":99000,"live":"live.dat","bytes":{...},"created_at":1765400000,"crc":"..."}
  ],
  "updated_at": 1765400000,
  "checksum": "sha256(canonical json without this field)"
}
```

- `base` = 前面所有段 maxDoc 之和；合并后重算，**仅用于全局顺序/调试**，不参与定位。
- `next_version` 全局递增；每次 upsert 分配一个，写入 docmeta 与 WAL。
- 写 manifest：`manifest.<gen>.json.tmp` → fsync → rename 成 `manifest.<gen>.json`（新文件只写一次）→ 原子替换 `CURRENT` → fsync(dir)。任何时刻磁盘上要么是旧代际要么是新代际。

### 5.3 term 字典

- 块大小 32 个 term。
- `terms.idx`：每块一条：`firstTerm`、`fileOffset`、`blockLen`；段打开时全量载入（2M 词 → 6.25 万块，约 2 MB）。
- `terms.dat` 块内：首词全量；后续词**前编码**（sharedPrefixLen + suffixLen + suffix），然后是该词的元数据：

```
term block:
  [uvarint n]
  [uvarint firstTermLen][firstTerm bytes]
  meta(first)
  repeat (n-1):
    [uvarint sharedPrefix][uvarint suffixLen][suffix bytes]
    meta

meta:
  [uvarint totalDF]
  [uvarint nFields]
  for each field:
    [uvarint fieldId]
    [uvarint fieldDF]
    [uvarint postOff]     // post.dat 绝对偏移（块区起点）
    [uvarint postLen]     // 字节数
    [uvarint skipOff]     // skip.dat 偏移（块索引）
    [uvarint skipLen]     // 字节数
    [uvarint maxTF]       // 字段内最大 tf（WAND 上界）
```

查找：块索引二分 → 块内顺序解前编码（≤32 条）→ 比较。前缀查询：二分定位第一个 ≥ 前缀的块，然后顺序扫——这也是联想补全在内存超限时的降级路径（见 §8.7）。

> 注意：磁盘词典只用于「召回」，联想补全的**在线快速路径**是 §8.7 的内存前缀树；两者词项集合与 df 口径一致。

### 5.4 postings 与 positions（块打包 + skip + impacts）

`post.dat` 中每个 `(term,field)` 是一段连续的**块序列**，块大小 128 条，条目按 localDocId 升序：

```
block header (24 B):
  [u32 lastDocId]     // 块内最大 localDocId（绝对），skip/seek 用
  [u32 firstDoc]      // 块内首条 localDocId（绝对）
  [u64 posOff]        // 本块位置区在 pos.dat 的绝对偏移
  [u16 maxTF]         // impact：块内最大 tf（WAND 上界）
  [u16 count]         // 条目数 1..128
  [u8 docBits]        // doc 增量打包位宽 1..32
  [u8 tfBits]         // tf 打包位宽 1..16
  [u16 reserved]

block payload:
  [packed doc deltas] // FOR：位宽 b ∈ 1..32，块内自描述
  [packed tf]         // 位宽 bt ∈ 1..16

logical entry: (localDocId, tf)      // tf 同时决定 posCount
```

- **FOR（frame-of-reference）打包**：块内按最大位宽统一打包 doc 增量，tf 单独打包。相比逐条 varint，块内 doc 增量通常 1–2 字节，省 30–40%。
- `skip.dat` 每块一条 12 B：

```
skip entry:
  [u32 lastDocId][u32 postOff][u16 maxTF][u16 count]
```

  term 记录的 `skipOff/skipLen` 指向该 (term,field) 的 skip 区。**单级块 skip 足够** 1M 规模（30 万条 = 2344 块，线性扫 skip 仅 28 KB）；多头跳表留给 10M+（§19）。
- 随机定位 localDocId：skip 二分 → 块头 → 解包 ≤128 条。B 端点（§9.3）走这条路径。
- **impacts**：块头 `maxTF` + term 记录 `maxTF` 共同供 WAND 算上界。BM25 的 k1/b 仍是查询期参数，上界取 `tfScore(maxTF, len=1)`（tf 越大、文档越短分数越高，故为安全上界）。

`pos.dat`：每个 (term,field) 独立区域，按 localDocId 顺序、每 doc 依次写：

```
position entry (per occurrence):
  [uvarint valueDelta]    // 值序号增量；0=同值内后续，1=下一个值；doc 首条为绝对值
  [uvarint ordinalDelta]  // 全局 token 序号增量（跨值含 position_gap）；doc 首条为绝对值
  [uvarint startRuneDelta]// 值内起始 rune 偏移增量；同值内相对，换值时本项为绝对值
```

- 位置 = **值序号 + token 序号**（Lucene 语义，保留过滤词与多值间隙造成的空洞）+ **起始 rune 偏移**（高亮用；Lucene 通常不存，靠重分析）。
- 多值字段：每个值独立编号 token（值内从 0 起），跨值时 `ordinal += position_gap`（默认 100），避免短语跨值误匹配。
- `end = start + runeLen(term)`：analyzer 不做词干/同义变形，长度可靠；若未来引入变形，改为显式存 end。
- 短语查询用 ordinal 差值 == 1 判定（P2）；高亮直接用 start/end，**无需重分析原文**。
- 序号按 **tokenizer 输出的原始 token 序**编号：词性过滤只丢弃 token、不重排。例："福彩 的 双色球" 中「福彩」与「双色球」序号差 2，不会被误判相邻。
- `posCount == tf`，故位置区无需额外计数。

### 5.5 docmeta.dat

固定 32 字节/文档，偏移 = `localDocId × 32`：

```
[8] orderInt (float64)
[8] timestamp (int64)
[8] version (uint64)      // 全局写入序号，启动判定 key 新旧
[4] flags (bit0=hasFields, bit1=hasMultiValue, bit2=deletedAtBuild ...)
[4] reserved
```

查询时业务分直接算，无需读 docstore。

### 5.6 docstore

- 块 = 64 篇文档，块内 JSON 数组 → gzip（默认）/ zstd（可配）压缩。
- 文档 JSON 原样保留字段类型（string / string[]），读取时按 stored 配置还原；多值字段返回数组。
- `docstore.idx`：`{startLocalDocId u32, offset u64, len u32, count u16}`，二分定位。
- 读取：块缓存 LRU（默认 64 MB）。只取 top-k 命中的块。

### 5.7 keys.dat、keymap 与段级 liveDocs

- `keys.dat`：按 localDocId 顺序 `[uvarint len][key bytes][uvarint version]`，段打开时顺序读一遍。
- 启动建 keymap：遍历**所有**段的 `keys.dat`，`key → {ref(segId, localDocId), version}`，**同一 key 取 version 最大者**；version 全局递增，合并不会改变它。
  - 不能按「段的创建时间 / manifest 顺序」判断新旧：合并段创建时间晚，但里面可能是老 version。必须比 version。
- **liveDocs 按段**：每段一张位图 `live.dat`，删除/覆盖时清零对应 local 位；查询只看本段位图。
  - 段内文档是否 live 与 keymap 一致：`live[seg][local] == 1` 且 `keymap[key].ref == 本 doc ref`。
  - 启动时先读 `live.dat` 置位，再把位为 1 的文档写入 keymap（同 key 取 version 最大）。
- **显式删除不可推导**，因此必须持久化：删除/覆盖会清 live 位，`live.dat` 在 checkpoint / 合并时原子重写（tmp+rename）；两次快照之间的变更由 WAL 重放补齐。
- 内存表现：key 字符串放进 arena（大块 `[]byte` 切分），map 只存 `string` 头 + `{uint64 segId, uint32 local, uint64 version}`，约 40–60 B/条。

### 5.8 WAL

- 文件 `wal/000001.log`，记录：

```
[u32 length][u32 crc32c][u8 op][payload]
op: 1=upsert, 2=delete, 3=schema, 4=checkpoint
payload: {key, version, doc?} 的 JSON（delete 只有 key）
```

- 每批写一次，`sync` 策略：`always`（每批 fsync）/ `interval`（默认 200ms）/ `never`。
- 落段后写 checkpoint（记录段 id），旧 WAL 轮转删除。
- WAL 上限（默认 512 MB）触发同步 flush。

### 5.9 校验、提交与原子性

- 段 `footer`：魔数、各文件长度、段级 crc32c；打开段时校验 footer，不全量校验数据（可选 `--verify`）。
- manifest **代际化**（对齐 Lucene 的 `segments_N`）：每次提交写 `manifest.<gen>.json`（新文件、只写一次）→ fsync → 原子替换 `CURRENT`（内容为 gen）→ fsync(dir)。旧代际延迟清理。
- manifest 记录每个段文件的 `(name, len, crc32c)`；打开时逐文件校验长度 + crc，不通过则拒绝使用该段（走恢复流程）。
- 段构建全在 `tmp/` 下，写完全部文件 + fsync 后整体 `rename` 到 `segments/seg_xxx`，再提交 manifest。中途崩溃只会留下 tmp 垃圾（启动时清理）。
- 段文件写入后**不再修改**（write-once）；删除只发生在合并/索引删除后，由 refcount 归零触发。

### 5.10 norms.dat

- 每段每字段一段连续 `uint16`：布局为 `[fieldId][localDocId × 2]`，`localDocId` 就是段内编号。
- 段打开时整段载入内存（1M 文档 × 3 字段 ≈ 6 MB）；BM25 分母直接数组索引，无随机 IO。
- 多值字段的 norm = 所有值的 token 总数（加上值间 gap 不计入长度，只影响序号）；tf 合计。
- 与 Lucene 的差异：Lucene 用 1 字节量化（SmallFloat）省空间；本设计用 **uint16 精确保留长度**，BM25 无量化误差（优化）。
- 删除文档的 norms 保留原值（live 文档打分不受影响）；合并时按 live 文档重写。

---

## 6. 写入路径

### 6.1 流程

```
HTTP 校验 → 分析池（N=CPU）→ [batch] → Index.Writer goroutine
  1. 取 key：不存在 → 分配新 version；存在且内容变化 → version++，清旧 ref 的 live 位
  2. WAL append（key + version + DocRecord，+可选 fsync）
  3. 应用 memtable：localDocId = 本 memtable 内插入序；
     term→field→(localDocId, tf, positions{valueIdx, ordinal, startRune}) 追加
  4. keymap[key] = ref{memSegId, localDocId}；旧 ref 已失效
  5. 统计自增
  6. 返回 200（此刻搜索已可见，memtable 视为一个临时段参与查询）
```

### 6.2 upsert 语义

| 情况 | 行为 |
|---|---|
| key 不存在 | 新 version，新 memtable 文档，created |
| key 存在、内容 MD5 相同 | 不写索引，返回 unchanged（P1） |
| key 存在、内容变化 | 新 version，旧 ref 的 live 位清零，keymap 指向新 ref，updated |
| 全量替换 | 文档所有字段（含多值）按新值重建；旧字段/旧词不再可见 |

- 「旧 ref 立即无效」是 read-your-writes 与「改标题后旧词搜不到」同时成立的关键：查询时先查段 live 位图，不依赖段合并。
- **合并重编号不影响外部**：对外只用 key；合并后 keymap 里的 ref 更新，B 端点仍按 key 命中。
- **version 全局递增**：启动时同 key 取最大 version，避免合并后无法判定新旧。

### 6.3 memtable 结构

```
shard[0..63]
  map[string]*termEntry      // term
    fields map[uint16]*fieldPostings
      []memPosting{localDocId, tf, positions []memPos{valueIdx, ordinal, startRune}}
  map string 只保存 term；fieldId 由 schema 给出
```

- 写：加 shard 写锁 → 追加切片。
- 读（查）：加 shard 读锁 → 只读遍历。
- 每个 shard 独立锁，热点分散；单批写入按 term 哈希分布自动打散。
- 内存上限按「编码后估算字节」计数（近似 docLen + 条目数 × 12 + 位置数 × 12），不是 Go 实际堆占用；阈值默认 96 MB。

### 6.4 分析流水线

- HTTP 收到批 → 每篇文档分配到分析 worker（`runtime.NumCPU()`），产出 `parsedDoc`：字段 → `[]Term{text, ordinal, runeStart, runeLen}`。
- `ordinal` 按 tokenizer 原始 token 序递增（含被词性过滤丢弃的 token），保证位置空洞语义。
- **多值字段**：每个值独立分析，产出各自的 token；值间 `ordinal += position_gap`（默认 100）；`startRune` 记录值内偏移，并带 `valueIdx`。
- **顺序保证**：同一 key 的多篇文档（同批内重复）按批内最后一次生效；writer 是单协程，天然串行。
- 分析失败（超长、非法 UTF-8）逐条失败，不影响同批其他文档。

### 6.5 flush

触发：`memtableDocs ≥ segment_docs` 或 `memtableBytes ≥ memtable_bytes` 或 `WAL ≥ 上限` 或 优雅退出。

1. 原子交换 memtable（新空表），旧表交给 flusher。
2. 同步写段（顺序 IO）：docstore（多值数组）→ docmeta（含 version）→ keys（key+version）→ norms → terms → postings → skip → positions → live.dat → footer。**localDocId 沿用 memtable 插入序**。
3. fsync 段文件 → rename 到 `segments/`。
4. 更新 manifest（追加段、按段顺序重算 `base`）→ 写 checkpoint（含各段 live.dat 快照）→ 轮转 WAL。
5. 段加入查询视图（原子替换段列表）。
6. 触发 merge 检查。

flush 期间写入继续进新 memtable，不阻塞（只多占内存；有 backpressure：旧表未完成时新表达阈值则写入方等待）。

### 6.6 可见性与持久性对照

| sync 策略 | 200 后可见 | kill -9 后已确认写入 | 吞吐 |
|---|---|---|---|
| `always` | 是 | 不丢 | 低（每批一次 fsync，批量下可接受） |
| `interval`（默认） | 是 | 可能丢最后 ≤200ms | 高 |
| `never` | 是 | 可能丢截至上次 flush | 最高 |

默认 `interval`，文档写明；要求强持久化时配 `always`。

---

## 7. 合并、删除、恢复、重建

### 7.1 分层合并

- 段按「代数」分 L0..Ln；每层段数上限 `merge_factor`（默认 8）。
- 每层达到上限后，后台合并该层全部（或最旧 N 个）为一个新段。
- 合并内容：docstore、docmeta、keys、norms、term 字典、postings（重新块打包）、skip、positions 全部重写；**按源段 liveDocs 过滤删除文档**、重算 df、maxTF 与平均字段长度。
- **重编号**：源段按 docBase 升序、段内按 localDocId 拼接，新段文档重新编号 0..K-1；新段 `live.dat` 全 1；`docBase` 重算（合并段追加到 manifest 末尾后按顺序累加）。
- **keymap 批量更新**：新段每篇文档把 `keymap[key]` 指向 `{新 segId, 新 local]`；源段中已删除文档的 keymap 项同时移除（避免留下指向不存在文档的引用）。
- 写放大：`O(log_8(段数))`，1M 文档稳态 ~2 次重写，可接受。
- 并发安全：段不可变；查询持有段引用（refcount）；合并完成后原子替换 manifest + 段列表，旧段 refcount 归零后删除。
- 合并期间不阻塞写入；有全局「合并并发 = 1」限制，避免 IO 打满。

### 7.2 删除

- `DELETE /docs/{key}`：keymap 找到 `ref` → 该段 `live[local]` 清零 → WAL 记录 → 返回；若 key 不存在，`deleted:false`。
- 持久化：每段 `live.dat` 在 checkpoint / 合并时原子快照落盘；checkpoint 之后的变更由 WAL 重放恢复（§5.7、§7.3）。
- 查询侧：posting 扫到 `localDocId` 先查本段 live 位图（`atomic.Load` + 位运算），跳过。
- 空间回收：靠合并物理删除（删除文档不进入新段）；`stats` 暴露 `deleted_docs` 与 `space_reclaim_ratio`。

### 7.3 恢复

启动顺序：

1. 读 `CURRENT` → 对应 `manifest.<gen>.json`；校验 checksum 与段文件 CRC；缺失/损坏 → 尝试上一代际，仍失败则拒绝启动并提示（不自动删数据）。
2. 清理 `tmp/` 残留。
3. 逐段打开：校验 footer、载入 `terms.idx` 块索引、载入 `norms.dat`、载入 `live.dat`；再读 `keys.dat`，**只把 live 位为 1 的文档**写入 keymap（同 key 取 version 最大，§5.7）。
4. 读 `wal/checkpoint`，重放其后的 WAL 记录到 memtable（补齐删除/覆盖、更新 keymap、重建统计）。
5. 若 WAL 超过上限 → 同步 flush 一次再对外服务（避免下次启动重放过久）。
6. 启动 HTTP。

目标：1M 文档冷启动 ≤ 10s（段数 ≤ 20；keys 顺序读 1M × ~20B ≈ 20MB）。

### 7.4 重建（reindex）

- 前提：`stored=true` 的字段原文齐全（默认 content 必须 stored）。
- 实现：`POST /v1/indices/{name}/rebuild`
  1. 建新目录 `indices/.rebuild-<ts>/`（双倍磁盘）。
  2. 遍历当前 live 文档（docstore）→ 重新分析 → 写段。
  3. 完成后停写 → manifest 原子替换（指向新段集）→ 旧段进 `.trash`。
  4. 期间查询继续用旧索引；停写窗口仅 manifest 切换的毫秒级。
- 磁盘不足时：提供离线 CLI `searchd rebuild --index news`（停写、单份空间，原地重建），并在文档中写明。
- rebuild 同时是**正确性基准**：与「日常增删改后的结果」比对（NFR-10、决策 10）。

### 7.5 索引删除与备份

- 删除索引：停该索引写入 → 目录 rename 到 `.trash` → 异步删。期间 HTTP 返回 404。
- 备份：`searchd snapshot --index news --out ./news.snap`（停写拷贝 + manifest），文档化恢复步骤（P1）。

---

## 8. 查询与打分

### 8.1 查询解析

支持语法（v1）：

| 语法 | 语义 |
|---|---|
| `词1 词2` | OR，按分数合并（默认） |
| `+词` | 必须出现（AND） |
| `-词` | 排除 |
| `"词1 词2"` | 短语：同字段内位置相邻（P2；v1 只解析语法） |
| `field:词` | 字段限定 |
| 空/仅停用词 | 返回空结果 + `msg` 提示 |

- 查询串经与索引**同一个 analyzer** 切词（`analyzer` 按字段取；未限定字段时按 `default_fields` 各自的 analyzer 生成 term，去重）。
- 输入长度上限（默认 1024 字节）；term 数上限（默认 32）。
- `fields` 参数：限定参与召回/打分的字段集合。

### 8.2 执行计划（逐段倒排 + impacts + block-max WAND）

```
阶段 0：词项准备
  for each query term t, field f:
    合并各段 term 记录 → df(t,f)，Σdf → idf(t)
    ub(t,f) = idf(t) * w_f * tfScore(maxTF(t,f), len=1)   // 安全上界
    ub(t)   = Σ_f ub(t,f)

阶段 A：精确 total（只解码 doc 增量，不读 tf/位置）
  对每个段、每个 (t,f) 扫块，统计**段内 live 命中并集**
  total = Σ 各段计数（含 memtable 临时段）

阶段 B：逐段打分（与 Lucene 的 per-segment scorer 同构）
  for each segment（含 memtable 临时段）:
     rel 数组大小 = 段 maxDoc（池化复用）
     v1 实现：DAAT 单遍累加（全局位图同时记录命中）
       block-max WAND 见下方「实现状态」
     累加：rel[local] += idf(t) * w_f * tfScore(tf, norms[f][local], avgLen_f)
     live[seg][local]==0 跳过；每 256 条检查 ctx.Done()
     段内 top candidate_pool 并入全局堆

阶段 C：跨段合并候选 → 业务分 → 稳定排序 → 分页（§8.5）
```

- `rel` 数组按**段**池化：单段 ≤20 万 × 4 B ≈ 0.8 MB，远小于原先全局 4 MB；并发上限控制总量。
- **total 精确**：位图并集天然精确，不受任何剪枝影响（满足 FR-4.6）。
- **实现状态（v1）**：block-max WAND **未实现**（T3.8 延期）。原因：
  v1 的执行路径是「全局位图 + 分数数组 + 受限 top-K 堆」——精确 total 要求扫全部 posting，
  而位图正是由这次扫描填充的，因此 WAND 能省的只有每次 posting 的 BM25 计算，
  收益远小于其正确性风险（阈值 θ 与业务权重叠加的上界处理）。
  实测 1M 文档单常见词 P99 为 18.6 ms，已满足 NFR-3；WAND 的收益区间在 10M+ 或超长倒排，
  留作 v1.1（与多级跳表一起做）。
- **norms 读取**：段级常驻数组，`O(1)`，无随机 IO。
- **跨段无需去重**：upsert 时旧 ref 的 live 位已清零，同一 key 在任意时刻最多一个 live 文档。
- 多词累加即「分数合并」，不是旧实现的「首词优先拼接」。
- AND：段内先交集，再跨段合并；排除：`-词` 命中的 local 从段内结果剔除。

### 8.3 打分公式（字段加权 BM25 + 业务分）

**相关性**（对文档 d、查询 q）：

```
rel(d,q) = Σ_{t∈q} idf(t) · Σ_{f∈F} w_f · ───────────────────────────────
                                              tf_{t,d,f} · (k1 + 1)
                                            ─────────────────────────────────────────
                                            tf_{t,d,f} + k1 · (1 − b + b·len_{d,f}/avgLen_f)

idf(t) = ln( 1 + (N − df_t + 0.5) / (df_t + 0.5) )
```

- `N`：live 文档数（bitmap 精确计数）。
- `df_t`：包含 t 的 **live** 文档数（实现为 Σ 段 df，再按删除比例修正；见 8.4）。
- `len_{d,f}`：文档 d 在字段 f 的 term 数（多值合计；段级 `norms.dat`，uint16 精确值，O(1) 读取）。
- `avgLen_f`：全库该字段平均 term 数（Σ 段统计加权）。
- `k1=1.2, b=0.75` 默认，索引级配置，**查询时可覆盖**（影响分数但不影响召回）。
- `w_f`：字段权重，查询时从 schema 读 → **调权重不需要重建**。

**业务分**：

```
biz(d) = order_weight · clamp(order_int / order_max, 0, 1)
       + time_weight  · 0.5^(age_days / half_life_days)     // age_days ≥ 0
```

**融合**：

```
final(d) = w_rel · rel(d,q) + biz(d)
```

默认 `w_rel=1`、`order_weight=0`、`time_weight=0` → 默认就是纯相关性排序；开启后即决策 3 的「C 加权」。

查询参数覆盖优先级：query 参数 > index settings > 内置默认。
`sort=rel` 时忽略业务分；`sort=time/order/freq` 时走纯业务排序（兼容旧习惯，不走 BM25）。

### 8.4 df 与删除的影响（明确近似）

- 段内 df 包含构建时存在的文档；删除后 df 偏大 → idf 偏小（普遍轻微低估）。
- 合并重写时重算 df，误差随之收敛；`stats` 暴露 `df_accuracy=approx`。
- `total` **不受影响**：它由实际扫到的 live 命中数统计，精确。

### 8.5 两阶段排序与分页

```
candidate_pool = max(2000, (page·size)·4)
1) 每个段各自取 rel top candidate_pool，并入全局候选堆
2) 对全局候选算 biz → final
3) 稳定排序（score↓, order_int↓, timestamp↓, version↓, segId↑, local↑）
4) 切 page/size
```

- 为什么两阶段：biz 需要 docmeta 读取，只对候选做；`order_weight=0` 时第二阶段是恒等变换，可与纯相关性 bit-level 一致（验收 FR-6.2）。
- **跨段排序键**：不同段没有可比的 docId，用 `version`（全局递增）保证稳定；`segId/local` 只作最终兜底。
- `candidate_pool` 可配；业务分权重很大时建议调大（文档给出建议值）。
- 深分页保护：`from+size ≤ 10000`，超出返回 400，提示用缩小范围或 P2 的 search_after。

### 8.6 Lucene 对齐项的状态

| 项 | v1 | 说明 |
|---|---|---|
| 块打包 postings（FOR） | ✅ 已实现 | §5.4；比逐条 varint 省 30–40% |
| block skip + impacts | ✅ 已实现 | 块头 `maxTF` + `skip.dat` 块索引 |
| block-max WAND | ⏳ 未实现（T3.8） | v1 用「全局位图 + 分数数组 + top-K 堆」替代；实测已达标（1M 单常见词 P99 18.6ms），WAND 的收益主要在 10M+ 或超长倒排 |
| 精确 total | ✅ 已实现 | 位图并集统计，天然精确 |
| 提前终止 | ✅ 已实现 | 候选池满后阈值剪枝 + 查询超时/取消检查 |
| 多级跳表（multi-level skip） | ⏳ v1.1 | 10M+ 或超长倒排再上；1M 单级块 skip 足够 |
| PFOR / 更优压缩 | ⏳ v1.1 | 当前 FOR 已满足体积与解码速度 |
| term vectors（带 offset 的按文档词表） | ⏳ v1.1 | 加速 B（§9.3）与免重分析高亮；默认关闭（体积换速度） |
| 查询结果缓存 | ⏳ P2 | query hash + 权重 + 分页，需失效策略 |

### 8.7 前缀树 / 拼音与联想补全（suggest）

**目标**：筛选输入框键入词首、或拼音/首字母，≤10ms 给出候选词项、热度与命中字段，点选后再发起搜索。

与搜索的关键区别：联想**不经过查询分析链**，直接对词典 term 做原始前缀匹配（大小写折叠、rune 级），拼音则走**预生成的拼音键索引**。否则用户输入「福」可能被分词/停用词规则吃掉，联想就失效了。

**语义**

| 规则 | 说明 |
|---|---|
| 前缀单位 | rune；英文统一小写后比较；不做分词、不去停用词 |
| 输入路由 | 含 CJK → 词项前缀；纯 ASCII → 拼音索引（全拼/首字母）；`type=term\|pinyin` 可强制 |
| 拼音匹配 | 全拼 `fucai`、首字母 `fc` 都命中；自动去掉 `'` 与空格；多音字默认主读音 |
| 排序 | `df` 降序；同 df 按 term 字节序升序（稳定） |
| size | 默认 10，上限 50；超限 400 |
| 空 q | 返回全库 top-N（热门词）；`empty=false` 可关闭 |
| fields | 只保留 `fieldMask` 与请求字段有交集的候选；在收集阶段过滤（精确），K 仍按 df 取 |
| 默认字段 | `default_fields` 中**排除 `analyzer=keyword` 的字段**（避免整段作者名污染联想）；显式 `fields` 可覆盖 |
| 字段信息 | 每项返回 `fields`（字段名数组）与 `matched_by`（term/full_pinyin/initials） |
| 字段上限 | 有索引的字段 ≤ 64（`fieldMask` 64 位；超出的字段需拆索引） |
| 热度的定义 | 用 `df`（包含该词的文档数）近似，不含点击日志 |
| 新鲜度 | 前缀树/拼音索引是「段 + memtable」的异步快照，默认 5s 重建；`suggest/reload` 可立即重建（NFR-15） |
| 降级 | 估算内存超限时改用磁盘有序词典前缀扫描（§5.3），响应标 `mode=fallback`；拼音索引可单独禁用 |

**数据结构：压缩 radix trie（只读快照）**

```
node {
  label     []byte   // 压缩路径（边），非单字符
  children  []*node  // 按 label 字节序，构建后不可变
  terminal  bool     // 该节点是一个完整 term
  df        uint32   // terminal 时的文档数
  fieldMask uint64   // 出现过该词的字段 bitset（≤64 个索引字段）
  maxDF     uint32   // 子树内最大 df（剪枝关键）
}
```

- 1M 词项、平均词长 ~3 rune：节点约 1.1M，单节点 ~48–64 B（含 label）→ **80–120 MB**。
- 拼音索引另占 **30–60 MB**（见下）。
- 合计上限 `suggest.memory_bytes` 默认 **384 MB**（NFR-14）。
- 重建产出**新的不可变快照**，`atomic.Pointer` 切换；旧快照由 GC 回收，查询无锁。
- 估算超限：先不建树（`mode=fallback`），若仍超则禁用拼音并告警。

**构建（一次重建周期内完成）**

1. 各段 term 词典按字节序 k-way merge，聚合 df 与 fieldMask；memtable 的 term 收集后排序并入，得到统一 `(term, df, mask)` 流。
2. 流式插入压缩 radix trie：与上一条共享前缀 L → 分裂节点 → 形成压缩路径；后序遍历计算 `maxDF`。
3. 同一份流生成拼音键（全拼/首字母）→ 有序键表 + 块摘要（可与第 2 步并行）。
4. 一次性发布快照（trie + 拼音），`atomic.Pointer` 切换，查询无锁。
- 复杂度 O(词项总字符数 + 拼音键总长)：1M 词项约 1.5–3s（含拼音）；构建峰值内存约 2×，完成后释放。
- 启动时同步构建一次（计入冷启动预算 NFR-6）。

**查询：前缀 → 精确 top-K**

```
定位前缀终点节点 p（前缀若在某条边的中间断开，就把该边拆成「已匹配部分 + 剩余子树」临时处理）
在 p 的子树 DFS：
  维护 size=k 的小根堆
  node.maxDF <= heap.min 且堆已满 → 剪枝
  访问节点数 > max_visit_nodes（默认 200k）→ 停止，返回当前最优并标 truncated
  每 1024 节点检查 ctx 取消
```

- 用 `maxDF` 剪枝：未触发 `max_visit` 时结果是**精确 top-K**；触发截断时返回当前最优并标注。
- 空 q：等价于从根做 DFS（热门词）。
- 前缀不存在：O(词长) 返回空。
- 复杂度：典型前缀 O(命中子树节点数 + K log K)，≤ 2ms；单字极端前缀靠 `max_visit` 兜底。

**拼音 / 首字母索引（与 trie 同源、独立存储）**

- 键生成：对每个 term 的每个 CJK rune 取拼音（`github.com/mozillazg/go-pinyin`，纯 Go、无 CGO）；全拼键 = 音节拼接（无声调、小写）；首字母键 = 每音节首字母。非 CJK 字符（字母/数字）原样小写透传。
- 多音字：默认每个字取**主读音**（`polyphonic=false`）；开启后按读音组合生成键，单 term 变体上限 `pinyin_max_variants`（默认 4），以内存换召回。
- 不用第二棵 trie，改**有序键表 + 块摘要**（更省内存、构建更快）：

```
entry:  key(ASCII 前缀可比较) | termRef(uint32) | df(uint32) | fieldMask(uint64) | kind(1B)
block(64 entries): maxDF（块内最大 df，用于剪枝）
```

  - 1M 词项 × 2 种键 ≈ 2M 条 × ~20 B ≈ **40 MB** + 块摘要 ~2 MB。
- 查询：输入去掉 `'`/空格并转小写 → 二分定位键区间 → 按块 `maxDF` 剪枝 + `fieldMask` 过滤收集 top-K → 以 `termRef` 去重（同一 term 可能全拼与首字母都命中，保留 `matched_by` 更精确者）→ df 排序。
- 一致性：拼音键完全由 term 文本生成，**不依赖用户输入历史**；`fields` 与词项路径同源。
- 边界：拼音键长度上限 64 字节（超长 term 只保留首字母键）；非 CJK 词（如 `iPhone`）也会生成 `iphone` 键。
- 降级：拼音构建超预算时，按配置退化：`full+initials` → `initials only` → 关闭；响应带 `pinyin_available=false`，词项联想不受影响。

**生命周期与一致性**

| 事件 | 行为 |
|---|---|
| 启动 | 索引打开时同步构建一次（trie + 拼音键表） |
| 写入新增 term | 置 dirty；调度器按 `refresh_interval` 异步重建 |
| flush / merge | 置 dirty（df 必须收敛） |
| 重建中 | 旧快照继续服务，查询不受影响 |
| 删除索引 | 停止调度、释放快照 |
| 手动 | `POST /suggest/reload` 同步重建（需限流保护） |

- 联想**不承诺写入即可见**（与搜索不同）：默认 ≤5s 延迟。要求即时就配 `refresh_interval: 0`（每次写入同步重建，写入吞吐下降）或写完调 reload。

**降级路径（fallback）**

- 触发：构建估算 > `memory_bytes`，或构建失败。
- 行为：词典块二分定位前缀起始块 → 顺序解前编码 → 用块级 `maxDF` 剪枝收集 top-K。
- 延迟目标仍 ≤10ms；`stats` 暴露 `suggest_mode` 与原因。
- 与 trie 路径共用同一排序/过滤逻辑，结果必须一致（验收 §8.1 第 14 条）。

**与搜索的口径一致**

- 词项来自**同一分析器**（同索引、同字段配置），因此「联想得到的一定搜得到」。
- `df` 与 §8.4 的近似口径一致（删除未合并时略偏大）。
- `fields` 来自 term 的 `fieldMask`，与搜索侧字段配置一致（有索引的字段 ≤64）。
- 查询期可选地用 trie 做「词项存在性」判定（FR-4.13）：不存在的词直接跳过，省掉无谓扫盘；该判定是内部优化，不改变结果。

### 8.8 聚合：标签 TopN / facet / 分组统计（v1.0.6 增补）

**目标**：分类页、标签云、侧边栏热门标签、按分类分组统计。此前这类需求只能由站点自己遍历文档汇总，
v1.0.6 起由 searchd 返回，统计口径固定在服务端。

**统计口径**：

- `count` = **包含该值的存活文档数**（文档频率），不是词频/出现次数；同一文档内重复值只算 1 次；
- 排序 `count` 降序，`count` 相同按值字典序升序（可复现、可翻页）；
- `ratio = count / docs`；分组时组内 `ratio` 的分母是该组文档数；
- `total_terms` / `total_groups` 返回过滤后的候选总数，与 `size` / `group_size` 截断无关。

**两条统计路径**：

| 路径 | 触发 | 实现 | 复杂度 | 响应标记 |
|---|---|---|---|---|
| 倒排快路径 | 字段 `indexed:true`、`analyzer:keyword`，且无 `group_by` | 遍历 term 字典 → 取 `(term, field)` 倒排 → 逐条检查段级 live 位并计数 | O(term 字典规模 + Σdf)，不解压原文 | `source=index` |
| 全库扫描 | 字段仅 stored（如默认的 `auto_tags`），或需要 `group_by` 共现 | 逐篇读 stored 原文，按字段值去重计数；`facets.max_scan_docs` 可截断 | O(N)（需解压 docstore） | `source=scan`；截断时 `partial=true` |

- 倒排快路径**不能用 term 字典里的 `DF` 直接求和**：`DF` 含已删文档，必须用 live 位过滤；
- 分组统计依赖「同一篇文档内不同字段值的共现」，因此总是走扫描路径；分组字段应是低基数字段
  （如 `category`），不要用 `tags` 这类高基数多值字段；
- 多值字段：一篇文档按每个不同值各计 1 次；分组字段若多值，文档会进入多个分组。

**为什么不在段格式里加 facet 汇总**：会引入格式版本与全量重建成本。term 字典已提供候选值与倒排，
按 live 位过滤即可精确计数；未进倒排的字段本就只有原文，扫描是唯一选择。

**缓存与失效**：

- 每个索引维护「写入代数」`aggGen`：任何 upsert / delete / rebuild 都自增；
- 聚合结果按 `(字段集合, group_by)` 缓存，条目命中条件 = 代数相同且未过 `facets.cache_seconds`
  （默认 30 秒）；被 `max_scan_docs` 截断的结果不缓存；
- 缓存只缓存「完整计数」，`size` / `min_count` / `sort` 在响应层再排序截断，不同请求参数可复用。

**字段约束**：

- 聚合字段必须 `analyzer:"keyword"`：`zh` 会把标签/分类切成词，聚合出来的不是业务值；
- 无 `group_by` 时字段需 `stored:true` 或已进倒排；有 `group_by` 时所有参与字段与分组字段都必须 `stored:true`。

**明确不做**（保持轻量定位）：SQL 式任意聚合、JOIN、数值范围 facet、向量/KNN、
带 `q` 过滤的 filtered facet（留待 v1.1 评估）。

---

## 9. 位置与高亮

### 9.1 位置语义

- **对内**：位置 = `(valueIdx, tokenOrdinal, startRune)`。
  - `valueIdx`：多值字段的值序号（单值恒为 0）。
  - `tokenOrdinal`：该值内 tokenizer 输出的原始序号（0 起）；过滤词造成跳号；跨值再加 `position_gap`（默认 100），短语不会跨值误匹配。
  - `startRune`：该 token 在**本值文本**里的起始 rune 偏移（0 起）。
- **对外**：`positions` 返回 **rune 起始偏移**；`offset_unit=byte` 时切为 UTF-8 字节偏移；命中区间 `[start, start+runeLen(term))`。多值字段同时返回 `value_index`。
- 换算：gse 产出字节偏移，段写入时用一次性 byte→rune 映射表换算（O(n)，每个值一次）。
- 为什么三者都存：
  - 只存字符偏移 → 过滤词后「福彩 的 双色球」会被误判相邻（短语错误）；
  - 只存序号 → 高亮/位置接口每次都要重分析原文（Lucene 高亮器的做法，慢）；
  - 只存偏移不存值序号 → 多值字段无法知道命中在哪个值、无法定位高亮文本。
  - 这是相对 Lucene 的**一处有意优化**：用 +2~3 B/occurrence（值序号+偏移）换掉查询期重分析。

### 9.2 A：搜索命中位置

- 打分阶段**不读位置**（位置在独立 `pos.dat`，只为 top-k 拉取）。
- 对命中页，按 `(segmentId, localDocId, term, field)`：skip 二分定位块 → 解包块（≤128 条）→ 读该 doc 的位置块 → 返回 `matches[]`。
- `matches[]` 单值字段：`{term, field, positions:[rune 起点], value_index}`；多值字段：同一 term + 同一值一组 `positions`，`value_index` 区分值。
- 位置升序；同一 term 去重后合并。
- `with_ordinal=true` 时额外返回序号（调试/短语用，P2）。

### 9.3 B：指定文档的词位置

`GET /v1/indices/{name}/docs/{key}/terms?terms=a,b&fields=title,content`

- 实现：key→`ref(segId, localDocId)` → 在该段内：对每个 term × field 用 `skip.dat` 二分块 → 解包 → 读位置。
- 复杂度 O(#fields × (log 块数 + 128 + tf))，**不再随 df 线性增长**；热门词也从 O(df) 降为 O(块)。
- 返回结构含 `value_index`（单值字段为 0）。
- 文档不存在 → 404；文档存在但 term 不存在 → `positions: []`（不是 404）。
- 若该字段 `positions=false`（如 keyword），返回空数组并在 `fields` 中标注无位置。

### 9.4 高亮

```
1. 取 stored 原文：单值 string / 多值 []string
2. 从位置块直接拿 (valueIdx, startRune, endRune=startRune+runeLen(term))，无需重分析
3. 每个值内合并重叠/相邻 span（gap ≤ hl_gap，默认 4 runes）
4. 选片段：每组一个窗口，窗口长 hl_size（默认 120 runes），
   以命中为中心，前后各留 ctx；最多 hl_fragments 个（默认 2）
5. 原文 HTML 转义（& < > " '），再在 span 内插入 <em>…</em>
6. 首尾用 … 表示截断
7. 输出：单值 {field: "html"}；多值 {field: ["html0","html1", ...]}（每个值一段）
```

- 标签可配：`hl_before`/`hl_after`（默认 `<em>`/`</em>`），便于前端自定义样式。
- 转义在前、插标签在后，保证除白名单标签外无注入。
- emoji/组合字符按 rune 计，不会切半。
- 只对 `stored=true` 且 `positions=true` 的命中字段生成；请求里 `hl_fields` 可限定。
- 多值字段的高亮按值输出数组，避免把多个值拼成一段造成语义混淆。
- 若字段未存位置（keyword），高亮退化为对每个值做一次精确子串匹配（大小写折叠），命中处直接标；无命中则跳过该值。

---

## 10. HTTP API

### 10.1 通用约定

- Base：`http://host:18888`；所有业务接口在 `/v1` 下。
- JSON UTF-8；请求 `Content-Type: application/json`；批量端点 `application/x-ndjson`，可 `Content-Encoding: gzip`。
- 统一响应：`{"code":0,"msg":"ok","request_id":"...","data":{...}}`。
- 非 0 code 同时返回对应 HTTP 状态码；`msg` 必含可操作信息。
- 请求体上限 32 MB（批量可配）；单文档 2 MB。
- 超时：读 30s、写 30s、查询 `query_timeout`（默认 5s）。

### 10.2 端点

#### 索引

`PUT /v1/indices/{name}`（创建/更新 schema）

```json
{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh","positions":true},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword","positions":false},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","positions":true},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","positions":false,
                "multi_value":true,"position_gap":100}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0.0,"time_weight":0.0,
               "memtable_bytes":100663296,"segment_docs":100000}
}
```

- 新建 → `data.existed=false`；已存在且配置兼容 → `existed=true`；需要重建的改动 → 409 + `rebuild_required`。

`GET /v1/indices` → `{"indices":[{"name","docs","live_docs","size_bytes"}]}`
`GET /v1/indices/{name}` → schema + settings + stats
`DELETE /v1/indices/{name}` → `{"deleted":true}`

#### 文档

`PUT /v1/indices/{name}/docs/{key}`

```json
{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "福彩开奖结果",
    "author": ["老王"],
    "content": "本期福彩双色球开奖...",
    "tags": ["福彩", "双色球", "开奖"]
  }
}
```

- 字段值接受 **string 或 string[]**；单值/多值统一归一为数组处理。
- 多值字段的值之间插入 `position_gap`（默认 100）个序号空洞。
- → `{"key":"10086","result":"created|updated|unchanged"}`

`POST /v1/indices/{name}/docs/bulk`（NDJSON，每行一篇，行首类型可选）

```
{"key":"1","url":"...","fields":{...}}
{"key":"2","url":"...","fields":{...}}
{"delete":{"key":"3"}}
```

→

```json
{"received":1000,"indexed":990,"updated":5,"deleted":3,"failed":2,
 "errors":[{"line":17,"key":"x","msg":"field too large"}],
 "took_ms":812.4}
```

`DELETE /v1/indices/{name}/docs/{key}` → `{"key":"...","deleted":true|false}`
`GET /v1/indices/{name}/docs/{key}` → 文档 + stored 字段

#### 位置（B）

`GET /v1/indices/{name}/docs/{key}/terms?terms=福彩,双色球&fields=title,content&offset_unit=rune`

```json
{"key":"10086",
 "matches":[{"term":"福彩","field":"title","value_index":0,"positions":[2]},
            {"term":"福彩","field":"tags","value_index":0,"positions":[0]},
            {"term":"福彩","field":"content","value_index":0,"positions":[0,17]}]}
```

- `value_index` 标识命中在哪个值（单值字段为 0）。

#### 搜索

`GET /v1/indices/{name}/search`

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | 必填 | 查询语法见 §8.1 |
| `fields` | default_fields | 限定字段，逗号分隔 |
| `sort` | `score` | score/rel/time/order/freq |
| `page` | 1 | 从 1 开始 |
| `size` | 10 | 1..100 |
| `highlight` | false | 是否生成 HTML 片段 |
| `hl_fields` | 命中字段 | 限定高亮字段 |
| `hl_size` | 120 | 片段 rune 长度 |
| `hl_fragments` | 2 | 每字段片段数 |
| `with_fields` | false | 是否返回 stored 原文 |
| `include_fields` | - | 指定返回的字段名（逗号分隔） |
| `offset_unit` | rune | rune/byte |
| `w_rel` `w_order` `w_time` `k1` `b` | 索引设置 | 查询级覆盖 |
| `explain` | false | 返回打分明细（P2） |

响应：

```json
{"code":0,"msg":"ok","data":{
  "total":321, "page":1, "size":10, "took_ms":4.2,
  "hits":[{
    "key":"10086",
    "url":"https://example.com/a/10086",
    "score":9.87, "rel_score":8.10,
    "order_int":0.8, "timestamp":1765400000,
    "fields":{"title":"福彩开奖结果","tags":["福彩","双色球","开奖"]},
    "highlight":{"content":"本期<em>福彩</em><em>双色球</em>开奖…",
                 "tags":["<em>福彩</em>","<em>双色球</em>","开奖"]},
    "matches":[{"term":"福彩","field":"content","value_index":0,"positions":[2]},
               {"term":"双色球","field":"content","value_index":0,"positions":[4]},
               {"term":"福彩","field":"tags","value_index":0,"positions":[0]}]
  }]
}}
```

#### 联想（输入框补全）

`GET /v1/indices/{name}/suggest?q=fc&size=10&fields=title,content&type=auto&empty=true`

```json
{"q":"fc","items":[
   {"text":"福彩","df":1287,"fields":["title","content"],"matched_by":"initials"},
   {"text":"房产","df":864,"fields":["title"],"matched_by":"initials"}
 ],
 "took_ms":0.7,"mode":"pinyin","pinyin_available":true,"stale_ms":2100,"truncated":false}
```

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | 空 | 词项前缀 / 全拼 / 首字母；空 = 热门词（`empty=false` 时返回空） |
| `size` | 10 | 1..50 |
| `fields` | 默认字段（排除 keyword） | 词项需出现过的字段，逗号分隔 |
| `type` | auto | auto（含 CJK→term，纯 ASCII→pinyin）/ term / pinyin |
| `empty` | true | 空 q 是否返回热门词 |

响应字段：`items[].text` 词项、`df` 热度、`fields` 出现过的字段名、`matched_by`（term/full_pinyin/initials）；`mode` 为 term/pinyin/fallback。

`POST /v1/indices/{name}/suggest/reload` → `{"rebuilt":true,"terms":1023456,"pinyin_entries":1834210,"took_ms":1420,"mode":"trie","pinyin_available":true}`

#### 标签聚合（v1.0.6）

`GET /v1/indices/{name}/tags/top?field=auto_tags&size=20&min_count=1&sort=count`

| 参数 | 默认 | 说明 |
|---|---|---|
| `field` | `auto_tags` | 聚合字段，必须 `analyzer:keyword` |
| `size` | 20 | 1..200（越界 400） |
| `min_count` | 1 | 只返回文档数 ≥ 该值的标签 |
| `sort` | `count` | `count`（文档数降序）/ `term`（字典序） |

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count",
  "docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

`GET /v1/indices/{name}/facets?fields=tags,category&size=10&min_count=1&group_by=&group_size=20`

| 参数 | 默认 | 说明 |
|---|---|---|
| `fields` | 必填 | 逗号分隔，最多 8 个；必须 keyword |
| `size` | 10 | 每个字段/每组条数，1..200 |
| `min_count` | 1 | facet 值最小文档数 |
| `group_by` | — | 分组字段（keyword + stored）；空=全库 facet |
| `group_size` | 20 | 分组数上限，1..200 |

无 `group_by`：

```json
{"code":0,"data":{
  "fields":["tags","category"],"docs":430,"size":10,
  "facets":{"tags":[{"value":"Go","count":55,"ratio":0.1279}],
            "category":[{"value":"tech","count":210,"ratio":0.4884}]},
  "source":"index","partial":false,"cache_hit":false,"took_ms":2.2
}}
```

有 `group_by`（不返回 `facets`，只返回 `groups`）：

```json
{"code":0,"data":{
  "fields":["tags"],"docs":430,"size":10,"group_by":"category","group_size":20,
  "total_groups":6,
  "groups":[{"value":"tech","count":210,
             "facets":{"tags":[{"value":"Go","count":42,"ratio":0.2}]}}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":12.4
}}
```

- `count` 是包含该值的存活文档数（文档频率），默认降序；`ratio = count/docs`；
  分组时组内 `ratio` 的分母是组文档数。
- `source=index` 为倒排快路径；`source=scan` 为全库扫描（未进倒排或 `group_by`）。
- `partial=true` 表示被 `facets.max_scan_docs` 截断，计数不完整。

#### 运维

`GET /healthz` → `{"status":"ok","indices":["news"],"disk_writable":true}`
`GET /v1/indices/{name}/stats` → 文档/live/删除/段/体积/词数/平均长度/memtable/WAL
`POST /v1/indices/{name}/rebuild` → 任务异步，`{"task_id":"...","status":"running"}`；`GET /v1/tasks/{id}` 查进度（P1）

### 10.3 错误模型

| code | HTTP | 场景 |
|---|---|---|
| 0 | 200 | 成功 |
| 400 | 400 | 参数/schema/query 语法/深分页 |
| 401 | 401 | token 缺失/错误（P2） |
| 403 | 403 | 只读模式写 |
| 404 | 404 | 索引/文档不存在 |
| 409 | 409 | 索引已存在冲突、schema 需重建 |
| 413 | 413 | 文档/请求体超限 |
| 429 | 429 | 限流（P2） |
| 500 | 500 | 内部错误（不泄露内部路径） |
| 504 | 504 | 查询超时 |

---

## 11. 并发模型

| 组件 | 并发策略 |
|---|---|
| HTTP | 每请求一个 goroutine；`http.Server` 设 Read/Write/Idle timeout |
| 索引写 | 每索引 **1 个 writer goroutine**（channel 批量合并），天然串行 |
| memtable | 64 shard × RWMutex；写锁只覆盖单个 shard 的追加 |
| 段集合 | `atomic.Value` 保存不可变快照；flush/merge 切换指针 |
| 段生命周期 | 引用计数；查询取到快照即 +1，结束时 -1；合并后归零再删文件 |
| 删除位图 | **段级 liveDocs**：`[]atomic.Uint64` 按段；CAS 清位，读取为普通原子读 |
| keymap | 分片 RWMutex map（shard=64），value = `{ref, version}` |
| 查询 | 信号量上限 `search_concurrency`（默认 16），超限排队 |
| 查询取消 | `context` 传播；扫描循环定期检查 |
| 合并 | 全局单并发；与 flush 通过任务队列串行化 IO 重活 |
| 关闭 | 先停 HTTP accept → 等在途请求 → 停 writer → flush → 关段 |

go 1.22+，`GOMAXPROCS` 默认；不使用 `SO_REUSEPORT`（Windows 不支持，且单 listener 足够）。

---

## 12. 可观测性

| 类别 | 内容 |
|---|---|
| 日志 | JSON 行格式；级别 debug/info/warn/error；字段 `ts,level,request_id,index,op,took_ms,msg` |
| 慢查询 | `took_ms > slow_threshold`（默认 50ms）记 query、命中数、扫描条目数、候选数 |
| 指标（P2） | `/metrics`（复用 expvar 或 prometheus 客户端）：QPS、P50/P99、段数、flush 次数、merge 次数、WAL 大小、错误数 |
| pprof | 独立端口，默认关闭，`pprof: {enabled, addr}` |
| stats | 索引级：docs、live_docs、deleted_docs、space_bytes、terms、segments、avg_len、memtable_bytes、wal_bytes、df_accuracy、**suggest_mode、suggest_terms、suggest_build_ms、suggest_memory_bytes、suggest_stale_ms、suggest_pinyin_entries、suggest_pinyin_available** |

---

## 13. 部署与可移植

### 13.1 配置（config.yaml）

```yaml
server:
  addr: "0.0.0.0:18888"
  read_timeout: 30s
  write_timeout: 30s
  query_timeout: 5s
  max_body_bytes: 33554432
  pprof: {enabled: false, addr: "127.0.0.1:6060"}
  token: ""                 # 非空则开启 Bearer 鉴权（P2）
data:
  path: "./data"
  sync: interval            # always|interval|never
  memtable_bytes: 100663296
  segment_docs: 100000
  merge_factor: 8
  docstore_cache_bytes: 67108864
search:
  concurrency: 16
  candidate_pool: 2000
facets:                      # v1.0.6：标签聚合 / facet
  cache_seconds: 30          # 聚合结果 TTL；0=不缓存；写入/重建即失效
  max_scan_docs: 0           # >0 时限制全库扫描文档数；截断时 partial=true
suggest:
  enabled: true
  refresh_interval: 5s      # 0 = 每次写入同步重建（慢，但即时）
  max_size: 50
  default_size: 10
  max_visit_nodes: 200000
  memory_bytes: 402653184   # 384MB（trie + 拼音）
  empty_query_top: true
  pinyin: true
  pinyin_polyphonic: false  # true = 多音字全组合（内存/噪声上升）
  pinyin_max_variants: 4
  pinyin_key_max_bytes: 64
log:
  level: info
analyzer:
  dict: ""                  # 用户词典路径（空=内置）
  stopwords: ""
  filter_pos: ["w","u","uj","y","a","e","d"]
```

环境变量覆盖：`SEARCHD_SERVER_ADDR` 等（`SEARCHD_` 前缀 + 下划线路径）。

### 13.2 启动与退出

```bash
./searchd -config config.yaml
# 首次：自动创建 data/ 与 LOCK
# SIGTERM：优雅退出（≤5s），flush memtable，写 checkpoint
```

### 13.3 可移植

| 问题 | 处理 |
|---|---|
| `golang.org/x/sys/unix`（旧 run.go 的 SO_REUSEPORT） | **删除**；单 listener，Windows/Linux 通用 |
| mmap | 不用；统一 `os.File.ReadAt` + 块缓存/OS page cache |
| 路径分隔符 | 全部 `filepath.Join/ToSlash` |
| 文件锁 | LOCK 文件 `O_CREATE\|O_EXCL` + pid + 启动校验；Unix 额外可用 flock（build tag，P1） |
| 文件名非法字符 | index 名白名单正则；term 不进路径 |
| 长路径 | 目录层级固定浅；不用 term 作目录 |

### 13.4 发布物

- 二进制：`searchd`（linux/amd64、linux/arm64、windows/amd64）。
- Docker：多阶段构建，distroless/scratch + 词典文件；`HEALTHCHECK` 调 `/healthz`。
- 默认端口 18888；数据卷 `/data`。

---

## 14. 技术选型与替代方案

| 选型 | 选择 | 理由 | 替代 |
|---|---|---|---|
| 语言/运行时 | Go 1.22+ | 单二进制、并发、部署简单 | Rust（性能更好但迭代慢） |
| 分词 | gse（已有） | 中文效果可用、纯 Go | sego、jiebago（需 CGO） |
| HTTP | 标准库 `net/http` + `ServeMux`（1.22 路由） | 零额外依赖、够用 | gin（旧实现；依赖多） |
| JSON | `jsoniter`（已有）或标准库 | 批量解析快 | 标准库（先简单后换） |
| 压缩 | 标准库 gzip；可切 `klauspost/compress/zstd` | 零依赖起步 | zstd（体积小 20–30%） |
| 字典结构 | 前编码块 + 块索引 | 实现简单、可精确/前缀 | FST（更省内存、构建复杂） |
| 文档模型 | 多值字段统一为 `map[string][]string`，含 valueIdx | 与 Lucene 多值字段同构；单值零成本 | 仅单值（省一点归一代码，但不可扩展） |
| 段格式 | 自研（本设计） | 轻量、可控 | Bleve/Lucene（重，且目标就不是"用现成引擎"） |
| 位置存储 | 独立 `pos.dat`（值序号 + token 序号 + 起始偏移） | 打分不读位置；短语/高亮/多值都够用 | 只存序号（高亮需重分析）；只存偏移（短语会误判） |
| postings 编码 | FOR 打包块 + 单级 skip + 块级 impacts | 空间/解码平衡；1M 下 skip 很小 | PForDelta、多级跳表（v1.1） |
| 长度归一 | 独立 `norms.dat`（uint16 精确，常驻） | 对齐 Lucene 结构，且无量化误差 | Lucene 的 byte 量化（省 4MB、损精度） |
| 打分累加 | 段内数组 + 跨段候选堆 | 对齐 Lucene per-segment scorer；单段数组小、可池化 | 全局大数组（多段共享，简单但内存大） |
| 前缀树（联想） | 压缩 radix trie（自研，只读快照） | 支持 top-K 剪枝、内存可控、无额外依赖 | DAT/Cedar（gse 已间接依赖，但子树枚举能力弱）、有序词典扫描（作为降级） |
| 拼音转换 | `github.com/mozillazg/go-pinyin`（纯 Go） | 无 CGO、词表内置、按字取读音 | 自建常用字表（体积可控但要维护）；调用外部服务（不可离线） |
| 分布式 | 不做 | 决策 8 | 一致性哈希分片（旧代码骨架，删除） |

---

## 15. 性能预算与调优顺序

### 15.1 预算拆解（3 词热门查询，1M 文档）

| 阶段 | 预算 |
|---|---|
| 解析 + 分析查询 | 0.2 ms |
| 字典查找（3 词 × 2 字段 × ≤20 段） | 0.3 ms |
| 倒排扫描 + 打分（60 万条目；WAND 剪枝后有效扫描显著减少；按段累加） | 4–10 ms |
| top-k（候选 ≤ 2000 + docmeta） | 1 ms |
| 原文/位置读取（页 10 条） | 1–2 ms |
| 高亮生成（10 条 × 2 字段） | 1–2 ms |
| **合计 P99 目标** | **≤ 50 ms** |

单常见词（df ≤ 5 万）：≤ 3 ms。
联想（前缀 + top-10）：≤ 2 ms（trie）；≤ 3 ms（拼音键表）；≤ 5 ms（fallback）。

### 15.2 调优顺序（不达标时依次尝试）

1. 减少查询并发上限 / 复用 score 缓冲（内存换稳定）。
2. 段数控制：合并到 ≤ 10 段，减少每词跨段遍历（跨段还有一次候选合并）。
3. `candidate_pool` 下调（业务权重低时）。
4. 关闭非必要字段的 positions（省 IO/磁盘，牺牲高亮粒度）。
5. 确认 WAND 生效（业务权重为 0 时默认开启）；`candidate_pool` 与 `max_visit` 调参；仍慢则上多级跳表 / PFOR（v1.1）。
6. terms 块缓存常驻；docstore 缓存命中率。
7. 压缩换 zstd（CPU 换磁盘）。
8. 分析并行度、批量大小调参。
9. 联想：调 `memory_bytes`（决定 trie/fallback/拼音是否可用）、`refresh_interval`（新鲜度 vs CPU）、`max_visit_nodes`（极端前缀的耗时上限）；必要时把高频前缀的结果缓存。fallback 模式下用块级 `maxDF` 剪枝减少块解码。拼音侧优先保首字母键（体积小、命中率也不低）。

### 15.3 验证方法

- 数据集：合成中文语料生成器（词表 + 随机句），1M 文档、500 MB，固定随机种子可复现。
- 写入：`bulk` NDJSON，1000 篇/批，记录总耗时、吞吐、RSS、磁盘。
- 查询：预置 4 类 query（常见词、稀有词、3 热词、多字段+高亮），各 1 万次，记录 P50/P95/P99、扫描条目数。
- 结果写入 `bench/RESULTS.md`，作为 v1.0 发布依据。

---

## 16. 风险与缓解

| # | 风险 | 影响 | 缓解 |
|---|---|---|---|
| 1 | 500 MB 语义不明确（原文 vs 索引预算） | 磁盘超预算 | 设计按「原文 500MB」；若为总预算，关闭部分 positions、换 zstd、content 不存原文（仅存偏移，高亮改前端） |
| 2 | gse 吞吐/内存不达标 | 写入慢、RSS 高 | **M1 前先做 spike 测**；不达标则换 sego/自研词典；分析可降级为「标题+正文前 N 字」索引（需产品确认） |
| 3 | 热门词查询慢（df 30 万+） | P99 超标 | 段数控制、候选池、WAND、并发上限；实测后按 §15.2 顺序 |
| 4 | 位置存储膨胀 | 索引 > 2× | 按字段开关 positions；限制 `max_positions`（默认无限，可配）；B 完整性在文档中明确 |
| 5 | 单机无 HA | 宕机不可用/数据风险 | WAL `always` 选项、快照备份、README 明确「非高可用」 |
| 6 | Windows 文件锁/删除语义差异 | 开发环境异常 | LOCK 用 O_EXCL；删除失败重试 + `.trash` 延迟清理；CI 跑 Windows |
| 7 | 动态字段爆炸（每条不同字段名） | 段内字段表膨胀、schema 庞大 | 限制 64 字段/文档；**有索引的字段 ≤64**（`fieldMask` 限制）；索引总字段 ≤256（非索引字段不占 mask）；超限拒绝 |
| 8 | 大批量写入打满磁盘/内存 | OOM 或 IO 抖动 | backpressure：memtable 满则写请求排队；批量大小上限；WAL 上限触发 flush |
| 9 | 分数不可复现（浮点/并发） | 测试不稳 | 单线程打分基准；固定参数；容差 1e-6；排序链稳定 tie-break |
| 10 | rebuild 双倍磁盘 | 无法重建 | 提供离线原地重建 CLI；文档写清所需空间 |
| 11 | 前缀树内存超预算 / 极端单字前缀（「的」「中」）扫描过多 | 联想超时、RSS 上升 | `memory_bytes` 上限 + fallback 有序词典；`max_visit_nodes` 截断并标 `truncated`；压测后调 K/剪枝；必要时降低 `refresh_interval` 频率 |
| 12 | 联想结果与搜索不一致（分析器/字段口径不同） | 用户点了却搜不到 | 共用同一 analyzer 与字段配置；验收 §8.1 第 14 条用暴力前缀扫描比对 |
| 13 | 拼音多音字/生僻字不准、拼音构建占 CPU | 联想命中率低或重建变慢 | 默认主读音；未知读音跳过该字（保留首字母）；限变体数；实测命中率；可整体关闭拼音（`suggest.pinyin=false`） |
| 14 | 块打包/前编码实现错误 | 读数据错、检索异常 | varint/FOR 编解码 fuzz；与朴素编码逐字节比对；段写入后 `--verify` 全量校验 |
| 15 | WAND 上界算错导致漏结果 | 结果与 DAAT 不一致 | 同一 query 用 DAAT 与 WAND 双实现全量比对（CI）；业务权重≠0 时自动关闭 WAND |
| 16 | norms 常驻内存增长 | RSS 上升 | 1M×3×2B 仅 ~6 MB；索引字段 ≤64；删索引时释放 |

---

## 17. 架构决策记录（ADR）

| ADR | 决策 | 理由 |
|---|---|---|
| ADR-1 | **不用 mmap，统一 ReadAt + 块缓存** | Windows 兼容、无额外依赖、行为可控 |
| ADR-2 | **不用 FST，用前编码块 + 块索引** | 2M 词规模下内存可接受（~2MB 索引），实现简单 |
| ADR-3 | **不用 Bleve/ES，自研段格式** | 目标是轻量可控；Bleve 会引入较重依赖与内存模型 |
| ADR-4 | **段内数组累积 + 跨段候选堆（对标 Lucene per-segment scorer）** | 单段数组 ≤0.8 MB，内存更省；WAND 阈值也按段计算 |
| ADR-5 | **两阶段排序（rel 候选 → biz 融合）** | 避免每候选读 docmeta；`w_order=0` 时退化为纯相关性 |
| ADR-6 | **删除只置 bitmap，合并时物理清除** | 保证 upsert 后旧词立即失效（read-your-writes） |
| ADR-7 | **位置独立文件，打分不读** | 打分扫描量大，位置只在 top-k 需要 |
| ADR-8 | **动态字段自动注册** | 满足「任意内容」；代价是 schema 有上限保护 |
| ADR-9 | **单写者 goroutine + WAL** | 并发正确性优先；批量合并抵消吞吐损失 |
| ADR-10 | **旧代码整体重写 core 层** | 旧实现 100 条/文件 + 读改写 + 全局状态，无法满足 1M 与评分 |
| ADR-11 | **联想用压缩 radix trie + maxDF 剪枝；超限降级磁盘词典扫描** | 兼顾 ms 级与 384MB 内存上限；不引入 DAT/FST 依赖；与磁盘词典同源保证一致性 |
| ADR-12 | **联想热度先用 df，不引入点击日志** | 零额外存储；点击热度属 P2（需日志管道） |
| ADR-13 | **拼音用 go-pinyin（纯 Go），默认主读音、变体上限 4，索引为有序键表而非第二棵 trie** | 无 CGO、内存可控（~40MB）；多音字全组合成本高，默认关闭；有序键表比 trie 更省、构建更快 |
| ADR-14 | **postings 采用 FOR 块打包 + 单级 skip + 块级 impacts** | 对齐 Lucene 的倒排块结构，省空间且能支撑 WAND/随机定位；PFOR、多级跳表留 v1.1 |
| ADR-15 | **长度归一独立为 uint16 norms 数组，常驻内存** | 对齐 Lucene 的 norms 文件；用精确长度替代 byte 量化，BM25 无误差 |
| ADR-16 | **位置同时存 token 序号与起始 rune 偏移** | 序号保证短语/停用词空洞语义正确；偏移避免高亮时重分析原文（Lucene 的做法） |
| ADR-17 | **段局部 docId + docBase，合并时重编号（与 Lucene 一致）** | 与 Lucene 同构；单段打分数组更小；外部只用 key，重编号不影响接口 |
| ADR-18 | **多值字段用 valueIdx + position_gap（默认 100）** | 同一字段多个值独立分析；短语不跨值；高亮按值输出数组 |

---

## 18. 与旧实现的对应关系（迁移说明）

| 旧 | 新 | 说明 |
|---|---|---|
| Theme | Index | 概念等价，配置更全 |
| Doc（title/author/content 固定） | DocRecord（动态 fields） | 兼容旧字段名 |
| `.plt/.plo/.plf` 三份倒排 | 单份倒排 + 查询时排序 | 旧设计为三种排序各存一份，空间 ×3 |
| `i.pli` 信息文件 | `manifest.json` + `terms.idx` | 单一真相源 |
| 100 条/文件、读改写 | 不可变段 + 合并 | 写放大从 O(N) 降到顺序写 |
| 一致性哈希 10 分片骨架 | 删除 | 单机不需要 |
| 全局路径变量 + init | Engine 实例 + 显式配置 | 可测试 |
| URL 结果缓存 10s | 可选查询缓存（P2） | 默认不缓存，避免脏读 |

---

## 19. Lucene 倒排索引原理对照（审查结论）

### 19.1 结论

- **骨架已对齐**：段式不可变索引、每字段独立倒排、term 字典、postings、positions、BM25、删除、合并、提交点、NRT，这些 Lucene 倒排索引的核心机制在设计里都有对应实现。
- **审查发现 5 处关键结构缺口 + 1 项追加能力**，本次已补齐（§19.3）：postings 块打包、skip + impacts、norms 独立、位置序号、WAND 与精确 total 的两阶段协议；以及多值字段（valueIdx + position gap）。
- **4 处针对本场景的优化**（§19.4）：uint16 精确 norms、位置附带起始偏移、内存块索引替代 FST、单级 skip（1M 足够）。
- **4 类 Lucene 特性明确不做**（§19.5）：payloads、BKD/向量、复合文件/索引排序、通用查询 DSL。
- 段局部 docId + docBase、合并重编号已改为与 Lucene 一致（§4.1、§7.1、ADR-17）。
- 补齐后索引体积 ~**872 MB**（§3.2）；工期相对最初设计累计 **+8.5d**（编码对齐 4.5d + 段局部 ID/多值字段 4d）。

### 19.2 逐项对照

| # | Lucene 原理 | Lucene 实现 | 本设计 | 判定 | 位置 |
|---|---|---|---|---|---|
| 1 | 段式不可变索引 + 段列表 | `SegmentInfos` + `segments_N` | 不可变段 + manifest 代际 + CURRENT | ✅ 已实现 | §5.1、§5.9、§7 |
| 2 | 段内 docId（0..maxDoc-1）+ docBase | 合并时重新编号 | **段局部 + docBase，合并重编号** | ✅ 已实现（ADR-17） | §4.1、§7.1 |
| 3 | 每字段独立倒排 | FieldInfos + per-field postings | `(term, field)` 独立列表 | ✅ 已实现 | §4.2 |
| 4 | term 字典：有序前缀块 + 索引 | BlockTree + FST terms index | 前编码块 + 内存块索引 | ✅ 等价（FST 只省 ~2MB） | §5.3、ADR-2 |
| 5 | postings：docId delta + 块打包 | PForDelta / FOR | **FOR 位宽打包块** | ✅ 本次补齐 | §5.4 |
| 6 | skip data | skip interval 128 + 多级跳表 | **单级块 skip** | ✅ 本次补齐（1M 足够） | §5.4 |
| 7 | impacts（块级 max tf） | ImpactsDISI | **块头 maxTF + term maxTF** | ✅ 本次补齐 | §5.4、§8.2 |
| 8 | 词频打包 | freq packed with docs | tf 独立打包 | ✅ 已实现 | §5.4 |
| 9 | 位置：token 序号 + 增量 | packed positions | **值序号 + 序号 + 起始偏移增量** | ✅ 本次补齐 | §5.4、§9.1 |
| 10 | 长度归一 norms | 每字段 byte 量化数组 | **uint16 精确数组，常驻** | ✅ 本次补齐（精度更优） | §5.10 |
| 11 | 删除 | 每段 liveDocs bitset | **段级 liveDocs + 合并物理清除** | ✅ 已实现 | §5.7、§7.2 |
| 12 | 合并策略 | TieredMergePolicy | tiered fanout=8 | ✅ 基本对齐（expunge deletes 留 v1.1） | §7.1 |
| 13 | 提交点 / 写一次 / 校验 | `segments_N` + CRC + write-once | **manifest 代际 + CURRENT + 每文件 CRC + write-once 段** | ✅ 本次补齐 | §5.9 |
| 14 | 近实时（NRT） | `IndexWriter.getReader()` | memtable 立即可见（更强） | ✅ 超集 | §6 |
| 15 | stored fields 压缩块 | chunked LZ4/deflate | 64 篇 gzip 块 + 块索引 | ✅ 等价 | §5.6 |
| 16 | doc values（列式） | numeric/sorted/sortedset | docmeta 定长数组（数值型） | ✅ 覆盖所需 | §5.5 |
| 17 | term vectors（可选） | 文档→词项+位置+偏移 | 仅有 docTerm 词串 | ⏳ v1.1 可选 | §8.6 |
| 18 | 分析链 + 位置增量 | CharFilter/Tokenizer/TokenFilter | gse + 词性过滤，**保留原始 token 序号** | ✅ 本次明确 | §9.1 |
| 19 | BM25 / Similarity | BM25Similarity | 字段加权 BM25 + 业务分 | ✅ 超集 | §8.3 |
| 20 | WAND / BlockMaxWAND | ImpactsDISI + WAND | **两阶段：精确 total + block-max WAND** | ✅ 本次补齐 | §8.2 |
| 21 | 多值字段 | 支持，positionIncrementGap 分隔 | **valueIdx + position_gap，高亮按值** | ✅ 本次补齐 | §4.3、§5.4、§9.4 |
| 22 | payloads | 支持 | 不支持 | ❌ 不实现 | §19.5 |
| 23 | BKD 数值索引 / 向量 / SQL 式聚合 | points、KNN、通用 facets | 不做（只做文本倒排；v1.0.6 仅支持 keyword 字段的标签 facet） | ❌ 范围外 | §19.5、§8.8 |
| 24 | 索引排序 / 复合文件 / 多级跳表 | 可选 | v1.1 | ⏳ 延后 | §8.6 |

> 判定说明：✅ 已实现/对齐；⚖️ 有意优化（偏离但更适配本场景）；⏳ 明确延后；❌ 明确不做。

### 19.3 本次补齐的 5 处关键缺口 + 1 项追加能力

| # | 缺口（原设计） | 补齐后 | 收益 |
|---|---|---|---|
| 1 | postings 逐条 varint（~8 B/条） | FOR 块打包（~5 B/条，块内自描述位宽） | 空间 -30~40%，解码按块更快 |
| 2 | 无 skip、只有 term 级 maxTF | 块级 skip（12 B/块）+ 块头 maxTF + term maxTF | 支持 WAND 剪枝与 B 端点 O(块) 定位 |
| 3 | 字段长度内联在每条 posting（~1.5 B/条） | 独立 `norms.dat`（uint16，段打开常驻） | 对齐 Lucene；posting 变薄；BM25 无量化误差 |
| 4 | 位置只存字符偏移 | 值序号 + token 序号 + 起始偏移 | 短语不被停用词空洞误判；高亮无需重分析；多值可定位 |
| 5 | 查询单阶段累加，total 与剪枝冲突 | 阶段 A 精确 total + 阶段 B 逐段 WAND | P99 改善且 total 保持精确（FR-4.6） |
| 6 | 单值字段、全局 docId | 多值（valueIdx + gap）；段局部 docId + docBase、合并重编号 | 与 Lucene 同构；打分数组从 1M 降到 ≤20 万/段；多值高亮按值输出 |

### 19.4 相对 Lucene 的 4 处有意优化（保留）

| 优化 | Lucene 做法 | 本设计 | 代价/收益 |
|---|---|---|---|
| norms 精确 | 1 字节量化（SmallFloat） | uint16 精确长度 | +4 MB，BM25 零误差 |
| 位置带偏移 | 只存序号，高亮时重分析原文 | 序号 + 起始偏移（+值序号） | +2~3 B/occurrence，省掉查询期重分析（高亮 ≤3ms 的关键） |
| 内存块索引替代 FST | FST terms index | 前编码块 + 内存块索引 | 2M 词项下内存 ~2–4 MB，仅比 FST 多 ~2 MB，省掉 FST 构建复杂度 |
| 单级 skip | 多级跳表 | 单级块 skip | 1M 规模下 30 万条倒排仅 2344 块，线性扫 skip 28 KB，无需多级 |

### 19.5 明确不实现的 Lucene 特性

| 特性 | 不做的原因 |
|---|---|
| payloads（词项附加数据） | 无业务需求 |
| BKD / points（数值范围查询） | 只做文本倒排 |
| 向量 / KNN / SQL 式任意聚合 | 范围外（定位是轻量全文检索）；v1.0.6 只做 keyword 字段的标签 facet |
| 复合文件（CFS）、索引排序 | 单机部署无收益 |
| 通用查询 DSL / 评分插件生态 | 不做通用搜索引擎 |

> 多值字段已不再属于「不做」，见 §19.3 第 6 项与 §9.4。

### 19.6 对工期、容量与风险的影响

- **容量**：§3.2 总估算 ~**872 MB**（docmeta 增至 32B、新增 version；postings 变薄；norms/skip/live 很小）。
- **工期**：相对最初设计累计 **+8.5d**：编码对齐（M1B + T3.8）4.5d；段局部 docId（T1.10、T3.9、T6.7）与多值字段（T1.11、T4.9）约 4d。
- **风险**：
  - 块打包/前编码实现错误 → fuzz + 与朴素编码逐字节比对 + `--verify`；
  - WAND 上界错误导致漏结果 → 同 query 用 DAAT 与 WAND 双实现全量比对（CI 门禁）；
  - **合并重编号错误** → keymap 更新后与「全量重建」比对 B 端点/搜索结果；合并前后记录数/live 数校验；
  - **多值位置/高亮错位** → 单元测试覆盖值边界、position_gap、空值、超长值；
  - norms 常驻内存 → 1M×3×2B 仅 ~6 MB，可控。
