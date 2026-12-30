//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func TestB418FailedReferenceSkillHistoricalActualE2E(t *testing.T) {
	proveB97AcceptedReferenceCandidateActual(t, func(t *testing.T, f taskCLI, scope app.TaskScope, proof app.WorkspaceSkillReferenceSourceReview, home string, bodies []string) {
		proveB99ReferenceTransferWith(t, f, scope, proof, home, bodies, func(t *testing.T, x referenceTransferTarget) {
			provePreparedReferenceSkillWithOutcome(t, x, false, proveB418ReferenceFailure)
		})
	})
}

type b418FilePin struct {
	info  os.FileInfo
	bytes []byte
}

func b418Pin(t *testing.T, path string) b418FilePin {
	t.Helper()
	i, e := os.Lstat(path)
	if e != nil || !i.Mode().IsRegular() {
		t.Fatal("missing original physical file", e)
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	return b418FilePin{i, b}
}
func b418SamePin(t *testing.T, path string, p b418FilePin) {
	t.Helper()
	q := b418Pin(t, path)
	if !os.SameFile(p.info, q.info) || p.info.Mode() != q.info.Mode() || p.info.ModTime() != q.info.ModTime() || !bytes.Equal(p.bytes, q.bytes) {
		t.Fatal("original physical bytes changed", filepath.Base(path))
	}
}

func proveB418ReferenceFailure(t *testing.T, x referenceTransferTarget, scope app.TaskScope, failed app.TaskView, cp string, wa, pa app.WorkflowApprovalView) {
	t.Helper()
	ctx := t.Context()
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("cold proof assembled Provider")
		return nil, errors.New("provider refused")
	}}
	w := failed.Workflow
	if failed.State != task.Active || failed.Completion != nil || failed.WorkflowBinding == nil || !failed.WorkflowBinding.Attached || failed.Revision != failed.WorkflowBinding.AuthorizedRevision+2 ||
		w == nil || !w.ReviewedManualReferenceSkillSelectedV1 || w.ReviewedManualSkillSelectedV1 || !w.Finished || w.FinishState != workflow.RunStateFailed || w.ResumeIndex != 1 || w.PendingApproval != nil || w.PendingReconcile != nil ||
		len(w.Steps) != 4 || w.Steps[0].State != "succeeded" || w.Steps[0].RunID != wa.RunID || len(w.Steps[0].Attempts) != 1 || w.Steps[0].Attempts[0].Terminal == nil ||
		w.Steps[1].State != "failed" || w.Steps[1].RunID != pa.RunID || len(w.Steps[1].Attempts) != 1 || w.Steps[1].Attempts[0].Terminal == nil ||
		w.Steps[2].State != "pending" || w.Steps[2].RunID != "" || len(w.Steps[2].Attempts) != 0 || w.Steps[3].State != "pending" || len(w.Steps[3].Attempts) != 0 ||
		w.Verification == nil || w.Verification.WorkerRunID != wa.RunID || w.Verification.ProgramRunID != pa.RunID || w.Verification.ReviewRunID != "" || w.Verification.Evaluation.Verdict != contract.VerdictFailed ||
		w.Verification.Evaluation.AcceptanceDigest != failed.Definition.AcceptanceDigest || len(w.Verification.Findings.Confirmed) != 1 || wa.RunID == pa.RunID {
		t.Fatal("fixture not exact original unaccepted failed reference Task")
	}
	finding := w.Verification.Findings.Confirmed[0]
	if finding.Category != "program_check_failed" || finding.CriterionID != preparedSkillCriterion || finding.TargetID != string(wa.RunID) || finding.Status != contract.FindingConfirmed || len(finding.EvidenceRefs) != 1 {
		t.Fatal("original required failed check absent")
	}
	stateRoot := filepath.Join(scope.StateDir, "workspaces", failed.WorkspaceHash)
	ws, e := workflowsqlite.OpenReadOnly(filepath.Join(stateRoot, "workflow.db"))
	if e != nil {
		t.Fatal(e)
	}
	chain, e := ws.Load(ctx, workflow.ID(w.WorkflowID))
	if ce := ws.Close(); e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	if len(chain) == 0 || chain[0].SchemaVersion != workflow.ManualSkillReferenceStartIntentEventSchemaV1 {
		t.Fatal("actual schema11 original absent")
	}
	snap, e := workflow.Project(chain)
	if e != nil || snap.ManualSkillStartIntent == nil || !snap.ManualSkillStartIntent.HasReference() || snap.LastSeq != w.Sequence ||
		snap.ManualSkillStartIntent.Name != x.proof.Name || snap.ManualSkillStartIntent.PackageDigest != x.proof.PackageDigest || snap.ManualSkillStartIntent.ReferenceSHA256 != x.proof.Files[1].SHA256 ||
		snap.ManualSkillStartIntent.PreparedRevision != failed.WorkflowBinding.AuthorizedRevision+1 {
		t.Fatal("schema11 identity mismatch", e)
	}
	intent := snap.ManualSkillStartIntent
	worker, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, wa.RunID, true)
	if e != nil || worker.Projection.State != domain.RunCompleted || len(worker.Events) == 0 {
		t.Fatal("original Worker history absent", e)
	}
	program, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, pa.RunID, true)
	if e != nil || program.Projection.State != domain.RunCompleted || program.Projection.VerificationSucceeded || len(program.Events) == 0 {
		t.Fatal("original Program history absent", e)
	}
	matchedFormalGrant(t, worker.Events, wa.OperationID, wa.Fingerprint, false, "verify-answer")
	matchedFormalGrantTerminal(t, program.Events, pa.OperationID, pa.Fingerprint, true, "verify-answer", domain.EventOperationFailed)
	var reads [2]app.AcceptedHistoricalSkillFileRead
	var loadResult [2]contract.ToolResult
	for _, ev := range worker.Events {
		if ev.Type != domain.EventOperationSucceeded {
			continue
		}
		var payload struct {
			ToolName string              `json:"tool_name"`
			Result   contract.ToolResult `json:"result"`
		}
		if json.Unmarshal(ev.Payload, &payload) != nil || !payload.Result.OK || payload.Result.Truncated || ev.OperationID == nil {
			t.Fatal("wrong successful Worker result")
		}
		if payload.ToolName != "skill" {
			if payload.ToolName != "apply_patch" || *ev.OperationID != wa.OperationID {
				t.Fatal("unexpected worker effect")
			}
			continue
		}
		var r skills.SkillResourceContent
		if json.Unmarshal(payload.Result.Data, &r) != nil || r.Name != x.proof.Name {
			t.Fatal("bad archived skill result")
		}
		index := 0
		if r.File != "" {
			index = 1
			if r.File != x.proof.Files[1].Path || r.SHA256 != x.proof.Files[1].SHA256 || r.Content != x.bodies[1] {
				t.Fatal("wrong archived reference")
			}
		} else {
			var c contract.SkillContent
			if json.Unmarshal(payload.Result.Data, &c) != nil || c.Name != x.proof.Name || c.SHA256 != x.proof.Files[0].SHA256 || len(c.Resources) != 2 {
				t.Fatal("wrong archived main")
			}
			dg, e := skills.ReviewedManualReferenceContentDigest(c)
			if e != nil || dg != intent.ContentDigest || c.SourceDigest != intent.SourceDigest {
				t.Fatal("main original content identity mismatch", e)
			}
			pkg, e := skills.ReviewedReferenceSkillDescriptorDigest(c.Name, c.Resources[0], c.Resources[1])
			if e != nil || pkg != intent.PackageDigest {
				t.Fatal("two-document package identity mismatch", e)
			}
		}
		if reads[index].OperationID != "" {
			t.Fatal("duplicate archived read")
		}
		f := x.proof.Files[index]
		reads[index] = app.AcceptedHistoricalSkillFileRead{File: contract.SkillResource{Path: f.Path, Bytes: f.Bytes, SHA256: f.SHA256}, OperationID: *ev.OperationID, SucceededSequence: ev.Seq, SucceededEventHash: ev.EventHash}
		loadResult[index] = payload.Result
	}
	for i := range reads {
		read := &reads[i]
		if read.OperationID == "" {
			t.Fatal("missing original document read")
		}
		for _, ev := range worker.Events {
			if ev.OperationID == nil || *ev.OperationID != read.OperationID {
				continue
			}
			switch ev.Type {
			case domain.EventToolCallProposed:
				var p struct {
					ToolName  string                      `json:"tool_name"`
					Arguments struct{ Name, File string } `json:"arguments"`
				}
				wantFile := ""
				if i == 1 {
					wantFile = read.File.Path
				}
				if read.ProposedSequence != 0 || json.Unmarshal(ev.Payload, &p) != nil || p.ToolName != "skill" || p.Arguments.Name != x.proof.Name || p.Arguments.File != wantFile {
					t.Fatal("wrong document proposal")
				}
				read.ProposedSequence, read.ProposedEventHash = ev.Seq, ev.EventHash
			case domain.EventOperationStarted:
				if read.StartedSequence != 0 {
					t.Fatal("duplicate original start")
				}
				read.StartedSequence, read.StartedEventHash = ev.Seq, ev.EventHash
			case domain.EventToolResultAppended:
				var actual contract.ToolResult
				if read.AppendedSequence != 0 || json.Unmarshal(ev.Payload, &actual) != nil || !reflect.DeepEqual(actual, loadResult[i]) {
					t.Fatal("missing exact appended original document")
				}
				read.AppendedSequence, read.AppendedEventHash = ev.Seq, ev.EventHash
			}
		}
		if !(read.ProposedSequence > 0 && read.ProposedSequence < read.StartedSequence && read.StartedSequence < read.SucceededSequence && read.SucceededSequence < read.AppendedSequence) {
			t.Fatal("original witness chronology")
		}
	}
	if reads[0].OperationID == reads[1].OperationID || reads[0].AppendedSequence >= reads[1].ProposedSequence {
		t.Fatal("not distinct ordered original documents")
	}
	var terminal domain.Event
	failureSHA := ""
	pStarts, pFails, pFinishes, pGrants := 0, 0, 0, 0
	for _, ev := range program.Events {
		switch ev.Type {
		case domain.EventModelRequestStarted, domain.EventModelRequestFailed, domain.EventOperationSucceeded, domain.EventOperationCancelled, domain.EventOperationReconciled, domain.EventApprovalDenied, domain.EventApprovalGrantedBoundedV1:
			t.Fatal("unexpected model or unconfirmed Program")
		case domain.EventApprovalGranted:
			pGrants++
		case domain.EventOperationStarted:
			pStarts++
		case domain.EventOperationFailed:
			var outcome struct {
				ToolName  string              `json:"tool_name"`
				Result    contract.ToolResult `json:"result"`
				ResultRef *contract.Ref       `json:"result_ref"`
			}
			var exit learnExecResult
			if terminal.Seq != 0 || ev.OperationID == nil || *ev.OperationID != pa.OperationID || json.Unmarshal(ev.Payload, &outcome) != nil || outcome.ToolName != "exec_command" || outcome.Result.OK || outcome.Result.Code != "nonzero_exit" || outcome.Result.Truncated ||
				json.Unmarshal(outcome.Result.Data, &exit) != nil || exit.ExitCode != 19 || exit.OutputCapped || exit.Stdout != "" || exit.Stderr != "B418_FIXED_REFERENCE_REJECTED\n" || !reflect.DeepEqual(exit.Argv, []string{"./verify-answer"}) || outcome.ResultRef == nil || outcome.ResultRef.SHA256 != finding.EvidenceRefs[0].SHA256 {
				t.Fatal("not actual exact exit19")
			}
			raw, e := (&artifact.Store{Root: filepath.Join(stateRoot, "artifacts")}).Open(*outcome.ResultRef)
			var saved contract.ToolResult
			if e != nil || json.Unmarshal(raw, &saved) != nil || !reflect.DeepEqual(saved, outcome.Result) {
				t.Fatal("original failed result artifact differs", e)
			}
			terminal, failureSHA = ev, outcome.ResultRef.SHA256
			pFails++
		case domain.EventVerificationFinished:
			var fin domain.VerificationFinishedPayload
			if json.Unmarshal(ev.Payload, &fin) != nil || fin.OK || fin.VerificationID == "" || fin.ResultFingerprint == "" {
				t.Fatal("not actual failed verification")
			}
			pFinishes++
		}
	}
	if pStarts != 1 || pFails != 1 || pFinishes != 1 || pGrants != 1 {
		t.Fatal("wrong Program event counts")
	}
	wt, pt := worker.Events[len(worker.Events)-1], program.Events[len(program.Events)-1]
	if wt.Type != domain.EventRunCompleted || pt.Type != domain.EventRunCompleted {
		t.Fatal("original terminal events missing")
	}
	q := app.FailedManualSkillReuseQuery{WorkspaceHash: failed.WorkspaceHash, TaskID: failed.ID, TaskRevision: failed.Revision, CriterionID: preparedSkillCriterion, Name: x.proof.Name, PackageDigest: x.proof.PackageDigest}
	want := app.FailedManualSkillReuseReceipt{HistoricalOnly: true, ReviewOnly: true, TaskNotAccepted: true, IndependentReviewNotStarted: true, EffectNotMeasured: true, CurrentCompatibilityNotVerified: true, CausalUnfitnessNotEstablished: true,
		WorkspaceHash: q.WorkspaceHash, TaskID: q.TaskID, TaskRevision: q.TaskRevision, CriterionID: q.CriterionID, AcceptanceDigest: failed.Definition.AcceptanceDigest, WorkflowID: w.WorkflowID, WorkflowSequence: w.Sequence,
		Name: q.Name, PackageDigest: q.PackageDigest, PackageBytes: x.proof.PackageBytes, SkillSHA256: intent.SkillSHA256, ContentDigest: intent.ContentDigest, SourceDigest: intent.SourceDigest,
		WorkerRunID: wa.RunID, ProgramRunID: pa.RunID, WorkerTerminalSequence: wt.Seq, WorkerTerminalEventHash: wt.EventHash, ProgramTerminalSequence: pt.Seq, ProgramTerminalEventHash: pt.EventHash,
		LoadOperationID: reads[0].OperationID, LoadSucceededSequence: reads[0].SucceededSequence, LoadSucceededEventHash: reads[0].SucceededEventHash, LoadAppendedSequence: reads[0].AppendedSequence, LoadAppendedEventHash: reads[0].AppendedEventHash,
		FailedCheckID: q.CriterionID, FindingID: finding.ID, FailedOperationID: *terminal.OperationID, FailedSequence: terminal.Seq, FailedEventHash: terminal.EventHash, FailedResultSHA256: failureSHA, ExitCode: 19}
	pins := map[string]b418FilePin{}
	for _, name := range []string{"tasks.db", "workflow.db", "runs.db"} {
		p := filepath.Join(stateRoot, name)
		pins[p] = b418Pin(t, p)
	}
	checkUnchanged := func() {
		t.Helper()
		fresh, e := svc.GetTask(ctx, scope, failed.ID)
		if e != nil || !reflect.DeepEqual(fresh, failed) {
			t.Fatal("original Task changed", e)
		}
		for _, prior := range []app.InspectResult{worker, program} {
			now, e := svc.Inspect(ctx, scope.Workspace, scope.StateDir, scope.Config, prior.Projection.ID, true)
			if e != nil || !reflect.DeepEqual(now.Events, prior.Events) {
				t.Fatal("original Run changed", e)
			}
		}
		for p, pin := range pins {
			b418SamePin(t, p, pin)
		}
	}
	oldRead, e := svc.ReadFailedManualSkillReuse(ctx, scope, q)
	if !errors.Is(e, app.ErrTaskUnverified) || !reflect.DeepEqual(oldRead, app.FailedManualSkillReuseReceipt{}) {
		t.Fatal("legacy single route must refuse the independently evidenced two-document failure", e)
	}
	checkUnchanged()
	t.Logf("actual isolated schema11 original failure independently proved: main append=%d reference append=%d program exit=%d, original two Run terminal histories and Task unchanged", reads[0].AppendedSequence, reads[1].AppendedSequence, want.ExitCode)
	proof := func() app.FailedReferenceSkillReuseReceipt {
		t.Helper()
		got, e := svc.ReadFailedManualReferenceSkillReuse(ctx, scope, q)
		if e != nil || !reflect.DeepEqual(got.FailedManualSkillReuseReceipt, want) || !reflect.DeepEqual(got.Main, reads[0]) || !reflect.DeepEqual(got.Reference, reads[1]) {
			t.Fatal("exact new cold receipt mismatch", e)
		}
		raw, e := json.Marshal(got)
		if e != nil {
			t.Fatal(e)
		}
		for _, private := range []string{x.bodies[0], x.bodies[1], scope.Workspace, scope.StateDir, cp, "B418_FIXED_REFERENCE_REJECTED", "./verify-answer"} {
			if private != "" && strings.Contains(string(raw), private) {
				t.Fatal("cold receipt leaked raw/private material")
			}
		}
		checkUnchanged()
		return got
	}
	first := proof()
	for _, change := range []func(*app.FailedManualSkillReuseQuery){
		func(q *app.FailedManualSkillReuseQuery) { q.TaskRevision++ },
		func(q *app.FailedManualSkillReuseQuery) { q.CriterionID = "unrelated" },
		func(q *app.FailedManualSkillReuseQuery) { q.PackageDigest = "sha256:" + strings.Repeat("f", 64) },
		func(q *app.FailedManualSkillReuseQuery) { q.TaskID = app.TaskID(domain.NewID("task")) },
	} {
		bad := q
		change(&bad)
		got, e := svc.ReadFailedManualReferenceSkillReuse(ctx, scope, bad)
		if !errors.Is(e, app.ErrTaskUnverified) || !reflect.DeepEqual(got, app.FailedReferenceSkillReuseReceipt{}) {
			t.Fatal("invalid query emitted proof", e)
		}
	}
	// Physically hide only the fixture-owned exact package/config and restore
	// both by defer; this proves no current resource or provider load is needed.
	pkg := filepath.Join(scope.Workspace, ".agent", "skills", q.Name)
	retained := filepath.Join(t.TempDir(), "retained-package")
	if e := os.Rename(pkg, retained); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.Rename(retained, pkg); e != nil {
			t.Error(e)
		}
	}()
	configRetained := filepath.Join(x.home, "b418-retained-config.yaml")
	if e := os.Rename(cp, configRetained); e != nil {
		t.Fatal(e)
	}
	defer func() {
		if e := os.Rename(configRetained, cp); e != nil {
			t.Error(e)
		}
	}()
	if _, e := os.Lstat(pkg); !os.IsNotExist(e) {
		t.Fatal("fixture package not absent")
	}
	if _, e := os.Lstat(cp); !os.IsNotExist(e) {
		t.Fatal("fixture config not absent")
	}
	if got := proof(); !reflect.DeepEqual(got, first) {
		t.Fatal("current package/config absence changed historical proof")
	}
	checkUnchanged()
	t.Log("new exact dual-document reference failure history read, no authority or current package")
	// Only now exercise the actual built binary through the credential-free
	// existing isolated skills runner. App evidence above remains independent.
	args := []string{q.Name, "--workspace", scope.Workspace, "--state-dir", scope.StateDir, "--expect-workspace-hash", q.WorkspaceHash, "--expect-package-digest", q.PackageDigest, "--task-id", string(q.TaskID), "--task-revision", strconv.FormatUint(q.TaskRevision, 10), "--criterion-id", q.CriterionID}
	command := append([]string{"skills", "review-failed-reference-reuse"}, args...)
	raw := x.run(0, append(append([]string{}, command...), "--json")...)
	var got app.FailedReferenceSkillReuseReceipt
	wantJSON, e := json.Marshal(first)
	if e != nil || json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, first) || !bytes.Equal(bytes.TrimSpace(raw), wantJSON) || bytes.Count(raw, []byte("\n")) != 1 {
		t.Fatal("wire JSON receipt differs from the exact proven App receipt")
	}
	text := string(x.run(0, command...))
	for _, part := range []string{first.PackageDigest, first.Main.File.Path, first.Reference.File.Path, first.Main.File.SHA256, first.Reference.File.SHA256, string(first.WorkerRunID), string(first.ProgramRunID), first.FailedResultSHA256, "exit 19", "no independent Review or Task acceptance", "causal unfitness not established", "effect not measured"} {
		if !strings.Contains(text, part) {
			t.Fatal("missing public text evidence", part)
		}
	}
	for _, private := range []string{x.bodies[0], x.bodies[1], scope.Workspace, scope.StateDir, cp, "B418_FIXED_REFERENCE_REJECTED", "./verify-answer"} {
		if private != "" && (strings.Contains(text, private) || strings.Contains(string(raw), private)) {
			t.Fatal("wire leaked raw/private material")
		}
	}
	x.run(cli.ExitFailed, append([]string{"skills", "review-failed-reuse"}, append(args, "--json")...)...)
	x.run(cli.ExitFailed, append([]string{"skills", "review-accepted-reference-reuse"}, append(args, "--json")...)...)
	x.run(cli.ExitUsage, append(append([]string{}, command...), "--config", cp, "--json")...)
	for _, change := range [][2]string{{"--task-revision", strconv.FormatUint(q.TaskRevision+1, 10)}, {"--criterion-id", "unrelated"}, {"--expect-package-digest", "sha256:" + strings.Repeat("f", 64)}} {
		bad := append([]string{}, command...)
		for i, v := range bad {
			if v == change[0] {
				bad[i+1] = change[1]
				break
			}
		}
		x.run(cli.ExitFailed, append(bad, "--json")...)
	}
	if _, e := os.Lstat(pkg); !os.IsNotExist(e) {
		t.Fatal("wire recreated current package")
	}
	if _, e := os.Lstat(cp); !os.IsNotExist(e) {
		t.Fatal("wire recreated current config")
	}
	checkUnchanged()
	t.Log("B418_REFERENCE_FAILURE_CLI_CONFIRMED: actual binary JSON/text matched direct App evidence, refused old/malformed queries; original evidence unchanged")

}
