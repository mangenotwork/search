<#
.SYNOPSIS
  searchd 一键安装/部署（Windows）

.DESCRIPTION
  支持四种部署模式，自动生成配置、启动服务并做健康自检：
    go       默认。用 Go 环境从源码编译（需要 go 1.22+）
    binary   使用已有二进制（-Binary 指定，或自动探测仓库/当前目录的 searchd.exe）
    docker   构建镜像并 docker run（配置与数据都挂载到宿主机）
    compose  生成 compose 文件并 docker compose up -d（同样挂载配置与数据）

  都会做：
    1) 端口占用预检（已有实例在跑就直接返回信息，不重复部署）
    2) 准备安装目录与数据目录
    3) 取得二进制 / 镜像
    4) 生成 config.yaml（端口、数据目录、可选 token、常用调参）
    5) 启动（-NoStart 只准备不启动）
    6) 轮询 /healthz 直到就绪，失败打印日志尾部
    7) 输出接入信息（接口地址、管理台、配置路径、停止命令）

.EXAMPLE
  # 最常用：从源码编译并启动（端口 18888，数据在 .\searchd-deploy\data）
  powershell -File install.ps1

.EXAMPLE
  # 换端口 + 自动生成随机 token
  powershell -File install.ps1 -Port 19000 -WithToken

.EXAMPLE
  # Docker 部署（配置与数据都挂出来）
  powershell -File install.ps1 -Mode docker -InstallDir D:\searchd

.EXAMPLE
  # 只准备（生成配置、编译），不启动
  powershell -File install.ps1 -Mode go -NoStart
#>
[CmdletBinding()]
param(
    [ValidateSet('go', 'binary', 'docker', 'compose')]
    [string]$Mode = 'go',
    [string]$InstallDir = '',
    [string]$DataDir = '',
    [int]$Port = 18888,
    [string]$Bind = '127.0.0.1',
    [switch]$BindAll,
    [switch]$WithToken,
    [string]$Token = '',
    [string]$RepoPath = '',
    [string]$Binary = '',
    [string]$ContainerName = 'searchd',
    [string]$ImageName = 'searchd:local',
    [switch]$Force,
    [switch]$NoStart,
    [int]$WaitSeconds = 20
)

$ErrorActionPreference = 'Stop'

function Say([string]$msg, [string]$color = 'Gray') { Write-Host $msg -ForegroundColor $color }
function Step([string]$msg) { Write-Host ("  * {0}" -f $msg) -ForegroundColor DarkGray }
function Fail([string]$msg, [string]$hint = '') {
    Write-Host ""
    Write-Host ("部署失败: {0}" -f $msg) -ForegroundColor Red
    if ($hint) { Write-Host ("建议: {0}" -f $hint) -ForegroundColor Yellow }
    exit 1
}
function HasCmd([string]$name) { return ($null -ne (Get-Command $name -ErrorAction SilentlyContinue)) }
function New-RandToken {
    $bytes = New-Object byte[] 24
    $rng = [Security.Cryptography.RandomNumberGenerator]::Create()
    $rng.GetBytes($bytes)
    return ([Convert]::ToBase64String($bytes)).Replace('+', '-').Replace('/', '_').TrimEnd('=')
}

if ($BindAll) { $Bind = '0.0.0.0' }
if (-not $InstallDir) { $InstallDir = (Join-Path (Get-Location) 'searchd-deploy') }
$InstallDir = [IO.Path]::GetFullPath($InstallDir)
if (-not $DataDir) { $DataDir = Join-Path $InstallDir 'data' }
$DataDir = [IO.Path]::GetFullPath($DataDir)

$ConfigPath = Join-Path $InstallDir 'config.yaml'
$LogPath = Join-Path $InstallDir 'searchd.log'
$ErrPath = Join-Path $InstallDir 'searchd.err.log'
$PidPath = Join-Path $InstallDir 'searchd.pid'
$ExePath = Join-Path $InstallDir 'searchd.exe'
$ComposePath = Join-Path $InstallDir 'docker-compose.yml'

