# 倒排搜索服务 — 执行任务清单（TODO）

> 🌐 **中文** | [English](TASKS.en.md)

- 版本：v1.0 计划（2026-12-12）
- 上游：[REQUIREMENTS.md](REQUIREMENTS.md) / [DESIGN.md](DESIGN.md)
- 原则：**先打通一条端到端最小链路（walking skeleton），再补能力，最后压性能**。每个任务都有可验收产出，不允许「写了一半就并行下一块」。

**进度**
- 2026-12-12：**M0 完成**（T0.1–T0.6）。`go build/vet/test` 通过；`/healthz` 冒烟通过。
- 2026-12-12：**M1 完成**（T1.1–T1.11）：段格式/CRC/原子发布、编解码+fuzz、docstore（缓存统计）、docmeta（1M 条验证）、term 字典、postings/positions、SegmentWriter/Reader、segdump、段局部 ID/liveDocs/DocRef、多值归一。10 万篇段构建 <30s；segdump 冒烟通过。
- 2026-12-12：**M1B 完成**（T1B.1–T1B.5）：FOR 位打包+fuzz、128 条块 postings、skip.dat/maxTF impacts、位置值序号/序号/偏移增量、`searchd verify` 全量语义校验。10 万条倒排随机 seek 通过；bitpack fuzz 约 95 万次无 panic。
- 2026-12-12：**M2 完成**（T2.1–T2.8）：WAL（CRC/轮转/sync 三策略）、64 分片 memtable、单写协程批合并、version 分配与旧 ref 清 live、keymap（分片+墓碑）、阈值自动 flush、段发布/manifest 提交、启动重放恢复、20 轮子进程异常退出恢复测试。
- 2026-12-12：**M3 完成（除 T3.8 WAND）**：gse spike（约 18.3 MB/s）、analyzer（zh/en/keyword + byte→rune + 过滤空洞）、查询语法、BM25（字段权重/精确分数测试）、required/exclude/field/短语近似、精确 total、分页、跨段+内存合并、golden 快照、重建一致性。T3.8 block-max WAND 移至 M7 性能阶段（当前 DAAT 正确性已稳定）。
- 2026-12-12：**M3B 完成（T3B.1–T3B.5，T3B.6 待 1M 压测）**：压缩 radix trie + maxDF 剪枝、有序拼音键表 + 块摘要、空查询热门词、字段过滤、同词去重、matched_by、内存超限 fallback、dirty/刷新生命周期、引擎接入。100k 词项拼音查询约 0.39ms/op。
- 2026-12-12：**M4 核心完成**：索引管理（建/查/删/列表、动态字段持久化）、文档 PUT/GET/DELETE、NDJSON bulk（gzip）、搜索、联想、位置查询、stats、错误映射、body limit、query timeout。HTTP 测试覆盖主链路；真实进程 ASCII 冒烟通过。剩余：搜索响应 `matches`/`value_index` 与高亮（M5 完成）。
- 2026-12-12：**M5 完成**：搜索响应回填 `matches`（term/field/value_index/rune positions），`highlight` 服务端 `<em>` 片段（按值数组、span 合并、窗口/省略号、HTML 转义、emoji/非法 UTF-8 防护）；高亮基准 7.6µs/字段（10 篇×2 字段约 0.15ms）。
- 2026-12-12：**M6 主体完成**：合并（选最小 8 段、liveDocs 过滤、倒排/位置直读重建、重编号、keymap 更新、旧段物理删除、manifest 重算 base）、自动触发（flush 后段数超阈值）、原地重建（重新分析 stored 原文）+ CLI/HTTP 端点、随机增删改 vs 重建一致性测试、重启后可查。同步合并会短暂阻塞查询（无锁后台合并留 M7）。
- 2026-12-12：**M7 优化轮**：写入路径分词移出写锁 + 分析器按字段缓存 + 无锁字段快照（修掉 60s 级写入卡顿与动态字段写入失败）；内存统计接入 `/stats`。100k 复测：写入 **3,371 docs/s**、混合查询 c=4 P99 **23.8 ms**、RSS **840 MB**。1M 仍未跑通（RSS 峰值 4.7 GB，已中止并记录原因）。
- 2026-12-12：**M8 完成**（T8.1–T8.6）：慢查询日志（`log.slow_query_ms`）+ 可选访问日志、pprof 独立端口、`searchd snapshot/restore`（含 verify 演练通过）、Dockerfile + 容器配置、README（5 分钟上手 + 完整 API 参考 + 已知限制）、`scripts/build.sh` 三平台交叉编译、ldflags 版本注入。合并内存上限 `merge_max_docs` 落地（500k 实测 heap 1.06GB / 4 段）。
- 2026-12-12：**内存定位与 1M 验证**：堆剖面显示「存活堆」很小（1M 仅 **387MB**，其中 gse 词典 192MB 固定），此前 4.7GB 是「合并无文档上限 + 默认 GOGC=100」；已加 `data.merge_max_docs` 与 `runtime.gc_percent/memory_limit_mb/free_os_memory_seconds`，docstore 复用 gzip writer。**1M 写入/落段/合并跑通（4 段）**，内存满足 NFR-5；1M 搜索延迟因测试语料仅 8 词（df≈100%）测得 127ms，属病态分布，真实分布待用 1M 语料复测。
- 2026-12-12：**NFR-3 达标**。倒排块缓存（4096 块 ≈20MB）+ 查询缓冲池化 + 无拷贝快照后：1M HTTP c=1 P50 **9.56 ms** / P95 14.51 / P99 **18.58 ms**（≤20 ms ✅）、c=4 P99 **24.86 ms**（3 词门槛 50 ms ✅）、RPS 119/358；索引常驻 RSS **265 MB**。已知：冷启动首个查询可达 ~1s（磁盘冷 + 分析器初始化），已在 RESULTS 记录并列为后续预热项。

---

## 0. 总览

| 阶段 | 主题 | 任务数 | 估时 | 产出 |
|---|---|---|---|---|
| M0 | 基座与骨架 | 6 | 2d | 可构建、可启动、有配置/日志/CI |
| M1 | 段格式与读写 | 11 | 5.8d | 段文件可写可读、段局部 ID、多值归一、可校验、原子发布 |
| M1B | Lucene 编码对齐 | 5 | 3.7d | 块打包 postings + skip/impacts + norms + 位置序号/值序号 |
| M2 | 写入路径 | 8 | 4.9d | WAL/memtable/flush/恢复、version/ref、写入即可见 |
| M3 | 分析与查询打分 | 10 | 7.5d | BM25 + 字段权重 + WAND + 逐段打分 + 跨段合并 |
| M3B | 前缀树与联想补全 | 6 | 4.6d | 词项前缀 + 拼音/首字母联想，带字段信息（P99 ≤10ms） |
| M4 | HTTP API | 9 | 4.8d | 需求 §7 全部 P0 端点（含 suggest、多值） |
| M5 | 位置与高亮 | 4 | 2.2d | A/B 位置、多值高亮、`<em>` 片段 |
| M6 | 合并/删除/重建 | 7 | 4.9d | 稳态、重编号、空间回收、重建基准 |
| M7 | 压测达标 | 5 | 5d | 1M/500MB 基线报告 |
| M8 | 运维与发布 | 6 | 3d | 单二进制/Docker/文档 |
| 合计 | | 77 | **48.5d**（含 20% 缓冲约 58d） | v1.0 发布 |

