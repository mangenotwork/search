// Package query 解析查询语法（term / +required / -excluded / field:term / "phrase"）。
package query

import (
	"fmt"
	"strings"
)

const (
	maxQueryBytes = 1024
	maxClauses    = 32
)

// Clause 是查询中的一个子句。
type Clause struct {
	Term     string
	Field    string
	Required bool
	Excluded bool
	Phrase   bool
}

// Query 是解析后的查询。
type Query struct {
	Raw     string
	Clauses []Clause
}

// Parse 解析查询串。
func Parse(input string) (*Query, error) {
	raw := strings.TrimSpace(input)
	if raw == "" {
		return nil, fmt.Errorf("查询不能为空")
	}
	if len(input) > maxQueryBytes {
		return nil, fmt.Errorf("查询过长：%d 字节（上限 %d）", len(input), maxQueryBytes)
	}

	q := &Query{Raw: input}
	i := 0
	n := len(raw)
	for i < n {
		for i < n && isSpace(raw[i]) {
			i++
		}
		if i >= n {
			break
		}

		required, excluded := false, false
		if raw[i] == '+' {
			required = true
			i++
		} else if raw[i] == '-' {
			excluded = true
			i++
		}

		field := ""
		// field:term 仅在非引号开头时识别。
		if i < n && raw[i] != '"' {
			j := i
			for j < n && raw[j] != ':' && !isSpace(raw[j]) && raw[j] != '+' && raw[j] != '-' {
				j++
			}
			if j < n && raw[j] == ':' && j > i {
				field = raw[i:j]
				i = j + 1
			}
		}

		var term string
		phrase := false
		if i < n && raw[i] == '"' {
			phrase = true
			i++
			start := i
			for i < n && raw[i] != '"' {
				i++
			}
			if i >= n {
				return nil, fmt.Errorf("短语缺少结束引号")
			}
			term = raw[start:i]
			i++
		} else {
			start := i
			for i < n && !isSpace(raw[i]) {
				i++
			}
			term = raw[start:i]
		}

		if term == "" {
			return nil, fmt.Errorf("空查询词")
		}
		if len([]rune(term)) > 256 {
			return nil, fmt.Errorf("查询词过长: %q", term)
		}
		q.Clauses = append(q.Clauses, Clause{
			Term: term, Field: field, Required: required, Excluded: excluded, Phrase: phrase,
		})
		if len(q.Clauses) > maxClauses {
			return nil, fmt.Errorf("查询词过多：上限 %d", maxClauses)
		}
	}
	if len(q.Clauses) == 0 {
		return nil, fmt.Errorf("查询不能为空")
	}
	return q, nil
}

func isSpace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r'
}
