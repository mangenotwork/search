# searchd Skill（给 AI 用的接入包）

> 🌐 **中文** | [English](README.en.md)

这个目录是**给 AI 编码助手看的**：把它放进你的项目（或装到 AI 工具的 skills 目录），
AI 就能基于已经部署好的 searchd 开发搜索功能，而不需要你反复解释接口细节。

场景示例：博客站已经部署了 searchd，你把这份 skill 加进博客项目，
然后对 AI 说"给博客加站内搜索"——它会按 `SKILL.md` 的路径读对应文档、照着写代码、并跑冒烟脚本验证。

## 目录结构

```
skill/searchd/
├── SKILL.md                        # 入口：前置检查、心智模型、决策树、硬约束、验证清单、反模式
├── references/
│   ├── api.md                      # 全部端点/参数/响应/错误码
│   ├── query-and-ranking.md        # 查询语法、排序、分页、高亮、位置、BM25 调参
│   ├── schema-and-analysis.md       # 字段设计、分词器选择、多值、动态字段、迁移
│   ├── suggest.md                  # 联想：模式、拼音、字段过滤、刷新
│   ├── ops-and-config.md           # 部署、配置项、容量参考、鉴权限流、备份、监控、限制
│   └── troubleshooting.md          # 现象→原因→动作 排错表
├── recipes/
│   ├── install-and-deploy.md       # **安装与部署**：go/binary/docker/compose 四模式 + 自动配置 + 自检
│   ├── blog-search.md              # 博客/内容站端到端接入（建索引→回填→搜索→高亮→联想）
│   ├── frontend-integration.md     # 前端：防抖、请求取消、下拉、高亮安全渲染、分页
│   └── backend-sync.md             # 后端同步：发布/更新/删除钩子、批量回填、重试、对账
└── scripts/
    ├── install.ps1                 # 一键安装（Windows）：编译/取二进制/起容器 + 生成配置 + 自检
    ├── install.sh                  # 一键安装（Linux/macOS）：同上
    └── smoke.ps1                   # 冒烟验证（19 项，写操作只碰临时索引）
```

Markdown 为主 + 两个安装脚本 + 一个冒烟脚本，无二进制、无网络依赖。

## 安装

### 方式 A：装到 AI 工具的 skills 目录（推荐）

把 `skill/searchd/` 整个复制到你的 skills 根目录，例如 DeepSeek Harness：

```powershell
Copy-Item -Recurse -Force .\skill\searchd "$env:USERPROFILE\.dsh\skills\searchd"
```

装好后 AI 会在需要时自动加载 `SKILL.md`（frontmatter 里的 `name`/`description` 是触发依据）。

### 方式 B：放进你的项目仓库

```
你的博客项目/
├── .ai/skills/searchd/      # 或 docs/skills/searchd/
└── ...
```

然后在给 AI 的提示里说明："搜索相关任务请先读 `.ai/skills/searchd/SKILL.md`"。

### 方式 C：直接贴上下文

把 `SKILL.md` + `references/api.md` 贴进对话，适合一次性任务。

## 真实落地案例

两个已跑通的案例（提示词、部署形态、验证数据、截图）：[../docs/CASES-ai-integration.md](../docs/CASES-ai-integration.md)

## 使用流程（AI 会照做）

0. **还没部署就先部署**：读 `recipes/install-and-deploy.md`，用 `scripts/install.ps1` / `install.sh`
   一键装好（自动生成配置 + 自检 `/healthz`）。已部署则跳到下一步。
1. 读 `SKILL.md` 第 0 节，确认服务可达、版本、目标索引存在。
2. 按第 2 节决策树，读需要的 `references/*`。
3. 按 `recipes/blog-search.md` 的步骤实现（建索引 → client → 生命周期钩子 → 暴露 `/api/search` → 前端）。
4. 跑冒烟脚本验证：

```powershell
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "<SKILL_DIR>\scripts\smoke.ps1" -Base http://127.0.0.1:18888
# 服务开了鉴权时：
#   -Token your-token
```

期望 `结果: 通过 19 / 失败 0`。脚本只在临时索引 `skill-smoke` 上写入，跑完自动删除。

## 覆盖内容

| 主题 | 在哪 |
|---|---|
| 端点、参数、响应、错误码 | `references/api.md` |
| 查询语法（`+`/`-`/`field:`/`"短语"`）、5 种排序、分页上限、高亮、位置 | `references/query-and-ranking.md` |
| 字段属性、`zh`/`en`/`keyword` 选择、多值、动态字段、schema 变更代价 | `references/schema-and-analysis.md` |
| 联想（词项/全拼/首字母、字段过滤、刷新、降级） | `references/suggest.md` |
| 标签聚合（全库 TopN、facet、分组统计、统计口径、缓存） | `references/api.md` §3.5 |
| 部署、配置项、容量、鉴权限流、快照、监控、已知限制 | `references/ops-and-config.md` |
| 报错对照与排查步骤（含聚合 400 与扫描慢） | `references/troubleshooting.md` |
| 博客接入全流程（含代码与字段映射、分类页/标签云） | `recipes/blog-search.md` |
| 前端搜索框/下拉/结果页/XSS 安全渲染 | `recipes/frontend-integration.md` |
| 后端同步、批量回填、重试、对账、迁移 | `recipes/backend-sync.md` |

## 维护约定

- **API 变了就同步改 `references/api.md` 与相关 `recipes`**，否则 AI 会写出过时代码。
- 新增端点：同时更新 `SKILL.md` 第 2 节决策树，保证 AI 能发现它。
- 改默认值（如 `multi_value`、`size` 上限）：必须更新 `SKILL.md` 第 4 节的"硬约束"，那是最容易踩坑的部分。
- 冒烟脚本随端点变化更新；它是"文档与实现是否一致"的自检。

## 已知边界（skill 不会替你做）

- 不生成业务数据模型：`key` 与 `fields` 的映射要按你的表结构定。
- 不实现前端组件库样式：`recipes/frontend-integration.md` 给的是逻辑与安全要点，不是现成 UI。
- 不覆盖多机部署/分片：v1 是单机。
- 不做 SQL 式任意聚合：只支持 keyword 字段的标签 TopN/facet/分组统计（v1.0.6）。
