# Recipe: Installing and Deploying searchd

> 🌐 [中文](install-and-deploy.md) | **English**

Goal: get searchd installed and confirmed working. **Four modes, auto-generated config, post-start self-check.**

> Pre-check: if the caller says "it's already deployed", first probe `/healthz` per section 0 of [../SKILL.md](../SKILL.en.md).
> Only go through this recipe if that probe fails.

---

## 1. Choose a mode first

| Mode | Command | Requires | Best for |
|---|---|---|---|
| `go` | `install.ps1 -Mode go` / `install.sh --mode go` | Go 1.22+ | You have the source repo (default, most common) |
| `binary` | `... -Mode binary -Binary <path>` | A ready `searchd`/`searchd.exe` | You already have a binary, no Go toolchain, and pulling images is inconvenient |
| `docker` | `... -Mode docker` | Docker (daemon running) | You don't want Go on the server; you want isolated runtime |
| `compose` | `... -Mode compose` | Docker + the compose subcommand | You want to manage it with compose (the compose file is generated for you) |

**If you can't decide, use `go`**: the repo is there, Go is there, one command gets it running.

**Platforms**:

- Windows → `scripts/install.ps1`
- Linux / macOS → `scripts/install.sh`
- On Windows, do **not** use `install.sh` (Git Bash rewrites paths into MSYS form `/d/...`, which the Go binary does not understand)

---

## 2. One-shot scripts

### Windows (`scripts/install.ps1`)

```powershell
# Default: go mode, port 18888, installs to .\searchd-deploy
powershell -ExecutionPolicy Bypass -File install.ps1

# Different port + auto-generated token
powershell -ExecutionPolicy Bypass -File install.ps1 -Port 19000 -WithToken

# Docker (config and data both mounted on the host)
powershell -ExecutionPolicy Bypass -File install.ps1 -Mode docker -InstallDir D:\searchd

# Build and generate config only, don't start
powershell -ExecutionPolicy Bypass -File install.ps1 -NoStart
```

| Parameter | Default | Description |
|---|---|---|
| `-Mode` | `go` | `go` / `binary` / `docker` / `compose` |
| `-InstallDir` | `.\searchd-deploy` | The binary, config, logs, and pid all live here |
| `-DataDir` | `<InstallDir>\data` | Index data directory |
| `-Port` | `18888` | Host port (fixed at 18888 inside the container) |
| `-Bind` / `-BindAll` | `127.0.0.1` | `-BindAll` = `0.0.0.0` (cross-host access) |
| `-WithToken` / `-Token` | empty | Enable auth; `-WithToken` generates a random token |
| `-RepoPath` | auto-detected by walking up | Required for go/docker/compose modes |
| `-Binary` | auto-detected | Binary path for binary mode |
| `-Force` | off | Overwrite an existing config.yaml |
| `-NoStart` | off | Prepare only, don't start |
| `-WaitSeconds` | `20` | Upper bound on the self-check wait |

### Linux / macOS (`scripts/install.sh`)

```bash
./install.sh                                    # go mode
./install.sh --port 19000 --with-token          # different port + token
./install.sh --mode docker --install-dir /opt/searchd
./install.sh --mode go --no-start
./install.sh --help
```

The flags map one-to-one to the Windows version (`--mode` / `--install-dir` / `--data-dir` / `--port` / `--bind` /
`--bind-all` / `--with-token` / `--token` / `--repo` / `--binary` / `--force` / `--no-start` / `--wait`).

---

## 3. What the script does

1. **Port pre-check**: if searchd is already running on the port → print the existing instance's info and exit (`exit 0`, no duplicate deployment);
   if another process holds it → fail and suggest a different port.
2. **Prepare directories**: install dir + data dir (reused if they exist, **data untouched**).
3. **Dependency check**: go mode checks `go`; docker/compose check `docker info` (and `docker compose version`).
   Missing dependency → fail outright with alternatives, **never leaving a half-built state**.
4. **Obtain the binary/image**: `go build -trimpath` (injects the version string), or copy the specified binary, or `docker build`.
5. **Generate `config.yaml`** (see the next section). If it already exists and there is no `-Force` → keep it, don't overwrite.
6. **Start**:
   - Local mode: background process + `searchd.pid` + logs redirected to `searchd.log` / `searchd.err.log`
   - docker: `docker run -d` mounting the data dir and config
   - compose: generate `docker-compose.yml` then `docker compose up -d`
7. **Health self-check**: poll `/healthz` until ready; on failure print **container logs or the log tail** + common causes.
8. **Print integration info**: API address, `/admin`, config path, data path, token (if any), stop command.

---

## 4. What the generated config looks like

The script writes only the **key settings** (the rest fall back to built-in defaults; on the server `config.Load` starts from the defaults and then overrides them):

