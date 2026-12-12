#!/usr/bin/env bash
# searchd 快速上手：建索引 → 写文档（多值）→ 搜索 → 联想 → 位置查询 → 删除。
# 用法：BASE=http://127.0.0.1:18888 ./examples/quickstart.sh
set -euo pipefail

BASE="${BASE:-http://127.0.0.1:18888}"

echo "== 创建索引 =="
curl -sS -X PUT "$BASE/v1/indices/news" -H 'Content-Type: application/json' -d '{
  "dynamic": true,
  "default_fields": ["title","author","content"],
  "fields": {
    "title":   {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh"},
    "author":  {"indexed":true,"stored":true,"weight":1.5,"analyzer":"keyword"},
    "content": {"indexed":true,"stored":true,"weight":1.0,"analyzer":"zh"},
    "tags":    {"indexed":true,"stored":true,"weight":1.2,"analyzer":"zh","multi_value":true}
  }
}'
echo

echo "== 写入文档 =="
curl -sS -X PUT "$BASE/v1/indices/news/docs/10086" -H 'Content-Type: application/json' -d '{
  "url": "https://example.com/a/10086",
  "order_int": 0.8,
  "timestamp": 1765400000,
  "fields": {
    "title": "福彩开奖结果",
    "author": ["老王"],
    "content": "本期福彩双色球开奖，福彩号码公布。",
    "tags": ["福彩", "双色球"]
  }
}'
echo

echo "== 搜索（带字段 + 高亮 + 位置） =="
curl -sS -G "$BASE/v1/indices/news/search" \
  --data-urlencode "q=福彩" --data-urlencode "with_fields=true" \
  --data-urlencode "highlight=true"
echo

echo "== 联想（词项前缀 / 拼音） =="
curl -sS -G "$BASE/v1/indices/news/suggest" --data-urlencode "q=福" --data-urlencode "size=10"
echo
curl -sS -G "$BASE/v1/indices/news/suggest" --data-urlencode "q=fucai" --data-urlencode "size=10"
echo

echo "== 位置查询 =="
curl -sS -G "$BASE/v1/indices/news/docs/10086/terms" \
  --data-urlencode "terms=福彩" --data-urlencode "fields=title,content" --data-urlencode "tags"
echo

echo "== 统计 / 删除 =="
curl -sS "$BASE/v1/indices/news/stats"
echo
curl -sS -X DELETE "$BASE/v1/indices/news/docs/10086"
echo
