// [INPUT]: Coding 产品的空白角色。
// [OUTPUT]: 约束确定性补丁、读取偏移与验证指引。
// [POS]: 保留原执行内核的编码默认提示断言。

package coding

import (
	"strings"
	"testing"
)

func TestDefaultPromptExplainsDeterministicPatchBinding(t *testing.T) {
	prompt := SystemPrompt("")
	for _, required := range []string{"read_file", "expected_sha256", "shell hash", "byte offset", "unchanged failed command", "unrequested tests"} {
		if !strings.Contains(prompt, required) {
			t.Fatalf("default prompt omitted %q: %s", required, prompt)
		}
	}
}

func TestExternalToolGuidanceIsDefaultOnly(t *testing.T) {
	prompt := SystemPrompt("  ")
	for _, term := range []string{"existing CLIs", "--help", "permissions", "never authorization", "credentials", "uncertain side effects"} {
		if !strings.Contains(prompt, term) {
			t.Errorf("missing default guidance: %q", term)
		}
	}
	const custom = " Use local files only. "
	if SystemPrompt(custom) != custom {
		t.Fatal("external tool guidance changed an explicit role")
	}
}
