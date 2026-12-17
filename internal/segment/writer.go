package segment

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// FieldSpec 描述段内一个字段的写入配置。
type FieldSpec struct {
	ID          uint16  `json:"id"`
	Name        string  `json:"name"`
	Index       bool    `json:"index"`
	Store       bool    `json:"store"`
	Positions   bool    `json:"positions"`
	Weight      float64 `json:"weight,omitempty"`
	Analyzer    string  `json:"analyzer,omitempty"`
	MultiValue  bool    `json:"multi_value,omitempty"`
	PositionGap int     `json:"position_gap,omitempty"`
	// HTML 为 true 时，写入前把该字段值当作 HTML 清洗成纯文本
	//（去标签/脚本/注释、解码实体、折叠空白），再进倒排与 stored。
	HTML bool `json:"html,omitempty"`
}

// TermInput 是一个已分析的 token（由 analyzer 产出）。
type TermInput struct {
	Text      string
	ValueIdx  uint32
	Ordinal   uint32
	StartRune uint32
}

// FieldInput 是一篇文档在某字段上的值与原词项。
type FieldInput struct {
	FieldID uint16
	Values  []string
	Terms   []TermInput
}

// DocInput 是一篇待写入文档（按切片顺序分配 localDocId）。
type DocInput struct {
	Key       string
	URL       string
	Version   uint64
	OrderInt  float64
	Timestamp int64
	Deleted   bool // 构建段时已删除：保留 localDocId，但不进倒排、live 位清零
	Fields    []FieldInput
}

// SegmentInput 是构建一个段的全部输入。
type SegmentInput struct {
	ID        uint64
	Base      uint32
	CreatedAt int64
	Fields    []FieldSpec
	Docs      []DocInput
}

// BuildSegment 在 tmpDir 下构建完整段（不发布）。调用方随后 PublishSegment。
func BuildSegment(tmpDir string, input *SegmentInput) (*SegmentMeta, error) {
	if err := validateInput(input); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(tmpDir, 0o755); err != nil {
		return nil, fmt.Errorf("创建段临时目录失败: %w", err)
	}

	specs := append([]FieldSpec(nil), input.Fields...)
	sort.Slice(specs, func(i, j int) bool { return specs[i].ID < specs[j].ID })
	specByID := make(map[uint16]FieldSpec, len(specs))
	for _, s := range specs {
		specByID[s.ID] = s
	}

	maxDoc := uint32(len(input.Docs))
	norms := make(map[uint16][]uint16, len(specs))
	for _, s := range specs {
		norms[s.ID] = make([]uint16, maxDoc)
	}

	if err := writeDocStoreFiles(tmpDir, input, specByID); err != nil {
		return nil, err
	}
	if err := writeDocMeta(tmpDir, input, specByID); err != nil {
		return nil, err
	}
	if err := writeKeys(tmpDir, input); err != nil {
		return nil, err
	}
	// 倒排构建会填充各字段的 norms，因此必须早于 writeNorms。
	totalTerms, err := writeInverted(tmpDir, input, specByID, norms)
	if err != nil {
		return nil, err
	}
	if err := writeNorms(tmpDir, specs, norms, maxDoc); err != nil {
		return nil, err
	}
	if err := writeLive(tmpDir, input, maxDoc); err != nil {
		return nil, err
	}

	createdAt := input.CreatedAt
	if createdAt == 0 {
		createdAt = time.Now().Unix()
	}
	var liveDocs uint32
	for i := range input.Docs {
		if !input.Docs[i].Deleted {
			liveDocs++
		}
	}
	meta := buildMeta(input, specs, norms, maxDoc, liveDocs, totalTerms, createdAt)
	if err := writeMeta(tmpDir, meta); err != nil {
		return nil, err
	}
	if _, err := WriteFooter(tmpDir); err != nil {
		return nil, err
	}
	return meta, nil
}

