//go:build darwin || linux

package sqlite

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

type b405Fixture struct {
	path          string
	pin           GoalDAGParentCapacityPinV1
	prior, next   task.Task
	originals     []task.Task
	originalBytes []byte
	grantExpiry   time.Time
}

func b405NativeBound(t *testing.T, ttl time.Duration) (string, GoalDAGParentCapacityPinV1, task.Task, []task.Task, time.Time) {
	t.Helper()
	now := time.Now().UTC()
	var criteria []contract.AcceptanceCriterion
	var children []task.Task
	for i, id := range []string{"a", "b", "c", "d"} {
		c := contract.AcceptanceCriterion{ID: id, Statement: "synthetic " + id, Required: true, Checks: []string{"check"}}
		criteria = append(criteria, c)
		c.ID = "child"
		original, e := task.New(b193Digest(5200+i), task.Definition{Goal: "synthetic " + id, Criteria: []contract.AcceptanceCriterion{c}}, now.Add(-4*time.Second))
		if e != nil {
			t.Fatal(e)
		}
		children = append(children, original)
	}
	sort.Slice(children, func(i, j int) bool { return children[i].ID < children[j].ID })
	original, e := task.New(b193Digest(5300), task.Definition{Goal: "synthetic original Window birth", Criteria: criteria}, now.Add(-5*time.Second))
	if e != nil {
		t.Fatal(e)
	}
	pd, e := task.GoalDAGChildTaskDigestV1(original)
	if e != nil {
		t.Fatal(e)
	}
	graph := task.GoalDAGPlanV1{Version: 1, GoalID: original.ID, GoalRevision: original.Revision, ParentScopeDigest: b193Digest(5301), ParentTaskDigest: pd, AcceptanceDigest: original.Definition.AcceptanceDigest, MaxParallel: 2, TotalMaxModelRequests: 16}
	var members []task.GoalDAGParentNativeMemberV1
	for i, c := range children {
		cd, e := task.GoalDAGChildTaskDigestV1(c)
		if e != nil {
			t.Fatal(e)
		}
		n := task.GoalDAGNodeV1{TaskID: c.ID, GoalCriterionID: c.Definition.Goal[len(c.Definition.Goal)-1:], ChildCriterionID: "child", Plan: task.ReviewAnchor{TaskRevision: c.Revision, DefinitionRevision: 2, Digest: b193Digest(5400 + i)}, Definition: task.GoalDAGDefinitionRefV1{ID: "wfl_task_plan_" + string(c.ID), Revision: 2, Artifact: contract.Ref{SHA256: b193Digest(5500 + i), Bytes: 100, MediaType: "application/json"}}, WorkspaceHash: c.WorkspaceHash, StateScopeHash: b193Digest(5600 + i), PhysicalScopeDigest: b193Digest(5700 + i), TaskDigest: cd, ConfigFingerprint: b193Digest(5800 + i), MaxModelRequests: 4, DependsOn: []task.ID{}}
		if i >= 2 {
			n.DependsOn = []task.ID{children[i-2].ID}
		}
		nd, e := n.Digest()
		if e != nil {
			t.Fatal(e)
		}
		graph.Nodes = append(graph.Nodes, n)
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			var leaf *task.GoalDAGReviewedPatchLeafV1
			if j == 0 {
				leaf = &task.GoalDAGReviewedPatchLeafV1{Path: "fixture.txt", Mode: "create", InitialPreimage: "absent", MaxFootprintBytes: 64}
			}
			members = append(members, task.GoalDAGParentNativeMemberV1{Subject: contract.ScopedPermissionSubjectV1{WorkspaceHash: n.WorkspaceHash, TaskID: string(n.TaskID), TaskRevision: n.Plan.TaskRevision + 2, SessionID: domain.NewID("session"), RunID: string(domain.NewRunID()), Role: role, ConfigFingerprint: b193Digest(5900 + i*2 + j), ToolManifestDigest: b193Digest(6000 + i*2 + j)}, CreationEventID: domain.NewID("evt"), NodeDigest: nd, PhysicalScopeDigest: n.PhysicalScopeDigest, ReviewedPlanDigest: n.Plan.Digest, MaxModelRequests: 2, PatchLeaf: leaf})
		}
	}
	m, e := task.NewGoalDAGParentCapacityMandateV1(graph, "synthetic_operator", b193Digest(6100), now.Add(-3*time.Second), now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	parent, e := task.ActivateGoalDAGParentCapacityV1(original, m, now.Add(-2*time.Second))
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
	db, e := Open(t.Context(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Create(t.Context(), original); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, info)
	if e != nil {
		t.Fatal(e)
	}
	parent = b193Commit(t, pin, original, parent)
	policy, e := task.NewGoalDAGNativeWindowPolicyV2(m, b193Digest(6101), m.Principal, time.Now().UTC(), now.Add(20*time.Minute), 4, 64, members)
	if e != nil {
		t.Fatal(e)
	}
	row := b373Claimed(t, pin, parent, policy)
	at := time.Now().UTC()
	g := b373SyntheticGrant(t, row, at, at, at.Add(ttl))
	issued := b373Issue(t, row, g, at)
	out, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), pin, row, issued)
	if e != nil || !out.Confirmed {
		t.Fatal("original factual issue", e)
	}
	v := b193View(t, out.Current)
	genesis, e := contract.ScopedPermissionGenesisHeadV1(g)
	if e != nil {
		t.Fatal(e)
	}
	// The parent bind is factual fixture metadata, not a physical ledger.
	// The sole actual file remains the selected original tasks.db.
	scoped := task.GoalDAGParentScopedPermissionPinV1{Device: 1, Inode: 2, DirectoryDevice: 1, DirectoryInode: 3, ScopeKey: v.WindowScopeIssueV2.Issue.ScopeKey, GrantDigest: v.WindowScopeIssueV2.Issue.GrantDigest}
	bind, e := task.PreviewGoalDAGNativeWindowScopeBindV2(out.Current, v.HeadDigest, scoped, genesis, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	bound, e := task.BindGoalDAGNativeWindowScopeGenesisV2(out.Current, v.HeadDigest, bind, bind.BoundAt)
	if e != nil {
		t.Fatal(e)
	}
	confirm, e := CommitGoalDAGNativeWindowScopeBindV2(t.Context(), pin, out.Current, bound)
	if e != nil || !confirm.Confirmed || !reflect.DeepEqual(confirm.Current, bound) {
		t.Fatal("actual original factual bind6", e)
	}
	return path, pin, confirm.Current, children, g.Review.ExpiresAt
}

