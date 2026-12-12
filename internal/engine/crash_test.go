package engine

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/mangenotwork/search/internal/config"
)

// TestCrashRecovery 通过子进程异常退出模拟崩溃：子进程写入后直接 os.Exit，
// 父进程重启索引并校验所有已确认写入仍可读。重复 20 轮。
func TestCrashRecovery(t *testing.T) {
	if os.Getenv("SEARCHD_CRASH_CHILD") == "1" {
		runCrashChild(t)
		return
	}
	if testing.Short() {
		t.Skip("short 模式跳过崩溃恢复测试")
	}
	dataPath := filepath.Join(t.TempDir(), "data")
	const rounds = 20
	const perRound = 3
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for round := 0; round < rounds; round++ {
		cmd := exec.Command(exe, "-test.run=TestCrashRecovery")
		cmd.Env = append(os.Environ(),
			"SEARCHD_CRASH_CHILD=1",
			"SEARCHD_CRASH_DATA="+dataPath,
			"SEARCHD_CRASH_ROUND="+strconv.Itoa(round),
		)
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Run(); err == nil {
			t.Fatalf("第 %d 轮子进程应异常退出", round)
		}

		cfg := crashConfig(dataPath)
		eng, err := Open(cfg, testLogger())
		if err != nil {
			t.Fatalf("第 %d 轮重启失败: %v", round, err)
		}
		ix, err := eng.OpenIndex("news")
		if err != nil {
			_ = eng.Close()
			t.Fatalf("第 %d 轮打开索引失败: %v", round, err)
		}
		for r := 0; r <= round; r++ {
			for i := 0; i < perRound; i++ {
				key := fmt.Sprintf("r%02d-%d", r, i)
				doc, err := ix.GetDoc(key)
				if err != nil {
					_ = eng.Close()
					t.Fatalf("第 %d 轮丢失文档 %s: %v", round, key, err)
				}
				if doc.Key != key {
					_ = eng.Close()
					t.Fatalf("第 %d 轮文档 key 不符: %s", round, doc.Key)
				}
			}
		}
		if err := eng.Close(); err != nil {
			t.Fatalf("第 %d 轮关闭失败: %v", round, err)
		}
	}
}

func crashConfig(dataPath string) *config.Config {
	cfg := config.Default()
	cfg.Data.Path = dataPath
	cfg.Data.Sync = "always"
	_ = cfg.Validate()
	return cfg
}

func runCrashChild(t *testing.T) {
	dataPath := os.Getenv("SEARCHD_CRASH_DATA")
	round, _ := strconv.Atoi(os.Getenv("SEARCHD_CRASH_ROUND"))
	cfg := crashConfig(dataPath)
	eng, err := Open(cfg, testLogger())
	if err != nil {
		fmt.Fprintln(os.Stderr, "child open:", err)
		os.Exit(2)
	}
	ix, err := eng.OpenIndex("news")
	if err != nil {
		ix, err = eng.CreateIndex("news", testFields)
		if err != nil {
			fmt.Fprintln(os.Stderr, "child create:", err)
			os.Exit(2)
		}
	}
	for i := 0; i < 3; i++ {
		doc := testDoc(fmt.Sprintf("r%02d-%d", round, i), fmt.Sprintf("崩溃标题%d", i))
		if err := ix.Upsert(doc); err != nil {
			fmt.Fprintln(os.Stderr, "child upsert:", err)
			os.Exit(2)
		}
	}
	// 不调用 engine.Close，直接异常退出，WAL 是唯一持久化保证。
	os.Exit(3)
}
