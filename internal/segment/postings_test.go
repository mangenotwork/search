package segment

import (
	"fmt"
	"path/filepath"
	"testing"
)

func newPostingsWriterForTest(t *testing.T) (*PostingsWriter, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	postPath := filepath.Join(dir, "post.dat")
	posPath := filepath.Join(dir, "pos.dat")
	skipPath := filepath.Join(dir, "skip.dat")
	w, err := NewPostingsWriter(postPath, posPath, skipPath)
	if err != nil {
		t.Fatal(err)
	}
	return w, postPath, posPath, skipPath
}

type openedPostings struct {
	r    *PostingsReader
	list *PostingList
}

func openSingleList(t *testing.T, w *PostingsWriter, entries []PostingEntry, postPath, posPath, skipPath string) *openedPostings {
	t.Helper()
	info, err := w.WriteList(entries)
	if err != nil {
		t.Fatalf("WriteList 失败: %v", err)
	}
	if err := w.Close(); err != nil {
		t.Fatalf("Close 失败: %v", err)
	}
	r, err := OpenPostings(postPath, posPath, skipPath, 64)
	if err != nil {
		t.Fatalf("OpenPostings 失败: %v", err)
	}
	list, err := r.List(info)
	if err != nil {
		t.Fatalf("List 失败: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	return &openedPostings{r: r, list: list}
}

func TestPostingsBlocksAndPositions(t *testing.T) {
	w, postPath, posPath, skipPath := newPostingsWriterForTest(t)

	const n = 130
	entries := make([]PostingEntry, 0, n)
	for i := 0; i < n; i++ {
		e := PostingEntry{LocalDocID: uint32(i * 2), TF: 1}
		if i%37 == 0 {
			e.TF = 3
			e.Positions = []Position{{0, 0, 0}, {0, 4, 8}, {0, 9, 20}}
		} else {
			e.Positions = []Position{{0, uint32(i % 5), uint32(i % 7)}}
		}
		entries = append(entries, e)
	}
	got := openSingleList(t, w, entries, postPath, posPath, skipPath)
	if got.list.Len() != n {
		t.Fatalf("列表长度不符: %d", got.list.Len())
	}
	for i, want := range entries {
		p, err := got.list.At(i)
		if err != nil {
			t.Fatalf("At(%d) 失败: %v", i, err)
		}
		if p.LocalDocID != want.LocalDocID || p.TF != want.TF {
			t.Fatalf("At(%d) 不符: %+v != %+v", i, p, want)
		}
		pos, err := got.list.Positions(i)
		if err != nil {
			t.Fatalf("Positions(%d) 失败: %v", i, err)
		}
		if len(pos) != len(want.Positions) {
			t.Fatalf("Positions(%d) 数量不符: %d", i, len(pos))
		}
		for j := range want.Positions {
			if pos[j] != want.Positions[j] {
				t.Fatalf("Positions(%d) 第 %d 项不符: %+v != %+v", i, j, pos[j], want.Positions[j])
			}
		}
	}

	// FindDoc：docID 为偶数，10 命中、11 不命中。
	if idx, ok, err := got.list.FindDoc(10); err != nil || !ok || idx != 5 {
		t.Fatalf("FindDoc(10) 不符: idx=%d ok=%v err=%v", idx, ok, err)
	}
	if _, ok, err := got.list.FindDoc(11); err != nil || ok {
		t.Fatalf("FindDoc(11) 应不命中: ok=%v err=%v", ok, err)
	}
}

func TestPostingsAcrossBlocks(t *testing.T) {
	for _, n := range []int{1, 127, 128, 129, 256} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			w, postPath, posPath, skipPath := newPostingsWriterForTest(t)
			entries := make([]PostingEntry, n)
			for i := range entries {
				entries[i] = PostingEntry{LocalDocID: uint32(i), TF: 1}
			}
			got := openSingleList(t, w, entries, postPath, posPath, skipPath)
			if got.list.Len() != n {
				t.Fatalf("长度不符: %d", got.list.Len())
			}
			if p, err := got.list.At(n - 1); err != nil || p.LocalDocID != uint32(n-1) {
				t.Fatalf("最后一条不符: %+v err=%v", p, err)
			}
			if idx, ok, err := got.list.FindDoc(uint32(n - 1)); err != nil || !ok || idx != n-1 {
				t.Fatalf("FindDoc 最后一条不符: idx=%d ok=%v err=%v", idx, ok, err)
			}
			if _, ok, err := got.list.FindDoc(uint32(n)); err != nil || ok {
				t.Fatalf("FindDoc(%d) 应不命中: ok=%v err=%v", n, ok, err)
			}
		})
	}
}

