package engine

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/mangenotwork/search/internal/segment"
)

func TestKeyMapBasic(t *testing.T) {
	k := newKeyMap()
	if k.Len() != 0 || k.LiveCount() != 0 {
		t.Fatal("空 map 计数不符")
	}
	e := keyEntry{Ref: segment.DocRef{SegmentID: 7, LocalDocID: 42}, Version: 3}
	k.Put("alpha", e)
	got, ok := k.Get("alpha")
	if !ok || got != e {
		t.Fatalf("Get 不符: %+v ok=%v", got, ok)
	}
	if k.Len() != 1 || k.LiveCount() != 1 {
		t.Fatalf("计数不符: %d/%d", k.Len(), k.LiveCount())
	}

	k.Put("beta", keyEntry{Version: 9, Deleted: true})
	if k.Len() != 2 || k.LiveCount() != 1 {
		t.Fatalf("墓碑计数不符: %d/%d", k.Len(), k.LiveCount())
	}
	k.Remove("alpha")
	if _, ok := k.Get("alpha"); ok {
		t.Fatal("Remove 后仍存在")
	}
	if k.Len() != 1 {
		t.Fatalf("Remove 后长度不符: %d", k.Len())
	}
}

func TestKeyMapOverwriteAndGrow(t *testing.T) {
	k := newKeyMap()
	const n = 5000
	for i := 0; i < n; i++ {
		k.Put(fmt.Sprintf("key-%05d", i), keyEntry{Version: uint64(i), Ref: segment.DocRef{SegmentID: 1, LocalDocID: uint32(i)}})
	}
	if k.Len() != n {
		t.Fatalf("扩容后长度不符: %d", k.Len())
	}
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("key-%05d", i)
		e, ok := k.Get(key)
		if !ok || e.Version != uint64(i) || e.Ref.LocalDocID != uint32(i) {
			t.Fatalf("Get(%s) 不符: %+v ok=%v", key, e, ok)
		}
	}
	// 覆盖
	k.Put("key-00007", keyEntry{Version: 99999})
	if e, _ := k.Get("key-00007"); e.Version != 99999 {
		t.Fatalf("覆盖失败: %+v", e)
	}
	if k.Len() != n {
		t.Fatalf("覆盖后长度变化: %d", k.Len())
	}
}

func TestKeyMapRemoveCluster(t *testing.T) {
	k := newKeyMap()
	// 构造哈希冲突簇：连续 key 在开放寻址下容易相邻。
	var keys []string
	for i := 0; i < 200; i++ {
		key := fmt.Sprintf("k%d", i)
		keys = append(keys, key)
		k.Put(key, keyEntry{Version: uint64(i)})
	}
	rnd := rand.New(rand.NewSource(7))
	rnd.Shuffle(len(keys), func(i, j int) { keys[i], keys[j] = keys[j], keys[i] })
	for _, key := range keys[:100] {
		k.Remove(key)
	}
	for _, key := range keys[100:] {
		if _, ok := k.Get(key); !ok {
			t.Fatalf("存活 key 丢失: %s", key)
		}
	}
	for _, key := range keys[:100] {
		if _, ok := k.Get(key); ok {
			t.Fatalf("已删 key 仍存在: %s", key)
		}
	}
	if k.Len() != 100 {
		t.Fatalf("删除后长度不符: %d", k.Len())
	}
}

func TestKeyMapForEach(t *testing.T) {
	k := newKeyMap()
	const n = 500
	for i := 0; i < n; i++ {
		k.Put(fmt.Sprintf("doc%d", i), keyEntry{Version: uint64(i)})
	}
	seen := make(map[string]int)
	k.ForEach(func(key string, e keyEntry) bool {
		seen[key] = int(e.Version)
		return true
	})
	if len(seen) != n {
		t.Fatalf("遍历数量不符: %d", len(seen))
	}
	for i := 0; i < n; i++ {
		key := fmt.Sprintf("doc%d", i)
		if v, ok := seen[key]; !ok || v != i {
			t.Fatalf("遍历内容不符: %s=%d", key, v)
		}
	}
}

func TestKeyMapUnicodeKeys(t *testing.T) {
	k := newKeyMap()
	keys := []string{"中文键", "emoji😀", "with space", "with\ttab", "a"}
	for i, key := range keys {
		k.Put(key, keyEntry{Version: uint64(i)})
	}
	for i, key := range keys {
		e, ok := k.Get(key)
		if !ok || e.Version != uint64(i) {
			t.Fatalf("Unicode key 不符: %q %+v ok=%v", key, e, ok)
		}
	}
}
