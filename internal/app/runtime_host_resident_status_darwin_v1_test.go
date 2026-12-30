//go:build darwin

package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

// residentStatusTree samples only the isolated actual fixture and never follows a symlink.
func residentStatusTree(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	if e := filepath.WalkDir(root, func(path string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		raw := ""
		if info.Mode().IsRegular() {
			body, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			raw = fmt.Sprintf("%x", sha256.Sum256(body))
		}
		out[rel] = fmt.Sprintf("%v:%s", info.Mode(), raw)
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	return out
}

func observeResidentStatus(t *testing.T, scope TaskScope, hostID, want string) ResidentHostDispatchStatus {
	t.Helper()
	before := residentStatusTree(t, scope.StateDir)
	view, e := (Service{}).InspectResidentHostDispatchStatus(t.Context(), scope.Workspace, scope.StateDir, hostID)
	after := residentStatusTree(t, scope.StateDir)
	if e != nil || view.Status != want || view.HostID != hostID || view.WorkspaceHash != residentDigest([]byte(scope.Workspace)) || !reflect.DeepEqual(before, after) {
		t.Fatalf("cold resident facts: status=%s want=%s err=%v state_unchanged=%v", view.Status, want, e, reflect.DeepEqual(before, after))
	}
	raw, e := json.Marshal(view)
	if e != nil {
		t.Fatal(e)
	}
	var sealed map[string]json.RawMessage
	if e = json.Unmarshal(raw, &sealed); e != nil {
		t.Fatal(e)
	}
	if want != "unconfirmed" && (view.ReceiptDiagnostic != "" || sealed["receipt_diagnostic"] != nil) {
		t.Fatal("healthy status received diagnostic", view)
	}
	for key := range sealed {
		switch key {
		case "host_id", "workspace_hash", "status", "selection", "attempt_digest", "owner_recorded", "result_exit_code", "receipt_diagnostic":
		default:
			t.Fatalf("unexpected status output %s", key)
		}
	}
	return view
}

// newStatusLaunch creates the original resident files and actual physical lease,
// without writing either dispatch slot. The caller controls the actual interruption edge.
func newStatusLaunch(t *testing.T, scope TaskScope, prepared TaskView, hostID string) (RuntimeHostControlScope, *ResidentHostLease, *os.Root, *os.Root, ResidentHostLaunchAttempt, string) {
	t.Helper()
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	s := Service{}
	b := prepared.WorkflowBinding
	selection := RuntimeHostSelectedTask{Task: prepared.ID, Revision: prepared.Revision, Workflow: b.WorkflowID, DefinitionRevision: b.DefinitionRevision}
	attempt, e := s.PreviewResidentHostLaunch(t.Context(), scope, control, hostID, selection)
	if e != nil {
		t.Fatal(e)
	}
	lease, e := AcquireResidentHostLease(control)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = lease.Close() })
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = base.Close() })
	if e = RequireResidentHostUnclaimed(base, selection); e != nil {
		t.Fatal(e)
	}
	if e = base.Mkdir(hostID, 0700); e != nil {
		t.Fatal(e)
	}
	host, _, e := OpenRuntimeHostPrivateDirectory(base, hostID)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = host.Close() })
	if e = WriteRuntimeHostSelection(host, hostID, selection); e != nil {
		t.Fatal(e)
	}
	digest, e := WriteResidentHostLaunchAttempt(host, attempt)
	if e != nil {
		t.Fatal(e)
	}
	return control, lease, base, host, attempt, digest
}

