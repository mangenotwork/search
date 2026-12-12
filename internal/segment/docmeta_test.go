package segment

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestDocMetaRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docmeta.dat")
	w, err := NewDocMetaWriter(path)
	if err != nil {
		t.Fatal(err)
	}
	const n = 100
	for i := 0; i < n; i++ {
		m := DocMeta{
			OrderInt:  float64(i) / 10,
			Timestamp: int64(1765400000 + i),
			Version:   uint64(1000 + i),
			Flags:     FlagHasFields,
		}
		if i%2 == 0 {
			m.Flags |= FlagHasMultiValue
		}
		id, err := w.Append(m)
		if err != nil {
			t.Fatal(err)
		}
		if id != uint32(i) {
			t.Fatalf("localDocId 不符: %d != %d", id, i)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}

	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != int64(n*DocMetaSize) {
		t.Fatalf("文件大小不符: %d != %d", info.Size(), n*DocMetaSize)
	}

	r, err := OpenDocMetaReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	if r.Len() != n {
		t.Fatalf("条数不符: %d != %d", r.Len(), n)
	}
	for i := 0; i < n; i++ {
		m, err := r.Get(uint32(i))
		if err != nil {
			t.Fatal(err)
		}
		if m.OrderInt != float64(i)/10 {
			t.Fatalf("OrderInt 不符: %v", m.OrderInt)
		}
		if m.Timestamp != int64(1765400000+i) {
			t.Fatalf("Timestamp 不符: %d", m.Timestamp)
		}
		if m.Version != uint64(1000+i) {
			t.Fatalf("Version 不符: %d", m.Version)
		}
		wantFlag := FlagHasFields
		if i%2 == 0 {
			wantFlag |= FlagHasMultiValue
		}
		if m.Flags != wantFlag {
			t.Fatalf("Flags 不符: %d != %d", m.Flags, wantFlag)
		}
	}
	if _, err := r.Get(n); err == nil {
		t.Fatal("越界读取应报错")
	}
}

func TestDocMetaBadSize(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "docmeta.dat")
	if err := os.WriteFile(path, []byte("not-32-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenDocMetaReader(path); err == nil {
		t.Fatal("非法长度应报错")
	}
}

func TestDocMetaRegexp(t *testing.T) {
	// 保证 Size 常量与 appendDocMeta 输出一致，防止格式漂移。
	if got := len(appendDocMeta(nil, DocMeta{})); got != DocMetaSize {
		t.Fatalf("DocMetaSize 漂移: %d != %d", got, DocMetaSize)
	}
	buf := appendDocMeta(nil, DocMeta{OrderInt: 1.5, Timestamp: -2, Version: 3, Flags: 4})
	m := decodeDocMeta(buf)
	if m.OrderInt != 1.5 || m.Timestamp != -2 || m.Version != 3 || m.Flags != 4 {
		t.Fatalf("往返失败: %+v", m)
	}
	_ = fmt.Sprint(m)
}
