//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b211Activate(t *testing.T, f goalDAGPreviewFixtureV1, cap int) (*goalDAGParentActivationV1, goalDAGParentActivationResultV1) {
	t.Helper()
	preview, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, cap)
	if e != nil {
		t.Fatal(e)
	}
	a, r := b206Intent(t, f, preview, time.Hour, func(context.Context, goalDAGParentActivationReviewV1) error { return nil })
	out, e := f.svc.activateGoalDAGParentV1(t.Context(), a, r.ChallengeID, r.GraphDigest)
	if e != nil || !out.Confirmed {
		t.Fatal("actual synthetic activation", e)
	}
	return a, out
}
func b211Intent(t *testing.T, f goalDAGPreviewFixtureV1, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, current task.Task, item GoalDAGPreviewItemV1, auth goalDAGParentClaimAuthenticateV1) (*goalDAGParentClaimIntentV1, goalDAGParentClaimReviewV1) {
	t.Helper()
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		t.Fatal(e)
	}
	i, e := f.svc.newGoalDAGParentClaimIntentV1(t.Context(), a, g, current.Revision, v.HeadDigest, item, auth)
	if e != nil {
		t.Fatal(e)
	}
	r, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return i, r
}
func b211Claim(t *testing.T, f goalDAGPreviewFixtureV1, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, current task.Task, item GoalDAGPreviewItemV1) goalDAGParentClaimResultV1 {
	t.Helper()
	i, r := b211Intent(t, f, a, g, current, item, func(context.Context, goalDAGParentClaimReviewV1) error { return nil })
	before := b198SnapshotV1(t, f.scopes()...)
	out, e := f.svc.claimGoalDAGParentRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
	if e != nil || !out.Confirmed || !out.ReviewOnly || out.Current.Revision != current.Revision+1 || out.Claim.TaskID != item.TaskID {
		t.Fatal("actual parent claim", e)
	}
	after := b198SnapshotV1(t, f.scopes()...)
	db := a.parent.scope.databasePath(a.parent.hash)
	dir := filepath.Dir(db)
	delete(before, db)
	delete(after, db)
	delete(before, dir)
	delete(after, dir)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("claim changed non-parent state")
	}
	return out
}
func b211Reject(t *testing.T, f goalDAGPreviewFixtureV1, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, current task.Task, item GoalDAGPreviewItemV1) {
	t.Helper()
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, f.scopes()...)
	if i, e := f.svc.newGoalDAGParentClaimIntentV1(t.Context(), a, g, current.Revision, v.HeadDigest, item, func(context.Context, goalDAGParentClaimReviewV1) error {
		t.Error("invalid preflight authenticated")
		return nil
	}); e == nil || i != nil {
		t.Fatal("invalid claim intent admitted", e)
	}
	b206Unchanged(t, f, before)
}
func TestGoalDAGParentClaimB211Capacity(t *testing.T) {
	for _, max := range []int{1, 2} {
		t.Run(fmt.Sprint(max), func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, g := b211Activate(t, f, max)
			r := b211Claim(t, f, a, g, g.Current, f.items[0])
			v, e := task.ReadGoalDAGParentCapacityV1(r.Current)
			if e != nil || v.ActiveSlots != 1 || len(v.Claims) != 1 || v.ClaimedModelRequests != r.Claim.MaxModelRequests {
				t.Fatal("bad original cap", e)
			}
			b211Reject(t, f, a, g, r.Current, f.items[0])
			b211Reject(t, f, a, g, g.Current, f.items[1])
			if max == 1 {
				b211Reject(t, f, a, g, r.Current, f.items[1])
			} else {
				q := b211Claim(t, f, a, g, r.Current, f.items[1])
				v, e = task.ReadGoalDAGParentCapacityV1(q.Current)
				if e != nil || v.ActiveSlots != 2 || len(v.Claims) != 2 || v.ClaimedModelRequests != q.Current.GoalDAGParentAuthority.Mandate.Graph.TotalMaxModelRequests || q.Claim.ClaimDigest == r.Claim.ClaimDigest {
					t.Fatal("two independent original claims", e)
				}
			}
		})
	}
}
func TestGoalDAGParentClaimB211DependentsAndForeign(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	f.items[1].DependsOn = []TaskID{f.items[0].TaskID}
	a, g := b211Activate(t, f, 2)
	b211Reject(t, f, a, g, g.Current, f.items[1])
	foreign := goalDAGPreviewFixture(t, 2)
	bad := f.items[0]
	bad.Scope = foreign.items[0].Scope
	b211Reject(t, f, a, g, g.Current, bad)
	bad = f.items[0]
	bad.Plan.Digest = "sha256:" + strings.Repeat("a", 64)
	b211Reject(t, f, a, g, g.Current, bad)
	forged := g
	forged.AttemptedHead = "sha256:" + strings.Repeat("a", 64)
	b211Reject(t, f, a, forged, g.Current, f.items[0])
}
func TestGoalDAGParentClaimB211AuthenticationAndDrift(t *testing.T) {
	for _, mode := range []string{"denied", "copied", "wrong challenge", "child plan", "orphan workflow", "orphan run", "foreign control", "other original scope replaced"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, g := b211Activate(t, f, 2)
			var mutated map[string]string
			calls := 0
			i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(ctx context.Context, _ goalDAGParentClaimReviewV1) error {
				calls++
				// Auth runs outside parent lease.
				lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
				l, e := lock.AcquireExistingPinned(lp, a.locker)
				if e != nil {
					return e
				}
				if e = l.Release(); e != nil {
					return e
				}
				item := f.items[0]
				scope, hash, e := item.Scope.resolve()
				if e != nil {
					return e
				}
				switch mode {
				case "denied":
					return errors.New("synthetic trusted host denied")
				case "child plan":
					p, e := f.svc.PreviewTaskPlanWithWorkerProfile(ctx, item.Scope, item.TaskID, item.Plan.DefinitionRevision, 5, WorkerCapabilityProfileFileEditOnly)
					if e != nil {
						return e
					}
					if _, e = f.svc.SaveTaskPlanWithWorkerProfile(ctx, item.Scope, item.TaskID, item.Plan.TaskRevision, item.Plan.DefinitionRevision, p.Digest, 5, WorkerCapabilityProfileFileEditOnly); e != nil {
						return e
					}
				case "orphan workflow":
					store, e := workflowsqlite.Open(workflowDBPath(scope.StateDir, hash))
					if e != nil {
						return e
					}
					_, e = store.Append(ctx, 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "fixture", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: hash, ConfigFingerprint: hash, AuthorizationSource: "synthetic-fixture-only"})})
					if ce := store.Close(); e != nil || ce != nil {
						return errors.Join(e, ce)
					}
				case "orphan run":
					if e = os.WriteFile(filepath.Join(filepath.Dir(scope.databasePath(hash)), "runs.db-wal"), []byte("synthetic orphan"), 0600); e != nil {
						return e
					}
				case "other original scope replaced":
					w := f.items[1].Scope.Workspace
					if e = os.Rename(w, w+".synthetic-old"); e != nil {
						return e
					}
					if e = os.Mkdir(w, 0700); e != nil {
						return e
					}
				case "foreign control":
					_, control, _, e := goalContinuationScopeV1(f.parent)
					if e != nil {
						return e
					}
					base, e := control.OpenRuntimeHostControlBase(true)
					if e != nil {
						return e
					}
					e = writeResidentReceipt(base, "synthetic-old-control", []byte("unknown"))
					if ce := base.Close(); e != nil || ce != nil {
						return errors.Join(e, ce)
					}
				}
				mutated = b198SnapshotV1(t, f.scopes()...)
				return nil
			})
			before := b198SnapshotV1(t, f.scopes()...)
			target := i
			if mode == "copied" {
				target = &goalDAGParentClaimIntentV1{self: i, review: i.review, authenticate: i.authenticate}
			}
			if mode == "wrong challenge" {
				r.ChallengeID = "wrong"
			}
			out, e := f.svc.claimGoalDAGParentRootV1(t.Context(), target, r.ChallengeID, r.ParentHead)
			if e == nil || out.Confirmed || out.AttemptedRevision != 0 {
				t.Fatal("unexpected claim", e)
			}
			if mode == "copied" || mode == "wrong challenge" {
				if calls != 0 {
					t.Fatal("unauthorized callback")
				}
			} else {
				if calls != 1 {
					t.Fatal("auth callback not observed")
				}
				if _, e = f.svc.claimGoalDAGParentRootV1(t.Context(), i, r.ChallengeID, r.ParentHead); e == nil {
					t.Fatal("burned claim replay")
				}
			}
			if mutated != nil {
				before = mutated
			}
			b206Unchanged(t, f, before)
			if !reflect.DeepEqual(b206Current(t, f).Task, g.Current) {
				t.Fatal("failed claim mutated parent")
			}
		})
	}
}
func TestGoalDAGParentClaimB211ConcurrentCurrentHead(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	a, g := b211Activate(t, f, 2)
	var ready sync.WaitGroup
	ready.Add(2)
	release := make(chan struct{})
	auth := func(context.Context, goalDAGParentClaimReviewV1) error { ready.Done(); <-release; return nil }
	one, r := b211Intent(t, f, a, g, g.Current, f.items[0], auth)
	two, q := b211Intent(t, f, a, g, g.Current, f.items[1], auth)
	results := make(chan bool, 2)
	for _, x := range []struct {
		i *goalDAGParentClaimIntentV1
		r goalDAGParentClaimReviewV1
	}{{one, r}, {two, q}} {
		go func(x struct {
			i *goalDAGParentClaimIntentV1
			r goalDAGParentClaimReviewV1
		}) {
			out, e := f.svc.claimGoalDAGParentRootV1(t.Context(), x.i, x.r.ChallengeID, x.r.ParentHead)
			results <- e == nil && out.Confirmed
		}(x)
	}
	ready.Wait()
	close(release)
	if first, second := <-results, <-results; first == second {
		t.Fatal("one head CAS winner expected")
	}
	v := b206Current(t, f)
	head, e := task.ReadGoalDAGParentCapacityV1(v.Task)
	if e != nil || v.Revision != g.Current.Revision+1 || len(head.Claims) != 1 || head.ActiveSlots != 1 {
		t.Fatal("not one original claim", e)
	}
}
func b211Commit(t *testing.T, a *goalDAGParentActivationV1, prior, next task.Task) task.Task {
	t.Helper()
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(a.parent.scope.databasePath(a.parent.hash), a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	out, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), pin, prior, next)
	if e != nil || !out.Confirmed {
		t.Fatal("actual synthetic parent CAS", e)
	}
	return out.Current
}
func b211Digest(n int) string { return fmt.Sprintf("sha256:%064x", n) }
func b211Shared(t *testing.T, f goalDAGPreviewFixtureV1, a *goalDAGParentActivationV1, g goalDAGParentActivationResultV1, bind bool, ttl time.Duration) (task.Task, string) {
	t.Helper()
	m := g.Current.GoalDAGParentAuthority.Mandate
	review := contract.SharedModelOutputBudgetReviewV1{Version: 1, OwnerScopeDigest: m.Graph.ParentScopeDigest, ReviewedPlanDigest: m.GraphDigest, GrantDigest: m.MandateDigest, TotalOutput: 262144, ReviewerReserve: 65536, AllowDownsize: true}
	var members []task.GoalDAGParentSharedOutputMemberV1
	for n, node := range m.Graph.Nodes {
		d, e := node.Digest()
		if e != nil {
			t.Fatal(e)
		}
		for j, role := range []string{contract.SharedModelOutputWorkerV1, contract.SharedModelOutputReviewerV1} {
			id := b211Digest(100 + n*2 + j)
			cap := node.MaxModelRequests - 1
			if j == 1 {
				cap = 1
			}
			review.Participants = append(review.Participants, contract.SharedModelOutputParticipantV1{ID: id, Role: role, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), WorkspaceHash: node.WorkspaceHash, PhysicalScopeDigest: node.PhysicalScopeDigest, ConfigFingerprint: b211Digest(200 + n*2 + j), MinRequestOutput: 1, MaxRequestOutput: 32768})
			members = append(members, task.GoalDAGParentSharedOutputMemberV1{ParticipantID: id, TaskID: node.TaskID, NodeDigest: d, NativeCoordinateDigest: b211Digest(300 + n*2 + j), MaxModelRequests: cap})
		}
	}
	sort.Slice(review.Participants, func(i, j int) bool { return review.Participants[i].ID < review.Participants[j].ID })
	sort.Slice(members, func(i, j int) bool { return members[i].ParticipantID < members[j].ParticipantID })
	now := time.Now().UTC()
	budget, e := task.NewGoalDAGParentSharedOutputMandateV1(m, review, members, m.Principal, b211Digest(500), now, now.Add(ttl))
	if e != nil {
		t.Fatal(e)
	}
	current, e := task.AdvanceGoalDAGParentSharedOutputV1(g.Current, g.AttemptedHead, task.GoalDAGParentSharedOutputIssueV1, task.GoalDAGParentSharedOutputEvidenceV1{Mandate: &budget}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	current = b211Commit(t, a, g.Current, current)
	name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(current.ID), a.parent.physical)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
	if !bind {
		return current, path
	}
	reader := func(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
		var out []workflowsqlite.SharedModelOutputLedgerSourceV1
		for _, child := range a.children {
			if e := goalDAGAttachmentNoJournalV1(child); e != nil {
				return nil, e
			}
			if e := goalDAGAttachmentChildHistoryClearV1(ctx, child); e != nil {
				return nil, e
			}
		}
		for _, p := range review.Participants {
			out = append(out, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1})
		}
		return out, nil
	}
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		t.Fatal(e)
	}
	pin, head, e := workflowsqlite.CreateSharedModelOutputLedgerV1(t.Context(), path, a.dirs[2], string(current.ID), review, reader)
	le := lease.Release()
	if e != nil || le != nil {
		t.Fatal("real genesis ledger", e, le)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		t.Fatal(e)
	}
	p := task.GoalDAGParentSharedOutputPinV1{Device: pin.Device, Inode: pin.Inode, DirectoryDevice: pin.DirectoryDevice, DirectoryInode: pin.DirectoryInode, ParentTaskID: current.ID, ScopeKey: pin.ScopeKey, ReviewDigest: pin.ReviewDigest}
	next, e := task.AdvanceGoalDAGParentSharedOutputV1(current, v.HeadDigest, task.GoalDAGParentSharedOutputBindV1, task.GoalDAGParentSharedOutputEvidenceV1{Pin: &p, Head: &head}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	return b211Commit(t, a, current, next), path
}
func TestGoalDAGParentClaimB211SharedGenesis(t *testing.T) {
	for _, mode := range []string{"bound", "unbound", "missing", "tampered", "replaced", "orphan member", "expired", "orphan ledger without opt-in"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, g := b211Activate(t, f, 2)
			current := g.Current
			var path string
			if mode == "orphan ledger without opt-in" {
				name, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(current.ID), a.parent.physical)
				if e != nil {
					t.Fatal(e)
				}
				path = filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
				if e = os.WriteFile(path, []byte("synthetic orphan ledger"), 0600); e != nil {
					t.Fatal(e)
				}
			} else {
				ttl := 30 * time.Minute
				if mode == "expired" {
					ttl = 500 * time.Millisecond
				}
				current, path = b211Shared(t, f, a, g, mode != "unbound", ttl)
				switch mode {
				case "missing":
					if e := os.Remove(path); e != nil {
						t.Fatal(e)
					}
				case "tampered":
					if e := os.WriteFile(path, []byte("synthetic corrupt ledger"), 0600); e != nil {
						t.Fatal(e)
					}
				case "replaced":
					b, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, path+".synthetic-old"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, b, 0600); e != nil {
						t.Fatal(e)
					}
				case "orphan member":
					if e := os.WriteFile(goalDAGWorkerJournalPathV1(a.children[1])+"-wal", []byte("synthetic orphan"), 0600); e != nil {
						t.Fatal(e)
					}
				case "expired":
					time.Sleep(ttl)
				}
			}
			if mode == "bound" {
				q := b211Claim(t, f, a, g, current, f.items[0])
				v, e := task.ReadGoalDAGParentCapacityV1(q.Current)
				if e != nil || v.SharedOutput == nil || v.SharedOutput.Head.Sequence != 0 || v.ActiveSlots != 1 {
					t.Fatal("bound genesis", e)
				}
			} else {
				b211Reject(t, f, a, g, current, f.items[0])
			}
		})
	}
}

