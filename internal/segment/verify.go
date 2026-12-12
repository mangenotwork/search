package segment

import (
	"fmt"
)

// VerifySegment 全量解码并做语义校验（比 footer CRC 更严格）：
// term/df/maxTF、倒排与位置、norms、docstore/keys/docmeta、live 计数。
func VerifySegment(dir string) error {
	r, err := OpenSegment(dir, 0, 0)
	if err != nil {
		return err
	}
	defer func() { _ = r.Close() }()

	meta := r.Meta()
	fieldIdx := make(map[uint16]int, len(meta.Fields))
	for i, f := range meta.Fields {
		fieldIdx[f.ID] = i
	}
	expectedNorms := make([][]uint16, len(meta.Fields))
	for i := range expectedNorms {
		expectedNorms[i] = make([]uint16, meta.MaxDoc)
	}

	var termCount uint64
	err = r.Terms().Iterate(func(info *TermInfo) error {
		termCount++
		var docs []uint32
		for _, f := range info.Fields {
			idx, ok := fieldIdx[f.FieldID]
			if !ok {
				return fmt.Errorf("term %q 引用了未知字段 %d", info.Term, f.FieldID)
			}
			list, err := r.Postings().List(ListInfo{
				PostOff: f.PostOff, PostLen: f.PostLen,
				SkipOff: f.SkipOff, SkipLen: f.SkipLen, MaxTF: f.MaxTF,
			})
			if err != nil {
				return fmt.Errorf("term %q 字段 %d 读取失败: %w", info.Term, f.FieldID, err)
			}
			if list.Len() != int(f.DF) {
				return fmt.Errorf("term %q 字段 %d df 不符: 列表 %d，term 记录 %d", info.Term, f.FieldID, list.Len(), f.DF)
			}
			var observedMaxTF uint32
			for i := 0; i < list.Len(); i++ {
				p, err := list.At(i)
				if err != nil {
					return err
				}
				if p.TF > observedMaxTF {
					observedMaxTF = p.TF
				}
				if p.TF > 65535 {
					return fmt.Errorf("term %q tf 超限: %d", info.Term, p.TF)
				}
				if uint32(expectedNorms[idx][p.LocalDocID])+p.TF > 65535 {
					return fmt.Errorf("term %q 文档 %d 的 norms 溢出", info.Term, p.LocalDocID)
				}
				expectedNorms[idx][p.LocalDocID] += uint16(p.TF)
				pos, err := list.Positions(i)
				if err != nil {
					return fmt.Errorf("term %q 字段 %d 文档 %d 位置读取失败: %w", info.Term, f.FieldID, p.LocalDocID, err)
				}
				if pos != nil {
					if uint32(len(pos)) != p.TF {
						return fmt.Errorf("term %q 文档 %d 位置数不符: %d != tf %d", info.Term, p.LocalDocID, len(pos), p.TF)
					}
					if err := checkPositionOrder(pos); err != nil {
						return fmt.Errorf("term %q 文档 %d: %w", info.Term, p.LocalDocID, err)
					}
				}
				docs = append(docs, p.LocalDocID)
			}
			if observedMaxTF != f.MaxTF {
				return fmt.Errorf("term %q 字段 %d maxTF 不符: 实际 %d，记录 %d", info.Term, f.FieldID, observedMaxTF, f.MaxTF)
			}
		}
		if unionDF(docs) != info.DF {
			return fmt.Errorf("term %q df 不符: 并集 %d，记录 %d", info.Term, unionDF(docs), info.DF)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if termCount != meta.TermCount {
		return fmt.Errorf("term 总数不符: 遍历 %d，meta %d", termCount, meta.TermCount)
	}

	for i, f := range meta.Fields {
		for local := uint32(0); local < meta.MaxDoc; local++ {
			got, ok := r.Norm(f.ID, local)
			if !ok {
				return fmt.Errorf("norms 缺少字段 %d 文档 %d", f.ID, local)
			}
			if got != expectedNorms[i][local] {
				return fmt.Errorf("norms 不符: 字段 %d 文档 %d 实际 %d，期望 %d", f.ID, local, got, expectedNorms[i][local])
			}
		}
	}

	for local := uint32(0); local < meta.MaxDoc; local++ {
		doc, err := r.Doc(local)
		if err != nil {
			return fmt.Errorf("docstore 文档 %d 读取失败: %w", local, err)
		}
		key, ok := r.Key(local)
		if !ok {
			return fmt.Errorf("keys 缺少文档 %d", local)
		}
		if doc.Key != key {
			return fmt.Errorf("文档 %d key 不一致: docstore %q，keys %q", local, doc.Key, key)
		}
		dm, err := r.DocMeta(local)
		if err != nil {
			return fmt.Errorf("docmeta 文档 %d 读取失败: %w", local, err)
		}
		version, _ := r.Version(local)
		if dm.Version != version {
			return fmt.Errorf("文档 %d version 不一致: docmeta %d，keys %d", local, dm.Version, version)
		}
	}

	if live := r.LiveCount(); live != meta.LiveDocs {
		return fmt.Errorf("live 计数不符: 位图 %d，meta %d", live, meta.LiveDocs)
	}
	return nil
}

func checkPositionOrder(pos []Position) error {
	for i := 1; i < len(pos); i++ {
		if pos[i].ValueIdx < pos[i-1].ValueIdx {
			return fmt.Errorf("valueIdx 回退")
		}
		if pos[i].ValueIdx == pos[i-1].ValueIdx {
			if pos[i].Ordinal <= pos[i-1].Ordinal {
				return fmt.Errorf("ordinal 未递增")
			}
			if pos[i].StartRune < pos[i-1].StartRune {
				return fmt.Errorf("起始偏移回退")
			}
		}
	}
	return nil
}
