package engine

import (
	"fmt"
	"sync"
	"sync/atomic"

	"github.com/mangenotwork/search/internal/analysis"
	"github.com/mangenotwork/search/internal/segment"
)

// fieldRegistryData 是不可变的字段视图，供无锁读路径使用。
type fieldRegistryData struct {
	byID     map[uint16]segment.FieldSpec
	byName   map[string]segment.FieldSpec
	defaults []uint16
}

// fieldRegistry 持有当前字段视图（写侧注册新字段时整体替换）。
type fieldRegistry struct {
	v atomic.Value // *fieldRegistryData
	// analyzers 缓存已创建的分析器（key 为 fieldID）。
	analyzers sync.Map
}

func newFieldRegistry() *fieldRegistry {
	f := &fieldRegistry{}
	f.v.Store(&fieldRegistryData{
		byID:   map[uint16]segment.FieldSpec{},
		byName: map[string]segment.FieldSpec{},
	})
	return f
}

func (f *fieldRegistry) load() *fieldRegistryData {
	if v, ok := f.v.Load().(*fieldRegistryData); ok {
		return v
	}
	return &fieldRegistryData{byID: map[uint16]segment.FieldSpec{}, byName: map[string]segment.FieldSpec{}}
}

func (f *fieldRegistry) store(fields []segment.FieldSpec, defaults []uint16) {
	byID := make(map[uint16]segment.FieldSpec, len(fields))
	byName := make(map[string]segment.FieldSpec, len(fields))
	for _, sp := range fields {
		byID[sp.ID] = sp
		byName[sp.Name] = sp
	}
	f.v.Store(&fieldRegistryData{
		byID:     byID,
		byName:   byName,
		defaults: append([]uint16(nil), defaults...),
	})
}

// analyzerFor 返回字段分析器；分析器按字段缓存，写入路径无锁复用。
func (ix *Index) analyzerFor(fieldID uint16) (analysis.Analyzer, error) {
	if v, ok := ix.fieldSnap.analyzers.Load(fieldID); ok {
		return v.(analysis.Analyzer), nil
	}
	spec, ok := ix.fieldSnap.load().byID[fieldID]
	if !ok || !spec.Index {
		return nil, fmt.Errorf("字段 %d 不可检索", fieldID)
	}
	a, err := analysis.New(spec.Analyzer, ix.cfg.Analyzer.FilterPos)
	if err != nil {
		return nil, fmt.Errorf("初始化字段 %s 分析器失败: %w", spec.Name, err)
	}
	actual, _ := ix.fieldSnap.analyzers.LoadOrStore(fieldID, a)
	return actual.(analysis.Analyzer), nil
}

// analyzerForLocked 与 analyzerFor 相同，保留旧调用点语义。
func (ix *Index) analyzerForLocked(fieldID uint16) (analysis.Analyzer, error) {
	return ix.analyzerFor(fieldID)
}

// resolveFieldsLocked 把字段名解析为 ID 集合（读路径无锁）。
func (ix *Index) resolveFieldsLocked(names []string) ([]uint16, error) {
	snap := ix.fieldSnap.load()
	if len(names) == 0 {
		if len(snap.defaults) == 0 {
			return nil, fmt.Errorf("索引没有可检索字段")
		}
		return append([]uint16(nil), snap.defaults...), nil
	}
	out := make([]uint16, 0, len(names))
	seen := make(map[uint16]struct{})
	for _, name := range names {
		spec, ok := snap.byName[name]
		if !ok || !spec.Index {
			return nil, fmt.Errorf("未知字段: %s", name)
		}
		if _, dup := seen[spec.ID]; dup {
			continue
		}
		seen[spec.ID] = struct{}{}
		out = append(out, spec.ID)
	}
	return out, nil
}

// refreshFieldRegistryLocked 重建字段快照（调用方持有写锁）。
func (ix *Index) refreshFieldRegistryLocked() {
	ix.fieldSnap.store(ix.fields, ix.defaultFields)
}

// AnalyzerName 返回字段分析器名（测试/调试用）。
func (ix *Index) AnalyzerName(fieldID uint16) string {
	spec, ok := ix.fieldSnap.load().byID[fieldID]
	if !ok {
		return ""
	}
	return spec.Analyzer
}
