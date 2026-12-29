//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestGoalDAGNativeScopedRuntimeOwnerB325Actual(t *testing.T) {
	b := b219New(t)
	o, calls := b312Owner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider forbidden") }
	var escaped *goalDAGNativeScopedRuntimeOwnerV1
	var invoked int
	var before map[string]string
	out, e := b.f.svc.observeOriginalNativeScopedRuntimeOwnerV1(t.Context(), o, nil, nil, func(ctx context.Context, h *goalDAGNativeScopedRuntimeOwnerV1) error {
		invoked++
		escaped = h
		l, e := lock.AcquireExistingPinned(workspaceLockPath(b.a.parent.scope.StateDir, b.a.parent.hash), b.a.locker)
		if e != nil {
			return e
		}
		if e = l.Release(); e != nil {
			return e
		}
		before = b198SnapshotV1(t, b.f.scopes()...)
		if len(h.members) != 2 || !h.active || h.original != o || !h.source.published.out.ParentConfirmed {
			return ErrTaskConflict
		}
		for _, m := range h.members {
			fake := *m
			if h.inspectMemberV1(ctx, b.f.svc, &fake) == nil {
				t.Fatal("copied member accepted")
			}
			start := make(chan struct{})
			results := make(chan error, 2)
			for j := 0; j < 2; j++ {
				go func() { <-start; results <- h.inspectMemberV1(ctx, b.f.svc, m) }()
			}
			close(start)
			first, second := <-results, <-results
			if (first == nil) == (second == nil) {
				return errors.New("local member preflight was not one-use under concurrency")
			}
			if h.inspectMemberV1(ctx, b.f.svc, m) == nil {
				t.Fatal("repeat member accepted")
			}
		}
		return nil
	})
	if e != nil || !out.ParentConfirmed || invoked != 1 || escaped == nil || escaped.active || *calls != 1 || trap.Load() != 0 || o.held.Load() {
		t.Fatal("local original preflight", e)
	}
	b312CheckActual(t, b, o, out)
	if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) || escaped.inspectMemberV1(t.Context(), b.f.svc, escaped.members[0]) == nil || escaped.recheck(t.Context(), b.f.svc) == nil {
		t.Fatal("detached owner accepted or mutated original")
	}
	if _, e = b.f.svc.observeOriginalNativeScopedRuntimeOwnerV1(t.Context(), o, nil, nil, func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error { t.Fatal("replay"); return nil }); e == nil || trap.Load() != 0 {
		t.Fatal("original reused")
	}
}

func TestGoalDAGNativeScopedRuntimeOwnerB325PostReleaseDrift(t *testing.T) {
	b := b219New(t)
	o, _ := b312Owner(t, b)
	var called int
	out, e := b.f.svc.observeOriginalNativeScopedRuntimeOwnerV1(t.Context(), o, nil, func() error {
		// Parent birth already confirmed, but the immutable original second Journal
		// is now replaced by equal bytes at a different inode before owner entry.
		p := b287OriginalJournal(t, b, 1)
		raw, e := os.ReadFile(p)
		if e != nil {
			return e
		}
		if e = os.Rename(p, p+".original"); e != nil {
			return e
		}
		return os.WriteFile(p, raw, 0600)
	}, func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error { called++; return nil })
	if e == nil || !out.ParentConfirmed || !out.Pairs.AllPairsBorn || called != 0 || !o.held.Load() {
		t.Fatal("post-release drift reached owner", e)
	}
	_, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head {
		t.Fatal("durable original birth changed")
	}
}

func TestGoalDAGNativeScopedRuntimeOwnerB325UnknownParentNoEntry(t *testing.T) {
	b := b219New(t)
	o, _ := b312Owner(t, b)
	called := 0
	out, e := b.f.svc.observeOriginalNativeScopedRuntimeOwnerV1(t.Context(), o, func(stage string) error {
		if stage == "after_parent_birth" {
			return errors.New("lost confirmation")
		}
		return nil
	}, nil, func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error { called++; return nil })
	if e == nil || out.ParentConfirmed || called != 0 || !o.held.Load() {
		t.Fatal("unknown parent reached owner", e)
	}
	_, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil {
		t.Fatal("actual committed birth lost")
	}
}
