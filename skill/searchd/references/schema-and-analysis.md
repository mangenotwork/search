# 字段设计、分词与索引 schema

> 🌐 **中文** | [English](schema-and-analysis.en.md)

## 1. 字段属性一览

| 属性 | 默认 | 作用 | 何时改 |
|---|---|---|---|
| `indexed` | true | 是否进倒排（能否被搜到） | 纯展示字段设 `false` |
| `stored` | true | 是否保存原文（`GET doc` / `with_fields`） | 只要检索不要原文时可关；但 `rebuild` 需要 stored |
| `positions` | true | 是否存位置（高亮、`matches`） | 不需要高亮/位置且省空间时可关 |
| `multi_value` | **true** | 是否允许数组值 | 要禁止数组必须显式 `false` |
| `html` | false | 写入前把该值当 HTML 清洗成纯文本 | 正文来自富文本/爬虫时设 `true`；或全局 `data.strip_html: true` |
| `weight` | 1.0 | BM25 字段权重 | 标题 2–3、标签 1–1.5 |
| `analyzer` | `zh` | 分词器 | 见下表 |
| `position_gap` | 100 | 多值之间的序号空洞 | 一般不用改 |

## 2. 分词器选择

| analyzer | 行为 | 适合 |
|---|---|---|
| `zh` | 中文分词（词典 + 单字回退）；英文单词也切分 | 中文正文、混合内容 |
| `en` | 按空白/标点切分并小写 | 纯英文内容、代码类 |
| `keyword` | 整串作为一个 term（不分词） | 精确匹配字段：分类、状态、slug、`topic` |

**关键事实**：`zh` 的切分结果取决于**词典是否收录**该词，因此不可预测：

| 输入 | zh 下的结果 | 原因 |
|---|---|---|
| `技术`、`编程`、`电力` | 保持完整（一个 token） | 词典收录 |
| `电力负荷预测` | 拆成 `电力`/`负荷`/`预测` | 复合短语按词切 |
| `泛型` | 拆成 `泛` + `型` | 词典未收录 → 单字回退 |
| `LSTM` | 小写化为 `lstm` | 拉丁词统一小写 |

实测验证方式：`GET /docs/{key}/terms?terms=电力负荷预测` 返回空、`terms=负荷` 有位置，
说明前者不是 token、后者是。也可以用 `GET /suggest?q=泛型` 看词典里有没有该词条（无候选 = 没收录）。

这带来三个后果：

1. **搜索长词仍可用**（多个 token 组合命中）。
2. **联想前缀要用真实词条**（词典里以某前缀开头的 term），
   用被切分前的长词做前缀会查不到 —— 这是分词机制导致的，不是 bug。
3. **枚举值不能用 `zh`**：复合值被拆、未收录词单字回退，会产生
   `category:负荷` 这类假阳性，且切分随词典变化不可复现。见下方 `keyword` 的说明。

`keyword` 字段适合"精确匹配"：`q=topic:Go泛型编程实战` 能精确命中该分类，
而 `q=topic:泛型` 不会命中（整串 token 不匹配）。代价是**没有模糊能力**：
`q=topic:技` 不命中 `技术`，联想也只能按整串前缀匹配。

**`keyword` 不做任何规范化**：不折叠大小写、不 trim 空白。`"Tech"`、`"tech"`、`" tech"` 是三个不同的值
（实测：写入 `"  技术"` 后 `cat:技术` 命中 0）。写入前请统一做 `TrimSpace` + 大小写规范化（建议一律小写）。
对照：`zh`/`en` 会把拉丁词统一小写，所以 `title:Go` 与 `title:go` 结果相同。

需要"精确筛选 + 模糊搜"时，把同一语义分两个字段：枚举字段用 `keyword` 做过滤，
正文用 `zh` 承载自然语言（命令里写 `+category:技术` 做过滤、`q=技术` 做全文搜）。
`keyword` 同时是 v1.0.6 标签聚合的前提：只有 keyword 字段能做 `/tags/top`、`/facets`。

## 3. 推荐 schema（内容站/博客）

```json
{
  "dynamic": true,
  "default_fields": ["title", "content"],
  "fields": {
    "title":      {"indexed":true,"stored":true,"positions":true,"weight":3.0,"analyzer":"zh"},
    "content":    {"indexed":true,"stored":true,"positions":true,"weight":1.0,"analyzer":"zh"},
    "summary":    {"indexed":true,"stored":true,"positions":true,"weight":1.5,"analyzer":"zh"},
    "tags":       {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true},
    "category":   {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "author":     {"indexed":true,"stored":true,"weight":1.0,"analyzer":"keyword"},
    "slug":       {"indexed":true,"stored":true,"weight":0.5,"analyzer":"keyword"},
    "cover":      {"indexed":false,"stored":true},
    "raw_html":   {"indexed":false,"stored":false}
  },
  "settings": {"k1":1.2,"b":0.75,"order_weight":0,"time_weight":0,"time_half_life_days":30}
}
```

