package app

import (
	"context"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/domain"
)

func acceptedSkillTransferFixture(t *testing.T) (AcceptedSkillTransferQuery, AcceptedSkillTransferReceipt) {
	t.Helper()
	sha := "sha256:" + strings.Repeat("c", 64)
	digest, err := skills.ReviewedSingleFileSkillPackageDigest("fixture-method", sha, 100)
	if err != nil {
		t.Fatal(err)
	}
	q := AcceptedSkillTransferQuery{Name: "fixture-method", PackageDigest: digest, Source: AcceptedSkillTransferTask{
		WorkspaceHash: "sha256:" + strings.Repeat("a", 64), TaskID: TaskID(domain.NewID("task")), TaskRevision: 5, CriterionID: "author-check"}, Target: AcceptedSkillTransferTask{
		WorkspaceHash: "sha256:" + strings.Repeat("b", 64), TaskID: TaskID(domain.NewID("task")), TaskRevision: 6, CriterionID: "target-check"}}
	return q, AcceptedSkillTransferReceipt{HistoricalOnly: true, SameRecordedSkillBytes: true, EffectNotMeasured: true, AdoptionLineageNotProven: true,
		AuthorHistory: WorkspaceSkillCandidateSourceReview{WorkspaceSkillCandidateInstallSelection: WorkspaceSkillCandidateInstallSelection{
			WorkspaceHash: q.Source.WorkspaceHash, Name: q.Name, PackageDigest: digest, PackageFiles: 1, PackageBytes: 100}, ReviewOnly: true, SkillSHA256: sha,
			Source:      AcceptedTaskCriterion{WorkspaceHash: q.Source.WorkspaceHash, TaskID: q.Source.TaskID, TaskRevision: q.Source.TaskRevision, CriterionID: q.Source.CriterionID, ReviewRunID: "source-review"},
			WorkerRunID: "source-worker", ProgramRunID: "source-program"},
		TargetReuse: AcceptedManualSkillReuseReceipt{HistoricalOnly: true, EffectNotMeasured: true, Name: q.Name, PackageDigest: digest, PackageBytes: 100, SkillSHA256: sha,
			Source:      AcceptedTaskCriterion{WorkspaceHash: q.Target.WorkspaceHash, TaskID: q.Target.TaskID, TaskRevision: q.Target.TaskRevision, CriterionID: q.Target.CriterionID, ReviewRunID: "target-review"},
			WorkerRunID: "target-worker", ProgramRunID: "target-program"}}
}
func TestAcceptedSkillTransferCoordinateAndIdentity(t *testing.T) {
	q, r := acceptedSkillTransferFixture(t)
	if !q.Valid() || !r.MatchesQuery(q) {
		t.Fatal("expected matching historical coordinates")
	}
	for name, mutate := range map[string]func(*AcceptedSkillTransferReceipt){
		"false history":   func(v *AcceptedSkillTransferReceipt) { v.HistoricalOnly = false },
		"causal claim":    func(v *AcceptedSkillTransferReceipt) { v.EffectNotMeasured = false },
		"claimed lineage": func(v *AcceptedSkillTransferReceipt) { v.AdoptionLineageNotProven = false },
		"mismatch raw": func(v *AcceptedSkillTransferReceipt) {
			v.AuthorHistory.SkillSHA256 = "sha256:" + strings.Repeat("d", 64)
		},
		"mismatch bytes":  func(v *AcceptedSkillTransferReceipt) { v.TargetReuse.PackageBytes++ },
		"mismatch source": func(v *AcceptedSkillTransferReceipt) { v.AuthorHistory.Source.TaskRevision++ },
		"mismatch target": func(v *AcceptedSkillTransferReceipt) { v.TargetReuse.Source.CriterionID = "other-check" },
		"same worker":     func(v *AcceptedSkillTransferReceipt) { v.TargetReuse.WorkerRunID = v.AuthorHistory.WorkerRunID },
		"same review": func(v *AcceptedSkillTransferReceipt) {
			v.TargetReuse.Source.ReviewRunID = v.AuthorHistory.Source.ReviewRunID
		},
		"same program and review": func(v *AcceptedSkillTransferReceipt) { v.TargetReuse.ProgramRunID = v.AuthorHistory.WorkerRunID },
		"missing run":             func(v *AcceptedSkillTransferReceipt) { v.AuthorHistory.WorkerRunID = "" },
		"same wrong portable": func(v *AcceptedSkillTransferReceipt) {
			v.AuthorHistory.PackageDigest = "sha256:" + strings.Repeat("d", 64)
			v.TargetReuse.PackageDigest = v.AuthorHistory.PackageDigest
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := r
			mutate(&v)
			if v.MatchesQuery(q) {
				t.Fatal("mismatch admitted")
			}
		})
	}
	for name, mutate := range map[string]func(*AcceptedSkillTransferQuery){
		"same task":     func(v *AcceptedSkillTransferQuery) { v.Target.TaskID = v.Source.TaskID },
		"same scope":    func(v *AcceptedSkillTransferQuery) { v.Target.WorkspaceHash = v.Source.WorkspaceHash },
		"bad revision":  func(v *AcceptedSkillTransferQuery) { v.Source.TaskRevision = 0 },
		"bad criterion": func(v *AcceptedSkillTransferQuery) { v.Target.CriterionID = "../check" },
		"bad digest":    func(v *AcceptedSkillTransferQuery) { v.PackageDigest = "sha256:" + strings.Repeat("0", 64) },
	} {
		t.Run(name, func(t *testing.T) {
			v := q
			mutate(&v)
			if v.Valid() {
				t.Fatal("invalid selection")
			}
			if got, e := (Service{}).ReadAcceptedSkillTransfer(context.Background(), TaskScope{}, TaskScope{}, v); e == nil || got.HistoricalOnly {
				t.Fatal("invalid request returned observation", e)
			}
		})
	}
}
