package query

import "testing"

func TestParseBasic(t *testing.T) {
	q, err := Parse("中国 北京")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Clauses) != 2 || q.Clauses[0].Term != "中国" || q.Clauses[1].Term != "北京" {
		t.Fatalf("解析结果不符: %+v", q.Clauses)
	}
}

func TestParseModifiers(t *testing.T) {
	q, err := Parse("+中国 -北京 title:上海")
	if err != nil {
		t.Fatal(err)
	}
	if len(q.Clauses) != 3 {
		t.Fatalf("子句数不符: %+v", q.Clauses)
	}
	if !q.Clauses[0].Required || q.Clauses[0].Term != "中国" {
		t.Fatalf("required 解析不符: %+v", q.Clauses[0])
	}
	if !q.Clauses[1].Excluded || q.Clauses[1].Term != "北京" {
		t.Fatalf("excluded 解析不符: %+v", q.Clauses[1])
	}
	if q.Clauses[2].Field != "title" || q.Clauses[2].Term != "上海" {
		t.Fatalf("field 解析不符: %+v", q.Clauses[2])
	}
}

func TestParsePhrase(t *testing.T) {
	q, err := Parse(`"中国 北京" 上海`)
	if err != nil {
		t.Fatal(err)
	}
	if !q.Clauses[0].Phrase || q.Clauses[0].Term != "中国 北京" {
		t.Fatalf("短语解析不符: %+v", q.Clauses[0])
	}
	if q.Clauses[1].Term != "上海" {
		t.Fatalf("后续词解析不符: %+v", q.Clauses[1])
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := Parse("   "); err == nil {
		t.Fatal("空查询应报错")
	}
	if _, err := Parse(`"未闭合`); err == nil {
		t.Fatal("未闭合短语应报错")
	}
	if _, err := Parse("+"); err == nil {
		t.Fatal("空词项应报错")
	}
}
