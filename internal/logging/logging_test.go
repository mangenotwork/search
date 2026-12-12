package logging

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"
)

func TestNewLevels(t *testing.T) {
	for _, level := range []string{"debug", "info", "warn", "error", "WARN"} {
		if _, err := New(level, &bytes.Buffer{}); err != nil {
			t.Fatalf("级别 %q 应合法: %v", level, err)
		}
	}
	if _, err := New("trace", &bytes.Buffer{}); err == nil {
		t.Fatal("非法级别应报错")
	}
}

func TestJSONOutput(t *testing.T) {
	var buf bytes.Buffer
	log, err := New("info", &buf)
	if err != nil {
		t.Fatal(err)
	}
	log.Info("hello", "request_id", "abc", "n", 1)

	var m map[string]any
	if err := json.Unmarshal(buf.Bytes(), &m); err != nil {
		t.Fatalf("日志不是 JSON 行: %v (%q)", err, buf.String())
	}
	if m["msg"] != "hello" || m["request_id"] != "abc" {
		t.Fatalf("日志字段不符: %v", m)
	}
	if m["level"] != slog.LevelInfo.String() {
		t.Fatalf("级别字段不符: %v", m["level"])
	}
}
