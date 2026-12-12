package engine

import (
	"testing"

	"github.com/mangenotwork/search/internal/segment"
)

func testDoc(key, title string) segment.DocInput {
	return segment.DocInput{
		Key: key,
		URL: "https://example.com/" + key,
		Fields: []segment.FieldInput{
			{FieldID: 1, Values: []string{title}, Terms: []segment.TermInput{
				{Text: title, Ordinal: 0},
			}},
			{FieldID: 2, Values: []string{"正文"}, Terms: []segment.TermInput{
				{Text: "正文", Ordinal: 0},
			}},
		},
	}
}

func TestMemtable(t *testing.T) {
	m := newMemtable(memIDBase + 1)
	d1 := testDoc("a", "标题甲")
	d2 := testDoc("b", "标题乙")
	l1 := m.Add(&d1)
	l2 := m.Add(&d2)
	if l1 != 0 || l2 != 1 {
		t.Fatalf("localDocId 不符: %d %d", l1, l2)
	}
	if m.Count() != 2 || m.LiveCount() != 2 {
		t.Fatalf("计数不符: %d/%d", m.Count(), m.LiveCount())
	}
	if !m.Live(0) || !m.Live(1) {
		t.Fatal("新文档应存活")
	}
	m.Clear(0)
	if m.Live(0) || m.LiveCount() != 1 {
		t.Fatal("清除后状态不符")
	}
	doc, ok := m.Doc(1)
	if !ok || doc.Key != "b" {
		t.Fatalf("Doc 不符: %+v ok=%v", doc, ok)
	}

	entries, ok := m.PostingList("正文", 2)
	if !ok || len(entries) != 2 {
		t.Fatalf("内存倒排不符: %v", entries)
	}
	if entries[0].LocalDocID != 0 || entries[1].LocalDocID != 1 {
		t.Fatalf("倒排 docId 不符: %+v", entries)
	}

	docs, live := m.Snapshot()
	if len(docs) != 2 || len(live) != 2 || live[0] || !live[1] {
		t.Fatalf("Snapshot 不符: %v %v", len(docs), live)
	}
}