# 容器内始终监听 18888，宿主机端口由 -p 映射
$isContainer = ($Mode -eq 'docker' -or $Mode -eq 'compose')
$cfgAddr = if ($isContainer) { '0.0.0.0:18888' } else { "$Bind`:$Port" }
$hostAddr = if ($Bind -eq '0.0.0.0') { '127.0.0.1' } else { $Bind }
$BaseURL = 'http://{0}:{1}' -f $hostAddr, $Port

Say ""
Say "searchd 一键部署" 'Cyan'
Say ("  模式:     {0}" -f $Mode)
Say ("  安装目录: {0}" -f $InstallDir)
Say ("  数据目录: {0}" -f $DataDir)
Say ("  监听:     {0}" -f $cfgAddr)
Say ("  访问地址: {0}" -f $BaseURL)
Say ""

# ---------------------------------------------------------- 0) 端口预检
Step "检查端口 $Port"
$occupied = $false
try {
    $client = New-Object Net.Sockets.TcpClient
    $client.Connect('127.0.0.1', $Port)
    $occupied = $true
    $client.Close()
} catch { $occupied = $false }

if ($occupied) {
    try {
        $h = Invoke-RestMethod -Uri ("{0}/healthz" -f $BaseURL) -TimeoutSec 3
        if ($h.status -eq 'ok') {
            Say ""
            Say ("端口 {0} 上已有一个 searchd 在运行（版本 {1}），无需重复部署。" -f $Port, $h.version) 'Green'
            Say ("  接口:   {0}" -f $BaseURL)
            Say ("  管理台: {0}/admin" -f $BaseURL)
            Say "  如需另起实例请换端口：-Port 19000"
            exit 0
        }
    } catch { }
    Fail ("端口 {0} 已被其它进程占用" -f $Port) "换端口：-Port 19000；或先停掉占用进程"
}

# ---------------------------------------------------------- 1) 目录
Step "准备目录"
foreach ($d in @($InstallDir, $DataDir)) {
    if (-not (Test-Path $d)) { New-Item -ItemType Directory -Force -Path $d | Out-Null }
}

# ---------------------------------------------------------- 2) 依赖与仓库定位
$RepoRoot = $null
if ($Mode -ne 'binary') {
    $cand = @()
    if ($RepoPath) { $cand += [IO.Path]::GetFullPath($RepoPath) }
    $cand += [IO.Path]::GetFullPath((Join-Path $PSScriptRoot '../../..'))
    $cand += [IO.Path]::GetFullPath((Get-Location).Path)
    foreach ($c in $cand) {
        if ((Test-Path (Join-Path $c 'go.mod')) -and (Test-Path (Join-Path $c 'cmd/searchd')) -and (Test-Path (Join-Path $c 'Dockerfile'))) {
            $RepoRoot = $c; break
        }
    }
    if (-not $RepoRoot) {
        Fail "找不到 searchd 源码仓库（需含 go.mod / cmd/searchd / Dockerfile）" "用 -RepoPath 指定仓库根目录，或改用 -Mode binary"
    }
    Step ("仓库: {0}" -f $RepoRoot)
}

if ($Mode -eq 'go') {
    Step "检查 Go 环境"
    if (-not (HasCmd 'go')) { Fail "本机没有 go 命令（需要 go 1.22+）" "改用 -Mode binary 指定现成二进制，或 -Mode docker" }
    Say ("    {0}" -f (& go version)) 'DarkGray'
}

if ($Mode -eq 'docker' -or $Mode -eq 'compose') {
    Step "检查 docker"
    if (-not (HasCmd 'docker')) { Fail "本机没有 docker 命令" "改用 -Mode go 或 -Mode binary；或先装 Docker Desktop" }
    & docker info 2>&1 | Out-Null
    if ($LASTEXITCODE -ne 0) { Fail "docker 守护进程不可用（Docker Desktop 没启动？）" "启动 Docker Desktop 后重试" }
    if ($Mode -eq 'compose') {
        & docker compose version 2>&1 | Out-Null
        if ($LASTEXITCODE -ne 0) { Fail "没有 docker compose 子命令" "改用 -Mode docker" }
    }
    Say "    docker 可用" 'DarkGray'
}

