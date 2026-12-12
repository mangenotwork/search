package segment

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLiveBitmap(t *testing.T) {
	const n = 130
	b := NewLiveBitmap(n)
	if b.Len() != n {
		t.Fatalf("长度不符: %d", b.Len())
	}
	if b.Count() != n {
		t.Fatalf("初始应全 1: %d", b.Count())
	}
	b.Clear(0)
	b.Clear(64)
	b.Clear(n - 1)
	if b.Get(0) || b.Get(64) || b.Get(n-1) {
		t.Fatal("清除后应返回 false")
	}
	if b.Count() != n-3 {
		t.Fatalf("计数不符: %d", b.Count())
	}
	if b.Get(n) {
		t.Fatal("越界应返回 false")
	}

	path := filepath.Join(t.TempDir(), "live.dat")
	if err := b.Write(path); err != nil {
		t.Fatal(err)
	}
	got, err := OpenLiveBitmap(path)
	if err != nil {
		t.Fatal(err)
	}
	if got.Len() != n || got.Count() != n-3 {
		t.Fatalf("读取后不符: len=%d count=%d", got.Len(), got.Count())
	}
	if got.Get(0) || !got.Get(1) {
		t.Fatal("读取后位值不符")
	}
}

func TestLiveBitmapBadFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "live.dat")
	if err := os.WriteFile(path, []byte{1, 2, 3}, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenLiveBitmap(path); err == nil {
		t.Fatal("非法文件应报错")
	}
}
