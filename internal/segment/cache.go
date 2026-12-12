package segment

import (
	"container/list"
	"sync"
	"sync/atomic"
)

// blockCache 是 docstore 块的 LRU 缓存，按字节数淘汰。
type blockCache struct {
	capacity int64
	used     int64
	mu       sync.Mutex
	items    map[int]*list.Element
	lru      *list.List // front = 最近使用
	hits     atomic.Uint64
	misses   atomic.Uint64
}

type cacheItem struct {
	idx   int
	entry *blockEntry
	size  int64
}

func newBlockCache(capacity int64) *blockCache {
	if capacity <= 0 {
		return nil
	}
	return &blockCache{
		capacity: capacity,
		items:    make(map[int]*list.Element),
		lru:      list.New(),
	}
}

func (c *blockCache) get(idx int) (*blockEntry, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	el, ok := c.items[idx]
	if !ok {
		c.misses.Add(1)
		return nil, false
	}
	c.hits.Add(1)
	c.lru.MoveToFront(el)
	return el.Value.(*cacheItem).entry, true
}

// Stats 返回缓存命中/未命中次数。
func (c *blockCache) Stats() (hits, misses uint64) {
	if c == nil {
		return 0, 0
	}
	return c.hits.Load(), c.misses.Load()
}

func (c *blockCache) put(idx int, entry *blockEntry, size int64) {
	if c == nil || size <= 0 || size > c.capacity {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if el, ok := c.items[idx]; ok {
		c.lru.MoveToFront(el)
		item := el.Value.(*cacheItem)
		c.used += size - item.size
		item.entry = entry
		item.size = size
	} else {
		el := c.lru.PushFront(&cacheItem{idx: idx, entry: entry, size: size})
		c.items[idx] = el
		c.used += size
	}
	for c.used > c.capacity {
		back := c.lru.Back()
		if back == nil {
			break
		}
		item := back.Value.(*cacheItem)
		c.lru.Remove(back)
		delete(c.items, item.idx)
		c.used -= item.size
	}
}
