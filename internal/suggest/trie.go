package suggest

import (
	"container/heap"
	"sort"
	"strings"
)

type node struct {
	label    []byte
	children []*node
	terminal bool
	df       uint32
	mask     uint64
	maxDF    uint32
}

func insert(n *node, rest []byte, df uint32, mask uint64) {
	if len(rest) == 0 {
		n.terminal = true
		n.df = df
		n.mask = mask
		return
	}
	b := rest[0]
	idx := sort.Search(len(n.children), func(i int) bool { return n.children[i].label[0] >= b })
	if idx < len(n.children) && n.children[idx].label[0] == b {
		child := n.children[idx]
		p := commonPrefix(child.label, rest)
		if p == len(child.label) {
			insert(child, rest[p:], df, mask)
			return
		}
		branch := &node{label: append([]byte(nil), rest[:p]...), children: []*node{child}}
		child.label = child.label[p:]
		n.children[idx] = branch
		if p == len(rest) {
			branch.terminal = true
			branch.df = df
			branch.mask = mask
			return
		}
		insert(branch, rest[p:], df, mask)
		return
	}
	leaf := &node{label: append([]byte(nil), rest...), terminal: true, df: df, mask: mask}
	n.children = append(n.children, nil)
	copy(n.children[idx+1:], n.children[idx:])
	n.children[idx] = leaf
}

func commonPrefix(a, b []byte) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

func computeMaxDF(n *node) uint32 {
	max := uint32(0)
	if n.terminal && n.df > max {
		max = n.df
	}
	for _, child := range n.children {
		if m := computeMaxDF(child); m > max {
			max = m
		}
	}
	n.maxDF = max
	return max
}

// findPrefix 定位前缀终点，返回子树起点与完整词项前缀。
func findPrefix(root *node, q []byte) (*node, []byte, bool) {
	n := root
	path := make([]byte, 0, len(q)+8)
	rem := q
	for {
		if len(rem) == 0 {
			return n, path, true
		}
		b := rem[0]
		idx := sort.Search(len(n.children), func(i int) bool { return n.children[i].label[0] >= b })
		if idx >= len(n.children) || n.children[idx].label[0] != b {
			return nil, nil, false
		}
		child := n.children[idx]
		p := commonPrefix(child.label, rem)
		if p == len(child.label) {
			path = append(path, child.label...)
			rem = rem[p:]
			n = child
			continue
		}
		if p == len(rem) {
			path = append(path, child.label...)
			return child, path, true
		}
		return nil, nil, false
	}
}

type cand struct {
	text      string
	df        uint32
	mask      uint64
	matchedBy string
}

type candHeap []cand

func (h candHeap) Len() int { return len(h) }
func (h candHeap) Less(i, j int) bool {
	if h[i].df != h[j].df {
		return h[i].df < h[j].df
	}
	return h[i].text > h[j].text
}
func (h candHeap) Swap(i, j int) { h[i], h[j] = h[j], h[i] }
func (h *candHeap) Push(x any)   { *h = append(*h, x.(cand)) }
func (h *candHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

func (h *candHeap) push(c cand, k int) {
	heap.Push(h, c)
	if h.Len() > k {
		heap.Pop(h)
	}
}

func (h *candHeap) items() []Item {
	out := make([]Item, 0, h.Len())
	for _, c := range *h {
		by := c.matchedBy
		if by == "" {
			by = "term"
		}
		out = append(out, Item{Text: c.text, DF: c.df, Fields: fieldsFromMask(c.mask), MatchedBy: by})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].DF != out[j].DF {
			return out[i].DF > out[j].DF
		}
		return out[i].Text < out[j].Text
	})
	return out
}

func maskMatch(item, filter uint64) bool {
	return filter == 0 || item&filter != 0
}

type frame struct {
	n      *node
	prefix []byte
}

func (s *Snapshot) trieSearch(prefix []byte, k int, mask uint64) ([]Item, bool) {
	if s.root == nil {
		return nil, false
	}
	var start *node
	var base []byte
	if len(prefix) == 0 {
		start = s.root
	} else {
		n, p, ok := findPrefix(s.root, prefix)
		if !ok {
			return nil, false
		}
		start, base = n, p
	}

	h := &candHeap{}
	heap.Init(h)
	stack := []frame{{n: start, prefix: base}}
	visits := 0
	truncated := false
	for len(stack) > 0 {
		f := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		visits++
		if visits > s.opts.MaxVisitNodes {
			truncated = true
			break
		}
		if f.n.terminal && f.n.df > 0 && maskMatch(f.n.mask, mask) {
			h.push(cand{text: string(f.prefix), df: f.n.df, mask: f.n.mask, matchedBy: "term"}, k)
		}
		if h.Len() >= k && f.n.maxDF <= (*h)[0].df {
			continue
		}
		for i := len(f.n.children) - 1; i >= 0; i-- {
			child := f.n.children[i]
			p := make([]byte, len(f.prefix)+len(child.label))
			copy(p, f.prefix)
			copy(p[len(f.prefix):], child.label)
			stack = append(stack, frame{n: child, prefix: p})
		}
	}
	return h.items(), truncated
}

func (s *Snapshot) fallbackSearch(prefix string, k int, mask uint64) ([]Item, bool) {
	h := &candHeap{}
	heap.Init(h)
	start := sort.Search(len(s.terms), func(i int) bool { return s.terms[i].Text >= prefix })
	visits := 0
	truncated := false
	for i := start; i < len(s.terms); i++ {
		t := s.terms[i]
		if !strings.HasPrefix(t.Text, prefix) {
			break
		}
		visits++
		if visits > s.opts.MaxVisitNodes {
			truncated = true
			break
		}
		if t.DF > 0 && maskMatch(t.FieldMask, mask) {
			h.push(cand{text: t.Text, df: t.DF, mask: t.FieldMask, matchedBy: "term"}, k)
		}
	}
	return h.items(), truncated
}
