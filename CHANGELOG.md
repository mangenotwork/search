# 变更记录

> 🌐 **中文** | [English](CHANGELOG.en.md)

## v1.0.6 — 2026-12-23

新增 **全库标签聚合 / TopN 标签 / facet / 分组统计**，用于分类页、标签云与侧边栏
「热门标签」：这类需求不再需要站点后端自己遍历文档或扫库汇总，searchd 直接返回统计结果。

### 新增接口

- `GET /v1/indices/{name}/tags/top`：全库标签 TopN。
  参数 `field`（默认 `auto_tags`）、`size`（默认 20，1..200）、`min_count`（默认 1）、
  `sort`（`count` 默认 / `term`）。响应含 `docs`、`total_terms`、`items[].{term,count,ratio}`、
  `order_by`、`source`、`partial`、`cache_hit`、`took_ms`。
- `GET /v1/indices/{name}/facets`：通用 facet 与分组统计。
  参数 `fields`（必填，最多 8 个）、`size`（每字段/每组默认 10，1..200）、`min_count`、
  `group_by`、`group_size`（默认 20，1..200）。无 `group_by` 返回 `facets` 对象；
  有 `group_by` 返回 `groups[]`（每组含 `value/count/facets`）与 `total_groups`。

**排序统计口径（写死，避免各站口径不一）**：

- `count` = **包含该值的存活文档数**（文档频率），不是词频/出现次数；同一文档重复值只算 1 次，
  已删文档不计入。
- `count` 降序，`count` 相同按值字典序升序（结果可复现）；`ratio = count/docs`
  （分组时组内 `ratio` 的分母是该组文档数）。
- `total_terms` / `total_groups` 是过滤后的候选总数，不受 `size` / `group_size` 截断影响。

### 引擎与配置

- 新增 `internal/facet`（纯函数：TopN / 分组排序与截断，确定性 tie-break）与
  `internal/engine/facet.go`（聚合实现）。
- 两条统计路径：字段 `indexed:true` 且无分组时走倒排快路径（按 term 的倒排列表 +
  live 位计数，`source=index`）；字段未进倒排或需要 `group_by` 共现时走全库原文扫描
  （`source=scan`，O(N)）。
- 聚合字段约束：必须 `analyzer:"keyword"`；无分组时需 `stored:true` 或已进倒排；
  分组时所有参与字段与分组字段都必须 `stored:true`。
- 结果缓存：新增 `facets.cache_seconds`（默认 30）与 `facets.max_scan_docs`（默认 0=不限）。
  缓存按「写入代数 + TTL」失效：任何 upsert/delete/rebuild 都会立即使旧结果作废；
  扫描被 `max_scan_docs` 截断时不缓存，并在响应标 `partial=true`。

### 测试与自检

- 新增 `internal/facet` 单测、引擎聚合单测（快路径/扫描路径一致、删除排除、重复值去重、
  分组、缓存失效、截断、校验）与 HTTP 接口测试（含缓存、URL 编码、400 分支）。
- `cmd/apicheck` 新增 **M. 标签聚合** 组（11 个用例，独立临时索引 `apicheck-facet`，跑完清理）。
- `skill/searchd/scripts/smoke.ps1` 增加 3 项标签聚合检查（原 16 项 → 共 **19 项**），
  临时索引的 `tags`/`category` 改为 `keyword`。

### 文档与 skill（中英双语同步）

- `skill/searchd`：`SKILL.md` 增加标签聚合心智模型、硬约束与验证项；
  `references/api.md` 新增 §3.5 聚合接口；`references/schema-and-analysis.md`、
  `recipes/blog-search.md`、`references/troubleshooting.md`、`references/ops-and-config.md`、
  `scripts/smoke.ps1` 同步更新。
- 仓库文档：`README.md`、`DESIGN.md`、`REQUIREMENTS.md`、`TASKS.md`、`docs/INTEGRATION-GUIDE.md`、
  `docs/CASES-ai-integration.md`、`docs/TESTCASES-it-articles.md`、`TODO_List.md`。

