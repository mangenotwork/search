package engine

import (
	"hash/fnv"
	"sync"

	"github.com/mangenotwork/search/internal/segment"
)

const keyShardCount = 64

type keyEntry struct {
	Ref     segment.DocRef
	Version uint64
	Deleted bool
}

type keyShard struct {
	mu sync.RWMutex
	m  map[string]keyEntry
}

// keyMap 是 key → ref/version 的分片映射，保留删除墓碑。
type keyMap struct {
	shards [keyShardCount]keyShard
}

func newKeyMap() *keyMap {
	k := &keyMap{}
	for i := range k.shards {
		k.shards[i].m = make(map[string]keyEntry)
	}
	return k
}

func keyShardIndex(key string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return int(h.Sum32() & (keyShardCount - 1))
}

func (k *keyMap) Get(key string) (keyEntry, bool) {
	sh := &k.shards[keyShardIndex(key)]
	sh.mu.RLock()
	defer sh.mu.RUnlock()
	e, ok := sh.m[key]
	return e, ok
}

func (k *keyMap) Put(key string, e keyEntry) {
	sh := &k.shards[keyShardIndex(key)]
	sh.mu.Lock()
	sh.m[key] = e
	sh.mu.Unlock()
}

func (k *keyMap) Remove(key string) {
	sh := &k.shards[keyShardIndex(key)]
	sh.mu.Lock()
	delete(sh.m, key)
	sh.mu.Unlock()
}

func (k *keyMap) Len() int {
	total := 0
	for i := range k.shards {
		sh := &k.shards[i]
		sh.mu.RLock()
		total += len(sh.m)
		sh.mu.RUnlock()
	}
	return total
}

// LiveCount 统计未删除条目。
func (k *keyMap) LiveCount() int {
	total := 0
	for i := range k.shards {
		sh := &k.shards[i]
		sh.mu.RLock()
		for _, e := range sh.m {
			if !e.Deleted {
				total++
			}
		}
		sh.mu.RUnlock()
	}
	return total
}
