package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type aggregateSQLiteFixtureV1 struct {
	store        *Store
	path         string
	parent, next task.Task
	children     []task.Task
}

func newAggregateSQLiteFixtureV1(t *testing.T) *aggregateSQLiteFixtureV1 {
	t.Helper()
	ctx := t.Context()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tasks.db")
	store, e := Open(ctx, path, false)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = store.Close() })
	hash := decisionTaskSHA("aggregate workspace")
	criteria := []contract.AcceptanceCriterion{{ID: "first", Statement: "first fixed check", Required: true, Checks: []string{"a-test"}}, {ID: "integration", Statement: "integration fixed check", Required: true, Checks: []string{"b-test"}}}
	parent, e := task.New(hash, task.Definition{Goal: "ordinary aggregate goal", Criteria: criteria}, time.Unix(10, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(ctx, parent); e != nil {
		t.Fatal(e)
	}
	f := &aggregateSQLiteFixtureV1{store: store, path: path, parent: parent}
	var pins []task.GoalAggregateChildPinV1
	for i, criterion := range criteria {
		c, e := task.New(hash, task.Definition{Goal: fmt.Sprintf("ordinary child %d", i), Criteria: []contract.AcceptanceCriterion{criterion}}, time.Unix(20+int64(i), 0).UTC())
		if e != nil {
			t.Fatal(e)
		}
		if e = store.Create(ctx, c); e != nil {
			t.Fatal(e)
		}
		b := task.WorkflowBinding{WorkflowID: domain.NewID("wf"), DefinitionID: "wfl_" + string(c.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: decisionTaskSHA(fmt.Sprintf("definition %d", i)), MediaType: "application/json", Bytes: 20}, ConfigFingerprint: decisionTaskSHA("fixture config"), AuthorizedRevision: 1, MaxModelRequests: 5, ReviewedPlanDigest: decisionTaskSHA(fmt.Sprintf("review plan %d", i))}
		if e = c.PrepareWorkflow(b); e != nil {
			t.Fatal(e)
		}
		if e = store.Commit(ctx, c, nil); e != nil {
			t.Fatal(e)
		}
		c, _, e = store.Read(ctx, c.ID)
		if e != nil {
			t.Fatal(e)
		}
		if e = c.AttachWorkflow(); e != nil {
			t.Fatal(e)
		}
		c.WorkflowBinding.GoalSequenceDigest = decisionTaskSHA("final sequence")
		if e = store.Commit(ctx, c, nil); e != nil {
			t.Fatal(e)
		}
		c, _, e = store.Read(ctx, c.ID)
		if e != nil {
			t.Fatal(e)
		}
		if e = c.RecordProgress(task.Progress{}); e != nil {
			t.Fatal(e)
		}
		evidence := task.Evidence{RunID: domain.NewRunID(), Sequence: 9, EventHash: strings.TrimPrefix(decisionTaskSHA(fmt.Sprintf("review head %d", i)), "sha256:"), AcceptanceDigest: c.Definition.AcceptanceDigest, EvidenceRef: &contract.Ref{SHA256: decisionTaskSHA(fmt.Sprintf("evidence %d", i)), Bytes: 40, MediaType: "application/json"}, WorkflowID: c.WorkflowBinding.WorkflowID}
		if e = c.Transition(task.Completed, &evidence); e != nil {
			t.Fatal(e)
		}
		c.UpdatedAt = time.Unix(40+int64(i), 0).UTC()
		if e = store.Commit(ctx, c, nil); e != nil {
			t.Fatal(e)
		}
		c, _, e = store.Read(ctx, c.ID)
		if e != nil {
			t.Fatal(e)
		}
		digest, e := task.GoalAggregateTaskDigestV1(c)
		if e != nil {
			t.Fatal(e)
		}
		pin := task.GoalAggregateChildPinV1{TaskID: c.ID, TaskRevision: c.Revision, TaskDigest: digest, CriterionID: criterion.ID}
		if e = task.ValidateGoalAggregateChildV1(parent, c, pin); e != nil {
			t.Fatal("typed fixture child", e)
		}
		f.children = append(f.children, c)
		pins = append(pins, pin)
	}
	priorDigest, e := task.GoalAggregateTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	r := task.GoalAggregateAcceptanceV1{Version: 1, ParentTaskID: parent.ID, ParentTaskRevision: 1, WorkspaceHash: hash, StateScopeHash: decisionTaskSHA("physical scope"), PriorTaskDigest: priorDigest, PriorTaskUpdatedAt: parent.UpdatedAt, ParentAcceptanceDigest: parent.Definition.AcceptanceDigest, SequenceDigest: decisionTaskSHA("final sequence"), WorkspaceObservation: decisionTaskSHA("observation"), IntegrationTaskID: pins[1].TaskID, IntegrationTaskRevision: pins[1].TaskRevision, ReviewDigest: decisionTaskSHA("review"), DecisionDigest: decisionTaskSHA("decision"), AcceptedAt: time.Unix(100, 0).UTC(), ReceiptRef: contract.Ref{SHA256: decisionTaskSHA("receipt"), Bytes: 128, MediaType: "application/json"}, Children: pins}
	f.next = parent
	if e = f.next.CompleteGoalAggregateV1(r); e != nil {
		t.Fatal("typed fixture parent", e)
	}
	return f
}
func (f *aggregateSQLiteFixtureV1) digest() string {
	return f.next.GoalAggregateAcceptance.PriorTaskDigest
}
func (f *aggregateSQLiteFixtureV1) raw(t *testing.T, id task.ID) []byte {
	t.Helper()
	var raw []byte
	if e := f.store.db.QueryRowContext(t.Context(), "SELECT body FROM tasks WHERE id=?", id).Scan(&raw); e != nil {
		t.Fatal(e)
	}
	return raw
}
func (f *aggregateSQLiteFixtureV1) assertOriginal(t *testing.T) {
	t.Helper()
	got, a, e := f.store.Read(t.Context(), f.parent.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(got, f.parent) {
		t.Fatal("original parent changed", e, got.Revision)
	}
}
func (f *aggregateSQLiteFixtureV1) commit(t *testing.T) (task.Task, error) {
	return f.store.CommitGoalAggregateCompletionV1(t.Context(), f.next, f.digest())
}
func (f *aggregateSQLiteFixtureV1) addAssignment(t *testing.T, id task.ID) {
	t.Helper()
	a := task.Assignment{ID: domain.NewID("assignment"), Revision: 1, RunID: domain.NewRunID(), SessionID: domain.NewID("session"), CreationEventID: domain.NewID("event"), ConfigFingerprint: decisionTaskSHA("config"), CreatedAt: time.Unix(11, 0).UTC()}
	raw, e := json.Marshal(a)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.store.db.ExecContext(t.Context(), "INSERT INTO assignments(task_id,id,run_id,task_revision,body) VALUES(?,?,?,?,?)", id, a.ID, a.RunID, a.Revision, raw); e != nil {
		t.Fatal(e)
	}
}
func (f *aggregateSQLiteFixtureV1) replaceRow(t *testing.T, c task.Task) {
	t.Helper()
	raw, e := json.Marshal(c)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.store.db.ExecContext(t.Context(), "UPDATE tasks SET revision=?,body=? WHERE id=?", c.Revision, raw, c.ID); e != nil {
		t.Fatal(e)
	}
}

func TestGoalAggregateSQLiteCommitAndHistoricalPinsV1(t *testing.T) {
	f := newAggregateSQLiteFixtureV1(t)
	ctx := t.Context()
	if e := f.store.ValidateGoalAggregateParentReferencesV1(ctx, f.parent.WorkspaceHash, f.parent.ID); e != nil {
		t.Fatal(e)
	}
	before := map[task.ID][]byte{}
	for _, c := range f.children {
		before[c.ID] = f.raw(t, c.ID)
	}
	for _, test := range []struct {
		name string
		run  func() error
	}{
		{"generic-create", func() error { return f.store.Create(ctx, f.next) }},
		{"generic-commit", func() error { return f.store.Commit(ctx, f.next, nil) }},
		{"wrong-prior", func() error {
			_, e := f.store.CommitGoalAggregateCompletionV1(ctx, f.next, decisionTaskSHA("wrong prior"))
			return e
		}},
		{"wrong-child-pin", func() error {
			n := f.next
			r := *n.GoalAggregateAcceptance
			r.Children = append([]task.GoalAggregateChildPinV1(nil), r.Children...)
			r.Children[0].TaskDigest = decisionTaskSHA("wrong child")
			n.GoalAggregateAcceptance = &r
			_, e := f.store.CommitGoalAggregateCompletionV1(ctx, n, f.digest())
			return e
		}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if e := test.run(); !errors.Is(e, task.ErrConflict) {
				t.Fatal("unsafe acceptance", e)
			}
			f.assertOriginal(t)
		})
	}
	got, e := f.commit(t)
	if e != nil || !reflect.DeepEqual(got, f.next) {
		t.Fatal("exact commit", e)
	}
	read, a, e := f.store.Read(ctx, got.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(read, f.next) {
		t.Fatal("exact SQLite read", e)
	}
	for _, c := range f.children {
		if !bytes.Equal(before[c.ID], f.raw(t, c.ID)) {
			t.Fatal("child row changed")
		}
	}
	if _, e = f.commit(t); !errors.Is(e, task.ErrConflict) {
		t.Fatal("duplicate CAS", e)
	}
	downgrade := got
	downgrade.GoalAggregateAcceptance = nil
	downgrade.SchemaVersion = task.SchemaVersion
	downgrade.State = task.Active
	if e = f.store.Commit(ctx, downgrade, nil); !errors.Is(e, task.ErrConflict) {
		t.Fatal("generic downgrade", e)
	}
	if e = f.store.Commit(ctx, got, nil); !errors.Is(e, task.ErrConflict) {
		t.Fatal("generic mutation", e)
	}
	// Unrelated later row is not a dependency of the historical receipt.
	other, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "unrelated ordinary", Acceptance: []string{"manual"}}, time.Unix(110, 0).UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = f.store.Create(ctx, other); e != nil {
		t.Fatal(e)
	}
	cold, a, e := ReadColdTask(ctx, f.path, got.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(cold, f.next) {
		t.Fatal("exact cold", e)
	}
	child := f.children[0]
	child.Progress.Summary = "changed child after original acceptance"
	f.replaceRow(t, child)
	if _, _, e = ReadColdTask(ctx, f.path, got.ID); e == nil {
		t.Fatal("historical parent accepted drifted child")
	}
	t.Log("ordinary child rows unchanged by dedicated parent CAS; later unrelated row allowed on cold; exact child drift rejected")
}

func TestGoalAggregateSQLiteFailClosedV1(t *testing.T) {
	for _, name := range []string{"parent-assignment", "child-assignment", "child-stale", "child-missing", "child-too-late", "unknown-reference", "oversize", "scan-limit", "foreign", "special-reference", "opaque-batch-reference"} {
		t.Run(name, func(t *testing.T) {
			f := newAggregateSQLiteFixtureV1(t)
			ctx := t.Context()
			switch name {
			case "parent-assignment":
				f.addAssignment(t, f.parent.ID)
			case "child-assignment":
				f.addAssignment(t, f.children[0].ID)
			case "child-stale":
				c := f.children[0]
				c.Revision++
				f.replaceRow(t, c)
			case "child-missing":
				if _, e := f.store.db.ExecContext(ctx, "DELETE FROM tasks WHERE id=?", f.children[0].ID); e != nil {
					t.Fatal(e)
				}
			case "child-too-late":
				c := f.children[0]
				c.UpdatedAt = f.next.GoalAggregateAcceptance.AcceptedAt
				f.replaceRow(t, c)
				r := *f.next.GoalAggregateAcceptance
				r.Children = append([]task.GoalAggregateChildPinV1(nil), r.Children...)
				d, e := task.GoalAggregateTaskDigestV1(c)
				if e != nil {
					t.Fatal(e)
				}
				r.Children[0].TaskDigest = d
				f.next = f.parent
				if e = f.next.CompleteGoalAggregateV1(r); e != nil {
					t.Fatal(e)
				}
			case "unknown-reference":
				// Unknown/noncanonical row is not evidence of absent special association.
				if _, e := f.store.db.ExecContext(ctx, "INSERT INTO tasks(id,revision,body)VALUES(?,?,?)", "task_unknown", 1, []byte(`{"schema_version":99}`)); e != nil {
					t.Fatal(e)
				}
			case "oversize":
				if _, e := f.store.db.ExecContext(ctx, "INSERT INTO tasks(id,revision,body)VALUES(?,?,?)", "task_oversized", 1, []byte(strings.Repeat("a", goalAggregateMaxRowBytesV1+1))); e != nil {
					t.Fatal(e)
				}
			case "scan-limit":
				tx, e := f.store.db.BeginTx(ctx, nil)
				if e != nil {
					t.Fatal(e)
				}
				defer tx.Rollback()
				for i := 0; i < goalAggregateReferenceLimitV1-3; i++ {
					c, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "ordinary unrelated limit fixture", Acceptance: []string{"review"}}, time.Unix(5, 0).UTC())
					if e != nil {
						t.Fatal(e)
					}
					raw, e := json.Marshal(c)
					if e != nil {
						t.Fatal(e)
					}
					if _, e = tx.ExecContext(ctx, "INSERT INTO tasks(id,revision,body)VALUES(?,?,?)", c.ID, c.Revision, raw); e != nil {
						t.Fatal(e)
					}
				}
				if e = tx.Commit(); e != nil {
					t.Fatal(e)
				}
				if e = f.store.ValidateGoalAggregateParentReferencesV1(ctx, f.parent.WorkspaceHash, f.parent.ID); e != nil {
					t.Fatal("exact 256 row limit should pass", e)
				}
				c, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "one more ordinary row", Acceptance: []string{"review"}}, time.Unix(5, 0).UTC())
				if e != nil {
					t.Fatal(e)
				}
				if e = f.store.Create(ctx, c); e != nil {
					t.Fatal(e)
				}
			case "foreign":
				c, e := task.New(decisionTaskSHA("foreign"), task.Definition{Goal: "foreign", Acceptance: []string{"review"}}, time.Unix(5, 0).UTC())
				if e != nil {
					t.Fatal(e)
				}
				if e = f.store.Create(ctx, c); e != nil {
					t.Fatal(e)
				}
			case "special-reference":
				c, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "special parent reference", Criteria: []contract.AcceptanceCriterion{{ID: "x", Statement: "special check", Required: true, Checks: []string{"check"}}}}, time.Unix(5, 0).UTC())
				if e != nil {
					t.Fatal(e)
				}
				if e = f.store.Create(ctx, c); e != nil {
					t.Fatal(e)
				}
				b := task.WorkflowBinding{WorkflowID: "wf_task_parallel_v2_decision_v1_" + strings.TrimPrefix(decisionTaskSHA("special workflow"), "sha256:"), PlanMode: task.WorkerDecisionDeliveryBindingModeV1, PreparedGoalSequenceDigest: decisionTaskSHA("sequence"), DefinitionID: "wfl_task_parallel_v2_plan_" + string(c.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: decisionTaskSHA("definition"), Bytes: 10, MediaType: "application/json"}, ConfigFingerprint: decisionTaskSHA("config"), AuthorizedRevision: 1, ReviewedPlanDigest: decisionTaskSHA("plan"), MaxModelRequests: 4, DecisionDelivery: &task.WorkerDecisionDeliveryBindingV1{Version: 1, GoalID: f.parent.ID, GoalRevision: 1, GoalSequenceDigest: decisionTaskSHA("sequence"), StateScopeHash: decisionTaskSHA("state"), ProviderReviewDigest: decisionTaskSHA("provider review"), HandoffSHA256: decisionTaskSHA("handoff"), PreparationReviewDigest: decisionTaskSHA("preparation"), AcceptanceDigest: c.Definition.AcceptanceDigest, DispatchCap: 3}}
				if e = c.PrepareWorkerDecisionDeliveryV1(b); e != nil {
					t.Fatal(e)
				}
				if e = f.store.CommitWorkerDecisionDeliveryPreparationV1(ctx, c); e != nil {
					t.Fatal(e)
				}
			case "opaque-batch-reference":
				c, e := task.New(f.parent.WorkspaceHash, task.Definition{Goal: "opaque existing batch", Criteria: []contract.AcceptanceCriterion{{ID: "x", Statement: "batch check", Required: true, Checks: []string{"check"}}}}, time.Unix(5, 0).UTC())
				if e != nil {
					t.Fatal(e)
				}
				if e = f.store.Create(ctx, c); e != nil {
					t.Fatal(e)
				}
				d := decisionTaskSHA("opaque batch plan")
				b := task.WorkflowBinding{WorkflowID: domain.NewID("wf"), PlanMode: task.GoalParallelBatchBindingModeV1, PreparedGoalSequenceDigest: d, DefinitionID: "wfl_" + string(c.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: decisionTaskSHA("definition"), Bytes: 10, MediaType: "application/json"}, ConfigFingerprint: decisionTaskSHA("config"), AuthorizedRevision: 1, ReviewedPlanDigest: decisionTaskSHA("plan"), MaxModelRequests: 9, GoalParallelBatch: &task.GoalParallelBatchBindingV1{Version: 1, BatchPlanRef: contract.Ref{SHA256: decisionTaskSHA("opaque ref"), Bytes: 10, MediaType: "application/json"}, BatchPlanDomainDigest: d, Ordinal: 1, TargetPinDigest: decisionTaskSHA("target pin")}}
				if e = c.PrepareWorkflow(b); e != nil {
					t.Fatal(e)
				}
				if e = f.store.Commit(ctx, c, nil); e != nil {
					t.Fatal(e)
				}
			}
			switch name {
			case "parent-assignment", "unknown-reference", "oversize", "scan-limit", "foreign", "special-reference", "opaque-batch-reference":
				if e := f.store.ValidateGoalAggregateParentReferencesV1(ctx, f.parent.WorkspaceHash, f.parent.ID); e == nil {
					t.Fatal("unsafe parent reference scan")
				}
			}
			before := f.raw(t, f.parent.ID)
			if _, e := f.commit(t); e == nil {
				t.Fatal("unsafe aggregate committed")
			}
			if !bytes.Equal(before, f.raw(t, f.parent.ID)) {
				t.Fatal("failed CAS changed parent")
			}
		})
	}
}

