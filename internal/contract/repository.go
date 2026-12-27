// [INPUT]: 操作者独立指定的仓库名。
// [OUTPUT]: 校验有界的命名空间和仓库名，不推断平台或仓库身份。
// [POS]: 任务来源和离线证据共用格式，禁止用作远端授权。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package contract

import (
	"regexp"
	"strings"
)

var repositoryPart = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

// ValidRepositoryName 接受 namespace/repo 和嵌套命名空间，保留大小写。
// 拒绝 URL、选项、空段和路径跳转。
func ValidRepositoryName(name string) bool {
	if len(name) > 256 || !strings.Contains(name, "/") {
		return false
	}
	for part := range strings.SplitSeq(name, "/") {
		if !repositoryPart.MatchString(part) || strings.HasPrefix(part, "-") || part == "." || part == ".." {
			return false
		}
	}
	return true
}
