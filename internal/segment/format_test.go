package segment

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeSegmentDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for i, name := range SegmentFiles {
		body := []byte(fmt.Sprintf("file-%d-%s", i, name))
		if err := os.WriteFile(filepath.Join(dir, name), body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestFooterRoundTrip(t *testing.T) {
	dir := makeSegmentDir(t)
	f, err := WriteFooter(dir)
	if err != nil {
		t.Fatalf("WriteFooter 失败: %v", err)
	}
	if f.Version != SegmentFormatVersion {
		t.Fatalf("版本错误: %d", f.Version)
	}
	if len(f.Files) != len(SegmentFiles) {
		t.Fatalf("文件条目数不符: %d", len(f.Files))
	}
	if err := ValidateSegment(dir); err != nil {
		t.Fatalf("ValidateSegment 失败: %v", err)
	}

	got, err := ReadFooter(dir)
	if err != nil {
		t.Fatalf("ReadFooter 失败: %v", err)
	}
	if got.Files["terms.dat"].Size == 0 {
		t.Fatal("terms.dat 大小不应为 0")
	}
}

func TestValidateDetectsCRCChange(t *testing.T) {
	dir := makeSegmentDir(t)
	if _, err := WriteFooter(dir); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "terms.dat")
	body := []byte("file-X-terms.dat") // 与生成内容同长度，仅内容不同
	if err := os.WriteFile(path, body, 0o644); err != nil {
		t.Fatal(err)
	}
	err := ValidateSegment(dir)
	if err == nil || !strings.Contains(err.Error(), "terms.dat") {
		t.Fatalf("应检测到 terms.dat CRC 变化，实际: %v", err)
	}
}

func TestValidateDetectsMissingFile(t *testing.T) {
	dir := makeSegmentDir(t)
	if _, err := WriteFooter(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "post.dat")); err != nil {
		t.Fatal(err)
	}
	err := ValidateSegment(dir)
	if err == nil || !strings.Contains(err.Error(), "post.dat") {
		t.Fatalf("应检测到 post.dat 缺失，实际: %v", err)
	}
}

func TestDecodeFooterBadMagic(t *testing.T) {
	if _, err := decodeFooter([]byte("BADMAGIC\x01\x00\x00\x00\x00\x00\x00\x00")); err == nil {
		t.Fatal("非法魔数应报错")
	}
}

func TestPublishSegment(t *testing.T) {
	parent := t.TempDir()
	tmp := filepath.Join(parent, "tmp-seg")
	final := filepath.Join(parent, "seg_000001")
	if err := os.MkdirAll(tmp, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmp, "meta.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishSegment(tmp, final); err != nil {
		t.Fatalf("发布失败: %v", err)
	}
	if _, err := os.Stat(final); err != nil {
		t.Fatalf("目标目录不存在: %v", err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatal("临时目录应已移走")
	}
	if err := PublishSegment(tmp, final); err == nil {
		t.Fatal("目标已存在时应报错")
	}
}

func FuzzDecodeFooter(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte("SRCHSEG1"))
	f.Add([]byte("SRCHSEG1\x01\x00\x00\x00\x02\x00\x00\x00"))
	f.Fuzz(func(t *testing.T, b []byte) {
		_, _ = decodeFooter(b)
	})
}
