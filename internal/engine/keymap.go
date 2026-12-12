package engine

import (
	"fmt"
	"sync"

	"github.com/mangenotwork/search/internal/segment"
)

// keyEntry 是 key 的元数据（无指针字段，便于 GC 快速扫描）。
type keyEntry struct {
	Ref     segment.DocRef
	Version uint64
	Deleted bool
}

// keyRecord 是紧凑哈希表的槽位记录：key 字节存于 arena，按偏移引用。
// 整张表不含指针，100 万条时 GC 扫描成本接近于零
// （此前 map[string]keyEntry 的 100 万个字符串指针占 1M 查询 CPU 的 79%）。
type keyRecord struct {
	off     int32
	length  uint16
	ref     segment.DocRef
	version uint64
	deleted bool
}

const keyMapMinCap = 1024

// keyMap 是开放寻址哈希表 + 字节池的 key 索引。
type keyMap struct {
	mu    sync.RWMutex
	mask  uint32
	slots []int32 // -1 = 空，否则为 recs 下标
	recs  []keyRecord
	arena []byte
	count int
}

func newKeyMap() *keyMap {
	k := &keyMap{}
	k.init(keyMapMinCap)
	return k
}

func (k *keyMap) init(capacity int) {
	capPow2 := keyMapMinCap
	for capPow2 < capacity*2 {
		capPow2 <<= 1
	}
	k.mask = uint32(capPow2 - 1)
	k.slots = make([]int32, capPow2)
	for i := range k.slots {
		k.slots[i] = -1
	}
	k.recs = make([]keyRecord, 0, capacity)
}

func hashString(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h ^= uint32(s[i])
		h *= 16777619
	}
	return h
}

func (k *keyMap) equalKey(rec *keyRecord, key string) bool {
	if int(rec.length) != len(key) {
		return false
	}
	b := k.arena[rec.off : int(rec.off)+int(rec.length)]
	for i := 0; i < len(key); i++ {
		if b[i] != key[i] {
			return false
		}
	}
	return true
}

// find 返回 key 对应的记录下标；-1 表示不存在。调用方需持锁。
func (k *keyMap) find(key string) int32 {
	if k.count == 0 {
		return -1
	}
	idx := hashString(key) & k.mask
	for {
		slot := k.slots[idx]
		if slot == -1 {
			return -1
		}
		rec := &k.recs[slot]
		if rec.length != 0 && k.equalKey(rec, key) {
			return slot
		}
		idx = (idx + 1) & k.mask
	}
}

func (k *keyMap) Get(key string) (keyEntry, bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	slot := k.find(key)
	if slot < 0 {
		return keyEntry{}, false
	}
	rec := &k.recs[slot]
	return keyEntry{Ref: rec.ref, Version: rec.version, Deleted: rec.deleted}, true
}

func (k *keyMap) Put(key string, e keyEntry) {
	k.mu.Lock()
	defer k.mu.Unlock()
	slot := k.find(key)
	if slot >= 0 {
		rec := &k.recs[slot]
		rec.ref = e.Ref
		rec.version = e.Version
		rec.deleted = e.Deleted
		return
	}
	if (k.count+1)*10 > len(k.slots)*7 {
		k.grow()
	}
	off := int32(len(k.arena))
	k.arena = append(k.arena, key...)
	k.recs = append(k.recs, keyRecord{
		off: off, length: uint16(len(key)),
		ref: e.Ref, version: e.Version, deleted: e.Deleted,
	})
	idx := hashString(key) & k.mask
	for k.slots[idx] != -1 {
		idx = (idx + 1) & k.mask
	}
	k.slots[idx] = int32(len(k.recs) - 1)
	k.count++
}

func (k *keyMap) grow() {
	capacity := len(k.slots) * 2
	slots := make([]int32, capacity)
	for i := range slots {
		slots[i] = -1
	}
	k.slots = slots
	k.mask = uint32(capacity - 1)
	for i := range k.recs {
		rec := &k.recs[i]
		if rec.length == 0 {
			continue
		}
		idx := hashString(string(k.arena[rec.off:rec.off+int32(rec.length)])) & k.mask
		for k.slots[idx] != -1 {
			idx = (idx + 1) & k.mask
		}
		k.slots[idx] = int32(i)
	}
}

// Remove 删除 key；保留下标稳定，仅把记录标为失效。
func (k *keyMap) Remove(key string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	slot := k.find(key)
	if slot < 0 {
		return
	}
	idx := hashString(key) & k.mask
	for k.slots[idx] != slot {
		idx = (idx + 1) & k.mask
	}
	k.slots[idx] = -1
	k.count--
	k.recs[slot].length = 0
	// 重排后续簇，维持开放寻址不变式。
	next := (idx + 1) & k.mask
	for k.slots[next] != -1 {
		moved := k.slots[next]
		k.slots[next] = -1
		rec := &k.recs[moved]
		pos := hashString(string(k.arena[rec.off:rec.off+int32(rec.length)])) & k.mask
		for k.slots[pos] != -1 {
			pos = (pos + 1) & k.mask
		}
		k.slots[pos] = moved
		next = (next + 1) & k.mask
	}
}

func (k *keyMap) Len() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return k.count
}

// LiveCount 统计未删除条目。
func (k *keyMap) LiveCount() int {
	k.mu.RLock()
	defer k.mu.RUnlock()
	n := 0
	for i := range k.slots {
		slot := k.slots[i]
		if slot < 0 {
			continue
		}
		if !k.recs[slot].deleted {
			n++
		}
	}
	return n
}

// ForEach 遍历所有条目。
func (k *keyMap) ForEach(fn func(key string, e keyEntry) bool) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	for i := range k.slots {
		slot := k.slots[i]
		if slot < 0 {
			continue
		}
		rec := &k.recs[slot]
		if rec.length == 0 {
			continue
		}
		key := string(k.arena[rec.off : rec.off+int32(rec.length)])
		if !fn(key, keyEntry{Ref: rec.ref, Version: rec.version, Deleted: rec.deleted}) {
			return
		}
	}
}

// Stats 返回调试信息。
func (k *keyMap) Stats() string {
	k.mu.RLock()
	defer k.mu.RUnlock()
	return fmt.Sprintf("keys=%d slots=%d arena=%d", k.count, len(k.slots), len(k.arena))
}