func TestResidentStatusActualOriginalDurableStages(t *testing.T) {
	scope, prepared, _ := residentFirstDispatchFixture(t)
	const id = "0123456789abcdef0123456789abcdef"
	observeResidentStatus(t, scope, id, "not_observed")
	_, lease, base, host, attempt, digest := newStatusLaunch(t, scope, prepared, id)
	view := observeResidentStatus(t, scope, id, "launch_recorded")
	if view.OwnerRecorded || view.AttemptDigest != digest || view.Selection == nil || *view.Selection != attempt.Selection || view.ResultExitCode != nil {
		t.Fatal(view)
	}
	if e := lease.RecordOwner(id, attempt.Selection, digest); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, scope, id, "launch_recorded")
	if !view.OwnerRecorded {
		t.Fatal(view)
	}
	// Exact first exclusive durable publication: leave original global claim, no local yet.
	if e := writeResidentReceipt(base, residentSelectionClaimName(attempt.Selection), []byte(digest)); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, scope, id, "global_claim_recorded")
	if !view.OwnerRecorded || view.AttemptDigest != digest || view.ResultExitCode != nil {
		t.Fatal(view)
	}
	// Complete only the second actual receipt writer, not any Task/Run or model dispatch.
	if e := writeResidentReceipt(host, residentDispatchReceipt, []byte(digest)); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, scope, id, "dispatch_recorded")
	if view.ResultExitCode != nil {
		t.Fatal(view)
	}
	if e := WriteResidentHostResult(base, host, attempt, digest, 0); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, scope, id, "result_recorded")
	if view.ResultExitCode == nil || *view.ResultExitCode != 0 {
		t.Fatal(view)
	}
	if e := lease.Close(); e != nil {
		t.Fatal(e)
	}
	cold := observeResidentStatus(t, scope, id, "result_recorded")
	if !reflect.DeepEqual(view, cold) {
		t.Fatal(view, cold)
	}
	// Durable executor zero is not Task acceptance or proof of a Run.
	task, e := (Service{}).GetTask(t.Context(), scope, prepared.ID)
	if e != nil || task.Revision != prepared.Revision || task.Workflow != nil || task.WorkflowBinding.Attached {
		t.Fatal(task, e)
	}
}

func TestResidentStatusActualCompleteAndTornClaims(t *testing.T) {
	for _, torn := range []bool{false, true} {
		t.Run(fmt.Sprint(torn), func(t *testing.T) {
			f := newResidentDispatchTestClaimWithOptions(t, false, torn)
			want := "dispatch_recorded"
			if torn {
				want = "unconfirmed"
			}
			view := observeResidentStatus(t, f.scope, f.attempt.HostID, want)
			if view.ResultExitCode != nil || view.ReceiptDiagnostic != "" {
				t.Fatal(view)
			}
			if !torn && (!view.OwnerRecorded || view.AttemptDigest != f.digest) {
				t.Fatal(view)
			}
			if e := f.lease.Close(); e != nil {
				t.Fatal(e)
			}
			observeResidentStatus(t, f.scope, f.attempt.HostID, want)
		})
	}
}

func TestResidentStatusRejectsMalformedAndUnboundReceipts(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	observeResidentStatus(t, f.scope, f.attempt.HostID, "dispatch_recorded")
	wrong := residentDigest([]byte("wrong original digest"))
	if e := writeResidentReceipt(f.host, residentResultReceipt, []byte(`{"attempt_digest":"`+wrong+`","exit_code":0}`)); e != nil {
		t.Fatal(e)
	}
	view := observeResidentStatus(t, f.scope, f.attempt.HostID, "unconfirmed")
	if view.ResultExitCode != nil || view.ReceiptDiagnostic != "invalid_result_receipt" {
		t.Fatal(view)
	}
	if e := f.host.Remove(residentResultReceipt); e != nil {
		t.Fatal(e)
	}
	if e := f.base.Remove(residentSelectionClaimName(f.attempt.Selection)); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, f.scope, f.attempt.HostID, "unconfirmed")
	if view.ResultExitCode != nil || view.ReceiptDiagnostic != "missing_global_claim" {
		t.Fatal(view)
	}
	if e := writeResidentReceipt(f.base, residentSelectionClaimName(f.attempt.Selection), []byte(f.digest)); e != nil {
		t.Fatal(e)
	}
	// Actual same bytes hard-linked receipt is not a trusted private file.
	link := filepath.Join(t.TempDir(), "hard-link")
	if e := os.Link(filepath.Join(f.host.Name(), residentDispatchReceipt), link); e != nil {
		t.Fatal(e)
	}
	view = observeResidentStatus(t, f.scope, f.attempt.HostID, "unconfirmed")
	if view.ResultExitCode != nil || view.ReceiptDiagnostic != "" {
		t.Fatal(view)
	}
	if e := os.Remove(link); e != nil {
		t.Fatal(e)
	}
	observeResidentStatus(t, f.scope, f.attempt.HostID, "dispatch_recorded")
}

