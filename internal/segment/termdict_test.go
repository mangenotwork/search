package segment

import (
	"fmt"
	"path/filepath"
	"testing"
)

func makeTerms(n int) []TermInfo {
	infos := make([]TermInfo, 0, n)
	for i := 0; i < n; i++ {
		infos = append(infos, TermInfo{
			Term: fmt.Sprintf("term-%03d", i),
			DF:   uint32(100 + i),
			Fields: []TermFieldInfo{
				{FieldID: 1, DF: uint32(50 + i), PostOff: uint64(i * 10), PostLen: 10, MaxTF: uint32(1 + i%3)},
				{FieldID: 2, DF: uint32(40 + i), PostOff: uint64(i * 20), PostLen: 20, MaxTF: uint32(2 + i%4)},
			},
		})
	}
	return infos
}

func writeTermDict(t *testing.T, infos []TermInfo) (string, string) {
	t.Helper()
	dir := t.TempDir()
	datPath := filepath.Join(dir, "terms.dat")
	idxPath := filepath.Join(dir, "terms.idx")
	w, err := NewTermDictWriter(datPath, idxPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, info := range infos {
		if err := w.Add(info); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return datPath, idxPath
}

func TestTermDictRoundTrip(t *testing.T) {
	infos := makeTerms(100)
	datPath, idxPath := writeTermDict(t, infos)
	r, err := OpenTermDict(idxPath, datPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	if r.TermCount() != 100 {
		t.Fatalf("term 总数不符: %d", r.TermCount())
	}
	for _, want := range infos {
		got, ok, err := r.Get(want.Term)
		if err != nil {
			t.Fatalf("Get(%s) 失败: %v", want.Term, err)
		}
		if !ok {
			t.Fatalf("Get(%s) 未命中", want.Term)
		}
		if got.DF != want.DF || len(got.Fields) != len(want.Fields) {
			t.Fatalf("Get(%s) 元数据不符: %+v", want.Term, got)
		}
		for i := range want.Fields {
			if got.Fields[i] != want.Fields[i] {
				t.Fatalf("Get(%s) 字段 %d 不符: %+v != %+v", want.Term, i, got.Fields[i], want.Fields[i])
			}
		}
	}
	if _, ok, _ := r.Get("term-999"); ok {
		t.Fatal("不存在的 term 不应命中")
	}
	if _, ok, _ := r.Get(""); ok {
		t.Fatal("空 term 不应命中")
	}
}

func TestTermDictIterate(t *testing.T) {
	infos := makeTerms(70)
	datPath, idxPath := writeTermDict(t, infos)
	r, err := OpenTermDict(idxPath, datPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	count := 0
	var prev string
	err = r.Iterate(func(info *TermInfo) error {
		if prev != "" && info.Term <= prev {
			t.Fatalf("遍历顺序错误: %s 之后 %s", prev, info.Term)
		}
		prev = info.Term
		count++
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if count != len(infos) {
		t.Fatalf("遍历数量不符: %d != %d", count, len(infos))
	}
}

func TestTermDictBlockBoundaries(t *testing.T) {
	for _, n := range []int{1, 31, 32, 33, 64, 65} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			infos := makeTerms(n)
			datPath, idxPath := writeTermDict(t, infos)
			r, err := OpenTermDict(idxPath, datPath)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			for _, want := range infos {
				if _, ok, err := r.Get(want.Term); err != nil || !ok {
					t.Fatalf("Get(%s) 失败: ok=%v err=%v", want.Term, ok, err)
				}
			}
		})
	}
}

func TestTermDictWriterRejectsUnsorted(t *testing.T) {
	dir := t.TempDir()
	w, err := NewTermDictWriter(filepath.Join(dir, "t.dat"), filepath.Join(dir, "t.idx"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = w.Close() }()
	if err := w.Add(TermInfo{Term: "b"}); err != nil {
		t.Fatal(err)
	}
	if err := w.Add(TermInfo{Term: "a"}); err == nil {
		t.Fatal("乱序 term 应报错")
	}
}
