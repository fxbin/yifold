// [INPUT]: 仓库名和非规范路径。
// [OUTPUT]: 固定本地来源与离线审阅共用的语法。
// [POS]: 不访问文件系统或网络。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package contract

import (
	"strings"
	"testing"
)

func TestRepositoryNameIsNotAURLOrCommand(t *testing.T) {
	for _, name := range []string{"a/b", "org/sub-group/My_repo.v1", "team/.config"} {
		if !ValidRepositoryName(name) {
			t.Errorf("rejected %q", name)
		}
	}
	for _, name := range []string{"", "single", "a/", "/b", "x//y", "a/./b", "../b", "x/..", "x\\a/b", "x/-flag", "--opt/repo", " x/y", "a/b\n", "a/b?token", "a:b/r", "https://example.org/a/b", "a/b;echo", "a/" + strings.Repeat("b", 101), strings.Repeat("a/", 128) + "b"} {
		if ValidRepositoryName(name) {
			t.Errorf("accepted %q", name)
		}
	}
}