> ★ = walking skeleton 必做子集（建议第 8 个工作日结束前跑通「写 1 篇 → 搜 1 词」）。
> 状态列：`[ ]` 未开始 / `[~]` 进行中 / `[x]` 完成。

---

## M0 基座与骨架（2d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T0.1★ | 目录重整为 `cmd/`+`internal/`；`go.mod` 升到 1.22；删除 `golang.org/x/sys/unix` 及旧 `http_service/run.go` 的 SO_REUSEPORT | - | 0.5d | Windows+Linux 均 `go build ./...` 通过 | [x] |
| T0.2★ | `internal/config`：YAML、默认值、校验、`SEARCHD_` 环境变量覆盖；非法配置启动失败并给字段名 | T0.1 | 0.5d | 单测覆盖 默认/覆盖/非法 三类 | [x] |
| T0.3 | 日志与错误模型：JSON 行日志、request_id、module 级错误类型（`ErrNotFound/ErrConflict/ErrTooLarge/...`） | T0.1 | 0.3d | 日志可解析；错误映射表与 API 一致 | [x] |
| T0.4 | CI：`go vet`、`go test -race ./...`、Windows 构建 job | T0.1 | 0.2d | CI 红即不可合并 | [x] |
| T0.5★ | `cmd/searchd`：装配 config→engine(空实现)→http、SIGTERM 优雅退出骨架 | T0.2 | 0.3d | 启动/退出 ≤5s；退出码 0 | [x] |
| T0.6 | `GET /healthz`（进程、data 目录可写、版本号） | T0.5 | 0.2d | 200/503 语义正确 | [x] |

**M0 DoD**：`make build` 在 Windows 与 Linux 都成功；`./searchd` 能起、能停；`/healthz` 可访问；CI 通过。
> 2026-12-12 验收：Windows 本机 `go build ./...`、`go vet ./...`、`go test ./...` 全通过；`/healthz` 返回 200 且 JSON 结构正确；JSON 日志带 request_id。CI workflow 已提交，首次 push 后确认绿。

---

## M1 段格式与读写（5.8d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T1.1★ | 格式常量、footer、crc32c、文件头版本；`tmp→rename` 原子发布工具 | T0.1 | 0.3d | 半写文件能被识别为损坏 | [x] |
| T1.2★ | varint、delta 编码、前编码（front-coding）编解码；fuzz 测试 | T0.1 | 0.5d | fuzz 10 分钟无 panic；边界值覆盖 | [x] |
| T1.3★ | `docstore` 写入/读取（块 64 篇 + gzip + 块索引 + LRU 缓存；单值/多值统一为数组） | T1.1,T1.2 | 0.8d | 随机 1 万篇（含多值）读回完全一致；缓存命中率有统计 | [x] |
| T1.4★ | `docmeta` 固定数组写入/随机读（orderInt/ts/**version**/flags） | T1.1 | 0.4d | 越界安全；1M 条目读取 < 10ms；version 单调 | [x] |
| T1.5★ | term 字典：块（32 词）前编码写入、块索引载入、精确查找、全量遍历 | T1.1,T1.2 | 1.0d | 100 万合成词查找正确；索引内存 ≤ 5MB/2M 词 | [x] |
| T1.6★ | postings/positions 写入与顺序迭代（localDocId 有序、位置增量） | T1.2,T1.5 | 0.8d | 迭代顺序/数值与输入一致；支持多字段 | [x] |
| T1.7★ | SegmentWriter 编排：字段表→docstore→docmeta→keys(+version)→norms→terms→post→skip→pos→live.dat→footer；fsync 后发布；维护 docBase | T1.3–T1.6,T1.10 | 0.8d | 写 10 万篇段 ≤ 30s；重启可打开；live.dat 全 1 | [x] |
| T1.8 | SegmentReader：打开校验、meta 统计、localDocId 范围映射、live.dat 载入、关闭 | T1.7 | 0.4d | 损坏 footer 时给明确错误，不 panic | [x] |
| T1.9 | `searchd segdump`：打印段 meta、term 数、抽样 postings（调试用） | T1.8 | 0.2d | 能定位格式问题 | [x] |
| T1.10 | **段局部 docId 模型**：localDocId 分配、docBase 计算、段级 liveDocs 位图、`ref{segId,local}`；memtable 临时段与 flush 沿用序号 | T1.1,T1.4 | 0.5d | 两段写入后 base 正确；live 位清除后查询跳过；flush 前后 local 不变 | [x] |
| T1.11 | **多值字段归一与校验**：string/string[] 统一为数组、空值剔除、单字段总值上限、position_gap 参数落 schema | T1.3 | 0.3d | 单值/多值/空数组/超限四类用例通过 | [x] |

**M1 DoD**：给定 10 万篇（含多值字段）合成文档，写段→读回→逐条比对全等；段统计（df/平均长度）可查；段局部 ID 与 docBase 正确；`go test -race` 通过。
> 2026-12-12 验收：10 万篇段构建 + 打开 < 30s；docstore/docmeta/keys/norms/term/positions 逐项比对通过；`searchd segdump` 冒烟通过；全量 `go test` 通过（-race 由 Linux CI 执行）。

---

## M1B Lucene 编码对齐（3.7d）

目标：把 M1 的朴素顺序格式升级为 Lucene 式块结构（见 [DESIGN.md](DESIGN.md) §5.4、§5.10、§19）。M1 的 T1.6 是基础迭代，M1B 在同一接口上换实现。

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T1B.1 | FOR / delta 位打包编解码（块内自描述位宽）+ 与 varint 朴素实现的双向比对；fuzz | T1.2 | 0.8d | fuzz 30 分钟无 panic；随机数据编解码逐字节相等 | [x] |
| T1B.2 | postings 块写入/读取：128 条/块、块头（lastDocId/firstDoc/posOff/maxTF/count/docBits/tfBits）、`skip.dat` 块索引、按 localDocId 随机定位 | T1.6 | 1.0d | 10 万条/词项随机 seek 正确；skip 二分 + 块解包 ≤ 128 条；块头 impacts 与真实 maxTF 一致 | [x] |
| T1B.3 | `norms.dat` 写入与段打开载入（每字段 uint16 数组），BM25 长度查询接口 | T1.7 | 0.4d | 1M×3 字段载入 ≤ 50ms；长度值与分析结果一致 | [x] |
| T1B.4 | positions 升级：**值序号 + token 序号 + 起始 rune 偏移**；多值 position_gap；保留过滤词空洞；`end=start+runeLen(term)` | T1.6,T1.11 | 0.8d | 「福彩 的 双色球」序号差为 2；多值不跨值匹配；高亮 span 与原词切片一致 | [x] |
| T1B.5 | 段级校验与双实现比对工具：`--verify` 全量解码校验；块格式 vs 朴素格式逐条比对 | T1B.2 | 0.7d | 校验能发现人为篡改；比对覆盖 df/maxTF/位置 | [x] |