func TestResidentStatusStableClaimDiagnostics(t *testing.T) {
	for _, reason := range []string{"global_claim_mismatch", "local_claim_mismatch", "missing_local_claim"} {
		t.Run(reason, func(t *testing.T) {
			f := newResidentDispatchTestClaim(t)
			wrong := residentDigest([]byte("synthetic mismatched receipt"))
			switch reason {
			case "global_claim_mismatch":
				name := residentSelectionClaimName(f.attempt.Selection)
				if e := f.base.Remove(name); e != nil {
					t.Fatal(e)
				}
				if e := writeResidentReceipt(f.base, name, []byte(wrong)); e != nil {
					t.Fatal(e)
				}
			case "local_claim_mismatch":
				if e := f.host.Remove(residentDispatchReceipt); e != nil {
					t.Fatal(e)
				}
				if e := writeResidentReceipt(f.host, residentDispatchReceipt, []byte(wrong)); e != nil {
					t.Fatal(e)
				}
			case "missing_local_claim":
				if e := WriteResidentHostResult(f.base, f.host, f.attempt, f.digest, 0); e != nil {
					t.Fatal(e)
				}
				if e := f.host.Remove(residentDispatchReceipt); e != nil {
					t.Fatal(e)
				}
			}
			view := observeResidentStatus(t, f.scope, f.attempt.HostID, "unconfirmed")
			if view.ReceiptDiagnostic != reason || view.ResultExitCode != nil || !view.OwnerRecorded || view.AttemptDigest != f.digest {
				t.Fatal(view)
			}
		})
	}
}

func prepareSecondStatusTask(t *testing.T, scope TaskScope) TaskView {
	t.Helper()
	s := Service{}
	ctx := t.Context()
	current, e := s.CreateTask(ctx, scope, TaskDefinition{Goal: "Second original status selection", Criteria: []contract.AcceptanceCriterion{{ID: "criterion", Statement: "fixed local verification", Required: true, Checks: []string{"check"}}}})
	if e != nil {
		t.Fatal(e)
	}
	plan, e := s.PreviewTaskPlanWithLimit(ctx, scope, current.ID, 0, 4)
	if e != nil {
		t.Fatal(e)
	}
	def, e := s.SaveTaskPlanWithLimit(ctx, scope, current.ID, current.Revision, 0, plan.Digest, 4)
	if e != nil {
		t.Fatal(e)
	}
	anchor := TaskPlanReviewAnchor{TaskRevision: current.Revision, DefinitionRevision: def.Revision, Digest: plan.Digest}
	gate, e := s.CheckSingleTaskPlanAdmission(ctx, scope, current.ID, anchor)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := s.PrepareReviewedTaskWorkflow(ctx, scope, current.ID, anchor, gate.ConfigFingerprint)
	if e != nil {
		t.Fatal(e)
	}
	return prepared
}

func TestResidentStatusHistoricalOwnerSeparateFromCurrentIndex(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	if e := WriteResidentHostResult(f.base, f.host, f.attempt, f.digest, 3); e != nil {
		t.Fatal(e)
	}
	old := observeResidentStatus(t, f.scope, f.attempt.HostID, "result_recorded")
	if old.ResultExitCode == nil || *old.ResultExitCode != 3 {
		t.Fatal(old)
	}
	if e := f.lease.Close(); e != nil {
		t.Fatal(e)
	}
	second := prepareSecondStatusTask(t, f.scope)
	const other = "abcdef0123456789abcdef0123456789"
	_, lease, _, _, attempt, digest := newStatusLaunch(t, f.scope, second, other)
	if e := lease.RecordOwner(other, attempt.Selection, digest); e != nil {
		t.Fatal(e)
	}
	current := observeResidentStatus(t, f.scope, other, "launch_recorded")
	if !current.OwnerRecorded || current.Selection == nil || current.Selection.Task == f.prepared.ID {
		t.Fatal(current)
	}
	// Old owner cold evidence survives current index changing; no PID or lock probe.
	historical := observeResidentStatus(t, f.scope, f.attempt.HostID, "result_recorded")
	if !reflect.DeepEqual(old, historical) {
		t.Fatal(old, historical)
	}
}

