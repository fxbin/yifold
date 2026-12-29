//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type goalDAGProgramFixtureV1 struct {
	x                 dagWorkerFixtureV1
	settled           *goalDAGWorkerSettledV1
	svc               Service
	originalFactories *atomic.Int32
}

func newGoalDAGProgramFixtureV1(t *testing.T) goalDAGProgramFixtureV1 {
	t.Helper()
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { return nil }}, nil
	}
	o, e := svc.dispatchAndSettleGoalDAGWorkerForProgramV1(t.Context(), x.plan, x.item, x.token, nil)
	if e != nil || !o.Settled || o.Finished.Seq != 3 || o.settled == nil {
		t.Fatal("real synthetic Worker settlement prerequisite", e)
	}
	count := &atomic.Int32{}
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		count.Add(1)
		return nil, errors.New("external Provider factory forbidden for Program")
	}
	return goalDAGProgramFixtureV1{x: x, settled: o.settled, svc: svc, originalFactories: count}
}
func TestGoalDAGProgramV1ActualAsk(t *testing.T) {
	f := newGoalDAGProgramFixtureV1(t)
	child := f.settled.completion.permit.child
	out, e := f.svc.dispatchGoalDAGProgramV1(t.Context(), f.settled, nil)
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || !out.AttemptRecorded || !out.RunObserved || out.RunPhase != "waiting_approval" || out.Started.Seq != 4 || out.RunID == f.settled.completion.permit.token.coords.RunID || out.OperationID == "" || out.ApprovalFingerprint == "" || f.originalFactories.Load() != 0 {
		t.Fatalf("actual Program did not reach original Ask: %+v %v factories=%d", out, e, f.originalFactories.Load())
	}
	path := workflowDBPath(child.scope.StateDir, child.hash)
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, child.hash, out.WorkflowID, nil)
	if e != nil || len(chain.Events) != 4 || !reflect.DeepEqual(chain.Events[2], f.settled.finished) || !reflect.DeepEqual(chain.Events[3], out.Started) || chain.Snapshot.Finished {
		t.Fatal("original seq4 Program chain", e)
	}
	j, e := openReadOnlyJournalContext(t.Context(), child.scope.StateDir, child.hash)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), out.RunID)
	if e = errors.Join(e, j.Close()); e != nil {
		t.Fatal(e)
	}
	if len(events) < 4 || events[0].EventID != out.CreationEventID {
		t.Fatal("exact Program RunCreated missing")
	}
	var proposals, asks int
	for _, ev := range events {
		switch ev.Type {
		case domain.EventModelRequestStarted, domain.EventOperationStarted:
			t.Fatalf("Program model/command started before approval %s", ev.Type)
		case domain.EventVerificationCommandProposed:
			proposals++
		case domain.EventApprovalRequested:
			asks++
		}
	}
	if proposals != 1 || asks != 1 {
		t.Fatalf("expected one fixed Program Ask, got %d/%d", proposals, asks)
	}
	if _, e = f.svc.dispatchGoalDAGProgramV1(t.Context(), f.settled, nil); e == nil {
		t.Fatal("Program successor token repeated")
	}
	// No generic route even if the original Workflow DB disappears; the exact
	// Run media must retain ownership. Do not supply any approval in this test.
	if e = f.svc.RequireStandaloneRun(t.Context(), WorkflowScope(child.scope), out.RunID); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("generic owner not denied", e)
	}
	if e = os.Rename(path, path+".held"); e != nil {
		t.Fatal(e)
	}
	if e = f.svc.RequireStandaloneRun(t.Context(), WorkflowScope(child.scope), out.RunID); !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("missing workflow DB lost special native media ownership", e)
	}
	if _, e = f.svc.Resume(t.Context(), ResumeOptions{RunID: out.RunID, Workspace: child.scope.Workspace, StateDir: child.scope.StateDir, Config: child.scope.Config}); e == nil || f.originalFactories.Load() != 0 {
		t.Fatal("generic Resume accepted Program", e)
	}
}
func TestGoalDAGProgramV1DriftAndConsumed(t *testing.T) {
	for _, name := range []string{"copied token", "changed subject", "missing original Journal"} {
		t.Run(name, func(t *testing.T) {
			f := newGoalDAGProgramFixtureV1(t)
			w := f.settled.completion.permit
			token := f.settled
			switch name {
			case "copied token":
				token = &goalDAGWorkerSettledV1{self: f.settled, completion: f.settled.completion, finished: f.settled.finished}
			case "changed subject":
				if e := os.WriteFile(filepath.Join(w.child.scope.Workspace, "drift.txt"), []byte("synthetic drift"), 0600); e != nil {
					t.Fatal(e)
				}
			case "missing original Journal":
				path := goalDAGWorkerJournalPathV1(w.child)
				if e := os.Rename(path, path+".held"); e != nil {
					t.Fatal(e)
				}
			}
			o, e := f.svc.dispatchGoalDAGProgramV1(t.Context(), token, nil)
			if e == nil || o.AttemptRecorded || o.RunObserved || f.originalFactories.Load() != 0 {
				t.Fatal("drift reached Program", e)
			}
			if name != "copied token" {
				if _, e = f.svc.dispatchGoalDAGProgramV1(t.Context(), f.settled, nil); e == nil {
					t.Fatal("failed Program retried")
				}
			}
			if name == "missing original Journal" {
				if _, e = os.Lstat(goalDAGWorkerJournalPathV1(w.child)); !os.IsNotExist(e) {
					t.Fatal("wrong Journal recreated", e)
				}
			}
			path := workflowDBPath(w.child.scope.StateDir, w.child.hash)
			info, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			c, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, w.child.hash, w.created.WorkflowID, nil)
			if e != nil || len(c.Events) != 3 {
				t.Fatal("invalid preflight wrote seq4", e)
			}
		})
	}
}

func TestGoalDAGProgramV1BeforeAskSubjectDrift(t *testing.T) {
	f := newGoalDAGProgramFixtureV1(t)
	w := f.settled.completion.permit
	sink := func(event domain.Event) {
		if event.Type == domain.EventRunCreated {
			if e := os.WriteFile(filepath.Join(w.child.scope.Workspace, "after-start-drift.txt"), []byte("synthetic drift after native creation"), 0600); e != nil {
				t.Fatal(e)
			}
		}
	}
	out, e := f.svc.dispatchGoalDAGProgramV1(t.Context(), f.settled, sink)
	var waiting *ports.WaitingApprovalError
	if e == nil || errors.As(e, &waiting) || !out.AttemptRecorded || f.originalFactories.Load() != 0 {
		t.Fatalf("subject drift after RunCreated reached Ask/transport: %+v %v", out, e)
	}
	j, e := openReadOnlyJournalContext(t.Context(), w.child.scope.StateDir, w.child.hash)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), out.RunID)
	if e = errors.Join(e, j.Close()); e != nil {
		t.Fatal(e)
	}
	if len(events) != 2 || events[0].Type != domain.EventRunCreated || events[1].Type != domain.EventRunStarted {
		t.Fatal("drift should hold at original creation/start without proposal or command")
	}
	if _, e = f.svc.dispatchGoalDAGProgramV1(t.Context(), f.settled, nil); e == nil {
		t.Fatal("subject drift allowed replay")
	}
}
