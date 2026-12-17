package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/mangenotwork/search/internal/htmlstrip"
	"github.com/mangenotwork/search/internal/segment"
)

// Document 是 HTTP 写入的原始文档（字段值已归一为数组）。
type Document struct {
	Key       string
	URL       string
	OrderInt  float64
	Timestamp int64
	Fields    map[string][]string
}

// Schema 是创建索引时的 schema。
type Schema struct {
	Dynamic       bool
	DefaultFields []string
	Fields        []segment.FieldSpec
	Settings      *ManifestSettings
}

// SchemaInfo 返回索引 schema 信息。
type SchemaInfo struct {
	Dynamic       bool                `json:"dynamic"`
	DefaultFields []string            `json:"default_fields"`
	Fields        []segment.FieldSpec `json:"fields"`
	Settings      ManifestSettings    `json:"settings"`
}

// CreateIndexWithSchema 创建索引；字段 ID 缺省时按入参顺序分配。
func (e *Engine) CreateIndexWithSchema(name string, schema Schema) (*Index, error) {
	fields, err := assignFieldIDs(schema.Fields)
	if err != nil {
		return nil, err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if !indexNameRe.MatchString(name) {
		return nil, fmt.Errorf("%w: 非法索引名 %q", ErrInvalidArgument, name)
	}
	if _, ok := e.indexes[name]; ok {
		return nil, fmt.Errorf("%w: 索引已打开: %s", ErrAlreadyExists, name)
	}
	dir := e.indexPath(name)
	if _, err := os.Stat(filepath.Join(dir, manifestFile)); err == nil {
		return nil, fmt.Errorf("%w: 索引已存在: %s", ErrAlreadyExists, name)
	}
	if err := os.MkdirAll(filepath.Join(dir, "wal"), 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "segments"), 0o755); err != nil {
		return nil, err
	}
	m := &Manifest{
		Format:        1,
		Name:          name,
		Dynamic:       schema.Dynamic,
		DefaultFields: append([]string(nil), schema.DefaultFields...),
		Fields:        normalizeFields(fields),
		Settings:      normalizeSettings(schema.Settings),
		NextSegmentID: 1,
		NextVersion:   1,
		Segments:      []manifestSegment{},
	}
	if err := writeManifest(dir, m); err != nil {
		return nil, err
	}
	ix, err := openIndex(e.cfg, e.log, dir)
	if err != nil {
		return nil, err
	}
	e.indexes[name] = ix
	return ix, nil
}

func assignFieldIDs(fields []segment.FieldSpec) ([]segment.FieldSpec, error) {
	out := make([]segment.FieldSpec, len(fields))
	copy(out, fields)
	seenID := make(map[uint16]struct{}, len(out))
	seenName := make(map[string]struct{}, len(out))
	for i := range out {
		if out[i].Name == "" {
			return nil, fmt.Errorf("%w: 字段名不能为空", ErrInvalidArgument)
		}
		if _, dup := seenName[out[i].Name]; dup {
			return nil, fmt.Errorf("%w: 字段名重复: %s", ErrInvalidArgument, out[i].Name)
		}
		seenName[out[i].Name] = struct{}{}
	}
	next := uint16(1)
	for i := range out {
		if out[i].ID == 0 {
			for {
				if _, used := seenID[next]; !used {
					break
				}
				next++
			}
			out[i].ID = next
			next++
		}
		if _, dup := seenID[out[i].ID]; dup {
			return nil, fmt.Errorf("%w: 字段 ID 重复: %d", ErrInvalidArgument, out[i].ID)
		}
		seenID[out[i].ID] = struct{}{}
	}
	return out, nil
}

