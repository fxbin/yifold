//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

func b231Intent(t *testing.T, b b219Fixture, o *goalDAGParentScopedOwnerV1, auth goalDAGParentScopedRevokeAuthenticateV1) (*goalDAGParentScopedRevokeIntentV1, goalDAGParentScopedRevokeReviewV1, string) {
	t.Helper()
	i, e := b.f.svc.newGoalDAGParentScopedRevokeIntentV1(t.Context(), o, time.Minute, auth)
	if e != nil || i == nil {
		t.Fatal("original revoke intent", e)
	}
	r, d, e := i.presentation()
	if e != nil {
		t.Fatal(e)
	}
	return i, r, d
}
func TestGoalDAGParentScopedRevokeB231Actual(t *testing.T) {
	b := b219New(t)
	child := b.childSnapshot(t)
	o, grantCalls := b224Issue(t, b)
	var revokeCalls int
	r, review, d := b231Intent(t, b, o, func(_ context.Context, q goalDAGParentScopedRevokeReviewV1) error {
		revokeCalls++
		gd, _ := o.grant.Digest()
		if q.GrantDigest != gd || q.LedgerHead != o.head || q.ParentRevision != o.current.Revision || q.Original.ReviewDigest != o.intent.review.ReviewDigest || q.ChallengeID == o.intent.review.ChallengeID || !reflect.DeepEqual(q.Original.Roster, b.roster) {
			t.Fatal("revoke display not exact original")
		}
		q.Original.Roster.Members[0].PatchLeaf.Path = "untrusted"
		q.Original.Review.PatchRoots[0].Path = "untrusted"
		return nil
	})
	if out, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || out != nil || revokeCalls != 0 {
		t.Fatal("claim after revoke selection")
	}
	review.Original.Review.Subjects[0].RunID = "mutated presentation"
	out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, review.ChallengeID, d, nil)
	if e != nil || out == nil || !out.Confirmed || !out.ReviewOnly || !o.held.Load() || *grantCalls != 1 || revokeCalls != 1 {
		t.Fatal("actual revoke", e, out)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(out.Current)
	if e != nil || v.Sequence != 5 || len(v.Claims) != 0 || v.NativeScope.Pending != nil || v.NativeScope.Snapshot.Head != out.Head || !v.NativeScope.Snapshot.Usage.Revoked {
		t.Fatal("exact parent", e)
	}
	cold, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), o.intent.parentPin, out.Current.ID, out.Current.Revision, v.HeadDigest)
	if e != nil || !reflect.DeepEqual(cold, out.Current) {
		t.Fatal("cold parent", e)
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), o.intent.path, o.pin, o.grant, out.Head)
	if e != nil || len(read.Events) != 1 || read.Events[0].Revocation == nil || read.Events[0].Revocation.ConsentProofDigest == o.grant.ConsentProofDigest || read.Events[0].Revocation.ConsentID == o.grant.ConsentID || read.Snapshot != *v.NativeScope.Snapshot {
		t.Fatal("actual revocation receipt", e)
	}
	if !reflect.DeepEqual(child, b.childSnapshot(t)) {
		t.Fatal("children changed")
	}
	if q, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, review.ChallengeID, d, nil); e == nil || q != nil || revokeCalls != 1 {
		t.Fatal("repeated revoke")
	}
	if q, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || q != nil {
		t.Fatal("claim after revoked")
	}
	if q, e := b.f.svc.newGoalDAGParentScopedRevokeIntentV1(t.Context(), o, time.Minute, func(context.Context, goalDAGParentScopedRevokeReviewV1) error { t.Fatal("reissued revoke"); return nil }); e == nil || q != nil {
		t.Fatal("new revoke after original")
	}
}
func TestGoalDAGParentScopedRevokeB231UnknownBoundaries(t *testing.T) {
	for _, tc := range []struct {
		phase     string
		parentSeq uint64
		revoked   bool
	}{{goalDAGParentScopedAfterRevokeIntentV1, 4, false}, {goalDAGParentScopedAfterRevokeLedgerV1, 4, true}, {goalDAGParentScopedAfterRevokePublishV1, 5, true}} {
		t.Run(tc.phase, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			child := b.childSnapshot(t)
			calls := 0
			r, q, d := b231Intent(t, b, o, func(context.Context, goalDAGParentScopedRevokeReviewV1) error { calls++; return nil })
			out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d, func(phase string) error {
				if phase == tc.phase {
					return errors.New("synthetic lost revocation acknowledgment")
				}
				return nil
			})
			if out != nil || !errors.Is(e, errGoalDAGParentScopedHoldV1) || !o.held.Load() || calls != 1 {
				t.Fatal(out, e)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			if e != nil || v.Sequence != tc.parentSeq || len(v.Claims) != 0 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
				t.Fatal("parent facts", v, e)
			}
			if (v.NativeScope.Pending != nil) != (tc.parentSeq == 4) {
				t.Fatal("pending intent lost")
			}
			h := o.head
			if tc.revoked {
				if tc.parentSeq == 4 {
					h = contract.ScopedPermissionHeadV1{Sequence: v.NativeScope.Pending.Sequence, Hash: v.NativeScope.Pending.EventHash}
				} else {
					h = v.NativeScope.Snapshot.Head
				}
			}
			read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), o.intent.path, o.pin, o.grant, h)
			if e != nil || read.Snapshot.Usage.Revoked != tc.revoked {
				t.Fatal("actual old/new head", e)
			}
			if out, e = b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d, nil); e == nil || out != nil || calls != 1 {
				t.Fatal("unknown revoke replay")
			}
			if cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || cohort != nil {
				t.Fatal("unknown claim")
			}
		})
	}
}
func TestGoalDAGParentScopedRevokeB231RefusalAndDrift(t *testing.T) {
	for _, kind := range []string{"refusal", "other slot", "foreign pin", "drift during callback", "lost ledger before publish"} {
		t.Run(kind, func(t *testing.T) {
			b := b219New(t)
			o, _ := b224Issue(t, b)
			calls := 0
			r, q, d := b231Intent(t, b, o, func(context.Context, goalDAGParentScopedRevokeReviewV1) error {
				calls++
				if kind == "refusal" {
					return errors.New("refused")
				}
				if kind == "drift during callback" {
					return os.WriteFile(b224Counterpart(t, o)+"-wal", []byte("ambiguous during callback"), 0600)
				}
				return nil
			})
			if kind == "other slot" {
				if e := os.WriteFile(b224Counterpart(t, o), []byte("ambiguous counterpart"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			if kind == "foreign pin" {
				if e := os.Rename(o.intent.path, o.intent.path+".retained"); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(o.intent.path, []byte("foreign replacement"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			child := b.childSnapshot(t)
			out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d, func(phase string) error {
				if kind == "lost ledger before publish" && phase == goalDAGParentScopedAfterRevokeLedgerV1 {
					return os.Rename(o.intent.path, o.intent.path+".retained")
				}
				return nil
			})
			if e == nil || out != nil || !o.held.Load() {
				t.Fatal("ambiguous revoke issued", kind)
			}
			v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
			seq := uint64(3)
			if kind == "lost ledger before publish" {
				seq = 4
			}
			if e != nil || v.Sequence != seq || len(v.Claims) != 0 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
				t.Fatal(v, e)
			}
			if kind == "other slot" || kind == "foreign pin" {
				if calls != 0 {
					t.Fatal("bad preflight prompted")
				}
			} else if calls != 1 {
				t.Fatal("wrong callback count")
			}
			if cohort, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || cohort != nil {
				t.Fatal("refused/drift grant resumed")
			}
		})
	}
}
func TestGoalDAGParentScopedRevokeB231ActualDeadline(t *testing.T) {
	b := b219New(t)
	o, _ := b224Issue(t, b)
	called := false
	r, e := b.f.svc.newGoalDAGParentScopedRevokeIntentV1(t.Context(), o, 6*time.Second, func(ctx context.Context, _ goalDAGParentScopedRevokeReviewV1) error {
		called = true
		<-ctx.Done()
		if !errors.Is(ctx.Err(), context.DeadlineExceeded) {
			t.Fatal(ctx.Err())
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	q, d, e := r.presentation()
	if e != nil {
		t.Fatal(e)
	}
	out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d, nil)
	if e == nil || out != nil || !called || !o.held.Load() {
		t.Fatal("late revocation auth minted")
	}
	v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
	if e != nil || v.Sequence != 3 || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("late auth mutated", e)
	}
}
func TestGoalDAGParentScopedRevokeB231ClaimFirstNotPreclaimRevoke(t *testing.T) {
	b := b219New(t)
	o, _ := b224Issue(t, b)
	c, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil)
	if e != nil || c == nil {
		t.Fatal(e)
	}
	r, e := b.f.svc.newGoalDAGParentScopedRevokeIntentV1(t.Context(), o, time.Minute, func(context.Context, goalDAGParentScopedRevokeReviewV1) error {
		t.Fatal("preclaim revoke after claim")
		return nil
	})
	if e == nil || r != nil || o.held.Load() {
		t.Fatal("preclaim revocation after claimed cohort", e)
	}
}

func TestGoalDAGParentScopedRevokeB231InitialCounterpartAndWrongChallenge(t *testing.T) {
	t.Run("counterpart before revoke selection", func(t *testing.T) {
		b := b219New(t)
		o, _ := b224Issue(t, b)
		child := b.childSnapshot(t)
		path := b224Counterpart(t, o) + "-shm"
		if e := os.WriteFile(path, []byte("ambiguous counterpart"), 0600); e != nil {
			t.Fatal(e)
		}
		r, e := b.f.svc.newGoalDAGParentScopedRevokeIntentV1(t.Context(), o, time.Minute, func(context.Context, goalDAGParentScopedRevokeReviewV1) error {
			t.Fatal("invalid source callback")
			return nil
		})
		if e == nil || r != nil || !o.held.Load() {
			t.Fatal("preexisting counterpart allowed")
		}
		v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
		if e != nil || v.Sequence != 3 || !reflect.DeepEqual(child, b.childSnapshot(t)) {
			t.Fatal(v, e)
		}
		if c, e := b.f.svc.claimGoalDAGParentScopedCohortV1(t.Context(), o, nil); e == nil || c != nil {
			t.Fatal("invalid revoke reopened claims")
		}
	})
	t.Run("wrong challenge never authenticates", func(t *testing.T) {
		b := b219New(t)
		o, _ := b224Issue(t, b)
		calls := 0
		r, q, d := b231Intent(t, b, o, func(context.Context, goalDAGParentScopedRevokeReviewV1) error { calls++; return nil })
		if out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID+"wrong", d, nil); e == nil || out != nil || calls != 0 {
			t.Fatal("wrong challenge authenticated")
		}
		if out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d+"bad", nil); e == nil || out != nil || calls != 0 {
			t.Fatal("wrong digest authenticated")
		}
		v, e := task.ReadGoalDAGParentCapacityV1(b.current(t))
		if e != nil || v.Sequence != 3 {
			t.Fatal(v, e)
		}
		out, e := b.f.svc.revokeGoalDAGParentScopedPermissionV1(t.Context(), r, q.ChallengeID, d, nil)
		if e != nil || out == nil || calls != 1 {
			t.Fatal("same original exact challenge", e)
		}
	})
}
