package segment

import (
	"encoding/binary"
	"fmt"
)

// EncodeTermBlock 用前编码（前一条共享前缀 + 后缀）编码一个有序 term 块。
// terms 必须按字节序严格递增（调用方负责排序去重）。
func EncodeTermBlock(terms [][]byte) ([]byte, error) {
	buf := make([]byte, 0, len(terms)*8)
	buf = AppendUvarint(buf, uint64(len(terms)))

	var prev []byte
	for i, term := range terms {
		if len(term) == 0 {
			return nil, fmt.Errorf("第 %d 个 term 为空", i)
		}
		if i > 0 && string(prev) >= string(term) {
			return nil, fmt.Errorf("term 未严格递增: %q 之后出现 %q", prev, term)
		}
		shared := commonPrefixLen(prev, term)
		buf = AppendUvarint(buf, uint64(shared))
		buf = AppendUvarint(buf, uint64(len(term)-shared))
		buf = append(buf, term[shared:]...)
		prev = term
	}
	return buf, nil
}

// DecodeTermBlock 解码前编码 term 块。
func DecodeTermBlock(data []byte) ([][]byte, error) {
	count, n := binary.Uvarint(data)
	if n <= 0 {
		return nil, fmt.Errorf("term 块头损坏")
	}
	off := n
	if count > uint64(len(data)) { // 每个 term 至少 2 字节编码
		return nil, fmt.Errorf("term 数量异常: %d", count)
	}
	terms := make([][]byte, 0, count)
	var prev []byte
	for i := uint64(0); i < count; i++ {
		shared, n := binary.Uvarint(data[off:])
		if n <= 0 {
			return nil, fmt.Errorf("第 %d 个 term 的共享前缀长度损坏", i)
		}
		off += n
		suffixLen, n := binary.Uvarint(data[off:])
		if n <= 0 {
			return nil, fmt.Errorf("第 %d 个 term 的后缀长度损坏", i)
		}
		off += n
		if shared > uint64(len(prev)) {
			return nil, fmt.Errorf("第 %d 个 term 的共享前缀越界: %d > %d", i, shared, len(prev))
		}
		if suffixLen > uint64(len(data)-off) {
			return nil, fmt.Errorf("第 %d 个 term 的后缀越界", i)
		}
		term := make([]byte, int(shared)+int(suffixLen))
		copy(term, prev[:shared])
		copy(term[shared:], data[off:off+int(suffixLen)])
		off += int(suffixLen)
		terms = append(terms, term)
		prev = term
	}
	if off != len(data) {
		return nil, fmt.Errorf("term 块有多余字节: 解析到 %d，总长 %d", off, len(data))
	}
	return terms, nil
}

func commonPrefixLen(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}