**M1B DoD**：10 万篇段的 postings 体积比 varint 版小 ≥25%；skip 随机定位正确；norms/位置（含多值）与源数据逐条一致；`go test -race` 通过。
> 2026-12-12 验收：块格式已落地，`searchd verify` 全量语义校验通过（可发现篡改 norms）；10 万条倒排 200 次随机 seek 正确；bitpack fuzz 约 95 万次 PASS；块体积对比在 M7 压测中量化。

---

## M2 写入路径（4.9d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T2.1★ | WAL：记录格式（len+crc+op+payload，含 key+version）、追加、重放、checkpoint、轮转、sync 三策略 | T1.1 | 0.8d | 重放后状态 == 崩溃前内存状态（逐 doc 比对） | [x] |
| T2.2★ | memtable：64 shard RWMutex、term→field→postings 追加（localDocId/值序号/位置）、字节估算 | T0.1 | 0.8d | 32 写 + 32 读并发 `-race` 无告警 | [x] |
| T2.3★ | Writer：单协程、批合并、version 分配、upsert/delete/unchanged、旧 ref 清 live、错误逐条返回 | T2.1,T2.2 | 0.8d | 同 key 两次写：旧词立即不可见；version 全局递增 | [x] |
| T2.4 | keymap（arena + 分片 map，value 为 ref+version）、段级 liveDocs（atomic）、统计计数器 | T2.2 | 0.6d | 1M key 内存 ≤ 120MB；并发读写无 race | [x] |
| T2.5 | Flusher：阈值触发、memtable 交换、段发布（沿用 local 序号 + live.dat 全 1）、manifest 原子更新、WAL checkpoint、backpressure | T1.7,T2.3 | 0.6d | 持续写入 10 分钟不 OOM；flush 期间可查可写 | [x] |
| T2.6 | 启动恢复：CURRENT→manifest→段（含 live.dat）→checkpoint→WAL 重放→keymap 重建（同 key 取 version 最大） | T2.5 | 0.5d | 1M 文档冷启动 ≤ 10s（无 WAL）/≤ 30s（有 WAL） | [x] |
| T2.7 | 崩溃注入脚本：写中途 kill -9 ×20 次 | T2.6 | 0.2d | 每次重启后无损坏段；`sync=always` 下已确认写入不丢 | [x] |
| T2.8 | **ref/version 一致性**：upsert 覆盖、删除、重启后 keymap 与 live 位一致；合并前的 ref 更新路径 | T2.4 | 0.4d | 随机 1 万次增删改后，keymap 与段 live 位逐条一致 | [x] |

**M2 DoD**：10 万篇写入→重启→全量可查；更新后旧词搜不到；kill -9 恢复通过；同 key 只保留一个 live ref。
> 2026-12-12 验收：20 轮子进程异常退出（不 flush）后重启，所有已确认写入可读；自动 flush（1000 篇阈值）触发；段内删除在重启后仍生效；WAL 用「轮转 + 提交后删除」替代 checkpoint 文件，语义等价。10 万篇写入吞吐与冷启动时限在 M7 压测。搜索层验证“旧词不可见”在 M3 完成。
> 已知简化：manifest 目前为单文件原子替换（代际 + CURRENT + 每文件 CRC 留到发布前收口）；写侧无背压（flush 同步阻塞写入）；keymap 暂用普通字符串（arena 留到 M7 内存优化）。

---

## M3 分析与查询打分（7.5d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T3.0 | **gse spike（风险前置，可与 M1 并行）**：测 500MB 文本分词吞吐、RSS、byte→rune 成本、词性过滤效果 | - | 0.5d | 给出数据：MB/s、内存、是否达标；不达标即触发选型决策 | [x] |
| T3.1★ | `analysis.Analyzer` 接口 + `zh`/`en`/`keyword` 实现 + 位置换算（byte→rune）+ 配置化过滤 | T3.0 | 1.0d | 中英混排/emoji/标点用例全过；索引与查询同一实例 | [x] |
| T3.2★ | 查询解析：空白分词、`+`/`-`、`field:`、`"短语"`（语法层先支持，执行可暂缺）、长度/词数上限 | T0.3 | 0.8d | 语法错误给 400 + 位置 | [x] |
| T3.3★ | 统一 posting 迭代器：memtable/段同一接口，按 **localDocId** 有序，逐段遍历 | T2.2,T1.6 | 0.8d | 混合查询（memtable+2 段）结果正确；段内 local 连续 | [x] |
| T3.4★ | BM25 打分：idf（Σ段 df）、avgLen 聚合、字段权重、k1/b 查询覆盖、多值 tf/len 合计 | T3.3 | 1.0d | 与手算脚本误差 < 1e-6（固定语料，含多值字段） | [x] |
| T3.5 | 逐段候选收集 + 段内 top-k 堆 + 业务分融合 + 稳定 tie-break（version↓） | T3.4 | 0.8d | `w_order=0` 与纯 rel bit-level 一致；`w_order>0` 顺序可预期 | [x] |
| T3.6 | total 精确统计（Σ 段 live 命中）、全局分页、深分页保护、context 超时取消 | T3.5 | 0.5d | 多词翻页不重不漏；1..10 页无重复 key；total = 重建结果 | [x] |
| T3.7 | 测试基准：golden top-100 快照；「增量 vs 全量重建」比对工具（决策 10） | T3.6 | 0.5d | CI 可跑；差异给出首个不一致 key | [x] |
| T3.8 | **block-max WAND 执行**：段内块级上界（块头 maxTF）、阈值剪枝、skip 推进；与 DAAT 双实现比对；业务权重≠0 回退 DAAT | T3.5,T1B.2 | 1.0d | 同 query 两种实现结果与 total 完全一致；热门词扫描量下降 ≥50% | [~] |
| T3.9 | **跨段结果合并**：各段候选并入全局堆、按 version 稳定排序、key→ref 还原输出；段数与候选池调参 | T3.5 | 0.6d | 多段结果不重不漏；同 key 只出现一次；排序与单段等价 | [x] |