func validateInput(input *SegmentInput) error {
	if input == nil {
		return fmt.Errorf("SegmentInput 为空")
	}
	ids := make(map[uint16]struct{}, len(input.Fields))
	names := make(map[string]struct{}, len(input.Fields))
	for _, f := range input.Fields {
		if f.ID == 0 {
			return fmt.Errorf("字段 ID 不能为 0")
		}
		if f.Name == "" {
			return fmt.Errorf("字段名不能为空")
		}
		if _, ok := ids[f.ID]; ok {
			return fmt.Errorf("字段 ID 重复: %d", f.ID)
		}
		if _, ok := names[f.Name]; ok {
			return fmt.Errorf("字段名重复: %s", f.Name)
		}
		ids[f.ID] = struct{}{}
		names[f.Name] = struct{}{}
	}
	for i, d := range input.Docs {
		if d.Key == "" {
			return fmt.Errorf("第 %d 篇文档 key 为空", i)
		}
	}
	return nil
}

func writeDocStoreFiles(dir string, input *SegmentInput, specs map[uint16]FieldSpec) error {
	w, err := NewDocStoreWriter(filepath.Join(dir, "docstore.dat"), filepath.Join(dir, "docstore.idx"), DefaultDocBlockSize)
	if err != nil {
		return err
	}
	for i := range input.Docs {
		doc := &input.Docs[i]
		stored := &StoredDoc{Key: doc.Key, URL: doc.URL, Fields: map[string][]string{}}
		for _, fi := range doc.Fields {
			spec, ok := specs[fi.FieldID]
			if !ok || !spec.Store || len(fi.Values) == 0 {
				continue
			}
			stored.Fields[spec.Name] = append([]string(nil), fi.Values...)
		}
		if len(stored.Fields) == 0 {
			stored.Fields = nil
		}
		if err := w.Add(stored); err != nil {
			_ = w.Close()
			return err
		}
	}
	return w.Close()
}

func writeDocMeta(dir string, input *SegmentInput, specs map[uint16]FieldSpec) error {
	w, err := NewDocMetaWriter(filepath.Join(dir, "docmeta.dat"))
	if err != nil {
		return err
	}
	for i := range input.Docs {
		doc := &input.Docs[i]
		var flags uint32
		for _, fi := range doc.Fields {
			spec, ok := specs[fi.FieldID]
			if !ok {
				continue
			}
			if spec.Store && len(fi.Values) > 0 {
				flags |= FlagHasFields
			}
			if len(fi.Values) > 1 {
				flags |= FlagHasMultiValue
			}
		}
		if doc.Deleted {
			flags |= FlagDeletedAtBuild
		}
		if _, err := w.Append(DocMeta{
			OrderInt:  doc.OrderInt,
			Timestamp: doc.Timestamp,
			Version:   doc.Version,
			Flags:     flags,
		}); err != nil {
			_ = w.Close()
			return err
		}
	}
	return w.Close()
}

func writeKeys(dir string, input *SegmentInput) error {
	w, err := NewKeysWriter(filepath.Join(dir, "keys.dat"))
	if err != nil {
		return err
	}
	for i := range input.Docs {
		if err := w.Append(input.Docs[i].Key, input.Docs[i].Version); err != nil {
			_ = w.Close()
			return err
		}
	}
	return w.Close()
}

func writeNorms(dir string, specs []FieldSpec, norms map[uint16][]uint16, maxDoc uint32) error {
	w, err := NewNormsWriter(filepath.Join(dir, "norms.dat"), maxDoc)
	if err != nil {
		return err
	}
	for _, s := range specs {
		if err := w.WriteField(norms[s.ID]); err != nil {
			_ = w.Close()
			return err
		}
	}
	return w.Close()
}

func writeLive(dir string, input *SegmentInput, maxDoc uint32) error {
	b := NewLiveBitmap(maxDoc)
	for i := range input.Docs {
		if input.Docs[i].Deleted {
			b.Clear(uint32(i))
		}
	}
	return b.Write(filepath.Join(dir, "live.dat"))
}

type termPostings struct {
	fields map[uint16][]PostingEntry
}

