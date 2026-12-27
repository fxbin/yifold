package cli

import (
	"bytes"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

// 文本回执不得把已核的本机技能管理目录误称为缺失的受保护跟踪文件。
// 这里只验证既有 CLI 的格式；实际目录、原摘要和 Git 观察由独立运行与 App 测试核验。
func TestTaskDeliveryCheckTextProjection(t *testing.T) {
	var view app.TaskDeliveryCheck
	view.TaskID = "task-fixture"
	view.WorkflowID = "wf-fixture"
	view.Sequence = 17
	view.Phase = "waiting_human"
	view.Head, view.Tree, view.Parent = "head-fixture", "tree-fixture", "parent-fixture"
	view.Observation, view.VerificationDigest = "observation-fixture", "verification-fixture"
	const base = "task=task-fixture workflow=wf-fixture seq=17 phase=waiting_human\n" +
		"head=head-fixture tree=tree-fixture parent=parent-fixture\n" +
		"observation=observation-fixture verification=verification-fixture\n" +
		"Local candidate matches; human acceptance still required.\n"
	for _, tc := range []struct {
		name, projection string
		omitted          int
		expected         string
	}{
		{"ordinary", "", 0, base},
		{"old protected absent", "protected-absent-v1", 2, "Projection: 2 unchanged tracked files are absent from the checkout; their bodies were not read.\n" + base},
		{"reviewed manual skill", "reviewed_manual_skill_v1", 0, "Managed skill: only the validated selected native skill management subtree is excluded from Git file and byte counts. Omitted tracked files: 0.\n" + base},
	} {
		t.Run(tc.name, func(t *testing.T) {
			local := view
			local.Projection, local.Omitted = tc.projection, tc.omitted
			var out bytes.Buffer
			command := Command{Stdout: &out}
			command.printTaskDeliveryCheck(local)
			if out.String() != tc.expected {
				t.Fatalf("unexpected CLI delivery text\nactual: %q\nexpected: %q", out.String(), tc.expected)
			}
		})
	}
}