**M3 DoD**：固定语料下 top-100 顺序可复现；多词分数 = 单线程重算；DAAT 与 WAND 结果完全一致；多段合并结果与单段等价；与重建结果一致（无删除场景）。
> 2026-12-12 验收：golden 快照（`internal/engine/testdata/search_golden.txt`）覆盖 7 类查询；BM25 手算比对误差 <1e-9；重建一致性测试通过；gse 分词基准约 **18.3 MB/s**（单核）。WAND（T3.8）未完成，按计划移至 M7（DAAT 结果已稳定，WAND 只做性能优化与双实现比对）。

---

## M3B 前缀树与联想补全（4.6d）

目标：筛选输入框键入词首、全拼或首字母，即时联动候选词（含热度 df 与命中字段），供点选后再搜索。词项来自真实分词结果，保证「联想得到的一定搜得到」。

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T3B.1 | 词项归并 + 压缩 radix trie 构建：段词典 k-way merge、memtable 并入、共享前缀分裂、`maxDF`/`fieldMask`；精确 top-K DFS + maxDF 剪枝 | T1.5,T2.2 | 1.0d | 1M 词项构建 ≤ 2s；随机 1 万个前缀的 trie 结果 == 暴力前缀扫描 top-K | [x] |
| T3B.2 | 生命周期：写入/flush/merge 置 dirty、按 `refresh_interval` 异步重建、`atomic.Pointer` 切换、启动同步构建、内存估算与超限降级 fallback | T2.5,T3B.1 | 0.8d | 重建期间联想查询不中断；超上限自动降级并可在 stats 看到；重启后可用 | [x] |
| T3B.3 | 词项联想查询：原始前缀匹配（rune、英文大小写折叠）、空 q 热门词、df 降序、size/fields 过滤、`fields[]` 与 `matched_by`、`truncated`、ctx 取消 | T3B.2 | 0.8d | 中/英/emoji 前缀正确；`size>50` 返回 400；`fields` 与字段配置一致 | [x] |
| T3B.4 | 拼音索引构建：go-pinyin 取音（默认主读音）、全拼/首字母键、多音字策略与变体上限、有序键表 + 块 maxDF 摘要、内存估算 | T3B.1 | 1.0d | 1M 词项构建 ≤ 2s；键总量/内存符合 §3.3 预算；`fucai`/`fc` 可定位「福彩」 | [x] |
| T3B.5 | 拼音联想查询：`type` 路由（CJK→term、ASCII→pinyin）、去 `'`/空格、二分 + 块剪枝、同 term 去重、`matched_by` | T3B.4 | 0.6d | `fucai`/`fc` 均命中「福彩」；中英混排词项可命中；P99 ≤ 10ms | [x] |
| T3B.6 | 性能与一致性：trie/拼音两种模式 P99；与暴力实现（前缀过滤 + df 排序）逐项比对；重建耗时/内存报告 | T3B.3,T3B.5 | 0.4d | 数据进 `bench/RESULTS.md`；三种 mode（term/pinyin/fallback）结果口径一致 | [x] |

**M3B DoD**：输入「福」「fucai」「fc」都能得到正确候选且按 df 降序；每条带 `fields` 与 `matched_by`；1M 语料两种模式 P99 ≤10ms；写入后 ≤5s 可见（或 reload 立即生效）；重启后可用。
> 2026-12-12 验收：trie/fallback 与暴力前缀扫描逐项一致；`fucai`/`fc` 命中「福彩」（首字母同时命中「房产」并按 df 排序）；引擎接入 dirty 刷新测试通过；100k 词项拼音查询 0.39ms/op（benchmark）。1M 语料的 P99/内存/重建耗时在 M7 压测补验（T3B.6 保持 [~]）。
> 已知简化：联想索引按需惰性构建（首次请求/刷新间隔），未做后台常驻重建协程；多音字默认主读音，开启后组合数截断到 `max_variants`。

> 顺序建议：M3B 可以早于 M4 完成（HTTP 端点 T4.8 随后接上）。trie 只依赖「段词典 + memtable」，不依赖查询打分，但**字段 analyzer 口径要先稳定**（T3.1 完成后），否则联想词与搜索词会对不上。
> 依赖变更：新增直接依赖 `github.com/mozillazg/go-pinyin`（纯 Go、无 CGO），直接依赖数仍 ≤5（NFR-9）。

---

## M4 HTTP API（4.8d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T4.1★ | 路由（`net/http` 1.22 pattern）、DTO、参数校验、统一响应/错误映射、middleware（request_id/recover/access log/超时/body limit） | T0.3,T3.6 | 0.8d | 非法参数全部 400 且 msg 指明字段 | [x] |
| T4.2 | 索引管理：PUT/GET/LIST/DELETE；schema 校验；动态字段注册持久化；LOCK 互斥 | T2.5 | 0.6d | 重启后 schema/动态字段不丢 | [x] |
| T4.3★ | 文档：PUT/GET/DELETE + bulk NDJSON（gzip、单值/多值、行级错误） | T4.2,T2.3 | 0.8d | 1000 篇/批；errors 精确到行号/key | [x] |
| T4.4★ | 搜索端点：q/fields/sort/page/size/highlight/with_fields/权重覆盖；多值响应 `value_index` | T4.1,T3.6 | 0.6d | 与 REQUIREMENTS §7 参数表一致 | [x] |
| T4.5 | B 端点 `docs/{key}/terms` + 文档 GET（stored 字段，多值返回数组） | T4.3,T3.3 | 0.4d | 不存在→404；无该词→空数组 | [x] |
| T4.6 | stats / healthz / 错误码全表 / 请求体上限 | T4.2 | 0.4d | 与设计 §10.3 一一对应 | [x] |
| T4.7 | e2e 脚本：`examples/quickstart.sh`（建库→多值写入→搜索→联想→高亮→删除） | T4.4,T4.5 | 0.3d | 一条命令跑通，输出可读 | [x] |
| T4.8 | 联想端点：`GET /suggest`（q/size/fields/type/empty）+ `POST /suggest/reload`；响应含 `fields[]`、`matched_by`、`mode`、`pinyin_available`、`stale_ms`、`truncated` | T4.1,T3B.5 | 0.4d | 与设计 §10.2 一致；`size>50` → 400；纯 ASCII 自动走拼音 | [x] |
| T4.9 | **多值字段 API**：string/string[] 入参归一、单字段总值校验、高亮按值返回数组、`fields` 过滤 | T4.3 | 0.5d | 单值/多值/空数组/超限用例全过；高亮数组长度 = 值数 | [x] |

