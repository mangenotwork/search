package engine

import (
	"context"
	"fmt"
	"math"
	"math/bits"
	"sort"
	"sync"
	"time"

	"github.com/mangenotwork/search/internal/query"
	"github.com/mangenotwork/search/internal/segment"
)

// SearchRequest 是一次查询请求。
type SearchRequest struct {
	Query  string
	Fields []string // 为空则使用索引默认字段
	Sort   string   // score/rel/time/order/freq，默认 score
	Page   int
	Size   int

	// 权重覆盖：0 表示使用索引默认值。
	WRel   float64
	WOrder float64
	WTime  float64
	// 打分参数覆盖：<=0 表示使用索引默认值。
	K1 float64
	B  float64
}

// Hit 是一条搜索结果。
type Hit struct {
	Key       string  `json:"key"`
	URL       string  `json:"url"`
	Score     float64 `json:"score"`
	RelScore  float64 `json:"rel_score"`
	OrderInt  float64 `json:"order_int"`
	Timestamp int64   `json:"timestamp"`
	Version   uint64  `json:"-"`
}

// SearchResult 是查询结果。
type SearchResult struct {
	Total  int     `json:"total"`
	Page   int     `json:"page"`
	Size   int     `json:"size"`
	Hits   []Hit   `json:"hits"`
	TookMS float64 `json:"took_ms"`
	// Terms 是本次查询参与打分的词项（供上层回填 matches/highlight）。
	Terms []string `json:"-"`
}

type docRef struct {
	Seg   uint64
	Local uint32
}

type termField struct {
	Text    string
	FieldID uint16
}

// candidate 是候选文档。
type candidate struct {
	Ref     docRef
	Rel     float64
	Freq    uint32
	Order   float64
	TS      int64
	Version uint64
	Final   float64
}

type fieldSnapshot struct {
	name      string
	index     bool
	weight    float64
	positions bool
}

// searchSnapshot 是查询开始时的只读视图，避免全程持写锁。
// 字段信息直接引用无锁的原子注册表，不拷贝 map（每请求零分配）。
type searchSnapshot struct {
	segments  []*segment.SegmentReader
	mem       *memtable
	memMaxDoc uint32
	fieldIDs  []uint16
	reg       *fieldRegistryData
	settings  ManifestSettings
}

