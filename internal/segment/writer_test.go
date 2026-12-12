package segment

import (
	"fmt"
	"path/filepath"
	"reflect"
	"testing"
)

func buildTestSegment(t *testing.T, docs int) (string, *SegmentMeta) {
	t.Helper()
	parent := t.TempDir()
	tmp := filepath.Join(parent, "tmp-seg")
	final := filepath.Join(parent, "seg_000001")

	input := &SegmentInput{
		ID:        1,
		Base:      0,
		CreatedAt: 1765400000,
		Fields: []FieldSpec{
			{ID: 1, Name: "title", Index: true, Store: true, Positions: true},
			{ID: 2, Name: "tags", Index: true, Store: true, Positions: true},
			{ID: 3, Name: "body", Index: true, Store: false, Positions: true},
		},
	}
	for i := 0; i < docs; i++ {
		input.Docs = append(input.Docs, DocInput{
			Key:       fmt.Sprintf("key-%03d", i),
			URL:       fmt.Sprintf("https://example.com/%d", i),
			Version:   uint64(1000 + i),
			OrderInt:  float64(i) / 100,
			Timestamp: int64(1765400000 + i),
			Fields: []FieldInput{
				{FieldID: 1, Values: []string{fmt.Sprintf("标题 %d", i)}, Terms: []TermInput{
					{Text: "标题", ValueIdx: 0, Ordinal: 0, StartRune: 0},
					{Text: fmt.Sprintf("词%d", i), ValueIdx: 0, Ordinal: 1, StartRune: 3},
				}},
				{FieldID: 2, Values: []string{"a", "b"}, Terms: []TermInput{
					{Text: "a", ValueIdx: 0, Ordinal: 0, StartRune: 0},
					{Text: "b", ValueIdx: 1, Ordinal: 100, StartRune: 0},
				}},
				{FieldID: 3, Values: []string{""}, Terms: []TermInput{
					{Text: "共享词", ValueIdx: 0, Ordinal: 0, StartRune: 0},
					{Text: fmt.Sprintf("body%d", i), ValueIdx: 0, Ordinal: 1, StartRune: 3},
				}},
			},
		})
	}

	meta, err := BuildSegment(tmp, input)
	if err != nil {
		t.Fatalf("BuildSegment 失败: %v", err)
	}
	if err := ValidateSegment(tmp); err != nil {
		t.Fatalf("构建后的段校验失败: %v", err)
	}
	if err := PublishSegment(tmp, final); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	return final, meta
}

func TestBuildAndOpenSegment(t *testing.T) {
	const n = 130
	dir, meta := buildTestSegment(t, n)
	if meta.MaxDoc != n || meta.LiveDocs != n {
		t.Fatalf("meta 文档数不符: %+v", meta)
	}
	if meta.TermCount == 0 {
		t.Fatal("term 数不应为 0")
	}
	if len(meta.Fields) != 3 {
		t.Fatalf("字段数不符: %d", len(meta.Fields))
	}

	r, err := OpenSegment(dir, 1<<20, 0)
	if err != nil {
		t.Fatalf("OpenSegment 失败: %v", err)
	}
	defer func() { _ = r.Close() }()

	// docstore
	doc, err := r.Doc(n - 1)
	if err != nil {
		t.Fatalf("取最后一篇失败: %v", err)
	}
	if doc.Key != fmt.Sprintf("key-%03d", n-1) {
		t.Fatalf("key 不符: %s", doc.Key)
	}
	if got := doc.Fields["tags"]; len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("多值字段不符: %+v", got)
	}
	if _, ok := doc.Fields["body"]; ok {
		t.Fatal("body 未配置 stored，不应出现")
	}

	// docmeta
	dm, err := r.DocMeta(5)
	if err != nil {
		t.Fatal(err)
	}
	if dm.Version != 1005 || dm.Timestamp != 1765400005 {
		t.Fatalf("docmeta 不符: %+v", dm)
	}
	if dm.Flags&FlagHasFields == 0 || dm.Flags&FlagHasMultiValue == 0 {
		t.Fatalf("flags 不符: %d", dm.Flags)
	}

	// term + postings + positions
	info, ok, err := r.Term("a")
	if err != nil || !ok {
		t.Fatalf("term a 未命中: ok=%v err=%v", ok, err)
	}
	if info.DF != n {
		t.Fatalf("term a df 不符: %d", info.DF)
	}
	list, ok, err := r.List(2, "a")
	if err != nil || !ok {
		t.Fatalf("字段 2 的 term a 列表缺失: %v", err)
	}
	if list.Len() != n {
		t.Fatalf("列表长度不符: %d", list.Len())
	}
	pos, err := list.Positions(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(pos) != 1 || pos[0].ValueIdx != 0 || pos[0].Ordinal != 0 {
		t.Fatalf("位置不符: %+v", pos)
	}

	// 共享词只在字段 3 且未存储
	if _, ok, _ := r.List(1, "共享词"); ok {
		t.Fatal("共享词不应出现在字段 1")
	}
	bodyList, ok, err := r.List(3, "共享词")
	if err != nil || !ok {
		t.Fatalf("共享词字段 3 列表缺失: %v", err)
	}
	if bodyList.Len() != n {
		t.Fatalf("共享词列表长度不符: %d", bodyList.Len())
	}

	// norms：字段 2 每篇 2 个 term
	if v, ok := r.Norm(2, 0); !ok || v != 2 {
		t.Fatalf("norms 不符: %d ok=%v", v, ok)
	}

	// live / keys
	if !r.Live(n - 1) {
		t.Fatal("新段文档应全部存活")
	}
	key, ok := r.Key(7)
	if !ok || key != "key-007" {
		t.Fatalf("key 不符: %s ok=%v", key, ok)
	}
	if v, ok := r.Version(7); !ok || v != 1007 {
		t.Fatalf("version 不符: %d", v)
	}

	// 不存在的 term
	if _, ok, err := r.Term("不存在"); ok || err != nil {
		t.Fatalf("不存在的 term 应返回 false/nil: ok=%v err=%v", ok, err)
	}
}

