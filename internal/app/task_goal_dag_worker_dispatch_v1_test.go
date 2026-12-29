//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/fxbin/yifold/internal/contract"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type dagWorkerFixtureV1 struct {
	f        goalDAGPreviewFixtureV1
	plan     GoalDAGPlanV1
	item     GoalDAGPreviewItemV1
	token    *goalDAGAttachTokenV1
	attached goalDAGRootAttachmentV1
}

func goalDAGWorkerPreviewFixtureV1(t *testing.T, n int) goalDAGPreviewFixtureV1 {
	t.Helper()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = "https://goal-dag-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-goal-dag-unused"
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	newScope := func() TaskScope {
		w, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return TaskScope{Workspace: w, StateDir: s, Config: cfg}
	}
	f := goalDAGPreviewFixtureV1{svc: Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("preview must not construct Provider")
		return nil, errors.New("provider forbidden")
	}}, parent: newScope()}
	criteria := make([]contract.AcceptanceCriterion, n)
	for i := range criteria {
		criteria[i] = contract.AcceptanceCriterion{ID: fmt.Sprintf("criterion-%d", i), Statement: fmt.Sprintf("fixed synthetic verification %d", i), Required: true, Checks: []string{"check"}}
	}
	var err error
	f.goal, err = f.svc.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "Synthetic DAG parent", Criteria: criteria})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range criteria {
		scope := newScope()
		childCriterion := c
		childCriterion.ID = fmt.Sprintf("child-%d", i)
		child, err := f.svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: fmt.Sprintf("Synthetic child %d", i), Criteria: []contract.AcceptanceCriterion{childCriterion}})
		if err != nil {
			t.Fatal(err)
		}
		cap := uint64(i + 4)
		p, err := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, 0, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		f.items = append(f.items, GoalDAGPreviewItemV1{Scope: scope, TaskID: child.ID, GoalCriterionID: c.ID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}})
	}
	return f
}

func newDAGWorkerFixtureV1(t *testing.T) dagWorkerFixtureV1 {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, 2)
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	item := f.items[0]
	claim, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	prep, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	token, e := newGoalDAGAttachTokenV1(prep.Task, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	attached, e := f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token)
	if e != nil || !attached.Attached {
		t.Fatal("attachment", e)
	}
	return dagWorkerFixtureV1{f, p.Plan, item, token, attached}
}

type goalDAGWorkerFakeV1 struct {
	check func(context.Context, ports.ModelRequest) error
}

