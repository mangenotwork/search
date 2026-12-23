<#
searchd 冒烟验证脚本（Windows PowerShell 5.1+）

用途：在接入前验证 searchd 可用，以及"写入→搜索→高亮→位置→联想→标签聚合→删除"整条链路正常。
特点：所有写操作都落在临时索引上，跑完自动删除，不会碰你的业务索引。

用法：
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File smoke.ps1 -Base http://127.0.0.1:18888
  powershell.exe -NoProfile -ExecutionPolicy Bypass -File smoke.ps1 -Base http://127.0.0.1:18888 -Token your-token

参数：
  -Base   服务地址（默认 http://127.0.0.1:18888）
  -Token  鉴权 token（服务开启鉴权时必填）
  -Index  临时索引名（默认 skill-smoke，跑完会删除）
  -Keep   跑完不删除临时索引（便于人工看数据）

退出码：0 = 全部通过；1 = 有失败。
#>
param(
    [string]$Base = $(if ($env:SEARCHD_BASE) { $env:SEARCHD_BASE } else { "http://127.0.0.1:18888" }),
    [string]$Token = $(if ($env:SEARCHD_TOKEN) { $env:SEARCHD_TOKEN } else { "" }),
    [string]$Index = "skill-smoke",
    [switch]$Keep
)

$ErrorActionPreference = "Stop"
$script:Pass = 0
$script:Fail = 0
$script:Failures = @()
$script:Tmp = Join-Path ([IO.Path]::GetTempPath()) ("searchd-smoke-" + [guid]::NewGuid().ToString("N").Substring(0, 8))
New-Item -ItemType Directory -Force -Path $script:Tmp | Out-Null
$script:Seq = 0

function Enc([string]$s) { [uri]::EscapeDataString($s) }

# Raw <method> <path> [body] -> @(状态码, 响应文本)
function Raw([string]$method, [string]$path, [string]$body = $null) {
    $out = Join-Path $script:Tmp ("o" + $script:Seq + ".txt")
    $script:Seq++
    $args = @('-s', '-S', '-X', $method, "$Base$path", '-o', $out, '-w', '%{http_code}')
    if ($null -ne $body -and $body -ne '') {
        $bf = Join-Path $script:Tmp ("b" + $script:Seq + ".json")
        [IO.File]::WriteAllText($bf, $body, (New-Object Text.UTF8Encoding($false)))
        $args += @('-H', 'Content-Type: application/json; charset=utf-8', '--data-binary', "@$bf")
    }
    if ($Token) { $args += @('-H', "Authorization: Bearer $Token") }
    $code = & curl.exe @args
    $status = 0
    if ($code) { $status = [int]($code.Trim()) }
    $text = ''
    if (Test-Path $out) {
        $text = [IO.File]::ReadAllText($out, [Text.Encoding]::UTF8)
        Remove-Item -Force $out -ErrorAction SilentlyContinue
    }
    return @($status, $text)
}

function Ok([string]$desc, [string]$want, $resp) {
    $text = [string]$resp[1]
    if ($text.Contains($want)) {
        $script:Pass++
        Write-Host ("  ok   {0,-38} [{1}]" -f $desc, $resp[0]) -ForegroundColor Green
    } else {
        $script:Fail++
        $script:Failures += $desc
        $preview = if ($text.Length -gt 200) { $text.Substring(0, 200) + "..." } else { $text }
        Write-Host ("  FAIL {0,-38} 期望含 {1} 实际[{2}] {3}" -f $desc, $want, $resp[0], $preview) -ForegroundColor Red
    }
}

Write-Host "searchd 冒烟：$Base  （临时索引 $Index）`n"

# ---- 0. 前置 ----
$h = Raw "GET" "/healthz"
if ($h[0] -ne 200 -or -not ([string]$h[1]).Contains('"status":"ok"')) {
    Write-Host "服务不可用或状态异常（HTTP $($h[0])）" -ForegroundColor Red
    Write-Host ([string]$h[1])
    exit 1
}
Write-Host "  ok   /healthz 可用" -ForegroundColor Green
$script:Pass++
$ver = [regex]::Match([string]$h[1], '"version":"([^"]+)"').Groups[1].Value
Write-Host "       版本：$ver"