# ---------------------------------------------------------- 3) 取得二进制 / 镜像
switch ($Mode) {
    'go' {
        Step "编译（CGO_ENABLED=0 go build -trimpath）"
        $version = 'dev'
        $vf = Join-Path $RepoRoot 'pkg/version/version.go'
        if (Test-Path $vf) {
            $m = Select-String -Path $vf -Pattern 'Version = "([^"]+)"' | Select-Object -First 1
            if ($m) { $version = $m.Matches[0].Groups[1].Value }
        }
        $ldflags = '-s -w -X github.com/mangenotwork/search/pkg/version.Version=' + $version
        Push-Location $RepoRoot
        try {
            $oldCgo = $env:CGO_ENABLED
            $env:CGO_ENABLED = '0'
            & go build -trimpath -ldflags $ldflags -o $ExePath ./cmd/searchd
            $code = $LASTEXITCODE
            $env:CGO_ENABLED = $oldCgo
            if ($code -ne 0) { Fail "go build 失败" "先在仓库里单独编译：go build ./..." }
        } finally { Pop-Location }
        Say ("    {0}（版本 {1}）" -f $ExePath, $version) 'DarkGray'
    }
    'binary' {
        Step "使用已有二进制"
        $src = $Binary
        if (-not $src) {
            $probe = @(
                (Join-Path $PSScriptRoot 'searchd.exe'),
                (Join-Path $PSScriptRoot '../../../searchd.exe'),
                (Join-Path (Get-Location) 'searchd.exe')
            )
            foreach ($p in $probe) { if (Test-Path $p) { $src = $p; break } }
        }
        if (-not $src -or -not (Test-Path $src)) {
            Fail "找不到二进制（binary 模式需要 -Binary 指定 searchd.exe）" "先编译：go build -o searchd.exe ./cmd/searchd；或改用 -Mode go"
        }
        Copy-Item -Force $src $ExePath
        Say ("    来自 {0}" -f $src) 'DarkGray'
    }
    'docker' {
        Step "构建镜像 $ImageName"
        & docker build -t $ImageName $RepoRoot 2>&1 | Out-Null
        if ($LASTEXITCODE -ne 0) { Fail "docker build 失败" "在仓库根目录手动执行：docker build -t searchd ." }
        Say "    镜像就绪" 'DarkGray'
    }
    'compose' {
        Step "生成 compose 文件并构建镜像"
        & docker build -t $ImageName $RepoRoot 2>&1 | Out-Null
        if ($LASTEXITCODE -ne 0) { Fail "docker build 失败" "在仓库根目录手动执行：docker build -t searchd ." }
        Say "    镜像就绪" 'DarkGray'
    }
}

