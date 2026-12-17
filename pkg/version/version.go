// Package version 保存构建期注入的版本信息。
package version

import "fmt"

// 通过 -ldflags "-X github.com/mangenotwork/search/pkg/version.Version=..." 注入。
// 默认值即正式版本号：未注入时（如本地 `go build`）也自报 v1.0.2，保证各处口径一致。
var (
	Version = "v1.0.2"
	Commit  = "unknown"
	Date    = "unknown"
)

// String 返回人类可读的版本串。
func String() string {
	return fmt.Sprintf("%s (commit %s, built %s)", Version, Commit, Date)
}
