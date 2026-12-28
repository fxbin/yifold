//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/domain"
)

// Invoke inside the existing formal sibling after real target acceptance and
// explicit target disable/removal. Its outer oracle retains both Tasks, all
// original histories, Git/index and synthetic provider counts.
func proveAcceptedSkillTransferHistoricalE2E(t *testing.T, source, target app.TaskScope, author app.WorkspaceSkillCandidateSourceReview, reuse app.AcceptedManualSkillReuseReceipt, management func(int, ...string) []byte) {
	t.Helper()
	coord := func(c app.AcceptedTaskCriterion) app.AcceptedSkillTransferTask {
		return app.AcceptedSkillTransferTask{WorkspaceHash: c.WorkspaceHash, TaskID: c.TaskID, TaskRevision: c.TaskRevision, CriterionID: c.CriterionID}
	}
	q := app.AcceptedSkillTransferQuery{Name: author.Name, PackageDigest: author.PackageDigest, Source: coord(author.Source), Target: coord(reuse.Source)}
	expected := app.AcceptedSkillTransferReceipt{HistoricalOnly: true, SameRecordedSkillBytes: true, EffectNotMeasured: true, AdoptionLineageNotProven: true, AuthorHistory: author, TargetReuse: reuse}
	svc := app.Service{}
	check := func() {
		t.Helper()
		got, e := svc.ReadAcceptedSkillTransfer(t.Context(), source, target, q)
		if e != nil || !reflect.DeepEqual(got, expected) {
			t.Fatalf("historical transfer differs from actual earlier source and target witnesses: %v", e)
		}
	}
	args := []string{"skills", "review-accepted-transfer", q.Name, "--expect-package-digest", q.PackageDigest,
		"--source-workspace", source.Workspace, "--source-state-dir", source.StateDir, "--source-workspace-hash", q.Source.WorkspaceHash,
		"--source-task-id", string(q.Source.TaskID), "--source-task-revision", strconv.FormatUint(q.Source.TaskRevision, 10), "--source-criterion-id", q.Source.CriterionID,
		"--target-workspace", target.Workspace, "--target-state-dir", target.StateDir, "--target-workspace-hash", q.Target.WorkspaceHash,
		"--target-task-id", string(q.Target.TaskID), "--target-task-revision", strconv.FormatUint(q.Target.TaskRevision, 10), "--target-criterion-id", q.Target.CriterionID, "--json"}
	check()
	var got app.AcceptedSkillTransferReceipt
	var fields map[string]json.RawMessage
	raw := management(0, args...)
	if json.Unmarshal(raw, &got) != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 6 || bytes.Count(raw, []byte("\n")) != 1 || !reflect.DeepEqual(got, expected) {
		t.Fatal("historical CLI not identical to both actual original witnesses")
	}
	for _, s := range []string{source.Workspace, source.StateDir, target.Workspace, target.StateDir, "e2e-task-fixture", "candidate-skill/", "recipe.txt", "--canonical-"} {
		if strings.Contains(string(raw), s) {
			t.Fatal("leaked private material")
		}
	}
	set := func(flag, value string) []string {
		a := append([]string(nil), args...)
		for i, x := range a {
			if x == flag {
				a[i+1] = value
				return a
			}
		}
		t.Fatal("unknown flag")
		return nil
	}
	for _, p := range [][2]string{{"--source-task-id", domain.NewID("task")}, {"--source-task-revision", strconv.FormatUint(q.Source.TaskRevision+1, 10)}, {"--source-criterion-id", "other-check"},
		{"--target-task-id", domain.NewID("task")}, {"--target-task-revision", strconv.FormatUint(q.Target.TaskRevision+1, 10)}, {"--target-criterion-id", "other-check"},
		{"--expect-package-digest", "sha256:" + strings.Repeat("d", 64)}, {"--source-workspace-hash", "sha256:" + strings.Repeat("e", 64)}, {"--target-workspace-hash", "sha256:" + strings.Repeat("f", 64)},
		{"--source-state-dir", target.StateDir}, {"--target-state-dir", source.StateDir}} {
		management(cli.ExitFailed, set(p[0], p[1])...)
	}
	management(cli.ExitUsage, set("--source-workspace-hash", q.Target.WorkspaceHash)...)
	management(cli.ExitUsage, set("--source-task-id", string(q.Target.TaskID))...)
	check()
	t.Logf("historical same bytes between accepted author %s and accepted target %s: exact original 6 Runs and two original witnesses, no transfer provenance or efficacy", q.Source.TaskID, q.Target.TaskID)
}
