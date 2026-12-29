//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b223Intent(t *testing.T, b *b217Fixture, auth goalDAGParentNativeBudgetAuthenticateV1) (*goalDAGParentNativeBudgetIntentV1, goalDAGParentNativeBudgetReviewV1, error) {
	t.Helper()
	i, e := b.f.svc.newGoalDAGParentNativeBudgetIntentV1(t.Context(), b.a, b.genesis, b.roster, 262144, 65536, true, b.limits, 30*time.Minute, auth, func(context.Context, task.ID) (os.FileInfo, error) { return nil, nil })
	if e != nil {
		return nil, goalDAGParentNativeBudgetReviewV1{}, e
	}
	p, e := i.presentation()
	return i, p, e
}
func b223Row(t *testing.T, b *b217Fixture) (task.Task, task.GoalDAGParentCapacityViewV1) {
	t.Helper()
	pin, e := tasksqlite.ObserveGoalDAGParentCapacityPinV1(b.a.parent.scope.databasePath(b.a.parent.hash), b.a.parent.databaseFiles[0])
	if e != nil {
		t.Fatal(e)
	}
	row, e := tasksqlite.ReadColdGoalDAGParentCapacityV1(t.Context(), pin, b.genesis.Current.ID, 0, "")
	if e != nil {
		t.Fatal(e)
	}
	v, e := task.ReadGoalDAGParentCapacityV1(row)
	if e != nil {
		t.Fatal(e)
	}
	return row, v
}
func b223Path(t *testing.T, b *b217Fixture) string {
	t.Helper()
	n, e := workflowsqlite.SharedModelOutputLedgerFilenameV1(string(b.genesis.Current.ID), b.a.parent.physical)
	if e != nil {
		t.Fatal(e)
	}
	return filepath.Join(filepath.Dir(b.a.parent.scope.databasePath(b.a.parent.hash)), n)
}
func TestGoalDAGParentNativeBudgetB223DurableRoster(t *testing.T) {
	b := b217New(t)
	children := []TaskScope{b.f.items[0].Scope, b.f.items[1].Scope}
	before := goalDAGSnapshotV1(t, children...)
	calls := 0
	i, p, e := b223Intent(t, b, func(_ context.Context, x goalDAGParentNativeBudgetReviewV1) error {
		calls++
		if !reflect.DeepEqual(x.Selection.Roster, b.roster) || !x.Selection.SharedOutput || x.Selection.ScopedPermission {
			t.Fatal("wrong exact reviewed selection")
		}
		l, e := lock.AcquireExistingPinned(workspaceLockPath(b.a.parent.scope.StateDir, b.a.parent.hash), b.a.locker)
		if e != nil {
			return e
		}
		if e = l.Release(); e != nil {
			return e
		}
		x.Selection.Roster.Members[0].Subject.RunID = string(domain.NewRunID())
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	p.Selection.Roster.Members[0].Subject.RunID = string(domain.NewRunID())
	p.Budget.Review.Participants[0].RunID = domain.NewRunID()
	path := b223Path(t, b)
	var phases []string
	n, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, p.Budget.Challenge, func(phase string) error {
		phases = append(phases, phase)
		row, v := b223Row(t, b)
		if v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection.Roster, b.roster) || !v.NativeScope.Selection.SharedOutput || v.NativeScope.Selection.ScopedPermission || v.NativeScope.Grant != nil {
			t.Fatal("native roster missing or changed")
		}
		_, stat := os.Lstat(path)
		switch phase {
		case goalDAGBudgetAfterNativeDeclareV1:
			if v.Sequence != 1 || v.SharedOutput != nil || !errors.Is(stat, os.ErrNotExist) {
				t.Fatal("declare ordering", v, stat)
			}
		case goalDAGBudgetAfterIssueV1:
			if v.Sequence != 2 || v.SharedOutput == nil || !v.SharedOutput.Issued || v.SharedOutput.Pin != nil || !errors.Is(stat, os.ErrNotExist) {
				t.Fatal("issue ordering", v, stat)
			}
		case goalDAGBudgetAfterCreateV1:
			if v.Sequence != 2 || v.SharedOutput == nil || v.SharedOutput.Pin != nil || stat != nil {
				t.Fatal("create ordering", v, stat)
			}
		case goalDAGBudgetAfterBindV1:
			if v.Sequence != 3 || v.SharedOutput == nil || v.SharedOutput.Pin == nil || stat != nil {
				t.Fatal("bind ordering", v, stat)
			}
		default:
			t.Fatal("unexpected phase", phase)
		}
		if row.Revision != b.genesis.Current.Revision+v.Sequence {
			t.Fatal("not actual original parent revision")
		}
		return nil
	})
	if e != nil || n == nil || calls != 1 || !reflect.DeepEqual(phases, []string{goalDAGBudgetAfterNativeDeclareV1, goalDAGBudgetAfterIssueV1, goalDAGBudgetAfterCreateV1, goalDAGBudgetAfterBindV1}) {
		t.Fatal("actual selected issue", e, calls, phases)
	}
	row, v := b223Row(t, b)
	if v.Sequence != 3 || v.SharedOutput == nil || v.SharedOutput.Head == nil || v.SharedOutput.Head.Sequence != 0 || v.SharedOutput.ReservedRequests != 0 || len(v.Claims) != 0 || !reflect.DeepEqual(row, *n.budget.current.Load()) || !reflect.DeepEqual(before, goalDAGSnapshotV1(t, children...)) {
		t.Fatal("unexpected native initial state", v)
	}
	sources, e := n.budget.sources(t.Context())
	if e != nil || len(sources) != 4 {
		t.Fatal(e)
	}
	for _, src := range sources {
		if src.State != workflowsqlite.SharedModelOutputLedgerSourceNotCreatedV1 || len(src.Events) != 0 {
			t.Fatal("unexpected original Run")
		}
	}
	if e = goalDAGParentClaimSharedV1(t.Context(), b.f.svc, b.a, row); e != nil {
		t.Fatal("actual bound genesis proof", e)
	}
	// Native child claim/attachment is a separate real route, not exercised.
}
func TestGoalDAGParentNativeBudgetB223LostAcknowledgment(t *testing.T) {
	for _, want := range []struct {
		phase string
		seq   uint64
		file  bool
	}{{goalDAGBudgetAfterNativeDeclareV1, 1, false}, {goalDAGBudgetAfterIssueV1, 2, false}, {goalDAGBudgetAfterCreateV1, 2, true}, {goalDAGBudgetAfterBindV1, 3, true}} {
		t.Run(want.phase, func(t *testing.T) {
			b := b217New(t)
			calls := 0
			auth := func(context.Context, goalDAGParentNativeBudgetReviewV1) error { calls++; return nil }
			i, r, e := b223Intent(t, b, auth)
			if e != nil {
				t.Fatal(e)
			}
			path := b223Path(t, b)
			n, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, func(phase string) error {
				if phase == want.phase {
					return errors.New("synthetic lost acknowledgment")
				}
				return nil
			})
			if e == nil || n != nil || calls != 1 {
				t.Fatal("unknown exposed owner", e, calls)
			}
			row, v := b223Row(t, b)
			_, st := os.Lstat(path)
			if v.Sequence != want.seq || v.NativeScope == nil || !reflect.DeepEqual(v.NativeScope.Selection.Roster, b.roster) || want.file != (st == nil) || (!want.file && !errors.Is(st, os.ErrNotExist)) {
				t.Fatal("original durable state not retained", v, st)
			}
			if n, e = b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, r.Budget.Challenge, nil); e == nil || n != nil {
				t.Fatal("replayed consumed intent")
			}
			if j, _, e := b223Intent(t, b, auth); e == nil || j != nil {
				t.Fatal("new intent adopted original unknown")
			}
			got, _ := b223Row(t, b)
			if calls != 1 || !reflect.DeepEqual(got, row) {
				t.Fatal("unknown reissued or moved")
			}
		})
	}
}
func TestGoalDAGParentNativeBudgetB223DeniedAndStale(t *testing.T) {
	b := b217New(t)
	i, p, e := b223Intent(t, b, func(context.Context, goalDAGParentNativeBudgetReviewV1) error {
		return errors.New("deny synthetic review")
	})
	if e != nil {
		t.Fatal(e)
	}
	if n, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, p.Budget.Challenge, nil); e == nil || n != nil {
		t.Fatal("denial created owner")
	}
	row, v := b223Row(t, b)
	if v.Sequence != 0 || v.NativeScope != nil || !reflect.DeepEqual(row, b.genesis.Current) {
		t.Fatal("denial changed parent")
	}
	path := b223Path(t, b)
	if _, e = os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("denial created ledger")
	}
}