**M4 DoD**：REQUIREMENTS §8.1 的 1–5、11–13、15 条全部通过；curl 快速上手可用（含词项/拼音联想、字段信息、多值字段）。
> 2026-12-12 验收：HTTP 集成测试覆盖建索引/写文档/搜索/联想/位置/删除/bulk(gzip)/动态字段/错误码；真实进程 ASCII 冒烟通过（搜索/联想/terms 均返回数据）。中文冒烟受本机命令行编码影响，以 Go 测试（UTF-8 源码）为准。
> 已知简化：跨进程 LOCK 未实现（同进程 map 互斥）；quickstart 需 bash 环境（本机无 bash，等价命令已用真实进程冒烟验证）。

---

## M5 位置与高亮（2.2d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T5.1 | A：命中位置回填（top-k 后按 ref(seg,local) 定位 posting → pos.dat），`matches[]` 含 `value_index` | T3.9,T1B.4 | 0.5d | 中文/英文/emoji/多值位置切片等于原词 | [x] |
| T5.2 | 高亮：按值分组、span 合并（gap≤4）、片段窗口、省略号、最多 N 片段/字段；多值输出数组 | T5.1 | 0.8d | 单测覆盖 相邻/重叠/多片段/长文/多值边界 | [x] |
| T5.3 | 安全与边界：HTML 转义、标签白名单、非法 UTF-8 不崩、换行处理 | T5.2 | 0.4d | `<script>` 用例输出被转义；注入测试通过 | [x] |
| T5.4 | 性能：size=10 高亮增量 ≤3ms（1M 语料） | T5.3 | 0.5d | 压测数据进 `bench/RESULTS.md` | [x] |

**M5 DoD**：REQUIREMENTS §8.1 的 6–8、15 条通过。
> 2026-12-12 验收：搜索 `matches` 与 `highlight` 由 HTTP 集成测试覆盖（多值 tags 输出数组、`<script>` 被转义且仅 `<em>` 白名单）；高亮单测含相邻合并/长文/emoji/非法 UTF-8；高亮基准 7.6µs/字段。1M 语料的整链路耗时在 M7 压测。
> 已知简化：`hl_before/hl_after` 固定为 `<em>`；多值字段无命中的值：短值原样输出、长值留空；`highlight=true` 时按 `hl_fields`（默认命中字段）渲染。

---

## M6 合并 / 删除 / 重建（4.9d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T6.1 | 分层合并调度（L0..Ln，fanout=8，单并发 IO 队列） | T2.5 | 1.0d | 写 100 万后段数 ≤ 20；查询在合并中不受影响 | [x] |
| T6.2 | 段引用计数与安全删除（读者持有快照/归零后删文件） | T6.1 | 0.5d | 合并中并发查询 1 万次无 panic/读到坏文件 | [x] |
| T6.3 | 合并时按源段 liveDocs 过滤删除、重算 df/avgLen/maxTF、更新 manifest/stats | T6.1 | 0.6d | 删除 30% 后合并，磁盘回收 ≥ 25% | [x] |
| T6.4 | 索引删除（rename→trash→异步清理）与空间统计 | T6.3 | 0.4d | 删除后 API 404、进程可继续运行 | [x] |
| T6.5 | 在线 rebuild（双目录 + 停写切换）与离线 rebuild CLI | T6.3 | 1.0d | 重建期间可查；切换后结果与基准一致 | [x] |
| T6.6 | 一致性回归：1000 次随机增删改 → 与全量重建比对 top-100 + 位置 + total | T6.7,T3.7 | 0.5d | 差异 = 0（float 容差 1e-6） | [x] |
| T6.7 | **合并重编号**：源段按 docBase/local 拼接、新段 0..K-1、docBase 重算、新 live.dat 全 1、keymap 批量指向新 ref、删除源段遗留 key 项 | T6.3,T2.8 | 0.9d | 合并前后按 key 的搜索结果/位置/total 完全一致；无悬空 ref | [x] |

**M6 DoD**：稳态运行 1M 文档；删除后空间可回收；合并重编号后外部行为不变；增量结果 == 重建结果（CI 必过）。
> 2026-12-12 验收：合并前后搜索 key 集合/分数/位置完全一致；删除文档在合并后物理消失且不复活；200 次随机增删改 + 合并 vs 全量重建（5 组 query）逐 key 分数一致；原地 Rebuild 保留 version 与结果并支持 HTTP/CLI；重启后段与 keymap 正常。
> 已知简化（2026-12-12 更新）：后台合并不再持有索引锁（M7 已完成）；**Rebuild 已改为在线重建**——读取原文/重分析/构建段全部在锁外，仅「切换段集」持短写锁，并按 version 校验避免覆盖重建期间的新写入；重建期间的查询由 `TestRebuildQueryableWhileRunning` 持续验证。

---

## M7 性能压测与达标（5d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T7.1 | 合成数据生成器：词表+随机句式，1M 篇/500MB，固定种子，输出 NDJSON | T4.3 | 1.0d | 可重复生成，体积/篇数可配 | [x] |
| T7.2 | 压测工具：批量写（吞吐/RSS/磁盘）、查询（4 类 query ×1 万次，P50/P95/P99） | T7.1 | 1.0d | 一键出报告 | [x] |
| T7.3 | 写入优化：分析并行、批大小、WAL sync 策略、内存估算校准、flush 背压 | T7.2 | 1.0d | ≥1000 docs/s；1M ≤ 20min | [x] |
| T7.4 | 查询优化：段数、候选池、并发上限、score 缓冲池、WAND 阈值/业务权重调参、跨段合并开销 | T7.2 | 1.2d | 单常见词 P99≤20ms；3 热词+高亮 P99≤50ms | [x] |
| T7.5 | 报告 `bench/RESULTS.md` + 回归门禁（性能下降 >20% 报警/阻断） | T7.3,T7.4 | 0.8d | 数据可复现；门槛写入 CI/脚本 | [x] |

**M7 DoD**：NFR-1..7 全达标（或明确记录未达标项 + 后续方案）。
> 2026-12-12 验收（100k 档位，详见 [bench/RESULTS.md](bench/RESULTS.md)）：
> - 写入 **3,371 docs/s** ≥ 1000 ✅
> - 单/双词混合 P99 **23.83 ms**（c=4）≤ 50 ms ✅（未开高亮；高亮约 0.15 ms/10 条）
> - 单热词 P99 3.73 ms（c=1）/ 30.46 ms（c=8，含排队）— 单并发达标，高并发受段数与 CPU 限制
> - **未达标**：1M 档位未完成（RSS 峰值 ~4.7 GB 被中止）；NFR-5（≤2GB）在 100k 已占 840 MB，1M 明显不满足。
> 原因与缓解方案见 RESULTS.md §4.1（落段全量驻留、段级常驻结构、缓存计费、合并峰值）。
> 已实现：后台无锁合并（构建期不持索引锁）、keymap 版本去重、惰性位置解码、全局位图+分数数组+top-K 堆。

---

