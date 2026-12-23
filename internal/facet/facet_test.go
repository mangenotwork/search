package facet

import (
	"reflect"
	"testing"
)

func TestTopNOrderAndTieBreak(t *testing.T) {
	counts := map[string]uint32{
		"Go": 5, "Rust": 5, "Java": 3, "C": 1, "Zig": 0,
	}
	items, total := TopN(counts, 3, 1, false)
	if total != 4 {
		t.Fatalf("候选总数应为 4（含 0 次的 Zig 不算），实际 %d", total)
	}
	want := []Value{{Value: "Go", Count: 5}, {Value: "Rust", Count: 5}, {Value: "Java", Count: 3}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("TopN 结果不符: got %v want %v", items, want)
	}
}

func TestTopNMinCount(t *testing.T) {
	counts := map[string]uint32{"a": 1, "b": 2, "c": 3}
	items, total := TopN(counts, 10, 2, false)
	if total != 2 || len(items) != 2 {
		t.Fatalf("min_count=2 应只留 2 个候选，实际 total=%d items=%v", total, items)
	}
	for _, it := range items {
		if it.Count < 2 {
			t.Fatalf("min_count 过滤失效: %v", it)
		}
	}
}

func TestTopNByTerm(t *testing.T) {
	counts := map[string]uint32{"b": 1, "a": 9, "c": 5}
	items, _ := TopN(counts, 2, 1, true)
	want := []Value{{Value: "a", Count: 9}, {Value: "b", Count: 1}}
	if !reflect.DeepEqual(items, want) {
		t.Fatalf("按值排序结果不符: got %v want %v", items, want)
	}
}

func TestTopNEmptyAndZeroSize(t *testing.T) {
	if items, total := TopN(nil, 5, 1, false); len(items) != 0 || total != 0 {
		t.Fatalf("空集合应返回空: items=%v total=%d", items, total)
	}
	if items, total := TopN(map[string]uint32{"a": 1}, 0, 1, false); items != nil || total != 1 {
		t.Fatalf("size=0 应返回 nil 且 total=1，实际 items=%v total=%d", items, total)
	}
}

func TestTopGroups(t *testing.T) {
	counts := map[string]uint32{"tech": 4, "life": 2, "news": 4, "empty": 0}
	groups, total := TopGroups(counts, 2)
	if total != 3 {
		t.Fatalf("分组总数应为 3，实际 %d", total)
	}
	want := []Group{{Value: "news", Count: 4}, {Value: "tech", Count: 4}}
	if !reflect.DeepEqual(groups, want) {
		t.Fatalf("TopGroups 结果不符: got %v want %v", groups, want)
	}
}
