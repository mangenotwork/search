package segment

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestDocStoreTenThousand(t *testing.T) {
	const n = 10000
	dataPath, idxPath := writeDocStore(t, n)
	r, err := OpenDocStore(dataPath, idxPath, 8<<20)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.Len() != n {
		t.Fatalf("文档数不符: %d", r.Len())
	}
	for i := 0; i < n; i++ {
		id := uint32(i)
		doc, err := r.Get(id)
		if err != nil {
			t.Fatalf("Get(%d) 失败: %v", id, err)
		}
		if doc.Key != fmt.Sprintf("key-%03d", id) {
			t.Fatalf("Get(%d) key 不符: %s", id, doc.Key)
		}
		if got := doc.Fields["title"][0]; got != fmt.Sprintf("标题 %d", id) {
			t.Fatalf("Get(%d) title 不符: %s", id, got)
		}
	}
}

func TestDocMetaLarge(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过百万条 docmeta 测试")
	}
	const n = 1_000_000
	dir := t.TempDir()
	path := filepath.Join(dir, "docmeta.dat")
	w, err := NewDocMetaWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < n; i++ {
		if _, err := w.Append(DocMeta{Version: uint64(i), Timestamp: int64(i), OrderInt: float64(i) / 100}); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	r, err := OpenDocMetaReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.Len() != n {
		t.Fatalf("条数不符: %d", r.Len())
	}
	start := time.Now()
	for i := 0; i < 1000; i++ {
		id := uint32((i * 7919) % n)
		m, err := r.Get(id)
		if err != nil {
			t.Fatalf("Get(%d) 失败: %v", id, err)
		}
		if m.Version != uint64(id) {
			t.Fatalf("Get(%d) version 不符: %d", id, m.Version)
		}
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("1000 次随机读耗时过高: %v", d)
	}
}