# ---- 1. 建临时索引 ----
Raw "DELETE" "/v1/indices/$Index" | Out-Null
$schema = @'
{
  "dynamic": true,
  "default_fields": ["title","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content": {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":{"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"}
  }
}
'@
Ok "创建索引" '"created":true' (Raw "PUT" "/v1/indices/$Index" $schema)

# ---- 2. 写入两篇（含多值 tags）----
$d1 = '{"url":"https://example.com/a","order_int":0.9,"timestamp":1765400000,"fields":{"title":"Go 泛型编程实战","content":"泛型的类型参数与约束是核心能力","tags":["Go","泛型"],"category":"tech"}}'
$d2 = '{"url":"https://example.com/b","order_int":0.1,"timestamp":1765500000,"fields":{"title":"Redis 客户端封装","content":"连接池与命令封装实践","tags":["Redis"],"category":"ops"}}'
Ok "写入文档1" '"code":0' (Raw "PUT" "/v1/indices/$Index/docs/smoke-1" $d1)
Ok "写入文档2" '"code":0' (Raw "PUT" "/v1/indices/$Index/docs/smoke-2" $d2)

# ---- 3. 写后立即可搜 ----
$r = Raw "GET" "/v1/indices/$Index/search?q=$(Enc '泛型')&size=5"
Ok "搜索（写后可见）" '"total":1' $r

# ---- 4. 高亮 ----
$r = Raw "GET" "/v1/indices/$Index/search?q=$(Enc '泛型')&highlight=true&with_fields=true&size=5"
Ok "高亮含 em" 'u003cem' $r

# ---- 5. 位置 ----
$r = Raw "GET" "/v1/indices/$Index/search?q=$(Enc '泛型')&positions=true&size=5"
Ok "位置 matches" '"positions"' $r

# ---- 6. B 端点 ----
$r = Raw "GET" "/v1/indices/$Index/docs/smoke-1/terms?terms=$(Enc '泛')"
Ok "B 端点位置" '"matches"' $r

# ---- 7. 多值字段 ----
$r = Raw "GET" "/v1/indices/$Index/search?q=$(Enc 'tags:Go')&size=5"
Ok "多值字段检索" '"key":"smoke-1"' $r

# ---- 8. 联想 ----
Raw "POST" "/v1/indices/$Index/suggest/reload" '' | Out-Null
$r = Raw "GET" "/v1/indices/$Index/suggest?q=$(Enc '泛')&size=5"
Ok "联想词项前缀" '"items"' $r

# ---- 9. 标签聚合（v1.0.6）----
$r = Raw "GET" "/v1/indices/$Index/tags/top?field=tags&size=20"
Ok "标签 TopN（count 降序）" '"order_by":"count"' $r
$r = Raw "GET" "/v1/indices/$Index/facets?fields=tags,category&size=10"
Ok "多字段 facet" '"source":"index"' $r
$r = Raw "GET" "/v1/indices/$Index/facets?fields=tags&group_by=category&group_size=20"
Ok "分组统计" '"group_by":"category"' $r

# ---- 10. 错误分支 ----
$r = Raw "GET" "/v1/indices/$Index/search"
Ok "空 q → 400" '"code":400' $r
$r = Raw "GET" "/v1/indices/$Index/search?q=Go&page=2000&size=100"
Ok "深分页 → 400" '深分页' $r
$r = Raw "GET" "/v1/indices/no-such-index/stats"
Ok "索引不存在 → 404" '"code":404' $r

# ---- 11. 删除后不可见 ----
Ok "删除文档" '"code":0' (Raw "DELETE" "/v1/indices/$Index/docs/smoke-1")
$r = Raw "GET" "/v1/indices/$Index/search?q=$(Enc '泛型')&size=5"
Ok "删除后 total 变化" '"total":0' $r

# ---- 12. 清理 ----
if (-not $Keep) {
    Raw "DELETE" "/v1/indices/$Index" | Out-Null
    Ok "清理临时索引" '"code":404' (Raw "GET" "/v1/indices/$Index")
}
Remove-Item -Recurse -Force $script:Tmp -ErrorAction SilentlyContinue

Write-Host ("`n结果: 通过 {0} / 失败 {1}" -f $script:Pass, $script:Fail)
if ($script:Fail -gt 0) {
    Write-Host "失败项:" -ForegroundColor Red
    $script:Failures | ForEach-Object { Write-Host "  - $_" -ForegroundColor Red }
    exit 1
}
exit 0
