//go:build darwin || linux

package sqlite

import (
	"bytes"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sync"
	"testing"
	"time"
)

type b392Child struct {
	path   string
	pin    os.FileInfo
	row    task.Task
	before []byte
}
type b392Fixture struct {
	parent      *b378Fixture
	children    []b392Child
	head        string
	parentBytes []byte
	parentFile  os.FileInfo
}

func b392New(t *testing.T, ttl time.Duration) *b392Fixture {
	t.Helper()
	path, pin, parent, policy, children := b392FourOriginal(t)
	row := b373Claimed(t, pin, parent, policy)
	at := time.Now().UTC()
	g := b373SyntheticGrant(t, row, at, at, at.Add(ttl))
	issue := b373Issue(t, row, g, at)
	out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, issue)
	if e != nil || !out.Confirmed {
		t.Fatal("actual issue", e)
	}
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		t.Fatal(e)
	}
	f := &b378Fixture{path: path, ledger: filepath.Join(filepath.Dir(path), name), pin: pin, row: out.Current, grant: g}
	f.createGenesis(t)
	next := f.candidate(t)
	res, e := CommitGoalDAGNativeWindowScopeBindV2(t.Context(), pin, f.row, next)
	if e != nil || !res.Confirmed {
		t.Fatal("actual original bind6", e)
	}
	f.row = res.Current
	v := b193View(t, f.row)
	if v.Sequence != 6 {
		t.Fatal("native bind6")
	}
	pbytes, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	pp, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	cs := make([]b392Child, len(children))
	for i, c := range children {
		dir, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		dir = filepath.Join(dir, "private")
		if e = os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		cp := filepath.Join(dir, "tasks.db")
		store, e := Open(t.Context(), cp, false)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.Create(t.Context(), c); e != nil {
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		info, e := os.Lstat(cp)
		if e != nil {
			t.Fatal(e)
		}
		b, e := os.ReadFile(cp)
		if e != nil {
			t.Fatal(e)
		}
		cs[i] = b392Child{cp, info, c, b}
	}
	// Canonical original claim order, not fresh synthetic IDs; two other
	// original children stay separate and unchanged.
	selected := []b392Child{}
	for _, cl := range v.WindowClaimsV2 {
		for _, c := range cs {
			if c.row.ID == cl.Claim.TaskID {
				selected = append(selected, c)
			}
		}
	}
	if len(selected) != 2 {
		t.Fatal("actual selected roots")
	}
	for _, c := range cs {
		if c.row.ID != selected[0].row.ID && c.row.ID != selected[1].row.ID {
			selected = append(selected, c)
		}
	}
	return &b392Fixture{f, selected, v.HeadDigest, pbytes, pp}
}
func (f *b392Fixture) draft(t *testing.T, i int) task.Task {
	t.Helper()
	c := f.children[i].row
	b, e := task.NewGoalDAGNativeWindowClaimBindingV2(f.parent.row, f.head, c, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	if e = c.PrepareGoalDAGNativeWindowClaimV2(b); e != nil {
		t.Fatal(e)
	}
	return c
}
func (f *b392Fixture) verifyParent(t *testing.T) {
	t.Helper()
	p := f.parent
	actual, e := ReadColdGoalDAGParentCapacityV1(t.Context(), p.pin, p.row.ID, p.row.Revision, f.head)
	if e != nil || !reflect.DeepEqual(actual, p.row) {
		t.Fatal("parent drift", e)
	}
	b, e := os.ReadFile(p.path)
	st, se := os.Lstat(p.path)
	if e != nil || se != nil || !bytes.Equal(b, f.parentBytes) || !os.SameFile(st, f.parentFile) || st.Mode() != f.parentFile.Mode() || !st.ModTime().Equal(f.parentFile.ModTime()) {
		t.Fatal("parent bytes/meta changed")
	}
	p.checkGenesis(t)
}
func b392ChildUnchanged(t *testing.T, c b392Child) {
	t.Helper()
	b, e := os.ReadFile(c.path)
	st, se := os.Lstat(c.path)
	if e != nil || se != nil || !bytes.Equal(b, c.before) || !os.SameFile(st, c.pin) || st.Mode() != c.pin.Mode() || !st.ModTime().Equal(c.pin.ModTime()) {
		t.Fatal("untouched child changed", e, se)
	}
	actual, a, e := ReadColdTask(t.Context(), c.path, c.row.ID)
	if e != nil || len(a) != 0 || !reflect.DeepEqual(actual, c.row) {
		t.Fatal("untouched exact row", e)
	}
}
func b392ReadPrepared(t *testing.T, c b392Child, d task.Task) task.Task {
	t.Helper()
	d.Revision++
	actual, a, e := ReadColdTask(t.Context(), c.path, c.row.ID)
	st, se := os.Lstat(c.path)
	if e != nil || se != nil || len(a) != 0 || !reflect.DeepEqual(actual, d) || actual.WorkflowBinding.Attached || !os.SameFile(st, c.pin) || st.Mode() != c.pin.Mode() {
		t.Fatal("actual prepared identity", e, se)
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, e = os.Lstat(c.path + suffix); !os.IsNotExist(e) {
			t.Fatal("sidecar", e)
		}
	}
	return actual
}

func b392FourOriginal(t *testing.T) (string, GoalDAGParentCapacityPinV1, task.Task, task.GoalDAGNativeWindowPolicyV2, []task.Task) {
	t.Helper()
	now := time.Now().UTC()
	criteria := []contract.AcceptanceCriterion{}
	for _, id := range []string{"a", "b", "c", "d"} {
		criteria = append(criteria, contract.AcceptanceCriterion{ID: id, Statement: "criterion " + id, Required: true, Checks: []string{"check"}})
	}
	original, e := task.New(b193Digest(2101), task.Definition{Goal: "synthetic four-node window", Criteria: criteria}, now.Add(-3*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	digest, e := task.GoalDAGChildTaskDigestV1(original)
	if e != nil {
		t.Fatal(e)
	}
	g := task.GoalDAGPlanV1{Version: 1, GoalID: original.ID, GoalRevision: original.Revision, ParentScopeDigest: b193Digest(2102), ParentTaskDigest: digest, AcceptanceDigest: original.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 16}
	var ids []task.ID
	var children []task.Task
	var childDigests []string
	for i, criterion := range criteria {
		criterion.ID = "child"
		child, e := task.New(b193Digest(2400+i), task.Definition{Goal: "synthetic original child", Criteria: []contract.AcceptanceCriterion{criterion}}, now.Add(-2*time.Second))
		if e != nil {
			t.Fatal(e)
		}
		d, e := task.GoalDAGChildTaskDigestV1(child)
		if e != nil {
			t.Fatal(e)
		}
		children = append(children, child)
		childDigests = append(childDigests, d)
		ids = append(ids, child.ID)
	}
	for i, id := range ids {
		deps := []task.ID{}
		if i == 2 {
			deps = []task.ID{ids[0]}
		}
		if i == 3 {
			deps = []task.ID{ids[1]}
		}
		g.Nodes = append(g.Nodes, task.GoalDAGNodeV1{TaskID: id, GoalCriterionID: criteria[i].ID, ChildCriterionID: "child", Plan: task.ReviewAnchor{TaskRevision: 1, DefinitionRevision: 2, Digest: b193Digest(2200 + i)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(id), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(2300 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: b193Digest(2400 + i), StateScopeHash: b193Digest(2500 + i), PhysicalScopeDigest: b193Digest(2600 + i), ConfigFingerprint: b193Digest(2700 + i), TaskDigest: childDigests[i], MaxModelRequests: 4, DependsOn: deps})
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(g, "synthetic_operator", b193Digest(2900), now.Add(-2*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	parent, e := task.ActivateGoalDAGParentCapacityV1(original, m, now.Add(-time.Second))
	if e != nil {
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
	if e = store.Create(t.Context(), original); e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, info)
	if runtime.GOOS == "windows" {
		if e == nil {
			t.Fatal("unsupported native parent pin")
		}
		t.Skip("existing Windows unsupported")
	}
	if e != nil {
		t.Fatal(e)
	}
	parent = b193Commit(t, pin, original, parent)
	var members []task.GoalDAGParentNativeMemberV1
	for i, node := range m.Graph.Nodes {
		nd, e := node.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{"worker", "reviewer"} {
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: node.WorkspaceHash, TaskID: string(node.TaskID), TaskRevision: node.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b193Digest(3000 + i*2 + j), ToolManifestDigest: b193Digest(3100 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: node.PhysicalScopeDigest, ReviewedPlanDigest: node.Plan.Digest, MaxModelRequests: 2, PatchLeaf: leaf})
		}
	}
	p, e := task.NewGoalDAGNativeWindowPolicyV2(m, b193Digest(3200), m.Principal, time.Now().UTC(), now.Add(20*time.Minute), 4, 30, members)
	if e != nil {
		t.Fatal(e)
	}
	return path, pin, parent, p, children
}

func (f *b392Fixture) commit(t *testing.T, i int, d task.Task) (GoalDAGNativeChildPrepareCommitV1, error) {
	t.Helper()
	c := f.children[i]
	return CommitGoalDAGNativeWindowClaimPreparationV2(t.Context(), f.parent.pin, f.parent.row, f.head, c.path, c.pin, c.row, d)
}
func TestB392ActualOriginalSelectedChildrenPreparedOnce(t *testing.T) {
	f := b392New(t, 4*time.Minute)
	for i := 0; i < 2; i++ {
		c := f.children[i]
		d := f.draft(t, i)
		// Old ingress remains denied on the same actual original child DB.
		old, err := CommitGoalDAGNativeClaimPreparationV1(t.Context(), c.path, c.pin, c.row, d)
		if err == nil || old.AttemptedRevision != 0 {
			t.Fatal("old mode admitted")
		}
		store, e := OpenExistingPinned(t.Context(), c.path, c.pin)
		if e != nil {
			t.Fatal(e)
		}
		for _, action := range []task.GoalParallelBatchCASActionV1{task.GoalDAGClaimCASPrepareV1, task.GoalDAGNativeWindowClaimCASPrepareV2, task.GoalParallelBatchCASOrdinaryV1} {
			if store.commit(t.Context(), d, nil, action) == nil {
				t.Fatal("direct private action without one-use witness", action)
			}
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		b392ChildUnchanged(t, c)
		out, e := f.commit(t, i, d)
		if e != nil || !out.Confirmed || out.AttemptedRevision != c.row.Revision+1 {
			t.Fatal("exact selected CAS", i, e)
		}
		actual := b392ReadPrepared(t, c, d)
		if !reflect.DeepEqual(actual, out.Current) {
			t.Fatal("readback mismatch")
		}
		b, e := os.ReadFile(c.path)
		if e != nil {
			t.Fatal(e)
		}
		dup, e := f.commit(t, i, d)
		if e == nil || dup.AttemptedRevision != 0 {
			t.Fatal("replay/adopt")
		}
		after, e := os.ReadFile(c.path)
		if e != nil || !bytes.Equal(b, after) {
			t.Fatal("duplicate changed row")
		}
		for j := i + 1; j < len(f.children); j++ {
			b392ChildUnchanged(t, f.children[j])
		}
		f.verifyParent(t)
	}
	for i := 2; i < len(f.children); i++ {
		if _, e := task.NewGoalDAGNativeWindowClaimBindingV2(f.parent.row, f.head, f.children[i].row, time.Now().UTC()); e == nil {
			t.Fatal("dependent candidate")
		}
		b392ChildUnchanged(t, f.children[i])
	}
}
func TestB392ActualDenialsNoWrite(t *testing.T) {
	f := b392New(t, 4*time.Minute)
	c := f.children[0]
	d := f.draft(t, 0)
	wrong := f.children[1]
	wrongp := f.parent.row
	wrongp.Revision--
	for _, name := range []string{"wrong head", "stale parent", "wrong child pin", "cross child", "alternate parent pin", "linked child", "sidecar", "wrong mode"} {
		t.Run(name, func(t *testing.T) {
			p, pp, h, cp, pin, prior, draft := f.parent.row, f.parent.pin, f.head, c.path, c.pin, c.row, d
			switch name {
			case "wrong head":
				h = b193Digest(9999)
			case "stale parent":
				p = wrongp
			case "wrong child pin":
				pin = wrong.pin
			case "cross child":
				cp, pin = wrong.path, wrong.pin
			case "alternate parent pin":
				var e error
				pp, e = ObserveGoalDAGParentCapacityPinV1(wrong.path, wrong.pin)
				if e != nil {
					t.Fatal(e)
				}
			case "linked child":
				if e := os.Link(c.path, c.path+".alias"); e != nil {
					t.Fatal(e)
				}
				defer os.Remove(c.path + ".alias")
			case "sidecar":
				if e := os.WriteFile(c.path+"-wal", []byte("synthetic"), 0600); e != nil {
					t.Fatal(e)
				}
				defer os.Remove(c.path + "-wal")
			case "wrong mode":
				var e error
				draft, e = windowPrepareCopyV2(d)
				if e != nil {
					t.Fatal(e)
				}
				draft.WorkflowBinding.PlanMode = task.GoalDAGNativeClaimBindingModeV1
			}
			out, e := CommitGoalDAGNativeWindowClaimPreparationV2(t.Context(), pp, p, h, cp, pin, prior, draft)
			if e == nil || out.AttemptedRevision != 0 || out.Confirmed {
				t.Fatal("denial admitted", e)
			}
			b, e := os.ReadFile(c.path)
			if e != nil || !bytes.Equal(b, c.before) {
				t.Fatal("denial changed original")
			}
		})
	}
	for _, c := range f.children {
		b392ChildUnchanged(t, c)
	}
	f.verifyParent(t)
}
func TestB392AssignedOriginalAndRawAliasHold(t *testing.T) {
	t.Run("assignment", func(t *testing.T) {
		f := b392New(t, 4*time.Minute)
		c := f.children[0]
		d := f.draft(t, 0)
		store, e := OpenExistingPinned(t.Context(), c.path, c.pin)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.db.ExecContext(t.Context(), "INSERT INTO assignments(task_id,id,run_id,task_revision,body) VALUES(?,?,?,?,?)", c.row.ID, domain.NewID("assignment"), domain.NewRunID(), c.row.Revision, []byte("{}")); e != nil {
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		before, e := os.ReadFile(c.path)
		if e != nil {
			t.Fatal(e)
		}
		out, e := f.commit(t, 0, d)
		if e == nil || out.AttemptedRevision != 0 {
			t.Fatal("assigned original admitted", e)
		}
		after, e := os.ReadFile(c.path)
		if e != nil || !bytes.Equal(before, after) {
			t.Fatal("assigned original changed")
		}
		f.verifyParent(t)
	})
	t.Run("raw alias after native prepare", func(t *testing.T) {
		f := b392New(t, 4*time.Minute)
		c := f.children[0]
		d := f.draft(t, 0)
		out, e := f.commit(t, 0, d)
		if e != nil || !out.Confirmed {
			t.Fatal(e)
		}
		row := b392ReadPrepared(t, c, d)
		store, e := OpenExistingPinned(t.Context(), c.path, c.pin)
		if e != nil {
			t.Fatal(e)
		}
		var raw []byte
		if e = store.db.QueryRowContext(t.Context(), "SELECT body FROM tasks WHERE id=?", row.ID).Scan(&raw); e != nil {
			t.Fatal(e)
		}
		tampered := bytes.Replace(raw, []byte(`"window_v2":`), []byte(`"Window_V2":`), 1)
		if bytes.Equal(raw, tampered) {
			t.Fatal("fixture alias not inserted")
		}
		if _, e = store.db.ExecContext(t.Context(), "UPDATE tasks SET body=? WHERE id=?", tampered, row.ID); e != nil {
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		before, e := os.ReadFile(c.path)
		if e != nil {
			t.Fatal(e)
		}
		if _, _, e = ReadColdTask(t.Context(), c.path, row.ID); e == nil {
			t.Fatal("noncanonical raw alias read")
		}
		dup, e := f.commit(t, 0, d)
		if e == nil || dup.AttemptedRevision != 0 {
			t.Fatal("alias adopted")
		}
		after, e := os.ReadFile(c.path)
		if e != nil || !bytes.Equal(before, after) {
			t.Fatal("alias changed")
		}
		f.verifyParent(t)
	})
}
func TestB392ConcurrentAndLostAckOriginal(t *testing.T) {
	t.Run("one winner", func(t *testing.T) {
		f := b392New(t, 4*time.Minute)
		c := f.children[0]
		d := f.draft(t, 0)
		var wg sync.WaitGroup
		wg.Add(2)
		start := make(chan struct{})
		results := make(chan bool, 2)
		for range 2 {
			go func() { wg.Done(); <-start; out, e := f.commit(t, 0, d); results <- e == nil && out.Confirmed }()
		}
		wg.Wait()
		close(start)
		a, b := <-results, <-results
		if a == b {
			t.Fatal("one actual CAS winner", a, b)
		}
		b392ReadPrepared(t, c, d)
		f.verifyParent(t)
	})
	t.Run("ack loss", func(t *testing.T) {
		f := b392New(t, 4*time.Minute)
		c := f.children[0]
		d := f.draft(t, 0)
		called := false
		out, e := commitGoalDAGNativeWindowClaimPreparationObservedV2(t.Context(), f.parent.pin, f.parent.row, f.head, c.path, c.pin, c.row, d, func() error {
			called = true
			b392ReadPrepared(t, c, d)
			return errors.New("synthetic lost acknowledgement")
		})
		if !called || !errors.Is(e, ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2) || out.Confirmed || out.AttemptedRevision != c.row.Revision+1 {
			t.Fatal("unknown write falsely confirmed", e)
		}
		b392ReadPrepared(t, c, d)
		b, e := os.ReadFile(c.path)
		if e != nil {
			t.Fatal(e)
		}
		repeat, e := f.commit(t, 0, d)
		if e == nil || repeat.AttemptedRevision != 0 {
			t.Fatal("unknown replay")
		}
		after, e := os.ReadFile(c.path)
		if e != nil || !bytes.Equal(b, after) {
			t.Fatal("unknown replay changed row")
		}
		f.verifyParent(t)
		for i := 1; i < len(f.children); i++ {
			b392ChildUnchanged(t, f.children[i])
		}
	})
}
func TestB392ActualExpiryAfterCommit(t *testing.T) {
	f := b392New(t, 150*time.Second)
	c := f.children[0]
	d := f.draft(t, 0)
	deadline := d.WorkflowBinding.GoalDAGClaim.NativeParent.ExpiresAt
	started := f.parent.grant.Review.IssuedAt
	bindAt := f.parent.row.UpdatedAt
	if deadline.Sub(started) != 150*time.Second || deadline.After(bindAt.Add(task.GoalDAGParentCapacityMaxActivationDelayV1)) {
		t.Fatal("fixture does not preserve original reviewed TTL and hard activation cap")
	}
	called := false
	out, e := commitGoalDAGNativeWindowClaimPreparationObservedV2(t.Context(), f.parent.pin, f.parent.row, f.head, c.path, c.pin, c.row, d, func() error {
		called = true
		entered := time.Now().UTC()
		if !entered.Before(deadline) {
			t.Fatal("callback entered after original expiry")
		}
		b392ReadPrepared(t, c, d)
		if !time.Now().UTC().Before(deadline) {
			t.Fatal("cold exact row not observed before expiry")
		}
		t.Logf("actual callback entered +%s; exact original cold row verified +%s before original 150s expiry", entered.Sub(started), time.Now().UTC().Sub(started))
		time.Sleep(time.Until(deadline) + 100*time.Millisecond)
		if time.Now().UTC().Before(deadline) {
			t.Fatal("fixture did not cross actual expiry")
		}
		t.Logf("actual original grant expired +%s; callback returns without replay", time.Now().UTC().Sub(started))
		return nil
	})
	t.Logf("native result called=%v attempted_revision=%d confirmed=%v elapsed=%s", called, out.AttemptedRevision, out.Confirmed, time.Now().UTC().Sub(started))
	if !called || !errors.Is(e, ErrGoalDAGNativeWindowChildPrepareUnconfirmedV2) || out.Confirmed || out.AttemptedRevision != c.row.Revision+1 {
		t.Fatal("actual expired postcommit must remain unconfirmed", e)
	}
	b392ReadPrepared(t, c, d)
	repeat, e := f.commit(t, 0, d)
	if e == nil || repeat.AttemptedRevision != 0 {
		t.Fatal("expired adoption")
	}
	f.verifyParent(t)
	for i := 1; i < len(f.children); i++ {
		b392ChildUnchanged(t, f.children[i])
	}
}
