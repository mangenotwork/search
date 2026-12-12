package segment

// StoredDoc 是 docstore 中保存的文档原文（只含 stored=true 的内容）。
// 字段值统一为数组：单值字段也会是长度 1 的数组，读取时按原类型回显由上层处理。
type StoredDoc struct {
	Key    string              `json:"key"`
	URL    string              `json:"url,omitempty"`
	Fields map[string][]string `json:"fields,omitempty"`
}