// Search 执行查询。
func (ix *Index) Search(ctx context.Context, req SearchRequest) (*SearchResult, error) {
	start := time.Now()
	if ctx == nil {
		ctx = context.Background()
	}
	q, err := query.Parse(req.Query)
	if err != nil {
		// 查询语法错误属于客户端问题：映射为 400，而不是 500。
		return nil, fmt.Errorf("%w: %s", ErrInvalidArgument, err.Error())
	}
	page, size, err := normalizePage(req.Page, req.Size)
	if err != nil {
		return nil, err
	}
	mode := normalizeSort(req.Sort)

	snap, err := ix.snapshotForSearch(req.Fields)
	if err != nil {
		return nil, err
	}
	defer releaseSnapshot(snap)
	// 单次查询在倒排扫描期间周期性检查取消；小语料下扫描很快，
	// 这里额外在入口与关键阶段各检查一次，保证已取消的请求立即失败。
	checkCtx := func() error {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
			return nil
		}
	}

	// 1) 分析查询，按逻辑子句分组；组内再按 token 分组（同一 token 跨字段）。
	groups := make([]*queryGroup, 0, len(q.Clauses))
	for _, c := range q.Clauses {
		ids := snap.fieldIDs
		var exactID uint16
		if c.Field != "" {
			spec, ok := snap.reg.byName[c.Field]
			if !ok || !spec.Index {
				return nil, fmt.Errorf("%w: 未知字段: %s", ErrInvalidArgument, c.Field)
			}
			exactID = spec.ID
			ids = []uint16{exactID}
		}
		g := &queryGroup{required: c.Required || c.Phrase, excluded: c.Excluded, phrase: c.Phrase}
		tokenOrder := make([]string, 0, 4)
		tokenFields := make(map[string][]termField)
		for _, id := range ids {
			a, err := ix.analyzerFor(id)
			if err != nil {
				return nil, err
			}
			for _, tok := range a.Analyze(c.Term) {
				if tok.Text == "" {
					continue
				}
				tf := termField{Text: tok.Text, FieldID: id}
				if _, ok := tokenFields[tok.Text]; !ok {
					tokenOrder = append(tokenOrder, tok.Text)
				}
				if !containsTF(tokenFields[tok.Text], tf) {
					tokenFields[tok.Text] = append(tokenFields[tok.Text], tf)
				}
			}
		}
		for _, text := range tokenOrder {
			g.tokenGroups = append(g.tokenGroups, tokenFields[text])
		}
		if len(g.tokenGroups) > 0 {
			groups = append(groups, g)
		}
	}
	if len(groups) == 0 {
		return nil, fmt.Errorf("查询没有可检索的词项")
	}

	queryTerms := collectPositiveTerms(groups)

	settings := snap.settings
	k1, b := settings.K1, settings.B
	if req.K1 > 0 {
		k1 = req.K1
	}
	if req.B > 0 {
		b = req.B
	}
	wRel := 1.0
	if req.WRel > 0 {
		wRel = req.WRel
	}
	wOrder := settings.OrderWeight
	if req.WOrder != 0 {
		wOrder = req.WOrder
	}
	wTime := settings.TimeWeight
	if req.WTime != 0 {
		wTime = req.WTime
	}

	// 2) 全局偏移 + 分数数组 + 词项位图。
	sources := segmentSources(snap.segments, snap.mem, snap.memMaxDoc)
	total := 0
	offsets := make([]int, len(sources))
	for i, s := range sources {
		offsets[i] = total
		total += int(s.maxDoc)
	}
	if total == 0 {
		return emptyResult(page, size, start), nil
	}

	N := float64(snap.liveDocs())
	if N <= 0 {
		return emptyResult(page, size, start), nil
	}

	allTerms := collectAllTerms(groups)
	scoring := make(map[termField]bool, len(allTerms))
	for _, g := range groups {
		if g.excluded {
			continue
		}
		for _, terms := range g.tokenGroups {
			for _, tf := range terms {
				scoring[tf] = true
			}
		}
	}

	buf := getSearchBuf(total)
	scores := buf.scores
	freqs := buf.freqs
	termBits := make(map[termField]*bitset, len(allTerms))
	var groupBitsets []*bitset
	// 查询结束（含错误路径）归还池化缓冲，避免每查询数 MB 的分配。
	defer func() {
		putSearchBuf(buf)
		for _, b := range termBits {
			releaseBitset(b)
		}
		for _, b := range groupBitsets {
			releaseBitset(b)
		}
	}()

	avgCache := make(map[uint16]float64, len(snap.reg.byID))
	avgLen := func(fieldID uint16) float64 {
		if v, ok := avgCache[fieldID]; ok {
			return v
		}
		v := snapshotAvgLen(snap, fieldID)
		avgCache[fieldID] = v
		return v
	}

	for _, tf := range allTerms {
		if err := checkCtx(); err != nil {
			return nil, err
		}
		df := snapshotDF(snap, tf)
		if df == 0 {
			continue
		}
		idf := math.Log(1 + (N-float64(df)+0.5)/(float64(df)+0.5))
		spec := snap.reg.byID[tf.FieldID]
		weight := spec.Weight
		if weight <= 0 {
			weight = 1
		}
		avg := avgLen(tf.FieldID)
		if avg <= 0 {
			avg = 1
		}
		bs := acquireBitset(total)
		scoreIt := scoring[tf]
		steps := 0
		var ctxErr error
		// 预先算好 BM25 分母中的常量，减少内层循环的浮点运算。
		constA := k1 * (1 - b)
		constB := k1 * b / avg

		for si, src := range sources {
			if src.seg != nil {
				list, ok, err := src.seg.List(tf.FieldID, tf.Text)
				if err != nil {
					return nil, err
				}
				if !ok {
					continue
				}
				base := offsets[si]
				seg := src.seg
				err = list.ForEach(func(p segment.Posting) bool {
					steps++
					if steps%8192 == 0 {
						if err := checkCtx(); err != nil {
							ctxErr = err
							return false
						}
					}
					if !seg.Live(p.LocalDocID) {
						return true
					}
					g := base + int(p.LocalDocID)
					bs.set(g)
					if scoreIt {
						norm, _ := seg.Norm(tf.FieldID, p.LocalDocID)
						scores[g] += idf * weight * bm25Fast(p.TF, float64(norm), constA, constB, k1)
						freqs[g] += p.TF
					}
					return true
				})
				if err != nil {
					return nil, err
				}
				if ctxErr != nil {
					return nil, ctxErr
				}
				continue
			}
			entries, ok := src.mem.PostingList(tf.Text, tf.FieldID)
			if !ok {
				continue
			}
			for _, e := range entries {
				steps++
				if steps%1024 == 0 {
					if err := checkCtx(); err != nil {
						return nil, err
					}
				}
				if !src.mem.Live(e.LocalDocID) {
					continue
				}
				g := offsets[si] + int(e.LocalDocID)
				bs.set(g)
				if scoreIt {
					norm, _ := src.mem.FieldLen(e.LocalDocID, tf.FieldID)
					scores[g] += idf * weight * bm25Fast(e.TF, float64(norm), constA, constB, k1)
					freqs[g] += e.TF
				}
			}
		}
		termBits[tf] = bs
	}

	// 3) 布尔匹配。
	var reqSets, optSets, excSets []*bitset
	for _, g := range groups {
		s := groupBitset(g, termBits, total, &groupBitsets)
		switch {
		case g.excluded:
			if s != nil {
				excSets = append(excSets, s)
			}
		case g.required:
			if s == nil {
				return emptyResult(page, size, start), nil
			}
			reqSets = append(reqSets, s)
		default:
			if s != nil {
				optSets = append(optSets, s)
			}
		}
	}

	var matching *bitset
	switch {
	case len(reqSets) > 0:
		matching = reqSets[0].clone()
		for _, s := range reqSets[1:] {
			matching.and(s)
			if matching.empty() {
				break
			}
		}
	case len(optSets) > 0:
		matching = acquireBitset(total)
		for _, s := range optSets {
			matching.or(s)
		}
	default:
		matching = acquireBitset(total)
	}
	for _, s := range excSets {
		matching.andNot(s)
	}

	// 4) 收集候选、业务分、top-K 堆、排序、分页。
	now := time.Now()
	limit := (page - 1) * size
	if limit < 0 {
		limit = 0
	}
	limit += size
	if limit > 10000 {
		limit = 10000
	}
	if limit < 1 {
		limit = 10
	}

	h := newCandidateHeap(limit, mode, wRel, settings, wOrder, wTime, now)
	sourceOf := func(g int) (int, uint32) {
		lo, hi := 0, len(offsets)-1
		for lo < hi {
			mid := (lo + hi + 1) / 2
			if offsets[mid] <= g {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		return lo, uint32(g - offsets[lo])
	}
	var iterErr error
	matching.forEach(func(g int) bool {
		si, local := sourceOf(g)
		src := sources[si]
		ref := docRef{Seg: src.id, Local: local}
		order, ts, version, err := sortMetaSnapshot(src, ref)
		if err != nil {
			iterErr = err
			return false
		}
		h.push(candidate{
			Ref: ref, Rel: scores[g], Freq: freqs[g],
			Order: order, TS: ts, Version: version,
		})
		return true
	})
	if iterErr != nil {
		return nil, iterErr
	}
	count := h.total
	cands := h.sorted()

	from := (page - 1) * size
	if from > len(cands) {
		from = len(cands)
	}
	to := from + size
	if to > len(cands) {
		to = len(cands)
	}
	hits := make([]Hit, 0, to-from)
	for i := from; i < to; i++ {
		c := cands[i]
		key, url, err := ix.hitInfo(c.Ref)
		if err != nil {
			return nil, err
		}
		hits = append(hits, Hit{
			Key: key, URL: url,
			Score: c.Final, RelScore: c.Rel,
			OrderInt: c.Order, Timestamp: c.TS, Version: c.Version,
		})
	}
	return &SearchResult{
		Total: count, Page: page, Size: size, Hits: hits,
		TookMS: float64(time.Since(start).Microseconds()) / 1000.0,
		Terms:  queryTerms,
	}, nil
}

// releaseSearchState 归还查询期缓冲（错误路径也要调用）。
func releaseSearchState(buf *searchBuf, sets []*bitset) {
	putSearchBuf(buf)
	for _, b := range sets {
		releaseBitset(b)
	}
}

// candidateHeap 是容量受限的 top-K 堆：堆顶是「最差」的候选。
type candidateHeap struct {
	items []candidate
	limit int
	mode  string
	wRel  float64
	set   ManifestSettings
	wOrd  float64
	wTim  float64
	now   time.Time
	total int
}

func newCandidateHeap(limit int, mode string, wRel float64, set ManifestSettings, wOrder, wTime float64, now time.Time) *candidateHeap {
	return &candidateHeap{
		items: make([]candidate, 0, limit),
		limit: limit,
		mode:  mode,
		wRel:  wRel,
		set:   set,
		wOrd:  wOrder,
		wTim:  wTime,
		now:   now,
	}
}

func (h *candidateHeap) push(c candidate) {
	c.Final = h.wRel*c.Rel + businessScore(c.Order, c.TS, h.set.OrderMax, h.wOrd, h.wTim, h.set.TimeHalfLife, h.now)
	h.total++
	if len(h.items) < h.limit {
		h.items = append(h.items, c)
		h.up(len(h.items) - 1)
		return
	}
	// 与堆顶（当前最差）比较。
	if betterCandidate(&c, &h.items[0], h.mode) {
		h.items[0] = c
		h.down(0)
	}
}

// sorted 返回按查询排序展开的候选（最多 limit 个）。
func (h *candidateHeap) sorted() []candidate {
	out := make([]candidate, len(h.items))
	copy(out, h.items)
	sort.Slice(out, func(i, j int) bool { return betterCandidate(&out[i], &out[j], h.mode) })
	return out
}

func (h *candidateHeap) up(i int) {
	for i > 0 {
		parent := (i - 1) / 2
		if !betterCandidate(&h.items[parent], &h.items[i], h.mode) {
			break
		}
		// 父节点比子节点「更差」时上浮：保证堆顶最差。
		h.items[parent], h.items[i] = h.items[i], h.items[parent]
		i = parent
	}
}

func (h *candidateHeap) down(i int) {
	n := len(h.items)
	for {
		l, r := 2*i+1, 2*i+2
		worst := i
		if l < n && betterCandidate(&h.items[worst], &h.items[l], h.mode) {
			worst = l
		}
		if r < n && betterCandidate(&h.items[worst], &h.items[r], h.mode) {
			worst = r
		}
		if worst == i {
			return
		}
		h.items[i], h.items[worst] = h.items[worst], h.items[i]
		i = worst
	}
}

// betterCandidate 返回 a 是否排在 b 之前。
func betterCandidate(a, b *candidate, mode string) bool {
	lessTie := func() bool {
		if a.Order != b.Order {
			return a.Order > b.Order
		}
		if a.TS != b.TS {
			return a.TS > b.TS
		}
		if a.Version != b.Version {
			return a.Version > b.Version
		}
		if a.Ref.Seg != b.Ref.Seg {
			return a.Ref.Seg < b.Ref.Seg
		}
		return a.Ref.Local < b.Ref.Local
	}
	switch mode {
	case "time":
		if a.TS != b.TS {
			return a.TS > b.TS
		}
		return lessTie()
	case "order":
		if a.Order != b.Order {
			return a.Order > b.Order
		}
		return lessTie()
	case "freq":
		if a.Freq != b.Freq {
			return a.Freq > b.Freq
		}
		if a.Rel != b.Rel {
			return a.Rel > b.Rel
		}
		return lessTie()
	case "rel":
		if a.Rel != b.Rel {
			return a.Rel > b.Rel
		}
		return lessTie()
	default:
		if a.Final != b.Final {
			return a.Final > b.Final
		}
		return lessTie()
	}
}

type queryGroup struct {
	required    bool
	excluded    bool
	phrase      bool
	tokenGroups [][]termField
}

type searchSource struct {
	id     uint64
	seg    *segment.SegmentReader
	mem    *memtable
	maxDoc uint32
}

func segmentSources(segments []*segment.SegmentReader, mem *memtable, memMaxDoc uint32) []searchSource {
	out := make([]searchSource, 0, len(segments)+1)
	for _, r := range segments {
		out = append(out, searchSource{id: r.Meta().ID, seg: r, maxDoc: r.Meta().MaxDoc})
	}
	out = append(out, searchSource{id: memSegmentID, mem: mem, maxDoc: memMaxDoc})
	return out
}

// searchSnapshotPool 复用查询快照对象，避免每请求分配 map 与切片。
var searchSnapshotPool = sync.Pool{
	New: func() any { return &searchSnapshot{} },
}

func (ix *Index) snapshotForSearch(fieldNames []string) (*searchSnapshot, error) {
	ix.mu.RLock()
	if ix.closed {
		ix.mu.RUnlock()
		return nil, ErrIndexClosed
	}
	snap := searchSnapshotPool.Get().(*searchSnapshot)
	snap.segments = append(snap.segments[:0], ix.segments...)
	snap.mem = ix.mem
	snap.memMaxDoc = uint32(ix.mem.Count())
	snap.settings = ix.manifest.Settings
	ix.mu.RUnlock()

	// 字段与默认字段集来自无锁的原子快照，无需拷贝 map。
	reg := ix.fieldSnap.load()
	snap.reg = reg

	if len(fieldNames) > 0 {
		ids := snap.fieldIDs[:0]
		for _, name := range fieldNames {
			spec, ok := reg.byName[name]
			if !ok || !spec.Index {
				return nil, fmt.Errorf("%w: 未知字段: %s", ErrInvalidArgument, name)
			}
			ids = append(ids, spec.ID)
		}
		snap.fieldIDs = ids
	} else {
		snap.fieldIDs = append(snap.fieldIDs[:0], reg.defaults...)
	}
	if len(snap.fieldIDs) == 0 {
		return nil, fmt.Errorf("索引没有可检索字段")
	}
	return snap, nil
}

// releaseSnapshot 归还快照对象。
func releaseSnapshot(snap *searchSnapshot) {
	if snap == nil {
		return
	}
	snap.segments = snap.segments[:0]
	snap.fieldIDs = snap.fieldIDs[:0]
	snap.reg = nil
	searchSnapshotPool.Put(snap)
}

func snapshotAvgLen(snap *searchSnapshot, fieldID uint16) float64 {
	var sumLen, docs float64
	for _, r := range snap.segments {
		if f, ok := r.Meta().FieldByID(fieldID); ok {
			sumLen += f.AvgLen * float64(f.Docs)
			docs += float64(f.Docs)
		}
	}
	total, d := snap.mem.FieldStats(fieldID)
	sumLen += float64(total)
	docs += float64(d)
	if docs == 0 {
		return 1
	}
	return sumLen / docs
}

func snapshotDF(snap *searchSnapshot, tf termField) int {
	var n int
	for _, r := range snap.segments {
		info, ok, err := r.Term(tf.Text)
		if err != nil || !ok {
			continue
		}
		for _, f := range info.Fields {
			if f.FieldID == tf.FieldID {
				n += int(f.DF)
			}
		}
	}
	entries, ok := snap.mem.PostingList(tf.Text, tf.FieldID)
	if ok {
		for _, e := range entries {
			if snap.mem.Live(e.LocalDocID) {
				n++
			}
		}
	}
	return n
}

func (s *searchSnapshot) liveDocs() uint32 {
	var n uint32
	for _, r := range s.segments {
		n += r.LiveCount()
	}
	n += uint32(s.mem.LiveCount())
	return n
}

func groupBitset(g *queryGroup, termBits map[termField]*bitset, total int, pooled *[]*bitset) *bitset {
	tokenSets := make([]*bitset, 0, len(g.tokenGroups))
	for _, terms := range g.tokenGroups {
		union := acquireBitset(total)
		any := false
		for _, tf := range terms {
			if bs, ok := termBits[tf]; ok {
				union.or(bs)
				any = true
			}
		}
		if !any {
			releaseBitset(union)
			union = nil
		} else if pooled != nil {
			*pooled = append(*pooled, union)
		}
		tokenSets = append(tokenSets, union)
	}
	if len(tokenSets) == 0 {
		return nil
	}
	if g.phrase {
		var acc *bitset
		for _, s := range tokenSets {
			if s == nil {
				return nil
			}
			if acc == nil {
				acc = acquireBitset(total)
				acc.or(s)
				if pooled != nil {
					*pooled = append(*pooled, acc)
				}
				continue
			}
			acc.and(s)
			if acc.empty() {
				return acc
			}
		}
		return acc
	}
	out := acquireBitset(total)
	for _, s := range tokenSets {
		if s != nil {
			out.or(s)
		}
	}
	if pooled != nil {
		*pooled = append(*pooled, out)
	}
	return out
}

func collectPositiveTerms(groups []*queryGroup) []string {
	seen := make(map[string]struct{})
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		if g.excluded {
			continue
		}
		for _, terms := range g.tokenGroups {
			for _, tf := range terms {
				if _, dup := seen[tf.Text]; dup {
					continue
				}
				seen[tf.Text] = struct{}{}
				out = append(out, tf.Text)
			}
		}
	}
	sort.Strings(out)
	return out
}

