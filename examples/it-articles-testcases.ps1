# 知识文章语料全接口测试脚本（Windows PowerShell，兼容 5.1 与 7.x）
#
# 用法（在 PowerShell 里）：
#   powershell.exe -NoProfile -ExecutionPolicy Bypass -File .\examples\it-articles-testcases.ps1
#   或（已允许执行策略时）.\examples\it-articles-testcases.ps1
#
# 说明：
#   - 请求统一走 curl.exe（Windows 10+ 自带），避免 Invoke-WebRequest 在 5.1 下的编码/错误响应问题；
#   - 只读取正式索引 it-articles；写入类用例跑在临时索引 demo 上，结束时删除。

param(
    [string]$Base = $(if ($env:BASE) { $env:BASE } else { "http://127.0.0.1:18888" }),
    [string]$Index = $(if ($env:IDX) { $env:IDX } else { "it-articles" }),
    [string]$Demo = $(if ($env:DEMO) { $env:DEMO } else { "demo" })
)

$script:Pass = 0
$script:Fail = 0
$script:Failures = @()
$script:TmpDir = Join-Path ([IO.Path]::GetTempPath()) ("searchd-cases-" + [guid]::NewGuid().ToString("N").Substring(0, 8))
New-Item -ItemType Directory -Force -Path $script:TmpDir | Out-Null
$script:BodySeq = 0

function Enc([string]$s) { [uri]::EscapeDataString($s) }

# Raw <method> <path+query> [body] -> @(状态码, 响应文本)
function Raw([string]$method, [string]$path, [string]$body = $null) {
    $outFile = Join-Path $script:TmpDir ("out-" + $script:BodySeq + ".txt")
    $script:BodySeq++
    $args = @('-s', '-S', '-X', $method, "$Base$path", '-o', $outFile, '-w', '%{http_code}')
    if ($null -ne $body -and $body -ne '') {
        $bodyFile = Join-Path $script:TmpDir ("body-" + $script:BodySeq + ".json")
        # UTF-8 无 BOM：服务端按 UTF-8 解析
        [IO.File]::WriteAllText($bodyFile, $body, (New-Object Text.UTF8Encoding($false)))
        $args += @('-H', 'Content-Type: application/json; charset=utf-8', '--data-binary', "@$bodyFile")
    }
    $codeText = & curl.exe @args
    $status = 0
    if ($codeText) { $status = [int]($codeText.Trim()) }
    $text = ''
    if (Test-Path $outFile) {
        $text = [IO.File]::ReadAllText($outFile, [Text.Encoding]::UTF8)
        Remove-Item -Force $outFile -ErrorAction SilentlyContinue
    }
    return @($status, $text)
}

function Search([string]$index, [string]$q, [hashtable]$extra = @{}) {
    $parts = @("q=$(Enc $q)")
    foreach ($k in $extra.Keys) { $parts += "$k=$(Enc ([string]$extra[$k]))" }
    $path = "/v1/indices/$index/search?" + ($parts -join "&")
    return Raw "GET" $path
}

function Suggest([string]$index, [string]$q, [hashtable]$extra = @{}) {
    $parts = @("q=$(Enc $q)")
    foreach ($k in $extra.Keys) { $parts += "$k=$(Enc ([string]$extra[$k]))" }
    $path = "/v1/indices/$index/suggest?" + ($parts -join "&")
    return Raw "GET" $path
}

function DocTerms([string]$index, [string]$key, [string]$terms, [string]$fields = "") {
    $path = "/v1/indices/$index/docs/$(Enc $key)/terms?terms=$(Enc $terms)"
    if ($fields) { $path += "&fields=$(Enc $fields)" }
    return Raw "GET" $path
}

function Check([string]$desc, [string]$want, $resp) {
    $status = $resp[0]; $text = [string]$resp[1]
    if ($text.Contains($want)) {
        $script:Pass++
        $preview = if ($text.Length -gt 120) { $text.Substring(0, 120) + "..." } else { $text }
        Write-Host ("  ok   {0,-40} [{1}] {2}" -f $desc, $status, $preview)
    } else {
        $script:Fail++
        $script:Failures += $desc
        $preview = if ($text.Length -gt 220) { $text.Substring(0, 220) + "..." } else { $text }
        Write-Host ("  FAIL {0,-40} 期望含 [{1}] 实际[{2}] {3}" -f $desc, $want, $status, $preview) -ForegroundColor Red
    }
}

