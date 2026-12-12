// Package segment 实现段文件格式、编解码与读写。
package segment

import (
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
)

// 段格式常量。格式变更需递增 SegmentFormatVersion。
const (
	SegmentFormatVersion uint32 = 1
	SegmentMagic                = "SRCHSEG1"
	FooterFile                  = "footer"
	MetaFile                    = "meta.json"
)

// SegmentFiles 是段目录内的固定文件列表（footer 本身不在其中）。
var SegmentFiles = []string{
	MetaFile,
	"terms.idx",
	"terms.dat",
	"post.dat",
	"pos.dat",
	"skip.dat",
	"norms.dat",
	"docmeta.dat",
	"docstore.idx",
	"docstore.dat",
	"keys.dat",
	"live.dat",
}

// FileInfo 记录文件大小与 CRC32C。
type FileInfo struct {
	Size int64
	CRC  uint32
}

// Footer 描述段内所有文件，用于打开时校验完整性。
type Footer struct {
	Version uint32
	Files   map[string]FileInfo
}

// WriteFooter 计算各文件大小/CRC 并写入 footer。
// 说明：M1 采用"写完回读"计算 CRC，后续可改为写入时流式累计。
func WriteFooter(dir string) (*Footer, error) {
	f := &Footer{Version: SegmentFormatVersion, Files: make(map[string]FileInfo, len(SegmentFiles))}
	for _, name := range SegmentFiles {
		path := filepath.Join(dir, name)
		size, crc, err := checksumFile(path)
		if err != nil {
			return nil, fmt.Errorf("校验文件 %s 失败: %w", name, err)
		}
		f.Files[name] = FileInfo{Size: size, CRC: crc}
	}
	buf, err := encodeFooter(f)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, FooterFile), buf, 0o644); err != nil {
		return nil, fmt.Errorf("写入 footer 失败: %w", err)
	}
	return f, nil
}

// ReadFooter 读取并解析 footer。
func ReadFooter(dir string) (*Footer, error) {
	buf, err := os.ReadFile(filepath.Join(dir, FooterFile))
	if err != nil {
		return nil, fmt.Errorf("读取 footer 失败: %w", err)
	}
	return decodeFooter(buf)
}

func encodeFooter(f *Footer) ([]byte, error) {
	names := make([]string, 0, len(f.Files))
	for name := range f.Files {
		names = append(names, name)
	}
	sort.Strings(names)

	buf := make([]byte, 0, 16+len(names)*24)
	buf = append(buf, SegmentMagic...)
	buf = binary.LittleEndian.AppendUint32(buf, f.Version)
	buf = binary.LittleEndian.AppendUint16(buf, uint16(len(names)))
	buf = binary.LittleEndian.AppendUint16(buf, 0) // reserved

	for _, name := range names {
		if len(name) > 255 {
			return nil, fmt.Errorf("文件名过长: %s", name)
		}
		info := f.Files[name]
		buf = append(buf, byte(len(name)))
		buf = append(buf, name...)
		buf = binary.LittleEndian.AppendUint64(buf, uint64(info.Size))
		buf = binary.LittleEndian.AppendUint32(buf, info.CRC)
	}
	return buf, nil
}

func decodeFooter(buf []byte) (*Footer, error) {
	const headerSize = 8 + 4 + 2 + 2
	if len(buf) < headerSize {
		return nil, fmt.Errorf("footer 过短: %d 字节", len(buf))
	}
	if string(buf[:8]) != SegmentMagic {
		return nil, fmt.Errorf("footer 魔数不符: %q", buf[:8])
	}
	version := binary.LittleEndian.Uint32(buf[8:12])
	if version != SegmentFormatVersion {
		return nil, fmt.Errorf("段格式版本不支持: %d（期望 %d）", version, SegmentFormatVersion)
	}
	count := int(binary.LittleEndian.Uint16(buf[12:14]))
	f := &Footer{Version: version, Files: make(map[string]FileInfo, count)}

	off := headerSize
	for i := 0; i < count; i++ {
		if off >= len(buf) {
			return nil, fmt.Errorf("footer 条目 %d 截断", i)
		}
		nameLen := int(buf[off])
		off++
		if off+nameLen > len(buf) {
			return nil, fmt.Errorf("footer 文件名截断")
		}
		name := string(buf[off : off+nameLen])
		off += nameLen
		if off+12 > len(buf) {
			return nil, fmt.Errorf("footer 条目 %q 截断", name)
		}
		size := int64(binary.LittleEndian.Uint64(buf[off : off+8]))
		off += 8
		crc := binary.LittleEndian.Uint32(buf[off : off+4])
		off += 4
		f.Files[name] = FileInfo{Size: size, CRC: crc}
	}
	if off != len(buf) {
		return nil, fmt.Errorf("footer 长度不符: 解析到 %d，实际 %d", off, len(buf))
	}
	return f, nil
}

// ValidateSegment 校验段目录：文件齐全、大小与 CRC 一致。
func ValidateSegment(dir string) error {
	f, err := ReadFooter(dir)
	if err != nil {
		return err
	}
	if len(f.Files) == 0 {
		return fmt.Errorf("footer 不含文件条目")
	}
	for _, name := range SegmentFiles {
		info, ok := f.Files[name]
		if !ok {
			return fmt.Errorf("footer 缺少文件条目: %s", name)
		}
		path := filepath.Join(dir, name)
		size, crc, err := checksumFile(path)
		if err != nil {
			return err
		}
		if size != info.Size {
			return fmt.Errorf("文件 %s 大小不符: 实际 %d，footer %d", name, size, info.Size)
		}
		if crc != info.CRC {
			return fmt.Errorf("文件 %s CRC 不符", name)
		}
	}
	return nil
}

func checksumFile(path string) (int64, uint32, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = f.Close() }()

	h := crc32.New(crc32.MakeTable(crc32.Castagnoli))
	// 分段读取，避免整文件载入内存。
	buf := make([]byte, 64*1024)
	var size int64
	for {
		n, err := f.Read(buf)
		if n > 0 {
			size += int64(n)
			_, _ = h.Write(buf[:n])
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return 0, 0, err
		}
	}
	return size, h.Sum32(), nil
}

// PublishSegment 把构建完成的临时目录原子发布为正式段目录。
// 目标已存在时直接报错，避免覆盖已有段。
func PublishSegment(tmpDir, finalDir string) error {
	if _, err := os.Stat(finalDir); err == nil {
		return fmt.Errorf("段目录已存在: %s", finalDir)
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(tmpDir, finalDir); err != nil {
		return fmt.Errorf("发布段目录失败: %w", err)
	}
	return SyncDir(filepath.Dir(finalDir))
}

// SyncDir 尽力把目录元数据刷盘；Windows 不支持目录 fsync，忽略该错误。
func SyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if err := f.Sync(); err != nil && runtime.GOOS != "windows" {
		return err
	}
	return nil
}