func collectAllTerms(groups []*queryGroup) []termField {
	seen := make(map[termField]struct{})
	out := make([]termField, 0, len(groups)*2)
	for _, g := range groups {
		for _, terms := range g.tokenGroups {
			for _, tf := range terms {
				if _, dup := seen[tf]; dup {
					continue
				}
				seen[tf] = struct{}{}
				out = append(out, tf)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].FieldID != out[j].FieldID {
			return out[i].FieldID < out[j].FieldID
		}
		return out[i].Text < out[j].Text
	})
	return out
}

func containsTF(list []termField, tf termField) bool {
	for _, v := range list {
		if v == tf {
			return true
		}
	}
	return false
}

func sortMetaSnapshot(src searchSource, ref docRef) (order float64, ts int64, version uint64, err error) {
	if src.seg != nil {
		dm, err := src.seg.DocMeta(ref.Local)
		if err != nil {
			return 0, 0, 0, err
		}
		v, _ := src.seg.Version(ref.Local)
		return dm.OrderInt, dm.Timestamp, v, nil
	}
	doc, ok := src.mem.Doc(ref.Local)
	if !ok {
		return 0, 0, 0, fmt.Errorf("内存文档不存在: %d", ref.Local)
	}
	return doc.OrderInt, doc.Timestamp, doc.Version, nil
}

