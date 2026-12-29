package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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

func b193Digest(i int) string { return fmt.Sprintf("sha256:%064x", i) }
func b193Fixture(t *testing.T) (task.Task, task.Task, []task.ID) {
	t.Helper()
	now := time.Now().UTC()
	p, e := task.New(b193Digest(1), task.Definition{Goal: "parent", Criteria: []contract.AcceptanceCriterion{{ID: "a", Statement: "A", Required: true, Checks: []string{"a-check"}}, {ID: "b", Statement: "B", Required: true, Checks: []string{"b-check"}}}}, now.Add(-3*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	d, e := task.GoalDAGChildTaskDigestV1(p)
	if e != nil {
		t.Fatal(e)
	}
	g := task.GoalDAGPlanV1{Version: 1, GoalID: p.ID, GoalRevision: p.Revision, ParentScopeDigest: b193Digest(10), ParentTaskDigest: d, AcceptanceDigest: p.Definition.AcceptanceDigest, MaxParallel: 1, TotalMaxModelRequests: 8}
	ids := []task.ID{task.ID(domain.NewID("task")), task.ID(domain.NewID("task"))}
	for i, id := range ids {
		g.Nodes = append(g.Nodes, task.GoalDAGNodeV1{TaskID: id, GoalCriterionID: []string{"a", "b"}[i], ChildCriterionID: "child", Plan: task.ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: b193Digest(100 + i)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(id), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(200 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: b193Digest(300 + i), StateScopeHash: b193Digest(400 + i), PhysicalScopeDigest: b193Digest(500 + i), ConfigFingerprint: b193Digest(600 + i), TaskDigest: b193Digest(700 + i), MaxModelRequests: 4, DependsOn: []task.ID{}})
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b193Digest(99), now.Add(-2*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	q, e := task.ActivateGoalDAGParentCapacityV1(p, m, now.Add(-time.Second))
	if e != nil {
		t.Fatal(e)
	}
	return p, q, ids
}
func TestGoalDAGParentNativeGenericCreateB193(t *testing.T) {
	_, q, _ := b193Fixture(t)
	path := filepath.Join(t.TempDir(), "tasks.db")
	s, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if e = s.Create(t.Context(), q); e == nil {
		t.Fatal("generic Create inserted valid reserved native schema10 parent")
	}
	if _, _, e = s.Read(t.Context(), q.ID); e == nil {
		t.Fatal("generic reserved row persisted")
	}
}

func b193Stored(t *testing.T) (string, GoalDAGParentCapacityPinV1, task.Task, task.Task, []task.ID) {
	t.Helper()
	p, q, ids := b193Fixture(t)
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	dir = filepath.Join(dir, "private")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "tasks.db")
	s, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Create(t.Context(), p); e != nil {
		t.Fatal(e)
	}
	if e = s.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, info)
	if runtime.GOOS == "windows" {
		if e == nil {
			t.Fatal("unsupported Windows native pin admitted")
		}
		t.Skip("native parent identity unsupported on Windows; old generic tests remain active")
	}
	if e != nil {
		d, _ := os.Lstat(dir)
		t.Fatalf("private pin: dir=%s file=%s error=%v", d.Mode(), info.Mode(), e)
	}
	return path, pin, p, q, ids
}
func b193View(t *testing.T, p task.Task) task.GoalDAGParentCapacityViewV1 {
	t.Helper()
	r, e := task.ReadGoalDAGParentCapacityV1(p)
	if e != nil || !r.ReviewOnly {
		t.Fatal(r, e)
	}
	return r
}
func b193Candidate(t *testing.T, p task.Task, kind string, id task.ID, ask *task.GoalDAGParentCapacityAskV1) task.Task {
	t.Helper()
	v := b193View(t, p)
	q, e := task.AdvanceGoalDAGParentCapacityV1(p, v.HeadDigest, kind, id, ask, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	return q
}
func b193Commit(t *testing.T, pin GoalDAGParentCapacityPinV1, p, q task.Task) task.Task {
	t.Helper()
	r, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, p, q)
	if e != nil || !r.Confirmed || r.AttemptedRevision != q.Revision || r.AttemptedHead != b193View(t, q).HeadDigest || !reflect.DeepEqual(r.Current, q) {
		t.Fatalf("exact commit: %+v %v", r, e)
	}
	return r.Current
}
func b193Claim(t *testing.T, p task.Task, id task.ID) task.GoalDAGParentCapacityClaimViewV1 {
	t.Helper()
	for _, r := range b193View(t, p).Claims {
		if r.TaskID == id {
			return r
		}
	}
	t.Fatal("claim absent")
	return task.GoalDAGParentCapacityClaimViewV1{}
}
func b193Ask(t *testing.T, p task.Task, id task.ID, i int) task.GoalDAGParentCapacityAskV1 {
	c := b193Claim(t, p, id)
	return task.GoalDAGParentCapacityAskV1{ObservationEpochDigest: b193Digest(800 + i), ChildTaskRevision: 3, ChildTaskDigest: b193Digest(810 + i), ChildBindingDigest: b193Digest(820 + i), PhysicalScopeDigest: c.PhysicalScopeDigest, WorkflowID: task.GoalDAGClaimWorkflowIDV1(c.ClaimDigest), WorkflowSequence: 2, WorkflowEventHash: b193Digest(830 + i), RunID: string(domain.NewID("run")), CreationEventID: string(domain.NewID("evt")), AskSequence: 7, AskEventHash: b193Digest(840 + i), OperationID: string(domain.NewID("op")), Fingerprint: b193Digest(850 + i), QuiescenceDigest: b193Digest(860 + i)}
}
func TestGoalDAGParentNativeCASB193Lifecycle(t *testing.T) {
	path, pin, p, q, ids := b193Stored(t)
	q = b193Commit(t, pin, p, q)
	a, b := ids[0], ids[1]
	q = b193Commit(t, pin, q, b193Candidate(t, q, task.GoalDAGParentCapacityClaimV1, a, nil))
	askA := b193Ask(t, q, a, 1)
	q = b193Commit(t, pin, q, b193Candidate(t, q, task.GoalDAGParentCapacityParkV1, a, &askA))
	v := b193View(t, q)
	if v.ActiveSlots != 0 || v.ClaimedModelRequests != 4 {
		t.Fatal(v)
	}
	q = b193Commit(t, pin, q, b193Candidate(t, q, task.GoalDAGParentCapacityClaimV1, b, nil))
	v = b193View(t, q)
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 8 {
		t.Fatal(v)
	}
	askA.ObservationEpochDigest = b193Digest(901)
	if _, e := task.AdvanceGoalDAGParentCapacityV1(q, v.HeadDigest, task.GoalDAGParentCapacityReacquireV1, a, &askA, time.Now().UTC()); e == nil {
		t.Fatal("A reacquired beyond cap")
	}
	askB := b193Ask(t, q, b, 2)
	q = b193Commit(t, pin, q, b193Candidate(t, q, task.GoalDAGParentCapacityParkV1, b, &askB))
	q = b193Commit(t, pin, q, b193Candidate(t, q, task.GoalDAGParentCapacityReacquireV1, a, &askA))
	v = b193View(t, q)
	if v.ActiveSlots != 1 || v.ClaimedModelRequests != 8 || len(v.Claims) != 2 || b193Claim(t, q, a).Parked || !b193Claim(t, q, b).Parked {
		t.Fatal(v)
	}
	// Generic reads retain factual marker; generic writes and assignment cannot erase it.
	store, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	got, as, e := store.Read(t.Context(), q.ID)
	if e != nil || len(as) != 0 || !reflect.DeepEqual(got, q) {
		t.Fatal("generic read", e)
	}
	if e = store.Commit(t.Context(), q, nil); e == nil {
		t.Fatal("generic reserve mutation")
	}
	downgrade := p
	downgrade.Revision = q.Revision
	downgrade.UpdatedAt = q.UpdatedAt
	assignment := task.Assignment{ID: "synthetic", Revision: q.Revision, RunID: "run_synthetic", SessionID: "session_synthetic"}
	if e = store.Commit(t.Context(), downgrade, &assignment); e == nil {
		t.Fatal("generic downgrade/assignment")
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	got, e = ReadColdGoalDAGParentCapacityV1(t.Context(), pin, q.ID, q.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(got, q) {
		t.Fatal("exact cold", e)
	}
	if _, e = ReadColdGoalDAGParentCapacityV1(t.Context(), pin, q.ID, q.Revision-1, v.HeadDigest); e == nil {
		t.Fatal("wrong current revision")
	}
	if _, e = ReadColdGoalDAGParentCapacityV1(t.Context(), pin, q.ID, q.Revision, b193Digest(999)); e == nil {
		t.Fatal("wrong head")
	}
	after, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	raw2, e := os.ReadFile(path)
	if e != nil || !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || !bytes.Equal(raw, raw2) {
		t.Fatal("cold read mutated DB", e)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
			t.Fatal("sidecar", suffix, e)
		}
	}
}
func TestGoalDAGParentNativeCASB193ConcurrencyAndUnknown(t *testing.T) {
	t.Run("concurrent original cap", func(t *testing.T) {
		_, pin, p, q, ids := b193Stored(t)
		q = b193Commit(t, pin, p, q)
		candidates := []task.Task{b193Candidate(t, q, task.GoalDAGParentCapacityClaimV1, ids[0], nil), b193Candidate(t, q, task.GoalDAGParentCapacityClaimV1, ids[1], nil)}
		var wg sync.WaitGroup
		ch := make(chan GoalDAGParentCapacityCommitV1, 2)
		start := make(chan struct{})
		for _, n := range candidates {
			wg.Add(1)
			go func(next task.Task) {
				defer wg.Done()
				<-start
				r, _ := CommitGoalDAGParentCapacityV1(t.Context(), pin, q, next)
				ch <- r
			}(n)
		}
		close(start)
		wg.Wait()
		close(ch)
		confirmed := 0
		for r := range ch {
			if r.Confirmed {
				confirmed++
			}
		}
		current, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, q.ID, 0, "")
		if e != nil {
			t.Fatal(e)
		}
		v := b193View(t, current)
		t.Logf("actual durable claims=%d confirmations=%d active=%d requests=%d", len(v.Claims), confirmed, v.ActiveSlots, v.ClaimedModelRequests)
		if confirmed > 1 || current.Revision != q.Revision+1 || len(v.Claims) != 1 || v.ActiveSlots != 1 || v.ClaimedModelRequests != 4 {
			t.Fatal("concurrent native CAS", confirmed, v)
		}
		for _, n := range candidates {
			if _, e = CommitGoalDAGParentCapacityV1(t.Context(), pin, q, n); e == nil {
				t.Fatal("stale claim replay")
			}
		}
	})
	t.Run("commit acknowledgement lost", func(t *testing.T) {
		_, pin, p, q, ids := b193Stored(t)
		q = b193Commit(t, pin, p, q)
		n := b193Candidate(t, q, task.GoalDAGParentCapacityClaimV1, ids[0], nil)
		lost := errors.New("synthetic after native commit ack loss")
		r, e := commitGoalDAGParentCapacityObservedV1(t.Context(), pin, q, n, func() error { return lost })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || !errors.Is(e, lost) || r.Confirmed || r.AttemptedRevision != n.Revision || r.AttemptedHead != b193View(t, n).HeadDigest || r.Current.ID != "" {
			t.Fatal("unknown commit receipt", r, e)
		}
		observed, e := ReadColdGoalDAGParentCapacityV1(t.Context(), pin, n.ID, n.Revision, r.AttemptedHead)
		if e != nil || !reflect.DeepEqual(observed, n) {
			t.Fatal("unknown native commit not observed", e)
		}
		if _, e = CommitGoalDAGParentCapacityV1(t.Context(), pin, q, n); e == nil {
			t.Fatal("unknown replay")
		}
	})
}
func TestGoalDAGParentNativeCASB193RawAndScopeHolds(t *testing.T) {
	p, q, _ := b193Fixture(t)
	ordinary, e := json.Marshal(p)
	if e != nil {
		t.Fatal(e)
	}
	for _, extra := range []string{`"goal_dag_parent_authority_v1":null`, `"GOAL_DAG_PARENT_AUTHORITY_V1":null`, `"goal_dag_parent_authority_v1":{}, "goal_dag_parent_authority_v1":null`, `"schema_version":10,"schema_version":1`} {
		raw := append(append([]byte(nil), ordinary[:len(ordinary)-1]...), []byte(","+extra+"}")...)
		if _, e = decodeTask(raw, p.ID, p.Revision); e == nil {
			t.Fatal("hidden reserved raw accepted", extra)
		}
	}
	reserved, e := json.Marshal(q)
	if e != nil {
		t.Fatal(e)
	}
	bad := append(append([]byte(nil), reserved[:len(reserved)-1]...), []byte(`,"future_unknown":1}`)...)
	if _, e = decodeTask(bad, q.ID, q.Revision); e == nil {
		t.Fatal("unknown reserved member")
	}
	t.Run("native raw hidden row", func(t *testing.T) {
		path, _, p, _, _ := b193Stored(t)
		s, e := Open(t.Context(), path, false)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		raw, e := json.Marshal(p)
		if e != nil {
			t.Fatal(e)
		}
		corrupt := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(`,"GOAL_DAG_PARENT_AUTHORITY_V1":null,"schema_version":10,"schema_version":1}`)...)
		if _, e = s.db.ExecContext(t.Context(), `UPDATE tasks SET body=? WHERE id=?`, corrupt, p.ID); e != nil {
			t.Fatal(e)
		}
		if _, _, e = s.Read(t.Context(), p.ID); e == nil {
			t.Fatal("raw hidden reserved row read")
		}
		if e = s.Commit(t.Context(), p, nil); e == nil {
			t.Fatal("raw hidden reserved row overwritten")
		}
		var got []byte
		if e = s.db.QueryRowContext(t.Context(), `SELECT body FROM tasks WHERE id=?`, p.ID).Scan(&got); e != nil || !bytes.Equal(got, corrupt) {
			t.Fatal("failed generic overwrite changed raw row", e)
		}
	})

	for _, name := range []string{"sidecar", "extra trigger", "foreign assignment", "same-byte replacement", "hardlink alias", "new mixed sibling", "wrong pin path"} {
		t.Run(name, func(t *testing.T) {
			path, pin, p, q, ids := b193Stored(t)
			if name == "foreign assignment" || name == "new mixed sibling" {
				q = b193Commit(t, pin, p, q)
				p = q
				q = b193Candidate(t, p, task.GoalDAGParentCapacityClaimV1, ids[0], nil)
			}
			switch name {
			case "sidecar":
				if e = os.WriteFile(path+"-journal", []byte("synthetic"), 0600); e != nil {
					t.Fatal(e)
				}
			case "hardlink alias":
				alias := filepath.Join(filepath.Dir(path), "synthetic-hardlink.db")
				if e = os.Link(path, alias); e != nil {
					t.Fatal(e)
				}
				if _, e = ObserveGoalDAGParentCapacityPinV1(path, pin.file); e == nil {
					t.Fatal("hardlinked original repinned")
				}
				if _, e = ObserveGoalDAGParentCapacityPinV1(alias, pin.file); e == nil {
					t.Fatal("hardlink alias repinned")
				}
			case "same-byte replacement":
				data, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, data, 0600); e != nil {
					t.Fatal(e)
				}
			case "wrong pin path":
				alias := filepath.Join(filepath.Dir(path), "alias.db")
				if e = os.Symlink(path, alias); e != nil {
					t.Fatal(e)
				}
				if _, e = ObserveGoalDAGParentCapacityPinV1(alias, pin.file); e == nil {
					t.Fatal("symlink alias pinned")
				}
				return
			default:
				s, e := Open(t.Context(), path, false)
				if e != nil {
					t.Fatal(e)
				}
				switch name {
				case "extra trigger":
					_, e = s.db.ExecContext(t.Context(), `CREATE TRIGGER extra_guard BEFORE UPDATE ON tasks BEGIN SELECT 1; END`)
				case "foreign assignment":
					_, e = s.db.ExecContext(t.Context(), `INSERT INTO assignments(task_id,id,run_id,task_revision,body) VALUES(?,?,?,?,?)`, p.ID, "a", "run_fake", 1, []byte("{}"))
					if e == nil {
						if _, _, re := s.Read(t.Context(), p.ID); re == nil {
							t.Fatal("reserved row with assignment read")
						}
					}
				case "new mixed sibling":
					sibling, se := task.New(p.WorkspaceHash, task.Definition{Goal: "other", Acceptance: []string{"x"}}, time.Now().UTC())
					if se != nil {
						t.Fatal(se)
					}
					if se = s.Create(t.Context(), sibling); se != nil {
						t.Fatal(se)
					}
					sibling.WorkflowBinding = &task.WorkflowBinding{WorkflowID: "foreign"}
					raw, se := json.Marshal(sibling)
					if se != nil {
						t.Fatal(se)
					}
					_, e = s.db.ExecContext(t.Context(), `UPDATE tasks SET body=? WHERE id=?`, raw, sibling.ID)
				}
				if e != nil {
					t.Fatal(e)
				}
				if e = s.Close(); e != nil {
					t.Fatal(e)
				}
			}
			r, e := CommitGoalDAGParentCapacityV1(t.Context(), pin, p, q)
			if e == nil || r.Confirmed {
				t.Fatal("unsafe native CAS", r, e)
			}
		})
	}
}
