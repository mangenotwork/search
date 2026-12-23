package engine

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/mangenotwork/search/internal/segment"
)

// 聚合（facet / 标签 TopN / 分组统计）的固定统计口径见 internal/facet。
//
// 实现要点：
//   - 字段必须是 keyword 分析器（值即整串，才适合做枚举/标签）；
//   - 无分组且所有字段都进了倒排（id ≤ 64）时走倒排快路径：按 term 的倒排列表
//     逐条检查 live 位，count = 存活文档数（精确，不受已删文档残留影响）；
//   - 其余情况（字段未进倒排、或需要按 group_by 做共现统计）退化为全库原文扫描；
//   - 结果按「写入代数（aggGen）+ TTL」缓存：任何写入/重建都会使代数递增，旧结果立即失效；
//   - 扫描上限 facets.max_scan_docs > 0 时最多统计该数量的存活文档，响应标记 partial=true。

const (
	// maxAggregateFields 是一次聚合请求允许的字段数上限。
	maxAggregateFields = 8
	// aggCacheMaxEntries 是聚合结果缓存的最大条目数（按字段组合 + 分组字段）。
	aggCacheMaxEntries = 16
)

// AggregateRequest 是一次 facet / 标签聚合请求。
type AggregateRequest struct {
	// Fields 是参与统计的字段名（keyword + 已存储或已进倒排）。
	Fields []string
	// GroupBy 为空表示全库聚合；非空表示先按该字段分组，再在组内统计 Fields。
	GroupBy string
}

// AggregateResult 是聚合的原始计数结果（排序与截断由 internal/facet 完成）。
//
// Values：field -> 值 -> 包含该值的存活文档数。
// GroupDocs：分组值 -> 该组存活文档数。
// GroupValues：分组值 -> field -> 值 -> 该组内包含该值的文档数。
type AggregateResult struct {
	Docs        uint32
	Values      map[string]map[string]uint32
	GroupDocs   map[string]uint32
	GroupValues map[string]map[string]map[string]uint32
	Source      string // index（倒排快路径）/ scan（全库原文扫描）
	Partial     bool   // 是否因 max_scan_docs 截断（截断时计数不完整）
	CacheHit    bool
	TookMS      float64
}

// aggSnapshot 是聚合开始时的只读视图（语义同 searchSnapshot：短锁拷贝，锁外扫描）。
type aggSnapshot struct {
	segments []*segment.SegmentReader
	mem      *memtable
	memCount int
	liveDocs uint32
	gen      uint64
}

// aggCacheEntry 是缓存中的一次完整计数结果。
type aggCacheEntry struct {
	gen     uint64
	builtAt time.Time
	res     *AggregateResult
}

// TagFieldName 返回配置的自动标签派生字段名（默认 auto_tags）。
func (ix *Index) TagFieldName() string {
	return ix.autoTagFieldName()
}

// Aggregate 执行 facet / 标签聚合。
func (ix *Index) Aggregate(req AggregateRequest) (*AggregateResult, error) {
	start := time.Now()
	names := normalizeAggregateFields(req.Fields)
	if len(names) == 0 {
		return nil, BadRequest("聚合字段不能为空")
	}
	if len(names) > maxAggregateFields {
		return nil, BadRequest("聚合字段最多 %d 个，当前 %d", maxAggregateFields, len(names))
	}
	groupBy := strings.TrimSpace(req.GroupBy)

	all := ix.fieldSnapshotForTags()
	specs := make([]segment.FieldSpec, 0, len(names))
	for _, name := range names {
		spec, ok := all[name]
		if !ok {
			return nil, BadRequest("聚合字段不存在: %s", name)
		}
		if !strings.EqualFold(spec.Analyzer, "keyword") {
			return nil, BadRequest("聚合字段 %s 必须是 keyword 分析器（当前 %s）", name, spec.Analyzer)
		}
		specs = append(specs, spec)
	}
	var groupSpec segment.FieldSpec
	hasGroup := groupBy != ""
	if hasGroup {
		spec, ok := all[groupBy]
		if !ok {
			return nil, BadRequest("分组字段不存在: %s", groupBy)
		}
		if !strings.EqualFold(spec.Analyzer, "keyword") {
			return nil, BadRequest("分组字段 %s 必须是 keyword 分析器（当前 %s）", groupBy, spec.Analyzer)
		}
		if !spec.Store {
			return nil, BadRequest("分组字段 %s 必须 stored=true（分组统计要读原文）", groupBy)
		}
		groupSpec = spec
	}

	// 倒排快路径只适用于「无分组 + 全部字段已进倒排 + 字段 ID 在 suggest 掩码范围内」。
	fast := !hasGroup && fastEligible(specs)
	if !fast {
		for _, spec := range specs {
			if !spec.Store {
				return nil, BadRequest("字段 %s 必须 stored=true 才能聚合（当前无法走倒排快路径）", spec.Name)
			}
		}
	}

	key := aggCacheKey(names, groupBy)
	// 先在短锁下取快照：代数与段集合必须来自同一时刻，缓存才不会串代。
	snap, err := ix.aggregateSnapshot()
	if err != nil {
		return nil, err
	}
	if res := ix.aggCacheGet(key, snap.gen); res != nil {
		res.TookMS = msSince(start)
		return res, nil
	}

	var res *AggregateResult
	if fast {
		res, err = ix.aggregateByPostings(snap, specs)
	} else {
		var gspec *segment.FieldSpec
		if hasGroup {
			gspec = &groupSpec
		}
		res, err = ix.aggregateByScan(snap, specs, gspec)
	}
	if err != nil {
		return nil, err
	}
	res.TookMS = msSince(start)
	ix.aggCachePut(key, snap.gen, res)
	return res, nil
}

