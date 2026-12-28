package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func stageUnknownForObservation(t *testing.T) (Service, config.Config, string, string, string, string, []byte, *stageAppProvider, InspectResult) {
	t.Helper()
	s, cfg, ws, state, src, dst, body, provider := stageAppFixture(t)
	ctx := t.Context()
	v, e := s.Run(ctx, RunOptions{Task: "Load exact external fixture.", Workspace: ws, StateDir: state, Config: cfg})
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || v.ID == "" || provider.calls.Load() != 2 {
		t.Fatal("original physical stage Ask absent", e)
	}
	inspect, e := s.Inspect(ctx, ws, state, cfg, v.ID, true)
	if e != nil || inspect.Projection.PendingApproval == nil {
		t.Fatal("original durable Ask absent", e)
	}
	ask := inspect.Projection.PendingApproval
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		t.Fatal("staging before approval")
	}
	o := ResumeOptions{RunID: v.ID, Workspace: ws, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: ask.Fingerprint, Approve: true}, ExpectedApprovalOperationID: ask.OperationID}
	original, e := s.resourceStageResumeEvents(ctx, o)
	if e != nil || !reflect.DeepEqual(original, inspect.Events) {
		t.Fatal("original owner before lock mismatch", e)
	}
	scoped := s
	scoped.resourceStageRun = true
	boot, e := scoped.assembleBoot(ws, state, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	closed := false
	defer func() {
		if !closed {
			_ = boot.Close()
		}
	}()
	fresh, e := scoped.resourceStageResumeEvents(ctx, o)
	if e != nil || !reflect.DeepEqual(original, fresh) {
		t.Fatal("original owner under lock mismatch", e)
	}
	registry, ok := boot.Registry.(*tools.SkillStageRegistry)
	if !ok {
		t.Fatal("actual bound registry not assembled")
	}
	lost := &stageLostAcknowledgementRegistry{SkillStageRegistry: registry}
	boot.Loop.Tools = lost
	observation, e := boot.Loop.VerificationWorkspace.Observation()
	if e != nil {
		t.Fatal(e)
	}
	_, e = boot.Loop.Resume(ctx, agent.RunInput{RunID: v.ID, WorkspaceHash: boot.WorkspaceHash, ResumeInvocation: domain.NewID(rangeCompactInvocationPrefix), ResumeFromSeq: inspect.Projection.LastSeq, ResumeObservation: observation}, o.Approval)
	var pending *ports.WaitingReconcileError
	if !errors.As(e, &pending) || pending.OperationID != ask.OperationID || lost.actual != 1 || provider.calls.Load() != 2 {
		t.Fatal("actual workspace publication not held unknown", e, lost.actual)
	}
	if e := boot.Close(); e != nil {
		t.Fatal(e)
	}
	closed = true
	raw, e := os.ReadFile(dst)
	if e != nil || !bytes.Equal(raw, body) {
		t.Fatal("actual copy missing after lost acknowledgement", e)
	}
	cold := func() InspectResult {
		t.Helper()
		v, e := s.Inspect(ctx, ws, state, cfg, v.ID, true)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	unknown := cold()
	p := unknown.Projection.PendingOperation
	if p == nil || p.ID != ask.OperationID || p.SideEffectClass != "workspace" || unknown.Projection.PendingApproval != nil {
		t.Fatal("original durable workspace pending missing")
	}
	starts, ends := 0, 0
	for _, ev := range unknown.Events {
		if ev.OperationID == nil || *ev.OperationID != ask.OperationID {
			continue
		}
		switch ev.Type {
		case domain.EventOperationStarted:
			starts++
		case domain.EventOperationSucceeded, domain.EventOperationFailed, domain.EventOperationCancelled, domain.EventOperationReconciled:
			ends++
		}
	}
	if starts != 1 || ends != 0 {
		t.Fatal("misrepresented original unknown terminal", starts, ends)
	}

	return s, cfg, ws, state, src, dst, body, provider, unknown
}

func TestSkillStageReconcileUnsafeHardlinkDoesNotSettle(t *testing.T) {
	s, cfg, ws, state, _, dst, body, provider, original := stageUnknownForObservation(t)
	ctx := t.Context()
	outside := filepath.Join(t.TempDir(), "independent-synthetic-copy")
	if e := os.WriteFile(outside, body, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Remove(dst); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(outside, dst); e != nil {
		t.Fatal(e)
	}
	p := original.Projection.PendingOperation
	_, e := s.Reconcile(ctx, ReconcileOptions{RunID: original.Projection.ID, Workspace: ws, StateDir: state, Config: cfg, OperationID: p.ID, Verdict: "applied_success", Note: "explicit fixture decision", Evidence: "fixture"})
	view, readErr := s.Inspect(ctx, ws, state, cfg, original.Projection.ID, true)
	unchanged := readErr == nil && reflect.DeepEqual(view.Events, original.Events)
	t.Logf("unsafe hardlink: original_pending_unchanged=%v substitute_requests=%d", unchanged, provider.calls.Load())
	if e == nil || !unchanged || provider.calls.Load() != 2 {
		t.Fatal("unsafe stage target was settled or advanced")
	}
}

func TestSkillStageReconcileMatchingRecordsOnly(t *testing.T) {
	s, cfg, ws, state, _, _, _, provider, original := stageUnknownForObservation(t)
	p := original.Projection.PendingOperation
	_, e := s.Reconcile(t.Context(), ReconcileOptions{RunID: original.Projection.ID, Workspace: ws, StateDir: state, Config: cfg, OperationID: p.ID, Verdict: "applied_success", Note: "explicit fixture decision", Evidence: "fixture"})
	view, readErr := s.Inspect(t.Context(), ws, state, cfg, original.Projection.ID, true)
	t.Logf("exact matching: substitute_requests=%d read_error=%v state=%s", provider.calls.Load(), readErr != nil, view.Projection.State)
	if e != nil || readErr != nil || provider.calls.Load() != 2 || view.Projection.PendingOperation != nil || view.Projection.CurrentTurn != nil || view.Projection.State != domain.RunRunning {
		t.Fatal("stage reconciliation did not record without model continuation", e)
	}
}

func TestSkillStageColdExactTargetAndAbort(t *testing.T) {
	s, cfg, ws, state, src, dst, body, provider, original := stageUnknownForObservation(t)
	ctx := t.Context()
	p := original.Projection.PendingOperation
	// Cold and record-only paths must not even construct a provider.
	s.NewProvider = func(config.Config) (ports.Provider, error) {
		t.Fatal("unexpected provider construction")
		return nil, nil
	}
	if e := os.Remove(src); e != nil {
		t.Fatal(e)
	} // the cold target is not a new source selection
	observe := func(want string) {
		t.Helper()
		v, e := s.InspectSkillStagePublication(ctx, ws, state, cfg, original.Projection.ID, p.ID, p.StartedEventHash)
		if e != nil || v.Observation != want || v.PublicationAttribution != "unconfirmed" || !v.OriginalPending || v.ExpectedBytes != int64(len(body)) || v.ExpectedSHA256 != p.PlannedAfter || v.TargetRelativePath != p.PlannedPath || v.JournalHeadHash != original.Events[len(original.Events)-1].EventHash {
			t.Fatalf("cold observation %s got %#v %v", want, v, e)
		}
		now, e := s.Inspect(ctx, ws, state, cfg, original.Projection.ID, true)
		if e != nil || !reflect.DeepEqual(now.Events, original.Events) || provider.calls.Load() != 2 {
			t.Fatal("cold changed original owner", e)
		}
	}
	observe("matching_bytes")
	owner, e := captureStageResumeOwner(ResumeOptions{Workspace: ws, StateDir: state, Config: cfg})
	if e != nil {
		t.Fatal(e)
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(state, owner.hash), owner.lockInfo)
	if e != nil {
		t.Fatal(e)
	}
	if _, e := s.InspectSkillStagePublication(ctx, ws, state, cfg, original.Projection.ID, p.ID, p.StartedEventHash); e == nil {
		_ = lease.Release()
		t.Fatal("cold inspection used held owner")
	}
	if e := lease.Release(); e != nil {
		t.Fatal(e)
	}
	for _, op := range []domain.OperationID{domain.NewOperationID(), p.ID} {
		h := p.StartedEventHash
		if op == p.ID {
			h = original.Events[0].EventHash
		}
		if _, e := s.InspectSkillStagePublication(ctx, ws, state, cfg, original.Projection.ID, op, h); e == nil {
			t.Fatal("wrong original anchor accepted")
		}
	}
	if e := os.Remove(dst); e != nil {
		t.Fatal(e)
	}
	observe("absent")
	if e := os.WriteFile(dst, body, 0600); e != nil {
		t.Fatal(e)
	}
	observe("matching_bytes") // independent creation is not attribution
	different := append([]byte(nil), body...)
	different[0] = 'X'
	if e := os.WriteFile(dst, different, 0600); e != nil {
		t.Fatal(e)
	}
	observe("different")
	if e := os.WriteFile(dst, make([]byte, 64*1024+1), 0600); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(dst); e != nil {
		t.Fatal(e)
	}
	outside := filepath.Join(t.TempDir(), "other")
	if e := os.WriteFile(outside, body, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(outside, dst); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(dst); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(outside, dst); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if _, e := s.Reconcile(ctx, ReconcileOptions{RunID: original.Projection.ID, Workspace: ws, StateDir: state, Config: cfg, OperationID: p.ID, Verdict: "abort_run", Note: "operator stops", Evidence: "unknown retained"}); e != nil {
		t.Fatal("no-read explicit abort failed", e)
	}
	after, e := s.Inspect(ctx, ws, state, cfg, original.Projection.ID, true)
	if e != nil || after.Projection.State != domain.RunFailed || len(after.Events) != len(original.Events)+3 || !reflect.DeepEqual(after.Events[:len(original.Events)], original.Events) || provider.calls.Load() != 2 {
		t.Fatal("abort did not atomically record original", e)
	}
	if b, e := os.ReadFile(outside); e != nil || !bytes.Equal(b, body) {
		t.Fatal("abort changed independent file", e)
	}
	if _, e := s.InspectSkillStagePublication(ctx, ws, state, cfg, original.Projection.ID, p.ID, p.StartedEventHash); e == nil {
		t.Fatal("terminal operation reported pending")
	}
}

func TestSkillStageReconcileThenSeparateResume(t *testing.T) {
	s, cfg, ws, state, _, dst, body, provider, original := stageUnknownForObservation(t)
	p := original.Projection.PendingOperation
	noProvider := s
	noProvider.NewProvider = func(config.Config) (ports.Provider, error) { t.Fatal("record opened provider"); return nil, nil }
	_, e := noProvider.Reconcile(t.Context(), ReconcileOptions{RunID: original.Projection.ID, Workspace: ws, StateDir: state, Config: cfg, OperationID: p.ID, Verdict: "applied_success", Note: "explicit human decision", Evidence: "fixture"})
	if e != nil {
		t.Fatal(e)
	}
	settled, e := s.Inspect(t.Context(), ws, state, cfg, original.Projection.ID, true)
	if e != nil || len(settled.Events) != len(original.Events)+3 || settled.Events[len(original.Events)].Type != domain.EventOperationReconciled || settled.Events[len(original.Events)+1].Type != domain.EventToolResultAppended || settled.Events[len(original.Events)+2].Type != domain.EventTurnClosed || provider.calls.Load() != 2 {
		t.Fatal("expected exact record only", e)
	}
	s.NewProvider = func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }
	_, e = s.Resume(t.Context(), ResumeOptions{RunID: original.Projection.ID, Workspace: ws, StateDir: state, Config: cfg})
	if e != nil {
		t.Fatal("subsequent independent resume failed", e)
	}
	final, e := s.Inspect(t.Context(), ws, state, cfg, original.Projection.ID, true)
	if e != nil || final.Projection.State != domain.RunCompleted {
		t.Fatal("separate original resume not complete", e)
	}
	starts := 0
	for _, event := range final.Events {
		if event.Type == domain.EventOperationStarted && event.OperationID != nil && *event.OperationID == p.ID {
			starts++
		}
	}
	if starts != 1 {
		t.Fatal("original operation replayed")
	}
	if b, e := os.ReadFile(dst); e != nil || !bytes.Equal(b, body) {
		t.Fatal("subsequent resume changed target", e)
	}
}

// A normal patch in the same opted-in config is not a stage. Its original
// explicitly chosen generic reconciliation still resumes the ordinary model.
func TestSkillStageOptInOrdinaryPatchReconcileUnchanged(t *testing.T) {
	s, cfg, ws, state, _, _, _, _ := stageAppFixture(t)
	p := &patchThenFinalProvider{}
	s.NewProvider = func(config.Config) (ports.Provider, error) { return p, nil }
	stop := errors.New("fixture interruption before ordinary patch")
	var id domain.RunID
	var op domain.OperationID
	func() {
		defer func() {
			if recover() != stop {
				t.Fatal("ordinary start not interrupted")
			}
		}()
		_, _ = s.Run(t.Context(), RunOptions{Task: "Ordinary patch", Workspace: ws, StateDir: state, Config: cfg, OnEvent: func(ev domain.Event) {
			if ev.Type == domain.EventOperationStarted && ev.OperationID != nil {
				id, op = ev.RunID, *ev.OperationID
				panic(stop)
			}
		}})
	}()
	if id == "" || op == "" || p.calls != 1 {
		t.Fatal("ordinary physical pending missing")
	}
	original, e := s.Inspect(t.Context(), ws, state, cfg, id, true)
	if e != nil || original.Projection.PendingOperation == nil || original.Projection.PendingOperation.PlannedPath != "created.txt" {
		t.Fatal("not ordinary original patch", e)
	}
	_, e = s.Reconcile(t.Context(), ReconcileOptions{RunID: id, Workspace: ws, StateDir: state, Config: cfg, OperationID: op, Verdict: "not_applied", Note: "fixture interruption", Evidence: "actual target absent"})
	final, fe := s.Inspect(t.Context(), ws, state, cfg, id, true)
	if e != nil || fe != nil || final.Projection.State != domain.RunCompleted || p.calls != 2 {
		t.Fatal("ordinary explicit reconcile continuation changed", e, fe, p.calls)
	}
}
