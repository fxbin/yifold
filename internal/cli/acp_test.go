// [INPUT]: CLI 实参和内存中的文本输入。
// [OUTPUT]: 检查错误退出与只读目录语义。
// [POS]: 不启动外部进程。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"bytes"
	"strings"
	"testing"
)

func TestACPInputBoundaries(t *testing.T) {
	for _, args := range [][]string{
		{"list", "--workspace", "/a", "--workspace", "/b"},
		{"probe", "--agent", "pi", "--network"},
		{"prompt", "--workspace", "/a", "--agent", "dsh", "--confirm", "bad", "--use-key"},
		{"probe", "--workspace", "/a", "--agent", "claude", "--confirm", "bad", "--command", "/bin/sh"},
		{"prompt", "--workspace", "/a", "--agent", "dsh", "--confirm", "sha256:" + strings.Repeat("1", 64)},
	} {
		var out, errs bytes.Buffer
		c := Command{Stdout: &out, Stderr: &errs}
		if got := c.acp(t.Context(), args, strings.NewReader(strings.Repeat("x", 65537))); got != ExitUsage || out.Len() != 0 {
			t.Fatal(got, out.String())
		}
	}
}