func msSince(start time.Time) float64 {
	return float64(time.Since(start).Microseconds()) / 1000.0
}

// normalizeAggregateFields 去空白、去重，并排序（缓存键与遍历顺序稳定）。
func normalizeAggregateFields(names []string) []string {
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// fastEligible 判断是否所有字段都能走倒排聚合。
func fastEligible(specs []segment.FieldSpec) bool {
	for _, spec := range specs {
		if !spec.Index || spec.ID < 1 || spec.ID > 64 {
			return false
		}
	}
	return len(specs) > 0
}

func aggCacheKey(fields []string, groupBy string) string {
	return strings.Join(fields, "\x1f") + "\x1e" + groupBy
}

func (ix *Index) aggregateSnapshot() (*aggSnapshot, error) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if ix.closed {
		return nil, ErrIndexClosed
	}
	snap := &aggSnapshot{
		segments: append([]*segment.SegmentReader(nil), ix.segments...),
		mem:      ix.mem,
		gen:      ix.aggGen.Load(),
	}
	if ix.mem != nil {
		snap.memCount = ix.mem.Count()
	}
	for _, r := range snap.segments {
		snap.liveDocs += r.LiveCount()
	}
	if ix.mem != nil {
		snap.liveDocs += uint32(ix.mem.LiveCount())
	}
	return snap, nil
}

func (ix *Index) aggCacheGet(key string, gen uint64) *AggregateResult {
	if ix.cfg.Facets.CacheSeconds <= 0 {
		return nil
	}
	ttl := time.Duration(ix.cfg.Facets.CacheSeconds) * time.Second
	ix.aggMu.Lock()
	defer ix.aggMu.Unlock()
	e, ok := ix.aggEntries[key]
	if !ok || e.gen != gen || time.Since(e.builtAt) >= ttl {
		return nil
	}
	out := *e.res
	out.CacheHit = true
	return &out
}

func (ix *Index) aggCachePut(key string, gen uint64, res *AggregateResult) {
	if ix.cfg.Facets.CacheSeconds <= 0 || res.Partial {
		// 截断结果不缓存：否则窗口变化后读数会长期停留在不完整的快照上。
		return
	}
	entry := &aggCacheEntry{gen: gen, builtAt: time.Now(), res: cloneAggregateResult(res)}
	ix.aggMu.Lock()
	defer ix.aggMu.Unlock()
	if _, exists := ix.aggEntries[key]; !exists {
		if len(ix.aggOrder) >= aggCacheMaxEntries {
			oldest := ix.aggOrder[0]
			ix.aggOrder = ix.aggOrder[1:]
			delete(ix.aggEntries, oldest)
		}
		ix.aggOrder = append(ix.aggOrder, key)
	}
	ix.aggEntries[key] = entry
}

// cloneAggregateResult 做一层浅拷贝，缓存与调用方互不影响标量字段（计数 map 只读共享）。
func cloneAggregateResult(res *AggregateResult) *AggregateResult {
	out := *res
	out.CacheHit = false
	return &out
}