### 版本

- 代码默认版本、`Dockerfile`、`docker-compose.yml` 统一到 `v1.0.6`；
  `/healthz` 与根路径返回 `v1.0.6`。

### 兼容性

- 纯新增接口，不改变既有端点/响应；原有数据与配置无需迁移。
- 已把 `tags` 建成 `zh` 分析器的索引不能做聚合（会返回 400）：需要把标签/分类字段改为
  `keyword` 后重建（或另建 keyword 字段）。
- `auto_tags.index` 默认仍是 `false`：默认走 `source=scan`；需要倒排快路径时设 `true`
  并（对已有数据）跑一次 `tags/recompute` 或重建。

## v1.0.5 — 2026-12-17

新增 **AI 对接落地案例文档**：[docs/CASES-ai-integration.md](docs/CASES-ai-integration.md)

- 案例一：201 篇法律科普文章库 → 带联想/高亮/分页/版本筛选的 Web 阅读站
  （AI 先读完 12 份 skill 文件再动手；`live_docs=201` 对账；修了 XSS 与实体二次转义两处隐患）
- 案例二：15 篇体育文明史博客 → 从零建站 + 部署 searchd + bulk 导入 + 前端
  （`docs=15`；`q=举国体制` 命中 8；`q=世界杯` 命中 6；冒烟 16/16；附 build_blog.py / ingest.py / 一键启动脚本）
- 含：可复用提示词原文、部署形态、验证口径、AI 执行七步路径、接入检查清单、
  AI 常犯偏差与对策表、管理台三张截图用法、适用与不适用边界
- 15 张真实截图存放在 `docs/images/cases/`（等比 1100px + 调色板压缩，共约 1.7 MB）
- 入口：README §0「看真实案例」、对接指南开头、skill/README.md

### 新增：一键安装脚本（补齐 skill 的部署能力）

skill 原来只有"部署形态"的零散命令，没有安装/部署能力。本次补齐：

- `skill/searchd/scripts/install.ps1`（Windows）/ `install.sh`（Linux/macOS）：四种模式
  `go`（源码编译）/ `binary`（现成二进制）/ `docker` / `compose`，自动完成
  端口预检 → 目录准备 → 取二进制/镜像 → **生成 config.yaml** → 启动 → `/healthz` 自检 → 输出接入信息；
  支持 `-Port` / `-Bind` / `-WithToken`（随机 token）/ `-Force` / `-NoStart` / `-WaitSeconds`；
  端口上已有实例时识别并直接返回，不重复部署；失败时打印容器或进程日志尾部与常见原因。
- `skill/searchd/recipes/install-and-deploy.md`：AI 面向的部署配方（模式选择、参数表、脚本做了什么、
  生成配置逐项说明、部署后验证、手工三条路径、容器三约束、失败排查、升级/多实例/卸载）。
- SKILL.md 新增 §0.5「服务还没部署？」与决策树行；ops-and-config 修正 v1.0.2 起容器数据目录为
  `/opt/searchd/data`（原文档仍写 `/data`，且版本号过期）。

实测（Windows）：go 模式编译启动 → `/healthz` 200、写读文档含 `auto_tags`；binary 模式准备与重复执行（配置保留）；
  `-WithToken` 生成 token 后 `401/200/200`（无 token / Bearer / X-API-Token）、`/admin` 200；
  already-running 检测 exit 0；docker/compose 无 Docker 时给出明确失败与替代方案。
  `install.sh` 通过 bash 语法检查、`--help`、`--mode binary --no-start` 生成配置（本机无 Linux 环境，未做启动实测）。

### 中英双语文档（全部文档）

全部 22 份文档都提供英文版（同目录 `X.en.md`），中文仍是默认语言：