// UpsertDocument 分析原始字段并写入。
func (ix *Index) UpsertDocument(doc Document) (string, error) {
	if doc.Key == "" {
		return "", fmt.Errorf("%w: key 不能为空", ErrInvalidArgument)
	}
	if len(doc.Key) > 512 {
		return "", fmt.Errorf("%w: key 过长（上限 512 字节）", ErrInvalidArgument)
	}
	if doc.Timestamp == 0 {
		doc.Timestamp = time.Now().Unix()
	}
	if len(doc.Fields) == 0 {
		return "", fmt.Errorf("%w: fields 不能为空", ErrInvalidArgument)
	}
	if len(doc.Fields) > 64 {
		return "", fmt.Errorf("%w: 字段数超过 64", ErrInvalidArgument)
	}

	ix.mu.Lock()
	if ix.closed {
		ix.mu.Unlock()
		return "", ErrIndexClosed
	}
	created := true
	if e, ok := ix.km.Get(doc.Key); ok && !e.Deleted {
		created = false
	}
	if err := ix.ensureFieldsLocked(doc.Fields); err != nil {
		ix.mu.Unlock()
		return "", err
	}
	// 自动标签：确保派生字段存在（仅 dynamic 索引可注册；未声明且 dynamic=false 时跳过）。
	if err := ix.ensureAutoTagFieldLocked(); err != nil {
		ix.mu.Unlock()
		return "", err
	}
	// 只读快照：字段表与已有分析器，随后在锁外完成分词。
	fieldByName := make(map[string]segment.FieldSpec, len(ix.fieldByName))
	for name, spec := range ix.fieldByName {
		fieldByName[name] = spec
	}
	ix.mu.Unlock()

	input, err := ix.buildDocInput(&doc, fieldByName)
	if err != nil {
		return "", err
	}
	// 抽取标签并作为派生字段写入（默认开启；见 config.AutoTags）。
	ix.appendAutoTags(input, fieldByName)
	if err := ix.Upsert(*input); err != nil {
		return "", err
	}
	if created {
		return "created", nil
	}
	return "updated", nil
}

func (ix *Index) ensureFieldsLocked(values map[string][]string) error {
	names := make([]string, 0, len(values))
	for name := range values {
		names = append(names, name)
	}
	sort.Strings(names)

	added := false
	for _, name := range names {
		if _, ok := ix.fieldByName[name]; ok {
			continue
		}
		if !ix.manifest.Dynamic {
			return fmt.Errorf("%w: 未知字段 %q（未开启动态字段）", ErrInvalidArgument, name)
		}
		if len(ix.fields) >= 256 {
			return fmt.Errorf("%w: 字段数超过上限 256", ErrInvalidArgument)
		}
		indexed := 0
		for _, f := range ix.fields {
			if f.Index {
				indexed++
			}
		}
		if indexed >= 64 {
			return fmt.Errorf("%w: 索引字段数超过上限 64", ErrInvalidArgument)
		}
		id := nextFieldID(ix.fields)
		if id == 0 {
			return fmt.Errorf("%w: 字段 ID 已耗尽", ErrInvalidArgument)
		}
		spec := normalizeFields([]segment.FieldSpec{{
			ID: id, Name: name, Index: true, Store: true, Positions: true,
			Analyzer: "zh", MultiValue: true, PositionGap: 100,
		}})[0]
		ix.fields = append(ix.fields, spec)
		ix.fieldByID[spec.ID] = spec
		ix.fieldByName[name] = spec
		ix.defaultFields = append(ix.defaultFields, spec.ID)
		added = true
	}
	if added {
		ix.manifest.Fields = append([]segment.FieldSpec(nil), ix.fields...)
		ix.refreshFieldRegistryLocked()
		if err := writeManifest(ix.dir, ix.manifest); err != nil {
			return err
		}
	}
	return nil
}

func nextFieldID(fields []segment.FieldSpec) uint16 {
	var max uint16
	for _, f := range fields {
		if f.ID > max {
			max = f.ID
		}
	}
	if max >= 65534 {
		return 0
	}
	return max + 1
}