func (p goalDAGWorkerFakeV1) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if e := p.check(ctx, r); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "synthetic original Worker done"}); e != nil {
		return e
	}
	return emitTestCompletion(emit)
}
func TestGoalDAGFirstWorkerDispatchV1Exact(t *testing.T) { runGoalDAGFirstWorkerExactV1(t, false) }
func TestGoalDAGFirstWorkerDispatchV1GenericProbe(t *testing.T) {
	runGoalDAGFirstWorkerExactV1(t, true)
}
func runGoalDAGFirstWorkerExactV1(t *testing.T, probe bool) {
	x := newDAGWorkerFixtureV1(t)
	token := x.token
	child := token.witness.child
	svc := x.f.svc
	var factories, sends atomic.Int32
	svc.NewProvider = func(c config.Config) (ports.Provider, error) {
		factories.Add(1)
		if c.Fingerprint() != x.attached.Task.WorkflowBinding.GoalDAGClaim.Attachment.WorkerConfigFingerprint || !c.Tools.FileEditOnly {
			return nil, errors.New("worker config drift")
		}
		return goalDAGWorkerFakeV1{check: func(ctx context.Context, r ports.ModelRequest) error {
			sends.Add(1)
			names := []string{}
			for _, tool := range r.Tools {
				names = append(names, tool.Name)
			}
			if !slices.Equal(names, []string{"list_files", "read_file", "search_text", "apply_patch"}) {
				return errors.New("unexpected model tool surface")
			}
			path := workflowDBPath(child.scope.StateDir, child.hash)
			info, e := os.Lstat(path)
			if e != nil {
				return e
			}
			chain, e := workflowsqlite.ReadColdWorkflowChainV1(ctx, path, info, child.hash, x.attached.Created.WorkflowID, nil)
			if e != nil || len(chain.Events) != 2 || chain.Events[0].EventHash != x.attached.Created.EventHash || chain.Events[1].Type != workflow.EventStepStarted {
				return errors.Join(errors.New("no exact seq2 before send"), e)
			}
			j, e := openReadOnlyJournalContext(ctx, child.scope.StateDir, child.hash)
			if e != nil {
				return e
			}
			defer j.Close()
			events, e := j.Load(ctx, token.coords.RunID)
			if e != nil || len(events) < 2 || events[0].EventID != token.coords.CreationEventID || events[0].Type != domain.EventRunCreated {
				return errors.Join(errors.New("original RunCreated before send missing"), e)
			}
			return nil
		}}, nil
	}
	if probe {
		before := goalDAGSnapshotV1(t, x.f.parent, x.item.Scope)
		// Ordinary ID is reserved and must not create state or steal first dispatch.
		if _, e := svc.Run(t.Context(), RunOptions{Task: "forbidden", Workspace: child.scope.Workspace, StateDir: child.scope.StateDir, Config: child.scope.Config, PreassignedRunID: token.coords.RunID}); !errors.Is(e, ErrWorkflowRunControlled) {
			t.Fatal("generic reservation not explicitly denied", e)
		}
		if factories.Load() != 0 {
			t.Fatal("generic reservation touched provider")
		}
		after := goalDAGSnapshotV1(t, x.f.parent, x.item.Scope)
		if !reflect.DeepEqual(before, after) {
			for k, v := range after {
				if before[k] != v {
					t.Log("generic probe changed:", filepath.Base(k))
				}
			}
			t.Error("generic reserved preflight changed state")
		}
	}

	o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, token, nil)
	if e != nil || !o.AttemptRecorded || !o.RunObserved || o.RunID != token.coords.RunID || o.StepStarted.Seq != 2 || o.RunPhase != "completed" || factories.Load() != 1 || sends.Load() != 1 {
		t.Fatalf("original first dispatch %+v factories=%d sends=%d err=%v", o, factories.Load(), sends.Load(), e)
	}
	if _, e = svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, token, nil); e == nil || sends.Load() != 1 {
		t.Fatal("repeat consumed token", e)
	}
	path := workflowDBPath(child.scope.StateDir, child.hash)
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, child.hash, o.WorkflowID, nil)
	if e != nil || len(chain.Events) != 2 || chain.Events[1].EventHash != o.StepStarted.EventHash || chain.Snapshot.Finished {
		t.Fatal("original chain incorrectly settled", e)
	}
}

func TestGoalDAGFirstWorkerDispatchV1ConsumedAndDrift(t *testing.T) {
	for _, kind := range []string{"clone", "journal", "wrong_node", "parent_receipt_inode"} {
		t.Run(kind, func(t *testing.T) {
			x := newDAGWorkerFixtureV1(t)
			token := x.token
			child := token.witness.child
			svc := x.f.svc
			var factories atomic.Int32
			svc.NewProvider = func(config.Config) (ports.Provider, error) { factories.Add(1); return nil, errors.New("provider trap") }
			switch kind {
			case "clone":
				token = &goalDAGAttachTokenV1{self: x.token, witness: x.token.witness, coords: x.token.coords, coordsDigest: x.token.coordsDigest, attachedTaskDigest: x.token.attachedTaskDigest, attachedRevision: x.token.attachedRevision, createdHead: x.token.createdHead}
				token.used.Store(true)
			case "journal":
				j, e := openJournal(child.scope.StateDir, child.hash)
				if e != nil {
					t.Fatal(e)
				}
				if e = j.Close(); e != nil {
					t.Fatal(e)
				}
			case "wrong_node":
				x.item = x.f.items[1]
			case "parent_receipt_inode":
				w := token.witness
				_, control, _, e := goalContinuationScopeV1(w.parent.scope)
				if e != nil {
					t.Fatal(e)
				}
				root, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer root.Close()
				if e = root.Rename(w.claimPin.Name, w.claimPin.Name+".held"); e != nil {
					t.Fatal(e)
				}
				file, e := root.OpenFile(w.claimPin.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = file.Write(w.claimPin.Raw); e != nil {
					t.Fatal(e)
				}
				if e = file.Close(); e != nil {
					t.Fatal(e)
				}
			}
			if _, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, token, nil); e == nil || factories.Load() != 0 {
				t.Fatal("invalid token touched provider", e, factories.Load())
			}
			if kind != "clone" {
				if _, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil); e == nil {
					t.Fatal("failed token retried")
				}
			}
			path := workflowDBPath(child.scope.StateDir, child.hash)
			info, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, child.hash, x.attached.Created.WorkflowID, nil)
			if e != nil || len(chain.Events) != 1 {
				t.Fatal("drift wrote seq2", e)
			}
		})
	}
}

