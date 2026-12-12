package segment

import (
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

func TestBuildSegment100k(t *testing.T) {
	if testing.Short() {
		t.Skip("short 模式跳过 10 万篇段构建")
	}
	const n = 100000
	parent := t.TempDir()
	tmp := filepath.Join(parent, "tmp-seg")
	input := &SegmentInput{
		ID:        9,
		Base:      0,
		CreatedAt: 1765400000,
		Fields: []FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Positions: true},
			{ID: 2, Name: "body", Index: true, Store: false, Positions: true},
		},
		Docs: make([]DocInput, 0, n),
	}
	for i := 0; i < n; i++ {
		input.Docs = append(input.Docs, DocInput{
			Key:       fmt.Sprintf("k%d", i),
			Version:   uint64(i),
			Timestamp: int64(i),
			Fields: []FieldInput{
				{FieldID: 1, Values: []string{fmt.Sprintf("标题 %d", i)}, Terms: []TermInput{
					{Text: "标题", Ordinal: 0},
					{Text: fmt.Sprintf("词%d", i), Ordinal: 1, StartRune: 3},
				}},
				{FieldID: 2, Values: []string{"正文"}, Terms: []TermInput{
					{Text: "共享", Ordinal: 0},
				}},
			},
		})
	}

	start := time.Now()
	meta, err := BuildSegment(tmp, input)
	if err != nil {
		t.Fatalf("构建失败: %v", err)
	}
	elapsed := time.Since(start)
	if elapsed > 30*time.Second {
		t.Fatalf("10 万篇段构建耗时 %v，超过 30s", elapsed)
	}
	if meta.MaxDoc != n {
		t.Fatalf("maxDoc 不符: %d", meta.MaxDoc)
	}
	t.Logf("10 万篇段构建耗时 %v，term 数 %d", elapsed, meta.TermCount)

	if err := ValidateSegment(tmp); err != nil {
		t.Fatalf("校验失败: %v", err)
	}
	r, err := OpenSegment(tmp, 0, 0)
	if err != nil {
		t.Fatalf("打开失败: %v", err)
	}
	defer func() { _ = r.Close() }()
	if r.Meta().MaxDoc != n {
		t.Fatalf("打开后 maxDoc 不符: %d", r.Meta().MaxDoc)
	}
	list, ok, err := r.List(2, "共享")
	if err != nil || !ok {
		t.Fatalf("共享列表缺失: %v", err)
	}
	if list.Len() != n {
		t.Fatalf("共享列表长度不符: %d", list.Len())
	}
	if v, ok := r.Norm(2, n-1); !ok || v != 1 {
		t.Fatalf("norms 不符: %d", v)
	}
}
