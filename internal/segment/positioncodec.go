package segment

import "fmt"

// encodePositions 编码一条倒排记录的位置区。
// 规则：doc 内第一条写绝对值；之后同值时写增量，值切换时起始偏移写绝对值。
func encodePositions(positions []Position) ([]byte, error) {
	buf := make([]byte, 0, len(positions)*6)
	var prev Position
	for i, p := range positions {
		if i == 0 {
			buf = AppendUvarint(buf, uint64(p.ValueIdx))
			buf = AppendUvarint(buf, uint64(p.Ordinal))
			buf = AppendUvarint(buf, uint64(p.StartRune))
			prev = p
			continue
		}
		if p.ValueIdx < prev.ValueIdx {
			return nil, fmt.Errorf("valueIdx 回退: %d -> %d", prev.ValueIdx, p.ValueIdx)
		}
		if p.Ordinal <= prev.Ordinal {
			return nil, fmt.Errorf("ordinal 未递增: %d -> %d", prev.Ordinal, p.Ordinal)
		}
		if p.ValueIdx == prev.ValueIdx && p.StartRune < prev.StartRune {
			return nil, fmt.Errorf("同值内起始偏移回退: %d -> %d", prev.StartRune, p.StartRune)
		}
		vd := p.ValueIdx - prev.ValueIdx
		buf = AppendUvarint(buf, uint64(vd))
		buf = AppendUvarint(buf, uint64(p.Ordinal-prev.Ordinal))
		if vd == 0 {
			buf = AppendUvarint(buf, uint64(p.StartRune-prev.StartRune))
		} else {
			buf = AppendUvarint(buf, uint64(p.StartRune))
		}
		prev = p
	}
	return buf, nil
}

// decodePositions 从 data[off:] 解出 count 个位置，并推进 off。
func decodePositions(data []byte, off *int, count uint32) ([]Position, error) {
	if count > 1<<20 {
		return nil, fmt.Errorf("位置数量异常: %d", count)
	}
	out := make([]Position, 0, count)
	var prev Position
	for i := uint32(0); i < count; i++ {
		vd, err := readUvarintAt(data, off)
		if err != nil {
			return nil, fmt.Errorf("解析 valueDelta 失败: %w", err)
		}
		od, err := readUvarintAt(data, off)
		if err != nil {
			return nil, fmt.Errorf("解析 ordinalDelta 失败: %w", err)
		}
		sd, err := readUvarintAt(data, off)
		if err != nil {
			return nil, fmt.Errorf("解析 startDelta 失败: %w", err)
		}

		var p Position
		if i == 0 {
			p = Position{ValueIdx: uint32(vd), Ordinal: uint32(od), StartRune: uint32(sd)}
		} else {
			p.ValueIdx = prev.ValueIdx + uint32(vd)
			p.Ordinal = prev.Ordinal + uint32(od)
			if vd > 0 {
				p.StartRune = uint32(sd)
			} else {
				p.StartRune = prev.StartRune + uint32(sd)
			}
		}
		out = append(out, p)
		prev = p
	}
	return out, nil
}