func TestGoalDAGFirstWorkerDispatchV1ConcurrentSameToken(t *testing.T) {
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	var count atomic.Int32
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { count.Add(1); return nil }}, nil
	}
	var wg sync.WaitGroup
	success := atomic.Int32{}
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
			if e == nil && o.RunObserved {
				success.Add(1)
			}
		}()
	}
	wg.Wait()
	if success.Load() != 1 || count.Load() != 1 {
		t.Fatal("same token dispatched more or less than once", success.Load(), count.Load())
	}
}

func TestGoalDAGFirstWorkerDispatchV1UnknownTransportNoReplay(t *testing.T) {
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	var sends atomic.Int32
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error {
			sends.Add(1)
			return errors.New("synthetic interrupted transport")
		}}, nil
	}
	o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
	if e == nil || !o.AttemptRecorded || !o.RunObserved || sends.Load() != 1 {
		t.Fatalf("unknown transport outcome=%+v sends=%d err=%v", o, sends.Load(), e)
	}
	if _, e = svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil); e == nil || sends.Load() != 1 {
		t.Fatal("unknown send replayed", e)
	}
}

func TestGoalDAGFirstWorkerDispatchV1FactoryDrift(t *testing.T) {
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	var factories, sends atomic.Int32
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		factories.Add(1)
		w := x.token.witness
		_, control, _, e := goalContinuationScopeV1(w.parent.scope)
		if e != nil {
			return nil, e
		}
		root, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			return nil, e
		}
		defer root.Close()
		if e = root.Rename(w.claimPin.Name, w.claimPin.Name+".held"); e != nil {
			return nil, e
		}
		f, e := root.OpenFile(w.claimPin.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		_, e = f.Write(w.claimPin.Raw)
		e = errors.Join(e, f.Close())
		if e != nil {
			return nil, e
		}
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return nil }}, nil
	}
	o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
	if e == nil || o.AttemptRecorded || o.RunObserved || sends.Load() != 0 || factories.Load() != 1 {
		t.Fatalf("drift after factory reached bind/send: %+v %v", o, e)
	}
	if _, e = svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil); e == nil {
		t.Fatal("factory drift replayed")
	}
}

func TestGoalDAGFirstWorkerDispatchV1FactoryConfigAlias(t *testing.T) {
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	var factories, sends atomic.Int32
	svc.NewProvider = func(c config.Config) (ports.Provider, error) {
		factories.Add(1)
		if c.Provider.Capability == nil {
			return nil, errors.New("fixture has no declared capability")
		}
		c.Provider.Capability.ToolCalls = false
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return nil }}, nil
	}
	o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
	if e == nil || o.AttemptRecorded || o.RunObserved || sends.Load() != 0 || factories.Load() != 1 {
		t.Fatalf("mutated effective config reached bind/send: %+v %v", o, e)
	}
}

func TestGoalDAGFirstWorkerDispatchV1AfterRunCreatedDrift(t *testing.T) {
	x := newDAGWorkerFixtureV1(t)
	svc := x.f.svc
	var sends atomic.Int32
	svc.NewProvider = func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return nil }}, nil
	}
	sink := func(event domain.Event) {
		if event.Type != domain.EventRunCreated {
			return
		}
		w := x.token.witness
		_, control, _, e := goalContinuationScopeV1(w.parent.scope)
		if e != nil {
			t.Fatal(e)
		}
		root, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			t.Fatal(e)
		}
		defer root.Close()
		if e = root.Rename(w.claimPin.Name, w.claimPin.Name+".held"); e != nil {
			t.Fatal(e)
		}
		f, e := root.OpenFile(w.claimPin.Name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(w.claimPin.Raw)
		if e = errors.Join(e, f.Close()); e != nil {
			t.Fatal(e)
		}
	}
	o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, sink)
	if e == nil || !o.AttemptRecorded || !o.RunObserved || sends.Load() != 0 {
		t.Fatalf("after RunCreated drift reached actual provider: %+v sends=%d err=%v", o, sends.Load(), e)
	}
	if _, e = svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil); e == nil || sends.Load() != 0 {
		t.Fatal("after RunCreated drift replayed")
	}
}