func TestGoalAggregateSQLiteConcurrentAndReservedFieldV1(t *testing.T) {
	f := newAggregateSQLiteFixtureV1(t)
	ctx := t.Context()
	const n = 12
	var wg sync.WaitGroup
	var mu sync.Mutex
	wins := 0
	ready := make(chan struct{})
	opened := make(chan struct{}, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			store, e := Open(ctx, f.path, false)
			opened <- struct{}{}
			if e != nil {
				t.Error(e)
				return
			}
			defer store.Close()
			<-ready
			if got, e := store.CommitGoalAggregateCompletionV1(ctx, f.next, f.digest()); e == nil {
				if !reflect.DeepEqual(got, f.next) {
					t.Error("wrong winner")
				}
				mu.Lock()
				wins++
				mu.Unlock()
			}
		}()
	}
	for i := 0; i < n; i++ {
		<-opened
	}
	close(ready)
	wg.Wait()
	if wins != 1 {
		t.Fatal("exactly one physical SQLite CAS", wins)
	}
	cold, a, e := ReadColdTask(ctx, f.path, f.parent.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(cold, f.next) {
		t.Fatal(e)
	}
	// A schema8 row remains canonical, including the reserved key. Old ordinary
	// rows with an absent key keep their legacy encoding behavior.
	raw := f.raw(t, f.parent.ID)
	if _, e = f.store.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", append([]byte(" "), raw...), f.parent.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = f.store.Read(ctx, f.parent.ID); e == nil {
		t.Fatal("noncanonical aggregate accepted")
	}
	c := f.children[0]
	raw = f.raw(t, c.ID)
	for _, key := range []string{`"goal_aggregate_acceptance_v1"`, `"GOAL_AGGREGATE_ACCEPTANCE_V1"`, `"goal\u005faggregate_acceptance_v1"`} {
		body := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(","+key+":null}")...)
		if _, e = f.store.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", body, c.ID); e != nil {
			t.Fatal(e)
		}
		if _, _, e = f.store.Read(ctx, c.ID); e == nil {
			t.Fatal("old schema admitted reserved marker", key)
		}
	}
	if _, e = f.store.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", append([]byte(" "), raw...), c.ID); e != nil {
		t.Fatal(e)
	}
	if _, _, e = f.store.Read(ctx, c.ID); e != nil {
		t.Fatal("ordinary legacy JSON compatibility regressed", e)
	}
	t.Log("12 independent SQLite connections, one parent CAS; reserved old marker/alias/null and noncanonical new row rejected")
}
