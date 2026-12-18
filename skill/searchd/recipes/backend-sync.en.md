# Recipe: Backend Data Sync (publish/update/delete/backfill/reconciliation)

> 🌐 [中文](backend-sync.md) | **English**

Goal: the business DB (MySQL/Postgres/SQLite/files) is the **single source of truth**; searchd is only a rebuildable retrieval replica.
Every sync path must be replayable.

---

## 1. Sync model

| Source | Syncs to | Source of truth |
|---|---|---|
| `posts` table (business DB) | `searchd` index `blog` | Business DB |
| Events: create / update / delete | Single-doc `PUT` / `DELETE` | Business DB |

**Principles**

1. Use the business primary key (`post-<id>`) as the `key`, not mutable fields like title/time.
2. Writes are **full overwrites**: no "delete then write" needed.
3. The index can be rebuilt at any time with `rebuild` or a full re-ingest, so **sync failures are repairable**.
4. Don't "write the DB, then write searchd" inside one transaction and expect atomicity —— commit the DB first, then dispatch an index task that can be retried on failure.

## 2. Single-doc sync

```js
// publish / edit
async function onPostSaved(post) {
  try {
    await indexPost(post);                    // see the client in recipes/blog-search.md
  } catch (err) {
    logger.warn({ err, key: post.key, requestId: err.requestId }, "index sync failed");
    await enqueueRetry(post.key);             // put it on a retry queue
  }
}

// delete
async function onPostDeleted(postId) {
  try {
    await deletePost(`post-${postId}`);       // idempotent: returns 200 even if it doesn't exist
  } catch (err) {
    logger.warn({ err, key: `post-${postId}` }, "index delete failed");
  }
}
```

Key points

- **Don't swallow exceptions**: record the key, error code, and `request_id` so you can backfill from the logs.
- Deletes are idempotent, so retrying is safe.
- Overwrites are idempotent too (repeating the same content yields the same result), so retrying is safe.

## 3. Full backfill

```js
async function reindexAll() {
  let offset = 0;
  const batch = 1000;                                  // between 500 and 2000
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

- Batch size 500–2000; larger batches easily trip the request-body limit (413) or a write timeout.
- After the backfill, use `GET /v1/indices/blog/stats` to check that `docs` is close to the business count.
- During the backfill the service stays readable and writable (writes are immediately visible); no downtime needed.

## 4. Retries and idempotency

```js
async function withRetry(fn, { attempts = 3, baseMs = 200 } = {}) {
  let last;
  for (let i = 0; i < attempts; i++) {
    try { return await fn(); }
    catch (err) {
      last = err;
      // 400/401/404 are deterministic errors; retrying is pointless
      if ([400, 401, 404].includes(err.status)) throw err;
      await sleep(baseMs * Math.pow(2, i));
    }
  }
  throw last;
}
```

| Error | Retry? | Notes |
|---|---|---|
| 401 | ❌ | Wrong token config; retrying won't help |
| 400 | ❌ | The request itself is invalid (fields/paging/too large); retrying won't help |
| 404 | ❌ | The index doesn't exist; create it first |
| 413 | ⚠️ | Split into smaller batches, then retry |
| 429 | ✅ | Back off per `Retry-After` |
| 5xx / network errors | ✅ | Retry with exponential backoff |

## 5. Reconciliation (finding missed syncs)

```js
async function reconcile() {
  const bizCount = await db.count("posts where deleted_at is null");
  const stats = await call(`/v1/indices/blog/stats`);
  const idxCount = stats.stats.live_docs;
  const diff = Math.abs(bizCount - idxCount);
  if (diff > bizCount * 0.01) {                     // alert when the gap exceeds 1%
    logger.warn({ bizCount, idxCount, diff }, "index drift detected");
    // handling: spot-check a single doc → full re-ingest → or rebuild
  }
}
```

Spot-check a single doc:

```js
const doc = await call(`/v1/indices/blog/docs/post-123?include_fields=title`);
// compare with title in the DB; on mismatch, overwrite via indexPost(post)
```

## 6. Migrating when fields/analyzers change

Procedure (order matters):

1. Verify that every `indexed=true` field is also `stored=true` (otherwise `rebuild` returns 400).
2. Run `POST /v1/indices/blog/rebuild` at low traffic (online; reads and writes work during the rebuild).
3. Verify: `stats.docs` matches, spot-check searches behave normally, `took_ms` is normal.
4. If you are only **adding fields**: no rebuild needed; just re-ingest the affected docs (or backfill).

## 7. Multi-instance / multi-index conventions

- One index per business domain (`blog`, `docs`, `products`); don't mix them.
- For canary/rebuild, use a second index name (`blog_v2`), dual-write, then switch the business read path, then delete the old index.

## 8. Checklist

- [ ] `key` is stable (the business primary key) and contains no mutable content
- [ ] Publish/edit/delete each have a matching sync call
- [ ] Sync failures are logged (with key, code, request_id) and queued for retry
- [ ] Backfill is batched (500–2000) and failed rows are recorded
- [ ] Reconciliation exists (`live_docs` vs the business count)
- [ ] `stored=true` is confirmed before changing analyzers
- [ ] `rebuild` is never called synchronously in the request path
