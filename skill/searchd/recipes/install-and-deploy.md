# 配方：安装与部署 searchd

> 🌐 **中文** | [English](install-and-deploy.en.md)

目标：把 searchd 装起来并确认可用。**四种模式、自动生成配置、启动后自检**。

> 前置判断：如果调用方说"已经部署好了"，先按 [../SKILL.md](../SKILL.md) 第 0 节探一次 `/healthz`。
> 探不通再走本配方。

---

## 1. 先选模式

| 模式 | 命令 | 需要 | 适合 |
|---|---|---|---|
| `go` | `install.ps1 -Mode go` / `install.sh --mode go` | Go 1.22+ | 手里有源码仓库（默认，最常用） |
| `binary` | `... -Mode binary -Binary <path>` | 现成的 `searchd`/`searchd.exe` | 已有二进制、无 Go 环境、不便拉镜像 |
| `docker` | `... -Mode docker` | Docker（守护进程可用） | 服务器上不想装 Go；要隔离运行 |
| `compose` | `... -Mode compose` | Docker + compose 子命令 | 想用 compose 管理（自动生成 compose 文件） |

**选不出来就用 `go`**：仓库在、Go 在，一条命令能跑通。

**平台**：

- Windows → `scripts/install.ps1`
- Linux / macOS → `scripts/install.sh`
- Windows 上**不要**用 `install.sh`（Git Bash 会把路径转成 MSYS 形式 `/d/...`，Go 二进制不认）

---

## 2. 一键脚本

### Windows（`scripts/install.ps1`）

```powershell
# 默认：go 模式，端口 18888，装到 .\searchd-deploy
powershell -ExecutionPolicy Bypass -File install.ps1

# 换端口 + 自动生成 token
powershell -ExecutionPolicy Bypass -File install.ps1 -Port 19000 -WithToken

# Docker（配置与数据都挂到宿主机）
powershell -ExecutionPolicy Bypass -File install.ps1 -Mode docker -InstallDir D:\searchd

# 只编译与生成配置，不启动
powershell -ExecutionPolicy Bypass -File install.ps1 -NoStart
```

| 参数 | 默认 | 说明 |
|---|---|---|
| `-Mode` | `go` | `go` / `binary` / `docker` / `compose` |
| `-InstallDir` | `.\searchd-deploy` | 二进制、配置、日志、pid 都在这 |
| `-DataDir` | `<InstallDir>\data` | 索引数据目录 |
| `-Port` | `18888` | 宿主机端口（容器内固定 18888） |
| `-Bind` / `-BindAll` | `127.0.0.1` | `-BindAll` = `0.0.0.0`（跨机访问） |
| `-WithToken` / `-Token` | 空 | 开鉴权；`-WithToken` 自动生成随机 token |
| `-RepoPath` | 自动向上找仓库 | go/docker/compose 模式需要 |
| `-Binary` | 自动探测 | binary 模式的二进制路径 |
| `-Force` | 关 | 覆盖已存在的 config.yaml |
| `-NoStart` | 关 | 只准备不启动 |
| `-WaitSeconds` | `20` | 自检等待上限 |

### Linux / macOS（`scripts/install.sh`）

```bash
./install.sh                                    # go 模式
./install.sh --port 19000 --with-token          # 换端口 + token
./install.sh --mode docker --install-dir /opt/searchd
./install.sh --mode go --no-start
./install.sh --help
```

参数与 Windows 版一一对应（`--mode` / `--install-dir` / `--data-dir` / `--port` / `--bind` /
`--bind-all` / `--with-token` / `--token` / `--repo` / `--binary` / `--force` / `--no-start` / `--wait`）。

---

## 3. 脚本做了什么

1. **端口预检**：端口上已有 searchd 在跑 → 直接打印现有实例信息并退出（`exit 0`，不重复部署）；
   被别的进程占用 → 失败并提示换端口。
2. **准备目录**：安装目录 + 数据目录（已存在则复用，**不动数据**）。
3. **依赖检查**：go 模式查 `go`；docker/compose 查 `docker info`（与 `docker compose version`）。
   缺依赖 → 直接失败并给出替代方案，**不会留下半成品**。
4. **取得二进制/镜像**：`go build -trimpath`（注入版本号）、或复制指定二进制、或 `docker build`。
5. **生成 `config.yaml`**（见下节）。已存在且没有 `-Force` → 保留不覆盖。
6. **启动**：
   - 本地模式：后台进程 + `searchd.pid` + 日志重定向到 `searchd.log` / `searchd.err.log`
   - docker：`docker run -d` 挂载数据目录与配置
   - compose：生成 `docker-compose.yml` 后 `docker compose up -d`
7. **健康自检**：轮询 `/healthz` 直到就绪；失败打印**容器日志或日志尾部** + 常见原因。
8. **输出接入信息**：接口地址、`/admin`、配置路径、数据路径、token（若有）、停止命令。

---

## 4. 生成的配置长什么样

脚本只写**关键项**（其余字段走内置默认值，服务端 `config.Load` 会从默认值起步再覆盖）：

