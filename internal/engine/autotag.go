package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/mangenotwork/search/internal/autotag"
	"github.com/mangenotwork/search/internal/segment"
)

// dfSnapshot 是"全库词频"的快照，用于自动标签的 idf 计算。
//
// 为什么需要缓存：每写一篇文档都要统计全库 df，1M 语料下成本太高；
// 而标签本身只需要"近似当前语料"的统计，因此按 TTL 复用快照即可。
type dfSnapshot struct {
	builtAt  time.Time
	segCount int
	total    uint32
	df       map[string]uint32
}

// termStats 是一篇文档的词频统计（跨参与字段合计）与标题命中标记。
type termStats struct {
	tf       map[string]uint32
	titleHit map[string]bool
}

// autoTagEnabled 判断索引是否启用自动标签。
func (ix *Index) autoTagEnabled() bool { return ix.cfg.AutoTags.Enabled }

// autoTagFieldName 返回派生字段名。
func (ix *Index) autoTagFieldName() string {
	name := strings.TrimSpace(ix.cfg.AutoTags.Field)
	if name == "" {
		name = "auto_tags"
	}
	return name
}

// ensureAutoTagFieldLocked 确保派生字段已注册（调用方持有写锁）。
//
// 规则：
//   - 关闭自动标签 → 什么都不做；
//   - 字段已存在 → 复用（要求 keyword + multi_value，否则返回错误提示改配置）；
//   - dynamic=true → 自动注册（indexed 由 auto_tags.index 决定）；
//   - dynamic=false 且未声明 → 跳过（返回 nil，不污染 schema）。
func (ix *Index) ensureAutoTagFieldLocked() error {
	if !ix.autoTagEnabled() {
		return nil
	}
	name := ix.autoTagFieldName()
	if spec, ok := ix.fieldByName[name]; ok {
		if !spec.Index && ix.cfg.AutoTags.Index {
			return fmt.Errorf("%w: 字段 %s 已存在但未索引，无法用于标签筛选", ErrInvalidArgument, name)
		}
		return nil
	}
	if !ix.manifest.Dynamic {
		// 非动态 schema 不擅自加字段：跳过自动打标（由调用方静默处理）。
		return nil
	}
	if len(ix.fields) >= 64 {
		return fmt.Errorf("%w: 字段数已达上限 64，无法注册自动标签字段 %s", ErrInvalidArgument, name)
	}
	nextID := uint16(1)
	for _, f := range ix.fields {
		if f.ID >= nextID {
			nextID = f.ID + 1
		}
	}
	spec := segment.FieldSpec{
		ID:          nextID,
		Name:        name,
		Index:       ix.cfg.AutoTags.Index,
		Store:       true,
		Positions:   false,
		MultiValue:  true,
		Weight:      1.0,
		Analyzer:    "keyword",
		PositionGap: 100,
	}
	ix.fields = append(ix.fields, spec)
	ix.fieldByID[spec.ID] = spec
	ix.fieldByName[spec.Name] = spec
	ix.refreshFieldRegistryLocked()
	ix.manifest.Fields = append([]segment.FieldSpec(nil), ix.fields...)
	return writeManifest(ix.dir, ix.manifest)
}

// autoTagSpec 返回派生字段（未启用/未注册时返回 false）。
func (ix *Index) autoTagSpec(fieldByName map[string]segment.FieldSpec) (segment.FieldSpec, bool) {
	if !ix.autoTagEnabled() {
		return segment.FieldSpec{}, false
	}
	spec, ok := fieldByName[ix.autoTagFieldName()]
	return spec, ok
}

