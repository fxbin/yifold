package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func b215StoredChild(t *testing.T) (string, os.FileInfo, task.Task, task.Task, task.WorkflowBinding) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("native physical child preparation is unsupported on Windows")
	}
	now := time.Now().UTC()
	parent, e := task.New(b193Digest(1), task.Definition{Goal: "synthetic parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}}}, now.Add(-4*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := task.GoalDAGChildTaskDigestV1(parent)
	if e != nil {
		t.Fatal(e)
	}
	g := task.GoalDAGPlanV1{Version: 1, GoalID: parent.ID, GoalRevision: parent.Revision, ParentScopeDigest: b193Digest(10), ParentTaskDigest: pd, AcceptanceDigest: parent.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 8}
	var children []task.Task
	for i, c := range parent.Definition.Criteria {
		childC := c
		childC.ID = "child"
		child, e := task.New(b193Digest(300+i), task.Definition{Goal: "synthetic child", Criteria: []contract.AcceptanceCriterion{childC}}, now.Add(-3*time.Second))
		if e != nil {
			t.Fatal(e)
		}
		d, e := task.GoalDAGChildTaskDigestV1(child)
		if e != nil {
			t.Fatal(e)
		}
		g.Nodes = append(g.Nodes, task.GoalDAGNodeV1{TaskID: child.ID, GoalCriterionID: c.ID, ChildCriterionID: childC.ID, Plan: task.ReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: 2, Digest: b193Digest(100 + i)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(child.ID), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(200 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: child.WorkspaceHash, StateScopeHash: b193Digest(400 + i), PhysicalScopeDigest: b193Digest(500 + i), ConfigFingerprint: b193Digest(600 + i), TaskDigest: d, MaxModelRequests: 4, DependsOn: []task.ID{}})
		children = append(children, child)
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b193Digest(999), now.Add(-2*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	p, e := task.ActivateGoalDAGParentCapacityV1(parent, m, now.Add(-time.Second))
	if e != nil {
		t.Fatal(e)
	}
	child := children[0]
	v, e := task.ReadGoalDAGParentCapacityV1(p)
	if e != nil {
		t.Fatal(e)
	}
	p, e = task.AdvanceGoalDAGParentCapacityV1(p, v.HeadDigest, task.GoalDAGParentCapacityClaimV1, child.ID, nil, now)
	if e != nil {
		t.Fatal(e)
	}
	v, e = task.ReadGoalDAGParentCapacityV1(p)
	if e != nil {
		t.Fatal(e)
	}
	coords := task.GoalDAGNativeWorkerCoordinatesV1{RunID: string(domain.NewRunID()), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), ConfigFingerprint: b193Digest(800), MaxModelRequests: 3}
	b, e := task.NewGoalDAGNativeClaimBindingV1(p, v.HeadDigest, child, coords, nil, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	draft := child
	if e = draft.PrepareGoalDAGNativeClaimV1(b); e != nil {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir = filepath.Join(dir, "private")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tasks.db")
	store, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Create(t.Context(), child); e != nil {
		store.Close()
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return path, pin, child, draft, b
}
func TestGoalDAGNativeChildPrepareB215OldDedicatedFence(t *testing.T) {
	path, pin, prior, draft, _ := b215StoredChild(t)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	store, e := OpenExistingPinned(t.Context(), path, pin)
	if e != nil {
		t.Fatal(e)
	}
	e = store.CommitGoalDAGClaimPreparationV1(t.Context(), draft)
	if ce := store.Close(); ce != nil {
		t.Fatal(ce)
	}
	if e == nil {
		t.Error("old dedicated store actually committed native child")
	}
	after, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if !bytes.Equal(before, after) {
		t.Error("old dedicated route changed original child DB")
	}
	current, a, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(current, prior) {
		t.Error("old dedicated route changed original child", e)
	}
}
func TestGoalDAGNativeChildPrepareB215ExactCAS(t *testing.T) {
	path, pin, prior, draft, _ := b215StoredChild(t)
	result, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
	if e != nil || !result.Confirmed || result.AttemptedRevision != prior.Revision+1 || result.AttemptedTaskDigest == "" || result.AttemptedBindingDigest == "" {
		t.Fatal("actual native child CAS", e)
	}
	current, a, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(current, result.Current) || current.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || current.WorkflowBinding.PlanMode != task.GoalDAGNativeClaimBindingModeV1 || current.WorkflowBinding.Attached {
		t.Fatal("factual exact prepared child", e)
	}
	if _, e = CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft); e == nil {
		t.Fatal("stale native prepare replay")
	}
	names, e := os.ReadDir(filepath.Dir(path))
	if e != nil || len(names) != 1 || names[0].Name() != "tasks.db" {
		t.Fatal("sidecar or additional file", e)
	}
}

func TestGoalDAGNativeChildPrepareB215UnknownCommit(t *testing.T) {
	path, pin, prior, draft, _ := b215StoredChild(t)
	out, e := commitGoalDAGNativeClaimPreparationObservedV1(t.Context(), path, pin, prior, draft, func() error { return errors.New("synthetic lost postcommit acknowledgement") })
	if !errors.Is(e, ErrGoalDAGNativeChildPrepareUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != prior.Revision+1 || out.Current.ID != "" || out.AttemptedTaskDigest == "" {
		t.Fatal("lost committed result not HOLD", e)
	}
	current, a, e := ReadColdTask(t.Context(), path, prior.ID)
	if e != nil || len(a) != 0 || current.Revision != out.AttemptedRevision || current.WorkflowBinding.GoalDAGClaim.NativeParent == nil {
		t.Fatal("actual consumed preparation absent", e)
	}
	if _, e = CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft); e == nil {
		t.Fatal("unknown committed attempt retried")
	}
}
func TestGoalDAGNativeChildPrepareB215ConcurrentAndIdentity(t *testing.T) {
	t.Run("one winner", func(t *testing.T) {
		path, pin, prior, draft, _ := b215StoredChild(t)
		var ready sync.WaitGroup
		ready.Add(2)
		release := make(chan struct{})
		results := make(chan bool, 2)
		for n := 0; n < 2; n++ {
			go func() {
				ready.Done()
				<-release
				out, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
				results <- e == nil && out.Confirmed
			}()
		}
		ready.Wait()
		close(release)
		if a, b := <-results, <-results; a == b {
			t.Fatal("native child CAS did not yield one actual winner", a, b)
		}
		current, a, e := ReadColdTask(t.Context(), path, prior.ID)
		if e != nil || len(a) != 0 || current.Revision != prior.Revision+1 {
			t.Fatal("wrong exact row", e)
		}
	})
	t.Run("hard link", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("native physical pin unsupported")
		}
		path, pin, prior, draft, _ := b215StoredChild(t)
		alias := path + ".synthetic-alias"
		if e := os.Link(path, alias); e != nil {
			t.Fatal(e)
		}
		before, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		out, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
		if e == nil || out.AttemptedRevision != 0 {
			t.Fatal("hardlinked original admitted", e)
		}
		after, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(before, after) {
			t.Fatal("hardlink changed", e)
		}
	})
	t.Run("physical replacement after commit", func(t *testing.T) {
		path, pin, prior, draft, _ := b215StoredChild(t)
		moved := path + ".synthetic-original"
		out, e := commitGoalDAGNativeClaimPreparationObservedV1(t.Context(), path, pin, prior, draft, func() error {
			b, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			if e = os.Rename(path, moved); e != nil {
				return e
			}
			return os.WriteFile(path, b, 0600)
		})
		if !errors.Is(e, ErrGoalDAGNativeChildPrepareUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != prior.Revision+1 {
			t.Fatal("replaced path falsely confirmed", e)
		}
		old, a, e := ReadColdTask(t.Context(), moved, prior.ID)
		if e != nil || len(a) != 0 || old.Revision != prior.Revision+1 {
			t.Fatal("original write not retained", e)
		}
	})
}
func TestGoalDAGNativeChildPrepareB215MalformedAndOldAttach(t *testing.T) {
	t.Run("misplaced hidden anchor", func(t *testing.T) {
		path, pin, prior, _, _ := b215StoredChild(t)
		store, e := OpenExistingPinned(t.Context(), path, pin)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(prior)
		raw = append(raw[:len(raw)-1], []byte(`,"native_parent_v1":null}`)...)
		if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", raw, prior.ID); e != nil {
			store.Close()
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		if _, _, e = ReadColdTask(t.Context(), path, prior.ID); e == nil {
			t.Fatal("hidden reserved anchor treated as ordinary schema1")
		}
	})
	t.Run("old attach", func(t *testing.T) {
		path, pin, prior, draft, _ := b215StoredChild(t)
		out, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
		if e != nil || !out.Confirmed {
			t.Fatal(e)
		}
		current := out.Current
		attachment := dagAttachmentFixtureV1(t, current)
		if e = current.AttachGoalDAGClaimV1(attachment); e == nil {
			t.Fatal("legacy domain attach native child")
		}
		store, e := OpenExistingPinned(t.Context(), path, pin)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.CommitGoalDAGClaimAttachmentV1(t.Context(), current); e == nil {
			store.Close()
			t.Fatal("old storage attach native child")
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		got, a, e := ReadColdTask(t.Context(), path, prior.ID)
		if e != nil || len(a) != 0 || !reflect.DeepEqual(got, out.Current) {
			t.Fatal("old attach changed child", e)
		}
	})
}

func TestGoalDAGNativeChildPrepareB215ModeDiscriminator(t *testing.T) {
	for _, kind := range []string{"naked anchor stripped", "legacy mode with native anchor"} {
		t.Run(kind, func(t *testing.T) {
			path, pin, prior, draft, _ := b215StoredChild(t)
			out, e := CommitGoalDAGNativeClaimPreparationV1(t.Context(), path, pin, prior, draft)
			if e != nil || !out.Confirmed {
				t.Fatal(e)
			}
			current := out.Current
			if kind == "naked anchor stripped" {
				current.WorkflowBinding.GoalDAGClaim.NativeParent = nil
			} else {
				current.WorkflowBinding.PlanMode = task.GoalDAGClaimBindingModeV1
			}
			raw, e := json.Marshal(current)
			if e != nil {
				t.Fatal(e)
			}
			store, e := OpenExistingPinned(t.Context(), path, pin)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", raw, prior.ID); e != nil {
				store.Close()
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, _, e = ReadColdTask(t.Context(), path, prior.ID); e == nil {
				t.Fatal("native marker/mode substitution loaded as old schema9")
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("cold rejection wrote DB", e)
			}
		})
	}
}

func TestGoalDAGNativeChildPrepareB215HiddenModeAlias(t *testing.T) {
	for _, suffix := range []string{`,"workflow_binding":{"plan_mode":"goal-dag-native-claim-v1","plan_mode":""},"workflow_binding":null}`, `,"WORKFLOW_BINDING":{"NATIVE_PARENT_V1":null},"workflow_binding":null}`} {
		path, pin, prior, _, _ := b215StoredChild(t)
		store, e := OpenExistingPinned(t.Context(), path, pin)
		if e != nil {
			t.Fatal(e)
		}
		raw, _ := json.Marshal(prior)
		raw = append(raw[:len(raw)-1], []byte(suffix)...)
		if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", raw, prior.ID); e != nil {
			store.Close()
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		if _, _, e = ReadColdTask(t.Context(), path, prior.ID); e == nil {
			t.Fatal("hidden native mode alias loaded as ordinary schema1")
		}
	}
}