设计理由：

- `default_fields` 只放**正文类**字段（`title`、`content`）：`q` 不带字段时搜这些；
  分类/作者/标签这类**元数据**不要放默认字段，否则会污染相关性（用 `category:技术` 显式查）。
- `cover` 只存储不检索（`indexed:false`），但设置里若要 `with_fields` 展示封面可以用它。
- `raw_html` 既不检索也不存储：正文里带 HTML 时，可以给字段设 `"html": true` 让服务端自动清洗，
  或自己先转纯文本再写 `content`（HTML 标签进倒排会占体积并干扰高亮）。
- **不要再手写标签字段**：v1.0.4 起写入时自动生成 `auto_tags`（默认开启）。
  你自己声明的 `tags` 是业务标签（用户填的），`auto_tags` 是机器提取的关键词，两者可以并存、用途不同。
- **标签/分类字段用 `keyword`**：v1.0.6 的 `/tags/top`、`/facets` 只接受 keyword 字段；
  用 `zh` 存标签会被切分成词，聚合出来的是词而不是业务标签。想让标签也能全文模糊搜时，
  额外加一个 `tags_text`（`analyzer: zh`）承载展示/搜索，用 `tags`（keyword）做筛选与聚合。

## 4. 多值字段

```json
"tags": {"indexed":true,"stored":true,"weight":1.2,"analyzer":"keyword","multi_value":true}
```

写入：`"tags": ["Go", "泛型", "并发"]`

行为：

- 每个值都独立分析入倒排；同一个词出现在不同值分别有位置。
- `tf`/文档长度按所有值合计（BM25 会把多值文档视为更长）。
- 值之间插入 `position_gap`（默认 100）个序号空洞，避免短语误判跨值相邻。
- 高亮返回**按值的数组**：`"tags":["<em>泛型</em>","并发"]`。
- `positions` 里的 `value_index` 指出在第几个值。

要禁止数组（例如 `title` 只允许单值）必须显式：

```json
"title": {"indexed":true,"stored":true,"weight":3.0,"analyzer":"zh","multi_value":false}
```

否则传 `["a","b"]` 也会被接受并入库。

## 5. 动态字段

`"dynamic": true` 时，写入一个 schema 里没声明的新字段会自动注册（默认 `indexed/stored/multi_value` 均 true、`weight=1`、`analyzer=zh`）。

- 便利：初期字段没想全也能跑。
- 代价：**隐式字段属性不可控**（比如你不想让它进默认检索，但它进了）。
- 生产建议：显式声明所有字段，`dynamic` 只作为兜底；正式上线后可以设 `false` 让写错字段名直接报错。

## 6. 字段变更的代价

searchd 的 schema 变更策略是"**重建**"而不是"在线迁移"：

| 变更 | 做法 |
|---|---|
| 加一个**新**字段 | 直接写（`dynamic:true`）或重建后写；旧文档该字段为空 |
| 改权重 / 改 analyzer / 关闭某个字段 | `POST /rebuild` 全量重分析（按 stored 原文） |
| 删字段 | 需要重建（旧段里仍有该字段的倒排，但查询不再引用它，可先不管） |

> `rebuild` 需要所有 `indexed=true` 的字段 `stored=true`，否则 400。这就是"想要改分词就必须存原文"的原因。

## 7. `order_int` 与 `timestamp`

- `order_int`：业务权重（如"推荐位 0.9、普通 0.1"），配合 `order_weight` 参与总分，
  或直接 `sort=order`。**归一化到 0–1 或与 `order_max` 匹配**，取值跨度太大会压过相关性。
- `timestamp`：Unix 秒。用于 `sort=time` 与 `time_weight` 时间衰减。
- 两者都是文档级属性，不属于 `fields`。

## 8. 常见字段设计错误

| 错误 | 后果 | 修正 |
|---|---|---|
| 把 `category`/`author` 放进 `default_fields` | 搜普通词时被元数据污染 | 只放正文类字段 |
| 用 `zh` 存 slug 或英文 ID | 被切分，精确匹配失效 | 用 `keyword` |
| 枚举字段用 `zh` | 复合值被拆、未收录词单字回退 → 假阳性且不可复现 | 用 `keyword` |
| `keyword` 值未做 trim/大小写规范化 | `" Tech"` 与 `"tech"` 是两个值，查不到 | 写入前 `TrimSpace` + 统一小写 |
| `multi_value` 忘了设 `false` | 业务传数组也写入，产生脏数据 | 显式声明 |
| 正文直接写 HTML | 标签进倒排、高亮片段变脏 | 先转纯文本 |
| 权重随意给 10、100 | 单一字段压过其它一切 | 相对权重控制在 1–3 |
| 所有字段 `stored=true` + `positions=true` | 体积增大 | 封面/纯展示字段只 `stored=true` |
