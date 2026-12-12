package suggest

import (
	"fmt"
	"testing"
)

func BenchmarkSuggest100k(b *testing.B) {
	terms := make([]Term, 100000)
	for i := range terms {
		terms[i] = Term{Text: fmt.Sprintf("term%05d", i), DF: uint32(i%1000 + 1), FieldMask: 1}
	}
	s, err := Build(terms, Options{
		Pinyin: true, MaxVariants: 4, KeyMaxBytes: 64,
		MemoryLimitBytes: 1 << 30, MaxVisitNodes: 200000,
	})
	if err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = s.Suggest(Request{Query: "term1", Size: 10, AllowEmpty: true})
	}
}
