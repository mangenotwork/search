package engine

import (
	"testing"

	"github.com/mangenotwork/search/internal/segment"
)

func TestKeyMap(t *testing.T) {
	k := newKeyMap()
	if k.Len() != 0 || k.LiveCount() != 0 {
		t.Fatal("空 map 计数不符")
	}
	e := keyEntry{Ref: segment.DocRef{SegmentID: 1, LocalDocID: 3}, Version: 5}
	k.Put("a", e)
	got, ok := k.Get("a")
	if !ok || got != e {
		t.Fatalf("Get 不符: %+v ok=%v", got, ok)
	}
	if k.Len() != 1 || k.LiveCount() != 1 {
		t.Fatalf("计数不符: %d/%d", k.Len(), k.LiveCount())
	}

	k.Put("b", keyEntry{Version: 9, Deleted: true})
	if k.Len() != 2 || k.LiveCount() != 1 {
		t.Fatalf("墓碑计数不符: %d/%d", k.Len(), k.LiveCount())
	}
	k.Remove("a")
	if _, ok := k.Get("a"); ok {
		t.Fatal("Remove 后仍存在")
	}
	if k.Len() != 1 {
		t.Fatalf("Remove 后长度不符: %d", k.Len())
	}
}