function CheckAbsent([string]$desc, [string]$notWant, $resp) {
    $text = [string]$resp[1]
    if (-not $text.Contains($notWant)) {
        $script:Pass++
        Write-Host ("  ok   {0,-40} [{1}] 不含 {2}" -f $desc, $resp[0], $notWant)
    } else {
        $script:Fail++
        $script:Failures += $desc
        Write-Host ("  FAIL {0,-40} 不应含 {1}" -f $desc, $notWant) -ForegroundColor Red
    }
}

function CheckStatus([string]$desc, [string]$wantCode, $resp) {
    if ([string]$resp[0] -eq $wantCode) {
        $script:Pass++
        Write-Host ("  ok   {0,-40} [{1}]" -f $desc, $resp[0])
    } else {
        $script:Fail++
        $script:Failures += $desc
        Write-Host ("  FAIL {0,-40} 期望状态 {1}，实际 {2}" -f $desc, $wantCode, $resp[0]) -ForegroundColor Red
    }
}

Write-Host "目标: $Base  语料索引: $Index  临时索引: $Demo`n"

# ---------- 0. 前置 ----------
$h = Raw "GET" "/healthz"
if ($h[0] -ne 200) {
    Write-Host "服务未就绪（HTTP $($h[0])），请先启动 searchd" -ForegroundColor Red
    exit 1
}

# ---------- 1. 健康与运维 ----------
Write-Host "`n== 1. 健康与运维 =="
Check "GET /healthz"            '"status":"ok"'      $h
Check "GET /"                   '"service":"searchd"' (Raw "GET" "/")
Check "GET /v1/indices"         $Index                (Raw "GET" "/v1/indices")
Check "GET stats docs=430"      '"docs":430'          (Raw "GET" "/v1/indices/$Index/stats")
Check "stats 含 memory"         'heap_alloc_mb'       (Raw "GET" "/v1/indices/$Index/stats")
Check "索引详情含 schema"        'default_fields'      (Raw "GET" "/v1/indices/$Index")