// appendAutoTags 从已分析好的 DocInput 里抽取标签并追加派生字段。
//
// 直接用 input.Fields 里的 token（不再重复分词），跳过 keyword 类字段
// （分类/标签/状态这类枚举不应成为"自动标签"的来源）。
func (ix *Index) appendAutoTags(input *segment.DocInput, fieldByName map[string]segment.FieldSpec) {
	spec, ok := ix.autoTagSpec(fieldByName)
	if !ok || input == nil {
		return
	}
	stats := collectTermStats(input, fieldByName, ix.autoTagsTitleFields())
	if len(stats.tf) == 0 {
		return
	}
	df, total := ix.dfSnapshot()
	tags := autotag.Extract(candidatesOf(stats, df), total, ix.autoTagParams())
	if len(tags) == 0 {
		return
	}
	// 移除可能已存在的同名字段（用户手填的旧标签或重建读回的旧值），以新结果为准。
	removeFieldInput(input, spec.ID)
	vals := make([]string, 0, len(tags))
	for _, t := range tags {
		vals = append(vals, t.Term)
	}
	// 派生字段也要走一遍分析（keyword → 整串一个 token），
	// 只填 Values 不填 Terms 会导致该字段在倒排里为空。
	field := segment.FieldInput{FieldID: spec.ID, Values: vals}
	if spec.Index {
		a, err := ix.analyzerFor(spec.ID)
		if err != nil {
			return
		}
		gap := uint32(spec.PositionGap)
		if gap == 0 {
			gap = 100
		}
		var ordinalBase uint32
		for vi, v := range vals {
			var maxOrd uint32
			for _, tok := range a.Analyze(v) {
				if tok.Text == "" {
					continue
				}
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

// collectTermStats 统计文档内 tf 与标题命中。
func collectTermStats(input *segment.DocInput, fieldByName map[string]segment.FieldSpec, titleNames []string) termStats {
	st := termStats{tf: map[string]uint32{}, titleHit: map[string]bool{}}
	titleSet := make(map[uint16]bool, len(titleNames))
	for _, name := range titleNames {
		if spec, ok := fieldByName[name]; ok {
			titleSet[spec.ID] = true
		}
	}
	for _, fi := range input.Fields {
		spec, ok := fieldByIDLookup(fieldByName, fi.FieldID)
		if !ok {
			continue
		}
		// 跳过枚举类字段与派生字段本身
		if strings.EqualFold(spec.Analyzer, "keyword") {
			continue
		}
		accumulateTokens(&st, fi.Terms, titleSet[fi.FieldID])
	}
	return st
}

// accumulateTokens 把一批 token 计入统计，并把"相邻的两个汉字单字"合成二元词。
//
// 为什么需要合并：中文词典未收录的词（如"泛型""倒排"）会被切成单字，
// 而单字标签是噪音（会被 MinRunes 过滤掉）。合并相邻单字能把这些词救回来，
// 代价是可能出现少量无意义的二元组（由 tf/停用词过滤兜底）。
func accumulateTokens(st *termStats, terms []segment.TermInput, title bool) {
	if len(terms) == 0 {
		return
	}
	// 同一个值内按 ordinal 排序后再判断相邻；跨值不合并（多值字段之间没有相邻语义）。
	byValue := make(map[uint32][]segment.TermInput, 2)
	for _, t := range terms {
		if t.Text == "" {
			continue
		}
		byValue[t.ValueIdx] = append(byValue[t.ValueIdx], t)
	}
	values := make([]uint32, 0, len(byValue))
	for v := range byValue {
		values = append(values, v)
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	for _, v := range values {
		toks := byValue[v]
		sort.Slice(toks, func(i, j int) bool { return toks[i].Ordinal < toks[j].Ordinal })
		for i := range toks {
			st.tf[toks[i].Text]++
			if title {
				st.titleHit[toks[i].Text] = true
			}
			if i+1 < len(toks) {
				a, b := toks[i], toks[i+1]
				if isSingleHan(a.Text) && isSingleHan(b.Text) && b.Ordinal == a.Ordinal+1 {
					bigram := a.Text + b.Text
					st.tf[bigram]++
					if title {
						st.titleHit[bigram] = true
					}
				}
			}
		}
	}
}

// isSingleHan 判断是否是单个汉字。
func isSingleHan(s string) bool {
	runes := []rune(s)
	return len(runes) == 1 && unicode.Is(unicode.Han, runes[0])
}

// fieldByIDLookup 在 name→spec 的表里按 ID 反查。
func fieldByIDLookup(fieldByName map[string]segment.FieldSpec, id uint16) (segment.FieldSpec, bool) {
	for _, spec := range fieldByName {
		if spec.ID == id {
			return spec, true
		}
	}
	return segment.FieldSpec{}, false
}

// candidatesOf 把统计与全库 df 合成候选列表。
func candidatesOf(st termStats, df map[string]uint32) []autotag.Candidate {
	out := make([]autotag.Candidate, 0, len(st.tf))
	for term, tf := range st.tf {
		out = append(out, autotag.Candidate{
			Term:     term,
			TF:       tf,
			DF:       df[term],
			TitleHit: st.titleHit[term],
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Term < out[j].Term })
	return out
}

// autoTagParams 由配置构造提取参数。
func (ix *Index) autoTagParams() autotag.Params {
	cfg := ix.cfg.AutoTags
	return autotag.Params{
		Size:       cfg.Size,
		MinTF:      cfg.MinTF,
		MinDF:      cfg.MinDF,
		MinRunes:   cfg.MinRunes,
		MaxRunes:   cfg.MaxRunes,
		TitleBoost: cfg.TitleBoost,
		Stopwords:  autotag.MergeStopwords(cfg.Stopwords),
	}
}

func (ix *Index) autoTagsTitleFields() []string {
	names := ix.cfg.AutoTags.TitleFields
	if len(names) == 0 {
		return []string{"title"}
	}
	return names
}

// dfSnapshot 返回（可能缓存的）全库 df 快照。
func (ix *Index) dfSnapshot() (map[string]uint32, uint32) {
	ttl := time.Duration(ix.cfg.AutoTags.DFCacheSeconds) * time.Second
	ix.dfMu.Lock()
	defer ix.dfMu.Unlock()
	if ix.dfSnap != nil {
		sameSegs := ix.dfSnap.segCount == len(ix.segments)
		fresh := ttl > 0 && time.Since(ix.dfSnap.builtAt) < ttl
		if sameSegs && fresh {
			return ix.dfSnap.df, ix.dfSnap.total
		}
	}
	df, total := ix.buildDFLocked()
	ix.dfSnap = &dfSnapshot{builtAt: time.Now(), segCount: len(ix.segments), total: total, df: df}
	return df, total
}

// buildDFLocked 统计全库（段 + 内存表）的词文档频率。
func (ix *Index) buildDFLocked() (map[string]uint32, uint32) {
	df := make(map[string]uint32, 1024)
	var total uint32
	for _, r := range ix.segments {
		total += r.Meta().MaxDoc
		err := r.Terms().Iterate(func(info *segment.TermInfo) error {
			for _, f := range info.Fields {
				if f.FieldID == ix.autoTagSpecID() {
					continue // 派生字段不参与统计
				}
				df[info.Term] += f.DF
				break // DF 是文档级并集，取第一个字段即可
			}
			return nil
		})
		if err != nil {
			ix.log.Warn("构建词频快照失败", "index", ix.name, "err", err)
		}
	}
	if ix.mem != nil {
		total += uint32(ix.mem.Count())
		for _, t := range ix.mem.Terms() {
			df[t.Text] += t.DF
		}
	}
	return df, total
}

// autoTagSpecID 返回派生字段 ID（未注册返回 0）。
func (ix *Index) autoTagSpecID() uint16 {
	if spec, ok := ix.fieldByName[ix.autoTagFieldName()]; ok {
		return spec.ID
	}
	return 0
}

// ExtractTags 按当前语料统计为已存文档抽取标签（实时，不落盘）。
//
// 与写入时落盘的 auto_tags 快照不同：这里每次调用都用当前 df，
// 所以同一篇文章在语料变化后会得到不同结果（这正是"标签动态变化"）。
// ExtractTags 按当前语料统计为已存文档抽取标签（实时，不落盘）。
//
// 与写入时落盘的 auto_tags 快照不同：这里每次调用都用当前 df，
// 所以同一篇文章在语料变化后会得到不同结果（这正是"标签动态变化"）。
func (ix *Index) ExtractTags(key string, size int) ([]autotag.Tag, error) {
	doc, err := ix.GetDoc(key)
	if err != nil {
		return nil, err
	}
	return ix.ExtractTagsFromFields(doc.Fields, size)
}

// ExtractTagsFromText 从任意文本抽取标签（不依赖已存文档）。
func (ix *Index) ExtractTagsFromText(title, content string, size int) ([]autotag.Tag, error) {
	fields := map[string][]string{}
	if title != "" {
		fields["title"] = []string{title}
	}
	if content != "" {
		fields["content"] = []string{content}
	}
	return ix.ExtractTagsFromFields(fields, size)
}

// ExtractTagsFromFields 对给定字段文本做分析并抽取标签（字段需在 schema 中且可检索）。
func (ix *Index) ExtractTagsFromFields(fields map[string][]string, size int) ([]autotag.Tag, error) {
	return ix.extractTagsFromFieldsWith(fields, ix.fieldSnapshotForTags(), size)
}

// fieldSnapshotForTags 复制当前字段表（读锁），供抽取时按 schema 过滤。
func (ix *Index) fieldSnapshotForTags() map[string]segment.FieldSpec {
	ix.mu.RLock()
	specs := make(map[string]segment.FieldSpec, len(ix.fieldByName))
	for name, spec := range ix.fieldByName {
		specs[name] = spec
	}
	ix.mu.RUnlock()
	return specs
}

// TagRecomputeStats 是重算标签的结果。
type TagRecomputeStats struct {
	Docs    int     `json:"docs"`
	Rebuilt bool    `json:"rebuilt"`
	TookMS  float64 `json:"took_ms"`
}

// RecomputeTags 按当前语料重算全量标签并落盘。
//
// 实现上等价于在线重建：读 stored 原文 → 重新分析 → 按最新 df 抽取 → 写新段。
// 落盘标签（auto_tags 字段）因此会随语料变化而更新；实时接口不需要这一步。
func (ix *Index) RecomputeTags() (*TagRecomputeStats, error) {
	start := time.Now()
	docs := int(ix.Stats().Docs)
	if err := ix.Rebuild(); err != nil {
		return nil, err
	}
	// 段集变化后 df 快照必须失效，否则下一次抽取仍用旧统计。
	ix.invalidateDF()
	return &TagRecomputeStats{
		Docs:    docs,
		Rebuilt: true,
		TookMS:  float64(time.Since(start).Microseconds()) / 1000.0,
	}, nil
}

// invalidateDF 清空词频快照。
func (ix *Index) invalidateDF() {
	ix.dfMu.Lock()
	ix.dfSnap = nil
	ix.dfMu.Unlock()
}

// ExtractTagsFromFieldsWith 保留给测试/内部使用（指定字段表）。
func (ix *Index) extractTagsFromFieldsWith(fields map[string][]string, specs map[string]segment.FieldSpec, size int) ([]autotag.Tag, error) {
	st := termStats{tf: map[string]uint32{}, titleHit: map[string]bool{}}
	titleSet := make(map[string]bool, len(ix.autoTagsTitleFields()))
	for _, name := range ix.autoTagsTitleFields() {
		titleSet[name] = true
	}
	for name, vals := range fields {
		spec, ok := specs[name]
		if !ok || !spec.Index || strings.EqualFold(spec.Analyzer, "keyword") {
			continue
		}
		a, err := ix.analyzerFor(spec.ID)
		if err != nil {
			return nil, err
		}
		for _, v := range vals {
			for _, tok := range a.Analyze(v) {
				if tok.Text == "" {
					continue
				}
				st.tf[tok.Text]++
				if titleSet[name] {
					st.titleHit[tok.Text] = true
				}
			}
		}
	}
	df, total := ix.dfSnapshot()
	params := ix.autoTagParams()
	if size > 0 {
		params.Size = size
	}
	tags := autotag.Extract(candidatesOf(st, df), total, params)
	return tags, nil
}

// removeFieldInput 从 DocInput 中移除指定字段（保持其它字段顺序）。
func removeFieldInput(input *segment.DocInput, fieldID uint16) {
	if input == nil {
		return
	}
	out := input.Fields[:0]
	for _, fi := range input.Fields {
		if fi.FieldID != fieldID {
			out = append(out, fi)
		}
	}
	input.Fields = out
}