func TestGoalDAGParentClaimB211PostCommitHold(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	a, g := b211Activate(t, f, 2)
	i, r := b211Intent(t, f, a, g, g.Current, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error {
		t.Error("must not reauthenticate committed claim")
		return nil
	})
	i.used.Store(true)
	lp := workspaceLockPath(a.parent.scope.StateDir, a.parent.hash)
	lease, e := lock.AcquireExistingPinned(lp, a.locker)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	next, e := task.AdvanceGoalDAGParentCapacityV1(g.Current, r.ParentHead, task.GoalDAGParentCapacityClaimV1, i.item.TaskID, nil, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	result, e := tasksqlite.CommitGoalDAGParentCapacityV1(t.Context(), i.pin, g.Current, next)
	if e != nil || !result.Confirmed {
		t.Fatal("actual claim fixture CAS", e)
	}
	if e = os.WriteFile(goalDAGWorkerJournalPathV1(i.child)+"-wal", []byte("synthetic postcommit unknown"), 0600); e != nil {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, f.scopes()...)
	out, e := f.svc.confirmGoalDAGParentClaimV1(t.Context(), i, lease, next, result, nil)
	if !errors.Is(e, tasksqlite.ErrGoalDAGParentCapacityCommitUnconfirmedV1) || out.Confirmed || out.AttemptedHead != result.AttemptedHead || out.Current.ID != "" || out.Claim.TaskID != "" {
		t.Fatal("postcommit HOLD", e)
	}
	if _, e = f.svc.claimGoalDAGParentRootV1(t.Context(), i, r.ChallengeID, r.ParentHead); e == nil {
		t.Fatal("unknown replay")
	}
	if !reflect.DeepEqual(b206Current(t, f).Task, next) {
		t.Fatal("claim was released")
	}
	b206Unchanged(t, f, before)
}
func TestGoalDAGParentClaimB211SharedNonGenesisAndBreach(t *testing.T) {
	f := goalDAGPreviewFixture(t, 2)
	a, g := b211Activate(t, f, 2)
	current, path := b211Shared(t, f, a, g, true, 30*time.Minute)
	q := b211Claim(t, f, a, g, current, f.items[0])
	current = q.Current
	v, e := task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		t.Fatal(e)
	}
	var m *task.GoalDAGParentSharedOutputMandateV1
	for _, ev := range current.GoalDAGParentAuthority.Events {
		if ev.Kind == task.GoalDAGParentSharedOutputIssueV1 {
			m = ev.SharedOutput.Mandate
		}
	}
	if m == nil {
		t.Fatal("missing budget")
	}
	var participant contract.SharedModelOutputParticipantV1
	for i, b := range m.Members {
		if b.TaskID == f.items[0].TaskID && m.Review.Participants[i].Role == contract.SharedModelOutputWorkerV1 {
			participant = m.Review.Participants[i]
		}
	}
	// Exact synthetic preallocated participant only; no provider or program.
	runPath := goalDAGWorkerJournalPathV1(a.children[0])
	j, e := journalsqlite.Open(runPath)
	if e != nil {
		t.Fatal(e)
	}
	turn, attempt := domain.NewTurnID(), domain.NewAttemptID()
	raw, _ := json.Marshal(map[string]string{"task": "synthetic accounting source", "workspace": f.items[0].Scope.Workspace, "session_id": domain.NewID("session"), "config_fingerprint": participant.ConfigFingerprint})
	var last domain.Event
	for _, d := range []domain.EventDraft{{Type: domain.EventRunCreated, EventID: participant.CreationEventID, Payload: raw}, {Type: domain.EventRunStarted}, {Type: domain.EventTurnOpened, TurnID: &turn, Payload: json.RawMessage(`{"turn":1}`)}, {Type: domain.EventModelRequestStarted, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"provider":"synthetic","model":"offline"}`)}} {
		d.RunID = participant.RunID
		d.WorkspaceHash = participant.WorkspaceHash
		last, e = j.Append(t.Context(), last.Seq, d)
		if e != nil {
			j.Close()
			t.Fatal(e)
		}
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(runPath, 0600); e != nil {
		t.Fatal(e)
	}
	reader := func(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
		pin, e := os.Lstat(runPath)
		if e != nil {
			return nil, e
		}
		j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, runPath, pin)
		if e != nil {
			return nil, e
		}
		events, e := j.Load(ctx, participant.RunID)
		e = errors.Join(e, j.Close())
		if e != nil {
			return nil, e
		}
		var sources []workflowsqlite.SharedModelOutputLedgerSourceV1
		for _, p := range m.Review.Participants {
			source := workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1}
			if p.ID == participant.ID {
				source.State = workflowsqlite.SharedModelOutputLedgerSourcePresentV1
				source.Events = events
			}
			sources = append(sources, source)
		}
		return sources, nil // trusted synthetic source fixture; production does not use this callback
	}
	pin := workflowsqlite.SharedModelOutputLedgerPinV1{Device: v.SharedOutput.Pin.Device, Inode: v.SharedOutput.Pin.Inode, DirectoryDevice: v.SharedOutput.Pin.DirectoryDevice, DirectoryInode: v.SharedOutput.Pin.DirectoryInode, ParentTaskID: string(current.ID), ScopeKey: v.SharedOutput.Pin.ScopeKey, ReviewDigest: v.SharedOutput.Pin.ReviewDigest}
	r, e := workflowsqlite.ReserveSharedModelOutputLedgerV1(t.Context(), path, pin, string(current.ID), m.Review, *v.SharedOutput.Head, reader, participant.ID, 16)
	if e != nil || !r.Confirmed {
		t.Fatal("real ledger reserve", e)
	}
	next, e := task.AdvanceGoalDAGParentSharedOutputV1(current, v.HeadDigest, task.GoalDAGParentSharedOutputPublishV1, task.GoalDAGParentSharedOutputEvidenceV1{Publication: &r.Attempted, Head: &r.Head}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	current = b211Commit(t, a, current, next)
	// Selected second child remains perfectly pristine; advanced shared ledger
	// cannot be bypassed by claiming under static graph limits.
	b211Reject(t, f, a, g, current, f.items[1])
	j, e = journalsqlite.Open(runPath)
	if e != nil {
		t.Fatal(e)
	}
	_, e = j.AppendExactHead(t.Context(), last.Seq, last.EventHash, domain.EventDraft{RunID: participant.RunID, WorkspaceHash: participant.WorkspaceHash, Type: domain.EventModelResponseFinished, TurnID: &turn, AttemptID: &attempt, Payload: json.RawMessage(`{"text":"synthetic overshoot","usage":{"prompt_tokens":1,"completion_tokens":20,"total_tokens":21}}`)})
	if ce := j.Close(); e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	breach, e := workflowsqlite.SettleSharedModelOutputLedgerV1(t.Context(), path, pin, string(current.ID), m.Review, r.Head, reader, attempt)
	if e != nil || !breach.Confirmed || breach.Attempted.Kind != contract.SharedModelOutputBreachV1 {
		t.Fatal("actual fixture breach", e)
	}
	v, e = task.ReadGoalDAGParentCapacityV1(current)
	if e != nil {
		t.Fatal(e)
	}
	next, e = task.AdvanceGoalDAGParentSharedOutputV1(current, v.HeadDigest, task.GoalDAGParentSharedOutputPublishV1, task.GoalDAGParentSharedOutputEvidenceV1{Publication: &breach.Attempted, Head: &breach.Head}, time.Now().UTC())
	if e != nil {
		t.Fatal(e)
	}
	current = b211Commit(t, a, current, next)
	b211Reject(t, f, a, g, current, f.items[1])
}

func b221CombinedScope(t *testing.T) (goalDAGPreviewFixtureV1, *goalDAGParentActivationV1, goalDAGParentActivationResultV1, task.Task) {
	t.Helper()
	b := b217New(t)
	f, a, g := b.f, b.a, b.genesis
	m := g.Current.GoalDAGParentAuthority.Mandate
	current := g.Current
	advanceScope := func(kind string, evidence task.GoalDAGParentScopedPermissionEvidenceV1) {
		t.Helper()
		v, e := task.ReadGoalDAGParentCapacityV1(current)
		if e != nil {
			t.Fatal(e)
		}
		next, e := task.AdvanceGoalDAGParentScopedPermissionV1(current, v.HeadDigest, kind, evidence, time.Now().UTC())
		if e != nil {
			t.Fatal(kind, e)
		}
		current = b211Commit(t, a, current, next)
	}
	advanceBudget := func(kind string, evidence task.GoalDAGParentSharedOutputEvidenceV1) {
		t.Helper()
		v, e := task.ReadGoalDAGParentCapacityV1(current)
		if e != nil {
			t.Fatal(e)
		}
		next, e := task.AdvanceGoalDAGParentSharedOutputV1(current, v.HeadDigest, kind, evidence, time.Now().UTC())
		if e != nil {
			t.Fatal(kind, e)
		}
		current = b211Commit(t, a, current, next)
	}
	advanceScope(task.GoalDAGParentNativeRosterDeclaredV1, task.GoalDAGParentScopedPermissionEvidenceV1{Selection: &task.GoalDAGParentNativeSelectionV1{Roster: b.roster, ScopedPermission: true, SharedOutput: true}})
	anchor, e := b.roster.ScopeAnchorDigest(m)
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: string(current.ID), ScopeRevision: m.Graph.GoalRevision, ScopeAnchorDigest: anchor, IssuedAt: now, ExpiresAt: now.Add(30 * time.Minute), Budget: contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 64}}
	for _, member := range b.roster.Members {
		if member.PatchLeaf != nil {
			review.Subjects = append(review.Subjects, member.Subject)
			review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: member.Subject.RunID, Path: member.PatchLeaf.Path})
		}
	}
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	grant := contract.ScopedPermissionGrantV1{Version: 1, GrantID: domain.NewID("grant"), OwnerScopeDigest: b211Digest(9000), PrincipalDigest: b211Digest(9001), Review: review, ReviewDigest: d, ConsentID: domain.NewID("consent"), ConsentProofDigest: b211Digest(9002), ApprovedAt: time.Now().UTC()}
	advanceScope(task.GoalDAGParentScopedPermissionIssueV1, task.GoalDAGParentScopedPermissionEvidenceV1{Grant: &grant, Principal: m.Principal})
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(grant)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
	pin, head, e := workflowsqlite.CreateScopedPermissionLedgerV1(t.Context(), path, grant)
	if e != nil {
		t.Fatal(e)
	}
	sp := task.GoalDAGParentScopedPermissionPinV1{Device: pin.Device, Inode: pin.Inode, DirectoryDevice: pin.DirectoryDevice, DirectoryInode: pin.DirectoryInode, ScopeKey: pin.ScopeKey, GrantDigest: pin.GrantDigest}
	advanceScope(task.GoalDAGParentScopedPermissionBindV1, task.GoalDAGParentScopedPermissionEvidenceV1{Pin: &sp, Head: &head})
	br, members, e := goalDAGParentRosterSharedReviewV1(m, b.roster, 262144, 65536, true, b.limits)
	if e != nil {
		t.Fatal(e)
	}
	now = time.Now().UTC()
	budget, e := task.NewGoalDAGParentSharedOutputMandateV1(m, br, members, m.Principal, b211Digest(9003), now, now.Add(30*time.Minute))
	if e != nil {
		t.Fatal(e)
	}
	advanceBudget(task.GoalDAGParentSharedOutputIssueV1, task.GoalDAGParentSharedOutputEvidenceV1{Mandate: &budget})
	name, e = workflowsqlite.SharedModelOutputLedgerFilenameV1(string(current.ID), a.parent.physical)
	if e != nil {
		t.Fatal(e)
	}
	path = filepath.Join(filepath.Dir(a.parent.scope.databasePath(a.parent.hash)), name)
	reader := func(ctx context.Context) ([]workflowsqlite.SharedModelOutputLedgerSourceV1, error) {
		var out []workflowsqlite.SharedModelOutputLedgerSourceV1
		for _, child := range a.children {
			if e := goalDAGAttachmentNoJournalV1(child); e != nil {
				return nil, e
			}
			if e := goalDAGAttachmentChildHistoryClearV1(ctx, child); e != nil {
				return nil, e
			}
		}
		for _, p := range br.Participants {
			out = append(out, workflowsqlite.SharedModelOutputLedgerSourceV1{ParticipantID: p.ID, PhysicalScopeDigest: p.PhysicalScopeDigest, State: workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1})
		}
		return out, nil
	}
	bp, bh, e := workflowsqlite.CreateSharedModelOutputLedgerV1(t.Context(), path, a.dirs[2], string(current.ID), br, reader)
	if e != nil {
		t.Fatal(e)
	}
	bpure := task.GoalDAGParentSharedOutputPinV1{Device: bp.Device, Inode: bp.Inode, DirectoryDevice: bp.DirectoryDevice, DirectoryInode: bp.DirectoryInode, ParentTaskID: current.ID, ScopeKey: bp.ScopeKey, ReviewDigest: bp.ReviewDigest}
	advanceBudget(task.GoalDAGParentSharedOutputBindV1, task.GoalDAGParentSharedOutputEvidenceV1{Pin: &bpure, Head: &bh})
	return f, a, g, current
}
func TestGoalDAGParentClaimB221SelectedScopeNotLegacyAuthority(t *testing.T) {
	for _, mode := range []string{"actual scope-only owner", "combined native scope and actual shared genesis"} {
		t.Run(mode, func(t *testing.T) {
			var f goalDAGPreviewFixtureV1
			var a *goalDAGParentActivationV1
			var g goalDAGParentActivationResultV1
			var current task.Task
			if mode == "actual scope-only owner" {
				b := b219New(t)
				i, r := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { return nil })
				o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), i, r.ChallengeID, r.ReviewDigest, nil)
				if e != nil || o == nil {
					t.Fatal("actual scope issuance", e)
				}
				f, a, g, current = b.f, b.a, b.g, o.current
			} else {
				f, a, g, current = b221CombinedScope(t)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(current)
			if e != nil || v.NativeScope == nil || v.NativeScope.Pin == nil || v.NativeScope.Pending != nil {
				t.Fatal("actual native scope bound", e)
			}
			before := b198SnapshotV1(t, f.scopes()...)
			calls := 0
			i, e := f.svc.newGoalDAGParentClaimIntentV1(t.Context(), a, g, current.Revision, v.HeadDigest, f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
			if e == nil && i != nil {
				r, e := i.presentation()
				if e != nil {
					t.Fatal(e)
				}
				out, e := f.svc.claimGoalDAGParentRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
				t.Errorf("legacy callback route admitted declared scope intent, claim=%v err=%v", out.Confirmed, e)
			}
			if calls != 0 {
				t.Errorf("legacy callback invoked %d", calls)
			}
			b206Unchanged(t, f, before)
			if !reflect.DeepEqual(b206Current(t, f).Task, current) {
				t.Error("legacy claim changed native parent")
			}
		})
	}
}
func TestGoalDAGParentClaimB221StaleIntentBeforeNativeScope(t *testing.T) {
	b := b219New(t)
	calls := 0
	i, r := b211Intent(t, b.f, b.a, b.g, b.g.Current, b.f.items[0], func(context.Context, goalDAGParentClaimReviewV1) error { calls++; return nil })
	scoped, p := b.intent(t, func(context.Context, goalDAGParentScopedReviewV1) error { return nil })
	o, e := b.f.svc.issueGoalDAGParentScopedPermissionV1(t.Context(), scoped, p.ChallengeID, p.ReviewDigest, nil)
	if e != nil || o == nil {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, b.f.scopes()...)
	out, e := b.f.svc.claimGoalDAGParentRootV1(t.Context(), i, r.ChallengeID, r.ParentHead)
	if e == nil || out.Confirmed || out.AttemptedRevision != 0 || calls != 0 {
		t.Errorf("stale intent consumed callback or attempted native claim: calls=%d err=%v", calls, e)
	}
	b206Unchanged(t, b.f, before)
}
