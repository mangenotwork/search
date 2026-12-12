package segment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVerifySegment(t *testing.T) {
	dir, _ := buildTestSegment(t, 130)
	if err := VerifySegment(dir); err != nil {
		t.Fatalf("正常段校验失败: %v", err)
	}
}

func TestVerifyDetectsSemanticCorruption(t *testing.T) {
	dir, _ := buildTestSegment(t, 20)
	// 篡改 norms.dat 后重写 footer，让 CRC 校验通过，只能靠语义校验发现。
	path := filepath.Join(dir, "norms.dat")
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	raw[0] ^= 0xff
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteFooter(dir); err != nil {
		t.Fatal(err)
	}
	err = VerifySegment(dir)
	if err == nil || !strings.Contains(err.Error(), "norms") {
		t.Fatalf("应检测到 norms 语义错误，实际: %v", err)
	}
}