func writeInverted(dir string, input *SegmentInput, specs map[uint16]FieldSpec, norms map[uint16][]uint16) (uint64, error) {
	terms := make(map[string]*termPostings)
	for local := range input.Docs {
		doc := &input.Docs[local]
		if doc.Deleted {
			continue
		}
		for _, fi := range doc.Fields {
			spec, ok := specs[fi.FieldID]
			if !ok || !spec.Index {
				continue
			}
			if uint32(len(fi.Terms)) > 65535 {
				return 0, fmt.Errorf("文档 %q 字段 %s 的 term 数超过 65535", doc.Key, spec.Name)
			}
			norms[fi.FieldID][local] = uint16(len(fi.Terms))

			byText := make(map[string][]Position)
			for _, t := range fi.Terms {
				if t.Text == "" {
					continue
				}
				byText[t.Text] = append(byText[t.Text], Position{
					ValueIdx: t.ValueIdx, Ordinal: t.Ordinal, StartRune: t.StartRune,
				})
			}
			for text, positions := range byText {
				tp, ok := terms[text]
				if !ok {
					tp = &termPostings{fields: make(map[uint16][]PostingEntry)}
					terms[text] = tp
				}
				tp.fields[fi.FieldID] = append(tp.fields[fi.FieldID], PostingEntry{
					LocalDocID: uint32(local),
					TF:         uint32(len(positions)),
					Positions:  positions,
				})
			}
		}
	}

	postPath := filepath.Join(dir, "post.dat")
	posPath := filepath.Join(dir, "pos.dat")
	skipPath := filepath.Join(dir, "skip.dat")
	pw, err := NewPostingsWriter(postPath, posPath, skipPath)
	if err != nil {
		return 0, err
	}
	tw, err := NewTermDictWriter(filepath.Join(dir, "terms.dat"), filepath.Join(dir, "terms.idx"))
	if err != nil {
		_ = pw.Close()
		return 0, err
	}

	termNames := make([]string, 0, len(terms))
	for name := range terms {
		termNames = append(termNames, name)
	}
	sort.Strings(termNames)

	for _, name := range termNames {
		tp := terms[name]
		fieldIDs := make([]uint16, 0, len(tp.fields))
		for id := range tp.fields {
			fieldIDs = append(fieldIDs, id)
		}
		sort.Slice(fieldIDs, func(i, j int) bool { return fieldIDs[i] < fieldIDs[j] })

		info := TermInfo{Term: name}
		var allDocs []uint32
		for _, id := range fieldIDs {
			entries := tp.fields[id]
			list, err := pw.WriteList(entries)
			if err != nil {
				return 0, fmt.Errorf("写 term %q 字段 %d 失败: %w", name, id, err)
			}
			info.Fields = append(info.Fields, TermFieldInfo{
				FieldID: id,
				DF:      uint32(len(entries)),
				PostOff: list.PostOff,
				PostLen: list.PostLen,
				SkipOff: list.SkipOff,
				SkipLen: list.SkipLen,
				MaxTF:   list.MaxTF,
			})
			for _, e := range entries {
				allDocs = append(allDocs, e.LocalDocID)
			}
		}
		info.DF = unionDF(allDocs)
		if err := tw.Add(info); err != nil {
			_ = pw.Close()
			_ = tw.Close()
			return 0, err
		}
	}
	if err := pw.Close(); err != nil {
		_ = tw.Close()
		return 0, err
	}
	if err := tw.Close(); err != nil {
		return 0, err
	}
	return tw.TermCount(), nil
}

func unionDF(docs []uint32) uint32 {
	if len(docs) == 0 {
		return 0
	}
	sort.Slice(docs, func(i, j int) bool { return docs[i] < docs[j] })
	count := uint32(1)
	for i := 1; i < len(docs); i++ {
		if docs[i] != docs[i-1] {
			count++
		}
	}
	return count
}

func buildMeta(input *SegmentInput, specs []FieldSpec, norms map[uint16][]uint16, maxDoc, liveDocs uint32, termCount uint64, createdAt int64) *SegmentMeta {
	meta := &SegmentMeta{
		ID:        input.ID,
		Base:      input.Base,
		MaxDoc:    maxDoc,
		LiveDocs:  liveDocs,
		TermCount: termCount,
		CreatedAt: createdAt,
	}
	for _, s := range specs {
		var total, docs uint32
		for _, n := range norms[s.ID] {
			if n > 0 {
				total += uint32(n)
				docs++
			}
		}
		avg := 0.0
		if docs > 0 {
			avg = float64(total) / float64(docs)
		}
		meta.Fields = append(meta.Fields, FieldMeta{
			ID: s.ID, Name: s.Name, AvgLen: avg, Docs: docs,
		})
	}
	return meta
}