func TestGoalDAGParentNativeBudgetB223LedgerLostAfterBind(t *testing.T) {
	b := b217New(t)
	auth := func(context.Context, goalDAGParentNativeBudgetReviewV1) error { return nil }
	i, p, e := b223Intent(t, b, auth)
	if e != nil {
		t.Fatal(e)
	}
	path := b223Path(t, b)
	n, e := b.f.svc.issueGoalDAGParentNativeBudgetV1(t.Context(), i, p.Budget.Challenge, func(phase string) error {
		if phase == goalDAGBudgetAfterBindV1 {
			return os.Remove(path)
		}
		return nil
	})
	if e == nil || n != nil {
		t.Fatal("lost ledger exposed owner", e)
	}
	prior, v := b223Row(t, b)
	if v.Sequence != 3 || v.SharedOutput == nil || v.SharedOutput.Pin == nil || v.SharedOutput.Head == nil {
		t.Fatal("lost ledger cleared original issuance", v)
	}
	if j, _, e := b223Intent(t, b, auth); e == nil || j != nil {
		t.Fatal("new intent recreated lost ledger")
	}
	current, _ := b223Row(t, b)
	if !reflect.DeepEqual(prior, current) {
		t.Fatal("lost ledger changed original parent")
	}
	if _, e = os.Lstat(path); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("lost ledger recreated")
	}
}