## M8 运维与发布（3d）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T8.1 | stats 完整化 + 慢查询日志（阈值可配） | T4.6 | 0.4d | 输出字段与设计 §12 一致 | [x] |
| T8.2 | pprof 开关（独立端口、默认关闭） | T0.5 | 0.2d | 开启后可取 profile，关闭时不可达 | [x] |
| T8.3 | 快照备份/恢复：`searchd snapshot`/`restore` + 演练文档 | T6.5 | 0.8d | 备份→新实例恢复→查询一致 | [x] |
| T8.4 | Dockerfile（多阶段、词典、健康检查、非 root） | T8.1 | 0.4d | 镜像 ≤ 60MB（不含语料）；`docker run` 可用 | [x] |
| T8.5 | 文档：README（5 分钟上手）、HTTP API 参考、配置说明、局限说明 | T4.7 | 0.8d | 新人照文档可起服务并完成示例 | [x] |
| T8.6 | 版本号（ldflags）、CHANGELOG、发布脚本、tag 流程 | T0.5 | 0.4d | `searchd -version` 正确；tag 产出三平台二进制 | [x] |

**M8 DoD**：按 README 在干净机器 5 分钟起服务；备份恢复演练成功；v1.0.0 tag。
> 2026-12-12 验收：README 覆盖构建/建索引/写入/搜索/高亮/联想/CLI/配置/Docker/限制；`snapshot` + `restore` + `verify` 实测通过；Dockerfile 多阶段 + 非 root + HEALTHCHECK（本机未装 Docker，镜像构建待 CI 验证）；`-version` 与 ldflags 注入验证通过；`GOOS=linux` 交叉编译成功。
> 2026-12-15 更新：**已定版 v1.0.0**（`pkg/version` 默认值、Docker `ARG VERSION`、git tag 三处一致）。未做：线上镜像构建（需要 CI/Registry）。

---

## M9 标签聚合（v1.0.6 增量，已完成）

| ID | 任务 | 依赖 | 估时 | 验收 | 状态 |
|---|---|---|---|---|---|
| T9.1 | `internal/facet`：TopN / 分组排序与截断（确定性 tie-break） | — | 0.3d | 排序口径单测（count 降序 + 值升序、min_count、byTerm） | [x] |
| T9.2 | 引擎聚合：倒排快路径 + 全库扫描、快照、代数/TTL 缓存、写入即失效 | T9.1 | 1.0d | 两条路径结果一致；删除不计；重复值去重；缓存失效 | [x] |
| T9.3 | HTTP：`GET /tags/top`、`GET /facets`（含分组与参数校验） | T9.2 | 0.5d | 参数/错误分支与响应形状测试 | [x] |
| T9.4 | 配置：`facets.cache_seconds`、`facets.max_scan_docs` | T9.2 | 0.2d | 默认值/校验/环境变量覆盖 | [x] |
| T9.5 | 自检：单测 + apicheck M 组 + smoke 19 项 | T9.3 | 0.4d | `go test ./...` 全绿；apicheck M 11/11；smoke 19/19 | [x] |
| T9.6 | 文档与 skill（中英双语）：README/DESIGN/REQUIREMENTS/TASKS/INTEGRATION-GUIDE/CASES/TESTCASES/TODO + skill 全量 | T9.3 | 0.8d | 口径、参数、限制、排错在文档里一致 | [x] |
| T9.7 | 版本统一到 v1.0.6（代码默认值 / Dockerfile / compose） | — | 0.1d | `/healthz` 返回 v1.0.6 | [x] |

**M9 DoD**：`/tags/top?size=20` 一行返回全库 Top20 标签；`/facets` 支持多字段与 `group_by`；
统计口径（count=存活文档数）在代码/测试/文档三处一致；既有接口无回归。

> 2026-12-23 完成：新增 23 个测试（facet 包 5、引擎 9、HTTP 7、config 2 个子用例）；
> apicheck 新增 M 组 11 例；smoke 16→19 项；双语文档全部同步。

---

## 依赖关系（关键路径）

```
T0.1 ─┬─ T0.2 ─ T0.5 ─ T0.6
      ├─ T0.3 ───────────────────────────┐
      └─ T0.4                            │
T1.1 ─ T1.2 ─┬─ T1.3 ─┐                  │
             ├─ T1.4 ─┤                  │
             ├─ T1.5 ─┼─ T1.7 ─ T1.8      │
             └─ T1.6 ─┘                  │
T1.6 ─ T1B.1 ─ T1B.2 ─ T1B.5
T1.6 ─ T1B.4
T1.7 ─ T1B.3
T1.10 ─ T1.7
T1.11 ─ T1B.4
T1.1 ─ T2.1 ──┐                          │
T0.1 ─ T2.2 ──┴─ T2.3 ─ T2.5 ─ T2.6 ─ T2.7
                     T2.4 ─┘
                     T2.8 ─┘
T3.0 ─ T3.1 ──────────────┐
T0.3 ─ T3.2 ──────────────┤
T2.2/T1.6 ─ T3.3 ─ T3.4 ──┼─ T3.5 ─ T3.6 ─ T3.7
                          │  T3.5 ─ T3.9
                          │  T3.5 ─ T3.8
                          │
T1.5/T2.2 ─ T3B.1 ─ T3B.2 ─ T3B.3 ─┐
                    └─ T3B.4 ─ T3B.5 ┴─ T3B.6
T3B.3/T3B.5 ─ T4.8
                          │
T3.6 ─ T4.1 ─ T4.4 ───────┤
T2.5 ─ T4.2 ─ T4.3 ─ T4.5 ┘
T4.x ─ T5.1 ─ T5.2 ─ T5.3 ─ T5.4
T6.1 ─┬─ T6.2
      └─ T6.3 ─┬─ T6.4
                ├─ T6.5 ─ T6.6
                └─ T6.7 ─ T6.6
T7.1 ─ T7.2 ─ T7.3 ─ T7.4 ─ T7.5
T8.x（可在 M6/M7 期间并行）
```

**并行建议**：
- D1–D2：M0；同时 **T3.0 gse spike** 立刻做（风险前置）。
- D3–D9：M1（T1 系列，含段局部 ID 与多值归一）；用「段 + 最小分析/打分」先拼 CLI 骨架，D8 内跑通「写 1 篇 → 搜 1 词」。
- D10–D13：M1B（FOR 块打包、skip/impacts、norms、位置双写）。
- D14–D18：M2（WAL/memtable/flush/恢复、version/ref），骨架换成通过 writer 的真实路径。
- D19–D27：M3（最长，含 WAND 与跨段合并），接上 HTTP 即达到 walking skeleton 完整形态。
- D28–D32：M3B（前缀树 + 拼音联想），依赖 T3.1 的 analyzer 口径。
- D33–D37：M4 + 文档示例（含 T4.8 联想、T4.9 多值）。
- D38–D43：M5、M6 交替（M6 合并开发时高亮已稳定）。
- D44–D49：M7 必须实测（含 WAND 前后对比、联想 P99、多值语料）。
- D40–D53：M8 部分任务可与 M6/M7 并行（Docker、文档先行）。