- 每份中文文档首行带切换条 `> 🌐 **中文** | [English](X.en.md)`；每份英文文档带 `> 🌐 [中文](X.md) | **English**`。
- `README.md` 顶部有英文文档入口（`README.en.md`），并新增 §9「文档（中英对照）」总表；
  `README.en.md` 同样带 §9 文档表与英文入口。
- 覆盖：README、REQUIREMENTS、DESIGN、TASKS、TODO_List、CHANGELOG、docs/INTEGRATION-GUIDE、
  docs/CASES-ai-integration、docs/TESTCASES-it-articles、bench/RESULTS，
  以及 skill 全部文件（SKILL、README、6 份 references、4 份 recipes）。
- 英文侧文档内链自动指向对应英文版（同文件不存在时才回落到中文原文件）。
- 翻译只处理叙述文字；代码块、命令、JSON/YAML、字段名、路径、URL、版本号、数字与截图逐字保留。
- `SKILL.md` 的 frontmatter `description` 追加英文说明，使英文提示词也能触发技能；SKILL.en.md 不带 frontmatter，
  避免被识别为第二个技能。

规模：中文 7506 行 / 英文 7530 行（成对 22 组，无缺失）。

### 版本号统一到 v1.0.5

整个项目的版本口径全部对齐到 `v1.0.5`（此前代码自报 v1.0.4、CHANGELOG 已写 v1.0.5，存在不一致）：

- 代码默认值：`pkg/version.Version = "v1.0.5"`（未注入 ldflags 时也自报该版本）
- 构建：`Dockerfile` 的 `ARG VERSION=v1.0.5`；`docker-compose.yml` 的镜像 tag 默认 `v1.0.5`
- 仓库门面：`README.md` 版本行
- 文档示例（都代表"当前服务输出"）：`docs/INTEGRATION-GUIDE.md` 的 healthz/文档版本、
  `docs/TESTCASES-it-articles.md` 的 healthz 与根路径回显、`docs/CASES-ai-integration.md` 的"当前版本"、
  `skill/searchd/SKILL.md` 的 healthz 期望值、`references/api.md` 的 healthz/根路径/管理台版本、
  `references/ops-and-config.md` 的 `-version` 输出、`recipes/install-and-deploy.md` 的 healthz 示例
- git tag `v1.0.5`

> 功能性表述（"v1.0.4 起自动标签""v1.0.2 起容器数据目录改为 /opt/searchd/data"）保留原版本号，
> 因为那是**功能引入的版本**，不是当前版本。案例截图里的 v1.0.1 同理（历史记录）。

## v1.0.4 — 2026-12-17

**新增自动提取与归类标签**：写入时自动从正文提取"最合理的几个标签"，写到派生字段。
可配置开关，**默认开启**。

### 新增

- **写入时自动打标**：`PUT/bulk` 写入后，`GET doc` 的 `fields` 里会多出 `auto_tags`
  （如 `["倒排","索引","检索"]`）。算法是 TF-IDF 变体：`tf 饱和 × idf × 标题加权(默认2x)`。
  - 跳过 `keyword` 字段（分类/状态/业务标签不参与），避免枚举值被当关键词。
  - **相邻汉字单字合并为二元词**（`泛`+`型`→`泛型`）：中文词典未收录时单字会被过滤，合并能把词救回来。
  - 降噪：停用词、单字、纯数字/符号过滤；要求本文词频 ≥ `min_tf`（默认 2，标题命中的词放宽为 1）。
  - **idf 用当前全库 df**（TTL 缓存 `df_cache_seconds`），因此标签随语料持续演进而变化。
- **三个接口**
  - `GET /v1/indices/{name}/docs/{key}/tags?size=N` 实时标签（每次都按当前语料算，不落盘）
  - `POST /v1/indices/{name}/tags/extract` 任意文本抽标签（文档未入库也能预估）
  - `POST /v1/indices/{name}/tags/recompute` 重算落盘标签（等价在线重建）
