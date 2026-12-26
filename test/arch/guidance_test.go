package arch_test

import (
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
	"testing"
)

// 用实际仓库检查规约，防止产品再次无法读取自己的源码树。
func TestRepositoryInstructionsFit(t *testing.T) {
	ws, err := tools.NewWorkspace(moduleRoot(t), nil, 0, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	rules, err := tools.LoadProjectInstructions(ws)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules.Documents) == 0 || rules.Documents[0].Path != "AGENTS.md" {
		t.Fatal("root guidance missing")
	}
	total := 0
	for _, d := range rules.Documents {
		total += len(d.Content)
	}
	if total > contract.ProjectInstructionsMaxBytes {
		t.Fatalf("repository guidance = %d bytes; move reference material out of AGENTS.md", total)
	}
}