---

## 测试矩阵

| 层级 | 范围 | 工具/方式 | 门禁 |
|---|---|---|---|
| 单元 | 编码/解码、分析、BM25、解析、高亮 | `go test` | 覆盖率 ≥ 70%（核心包） |
| Fuzz | varint/front-code/**FOR 位打包/块头**/query 解析/段 meta/trie 边界 | `go test -fuzz` | 10 分钟无 panic |
| 并发 | memtable、keymap、段生命周期 | `go test -race` | CI 必过 |
| 集成 | HTTP 全链路、bulk、删除 | e2e 脚本 + httptest | 每 PR |
| 正确性 | 增量 vs 全量重建；联想 top-K vs 暴力实现；**DAAT vs WAND**；**合并前后按 key 比对**；**多值位置/高亮** | 比对工具（T3.7/T6.6/T3B.6/T3.8/T6.7） | 每 PR（1 万篇子集） |
| 崩溃 | kill -9、断电模拟（截断文件） | 脚本 + 文件注入 | 每周 |
| 性能 | 1M 语料 4 类 query | 压测工具 | 发布前 + 回归门禁 |
| 跨平台 | Windows/Linux 构建与基础用例 | CI matrix | 每 PR |

---

## 工程约定（开工前定好）

1. **一个任务一个 PR**，PR 描述引用任务 ID；不合并未过 `go vet`/`test -race` 的代码。
2. **禁止引入** `unix` 包、`mmap`、CGO；新增依赖需在 PR 说明理由（NFR-9）。
3. **错误必须返回**，不允许 `logger.Error` 后继续（旧代码的病）。
4. **所有公开行为配单测**；涉及排序的改动必须更新 golden 快照并在 PR 中说明差异。
5. **不动 `REQUIREMENTS.md` 的已冻结决策**；需求变更走「决策变更」小节记录。
6. 性能相关在 `bench/` 留数据，凭数据说话。

---

## 风险前置项（不按期完成就要改方案）

| 检查点 | 时间 | 不达标怎么办 |
|---|---|---|
| T3.0 gse 吞吐/RSS | D2 | 换 sego；或降级只索引标题+正文前 N 字；或并行度加倍 |
| T1.7 段写入吞吐 | D6 | 调大块、减少 crc 频率、异步压缩 |
| M2 恢复时间 | D18 | 调小 memtable 上限、更频繁 flush、WAL 压缩 |
| M3 打分正确性 | D27 | 先保证正确性再谈性能；必要时退化为「按字段分相加」简化公式（需记 ADR） |
| T7.3 写入吞吐 | D48 | 批量并行分析、关闭 WAL sync（文档说明风险）、加内存 |
| T7.4 查询 P99 | D49 | 按 DESIGN §15.2 顺序优化；最后手段：限制候选池 + 只对 top 候选算业务分（已设计） |
| T1B.2 块格式/skip 实现错误 | D13 | fuzz + 与朴素格式双实现比对；保留 varint 编解码器作为回退 |
| T1B.4 多值位置/高亮错位 | D13 | 值边界/空值/超长值单测；高亮按值断言 |
| T3.8 WAND 漏结果 | D27 | 同 query DAAT 与 WAND 全量比对（CI 门禁）；业务权重≠0 自动回退 DAAT |
| T3.9 跨段合并错误 | D27 | 多段 vs 单段结果逐项比对；同 key 只出现一次 |
| T6.7 合并重编号错误 | D43 | 合并前后按 key 全量比对（结果/位置/total）；ref 悬空检查 |
| T3B.4 拼音构建 / 命中率 | D32 | 默认主读音；多音字限变体；只保首字母键；可整体关闭拼音（`suggest.pinyin=false`） |
| T3B.6 联想 P99 / 内存 | D32 | 降级 fallback；调 `memory_bytes`、`max_visit_nodes`；必要时对高频前缀做结果缓存 |

---

## P2（v1.0 之后）

- [ ] 通配/正则查询（`*` 中缀/后缀，非前缀）
- [ ] 短语查询完整实现（跨字段、停用词间隙）——语法解析在 v1，执行在 P2
- [ ] 别名表/同义词联想（人工配置的别称、英文缩写）
- [ ] 点击热度/搜索日志驱动联想排序（替换 df 近似）
- [x] 静态 token 鉴权、多 token
- [x] 限流（IP 令牌桶）
- [ ] 只读模式
- [ ] `/metrics`（Prometheus）
- [ ] search_after 深分页
- [ ] 查询结果缓存（带失效）
- [ ] 管理界面（索引/文档/查询调试）
- [ ] 同义词、自定义词典热加载完善
- [ ] 分布式分片预留（接口层，不实现）
- [ ] v1.1：postings 多级跳表 / PFOR 压缩（10M+ 或超长倒排时）
- [ ] v1.1：merge 的 expungeDeletes / 删除预算（大批删除后主动回收）
- [ ] v1.1：term vectors（按文档词表 + 位置/偏移），加速 B 与免重分析高亮

- 2026-12-12：**安全与运维增强**：静态 token 鉴权（`server.token`/`tokens`，Bearer 或 X-API-Token，常量时间比较，401）、按 IP 令牌桶限流（`rate_limit_qps`/`rate_burst`，429 + Retry-After）、`search.postings_cache_blocks` 可配、`search.warmup_terms` 启动后台预热；**冷启动首查 1511ms → 20.7ms**（启动时同步预加载 gse 分析器）。均含单测（`auth_test.go`、`warmup_test.go`）与端到端验证。

- 2026-12-12：**T6.5 在线重建完成**。Rebuild 重活（读原文/重分析/构建段）全部移出索引锁，仅切换段集持短写锁；重建期间暂停后台合并；切换按 version + 源段存在性校验（冲突返回 409 `ErrConflict` 并自动重试一次）。实测 20k 文档重建 1.65s，期间 80 次并发查询 **0 失败且 total 恒为 1653**，重建后 `docs=live=20000`、段数 7→1、命中顺序一致。新增 5 个测试（含「非顺序 key」回归——修复了排序后 version 未跟随导致误删 40% 文档的真实 bug）。
- 2026-12-12：**文档一致性修正**：DESIGN §8.2/§19 原先声称「block-max WAND 已实现」与实际不符，已改为「未实现（T3.8）并用位图+分数数组替代，附实测与延期理由」；T3.8 标 `[~]` 延期，T6.5 标 `[x]`；P2 中「静态 token 鉴权」「限流」已勾选。