func (ix *Index) hitInfo(ref docRef) (key, url string, err error) {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	if ref.Seg == memSegmentID {
		doc, ok := ix.mem.Doc(ref.Local)
		if !ok {
			return "", "", fmt.Errorf("内存文档不存在: %d", ref.Local)
		}
		return doc.Key, doc.URL, nil
	}
	r, ok := ix.segByID[ref.Seg]
	if !ok {
		// 合并后段已被替换：key 仍可从 keymap/新段取到，此处退化为空 url。
		return fmt.Sprintf("seg-%d-%d", ref.Seg, ref.Local), "", nil
	}
	key, _ = r.Key(ref.Local)
	doc, err := r.Doc(ref.Local)
	if err != nil {
		return key, "", nil
	}
	return key, doc.URL, nil
}

func refOrZero(ref docRef) docRef { return ref }

func emptyResult(page, size int, start time.Time) *SearchResult {
	return &SearchResult{Total: 0, Page: page, Size: size, Hits: []Hit{},
		TookMS: float64(time.Since(start).Microseconds()) / 1000.0}
}

func normalizePage(page, size int) (int, int, error) {
	if page <= 0 {
		page = 1
	}
	if size <= 0 {
		size = 10
	}
	if size > 100 {
		size = 100
	}
	if (page-1)*size+size > 10000 {
		return 0, 0, fmt.Errorf("%w: 深分页超出限制：from+size ≤ 10000", ErrInvalidArgument)
	}
	return page, size, nil
}