- **配置段 `auto_tags:`**：`enabled`（默认 true）、`size`（5）、`field`（auto_tags）、`index`（false）、
  `min_df`、`min_tf`、`title_fields`、`title_boost`、`min_runes`、`max_runes`、`stopwords`、`df_cache_seconds`。
- **`auto_tags.index` 默认 false**：只存储不检索，不占倒排、不影响检索与联想；
  设 true 后可用 `+auto_tags:词` 过滤（改后需 `tags/recompute` 让旧标签进倒排）。
- 非 `dynamic` 且未声明该字段的索引**跳过**自动打标，不擅自改 schema。

### 兼容

- 配置缺省时 `enabled: true`（按需求默认开启）。`auto_tags.enabled: false` 可完全关闭，
  行为回到 v1.0.3（不产生派生字段）。
- 重建（`rebuild`）与 `tags/recompute` 会按当前语料**重新抽取**标签，落盘标签因此可以刷新。
- 新包 `internal/autotag`（纯函数，可独立测试）；引擎侧 `internal/engine/autotag.go` 负责
  词频统计、df 快照缓存与派生字段注入。

### 测试

- `internal/autotag`：11 例（排序、过滤、小语料放宽、稳定排序、标题加权、高 df 降权、
  停用词合并、超长词、混合脚本、空输入、size 上限）。
- `internal/engine`：5 例（派生字段生成、关闭开关、标签随语料动态变化、`auto_tags.index` 过滤生效、重算后字段仍在且正文不变）。
- `internal/httpsvc`：4 例（实时标签接口、任意文本抽取、写入后派生字段可见、重算接口）。

### 文档

- README 新增「2.6 自动标签」+ 配置表 + API 表。
- 对接指南 §4.6「自动标签」：怎么算、为什么动态、三种取用方式、配置、如何开标签筛选、接入建议。
- skill 的 `api.md`（三个端点）、`ops-and-config.md`（配置段）、`schema-and-analysis.md`（派生字段说明）、
  `SKILL.md`（心智模型 + 决策树 + 硬约束第 11 条）同步。
- **README 结构调整**：把「用 AI Skill 快速接入」提到 **§0** 作为主打路径
  （三步接入 / 可说的话术 / AI 会产出什么 / 为什么敢用 / 两种接入方式对比），手工接入从 §1 开始。

## v1.0.3 — 2026-12-17

**支持自动处理正文里的 HTML**：写入时按字段配置把 HTML 清洗成纯文本，适配富文本/CMS/爬虫正文。

### 新增

- **字段级开关**：schema 新增 `"html": true`。该字段写入前自动清洗：
  - 删除 `<script>` / `<style>` 及其内容（脚本内容不会被搜到，也不会进摘要）
  - 删除 HTML 注释
  - 块级标签（`<p>`/`<div>`/`<br>`/`<h1>`/`<li>`…）替换为空格，内联标签（`<b>`/`<a>`/`<span>`…）直接删除
  - 解码常用实体（`&amp;` `&lt;` `&gt;` `&quot;` `&#39;` `&nbsp;` `&mdash;` 及 `&#123;`/`&#x4F60;` 数字实体）
  - 折叠连续空白（换行/制表/多空格 → 单空格）
  - 形如 `a < b`、`<3` 的非标签尖括号原样保留，避免误吞正文
- **全局开关**：`data.strip_html: true` 对所有可检索的非 `keyword` 字段生效（字段级优先）。
- **清洗发生在分析之前**：倒排、stored 原文、`matches` 位置、高亮片段全部基于纯文本，
  所以标签不会进倒排、高亮不会切到 `</p>` 中间、`GET doc` 返回干净文本。
- 新包 `internal/htmlstrip`：单次线性扫描的状态机，不引入 HTML 解析依赖。

### 兼容与默认