func TestPostingsWithoutPositions(t *testing.T) {
	w, postPath, posPath, skipPath := newPostingsWriterForTest(t)
	entries := []PostingEntry{
		{LocalDocID: 7, TF: 2},
		{LocalDocID: 9, TF: 1},
	}
	got := openSingleList(t, w, entries, postPath, posPath, skipPath)
	if pos, err := got.list.Positions(0); err != nil || pos != nil {
		t.Fatalf("positions=false 的字段应返回 nil: %+v err=%v", pos, err)
	}
	if p, err := got.list.At(1); err != nil || p.LocalDocID != 9 {
		t.Fatalf("At(1) 不符: %+v err=%v", p, err)
	}
}

func TestPostingsSeek100k(t *testing.T) {
	w, postPath, posPath, skipPath := newPostingsWriterForTest(t)
	const n = 100000
	entries := make([]PostingEntry, n)
	for i := range entries {
		entries[i] = PostingEntry{LocalDocID: uint32(i), TF: 1}
	}
	got := openSingleList(t, w, entries, postPath, posPath, skipPath)
	if got.list.Len() != n {
		t.Fatalf("长度不符: %d", got.list.Len())
	}
	for k := 0; k < 200; k++ {
		id := uint32((k * 7919) % n)
		idx, ok, err := got.list.FindDoc(id)
		if err != nil || !ok || idx != int(id) {
			t.Fatalf("FindDoc(%d) 不符: idx=%d ok=%v err=%v", id, idx, ok, err)
		}
	}
	if _, ok, err := got.list.FindDoc(n + 5); err != nil || ok {
		t.Fatalf("越界 FindDoc 应不命中: ok=%v err=%v", ok, err)
	}
}

func TestPostingsRejectsBadInput(t *testing.T) {
	w, _, _, _ := newPostingsWriterForTest(t)
	defer func() { _ = w.Close() }()

	if _, err := w.WriteList(nil); err == nil {
		t.Fatal("空列表应报错")
	}
	if _, err := w.WriteList([]PostingEntry{{LocalDocID: 5, TF: 0}}); err == nil {
		t.Fatal("tf=0 应报错")
	}
	if _, err := w.WriteList([]PostingEntry{
		{LocalDocID: 5, TF: 1},
		{LocalDocID: 5, TF: 1},
	}); err == nil {
		t.Fatal("docId 重复应报错")
	}
	if _, err := w.WriteList([]PostingEntry{
		{LocalDocID: 1, TF: 2, Positions: []Position{{0, 0, 0}}},
	}); err == nil {
		t.Fatal("位置数与 tf 不符应报错")
	}
	if _, err := w.WriteList([]PostingEntry{
		{LocalDocID: 1, TF: 2, Positions: []Position{{0, 5, 0}, {0, 3, 0}}},
	}); err == nil {
		t.Fatal("ordinal 回退应报错")
	}
	if _, err := w.WriteList([]PostingEntry{
		{LocalDocID: 1, TF: 2, Positions: []Position{{0, 1, 10}, {0, 2, 5}}},
	}); err == nil {
		t.Fatal("同值内起始偏移回退应报错")
	}
}
