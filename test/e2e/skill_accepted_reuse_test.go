//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// The already-established synthetic loopback provider must actually load the
// explicitly reviewed skill, stop at write and fixed Program Ask, and pass a
// distinct independent Review before the two explicit original acceptance gates.
func TestAcceptedManualSkillReuseHistoricalE2E(t *testing.T) {
	f := newPreparedSkillFixture(t)
	ctx, svc := t.Context(), app.Service{}
	original, opts := f.prepare(t, preparedSkillGoal)
	other, _ := f.prepare(t, preparedSkillGoal+" unrelated unselected task")
	review, err := svc.ReviewPreparedTaskSkillStart(ctx, f.scope, original.ID, opts, preparedSkillName, f.portable)
	if err != nil {
		t.Fatal(err)
	}
	q := app.AcceptedManualSkillReuseQuery{WorkspaceHash: original.WorkspaceHash, TaskID: original.ID, TaskRevision: original.Revision, CriterionID: preparedSkillCriterion, Name: preparedSkillName, PackageDigest: f.portable}
	reject := func(scope app.TaskScope, query app.AcceptedManualSkillReuseQuery) {
		t.Helper()
		out, err := svc.ReadAcceptedManualSkillReuse(ctx, scope, query)
		if err == nil || !reflect.DeepEqual(out, app.AcceptedManualSkillReuseReceipt{}) {
			t.Fatal("unverified selection presented evidence", err, out)
		}
	}
	reject(f.scope, q)
	f.assertNoRuns(t)
	f.provider.mu.Lock()
	f.provider.phase = "selected"
	f.provider.mu.Unlock()
	args := append(append([]string{"task", "start-prepared-with-skill"}, preparedSkillArgs(original.ID, opts, preparedSkillName, f.portable)...), "--expect-review-digest", review.ReviewDigest)
	f.run(t, cli.ExitApproval, args...)
	pending := f.get(t, original.ID)
	q.TaskRevision = pending.Revision
	reject(f.scope, q) // even actual selected load is not yet Task acceptance
	f.approve(t, pending, cli.ExitApproval)
	program := f.get(t, original.ID)
	q.TaskRevision = program.Revision
	reject(f.scope, q)
	f.approve(t, program, 0)
	gate := f.get(t, original.ID)
	q.TaskRevision = gate.Revision
	if gate.Workflow == nil || gate.Workflow.Phase != "waiting_human" || gate.Workflow.Verification == nil || gate.Workflow.Verification.Evaluation.Verdict != contract.VerdictPassed || gate.State != task.Active {
		t.Fatal("expected actual independent acceptance gate")
	}
	reject(f.scope, q)
	num := func(v uint64) string { return strconv.FormatUint(v, 10) }
	f.run(t, 0, "workflow", "approve", gate.Workflow.WorkflowID, "accept", "--seq", num(gate.Workflow.Sequence), "--reason", "independent fixed Program and Review accepted")
	approved := f.get(t, original.ID)
	q.TaskRevision = approved.Revision
	reject(f.scope, q) // original workflow approval by itself is not Task acceptance
	f.run(t, 0, "task", "complete", string(original.ID), "--revision", num(approved.Revision), "--run", string(gate.Workflow.Verification.ReviewRunID))
	complete := f.get(t, original.ID)
	q.TaskRevision = complete.Revision
	if complete.State != task.Completed || complete.Completion == nil || complete.Workflow == nil || !complete.Workflow.Finished || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("missing independent actual completed source")
	}
	report := complete.Workflow.Verification
	source, _, err := svc.ReadAcceptedTaskCriterion(ctx, f.scope, complete.ID, complete.Revision, preparedSkillCriterion)
	if err != nil {
		t.Fatal(err)
	}
	histories := map[domain.RunID][]domain.Event{}
	for _, id := range []domain.RunID{report.WorkerRunID, report.ProgramRunID, report.ReviewRunID} {
		observed, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, id, true)
		if err != nil || observed.Projection.State != domain.RunCompleted {
			t.Fatal("original recorded Run missing", err)
		}
		histories[id] = observed.Events
	}
	var succeeded, appended domain.Event
	for _, e := range histories[report.WorkerRunID] {
		if e.Type != domain.EventOperationSucceeded || e.OperationID == nil {
			continue
		}
		var result struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(e.Payload, &result) != nil || result.ToolName != "skill" {
			continue
		}
		var content contract.SkillContent
		if succeeded.Seq != 0 || !result.Result.OK || json.Unmarshal(result.Result.Data, &content) != nil || content.Name != preparedSkillName || content.SHA256 != review.SkillSHA256 {
			t.Fatal("original unique skill load differs")
		}
		succeeded = e
	}
	for _, e := range histories[report.WorkerRunID] {
		if e.Type == domain.EventToolResultAppended && e.OperationID != nil && succeeded.OperationID != nil && *e.OperationID == *succeeded.OperationID {
			if appended.Seq != 0 {
				t.Fatal("duplicate original load appended")
			}
			appended = e
		}
	}
	if succeeded.Seq == 0 || appended.Seq <= succeeded.Seq {
		t.Fatal("original load evidence not independently observed")
	}
	programDigest := ""
	for _, entry := range report.Coverage.Entries {
		if entry.ObjectID == "program" && entry.Status == contract.CoverageCompleted && entry.EvidenceRef != nil {
			programDigest = entry.EvidenceRef.SHA256
		}
	}
	if !contract.ValidEvidenceDigest(programDigest) {
		t.Fatal("original Program ref missing")
	}
	read := func(scope app.TaskScope) app.AcceptedManualSkillReuseReceipt {
		t.Helper()
		got, err := svc.ReadAcceptedManualSkillReuse(ctx, scope, q)
		if err != nil || !got.HistoricalOnly || !got.EffectNotMeasured || got.Source != source || string(got.WorkflowID) != complete.Workflow.WorkflowID || got.WorkflowSequence != complete.Workflow.Sequence ||
			got.Name != preparedSkillName || got.PackageDigest != f.portable || got.PackageBytes != int64(len(f.originalBody)) || got.SkillSHA256 != review.SkillSHA256 || got.ContentDigest != review.ContentDigest || got.SourceDigest != review.SourceDigest ||
			got.WorkerRunID != report.WorkerRunID || got.ProgramRunID != report.ProgramRunID || got.ProgramEvidenceSHA256 != programDigest || !reflect.DeepEqual(got.CheckIDs, []string{preparedSkillCriterion}) ||
			succeeded.OperationID == nil || got.LoadOperationID != *succeeded.OperationID || got.LoadSucceededSequence != succeeded.Seq || got.LoadSucceededEventHash != succeeded.EventHash || got.LoadAppendedSequence != appended.Seq || got.LoadAppendedEventHash != appended.EventHash {
			t.Fatalf("historical accepted reuse mismatch: %+v %v", got, err)
		}
		raw, err := json.Marshal(got)
		if err != nil || strings.Contains(string(raw), f.workspace) || strings.Contains(string(raw), f.answer) || strings.Contains(string(raw), "Exact selected rule") || strings.Contains(string(raw), "e2e-task-fixture") {
			t.Fatal("historical receipt leaked raw source, private data or path", err)
		}
		return got
	}
	first := read(f.scope)
	// The public CLI must be the same authoritative historical receipt. Invoke
	// the actual compiled executable directly (taskCLI.command would append a
	// current-config flag that this intentionally offline command forbids).
	cliRead := func(query app.AcceptedManualSkillReuseQuery, want int, route ...string) app.AcceptedManualSkillReuseReceipt {
		t.Helper()
		args := []string{"skills", "review-accepted-reuse", query.Name, "--workspace", f.workspace, "--state-dir", f.state, "--expect-workspace-hash", query.WorkspaceHash, "--expect-package-digest", query.PackageDigest, "--task-id", string(query.TaskID), "--task-revision", num(query.TaskRevision), "--criterion-id", query.CriterionID, "--json"}
		if len(route) == 1 {
			args[1] = route[0]
		}
		command := exec.CommandContext(ctx, f.binary, args...)
		command.Dir = f.workspace
		command.Env = []string{"HOME=" + f.home, "USERPROFILE=" + f.home, "XDG_CONFIG_HOME=" + filepath.Join(f.home, "config"), "XDG_STATE_HOME=" + filepath.Join(f.home, "state"), "PATH=/usr/bin:/bin", "LC_ALL=C", "AGENT_BASE_URL=invalid-current-provider", "AGENT_API_KEY_ENV=UNRELATED_NOT_SET"}
		var stderr bytes.Buffer
		command.Stderr = &stderr
		output, err := command.Output()
		var exit *exec.ExitError
		code := 0
		if err != nil {
			if !errors.As(err, &exit) {
				t.Fatal(err)
			}
			code = exit.ExitCode()
		}
		if code != want {
			t.Fatalf("historical CLI exit=%d want=%d stderr=%q", code, want, stderr.String())
		}
		if want != 0 {
			if len(output) != 0 || strings.Contains(stderr.String(), f.workspace) || strings.Contains(stderr.String(), f.home) {
				t.Fatal("failed CLI leaked evidence or path")
			}
			return app.AcceptedManualSkillReuseReceipt{}
		}
		var got app.AcceptedManualSkillReuseReceipt
		if stderr.Len() != 0 || bytes.Count(output, []byte("\n")) != 1 || !bytes.HasSuffix(output, []byte("\n")) || json.Unmarshal(output, &got) != nil || !reflect.DeepEqual(got, first) {
			t.Fatalf("actual CLI NDJSON differs from historical App proof: %q", output)
		}
		return got
	}
	cliRead(q, cli.ExitOK)
	cliRead(q, cli.ExitFailed, "review-accepted-reference-reuse")
	if got, err := svc.ReadAcceptedManualReferenceSkillReuse(ctx, f.scope, q); err == nil || !reflect.DeepEqual(got, app.AcceptedReferenceSkillReuseReceipt{}) {
		t.Fatal("single-document proof accepted by reference mode")
	}
	for _, change := range []func(*app.AcceptedManualSkillReuseQuery){
		func(q *app.AcceptedManualSkillReuseQuery) { q.WorkspaceHash = "sha256:" + strings.Repeat("a", 64) },
		func(q *app.AcceptedManualSkillReuseQuery) { q.TaskID = other.ID; q.TaskRevision = other.Revision },
		func(q *app.AcceptedManualSkillReuseQuery) { q.TaskRevision-- },
		func(q *app.AcceptedManualSkillReuseQuery) { q.CriterionID = "other-criterion" },
		func(q *app.AcceptedManualSkillReuseQuery) { q.Name = preparedSkillDecoy },
		func(q *app.AcceptedManualSkillReuseQuery) { q.PackageDigest = "sha256:" + strings.Repeat("b", 64) },
	} {
		bad := q
		change(&bad)
		reject(f.scope, bad)
		cliRead(bad, cli.ExitFailed)
	}
	wrongScope := f.scope
	wrongScope.StateDir = t.TempDir()
	if p, err := filepath.EvalSymlinks(wrongScope.StateDir); err == nil {
		wrongScope.StateDir = p
	}
	reject(wrongScope, q)
	// Explicitly disable the actual original local fixture package. Historical
	// fact is unchanged even when the current package becomes unavailable or altered.
	selection := app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: 1, PackageBytes: int64(len(f.originalBody))}
	if _, err := svc.DisableWorkspaceSkillCandidate(ctx, f.workspace, selection); err != nil {
		t.Fatal(err)
	}
	if got := read(f.scope); !reflect.DeepEqual(first, got) {
		t.Fatal("disabling current skill rewrote history")
	}
	cliRead(q, cli.ExitOK)
	if err := os.RemoveAll(filepath.Dir(f.installed)); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.Dir(f.source)); err != nil {
		t.Fatal(err)
	}
	if got := read(f.scope); !reflect.DeepEqual(first, got) {
		t.Fatal("missing current package rewrote history")
	}
	cliRead(q, cli.ExitOK)
	if _, err := os.Lstat(filepath.Dir(f.installed)); !os.IsNotExist(err) {
		t.Fatal("historical observation recreated package")
	}
	if !reflect.DeepEqual(f.get(t, original.ID), complete) || !reflect.DeepEqual(f.get(t, other.ID), other) || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("historical query changed Task/other or called provider")
	}
	for id, events := range histories {
		after, err := svc.Inspect(ctx, f.workspace, f.state, f.scope.Config, id, true)
		if err != nil || !reflect.DeepEqual(after.Events, events) {
			t.Fatal("historical observation changed original Journal", err)
		}
	}
	// History is not tied to today's configuration or provider. After all
	// existing task commands finish, poison only this isolated fixture config.
	invalidCurrentConfig := []byte("invalid_current_config: [\n")
	if err := os.WriteFile(f.config, invalidCurrentConfig, 0600); err != nil {
		t.Fatal(err)
	}
	cliRead(q, cli.ExitOK)
	if raw, err := os.ReadFile(f.config); err != nil || !bytes.Equal(raw, invalidCurrentConfig) {
		t.Fatal("historical CLI rewrote current config", err)
	}
	if err := os.Remove(f.config); err != nil {
		t.Fatal(err)
	}
	cliRead(q, cli.ExitOK)
	if _, err := os.Lstat(f.config); !os.IsNotExist(err) {
		t.Fatal("historical CLI recreated current config")
	}
	if _, err := os.Lstat(filepath.Dir(f.installed)); !os.IsNotExist(err) || !reflect.DeepEqual(f.provider.counts(), map[string]int{"worker": 3, "review": 2}) {
		t.Fatal("historical CLI recreated package or called provider", err)
	}
	t.Logf("accepted reuse exact historical load op=%s succeeded=%d appended=%d independent program/review passed, original package disabled and absent; no new physical model calls or writes, no causal effect claim", first.LoadOperationID, first.LoadSucceededSequence, first.LoadAppendedSequence)
}
