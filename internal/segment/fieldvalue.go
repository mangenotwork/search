package segment

import (
	"encoding/json"
	"fmt"
)

// 字段值的通用约束（与 REQUIREMENTS §4.2 一致）。
const (
	MaxValuesPerField = 100
	MaxValueBytes     = 1 << 20 // 单值 1MB
	MaxFieldBytes     = 2 << 20 // 单字段总值 2MB
)

// FieldValue 让 JSON 字段值同时接受 string 与 string[]。
type FieldValue []string

// UnmarshalJSON 接受 "abc" 或 ["a","b"]（null 视为空数组）。
func (v *FieldValue) UnmarshalJSON(data []byte) error {
	if string(data) == "null" {
		*v = nil
		return nil
	}
	var single string
	if err := json.Unmarshal(data, &single); err == nil {
		*v = []string{single}
		return nil
	}
	var multi []string
	if err := json.Unmarshal(data, &multi); err != nil {
		return fmt.Errorf("字段值必须是 string 或 string[]: %s", data)
	}
	*v = multi
	return nil
}

// MarshalJSON 输出：空 → []；单值 → 字符串；多值 → 数组。
func (v FieldValue) MarshalJSON() ([]byte, error) {
	if len(v) == 1 {
		return json.Marshal(v[0])
	}
	if v == nil {
		return []byte("[]"), nil
	}
	return json.Marshal([]string(v))
}

// NormalizeValues 去掉空值并校验数量上限。
func NormalizeValues(values []string) ([]string, error) {
	out := make([]string, 0, len(values))
	for _, v := range values {
		if v == "" {
			continue
		}
		out = append(out, v)
	}
	if len(out) > MaxValuesPerField {
		return nil, fmt.Errorf("字段值数量 %d 超过上限 %d", len(out), MaxValuesPerField)
	}
	return out, nil
}

// ValidateFieldSizes 校验单值与字段总字节数。
func ValidateFieldSizes(values []string) error {
	var total int
	for _, v := range values {
		if len(v) > MaxValueBytes {
			return fmt.Errorf("单个值 %d 字节超过上限 %d", len(v), MaxValueBytes)
		}
		total += len(v)
	}
	if total > MaxFieldBytes {
		return fmt.Errorf("字段总值 %d 字节超过上限 %d", total, MaxFieldBytes)
	}
	return nil
}

// NormalizeFieldValue 归一 + 校验，供写入路径使用。
func NormalizeFieldValue(values []string) ([]string, error) {
	norm, err := NormalizeValues(values)
	if err != nil {
		return nil, err
	}
	if err := ValidateFieldSizes(norm); err != nil {
		return nil, err
	}
	return norm, nil
}