# ---------------------------------------------------------- 4) 生成配置
if ($WithToken -and -not $Token) { $Token = New-RandToken }
$cfgDataPath = if ($isContainer) { '/opt/searchd/data' } else { $DataDir.Replace('\', '/') }
$cfgToken = if ($Token) { $Token } else { '' }

Step "生成配置 $ConfigPath"
if ((Test-Path $ConfigPath) -and -not $Force) {
    Say "    已存在，保留不覆盖（要重建加 -Force）" 'DarkGray'
    # 已存在时尊重原配置：若调用方给了 -Port，提示可能不一致
    $existing = Get-Content -LiteralPath $ConfigPath -Raw -ErrorAction SilentlyContinue
    if ($existing -and ($existing -notmatch [regex]::Escape("$Port"))) {
        Say ("    注意：已存在配置里的端口可能与 -Port {0} 不一致" -f $Port) 'Yellow'
    }
} else {
    if ($cfgToken) {
        $tokenBlock = '  token: "' + $cfgToken + '"    # 鉴权：Authorization: Bearer <token> 或 X-API-Token'
    } else {
        $tokenBlock = '  token: ""                     # 非空则开启鉴权'
    }
    $yaml = @"
# searchd 配置 —— 由 skill/searchd/scripts/install.ps1 生成（$(Get-Date -Format 'yyyy-MM-dd HH:mm:ss')）
# 所有字段都有内置默认值，这里只写关键项；也可用 SEARCHD_ 前缀环境变量覆盖。
server:
  addr: "$cfgAddr"
  query_timeout: 5s
  ingest_timeout: 300s          # 长 bulk 用这个，别调 HTTP WriteTimeout
  max_body_bytes: 33554432      # 32MB
$tokenBlock

data:
  path: "$cfgDataPath"
  sync: interval
  segment_docs: 25000
  merge_max_docs: 50000         # 控制合并内存峰值
  docstore_cache_bytes: 67108864
  strip_html: false             # true = 写入时自动把可检索字段的 HTML 清洗成纯文本

search:
  warmup_terms: 200             # 启动后预热热词，降低首查延迟
  postings_cache_blocks: 4096

suggest:
  enabled: true
  refresh_interval: 5s
  pinyin: true

auto_tags:
  enabled: true                 # 写入时自动提取标签（v1.0.4+）
  size: 5
  index: false

log:
  level: info
  slow_query_ms: 50
  access_log: true

runtime:
  gc_percent: 50                # 越小堆越紧凑、GC 更频繁
  memory_limit_mb: 0            # 0 = 不限；不要设得接近存活堆
  free_os_memory_seconds: 300
"@
    [IO.File]::WriteAllText($ConfigPath, $yaml, (New-Object Text.UTF8Encoding($false)))
    Say "    已写入" 'DarkGray'
}

# 容器模式：compose 文件也生成一份（build + 挂载配置与数据）
if ($Mode -eq 'compose') {
    Step "生成 compose 文件 $ComposePath"
    $composeBody = @"
# 由 install.ps1 生成：挂载宿主机配置与数据目录
services:
  searchd:
    image: $ImageName
    container_name: $ContainerName
    restart: unless-stopped
    ports:
      - "$Port:18888"
    environment:
      TZ: Asia/Shanghai
    volumes:
      - "$($DataDir.Replace('\', '/')):/opt/searchd/data"
      - "$($ConfigPath.Replace('\', '/')):/etc/searchd/config.yaml:ro"
"@
    [IO.File]::WriteAllText($ComposePath, $composeBody, (New-Object Text.UTF8Encoding($false)))
    Say "    已写入" 'DarkGray'
}

# ---------------------------------------------------------- 5) 启动
$started = $false
if ($NoStart) {
    Say "  * -NoStart：跳过启动" 'DarkGray'
} else {
    switch ($Mode) {
        'go' {
            Step "启动进程"
            $p = Start-Process -FilePath $ExePath -ArgumentList @('-config', $ConfigPath) `
                 -RedirectStandardOutput $LogPath -RedirectStandardError $ErrPath `
                 -WorkingDirectory $InstallDir -PassThru
            Set-Content -LiteralPath $PidPath -Value $p.Id -Encoding ascii
            $started = $true
            Say ("    pid {0}" -f $p.Id) 'DarkGray'
        }
        'binary' {
            Step "启动进程"
            $p = Start-Process -FilePath $ExePath -ArgumentList @('-config', $ConfigPath) `
                 -RedirectStandardOutput $LogPath -RedirectStandardError $ErrPath `
                 -WorkingDirectory $InstallDir -PassThru
            Set-Content -LiteralPath $PidPath -Value $p.Id -Encoding ascii
            $started = $true
            Say ("    pid {0}" -f $p.Id) 'DarkGray'
        }
        'docker' {
            Step "启动容器 $ContainerName"
            & docker rm -f $ContainerName 2>&1 | Out-Null
            $args = @('run', '-d', '--name', $ContainerName, '--restart', 'unless-stopped',
                      '-p', ("{0}:18888" -f $Port),
                      '-v', ("{0}:/opt/searchd/data" -f $DataDir),
                      '-v', ("{0}:/etc/searchd/config.yaml:ro" -f $ConfigPath),
                      '-e', 'TZ=Asia/Shanghai')
            & docker @args $ImageName | Out-Null
            if ($LASTEXITCODE -ne 0) { Fail "docker run 失败" "手动排查：docker logs $ContainerName" }
            $started = $true
            Say "    容器已启动" 'DarkGray'
        }
        'compose' {
            Step "docker compose up -d"
            & docker compose -f $ComposePath up -d 2>&1 | Out-Null
            if ($LASTEXITCODE -ne 0) { Fail "docker compose up 失败" "手动执行：docker compose -f $ComposePath up -d" }
            $started = $true
            Say "    容器已启动" 'DarkGray'
        }
    }
}

# ---------------------------------------------------------- 6) 自检
if (-not $started) {
    Say ""
    Say "已准备完成（未启动）。启动命令：" 'Yellow'
    if ($Mode -eq 'docker') {
        Say ("  docker run -d --name {0} -p {1}:18888 -v `"{2}:/opt/searchd/data`" -v `"{3}:/etc/searchd/config.yaml:ro`" {4}" -f $ContainerName, $Port, $DataDir, $ConfigPath, $ImageName)
    } elseif ($Mode -eq 'compose') {
        Say ("  docker compose -f {0} up -d" -f $ComposePath)
    } else {
        Say ("  {0} -config {1}" -f $ExePath, $ConfigPath)
    }
    Say ""
    Say "接入信息："
    Say ("  接口:   {0}" -f $BaseURL)
    Say ("  管理台: {0}/admin" -f $BaseURL)
    Say ("  配置:   {0}" -f $ConfigPath)
    Say ("  数据:   {0}" -f $DataDir)
    exit 0
}

Step ("健康自检（最多 {0}s）" -f $WaitSeconds)
$deadline = (Get-Date).AddSeconds($WaitSeconds)
$health = $null
while ((Get-Date) -lt $deadline) {
    try {
        $health = Invoke-RestMethod -Uri ("{0}/healthz" -f $BaseURL) -TimeoutSec 2
        if ($health.status -eq 'ok') { break }
    } catch { }
    Start-Sleep -Milliseconds 500
}

if (-not $health -or $health.status -ne 'ok') {
    Say ""
    Say "服务没有在预期时间内就绪" 'Red'
    if ($isContainer) {
        Say ("  容器日志：docker logs --tail 30 {0}" -f $ContainerName) 'Yellow'
        & docker logs --tail 30 $ContainerName 2>&1 | ForEach-Object { Say ("    " + $_) 'DarkGray' }
        Say ("  容器状态：docker ps -a --filter name={0}" -f $ContainerName) 'Yellow'
    } else {
        foreach ($lf in @($ErrPath, $LogPath)) {
            if (Test-Path $lf) {
                Say ("  日志尾部 {0}:" -f $lf) 'Yellow'
                Get-Content -LiteralPath $lf -Tail 20 -ErrorAction SilentlyContinue | ForEach-Object { Say ("    " + $_) 'DarkGray' }
            }
        }
    }
    Say ""
    Say "常见原因：" 'Yellow'
    Say "  - 端口被占用            → 换端口：-Port 19000"
    Say "  - 数据目录不可写        → 换目录：-InstallDir D:\searchd"
    Say "  - 配置解析失败          → 删掉 config.yaml 后加 -Force 重跑"
    Say "  - 容器内路径写错        → 容器必须用 /opt/searchd/data（脚本已处理）"
    exit 1
}

Say ""
Say "部署成功" 'Green'
Say ("  版本:     {0}" -f $health.version)
Say ("  接口:     {0}" -f $BaseURL)
Say ("  管理台:   {0}/admin" -f $BaseURL)
Say ("  健康检查: {0}/healthz" -f $BaseURL)
Say ("  配置:     {0}" -f $ConfigPath)
Say ("  数据:     {0}" -f $DataDir)
if ($cfgToken) {
    Say ("  token:    {0}" -f $cfgToken) 'Yellow'
    Say "            （已写入配置；客户端用 Authorization: Bearer 或 X-API-Token）" 'DarkGray'
}
Say ""
Say "下一步（可选）：" 'Cyan'
Say ("  # 16 项冒烟（只写临时索引，跑完自动清理）")
Say ("  powershell -File {0} -Base {1}" -f (Join-Path $PSScriptRoot 'smoke.ps1'), $BaseURL)
Say "  # 停止服务"
if ($isContainer) { Say ("  docker stop {0}" -f $ContainerName) }
else { Say ("  Stop-Process -Id (Get-Content `"{0}`")" -f $PidPath) }
Say ""
exit 0
