# 配方：后端数据同步（发布/更新/删除/回填/对账）

> 🌐 **中文** | [English](backend-sync.en.md)

目标：业务库（MySQL/Postgres/SQLite/文件）是**唯一真相**，searchd 只是可重建的检索副本。
所有同步逻辑都要能"重放"。

---

## 1. 同步模型

| 数据源 | 同步到 | 真相 |
|---|---|---|
| `posts` 表（业务库） | `searchd` 索引 `blog` | 业务库 |
| 事件：create / update / delete | 单条 `PUT` / `DELETE` | 业务库 |

**原则**

1. `key` 用业务主键（`post-<id>`），不用标题/时间这类会变的字段。
2. 写入是**全量覆盖**：不需要"先删后写"。
3. 索引可以随时用 `rebuild` 或全量重刷重建，所以**同步失败可修复**。
4. 不要在一次事务里"写完 DB 再写 searchd"并指望原子性 —— 用"先提交 DB，再发索引任务，失败可重试"。

## 2. 单条同步

```js
// 发布 / 编辑
async function onPostSaved(post) {
  try {
    await indexPost(post);                    // 见 recipes/blog-search.md 的 client
  } catch (err) {
    logger.warn({ err, key: post.key, requestId: err.requestId }, "index sync failed");
    await enqueueRetry(post.key);             // 落一个重试队列
  }
}

// 删除
async function onPostDeleted(postId) {
  try {
    await deletePost(`post-${postId}`);       // 幂等：不存在也返回 200
  } catch (err) {
    logger.warn({ err, key: `post-${postId}` }, "index delete failed");
  }
}
```

要点

- **不要吞异常**：记录 key、错误码、`request_id`，便于按日志补数据。
- 删除是幂等的，重试安全。
- 覆盖写也幂等（同一份内容重复写结果一致），重试安全。

## 3. 全量回填

```js
async function reindexAll() {
  let offset = 0;
  const batch = 1000;                                  // 500–2000 之间
  while (true) {
    const rows = await db.query(
      `SELECT id, title, plain_text, summary, tags, category, author, slug, cover,
              published_at, pinned
         FROM posts WHERE deleted_at IS NULL
        ORDER BY id LIMIT ? OFFSET ?`, [batch, offset]);
    if (!rows.length) break;

    const res = await bulkIndex(rows.map(toDoc));
    if (res.failed > 0) {
      logger.error({ failed: res.failed, errors: res.errors.slice(0, 5) }, "bulk partial failure");
    }
    offset += batch;
  }
}
```

- 分批大小 500–2000；太大容易触发请求体上限（413）或写入超时。
- 回填完成后 `GET /v1/indices/blog/stats` 核对 `docs` 是否接近业务计数。
- 回填期间服务可查可写（写入即可见），不需要停服。

## 4. 重试与幂等

```js
async function withRetry(fn, { attempts = 3, baseMs = 200 } = {}) {
  let last;
  for (let i = 0; i < attempts; i++) {
    try { return await fn(); }
    catch (err) {
      last = err;
      // 400/401/404 这类是确定性错误，重试无意义
      if ([400, 401, 404].includes(err.status)) throw err;
      await sleep(baseMs * Math.pow(2, i));
    }
  }
  throw last;
}
```

| 错误 | 是否重试 | 说明 |
|---|---|---|
| 401 | ❌ | token 配置错，重试无用 |
| 400 | ❌ | 请求本身非法（字段/分页/超长），重试无用 |
| 404 | ❌ | 索引不存在，先建索引 |
| 413 | ⚠️ | 拆小批后重试 |
| 429 | ✅ | 按 `Retry-After` 退避 |
| 5xx / 网络错误 | ✅ | 指数退避重试 |

## 5. 对账（发现漏同步）

```js
async function reconcile() {
  const bizCount = await db.count("posts where deleted_at is null");
  const stats = await call(`/v1/indices/blog/stats`);
  const idxCount = stats.stats.live_docs;
  const diff = Math.abs(bizCount - idxCount);
  if (diff > bizCount * 0.01) {                     // 差异 >1% 报警
    logger.warn({ bizCount, idxCount, diff }, "index drift detected");
    // 处理：抽样校验单篇 → 全量重刷 → 或 rebuild
  }
}
```

抽样校验单篇：

```js
const doc = await call(`/v1/indices/blog/docs/post-123?include_fields=title`);
// 与 DB 的 title 比对；不一致就 indexPost(post) 覆盖写
```

## 6. 换字段/换分词器的迁移

流程（必须按顺序）：

1. 确认所有 `indexed=true` 的字段都 `stored=true`（否则 rebuild 会 400）。
2. 低峰执行 `POST /v1/indices/blog/rebuild`（在线，重建期间可查可写）。
3. 校验：`stats.docs` 一致、抽样搜索正常、`took_ms` 正常。
4. 若只是**加字段**：不用 rebuild，直接重新写一遍相关文档即可（或回填）。

## 7. 多实例/多索引约定

- 一个索引一个业务域（`blog`、`docs`、`products`），不要混。
- 灰度/重建可开第二个索引名（`blog_v2`），双写完成后切业务读路径，再删旧索引。

## 8. 检查清单

- [ ] `key` 稳定（业务主键），不含可变内容
- [ ] 发布/编辑/删除都有对应同步调用
- [ ] 同步失败有日志（含 key、code、request_id）与重试队列
- [ ] 回填分批（500–2000），失败行有记录
- [ ] 有对账逻辑（`live_docs` vs 业务计数）
- [ ] 换分词器前确认 `stored=true`
- [ ] 不在请求链路里同步调用 `rebuild`
