//go:build e2e && (darwin || linux)

package e2e_test

import (
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
)

func TestB102AcceptedHistoricalReferenceReuseActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, func(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
		proveB99ReferenceTransferWith(t, f, scope, proof, home, bodies, func(t *testing.T, x referenceTransferTarget) {
			provePreparedReferenceSkillWithDelivery(t, x, true, proveB102AcceptedHistoricalReferenceReuse)
		})
	})
}

func proveB102AcceptedHistoricalReferenceReuse(t *testing.T, x referenceTransferTarget, scope app.TaskScope, final app.TaskView, cp string) {
	t.Helper()
	args := []string{x.proof.Name, "--workspace", x.workspace, "--state-dir", x.state, "--expect-workspace-hash", final.WorkspaceHash, "--expect-package-digest", x.proof.PackageDigest, "--task-id", string(final.ID), "--task-revision", strconv.FormatUint(final.Revision, 10), "--criterion-id", preparedSkillCriterion, "--json"}
	x.run(cli.ExitFailed, append([]string{"skills", "review-accepted-reuse"}, args...)...)
	t.Log("original accepted schema11 Task remains refused by the legacy single-document route")
	q := app.AcceptedManualSkillReuseQuery{Name: x.proof.Name, WorkspaceHash: final.WorkspaceHash, PackageDigest: x.proof.PackageDigest, TaskID: final.ID, TaskRevision: final.Revision, CriterionID: preparedSkillCriterion}
	svc := app.Service{}
	ids := []domain.RunID{final.Workflow.Verification.WorkerRunID, final.Workflow.Verification.ProgramRunID, final.Workflow.Verification.ReviewRunID}
	before := make([]app.InspectResult, len(ids))
	for i, id := range ids {
		v, e := svc.Inspect(t.Context(), scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil {
			t.Fatal(e)
		}
		before[i] = v
	}
	command := append([]string{"skills", "review-accepted-reference-reuse"}, args...)
	cold := func() app.AcceptedReferenceSkillReuseReceipt {
		t.Helper()
		return twoRoundJSON[app.AcceptedReferenceSkillReuseReceipt](t, x.run(0, command...))
	}
	got := cold()
	if !got.HistoricalOnly || !got.EffectNotMeasured || got.Source.TaskID != q.TaskID || got.Source.TaskRevision != q.TaskRevision || got.Source.CriterionID != q.CriterionID || got.Source.WorkspaceHash != q.WorkspaceHash ||
		got.Name != q.Name || got.PackageDigest != q.PackageDigest || got.PackageBytes != x.proof.PackageBytes || got.WorkerRunID != ids[0] || got.ProgramRunID != ids[1] || got.Source.ReviewRunID != string(ids[2]) || !reflect.DeepEqual(got.CheckIDs, []string{preparedSkillCriterion}) || got.Main.File.Path != "SKILL.md" || got.Main.File.SHA256 != x.proof.Files[0].SHA256 || got.Main.File.Bytes != x.proof.Files[0].Bytes || got.Reference.File.Path != x.proof.Files[1].Path || got.Reference.File.SHA256 != x.proof.Files[1].SHA256 || got.Reference.File.Bytes != x.proof.Files[1].Bytes || got.Main.OperationID == got.Reference.OperationID || got.Main.AppendedSequence >= got.Reference.ProposedSequence {
		t.Fatal("wrong two-document original proof")
	}
	for _, w := range []app.AcceptedHistoricalSkillFileRead{got.Main, got.Reference} {
		for _, pair := range []struct {
			seq  uint64
			hash string
		}{{w.ProposedSequence, w.ProposedEventHash}, {w.StartedSequence, w.StartedEventHash}, {w.SucceededSequence, w.SucceededEventHash}, {w.AppendedSequence, w.AppendedEventHash}} {
			found := false
			for _, e := range before[0].Events {
				if e.Seq == pair.seq && e.EventHash == pair.hash && e.OperationID != nil && *e.OperationID == w.OperationID {
					found = true
				}
			}
			if !found {
				t.Fatal("read witness not in original Worker", pair.seq)
			}
		}
	}
	direct, e := svc.ReadAcceptedManualReferenceSkillReuse(t.Context(), scope, q)
	if e != nil || !reflect.DeepEqual(direct, got) {
		t.Fatal("direct cold read not exact", e)
	}
	for _, change := range []struct{ flag, value string }{{"--expect-package-digest", "sha256:" + strings.Repeat("f", 64)}, {"--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64)}, {"--task-revision", strconv.FormatUint(final.Revision+1, 10)}, {"--criterion-id", "unrelated-criterion"}, {"--task-id", string(x.proof.Source.TaskID)}} {
		bad := append([]string(nil), command...)
		for i, v := range bad {
			if v == change.flag {
				bad[i+1] = change.value
				break
			}
		}
		x.run(cli.ExitFailed, bad...)
	}
	x.run(cli.ExitUsage, append(command, "--config", cp)...)
	alias := filepath.Join(x.home, "original-state-alias")
	if e = os.Symlink(x.state, alias); e != nil {
		t.Fatal(e)
	}
	badAlias := append([]string(nil), command...)
	for i, v := range badAlias {
		if v == "--state-dir" {
			badAlias[i+1] = alias
			break
		}
	}
	x.run(cli.ExitFailed, badAlias...)
	if e = os.Remove(alias); e != nil {
		t.Fatal(e)
	}
	caseAlias := strings.Replace(x.state, "/private/tmp/", "/private/TMP/", 1)
	if caseAlias != x.state {
		actual, ae := os.Stat(x.state)
		alternate, be := os.Stat(caseAlias)
		if ae == nil && be == nil && os.SameFile(actual, alternate) {
			t.Log("actual same-inode differently cased state ancestor")
			badCase := append([]string(nil), command...)
			for i, v := range badCase {
				if v == "--state-dir" {
					badCase[i+1] = caseAlias
					break
				}
			}
			x.run(cli.ExitFailed, badCase...)
		}
	}

	x.run(0, "skills", "disable-reviewed", q.Name, "--workspace", x.workspace, "--expect-workspace-hash", q.WorkspaceHash, "--expect-package-digest", q.PackageDigest, "--package-files", "2", "--package-bytes", strconv.FormatInt(x.proof.PackageBytes, 10), "--json")
	if !reflect.DeepEqual(cold(), got) {
		t.Fatal("disable changed exact historical proof")
	}
	x.run(0, "skills", "remove", q.Name, "--workspace", x.workspace, "--scope", "workspace", "--json")
	if _, e = os.Lstat(filepath.Join(x.workspace, ".agent", "skills", q.Name)); !os.IsNotExist(e) {
		t.Fatal("exact isolated package still present", e)
	}
	if e = os.Remove(cp); e != nil {
		t.Fatal(e)
	}
	if !reflect.DeepEqual(cold(), got) {
		t.Fatal("package/config removal changed exact historical proof")
	}
	x.run(cli.ExitFailed, append([]string{"skills", "review-accepted-reuse"}, args...)...)
	for i, id := range ids {
		after, e := svc.Inspect(t.Context(), scope.Workspace, scope.StateDir, scope.Config, id, true)
		if e != nil || !reflect.DeepEqual(after.Events, before[i].Events) {
			t.Fatal("original Run changed", e)
		}
	}
	fresh, e := svc.GetTask(t.Context(), scope, final.ID)
	if e != nil || !reflect.DeepEqual(fresh, final) {
		t.Fatal("original Task changed", e)
	}
	t.Log("original selected main+reference append witnesses match actual Worker; exact original Task/three Journals unchanged after explicit disabled/removal and no-current-config cold proof")
}
