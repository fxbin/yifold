package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestOpenExistingPinnedSchemaV1(t *testing.T) {
	ctx := context.Background()
	{
		p := filepath.Join(t.TempDir(), "tasks.db")
		if _, e := OpenExistingPinned(ctx, p, nil); e == nil {
			t.Fatal("missing pin accepted")
		}
		if _, e := os.Lstat(p); !os.IsNotExist(e) {
			t.Fatal("missing db created", e)
		}
		// Real original schema from generic first-time initialization.
		s, e := Open(ctx, p, false)
		if e != nil {
			t.Fatal(e)
		}
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		before, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		s, e = OpenExistingPinned(ctx, p, before)
		if e != nil {
			t.Fatal("actual known schema not accepted", e)
		}
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		// The optional original issue-source guard is a known schema object.
		s, e = Open(ctx, p, false)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.db.ExecContext(ctx, guardIssueSource); e != nil {
			t.Fatal(e)
		}
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		pin, e := os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		s, e = OpenExistingPinned(ctx, p, pin)
		if e != nil {
			t.Fatal("original optional issue guard rejected", e)
		}
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		// Unknown schema object cannot become execution authority.
		s, e = Open(ctx, p, false)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = s.db.ExecContext(ctx, "CREATE TRIGGER unexpected AFTER INSERT ON tasks BEGIN SELECT 1; END"); e != nil {
			t.Fatal(e)
		}
		if e = s.Close(); e != nil {
			t.Fatal(e)
		}
		pin, e = os.Stat(p)
		if e != nil {
			t.Fatal(e)
		}
		if s, e = OpenExistingPinned(ctx, p, pin); e == nil {
			s.Close()
			t.Fatal("arbitrary trigger accepted")
		}
		other := filepath.Join(filepath.Dir(p), "other.db")
		if _, e = OpenExistingPinned(ctx, other, pin); e == nil {
			t.Fatal("wrong file accepted")
		}
		if _, e = os.Lstat(other); !os.IsNotExist(e) {
			t.Fatal("wrong file created", e)
		}
	}
}

func TestCreateExistingGoalFollowupExactSourceV1(t *testing.T) {
	f := newAggregateSQLiteFixtureV1(t)
	accepted, e := f.commit(t)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.store.Close(); e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(f.path)
	if e != nil {
		t.Fatal(e)
	}
	s, e := OpenExistingPinned(t.Context(), f.path, info)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	now := time.Now().UTC()
	at := now.Add(-time.Second)
	newTask := func(when time.Time) task.Task {
		t.Helper()
		c, e := task.New(accepted.WorkspaceHash, task.Definition{Goal: "new independent followup", Criteria: accepted.Definition.Criteria}, when)
		if e != nil {
			t.Fatal(e)
		}
		return c
	}
	c := newTask(now)
	if e = s.CreateExistingGoalFollowupV1(t.Context(), c, accepted, at, at.Add(5*time.Minute)); e != nil {
		t.Fatal("exact typed source transaction", e)
	}
	if got, a, e := s.Read(t.Context(), c.ID); e != nil || len(a) != 0 || !reflect.DeepEqual(got, c) {
		t.Fatal("new ordinary exact row", e)
	}
	if e = s.CreateExistingGoalFollowupV1(t.Context(), c, accepted, at, at.Add(5*time.Minute)); e == nil {
		t.Fatal("duplicate exact ordinary row")
	}
	expired := at.Add(-10 * time.Minute)
	bad := newTask(expired.Add(time.Second))
	if e = s.CreateExistingGoalFollowupV1(t.Context(), bad, accepted, expired, expired.Add(5*time.Minute)); e == nil {
		t.Fatal("expired pre-insert accepted")
	}
	if _, _, e = s.Read(t.Context(), bad.ID); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("expired row exists", e)
	}
	bad = newTask(now)
	wrong := accepted
	wrong.GoalAggregateAcceptance = nil
	if e = s.CreateExistingGoalFollowupV1(t.Context(), bad, wrong, at, at.Add(5*time.Minute)); e == nil {
		t.Fatal("wrong source row accepted")
	}
	if _, _, e = s.Read(t.Context(), bad.ID); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal(e)
	}
	// Actual test-owned schema change after opening; the transaction-level
	// verifier must still fail before an INSERT invokes this new trigger.
	if _, e = s.db.ExecContext(t.Context(), "CREATE TRIGGER unexpected AFTER INSERT ON tasks BEGIN SELECT 1; END"); e != nil {
		t.Fatal(e)
	}
	bad = newTask(now)
	if e = s.CreateExistingGoalFollowupV1(t.Context(), bad, accepted, at, at.Add(5*time.Minute)); e == nil {
		t.Fatal("schema drift accepted in insert transaction")
	}
	if _, _, e = s.Read(t.Context(), bad.ID); !errors.Is(e, sql.ErrNoRows) {
		t.Fatal("unexpected row", e)
	}
	if got, _, e := s.Read(t.Context(), accepted.ID); e != nil || !reflect.DeepEqual(got, accepted) {
		t.Fatal("original source changed", e)
	}
}
