// [INPUT]: 独立仓库、来源、任务交付及合成 PR 与运行快照。
// [OUTPUT]: 检查离线绑定、跨仓库漂移、工作流编号、专属本机排除及人工复核状态。
// [POS]: 直接调用只读审阅器，不涉及联网或签发。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package review

import (
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app/delivery"
	"github.com/fxbin/yifold/internal/capabilities/task"
)

func TestOfflinePullEvidenceBindsIndependentRepository(t *testing.T) {
	source := task.IssueSource{Repository: "acme/project", RepositoryID: 100, Issue: 12, IssueID: 201, IssueRevision: "sha256:" + strings.Repeat("a", 64)}
	digest, err := delivery.IssueDigest(&source)
	if err != nil {
		t.Fatal(err)
	}
	local := delivery.TaskDeliveryCheck{
		TaskID: "test", TaskRevision: 2, WorkflowID: "wf", Sequence: 3, Phase: "waiting_human",
		ReviewedPlanDigest: digest, ProgramEvidenceSHA256: digest, ReviewEvidenceSHA256: digest,
		VerificationDigest: digest, IssueSourceDigest: digest,
	}
	local.Head, local.Parent, local.Tree = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	td, err := PRTaskDigest(local)
	if err != nil {
		t.Fatal(err)
	}
	a := PRAuditAnchor{
		Repository: source.Repository, BaseBranch: "main", Policy: prAuditPolicy,
		IssueRevision: source.IssueRevision, TaskDigest: td, Base: local.Parent, Head: local.Head,
		Tree: local.Tree, ExpectedIntegration: strings.Repeat("d", 40), Issue: 12, Pull: 14,
		WorkflowID: 123, Run: 42, Attempt: 1,
	}
	pr := PRAuditPullSnapshot{
		Repository: a.Repository, HeadRepository: a.Repository, BaseBranch: "main",
		IssueRevision: a.IssueRevision, Base: a.Base, Head: a.Head, Tree: a.Tree, Issue: 12,
		LinkedIssue: 12, Pull: 14, IssueOpen: true, PullOpen: true, NonDraft: true, Unmerged: true,
		NoBlockingReview: true, Mergeable: true, CurrentBase: true, Complete: true,
	}
	run := PRAuditRunSnapshot{
		Repository: a.Repository, Base: a.Base, Head: a.Head, Workflow: prAuditWorkflow,
		Event: "pull_request", Status: "completed", Conclusion: "success",
		TestedCommit: a.ExpectedIntegration, TestedRef: "refs/pull/14/merge", TestedBase: a.Base,
		TestedHead: a.Head, Pull: 14, WorkflowID: a.WorkflowID, Run: 42, Attempt: 1, Latest: true,
		Complete: true,
	}
	for i, name := range []string{"gate", "desktop", "frontend", "bwrap-e2e"} {
		run.Jobs = append(run.Jobs, PRAuditJobSnapshot{ID: uint64(i + 1), Run: 42, Attempt: 1, Name: name, Status: "completed", Conclusion: "success"})
	}
	observed := source
	check := func(wantOK bool) {
		t.Helper()
		report, err := ReviewFrozenIssuePullEvidence(source, observed, a, local, local, pr, run)
		if wantOK && (err != nil || report.Status != "offline_snapshot_consistent_human_review_required") || !wantOK && (err == nil || report != (PRAuditReport{})) {
			t.Fatalf("unexpected report %#v err=%v", report, err)
		}
	}
	check(true)
	if report, err := ReviewPullEvidence(a, local, local, pr, run); err != nil || report.Status != "offline_snapshot_consistent_human_review_required" {
		t.Fatalf("ordinary offline evidence must pass: %#v err=%v", report, err)
	}
	// 专属本机排除不能通过普通离线 PR 门。每项重新计算正确的完整任务摘要，
	// 保持其余来源/候选/PR/CI 锚完全相同，确保拒绝不是过期摘要或其它格式问题。
	for _, row := range []struct {
		name, projection, setDigest string
		omitted, managedCount       int
	}{
		{"reviewed-manual-skill", "reviewed_manual_skill_v1", "", 0, 0},
		{"protected-projection", "protected-absent-v1", "", 0, 0},
		{"omitted-tracked", "", "", 1, 0},
		{"reviewed-manual-with-omitted", "reviewed_manual_skill_v1", "", 1, 0},
		{"managed-skill-set", "reviewed_manual_skills_v2", "sha256:" + strings.Repeat("a", 64), 0, 2},
		{"ordinary-forged-managed-count", "", "", 0, 2},
		{"ordinary-forged-managed-digest", "", "sha256:" + strings.Repeat("a", 64), 0, 0},
		{"ordinary-forged-managed-set", "", "sha256:" + strings.Repeat("a", 64), 0, 2},
	} {
		t.Run(row.name, func(t *testing.T) {
			projected := local
			projected.Projection, projected.Omitted = row.projection, row.omitted
			projected.ManagedSkillCount, projected.ManagedSkillSetDigest = row.managedCount, row.setDigest
			anchor := a
			td, err := PRTaskDigest(projected)
			if err != nil || td == "" || td == a.TaskDigest {
				t.Fatalf("projection must bind different full task digest: %q err=%v", td, err)
			}
			anchor.TaskDigest = td
			report, err := ReviewPullEvidence(anchor, projected, projected, pr, run)
			if err == nil || err.Error() != "local_evidence_mismatch" || report != (PRAuditReport{}) {
				t.Fatalf("ordinary PR fence rejected for wrong reason: %#v err=%v", report, err)
			}
			report, err = ReviewFrozenIssuePullEvidence(source, observed, anchor, projected, projected, pr, run)
			if err == nil || err.Error() != "local_evidence_mismatch" || report != (PRAuditReport{}) {
				t.Fatalf("frozen Issue PR fence rejected for wrong reason: %#v err=%v", report, err)
			}
			t.Logf("matching full task digest; both offline PR gates rejected projection=%q omitted=%d as local_evidence_mismatch", row.projection, row.omitted)
		})
	}
	check(true)
	observed.RepositoryID++
	check(false)
	observed = source
	pr.HeadRepository = "other/project"
	check(false)
	pr.HeadRepository = a.Repository
	run.Repository = "acme/Project"
	check(false)
	run.Repository = a.Repository
	run.WorkflowID++
	check(false)
	run.WorkflowID = a.WorkflowID
	a.Repository = "other/project"
	check(false)
}
