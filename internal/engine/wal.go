package engine

import (
	"encoding/binary"
	"encoding/json"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// WAL 操作类型。
const (
	opUpsert byte = 1
	opDelete byte = 2
)

type walRecord struct {
	Op      byte
	Payload []byte
}

type walUpsert struct {
	Key       string              `json:"key"`
	URL       string              `json:"url"`
	Version   uint64              `json:"version"`
	OrderInt  float64             `json:"order_int"`
	Timestamp int64               `json:"timestamp"`
	Fields    []segmentFieldInput `json:"fields"`
}

type segmentFieldInput = segment.FieldInput

type walDelete struct {
	Key     string `json:"key"`
	Version uint64 `json:"version"`
}

// walWriter 追加写 WAL，支持 always/interval/never 三种同步策略。
type walWriter struct {
	f        *os.File
	path     string
	policy   string
	lastSync time.Time
}

func newWALWriter(path, policy string) (*walWriter, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return nil, fmt.Errorf("打开 WAL 失败: %w", err)
	}
	return &walWriter{f: f, path: path, policy: policy, lastSync: time.Now()}, nil
}

func (w *walWriter) append(op byte, payload []byte) error {
	buf := make([]byte, 4+4+1+len(payload))
	binary.LittleEndian.PutUint32(buf[0:4], uint32(len(payload)))
	binary.LittleEndian.PutUint32(buf[4:8], crc32.Checksum([]byte(payload), crc32.MakeTable(crc32.Castagnoli)))
	buf[8] = op
	copy(buf[9:], payload)
	if _, err := w.f.Write(buf); err != nil {
		return fmt.Errorf("写 WAL 失败: %w", err)
	}
	switch w.policy {
	case "always":
		return w.syncNow()
	case "interval":
		if time.Since(w.lastSync) >= 200*time.Millisecond {
			return w.syncNow()
		}
	}
	return nil
}

func (w *walWriter) syncNow() error {
	w.lastSync = time.Now()
	return w.f.Sync()
}

func (w *walWriter) close() error { return w.f.Close() }

// readWAL 读取一个 WAL 文件的全部记录。
func readWAL(path string) ([]walRecord, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("打开 WAL 失败: %w", err)
	}
	defer func() { _ = f.Close() }()

	var records []walRecord
	for {
		head := make([]byte, 9)
		if _, err := io.ReadFull(f, head); err != nil {
			if err == io.EOF {
				break
			}
			return nil, fmt.Errorf("WAL 头截断: %w", err)
		}
		size := binary.LittleEndian.Uint32(head[0:4])
		sum := binary.LittleEndian.Uint32(head[4:8])
		op := head[8]
		if size > 64<<20 {
			return nil, fmt.Errorf("WAL 记录过大: %d", size)
		}
		payload := make([]byte, size)
		if _, err := io.ReadFull(f, payload); err != nil {
			return nil, fmt.Errorf("WAL 内容截断: %w", err)
		}
		if crc32.Checksum(payload, crc32.MakeTable(crc32.Castagnoli)) != sum {
			return nil, fmt.Errorf("WAL 记录 CRC 不符（文件 %s）", filepath.Base(path))
		}
		records = append(records, walRecord{Op: op, Payload: payload})
	}
	return records, nil
}

// listWALFiles 返回按序号排序的 WAL 文件。
func listWALFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var files []string
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".log") {
			continue
		}
		files = append(files, filepath.Join(dir, ent.Name()))
	}
	sort.Strings(files)
	return files, nil
}

func encodeUpsert(u walUpsert) ([]byte, error) { return json.Marshal(u) }
func encodeDelete(d walDelete) ([]byte, error) { return json.Marshal(d) }
func decodeUpsert(b []byte) (walUpsert, error) {
	var u walUpsert
	err := json.Unmarshal(b, &u)
	return u, err
}
func decodeDelete(b []byte) (walDelete, error) {
	var d walDelete
	err := json.Unmarshal(b, &d)
	return d, err
}
func walFileName(seq uint64) string { return fmt.Sprintf("%06d.log", seq) }
