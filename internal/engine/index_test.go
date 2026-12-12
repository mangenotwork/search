package engine

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/mangenotwork/search/internal/config"
	"github.com/mangenotwork/search/internal/segment"
)

var testFields = []segment.FieldSpec{
	{ID: 1, Name: "title", Index: true, Store: true, Positions: true},
	{ID: 2, Name: "body", Index: true, Store: false, Positions: true},
}

func testEngine(t *testing.T) (*Engine, *config.Config) {
	t.Helper()
	cfg := config.Default()
	cfg.Data.Path = filepath.Join(t.TempDir(), "data")
	cfg.Data.Sync = "always"
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = eng.Close() })
	return eng, cfg
}

func TestIndexWriteDeleteFlushReopen(t *testing.T) {
	eng, cfg := testEngine(t)
	ix, err := eng.CreateIndex("news", testFields)
	if err != nil {
		t.Fatal(err)
	}

	if err := ix.Upsert(testDoc("a", "标题甲")); err != nil {
		t.Fatal(err)
	}
	if v, ok := ix.Version("a"); !ok || v != 1 {
		t.Fatalf("首次写入 version 不符: %d ok=%v", v, ok)
	}
	st := ix.Stats()
	if st.Docs != 1 || st.LiveDocs != 1 || st.Segments != 0 {
		t.Fatalf("统计不符: %+v", st)
	}
	doc, err := ix.GetDoc("a")
	if err != nil || doc.Key != "a" || doc.Fields["title"][0] != "标题甲" {
		t.Fatalf("GetDoc 不符: %+v err=%v", doc, err)
	}

	if err := ix.Upsert(testDoc("a", "标题甲改")); err != nil {
		t.Fatal(err)
	}
	if v, _ := ix.Version("a"); v != 2 {
		t.Fatalf("覆盖后 version 不符: %d", v)
	}
	doc, err = ix.GetDoc("a")
	if err != nil || doc.Fields["title"][0] != "标题甲改" {
		t.Fatalf("覆盖后 GetDoc 不符: %+v err=%v", doc, err)
	}
	if st := ix.Stats(); st.LiveDocs != 1 {
		t.Fatalf("覆盖后 live 数不符: %+v", st)
	}

	if deleted, err := ix.Delete("a"); err != nil || !deleted {
		t.Fatalf("Delete 不符: deleted=%v err=%v", deleted, err)
	}
	if ix.Live("a") {
		t.Fatal("删除后 Live 应为 false")
	}
	if _, err := ix.GetDoc("a"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("删除后 GetDoc 应 NotFound: %v", err)
	}
	if deleted, err := ix.Delete("a"); err != nil || deleted {
		t.Fatalf("重复删除应返回 false: deleted=%v err=%v", deleted, err)
	}

	if err := ix.Upsert(testDoc("b", "标题乙")); err != nil {
		t.Fatal(err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	st = ix.Stats()
	if st.Segments != 1 || st.MemDocs != 0 || st.LiveDocs != 1 {
		t.Fatalf("flush 后统计不符: %+v", st)
	}
	doc, err = ix.GetDoc("b")
	if err != nil || doc.Fields["title"][0] != "标题乙" {
		t.Fatalf("flush 后 GetDoc 不符: %+v err=%v", doc, err)
	}

	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	eng2, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	ix2, err := eng2.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	st = ix2.Stats()
	if st.Segments != 1 || st.LiveDocs != 1 {
		t.Fatalf("重开后统计不符: %+v", st)
	}
	if ix2.Live("a") {
		t.Fatal("重开后 a 应为已删除")
	}
	doc, err = ix2.GetDoc("b")
	if err != nil || doc.Fields["title"][0] != "标题乙" {
		t.Fatalf("重开后 GetDoc 不符: %+v err=%v", doc, err)
	}
}

// abandonIndex 模拟进程崩溃：停止写协程、关闭句柄，但不 flush。
func abandonIndex(ix *Index) {
	ix.stopOnce.Do(func() {
		close(ix.stopCh)
		ix.wg.Wait()
	})
	ix.mu.Lock()
	defer ix.mu.Unlock()
	if ix.wal != nil {
		_ = ix.wal.close()
	}
	for _, s := range ix.segments {
		_ = s.Close()
	}
	ix.closed = true
}

func TestRecoveryFromWAL(t *testing.T) {
	eng, cfg := testEngine(t)
	ix, err := eng.CreateIndex("news", testFields)
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Upsert(testDoc("a", "标题甲")); err != nil {
		t.Fatal(err)
	}
	if err := ix.Upsert(testDoc("b", "标题乙")); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Delete("a"); err != nil {
		t.Fatal(err)
	}
	abandonIndex(ix)

	eng2, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	ix2, err := eng2.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	st := ix2.Stats()
	if st.MemDocs != 2 || st.LiveDocs != 1 || st.Segments != 0 {
		t.Fatalf("WAL 恢复后统计不符: %+v", st)
	}
	if ix2.Live("a") {
		t.Fatal("WAL 恢复后 a 应为已删除")
	}
	if v, _ := ix2.Version("b"); v != 2 {
		t.Fatalf("b version 不符: %d", v)
	}
	doc, err := ix2.GetDoc("b")
	if err != nil || doc.Fields["title"][0] != "标题乙" {
		t.Fatalf("恢复后 GetDoc 不符: %+v err=%v", doc, err)
	}

	// 再次 flush 并重开，验证恢复结果已落段。
	if err := ix2.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := eng2.Close(); err != nil {
		t.Fatal(err)
	}

	eng3, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng3.Close() }()
	ix3, err := eng3.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	st = ix3.Stats()
	if st.Segments != 1 || st.LiveDocs != 1 {
		t.Fatalf("二次重开统计不符: %+v", st)
	}
	if _, err := ix3.GetDoc("a"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("a 应仍为删除: %v", err)
	}
	doc, err = ix3.GetDoc("b")
	if err != nil || doc.Fields["title"][0] != "标题乙" {
		t.Fatalf("二次重开 GetDoc 不符: %+v err=%v", doc, err)
	}
}

func TestAutoFlushByDocCount(t *testing.T) {
	cfg := config.Default()
	cfg.Data.Path = filepath.Join(t.TempDir(), "data")
	cfg.Data.Sync = "never"
	cfg.Data.SegmentDocs = 1000
	if err := cfg.Validate(); err != nil {
		t.Fatal(err)
	}
	eng, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng.Close() }()
	ix, err := eng.CreateIndex("news", testFields)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1000; i++ {
		doc := testDoc(fmt.Sprintf("k%04d", i), fmt.Sprintf("标题%d", i))
		if err := ix.Upsert(doc); err != nil {
			t.Fatalf("第 %d 次写入失败: %v", i, err)
		}
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		st := ix.Stats()
		if st.Segments >= 1 && st.MemDocs == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("自动 flush 未发生: %+v", ix.Stats())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := ix.GetDoc("k0999"); err != nil {
		t.Fatalf("自动 flush 后读取失败: %v", err)
	}
}

func TestDeleteOnSegmentPersists(t *testing.T) {
	eng, cfg := testEngine(t)
	ix, err := eng.CreateIndex("news", testFields)
	if err != nil {
		t.Fatal(err)
	}
	if err := ix.Upsert(testDoc("a", "标题甲")); err != nil {
		t.Fatal(err)
	}
	if err := ix.Flush(); err != nil {
		t.Fatal(err)
	}
	if _, err := ix.Delete("a"); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}

	eng2, err := Open(cfg, testLogger())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = eng2.Close() }()
	ix2, err := eng2.OpenIndex("news")
	if err != nil {
		t.Fatal(err)
	}
	if ix2.Live("a") {
		t.Fatal("段内删除未持久化")
	}
	if st := ix2.Stats(); st.LiveDocs != 0 {
		t.Fatalf("live 计数不符: %+v", st)
	}
	if _, err := ix2.GetDoc("a"); !errors.Is(err, ErrDocNotFound) {
		t.Fatalf("GetDoc 应 NotFound: %v", err)
	}
}

func TestCloseIdempotent(t *testing.T) {
	eng, _ := testEngine(t)
	if _, err := eng.CreateIndex("news", testFields); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
}