func TestResidentStatusLegacyScopeAndNoAliases(t *testing.T) {
	scope, prepared, opts := residentFirstDispatchFixture(t)
	const id = "0123456789abcdef0123456789abcdef"
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if e = base.Mkdir(id, 0700); e != nil {
		t.Fatal(e)
	}
	host, _, e := OpenRuntimeHostPrivateDirectory(base, id)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	selection := RuntimeHostSelectedTask{Task: prepared.ID, Revision: opts.Revision, Workflow: string(opts.WorkflowID), DefinitionRevision: opts.DefinitionRevision}
	if e = WriteRuntimeHostSelection(host, id, selection); e != nil {
		t.Fatal(e)
	}
	view := observeResidentStatus(t, scope, id, "not_observed")
	if view.AttemptDigest != "" || view.OwnerRecorded || view.ResultExitCode != nil || view.Selection != nil {
		t.Fatal(view)
	}
	// The ordinary foreground select receipt is not a resident launch.
	alias := filepath.Join(t.TempDir(), "alias")
	if e = os.Symlink(scope.Workspace, alias); e != nil {
		t.Fatal(e)
	}
	physicalAlias, e := filepath.EvalSymlinks(filepath.Dir(alias))
	if e != nil {
		t.Fatal(e)
	}
	alias = filepath.Join(physicalAlias, "alias")
	if got, e := (Service{}).InspectResidentHostDispatchStatus(t.Context(), alias, scope.StateDir, id); e == nil || got.HostID != "" {
		t.Fatal(got, e)
	}
	foreign, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	foreignScope := scope
	foreignScope.Workspace = foreign
	got := observeResidentStatus(t, foreignScope, id, "not_observed")
	if got.Selection != nil || got.AttemptDigest != "" {
		t.Fatal(got)
	}
	// Missing original selection/launch on a different exact ID cannot read this host.
	got = observeResidentStatus(t, scope, "abcdef0123456789abcdef0123456789", "not_observed")
	if got.Selection != nil {
		t.Fatal(got)
	}
}

func TestResidentStatusForeignCopiedLaunchAndChangedPhysicalSample(t *testing.T) {
	f := newResidentDispatchTestClaim(t)
	first, e := readResidentStatusSample(f.base, f.host, f.attempt.HostID)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := f.host.ReadFile(residentLaunchReceipt)
	if e != nil {
		t.Fatal(e)
	}
	// Same bytes in a newly created physical file are not the same sample.
	if e = f.host.Rename(residentLaunchReceipt, "original-launch-retained"); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(f.host, residentLaunchReceipt, raw); e != nil {
		t.Fatal(e)
	}
	second, e := readResidentStatusSample(f.base, f.host, f.attempt.HostID)
	if e != nil || first.same(second) {
		t.Fatal("changed physical sample accepted", e)
	}
	foreign, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	scope := f.scope
	scope.Workspace = foreign
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	if e = base.Mkdir(f.attempt.HostID, 0700); e != nil {
		t.Fatal(e)
	}
	host, _, e := OpenRuntimeHostPrivateDirectory(base, f.attempt.HostID)
	if e != nil {
		t.Fatal(e)
	}
	defer host.Close()
	if e = WriteRuntimeHostSelection(host, f.attempt.HostID, f.attempt.Selection); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(host, residentLaunchReceipt, raw); e != nil {
		t.Fatal(e)
	}
	view := observeResidentStatus(t, scope, f.attempt.HostID, "unconfirmed")
	if view.Selection != nil || view.AttemptDigest != "" || view.OwnerRecorded || view.ResultExitCode != nil || view.ReceiptDiagnostic != "" {
		t.Fatal("wrong scoped launch disclosed original coordinates", view)
	}
}