```yaml
server:
  addr: "127.0.0.1:18888"        # 容器模式固定 0.0.0.0:18888
  query_timeout: 5s
  ingest_timeout: 300s           # 长 bulk 用这个，别调 HTTP WriteTimeout
  max_body_bytes: 33554432
  token: ""                      # 非空 = 开启鉴权

data:
  path: ".../data"               # 容器模式固定 /opt/searchd/data
  sync: interval
  segment_docs: 25000
  merge_max_docs: 50000
  strip_html: false
search:
  warmup_terms: 200
  postings_cache_blocks: 4096
suggest:
  enabled: true
  refresh_interval: 5s
  pinyin: true
auto_tags:
  enabled: true                  # v1.0.4+ 写入时自动打标
  size: 5
log:
  level: info
  slow_query_ms: 50
runtime:
  gc_percent: 50
  memory_limit_mb: 0             # 0 = 不限
```

要改就直接改这个文件再重启；或用环境变量覆盖（`SEARCHD_DATA_PATH`、`SEARCHD_SERVER_TOKEN`…）。

---

## 5. 部署后必须验证（别只看"启动成功"）

```bash
B=http://127.0.0.1:18888

curl -s $B/healthz                      # {"status":"ok","version":"v1.0.5",...}
curl -s $B/admin -o /dev/null -w '%{http_code}\n'   # 200（页面免鉴权）
curl -s -H "Authorization: Bearer $TOKEN" $B/v1/indices   # 带 token 时
```

再写一篇文档并读回来（能验证 schema、分词、自动标签、存储整条链路）：

```bash
curl -X PUT $B/v1/indices/_boot -H 'Content-Type: application/json' -d '{
  "fields":{"title":{"indexed":true,"stored":true,"weight":3,"analyzer":"zh"},
            "content":{"indexed":true,"stored":true,"analyzer":"zh"}}}'
curl -X PUT $B/v1/indices/_boot/docs/boot-1 -H 'Content-Type: application/json' -d '{
  "fields":{"title":"部署自检","content":"这条文档用于确认写入与读取链路正常，自动标签应同时生成。"}}'
curl -s $B/v1/indices/_boot/docs/boot-1     # fields 里应有 auto_tags
curl -s -X DELETE $B/v1/indices/_boot       # 清理
```

最后跑 16 项冒烟（只写临时索引，跑完自动清理）：

```powershell
powershell -File scripts/smoke.ps1 -Base http://127.0.0.1:18888
# 期望：结果: 通过 16 / 失败 0
```

---

## 6. 不想用脚本：手工三条路径

**go（源码）**

```bash
CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o searchd ./cmd/searchd
./searchd -config config.yaml
```

**docker**

```bash
docker build -t searchd .
docker run -d --name searchd -p 18888:18888 \
  -v searchd-data:/opt/searchd/data \
  searchd
```

**compose**

```bash
docker compose up -d
```

容器三个硬约束：

| 约束 | 说明 |
|---|---|
| 数据目录固定在 **`/opt/searchd/data`** | 挂到别处（如 `/data`）数据不会持久化到卷里 |
| 容器内监听 **`0.0.0.0:18888`** | 宿主机端口靠 `-p` 映射，别改容器内端口 |
| 自定义配置挂 `/etc/searchd/config.yaml:ro` | 里面的 `data.path` 必须是 `/opt/searchd/data` |

---

## 7. 常见失败与对策

| 现象 | 原因 | 处理 |
|---|---|---|
| `端口已被其它进程占用` | 端口冲突 | `-Port 19000` / `--port 19000` |
| `本机没有 go 命令` | 无 Go 工具链 | `-Mode binary -Binary <path>` 或 `-Mode docker` |
| `docker 守护进程不可用` | Docker Desktop 未启动 | 启动后重试；或改 `-Mode go` |
| `go build 失败` | 仓库不完整/依赖没下 | 在仓库里先 `go build ./...` |
| 自检超时，日志 `permission denied` | 数据目录不可写 | 换 `-InstallDir`，或修权限 |
| 自检超时，日志 `token`/`解析` 报错 | 配置写坏（手工改坏） | 删掉 `config.yaml`，加 `-Force` 重跑 |
| 容器起来了但访问不通 | 端口映射或容器内 addr 不对 | 确认 `-p <port>:18888`，容器内是 `0.0.0.0:18888` |
| 容器重启后数据没了 | 卷没挂 `/opt/searchd/data` | 检查 `docker inspect` 的 Mounts |
| `already running` 但我想要新实例 | 端口上已有实例 | 换端口；同一数据目录**不能**起两个进程 |

---

## 8. 升级 / 多实例 / 卸载

| 操作 | 做法 |
|---|---|
| 升级 | `go` 模式重跑脚本（重新编译覆盖二进制）→ 停旧进程 → 起新进程；数据目录不动 |
| 查看版本 | `<InstallDir>/searchd -version` 与 `/healthz` 的 `version` 必须一致 |
| 多实例 | 每实例**独立** `-InstallDir` 与 `-Port`（数据目录天然隔离） |
| 卸载 | 停进程/删容器，再删 `-InstallDir`；**数据在 `-DataDir`，删前先快照** |
| 备份 | `searchd snapshot -config <cfg> -index <name> -out <dir>`（低峰执行） |

> 升级前建议先 `snapshot`，或用 `searchd verify -dir <段目录>` 校验段完整性。
