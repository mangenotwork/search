# AI 对接落地案例

> 🌐 **中文** | [English](CASES-ai-integration.en.md)

> 两个真实案例：部署 searchd 后，把 [`skill/searchd/`](../skill/searchd/SKILL.md) 交给 AI 编码助手，
> 由它完成"建索引 → 后端代理 → 前端搜索页 → 验证"的全流程。
> 文中截图均来自实际对话与运行结果（当时项目版本 v1.0.1，当前 v1.0.6 接口向后兼容）。
>
> 用途：**照着复现**。你可以直接抄案例里的提示词、部署命令、验证口径。

---

## 目录

1. [案例一：201 篇法律科普文章库，做成可搜索的 Web 阅读站](#案例一201-篇法律科普文章库做成可搜索的-web-阅读站)
2. [案例二：15 篇体育文明史博客，站内搜索 + 联想](#案例二15-篇体育文明史博客站内搜索--联想)
3. [两个案例的共同路径（照着做）](#两个案例的共同路径照着做)
4. [接入清单（抄这份就够了）](#接入清单抄这份就够了)
5. [AI 常犯的偏差与对策](#ai-常犯的偏差与对策)
6. [运维收尾：管理台看什么](#运维收尾管理台看什么)
7. [适用与不适用](#适用与不适用)
8. [附：v1.0.6 之后，"全站标签 Top20"不再需要自己汇总](#附v106-之后全站标签-top20-不再需要自己汇总)

---

## 案例一：201 篇法律科普文章库，做成可搜索的 Web 阅读站

### 场景

本地有一批 Markdown 法律科普文章（201 篇，含"公众号版 / 小红书版"多个版本），
需要：能搜、能高亮、能联想、点开能读全文。

### 用户给 AI 的原话（可直接复用）

> 我本地起了 search 索引工具，地址是 127.0.0.1:18888；根据 `D:\go\src\github.com\mangenotwork\search\skill`
> 这个 skill 对接这个 search，写一个 web 项目，把文章 `C:\Users\Administrator\WorkBuddy\法律科普\文章`
> 全部建索引，我在这个 web 项目上就能直接搜索文章，搜索出来的文章点击就打开文章。

### AI 的执行顺序（关键：先读 skill，再动手）

截图里能看到 AI 的第一步不是写代码，而是**逐个读文件**：

```
skill/searchd/SKILL.md
skill/searchd/references/query-and-ranking.md
skill/searchd/references/schema-and-analysis.md
skill/searchd/references/suggest.md
skill/searchd/references/ops-and-config.md
skill/searchd/references/troubleshooting.md
skill/searchd/recipes/blog-search.md
skill/searchd/recipes/frontend-integration.md
skill/searchd/recipes/backend-sync.md
skill/searchd/scripts/smoke.ps1
skill/README.md
skill/searchd/references/api.md
```

然后才检索文章目录、建索引、写代码。

![AI 自主读取 skill 文件列表](images/cases/case1-1-ai-reads-skill.png)

> 这就是 skill 设计的目的：**把"准备工作"标准化，一次性完成**，而不是边写边问、
> 边错边改。AI 处理耗时 39 秒。

### 落地形态

| 项 | 结果 |
|---|---|
| searchd | `127.0.0.1:18888`，索引名 `legal`（201 篇） |
| Web 服务 | Node，`127.0.0.1:18080`；静态托管文章 + `/api/search`、`/api/suggest` 代理 |
| 索引字段 | `title`（权重 3.0，`zh`）、`content`（`zh`）、`version`（`keyword`，区分公众号版/小红书版） |
| 前端能力 | 联想下拉、关键词高亮、分页、版本筛选、点开读全文 |

高亮、联想都正常：

![搜索"税"的联想候选（税款 / 税费 / 税务总局 / 税率 / 税制 …）](images/cases/case1-2-suggest.png)

![搜索"增值税"命中 10 条，标题与摘要带高亮](images/cases/case1-3-search-highlight.png)

![点开命中文章进入阅读页，浏览器内渲染全文](images/cases/case1-4-article-reader.png)

更换查询词同样正常（"暴力犯罪"命中 2 条，摘要里多处高亮，带"1/1"分页）：

![换查询词后的命中与分页](images/cases/case1-5-search-second.png)

### 验证口径（AI 自己给出的，可照抄为验收标准）

- 服务健康：`searchd v1.0.1`，索引 **201 篇对齐**，`live_docs=201`
- 搜索"增值税"/"彩礼"命中正常，`<em>` 高亮正常，联想、版本过滤正常
- 路径越界、非法后缀、深分页、空查询**均有兜底**
- 高亮渲染**修正两处隐患**（实体二次转义、XSS 标签注入）
- 4 个 JS 文件语法检查全部通过

### 两个真实踩坑（值得记下来）

**1. 浏览器不能从 `http` 页面直接跳 `file://`**

需求写的是"点开文章"，AI 最初想直接给 `file://` 链接——现代浏览器禁止。
最终方案是：后端读本机 md → 前端渲染全文（主路径），另外提供"用系统程序打开/定位文件"按钮作为补充。
这是该需求下唯一稳定可行的做法。

**2. 高亮渲染的两次转义**

服务端返回的高亮片段已经是"转义过的 HTML + `<em>`"。前端如果再按普通 HTML 处理，会出现：

- 实体被二次转义（页面上显示 `&amp;amp;` 之类）
- 直接把响应塞 `innerHTML` → XSS 风险

正确做法（skill 的 `recipes/frontend-integration.md` 里写了）：**先整体转义，再把 `<em>`/`</em>` 还原**：

```javascript
function renderSnippet(html) {
  const escaped = String(html || "")
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;");
  return escaped.replace(/&lt;em&gt;/g, "<em>").replace(/&lt;\/em&gt;/g, "</em>");
}
```

### 可复用要点

- **索引字段只放正文类**：`title`/`content` 进 `default_fields`；`version` 这种枚举用 `keyword` 做筛选，不进默认检索字段。
- **Web 端口与 searchd 端口分开**（18080 / 18888），前端只打自己的 `/api/*`，token 留在后端。
- 文章是 Markdown 时，入库前先转纯文本（本案例正文直接进 `content`；若带 Markdown 标记，建议先清洗）。
- 验收直接用 `stats` 的 `live_docs` 与文章数对账，比"看起来能搜"可靠。

---

## 案例二：15 篇体育文明史博客，站内搜索 + 联想

### 场景

一套"体育文明史"系列长文（15 篇，约 7000 字/篇），要从零做一个带搜索的博客站。

### 用户给 AI 的原话

> 把我的文章（`C:\Users\Administrator\WorkBuddy\体育历史`）写一个博客，博客的搜索功能使用开源项目
> `https://github.com/mangenotwork/search`，现在已经下载到本机 `D:\go\src\github.com\mangenotwork\search`；
> 根据 search 里的 skill，部署 search 并使用它的功能。

![一句话需求的输入界面](images/cases/case2-1-prompt.png)

### 落地形态

AI 交付的目录结构：

```
blog/
├── index.html          # 首页（分类筛选）
├── search.html         # 全文搜索页
├── posts/p01–p15.html  # 15 篇文章页
├── server.js           # 静态托管 + /api/search、/api/suggest 代理
├── build_blog.py       # 从 Markdown 重新生成页面与导入数据
├── ingest.py           # 建索引 + bulk 回填
├── config-blog.yaml    # searchd 专用配置（索引名 blog，数据目录 data-sports-blog）
└── ai/skills/searchd/  # skill 按"方式 B"复制进项目，后续对话可继续维护
```

一眼能看到的几个决定：

| 决定 | 为什么这么做 |
|---|---|
| 独立 `config-blog.yaml` + 独立数据目录 | 不和仓库里其它索引混在一起，删库不影响别的数据 |
| `server.js` 同时做静态托管和 `/api/*` 代理 | 浏览器不直连 searchd，token 不外泄 |
| `build_blog.py` / `ingest.py` 留成脚本 | 新增文章时不用再让 AI 重写一遍流程 |
| skill 复制进 `blog/ai/skills/searchd` | 让**后续对话**里 AI 还能读懂这个博客项目（长期维护） |
| `启动博客.bat` 一键拉起两个服务 | 会话结束后可自行重启，不依赖 AI 在线 |

![部署说明与启动脚本](images/cases/case2-2-delivery-summary.png)

首页的样子（搜索框下方那排"热门：蹴鞠 / 世界杯 / 举国体制 / 乒乓球"不是写死的，
是 AI 用 `suggest` 接口拿到的候选）：

![博客首页：搜索框 + 热门词](images/cases/case2-3-blog-home.png)

### 验证数据（AI 实测结果）

| 检查项 | 结果 |
|---|---|
| skill 自带冒烟 | `通过 16 / 失败 0`（v1.0.5 当时；v1.0.6 起为 19 项） |
| 索引统计 | `docs=15`，`live_docs=15` |
| `q=橄榄` | 命中 1 篇 |
| `q=举国体制` | 命中 8 篇 |
| `q=世界杯` | 命中 6 篇 |
| 高亮 | 片段含 `<em>` |
| `q=足` 联想 | 返回「足球 / 足球史 / 足球学校」等候选 |

首页与搜索页（联想下拉里还带了"热度"，就是服务端返回的 `df`，AI 把它直接用作热度显示）：

![博客首页 + 联想下拉（热度来自 df）](images/cases/case2-4-suggest-hot.png)

![站内搜索结果：共 6 条，关键词多处高亮](images/cases/case2-5-search-highlight.png)

这组数据最能说明问题：**15 篇的语料下，"举国体制"命中 8 篇、"世界杯"命中 6 篇** ——
对于一个中文技术博客，这个召回率是够用的，也说明中文分词 + 字段加权在这个量级不需要额外调参。

![文章阅读页（带目录、约 7225 字）](images/cases/case2-6-article-page.png)

### 可复用要点

- **语料小（<100 篇）也值得上 searchd**：零依赖、单二进制，比维护 SQLite FTS 或 ES 省心。
- 让 AI 顺手生成**导入/重建脚本**，比"每次叫 AI 重新导一遍"可靠。
- skill 放进项目（`.ai/skills/` 或 `ai/skills/`），是"长期可维护"的关键——
  下一轮对话里 AI 仍然知道这个项目怎么用 searchd。
- 一键启动脚本（Windows `.bat` / 类 Unix `.sh`）要在交付物里，否则重启机器后用户自己拉不起来。

---

## 两个案例的共同路径（照着做）

两次都是一句话需求，AI 走的是同一条路径。你可以把它当成"AI 接入的标准流程"：

| 步骤 | AI 具体做什么 | 你要检查什么 |
|---|---|---|
| ① 读 skill | 先读 `SKILL.md`，再按决策树读 `references/` 与 `recipes/` | 它是否真的读了（截图/日志可见） |
| ② 探服务 | 查 `/healthz`、`/v1/indices`、目标索引 schema | 版本、索引名、字段是否符合预期 |
| ③ 建索引 | `PUT /v1/indices/<name>` 带 schema（`default_fields` 只放正文类） | `GET /v1/indices/<name>` 回读 schema |
| ④ 回填数据 | 分批 `docs/bulk`（500–2000/批）或 `ingest.py` | `stats.live_docs` 与源文件数对账 |
| ⑤ 写后端 | 静态托管 + `/api/search`、`/api/suggest` 代理（持 token、字段裁剪） | 浏览器请求不直连 searchd |
| ⑥ 写前端 | 防抖、`AbortController`、安全高亮渲染、分页 10000 兜底、空态 | 搜"税"能出联想、点开能读全文 |
| ⑦ 验证 | 跑 `smoke.ps1`（当时 16 项；v1.0.6 起 19 项）+ 抽样搜索 | `通过 16 / 失败 0` + 抽样命中符合预期 |

两个案例都在 ⑦ 之后**额外做了自我修正**：案例一修了高亮转义与 XSS，案例二补了启动脚本。
这说明 AI 的产出仍需要一次"验收 + 纠正"，而不是交付即完事。

---

## 接入清单（抄这份就够了）

从两个案例反推出来的检查表，按顺序勾：

**部署**

- [ ] `docker compose up -d` 或二进制启动，`curl /healthz` 返回 `status=ok`
- [ ] 版本明确（`searchd -version` 与 `/healthz` 一致）
- [ ] 数据目录独立（多项目共用一台机时，各自 `data.path` 分开）
- [ ] 开鉴权的话，token 只放后端环境变量

**索引**

- [ ] 索引名与业务域对应（`blog`/`docs`/`legal`），不要一个索引混多个业务
- [ ] `default_fields` 只放正文类（`title`/`content`/`summary`）
- [ ] 枚举字段（分类、版本、作者、slug）用 `keyword`，且**不进** `default_fields`
- [ ] 多值字段（tags）显式 `"multi_value": true`
- [ ] 需要后续改分词器 → 所有 `indexed` 字段都要 `stored: true`

**数据**

- [ ] 历史数据已回填，`stats.live_docs` 与源文件/业务表计数吻合
- [ ] 发布/编辑/删除三个钩子都接了（或至少有 `ingest.py` 这类可重放脚本）
- [ ] 写入批量 500–2000/批，失败行看 `errors[]`

**前后端**

- [ ] 浏览器只调自己的 `/api/*`，searchd 不直接暴露给浏览器
- [ ] 高亮"先转义再还原 `<em>`"
- [ ] 联想防抖 + 过期响应丢弃
- [ ] 分页 `page*size ≤ 10000` 有兜底
- [ ] 搜索不可用时页面有降级（空态/提示，不白屏）

**验收**

- [ ] `smoke.ps1` → `通过 19 / 失败 0`（v1.0.6 起；v1.0.5 时为 16 项）
- [ ] 抽样 3–5 个业务高频词，命中数与人工预期一致
- [ ] 高亮片段里含 `<em>`，且没有标签/实体乱码
- [ ] 删除一篇后立刻搜不到

---

## AI 常犯的偏差与对策

两个案例里真实出现过的问题，以及对应的预防办法：

| 偏差 | 表现 | 对策 |
|---|---|---|
| 想当然用 ES 语法 | 写 `query_string` / `match` DSL | skill 的 `SKILL.md` §7 反模式已写明；验收时跑一次搜索就知道 |
| 直接给 `file://` 链接 | 浏览器拦截，点了没反应 | 明确告诉 AI"必须浏览器内渲染全文"（案例一即此） |
| 高亮直接 `innerHTML` | XSS / 实体二次转义 | 用 `recipes/frontend-integration.md` 的 `renderSnippet` |
| 每条文档一个 PUT | 201 篇导了半小时 | 要求用 `docs/bulk`，500–2000/批 |
| 把分类塞进 `default_fields` | 搜普通词时被元数据污染 | 检查 schema，`default_fields` 只留正文类 |
| 忘记重启脚本 | 会话结束服务就没了 | 要求交付一键启动脚本（案例二的 `启动博客.bat`） |
| 不验证就交付 | "应该可以了" | 强制跑 `smoke.ps1` + 抽样搜索，给数据 |

---

## 运维收尾：管理台看什么

两个案例的收尾都用 `/admin` 做了一次"确认服务真的在正常跑"。日常排查也建议先看这里。

![管理台总览：资源占用、磁盘、索引清单、schema](images/cases/admin-1-overview.png)

![管理台索引面板：文档数 / 存活文档 / 段数 / schema 字段表](images/cases/admin-2-index.png)

![管理台调试区：文档查看、B 端点位置查询、联想](images/cases/admin-3-debug.png)

三个常用判断：

- **`docs` 与 `live_docs`**：差距持续变大 → 删除多但未合并，考虑 `rebuild` 或等后台合并。
- **`heap_alloc` 与 `next_gc` 进度条**：接近 100% 触发 GC 是正常；若 RSS 一直涨而 heap 不大，多是 OS 缓存。
- **搜索调试区**：可以直接验证"某个词命中在哪、位置对不对、联想有没有候选"，不用写脚本。

---

## 适用与不适用

**这两类场景都跑通了，可以照着做**：

| 场景 | 规模 | 说明 |
|---|---|---|
| 个人博客 / 内容站 | 10–1000 篇 | 中文分词 + 联想 + 高亮足够 |
| 知识库 / 文档站 / 文章库 | 100–10 万 | 本案例一是 201 篇，完全不吃力 |
| 后台管理搜索 | ≤100 万 | 需要自己定字段与筛选逻辑 |

**不适合硬套的场景**：

- 需要多副本、高可用、水平扩展 → 换 Elasticsearch/OpenSearch
- 需要 SQL 式聚合报表、向量检索、数值范围过滤 → 不在能力范围；
  标签/分类的 TopN 与分组统计已由 v1.0.6 的 `/tags/top`、`/facets` 覆盖（见文末附录）
- 需要翻到第 10 万条结果 → 深分页上限 10000，要换游标方案
- 多机共用一个数据目录 → 单机单实例，一个数据目录只能起一个进程

---

## 附：v1.0.6 之后，"全站标签 Top20"不再需要自己汇总

这个案例最早暴露的问题：**searchd 没有全站标签汇总接口**，分类页/标签云只能由站点后端
遍历文章自己统计。当时的结论是：

> searchd v1.0.5 只有单篇标签与抽取接口，没有全库标签聚合 / TopN / facet / 分组统计；
> `/search` 也只返回命中与高亮，所以"全站前 20 个分类标签"只能由站点自己做汇总。

v1.0.6 补齐了这个缺口，现在一行请求就能拿到，且统计口径由服务端固定：

```bash
# 全库前 20 个标签（默认 field=auto_tags；业务标签用 &field=tags）
curl.exe -s "http://127.0.0.1:18888/v1/indices/blog/tags/top?size=20"
```

```json
{"code":0,"data":{
  "field":"auto_tags","size":20,"order_by":"count","docs":430,"total_terms":57,
  "items":[{"term":"go","count":55,"ratio":0.1279},
           {"term":"缓存","count":31,"ratio":0.0721}],
  "source":"scan","partial":false,"cache_hit":false,"took_ms":8.1
}}
```

- **口径**：`count` = 包含该标签的存活文档数（不是词频），count 降序、相同按标签字典序；
  `ratio = count/docs`。客户端不再需要自己排序或对账。
- **分类页**：`/facets?fields=tags,category` 给全库 facet；
  `/facets?fields=tags&group_by=category` 给「每个分类的文档数 + 组内 Top 标签」。
- **前提**：标签/分类字段必须是 `keyword`；`auto_tags` 默认 `index:false`，聚合走全库扫描
  （`source=scan`），大站可设 `auto_tags.index: true` 或自建 keyword 标签字段走倒排快路径。

---

## 附：案例里的原始素材

如果你想做得和案例完全一样，可以按这个顺序：

1. 部署：`docker compose up -d`（或 `./searchd -config config.yaml`），确认 `/healthz`
2. 装 skill：`Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"`（或复制进项目 `ai/skills/`）
3. 跑一次冒烟：`powershell -File .\skill\searchd\scripts\smoke.ps1 -Base http://127.0.0.1:18888` → 19/19（v1.0.6 起）
4. 对 AI 说：把你的文章目录 + 目标效果 + 服务地址说清楚（参考上面两段原话）
5. 验收：`stats.live_docs` 对账 + 抽样搜索 + 高亮检查 + 删除后不可见
6. 收尾：看 `/admin`，把启动脚本与导入脚本放进交付物

> 相关文档：README 的 [§0 让 AI 帮你的项目接上搜索](../README.md#0-让-ai-帮你的项目接上搜索推荐) ｜
> 开发人员接入指南 [INTEGRATION-GUIDE.md](INTEGRATION-GUIDE.md) ｜
> skill 入口 [SKILL.md](../skill/searchd/SKILL.md)

项目仓库与本案例用到的 skill 目录：

![searchd 项目仓库主页与 skill 目录](images/cases/github-repo.png)

> 图片说明：本文所有截图来自真实对话与运行结果，已在 `docs/images/cases/` 内随仓库分发
> （等比缩放到 1100px 并做调色板压缩，原始尺寸见你的本地截图）。