func b405BornCandidate(t *testing.T, p task.Task, originals []task.Task) task.Task {
	t.Helper()
	v := b193View(t, p)
	children := make([]task.GoalDAGNativeWindowBoundChildBirthV2, 0, 2)
	for i, node := range v.WindowSelectionV2.Nodes {
		var original task.Task
		for _, x := range originals {
			if x.ID == node.TaskID {
				original = x
				break
			}
		}
		binding, e := task.NewGoalDAGNativeWindowClaimBindingV2(p, v.HeadDigest, original, time.Now().UTC())
		if e != nil {
			t.Fatal(e)
		}
		prepared := original
		if e = prepared.PrepareGoalDAGNativeWindowClaimV2(binding); e != nil {
			t.Fatal(e)
		}
		prepared.Revision++
		created := task.GoalDAGNativeWindowCreatedFactsV2{EventID: domain.NewID("wfe"), At: time.Now().UTC(), EventHash: strings.TrimPrefix(b193Digest(6200+i*20), "sha256:"), MarkerDigest: b193Digest(6201 + i*20)}
		attachment, e := task.NewGoalDAGNativeWindowAttachmentV2(p, v.HeadDigest, original, prepared, created)
		if e != nil {
			t.Fatal(e)
		}
		attached := prepared
		if e = attached.AttachGoalDAGNativeWindowClaimV2(attachment); e != nil {
			t.Fatal(e)
		}
		attached.Revision++
		if e = task.ValidateGoalDAGNativeWindowAttachedFromParentV2(p, v.HeadDigest, original, prepared, attached, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
		td, e := task.GoalDAGNativeWindowAttachedTaskDigestV2(attached)
		if e != nil {
			t.Fatal(e)
		}
		bd, e := task.GoalDAGNativeWindowAttachedBindingDigestV2(attached)
		if e != nil {
			t.Fatal(e)
		}
		d := binding.GoalDAGClaim
		a := d.NativeParent
		c := v.WindowClaimsV2[i]
		// Reproduce the exact public wire digest only in this fixture. The
		// production parent replay independently derives it from actual claim.
		member, e := canonicaljson.Fingerprint("yifold.goal-dag.native-window-member-selection.v2", struct{ Policy, Window, Claim, ClaimEventHash, Coordinate string }{c.Claim.PolicyDigest, c.Claim.SelectionDigest, c.Claim.Digest, c.EventHash, a.NativeCoordinateDigest})
		if e != nil {
			t.Fatal(e)
		}
		at := time.Now().UTC()
		children = append(children, task.GoalDAGNativeWindowBoundChildBirthV2{TaskID: original.ID, NodeDigest: d.NodeDigest, PlanDigest: d.PlanDigest, PhysicalScopeDigest: d.ChildPhysicalScopeDigest, MaxModelRequests: d.MaxModelRequests,
			ClaimSequence: a.ClaimSequence, ClaimDigest: d.ClaimDigest, ClaimEventHash: a.ClaimEventHash, WindowMemberSelectionDigest: member, ChildPreparedSelectionDigest: a.SelectionDigest, WorkerCoordinateDigest: a.NativeCoordinateDigest, ReviewerCoordinateDigest: c.Claim.ReviewerCoordinateDigest,
			OriginalChildUpdatedAt: original.UpdatedAt, Attachment: attachment, AttachedRevision: attached.Revision, AttachedTaskDigest: td, AttachedBindingDigest: bd, WorkflowID: binding.WorkflowID, WorkflowStartedSequence: 2, WorkflowStartedEventID: domain.NewID("wfe"), WorkflowStartedHash: b193Digest(6202 + i*20), WorkflowStartedAt: at,
			RunCreatedSequence: 1, RunStartedSequence: 2, RunCreatedEventID: a.Worker.CreationEventID, RunStartedEventID: domain.NewID("evt"), RunCreatedHash: b193Digest(6203 + i*20), RunStartedHash: b193Digest(6204 + i*20), RunCreatedAt: at, RunStartedAt: at, PermissionRouteDigest: b193Digest(6205 + i*20)})
	}
	birth, e := task.PreviewGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, children, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	next, e := task.ConfirmGoalDAGNativeWindowBoundBirthV2(p, v.HeadDigest, birth, birth.ConfirmedAt)
	if e != nil {
		t.Fatal(e)
	}
	return next
}

func b405New(t *testing.T, ttl time.Duration) b405Fixture {
	t.Helper()
	path, pin, p, originals, expiry := b405NativeBound(t, ttl)
	before, e := json.Marshal(originals)
	if e != nil {
		t.Fatal(e)
	}
	next := b405BornCandidate(t, p, originals)
	return b405Fixture{path, pin, p, next, originals, before, expiry}
}
func (f b405Fixture) noOtherState(t *testing.T) {
	t.Helper()
	entries, e := os.ReadDir(filepath.Dir(f.path))
	if e != nil || len(entries) != 1 || entries[0].Name() != "tasks.db" {
		t.Fatal("unexpected child/ledger/sidecar state", e)
	}
	raw, e := json.Marshal(f.originals)
	if e != nil || !bytes.Equal(raw, f.originalBytes) {
		t.Fatal("original child inputs changed", e)
	}
}
func (f b405Fixture) exact(t *testing.T, row task.Task) {
	t.Helper()
	v := b193View(t, row)
	prior := b193View(t, f.prior)
	if v.Sequence != 7 || v.WindowBirthV2 == nil || v.WindowBirthV2.EventHash != v.HeadDigest || v.WindowBirthV2.Birth.ExistingOwedEvents != prior.WindowScopeBindV2.Bind.ExistingOwedEvents-1 || v.WindowBirthV2.Birth.AdditionalOwedScopeEvents != prior.WindowScopeBindV2.Bind.AdditionalOwedScopeEvents || v.ActiveSlots != prior.ActiveSlots || v.ClaimedModelRequests != prior.ClaimedModelRequests || !reflect.DeepEqual(v.WindowClaimsV2, prior.WindowClaimsV2) || !reflect.DeepEqual(v.WindowScopeBindV2, prior.WindowScopeBindV2) || v.NativeScope != nil || v.SharedOutput != nil || len(v.Claims) != 0 {
		t.Fatal("birth changed reservations")
	}
	rows := row.GoalDAGParentAuthority.Events
	if !reflect.DeepEqual(rows[:6], f.prior.GoalDAGParentAuthority.Events) {
		t.Fatal("historical prefix changed")
	}
	cold, e := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, row.ID, row.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, row) {
		t.Fatal("original exact cold birth7", e)
	}
	f.noOtherState(t)
}