func normalizeSort(s string) string {
	switch s {
	case "", "score", "rel", "time", "order", "freq":
		if s == "" {
			return "score"
		}
		return s
	default:
		return "score"
	}
}

func bm25(tf uint32, length, avg, k1, b float64) float64 {
	return float64(tf) * (k1 + 1) / (float64(tf) + k1*(1-b+b*length/avg))
}

// bm25Fast 使用预计算常量：den = tf + k1*(1-b) + k1*b*len/avg。
func bm25Fast(tf uint32, length, constA, constB, k1 float64) float64 {
	return float64(tf) * (k1 + 1) / (float64(tf) + constA + constB*length)
}

func businessScore(order float64, ts int64, orderMax, wOrder, wTime float64, halfLifeDays int, now time.Time) float64 {
	var out float64
	if wOrder != 0 {
		norm := order / orderMax
		if norm < 0 {
			norm = 0
		}
		if norm > 1 {
			norm = 1
		}
		out += wOrder * norm
	}
	if wTime != 0 {
		ageDays := now.Sub(time.Unix(ts, 0)).Hours() / 24
		if ageDays < 0 {
			ageDays = 0
		}
		if halfLifeDays <= 0 {
			halfLifeDays = 30
		}
		out += wTime * math.Pow(0.5, ageDays/float64(halfLifeDays))
	}
	return out
}