// buildDocInput 在锁外把原始字段转换成写入结构（分词开销不占用写锁）。
func (ix *Index) buildDocInput(doc *Document, fieldByName map[string]segment.FieldSpec) (*segment.DocInput, error) {
	input := &segment.DocInput{
		Key: doc.Key, URL: doc.URL, OrderInt: doc.OrderInt, Timestamp: doc.Timestamp,
	}
	names := make([]string, 0, len(doc.Fields))
	for name := range doc.Fields {
		names = append(names, name)
	}
	sort.Strings(names)

	// 分析器按字段缓存于 fieldSnap，写入路径无锁复用。
	var totalBytes int
	for _, name := range names {
		spec, ok := fieldByName[name]
		if !ok {
			return nil, fmt.Errorf("%w: 未知字段 %q", ErrInvalidArgument, name)
		}
		vals, err := segment.NormalizeFieldValue(doc.Fields[name])
		if err != nil {
			return nil, fmt.Errorf("%w: 字段 %s: %v", ErrInvalidArgument, name, err)
		}
		if len(vals) == 0 {
			continue
		}
		if !spec.MultiValue && len(vals) > 1 {
			return nil, fmt.Errorf("%w: 字段 %s 不允许多值", ErrInvalidArgument, name)
		}
		// HTML 字段在写入前清洗成纯文本（字段级 html 或全局 data.strip_html）。
		// 清洗发生在分析之前，因此倒排、stored、高亮都基于纯文本。
		if spec.HTML || (ix.cfg.Data.StripHTML && spec.Index && !strings.EqualFold(spec.Analyzer, "keyword")) {
			for i := range vals {
				vals[i] = htmlstrip.Strip(vals[i])
			}
		}
		for _, v := range vals {
			totalBytes += len(v)
		}
		field := segment.FieldInput{FieldID: spec.ID, Values: vals}
		if spec.Index {
			a, err := ix.analyzerFor(spec.ID)
			if err != nil {
				return nil, err
			}
			gap := uint32(spec.PositionGap)
			if gap == 0 {
				gap = 100
			}
			var ordinalBase uint32
			for vi, value := range vals {
				tokens := a.Analyze(value)
				var maxOrd uint32
				for _, tok := range tokens {
					field.Terms = append(field.Terms, segment.TermInput{
						Text: tok.Text, ValueIdx: uint32(vi),
						Ordinal: ordinalBase + tok.Ordinal, StartRune: tok.StartRune,
					})
					if tok.Ordinal > maxOrd {
						maxOrd = tok.Ordinal
					}
				}
				ordinalBase += maxOrd + 1 + gap
			}
		}
		input.Fields = append(input.Fields, field)
	}
	if totalBytes > 4<<20 {
		return nil, fmt.Errorf("%w: 文档总大小超过 4MB", ErrInvalidArgument)
	}
	return input, nil
}

func normalizeSettings(in *ManifestSettings) ManifestSettings {
	s := defaultSettings()
	if in == nil {
		return s
	}
	if in.K1 > 0 {
		s.K1 = in.K1
	}
	if in.B > 0 {
		s.B = in.B
	}
	s.OrderWeight = in.OrderWeight
	s.TimeWeight = in.TimeWeight
	if in.TimeHalfLife > 0 {
		s.TimeHalfLife = in.TimeHalfLife
	}
	if in.OrderMax > 0 {
		s.OrderMax = in.OrderMax
	}
	return s
}

// FieldName 返回字段名。
func (ix *Index) FieldName(id uint16) (string, bool) {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	spec, ok := ix.fieldByID[id]
	return spec.Name, ok
}

// Dynamic 返回是否允许动态字段。
func (ix *Index) Dynamic() bool {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	return ix.manifest.Dynamic
}

// Schema 返回 schema 快照。
func (ix *Index) Schema() SchemaInfo {
	ix.mu.Lock()
	defer ix.mu.Unlock()
	names := make([]string, 0, len(ix.defaultFields))
	for _, id := range ix.defaultFields {
		if spec, ok := ix.fieldByID[id]; ok {
			names = append(names, spec.Name)
		}
	}
	return SchemaInfo{
		Dynamic:       ix.manifest.Dynamic,
		DefaultFields: names,
		Fields:        append([]segment.FieldSpec(nil), ix.fields...),
		Settings:      ix.manifest.Settings,
	}
}

// BadRequest 构造一个带 ErrInvalidArgument 的参数错误。
func BadRequest(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalidArgument, fmt.Sprintf(format, args...))
}

// ReloadSuggest 强制重建联想索引（绕过 refresh_interval 节流）。
func (ix *Index) ReloadSuggest() error {
	ix.sgMu.Lock()
	ix.sgBuilt = false
	ix.sgDirty.Store(true)
	// 清空上次构建时间，否则 ensureSuggest 的节流检查会直接返回而不重建。
	ix.sgBuildAt = time.Time{}
	ix.sgMu.Unlock()
	return ix.ensureSuggest()
}
