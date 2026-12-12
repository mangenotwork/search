package segment

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func writeDocStore(t *testing.T, n int) (string, string) {
	t.Helper()
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "docstore.dat")
	idxPath := filepath.Join(dir, "docstore.idx")
	w, err := NewDocStoreWriter(dataPath, idxPath, 64)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		doc := &StoredDoc{
			Key: fmt.Sprintf("key-%03d", i),
			URL: fmt.Sprintf("https://example.com/%d", i),
			Fields: map[string][]string{
				"title":   {fmt.Sprintf("标题 %d", i)},
				"tags":    {"a", fmt.Sprintf("t%d", i)},
				"content": {"正文"},
			},
		}
		if err := w.Add(doc); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if w.Count() != uint32(n) {
		t.Fatalf("写入计数不符: %d != %d", w.Count(), n)
	}
	return dataPath, idxPath
}

func TestDocStoreRoundTrip(t *testing.T) {
	const n = 130
	dataPath, idxPath := writeDocStore(t, n)
	r, err := OpenDocStore(dataPath, idxPath, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	if r.Len() != n {
		t.Fatalf("文档数不符: %d != %d", r.Len(), n)
	}
	for _, id := range []uint32{0, 1, 63, 64, 65, n - 1} {
		doc, err := r.Get(id)
		if err != nil {
			t.Fatalf("Get(%d) 失败: %v", id, err)
		}
		want := StoredDoc{
			Key: fmt.Sprintf("key-%03d", id),
			URL: fmt.Sprintf("https://example.com/%d", id),
			Fields: map[string][]string{
				"title":   {fmt.Sprintf("标题 %d", id)},
				"tags":    {"a", fmt.Sprintf("t%d", id)},
				"content": {"正文"},
			},
		}
		if !reflect.DeepEqual(*doc, want) {
			t.Fatalf("Get(%d) 内容不符:\n got=%+v\nwant=%+v", id, *doc, want)
		}
		// 同块再读一次，验证缓存命中计数。
		if _, err := r.Get(id); err != nil {
			t.Fatalf("Get(%d) 二次读取失败: %v", id, err)
		}
	}
	if hits, misses := r.CacheStats(); hits == 0 || misses == 0 {
		t.Fatalf("缓存统计异常: hits=%d misses=%d", hits, misses)
	}
}

func TestDocStoreEmpty(t *testing.T) {
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "docstore.dat")
	idxPath := filepath.Join(dir, "docstore.idx")
	w, err := NewDocStoreWriter(dataPath, idxPath, 64)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := OpenDocStore(dataPath, idxPath, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.Len() != 0 {
		t.Fatalf("空 store 长度应为 0，实际 %d", r.Len())
	}
	if _, err := r.Get(0); err == nil {
		t.Fatal("空 store 取文档应报错")
	}
}

func TestDocStoreBlockBoundary(t *testing.T) {
	for _, n := range []int{63, 64, 65, 128, 129} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dataPath, idxPath := writeDocStore(t, n)
			r, err := OpenDocStore(dataPath, idxPath, 1<<20)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			if _, err := r.Get(uint32(n - 1)); err != nil {
				t.Fatalf("最后一篇读取失败: %v", err)
			}
			if _, err := r.Get(uint32(n)); err == nil {
				t.Fatal("越界读取应报错")
			}
		})
	}
}