```yaml
server:
  addr: "127.0.0.1:18888"        # fixed at 0.0.0.0:18888 in container mode
  query_timeout: 5s
  ingest_timeout: 300s           # use this for long bulk writes; don't touch the HTTP WriteTimeout
  max_body_bytes: 33554432
  token: ""                      # non-empty = auth enabled

data:
  path: ".../data"               # fixed at /opt/searchd/data in container mode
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
  enabled: true                  # v1.0.4+ auto-tags on ingest
  size: 5
log:
  level: info
  slow_query_ms: 50
runtime:
  gc_percent: 50
  memory_limit_mb: 0             # 0 = unlimited
```

To change something, edit this file and restart; or override it with environment variables (`SEARCHD_DATA_PATH`, `SEARCHD_SERVER_TOKEN`…).

---

## 5. Must verify after deploying (don't just look at "started successfully")

```bash
B=http://127.0.0.1:18888

curl -s $B/healthz                      # {"status":"ok","version":"v1.0.5",...}
curl -s $B/admin -o /dev/null -w '%{http_code}\n'   # 200 (the page needs no auth)
curl -s -H "Authorization: Bearer $TOKEN" $B/v1/indices   # when a token is in use
```

Then write a doc and read it back (this exercises the whole chain: schema, analysis, auto-tags, storage):

```bash
curl -X PUT $B/v1/indices/_boot -H 'Content-Type: application/json' -d '{
  "fields":{"title":{"indexed":true,"stored":true,"weight":3,"analyzer":"zh"},
            "content":{"indexed":true,"stored":true,"analyzer":"zh"}}}'
curl -X PUT $B/v1/indices/_boot/docs/boot-1 -H 'Content-Type: application/json' -d '{
  "fields":{"title":"部署自检","content":"这条文档用于确认写入与读取链路正常，自动标签应同时生成。"}}'
curl -s $B/v1/indices/_boot/docs/boot-1     # fields should include auto_tags
curl -s -X DELETE $B/v1/indices/_boot       # cleanup
```

Finally run the 16-item smoke test (it only writes a temporary index and cleans up afterwards):

```powershell
powershell -File scripts/smoke.ps1 -Base http://127.0.0.1:18888
# expected: 结果: 通过 16 / 失败 0
```

---

## 6. No script: three manual paths

**go (source)**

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

Three hard constraints for the container:

| Constraint | Notes |
|---|---|
| Data dir is fixed at **`/opt/searchd/data`** | Mounting it elsewhere (e.g. `/data`) means data won't persist to the volume |
| The container listens on **`0.0.0.0:18888`** | The host port comes from `-p` mapping; don't change the in-container port |
| Custom config mounts at `/etc/searchd/config.yaml:ro` | The `data.path` inside it must be `/opt/searchd/data` |

---

## 7. Common failures and fixes

| Symptom | Cause | Fix |
|---|---|---|
| `port already in use by another process` | Port conflict | `-Port 19000` / `--port 19000` |
| `no go command on this machine` | No Go toolchain | `-Mode binary -Binary <path>` or `-Mode docker` |
| `docker daemon unavailable` | Docker Desktop not started | Start it and retry; or switch to `-Mode go` |
| `go build failed` | Incomplete repo / dependencies not downloaded | Run `go build ./...` in the repo first |
| Self-check times out, log says `permission denied` | Data dir is not writable | Change `-InstallDir`, or fix the permissions |
| Self-check times out, log shows `token`/parse errors | Broken config (edited by hand) | Delete `config.yaml` and re-run with `-Force` |
| Container is up but unreachable | Wrong port mapping or wrong in-container addr | Confirm `-p <port>:18888` and `0.0.0.0:18888` inside the container |
| Data gone after a container restart | The volume didn't mount `/opt/searchd/data` | Check Mounts in `docker inspect` |
| `already running` but I want a new instance | An instance already holds the port | Use another port; two processes **cannot** share one data dir |

---

## 8. Upgrade / multiple instances / uninstall

| Operation | How |
|---|---|
| Upgrade | Re-run the script in `go` mode (rebuilds and overwrites the binary) → stop the old process → start the new one; the data dir is untouched |
| Check version | `<InstallDir>/searchd -version` must match the `version` from `/healthz` |
| Multiple instances | Each instance needs its **own** `-InstallDir` and `-Port` (data dirs are isolated by construction) |
| Uninstall | Stop the process / remove the container, then delete `-InstallDir`; **data lives in `-DataDir`, take a snapshot before deleting** |
| Backup | `searchd snapshot -config <cfg> -index <name> -out <dir>` (run at low traffic) |

> Before upgrading, take a `snapshot` first, or use `searchd verify -dir <segment dir>` to check segment integrity.
