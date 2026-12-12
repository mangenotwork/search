package segment

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestFieldValueUnmarshal(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`"abc"`, []string{"abc"}},
		{`["a","b"]`, []string{"a", "b"}},
		{`[]`, []string{}},
		{`null`, nil},
	}
	for _, tc := range cases {
		var v FieldValue
		if err := json.Unmarshal([]byte(tc.in), &v); err != nil {
			t.Fatalf("%s 解析失败: %v", tc.in, err)
		}
		if len(v) != len(tc.want) {
			t.Fatalf("%s 结果不符: %v", tc.in, v)
		}
		for i := range tc.want {
			if v[i] != tc.want[i] {
				t.Fatalf("%s 第 %d 项不符: %q", tc.in, i, v[i])
			}
		}
	}
	var v FieldValue
	if err := json.Unmarshal([]byte(`123`), &v); err == nil {
		t.Fatal("数字应报错")
	}
}

func TestFieldValueMarshal(t *testing.T) {
	cases := []struct {
		in   FieldValue
		want string
	}{
		{FieldValue{"abc"}, `"abc"`},
		{FieldValue{"a", "b"}, `["a","b"]`},
		{FieldValue{}, `[]`},
		{nil, `[]`},
	}
	for _, tc := range cases {
		out, err := json.Marshal(tc.in)
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != tc.want {
			t.Fatalf("序列化不符: %s != %s", out, tc.want)
		}
	}
}

func TestNormalizeValues(t *testing.T) {
	got, err := NormalizeValues([]string{"a", "", "b", ""})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf("归一结果不符: %v", got)
	}

	tooMany := make([]string, MaxValuesPerField+1)
	for i := range tooMany {
		tooMany[i] = "x"
	}
	if _, err := NormalizeValues(tooMany); err == nil {
		t.Fatal("超出值数量上限应报错")
	}
}

func TestValidateFieldSizes(t *testing.T) {
	if err := ValidateFieldSizes([]string{"ok", "也ok"}); err != nil {
		t.Fatalf("正常值不应报错: %v", err)
	}
	huge := strings.Repeat("x", MaxValueBytes+1)
	if err := ValidateFieldSizes([]string{huge}); err == nil {
		t.Fatal("单值超限应报错")
	}
	part := strings.Repeat("y", MaxValueBytes)
	if err := ValidateFieldSizes([]string{part, part, part}); err == nil {
		t.Fatal("字段总值超限应报错")
	}
}

func TestNormalizeFieldValue(t *testing.T) {
	got, err := NormalizeFieldValue([]string{"a", "", "b"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("归一结果不符: %v", got)
	}
}