func sortCandidates(cands []candidate, mode string) {
	sort.Slice(cands, func(i, j int) bool {
		a, b := cands[i], cands[j]
		lessTie := func() bool {
			if a.Order != b.Order {
				return a.Order > b.Order
			}
			if a.TS != b.TS {
				return a.TS > b.TS
			}
			if a.Version != b.Version {
				return a.Version > b.Version
			}
			if a.Ref.Seg != b.Ref.Seg {
				return a.Ref.Seg < b.Ref.Seg
			}
			return a.Ref.Local < b.Ref.Local
		}
		switch mode {
		case "time":
			if a.TS != b.TS {
				return a.TS > b.TS
			}
			return lessTie()
		case "order":
			if a.Order != b.Order {
				return a.Order > b.Order
			}
			return lessTie()
		case "freq":
			if a.Freq != b.Freq {
				return a.Freq > b.Freq
			}
			if a.Rel != b.Rel {
				return a.Rel > b.Rel
			}
			return lessTie()
		case "rel":
			if a.Rel != b.Rel {
				return a.Rel > b.Rel
			}
			return lessTie()
		default:
			if a.Final != b.Final {
				return a.Final > b.Final
			}
			return lessTie()
		}
	})
}

// bitset 是全局文档位图。
type bitset struct {
	words []uint64
}

func newBitset(n int) *bitset {
	return &bitset{words: make([]uint64, (n+63)/64)}
}

func (b *bitset) set(i int) { b.words[i>>6] |= 1 << uint(i&63) }

func (b *bitset) or(o *bitset) {
	for i := range b.words {
		b.words[i] |= o.words[i]
	}
}

func (b *bitset) and(o *bitset) {
	for i := range b.words {
		b.words[i] &= o.words[i]
	}
}

func (b *bitset) andNot(o *bitset) {
	for i := range b.words {
		b.words[i] &^= o.words[i]
	}
}

func (b *bitset) clone() *bitset {
	out := &bitset{words: make([]uint64, len(b.words))}
	copy(out.words, b.words)
	return out
}

func (b *bitset) empty() bool {
	for _, w := range b.words {
		if w != 0 {
			return false
		}
	}
	return true
}

func (b *bitset) forEach(fn func(i int) bool) {
	for wi, w := range b.words {
		for w != 0 {
			bit := bits.TrailingZeros64(w)
			if !fn(wi*64 + bit) {
				return
			}
			w &= w - 1
		}
	}
}
