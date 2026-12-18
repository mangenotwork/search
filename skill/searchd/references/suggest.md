# 联想补全（suggest）

> 🌐 **中文** | [English](suggest.en.md)

搜索框"输入即提示"用这个接口。它与搜索的关键区别：**不经过查询分析链**，
直接对词典里的 term 做前缀匹配（中文）或走预生成的拼音键（英文/拼音）。

## 1. 接口

```bash
curl -s -G "http://127.0.0.1:18888/v1/indices/blog/suggest" \
  --data-urlencode "q=泛" --data-urlencode "size=10" --data-urlencode "fields=title"
```

| 参数 | 默认 | 说明 |
|---|---|---|
| `q` | — | 用户当前输入的前缀 |
| `size` | 10 | 返回条数，最大 50（超出夹到 50） |
| `fields` | 全部 | 只在指定字段出现过的词（逗号分隔） |
| `type` | auto | `auto`：含中文→词项前缀；纯 ASCII→拼音。也可强制 `term` / `pinyin` |
| `empty` | true | `q` 为空时是否返回（热门词或空数组） |

响应：

```json
{"code":0,"data":{
  "items":[
    {"text":"泛","df":37,"fields":["content","title"],"matched_by":"term"},
    {"text":"泛化","df":12,"fields":["content"],"matched_by":"term"}
  ],
  "mode":"term","pinyin_available":true,"q":"泛","stale_ms":113,"truncated":false}}
```

| 字段 | 含义 |
|---|---|
| `items[].text` | 候选词条（**这就是你要显示在输入框下方的文本**） |
| `items[].df` | 文档频率（热度近似）。候选已按 df 降序 |
| `items[].fields` | 该词出现在哪些字段（用于提示"来自标题/正文"） |
| `items[].matched_by` | `term` / `full_pinyin` / `initials`（拼音命中时告知匹配方式） |
| `mode` | 本次使用的模式：`term` / `pinyin` / `fallback` |
| `pinyin_available` | 拼音索引是否可用（未启用或超内存被降级时为 false） |
| `stale_ms` | 联想索引距上次构建的毫秒数 |
| `truncated` | 遍历节点过多被截断（结果可能不全） |

## 2. 三种匹配模式怎么选

| 用户输入 | `type=auto` 行为 | 建议 |
|---|---|---|
| 中文（`泛`、`北`） | 词项前缀 | 直接用 auto |
| 纯 ASCII（`fucai`、`fx`） | 拼音（全拼或首字母） | 直接用 auto |
| 混排 / 想强制 | 按 `type` 指定 | 需要"只按词项"时 `type=term` |

**重要**：词项前缀匹配的是**词典里真实存在的 term**。中文分词后 `泛型` 可能被切成 `泛`+`型`，
所以 `q=泛型` 可能没有候选，而 `q=泛` 有。设计输入框时：

- 用**用户输入的前 1–3 个字**做前缀（不要等用户输入完整词）；
- 中文输入法场景下，输入到第一个完整字就可以请求；
- 若某个前缀查不到候选，直接显示空下拉（不要显示错误）。

## 3. 拼音能力

- **全拼**：`fucai` → `福彩`
- **首字母**：`fc` → `福彩`（也可能同时命中 `房产` 等，按 df 排序）
- 多音字：默认取主读音；开启 `suggest.pinyin_polyphonic` 后会生成变体（数量受 `pinyin_max_variants` 限制）
- 拼音词条长度上限 `suggest.pinyin_key_max_bytes`（默认 64 字节），过长的词不建拼音键

判断是否支持拼音：看响应里的 `pinyin_available`。为 false 时不要把拼音提示做进 UI。

## 4. 新鲜度与刷新

- 联想索引由**段内词典**构建，写入后需要一次构建才能出现。
- 默认 `suggest.refresh_interval` 到点后，下一次请求会顺带重建（配置示例里常设 2s–5s）。
- 想**立刻**可见：`POST /v1/indices/<name>/suggest/reload`。
- `stale_ms` 可用于前端提示"候选可能略滞后"，一般不需要展示。

> 注意：联想索引包含已落段的词典与内存表词条；刚写入、尚未落段但仍在内存表的词，
> 在重建联想后即可出现（reload 会取一致快照）。

## 5. 前端接入要点

```js
// 防抖 200ms，最少 1 个字符再请求
const suggest = debounce(async (prefix) => {
  const url = `/api/suggest?q=${encodeURIComponent(prefix)}`;   // 走你自己的后端代理
  const res = await fetch(url);
  const json = await res.json();
  renderDropdown(json.data.items, json.data.mode);
}, 200);
```

- **走自己的后端代理**，不要让浏览器直连 searchd（避免 token 暴露）。
- 请求要可取消：用户继续输入时丢弃旧响应（用 `AbortController` 或比较序号）。
- 候选点击后**不要**把候选词直接当 `q` 用如果它被分词切断（如候选 `泛`）——
  更稳的做法是：候选点击后用 `text` 去搜索（`q=泛`），或让后端把它扩成完整短语。
- 下拉里展示 `df` 可以做"热度"提示，但别展示给终端用户看原始数字，转成"热门"标记即可。

## 6. 空输入与热门词

`q` 为空 + `empty=true` 时，服务可能返回热门词（按 `suggest.empty_query_top` 配置），
也可能返回空数组。**不要假设一定有内容**，两种情况都要处理。

## 7. 排查

| 现象 | 可能原因 | 处理 |
|---|---|---|
| `items` 恒为空 | 前缀不是词典里的 term 前缀（中文被切词） | 换更短前缀；确认词是否真实入索引 |
| `mode=fallback` | 前缀树不可用（内存超限降级） | 提高 `suggest.memory_bytes`，或接受降级 |
| `pinyin_available=false` | 拼音被禁用或超内存 | 检查 `suggest.pinyin` / 内存上限 |
| 新词查不到 | 联想索引还没重建 | `POST /suggest/reload` 或等 `refresh_interval` |
| `truncated=true` | 前缀覆盖词太多 | 让用户多输入一个字符，或调大 `suggest.max_visit_nodes` |