- **默认关闭**（`html` 缺省 false、`strip_html` 缺省 false），已有索引与写入行为不变。
- schema 的 `html` 字段用 `omitempty`，旧 manifest 可直接读入。
- 索引 manifest 里会记录 `html`，重建（`POST /rebuild`）沿用同一清洗规则；已清洗的纯文本二次清洗是幂等的。

### 测试

- `internal/htmlstrip`：24 个断言覆盖基本标签、script/style、注释、实体（含十进制/十六进制）、
  空白折叠、未闭合标签、真实整页 HTML、中文标点保留、无标签快速路径。
- `internal/engine`：字段级清洗、全局开关、默认不清洗、多值逐值清洗、重建后纯文本不变、
  正文词可搜到且脚本内容搜不到、位置基于纯文本。
- `internal/httpsvc`：schema `html` 属性透传与回读、写入后 `GET doc` 为纯文本、搜索命中行为、默认关闭。

### 文档

- README 新增「2.5 HTML 正文自动清洗」；配置表补 `data.strip_html`。
- 对接指南 §3.1 补 `html` 字段属性、§3.3 改写为「服务端可自动清洗 + 保留原文字段」。
- skill 的 schema/api/ops 参考同步。
- 顺带修正一处文档错误：`fields` 的值并非"总是数组"，实际是**单值字符串、多值数组**。

## v1.0.2 — 2026-12-17

小版本迭代：写入路径的 key 编码、Docker 数据目录规范、compose 部署、管理台主题、文档补项目介绍。

### 修复与增强

1. **写入路径支持编码后的 key，并支持含 `/` 的层级 key**
   - 文档路由改为 `{key...}` 通配：`PUT/GET/DELETE /v1/indices/{name}/docs/{key}` 支持 `2026/12/post-1` 这类 key。
   - 服务端按 Go 的路径语义**解码一次**后得到原始 key：中文、空格、`#`、`%` 都能正确写入与读取。
   - 空 key（`PUT /docs/`）明确返回 **400**（此前走通配会落到 key=""）。
   - B 端点（`/docs/{key}/terms`）保持单段 key，且**不会被通配路由抢走**（有专门测试锁定）。
   - 文档与 skill 明确：**编码仍由客户端负责**（`encodeURIComponent` / `url.PathEscape`）。

2. **Docker 数据目录规范化**
   - 数据目录从 `/data` 改为 **`/opt/searchd/data`**（`VOLUME`、`config.docker.yaml` 的 `data.path`、README 一致）。
   - 运行目录 `WORKDIR /opt/searchd`，配置仍在 `/etc/searchd/config.yaml`。

3. **新增 `docker-compose.yml`**
   - 一键 `docker compose up -d`；端口、镜像 tag、时区可用环境变量覆盖。
   - volume `searchd-data` → `/opt/searchd/data`；内置 healthcheck 与 `restart: unless-stopped`。
   - 注释里给出自定义配置挂载与资源限制的写法。

4. **管理台支持浅色主题**
   - 右上角「浅色 / 深色」切换按钮；选择持久化到 `localStorage`。
   - 首次打开跟随系统 `prefers-color-scheme`。
   - 全部硬编码颜色收进 CSS 变量，两套主题（深色/浅色）完整定义，高亮底色也做了区分。

5. **对接指南补充「这是什么」章节**
   - 在 §1 之前新增 §0：一句话定位、它是什么（12 项能力）、它不是什么（8 条边界）、何时该用/不该用。
   - 原 §2 里的「它不是什么」合并进 §0，避免重复。

### 测试

- 新增 `internal/httpsvc/dockey_test.go`：中文 key、空格、`%`、`#` 的编码还原；含 `/` 的层级 key 读写删；terms 路由不被通配抢占；空 key → 400。
- 新增 `TestAdminThemeSupport`：浅色变量、切换按钮、`prefers-color-scheme`、持久化键存在，且按钮被脚本绑定。
- 既有 88 条 `cmd/apicheck` 用例与 16 项 skill 冒烟脚本全部回归通过。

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
