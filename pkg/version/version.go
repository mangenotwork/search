// Package version 保存构建期注入的版本信息。
package version

import "fmt"

// 通过 -ldflags "-X github.com/mangenotwork/search/pkg/version.Version=..." 注入。
var (
	Version = "dev"
	Commit  = "unknown"
	Date    = "unknown"
)

// String 返回人类可读的版本串。
func String() string {
	return fmt.Sprintf("%s (commit %s, built %s)", Version, Commit, Date)
}