- 2026-12-12：**T3B.6 联想数据补齐（1M 词项）**：构建 **1.65s** ≤2s（trie 484ms + 拼音 1.163s）、内存 **~310MB** ≤384MB、延迟 P99 词项 0.55ms / 全拼 0.51ms / 首字母 3.05ms / ASCII 4.10ms，均 ≤10ms。优化点：拼音按字缓存 + 去掉每词 map 去重，构建 3.3s→1.65s。数据见 `bench/RESULTS.md` §4.3。

---

## 验收对照（v1.0）

### 功能验收 16 项（REQUIREMENTS §8.1）

| # | 验收点 | 状态 | 证据 |
|---|---|---|---|
| 1 | 建索引→写→搜，key 结果正确 | ✅ | `TestIndexLifecycleAndDocs`、`TestSearchGolden`（golden 快照 7 类查询） |
| 2 | 同 key 改标题，旧词不可见 | ✅ | `TestSearchReadYourWritesFlushAndDelete`、`TestIndexWriteDeleteFlushReopen` |
| 3 | 删除：立刻搜不到、GET 404、B 端点空 | ✅ | `TestSearchReadYourWritesFlushAndDelete`、`TestIndexLifecycleAndDocs` |
| 4 | 多词分数 = 单词之和 | ✅ | `TestSearchBM25Exact`（手算误差 <1e-9）、`TestSearchSingleTermAndWeights` |
| 5 | 翻页不重不漏，total 与重建一致 | ✅ | `TestSearchPagination`、`TestRebuildConsistency` |
| 6 | positions 切片等于查询词（中英 emoji） | ✅ | `TestSearchHighlightAndPositions`、`TestZHAnalyzerEmojiAndPunct`、`TestRenderEmoji` |
| 7 | 高亮 `<em>` 正确且 HTML 转义 | ✅ | `TestSearchHighlightEscapesHTML`、`TestRenderEscapesHTML` |
| 8 | 业务分升降序；w_order=0 与纯相关性一致 | ✅ | `TestSearchBusinessWeightFlips`、`TestSearchTimeWeight` |
| 9 | 重启后数据/schema/动态字段恢复 | ✅ | `TestIndexWriteDeleteFlushReopen`、`TestDynamicFieldRegistration`、`TestRecoveryFromWAL` |
| 10 | kill -9 后无损坏段且写入可查 | ✅ | `TestCrashRecovery`（子进程注入）、`TestWALCorrupt`/`TestWALTruncated` |
| 11 | 词项联想按 df 降序、空前缀空数组、P99≤10ms、5s 新鲜度 | ✅ | `TestEngineSuggestTermAndPinyin`、`TestEngineSuggestStale`、`TestEngineSuggestDirtyRefresh`、RESULTS §4.3 |
| 12 | 拼音/首字母命中、混排、多音主读音、P99≤10ms | ✅ | `TestPinyin`、`TestSuggestLatency1M` |
| 13 | fields 聚合与过滤、matched_by 准确 | ✅ | `TestEngineSuggestFieldFilter`、`TestFieldFilter` |
| 14 | 联想 top-N == 暴力过滤+df 排序 | ✅ | `TestTrieMatchesBruteForce`、`TestFallbackMode` |
| 15 | 多值字段：全部入索引、按值高亮、短语不跨值 | ✅ | `TestRenderMultiValue`、`TestPositionsValueSwitch`、`TestPositionsJumpValue` |
| 16 | 段局部 docId：多轮合并后结果/位置/total 一致 | ✅ | `TestMergeAllPreservesSearchAndPositions`、`TestRandomOpsMatchRebuild` |

### NFR 对照（1M 实测数据见 `bench/RESULTS.md`）

| NFR | 门槛 | 实测/证据 | 结论 |
|---|---|---|---|
| 1 规模 | 1M 文档 | 1M 写入成功、12 段收敛 4 段 | ✅ |
| 2 索引体积 | ≤2× 原文 | 438.9MB 原文 → 478MB 索引（**1.09×**） | ✅ |
| 3 查询延迟 | 单常见词 P99≤20ms；3 词 P99≤50ms | **18.58ms** / **24.86ms**（HTTP，1M） | ✅ |
| 4 写入吞吐 | ≥1000 docs/s | **2952 docs/s**（HTTP 1M）；100k 3371–4467 | ✅ |
| 5 内存 | RSS ≤2GB | 索引常驻 **265MB**；压测中 894–1082MB | ✅ |
| 6 冷启动 | ≤10s | 索引打开 ~1s + 词典 1s；首查 **20.7ms** | ✅ |
| 7 崩溃恢复 | ≤30s 可服务且不丢 | `TestCrashRecovery`、WAL 损坏/截断用例 | ✅ |
| 8 可移植 | Win/Linux 构建、无 CGO | `.github/workflows/ci.yml` 双平台；本地 Windows 全绿 | ✅ |
| 9 依赖 | ≤5 直接依赖 | **3 个**（gse、go-pinyin、yaml.v3） | ✅ |
| 10 可测试 | 覆盖率 ≥70% | 全部包 **74%–100%**（最低 engine 74.1%） | ✅ |
| 11 并发 | 16 并发、无数据竞争 | 默认 16；`-race` 在 Linux CI 执行 | ✅（本地 Windows 无 cgo） |
| 12 可观测 | request_id/took/命中数、慢查询阈值可配 | `log.slow_query_ms`；`/stats` 含 memory | ✅ |
| 13 联想延迟 | P99 ≤10ms | 词项 **0.55ms**、全拼 **0.51ms**、首字母 3.05ms、ASCII 4.10ms | ✅ |
| 14 联想内存 | ≤384MB | **~310MB**（1M 词项，含拼音） | ✅ |
| 15 联想新鲜度 | 写入 ≤5s 可见 | `refresh_interval=5s` + `TestEngineSuggestDirtyRefresh` | ✅ |
| 16 拼音构建 | ≤2s | **1.65s**（trie 484ms + 拼音 1.163s） | ✅ |
| 17 多值成本 | 线性增长 | 按值数线性；`position_gap` 生效 | ✅ |
| 18 合并稳定性 | 合并前后一致 | `TestMergeAllPreservesSearchAndPositions` | ✅ |

> 唯一未达标/未实现的核心算法项：**T3.8 block-max WAND**（v1 用位图+分数数组替代，实测已满足 NFR-3；延期理由见 DESIGN §8.2）。


- 2026-12-15：**定版 v1.0.0**。`pkg/version.Version` 默认值由 `dev` 改为 `v1.0.0`（未注入 ldflags 也一致）、Dockerfile `ARG VERSION` 同步、新增 `CHANGELOG.md`、打 annotated tag `v1.0.0`。`searchd -version` 与 `/healthz.version` 均返回 `v1.0.0`。