# ---------- 2. 索引管理 ----------
Write-Host "`n== 2. 索引管理 =="
Raw "DELETE" "/v1/indices/$Demo" | Out-Null
$schema = @'
{
  "dynamic": true,
  "default_fields": ["title","content"],
  "fields": {
    "title":    {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":  {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "author":   {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "tags":     {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "tags_raw": {"indexed":false,"stored":true,"weight":1.0,"analyzer":"keyword","multi_value":true},
    "subtitle": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh","multi_value":false}
  }
}
'@
Check "创建索引（动态+多值+单值）" '"created":true'    (Raw "PUT" "/v1/indices/$Demo" $schema)
Check "重复创建 → 409"           '"code":409'         (Raw "PUT" "/v1/indices/$Demo" $schema)
Check "非法 JSON → 400"          '"code":400'         (Raw "PUT" "/v1/indices/bad-json-idx" '{"fields":')
Check "非法 analyzer → 400"       'analyzer'           (Raw "PUT" "/v1/indices/bad-an" '{"fields":{"t":{"indexed":true,"stored":true,"analyzer":"nosuch"}}}')
Check "schema 回读 multi_value"  '"multi_value"'       (Raw "GET" "/v1/indices/$Demo")

# ---------- 3. 文档 CRUD ----------
Write-Host "`n== 3. 文档 CRUD =="
$d1 = @'
{"url":"https://example.com/doc/1","order_int":0.8,"timestamp":1765400000,
 "fields":{"title":"Go 泛型编程实战","content":"泛型的类型参数与约束是核心能力",
           "author":"mangenotwork","tags":["Go","泛型"],"extra_field":"动态字段内容"}}
'@
Check "写入文档"                  '"code":0'           (Raw "PUT" "/v1/indices/$Demo/docs/d1" $d1)
Check "读取文档"                  '"key":"d1"'         (Raw "GET" "/v1/indices/$Demo/docs/d1")
Check "include_fields=title"      '"title"'           (Raw "GET" "/v1/indices/$Demo/docs/d1?include_fields=title")
Check "覆盖写入 Redis"            '"code":0'           (Raw "PUT" "/v1/indices/$Demo/docs/d2" '{"fields":{"title":"Redis 客户端封装","content":"连接池与命令封装"}}')
Check "覆盖后新词可搜（命中 d2）"  '"key":"d2"'        (Search $Demo "Redis" @{ with_fields = "true" })
Check "删除不存在的文档（幂等）"    '"deleted":false'    (Raw "DELETE" "/v1/indices/$Demo/docs/no-such")

# ---------- 4. 批量写入 ----------
Write-Host "`n== 4. 批量写入 =="
$nd = @(
    '{"key":"b1","fields":{"title":"批量一","content":"Kafka 消息队列"}}'
    '{"key":"b2","fields":{"title":"批量二","content":"RabbitMQ 消息队列"}}'
) -join "`n"
$ndDel = $nd + "`n" + '{"delete":{"key":"b1"}}'
Check "bulk NDJSON received=3"    '"received":3'      (Raw "POST" "/v1/indices/$Demo/docs/bulk" $ndDel)
Check "bulk 删除行生效 → 404"      '"code":404'        (Raw "GET" "/v1/indices/$Demo/docs/b1")
Check "bulk 坏行 failed=1"        '"failed":1'        (Raw "POST" "/v1/indices/$Demo/docs/bulk" (@('{"key":"ok1","fields":{"title":"合法行"}}', '{ bad json', '{"key":"ok2","fields":{"title":"另一个合法行"}}') -join "`n"))

# ---------- 5. 搜索语法 ----------
Write-Host "`n== 5. 搜索语法（真实语料） =="
Check "单词 泛型"                 '"total"'           (Search $Index "泛型")
Check "多词 OR"                   '"total"'           (Search $Index "泛型 约束")
Check "必须包含 +泛型"            '"total"'           (Search $Index "+泛型")
Check "排除 -约束"                '"total"'           (Search $Index "泛型 -约束")
Check "字段限定 topic:"          '"total":3'         (Search $Index "topic:Go泛型编程实战")
Check "未知字段 → 400"           '未知字段'           (Search $Index "not_a_field:泛")
Check "fields=title"              '"total"'           (Search $Index "泛型" @{ fields = "title" })
Check "短语"                      '"total"'           (Search $Index '"类型参数"')
Check "混合语法"                  '"total"'           (Search $Index "+泛型 -测试 topic:Go泛型编程实战")
Check "空查询 → 400"             '"code":400'        (Raw "GET" "/v1/indices/$Index/search")
Check "超长查询 → 400"           '查询过长'           (Search $Index ("泛" * 600))

# ---------- 6. 搜索参数 ----------
Write-Host "`n== 6. 搜索参数 =="
Check "翻页 page=2"               '"page":2'          (Search $Index "Go" @{ size = 5; page = 2 })
Check "深分页 → 400"             '深分页'             (Search $Index "Go" @{ size = 100; page = 2000 })
Check "size 夹取 ≤100"           '"hits"'            (Search $Index "Go" @{ size = 1000 })
Check "sort=score"                '"score"'           (Search $Index "泛型" @{ sort = "score" })
Check "sort=time"                 '"timestamp"'       (Search $Index "Go" @{ sort = "time" })
Check "sort=rel"                  '"rel_score"'       (Search $Index "泛型" @{ sort = "rel" })
Check "sort=freq"                 '"score"'           (Search $Index "泛型" @{ sort = "freq" })
Check "sort=order"                '"order_int"'       (Search $Index "Go" @{ sort = "order" })
Check "with_fields"               '"fields"'          (Search $Index "泛型" @{ with_fields = "true" })
Check "positions=true"            '"matches"'         (Search $Index "泛型" @{ positions = "true" })
CheckAbsent "positions 默认关闭"  '"matches"'         (Search $Index "泛型" @{ size = 1 })
Check "高亮（JSON 转义后为 u003cem）" 'u003cem'     (Search $Index "泛型" @{ highlight = "true" })
Check "高亮限定字段"             '"content"'          (Search $Index "泛型" @{ highlight = "true"; hl_fields = "content" })
Check "hl_size/hl_gap"            '"highlight"'       (Search $Index "泛型" @{ highlight = "true"; hl_fields = "content"; hl_size = 40; hl_gap = 1; hl_fragments = 1 })
Check "BM25 覆盖 k1/b"            '"hits"'            (Search $Index "泛型" @{ k1 = 2.0; b = 0.5 })

# ---------- 7. 相关性 ----------
Write-Host "`n== 7. 相关性排序 =="
Check "分数降序"                  '"score"'           (Search $Index "泛型" @{ size = 10 })
Check "三版本 topic 命中 3 条"    '"total":3'         (Search $Index "topic:Go泛型编程实战")
Check "零命中 total=0"            '"total":0'         (Search $Index "qqzzzzkk")
Raw "PUT" "/v1/indices/$Demo/docs/tw-title" '{"fields":{"title":"权重词比较","content":"无关内容"}}' | Out-Null
Raw "PUT" "/v1/indices/$Demo/docs/tw-body"  '{"fields":{"title":"无关标题","content":"权重词比较 权重词比较 两次"}}' | Out-Null
Check "标题权重高者排第一"         '"key":"tw-title"'  (Search $Demo "权重词比较" @{ size = 5 })

# ---------- 8. 位置查询 B 端点 ----------
Write-Host "`n== 8. 位置查询（B 端点） =="
Check "单词位置"                  '"positions"'       (DocTerms $Index "001-Go泛型编程实战v2.md" "泛")
Check "多词位置"                  '"positions"'       (DocTerms $Index "001-Go泛型编程实战v2.md" "泛,类型")
Check "限定字段 title"            '"field":"title"'   (DocTerms $Index "001-Go泛型编程实战v2.md" "泛" "title")
Check "文档不存在 → 404"         '"code":404'        (DocTerms $Index "不存在的文档.md" "泛")
Check "缺 terms → 400"           '"code":400'        (Raw "GET" "/v1/indices/$Index/docs/$(Enc '001-Go泛型编程实战v2.md')/terms")

# ---------- 9. 联想 ----------
Write-Host "`n== 9. 联想 =="
Check "词项前缀 泛"               '"items"'           (Suggest $Index "泛" @{ size = 5 })
Check "全拼 faxian"               'full_pinyin'       (Suggest $Index "faxian")
Check "首字母 fx"                 'initials'          (Suggest $Index "fx")
Check "强制 type=term"            '"mode":"term"'     (Suggest $Index "fan" @{ type = "term" })
Check "强制 type=pinyin"          '"mode":"pinyin"'   (Suggest $Index "faxian" @{ type = "pinyin" })
Check "候选带 fields/df"          '"df"'              (Suggest $Index "泛" @{ size = 3 })
Check "字段过滤 fields=title"     '"items"'           (Suggest $Index "泛" @{ fields = "title" })
Check "size 上限 ≤50"             '"items"'           (Suggest $Index "泛" @{ size = 100 })
Check "空前缀"                    '"items"'           (Suggest $Index "" @{ empty = "true" })
Check "无结果前缀"                '"items":[]'        (Suggest $Index "qqzzzz")
Raw "PUT" "/v1/indices/$Demo/docs/reload-1" '{"fields":{"title":"zreloadtest999","content":"验证联想刷新"}}' | Out-Null
CheckStatus "POST /suggest/reload 200" "200"           (Raw "POST" "/v1/indices/$Demo/suggest/reload" '')
Check "reload 后新词可联想"        'zreloadtest'       (Suggest $Demo "zreloadtest")

# ---------- 10. 多值字段 ----------
Write-Host "`n== 10. 多值字段 =="
Raw "PUT" "/v1/indices/$Demo/docs/mv1" '{"fields":{"title":"多值字段验证","tags":["Go语言","泛型编程","并发模型"],"tags_raw":["Go语言","泛型编程","并发模型"]}}' | Out-Null
Check "多值每个值入索引 Go语言"     '"key":"mv1"'       (Search $Demo "tags:Go语言")
Check "多值每个值入索引 泛型"       '"key":"mv1"'       (Search $Demo "泛型编程" @{ fields = "tags" })
Check "多值高亮返回数组"           'tags'             (Search $Demo "泛型编程" @{ fields = "tags"; highlight = "true"; hl_fields = "tags" })
Check "value_index=1"              '"value_index":1'  (DocTerms $Demo "mv1" "泛型编程" "tags")
Raw "PUT" "/v1/indices/$Demo/docs/mv2" '{"fields":{"title":"跨值位置","tags":["并发调度","模型"],"tags_raw":["并发调度","模型"]}}' | Out-Null
Check "不同值各自命中"             '"positions"'       (DocTerms $Demo "mv2" "并发,模型" "tags")
Check "单值字段拒绝数组 → 400"     '不允许多值'        (Raw "PUT" "/v1/indices/$Demo/docs/sv1" '{"fields":{"subtitle":["a","b"]}}')

# ---------- 11.5 标签聚合（v1.0.6） ----------
Write-Host "`n== 11.5 标签聚合 =="
Check "标签 TopN（topic）"        '"order_by":"count"'  (Raw "GET" "/v1/indices/$Index/tags/top?field=topic&size=20")
Check "扫描路径（未进倒排 keyword）" '"source":"scan"'    (Raw "GET" "/v1/indices/$Demo/facets?fields=tags_raw&size=5")
Check "多字段 facet"             '"facets"'             (Raw "GET" "/v1/indices/$Index/facets?fields=topic,file_type&size=5")
Check "分组统计（file_type）"     '"group_by":"file_type"' (Raw "GET" "/v1/indices/$Index/facets?fields=topic&group_by=file_type&group_size=5")
Check "聚合 size 越界 → 400"     '"code":400'           (Raw "GET" "/v1/indices/$Index/facets?fields=topic&size=999")

# ---------- 11. 错误与边界 ----------
Write-Host "`n== 11. 错误与边界 =="
Check "索引不存在 → 404"          '"code":404'        (Raw "GET" "/v1/indices/nope/stats")
Check "文档不存在 → 404"          '"code":404'        (Raw "GET" "/v1/indices/$Demo/docs/no-such")
Check "未知路由 → 404"            '接口不存在'         (Raw "GET" "/v1/nope")
CheckStatus "方法错误 → 405"       "405"               (Raw "POST" "/v1/indices/$Index/search?q=x" '')
Check "写入非法 JSON → 400"       '"code":400'        (Raw "PUT" "/v1/indices/$Demo/docs/bad1" '{"fields":')

# ---------- 12. 一致性 ----------
Write-Host "`n== 12. 一致性（重建） =="
$before = Search $Index "泛型" @{ size = 10 }
Raw "POST" "/v1/indices/$Index/rebuild" '' | Out-Null
$after = Search $Index "泛型" @{ size = 10 }
$keysOf = { param($t2) ([regex]::Matches($t2, '"key":"([^"]*)"') | ForEach-Object { $_.Groups[1].Value }) -join "|" }
$b = & $keysOf $before[1]
$a = & $keysOf $after[1]
if ($b -eq $a) {
    $script:Pass++; Write-Host "  ok   重建前后命中 key 顺序完全一致"
} else {
    $script:Fail++; $script:Failures += "重建前后一致"
    Write-Host "  FAIL 重建前后 key 不一致`n  before: $b`n  after : $a" -ForegroundColor Red
}
Check "重建后 mem_docs=0"          '"mem_docs":0'      (Raw "GET" "/v1/indices/$Index/stats")

# ---------- 13. 清理 ----------
Write-Host "`n== 13. 清理临时索引 =="
Raw "DELETE" "/v1/indices/$Demo" | Out-Null
Check "临时索引已删除 → 404"       '"code":404'        (Raw "GET" "/v1/indices/$Demo")

Remove-Item -Recurse -Force $script:TmpDir -ErrorAction SilentlyContinue

Write-Host ("`n===== 结果: 通过 {0} / 失败 {1} =====" -f $script:Pass, $script:Fail)
if ($script:Fail -gt 0) {
    Write-Host "失败用例:" -ForegroundColor Red
    $script:Failures | ForEach-Object { Write-Host "  - $_" -ForegroundColor Red }
    exit 1
}
exit 0