func TestBuildEmptySegment(t *testing.T) {
	parent := t.TempDir()
	tmp := filepath.Join(parent, "tmp-seg")
	final := filepath.Join(parent, "seg_empty")
	input := &SegmentInput{
		ID:     2,
		Fields: []FieldSpec{{ID: 1, Name: "title", Index: true, Store: true}},
	}
	meta, err := BuildSegment(tmp, input)
	if err != nil {
		t.Fatalf("空段构建失败: %v", err)
	}
	if meta.MaxDoc != 0 {
		t.Fatalf("空段 maxDoc 应为 0: %d", meta.MaxDoc)
	}
	if err := PublishSegment(tmp, final); err != nil {
		t.Fatal(err)
	}
	r, err := OpenSegment(final, 0, 0)
	if err != nil {
		t.Fatalf("空段打开失败: %v", err)
	}
	defer func() { _ = r.Close() }()
	if r.Meta().MaxDoc != 0 || r.Terms().TermCount() != 0 {
		t.Fatalf("空段统计不符: %+v", r.Meta())
	}
}

func TestBuildRejectsBadInput(t *testing.T) {
	parent := t.TempDir()
	cases := []struct {
		name  string
		input *SegmentInput
	}{
		{"dupFieldID", &SegmentInput{Fields: []FieldSpec{{ID: 1, Name: "a"}, {ID: 1, Name: "b"}}}},
		{"dupFieldName", &SegmentInput{Fields: []FieldSpec{{ID: 1, Name: "a"}, {ID: 2, Name: "a"}}}},
		{"zeroFieldID", &SegmentInput{Fields: []FieldSpec{{ID: 0, Name: "a"}}}},
		{"emptyKey", &SegmentInput{Docs: []DocInput{{Key: ""}}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := BuildSegment(filepath.Join(parent, tc.name), tc.input); err == nil {
				t.Fatal("非法输入应报错")
			}
		})
	}
}

func TestDump(t *testing.T) {
	dir, meta := buildTestSegment(t, 10)
	info, err := Dump(dir, 5)
	if err != nil {
		t.Fatalf("Dump 失败: %v", err)
	}
	if !reflect.DeepEqual(info.Meta, meta) {
		t.Fatalf("Dump meta 不符:\n got=%+v\nwant=%+v", info.Meta, meta)
	}
	if len(info.SampleTerms) != 5 {
		t.Fatalf("抽样 term 数不符: %d", len(info.SampleTerms))
	}
	if info.Summary() == "" {
		t.Fatal("Summary 不应为空")
	}
}