// aggregateByPostings 用倒排列表统计：count = 倒排里 live 位为 1 的文档数。
func (ix *Index) aggregateByPostings(snap *aggSnapshot, specs []segment.FieldSpec) (*AggregateResult, error) {
	counts := make(map[string]map[string]uint32, len(specs))
	idToName := make(map[uint16]string, len(specs))
	for _, spec := range specs {
		idToName[spec.ID] = spec.Name
		counts[spec.Name] = make(map[string]uint32)
	}
	for _, r := range snap.segments {
		err := r.Terms().Iterate(func(info *segment.TermInfo) error {
			for fi := range info.Fields {
				f := info.Fields[fi]
				name, ok := idToName[f.FieldID]
				if !ok {
					continue
				}
				list, err := r.Postings().List(segment.ListInfo{
					PostOff: f.PostOff, PostLen: f.PostLen,
					SkipOff: f.SkipOff, SkipLen: f.SkipLen, MaxTF: f.MaxTF,
				})
				if err != nil {
					return err
				}
				var live uint32
				if err := list.ForEach(func(p segment.Posting) bool {
					if r.Live(p.LocalDocID) {
						live++
					}
					return true
				}); err != nil {
					return err
				}
				if live > 0 {
					counts[name][info.Term] += live
				}
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("聚合倒排扫描失败: %w", err)
		}
	}
	if snap.mem != nil {
		for _, term := range snap.mem.Terms() {
			for _, spec := range specs {
				if term.FieldMask&(1<<uint(spec.ID-1)) == 0 {
					continue
				}
				entries, ok := snap.mem.PostingList(term.Text, spec.ID)
				if !ok {
					continue
				}
				var live uint32
				for _, e := range entries {
					if snap.mem.Live(e.LocalDocID) {
						live++
					}
				}
				if live > 0 {
					counts[spec.Name][term.Text] += live
				}
			}
		}
	}
	return &AggregateResult{
		Docs:   snap.liveDocs,
		Values: counts,
		Source: "index",
	}, nil
}

// aggregateByScan 全库扫描 stored 原文统计（支持按 group_by 做共现分组）。
func (ix *Index) aggregateByScan(snap *aggSnapshot, specs []segment.FieldSpec, groupSpec *segment.FieldSpec) (*AggregateResult, error) {
	res := &AggregateResult{
		Values: make(map[string]map[string]uint32, len(specs)),
		Source: "scan",
	}
	for _, spec := range specs {
		res.Values[spec.Name] = make(map[string]uint32)
	}
	if groupSpec != nil {
		res.GroupDocs = make(map[string]uint32)
		res.GroupValues = make(map[string]map[string]map[string]uint32)
	}

	fieldValues := make(map[string][]string, len(specs)+1)
	addDoc := func(get func(string) []string) {
		if groupSpec != nil {
			eachUnique(get(groupSpec.Name), func(gv string) {
				res.GroupDocs[gv]++
				gf, ok := res.GroupValues[gv]
				if !ok {
					gf = make(map[string]map[string]uint32, len(specs))
					res.GroupValues[gv] = gf
				}
				for _, spec := range specs {
					vc, ok := gf[spec.Name]
					if !ok {
						vc = make(map[string]uint32)
						gf[spec.Name] = vc
					}
					eachUnique(get(spec.Name), func(v string) { vc[v]++ })
				}
			})
			return
		}
		for _, spec := range specs {
			eachUnique(get(spec.Name), func(v string) { res.Values[spec.Name][v]++ })
		}
	}

	maxScan := ix.cfg.Facets.MaxScanDocs
	stopped := false
scanSegments:
	for _, r := range snap.segments {
		for local := uint32(0); local < r.Meta().MaxDoc; local++ {
			if maxScan > 0 && int(res.Docs) >= maxScan {
				stopped = true
				break scanSegments
			}
			if !r.Live(local) {
				continue
			}
			stored, err := r.Doc(local)
			if err != nil {
				return nil, fmt.Errorf("聚合读取文档失败: %w", err)
			}
			res.Docs++
			for _, spec := range specs {
				fieldValues[spec.Name] = stored.Fields[spec.Name]
			}
			if groupSpec != nil {
				fieldValues[groupSpec.Name] = stored.Fields[groupSpec.Name]
			}
			addDoc(func(field string) []string { return fieldValues[field] })
			clear(fieldValues)
		}
	}
	if !stopped && snap.mem != nil {
		for local := 0; local < snap.memCount; local++ {
			if maxScan > 0 && int(res.Docs) >= maxScan {
				stopped = true
				break
			}
			id := uint32(local)
			if !snap.mem.Live(id) {
				continue
				// 跳过已删文档，保证 count 只统计存活文档。
			}
			doc, ok := snap.mem.Doc(id)
			if !ok {
				continue
			}
			res.Docs++
			for _, spec := range specs {
				fieldValues[spec.Name] = memFieldValues(&doc, spec.ID)
			}
			if groupSpec != nil {
				fieldValues[groupSpec.Name] = memFieldValues(&doc, groupSpec.ID)
			}
			addDoc(func(field string) []string { return fieldValues[field] })
			clear(fieldValues)
		}
	}
	if maxScan > 0 && stopped && res.Docs < snap.liveDocs {
		res.Partial = true
	}
	return res, nil
}

// memFieldValues 从内存表文档里取某个字段的值。
func memFieldValues(doc *segment.DocInput, fieldID uint16) []string {
	for i := range doc.Fields {
		if doc.Fields[i].FieldID == fieldID {
			return doc.Fields[i].Values
		}
	}
	return nil
}

// eachUnique 按值去重后回调（空值跳过）：同一篇文档里重复的值只计一次。
func eachUnique(vals []string, fn func(string)) {
	switch len(vals) {
	case 0:
		return
	case 1:
		if vals[0] != "" {
			fn(vals[0])
		}
		return
	}
	seen := make(map[string]struct{}, len(vals))
	for _, v := range vals {
		if v == "" {
			continue
		}
		if _, dup := seen[v]; dup {
			continue
		}
		seen[v] = struct{}{}
		fn(v)
	}
}