func TestB405ActualWindowBirthOnly(t *testing.T) {
	f := b405New(t, 4*time.Minute)
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	for _, op := range []func() error{
		func() error { _, e := CommitGoalDAGParentCapacityV1(t.Context(), f.pin, f.prior, f.next); return e },
		func() error {
			_, e := CommitGoalDAGNativeWindowScopeBindV2(t.Context(), f.pin, f.prior, f.next)
			return e
		},
		func() error {
			_, e := CommitGoalDAGNativeWindowScopeIssueIntentV2(t.Context(), f.pin, f.prior, f.next)
			return e
		},
		func() error { _, e := CommitGoalDAGNativeWindowClaimV2(t.Context(), f.pin, f.prior, f.next); return e },
	} {
		if op() == nil {
			t.Fatal("old mode adopted new birth")
		}
	}
	if raw, e := os.ReadFile(f.path); e != nil || !bytes.Equal(raw, before) {
		t.Fatal("old denial changed original bytes", e)
	}
	f.noOtherState(t)
	out, e := CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next)
	if e != nil || !out.Confirmed || out.AttemptedRevision != f.next.Revision || out.AttemptedHead != b193View(t, f.next).HeadDigest || !reflect.DeepEqual(out.Current, f.next) {
		t.Fatal("actual bound birth CAS", e)
	}
	f.exact(t, out.Current)
	saved, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next); e == nil {
		t.Fatal("birth replay")
	}
	if raw, e := os.ReadFile(f.path); e != nil || !bytes.Equal(raw, saved) {
		t.Fatal("replay changed original", e)
	}
	t.Log("actual original SQLite bound6→birth7 factual only, scope reserve unchanged, no child/ledger files")
}
func TestB405NativeBirthOneWinnerAndLostAck(t *testing.T) {
	t.Run("concurrent_one", func(t *testing.T) {
		f := b405New(t, 4*time.Minute)
		var wg sync.WaitGroup
		results := make(chan bool, 2)
		for range 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				out, e := CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next)
				results <- e == nil && out.Confirmed
			}()
		}
		wg.Wait()
		close(results)
		count := 0
		for ok := range results {
			if ok {
				count++
			}
		}
		if count != 1 {
			t.Fatal("concurrent actual CAS successes", count)
		}
		f.exact(t, f.next)
	})
	t.Run("lost_ack", func(t *testing.T) {
		f := b405New(t, 4*time.Minute)
		out, e := commitGoalDAGNativeWindowBoundBirthObservedV2(t.Context(), f.pin, f.prior, f.next, func() error { return errors.New("synthetic lost ack") })
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedRevision != f.next.Revision || out.AttemptedHead != b193View(t, f.next).HeadDigest {
			t.Fatal("unknown birth", e)
		}
		f.exact(t, f.next)
		before, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next); e == nil {
			t.Fatal("unknown birth replay")
		}
		if raw, e := os.ReadFile(f.path); e != nil || !bytes.Equal(raw, before) {
			t.Fatal("unknown replay changed original", e)
		}
	})
}
func TestB405NativeBirthPhysicalDrift(t *testing.T) {
	f := b405New(t, 4*time.Minute)
	before, e := os.ReadFile(f.path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Link(f.path, f.path+".alias"); e != nil {
		t.Fatal(e)
	}
	if out, e := CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next); e == nil || out.Confirmed || out.AttemptedRevision != 0 {
		t.Fatal("aliased parent admitted", e)
	}
	if e = os.Remove(f.path + ".alias"); e != nil {
		t.Fatal(e)
	}
	if raw, e := os.ReadFile(f.path); e != nil || !bytes.Equal(raw, before) {
		t.Fatal("aliased rejection changed original", e)
	}
	f.noOtherState(t)
}
func TestB405NativeBirthDeadline(t *testing.T) {
	t.Run("expired_before_commit", func(t *testing.T) {
		f := b405New(t, 150*time.Second)
		before, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if d := time.Until(f.grantExpiry); d > 0 {
			time.Sleep(d + 20*time.Millisecond)
		}
		out, e := CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next)
		if raw, re := os.ReadFile(f.path); e == nil || out.Confirmed || out.AttemptedRevision != 0 || re != nil || !bytes.Equal(raw, before) {
			t.Fatal("expired precommit mutated or confirmed", e)
		}
		f.noOtherState(t)
	})
	t.Run("expiry_after_actual_commit", func(t *testing.T) {
		f := b405New(t, 150*time.Second)
		called, coldExact := false, false
		out, e := commitGoalDAGNativeWindowBoundBirthObservedV2(t.Context(), f.pin, f.prior, f.next, func() error {
			called = true
			if !time.Now().UTC().Before(f.grantExpiry) {
				return errors.New("fixture expired before callback")
			}
			c, ce := ReadColdGoalDAGParentCapacityV1(t.Context(), f.pin, f.next.ID, f.next.Revision, b193View(t, f.next).HeadDigest)
			coldExact = ce == nil && reflect.DeepEqual(c, f.next)
			if !coldExact {
				return errors.New("actual committed row unavailable before expiry")
			}
			if d := time.Until(f.grantExpiry); d > 0 {
				time.Sleep(d + 20*time.Millisecond)
			}
			return nil
		})
		if !errors.Is(e, ErrGoalDAGParentCapacityCommitUnconfirmedV1) || !called || !coldExact || out.Confirmed || out.AttemptedRevision != f.next.Revision || out.AttemptedHead != b193View(t, f.next).HeadDigest || time.Now().UTC().Before(f.grantExpiry) {
			t.Fatal("late actual commit not unconfirmed", e)
		}
		f.exact(t, f.next)
		before, e := os.ReadFile(f.path)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = CommitGoalDAGNativeWindowBoundBirthV2(t.Context(), f.pin, f.prior, f.next); e == nil {
			t.Fatal("late original replay")
		}
		if raw, e := os.ReadFile(f.path); e != nil || !bytes.Equal(raw, before) {
			t.Fatal("late replay changed original", e)
		}
	})
}
