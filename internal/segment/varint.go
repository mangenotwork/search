package segment

import (
	"encoding/binary"
	"fmt"
)

// AppendUvarint 追加一个无符号 varint。
func AppendUvarint(dst []byte, v uint64) []byte {
	return binary.AppendUvarint(dst, v)
}

// EncodeUvarints 编码一组无符号整数。
func EncodeUvarints(vals []uint64) []byte {
	buf := make([]byte, 0, len(vals)*2)
	for _, v := range vals {
		buf = AppendUvarint(buf, v)
	}
	return buf
}

// DecodeUvarints 解码一组无符号整数。
func DecodeUvarints(data []byte) ([]uint64, error) {
	vals := make([]uint64, 0, 16)
	for len(data) > 0 {
		v, n := binary.Uvarint(data)
		if n <= 0 {
			return nil, fmt.Errorf("uvarint 解码失败: n=%d 剩余 %d 字节", n, len(data))
		}
		vals = append(vals, v)
		data = data[n:]
	}
	return vals, nil
}

// EncodeDeltas 把严格递增的 docId 序列编码为「首条绝对值 + 后续增量」。
func EncodeDeltas(ids []uint32) ([]byte, error) {
	buf := make([]byte, 0, len(ids)*2)
	var prev uint32
	for i, id := range ids {
		if i > 0 && id <= prev {
			return nil, fmt.Errorf("docId 必须严格递增: %d 之后出现 %d", prev, id)
		}
		var delta uint64
		if i > 0 {
			delta = uint64(id - prev)
		} else {
			delta = uint64(id)
		}
		buf = AppendUvarint(buf, delta)
		prev = id
	}
	return buf, nil
}

// DecodeDeltas 解码「首条绝对值 + 后续增量」。
func DecodeDeltas(data []byte) ([]uint32, error) {
	vals, err := DecodeUvarints(data)
	if err != nil {
		return nil, err
	}
	ids := make([]uint32, len(vals))
	var prev uint64
	for i, v := range vals {
		if v > 1<<32-1 {
			return nil, fmt.Errorf("docId 溢出 uint32: %d", v)
		}
		if i > 0 && v == 0 {
			return nil, fmt.Errorf("docId 增量不能为 0（索引 %d）", i)
		}
		prev += v
		if prev > 1<<32-1 {
			return nil, fmt.Errorf("docId 溢出 uint32: %d", prev)
		}
		ids[i] = uint32(prev)
	}
	return ids, nil
}
