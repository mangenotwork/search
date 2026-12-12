package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mangenotwork/search/internal/segment"
)

func TestWALRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "000001.log")
	w, err := newWALWriter(path, "always")
	if err != nil {
		t.Fatal(err)
	}
	up := walUpsert{
		Key: "a", URL: "u", Version: 1, Fields: []segmentFieldInput{
			{FieldID: 1, Values: []string{"标题"}, Terms: []segment.TermInput{{Text: "标题", Ordinal: 0}}},
		},
	}
	upPayload, err := encodeUpsert(up)
	if err != nil {
		t.Fatal(err)
	}
	delPayload, err := encodeDelete(walDelete{Key: "a", Version: 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := w.append(opUpsert, upPayload); err != nil {
		t.Fatal(err)
	}
	if err := w.append(opDelete, delPayload); err != nil {
		t.Fatal(err)
	}
	if err := w.close(); err != nil {
		t.Fatal(err)
	}

	records, err := readWAL(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("记录数不符: %d", len(records))
	}
	gotUp, err := decodeUpsert(records[0].Payload)
	if err != nil || gotUp.Key != "a" || gotUp.Version != 1 {
		t.Fatalf("upsert 解析不符: %+v err=%v", gotUp, err)
	}
	gotDel, err := decodeDelete(records[1].Payload)
	if err != nil || gotDel.Key != "a" || gotDel.Version != 2 {
		t.Fatalf("delete 解析不符: %+v err=%v", gotDel, err)
	}
}

func TestWALCorrupt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "000001.log")
	w, err := newWALWriter(path, "always")
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := encodeDelete(walDelete{Key: "a", Version: 1})
	if err := w.append(opDelete, payload); err != nil {
		t.Fatal(err)
	}
	_ = w.close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)-1] ^= 0xff
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readWAL(path); err == nil {
		t.Fatal("损坏的 WAL 应报错")
	}
}

func TestWALTruncated(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "000001.log")
	w, err := newWALWriter(path, "always")
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := encodeDelete(walDelete{Key: "abcdef", Version: 1})
	if err := w.append(opDelete, payload); err != nil {
		t.Fatal(err)
	}
	_ = w.close()

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, raw[:len(raw)-2], 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readWAL(path); err == nil {
		t.Fatal("截断的 WAL 应报错")
	}
}
