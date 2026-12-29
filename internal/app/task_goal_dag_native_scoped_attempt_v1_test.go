//go:build darwin || linux

package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b365ColdEvents(t *testing.T, b b219Fixture, id domain.RunID) ([]domain.Event, journalsqlite.GoalDAGNativeSelectedBirthPinV1) {
	t.Helper()
	path := b287OriginalJournal(t, b, 0)
	pin, e := os.Lstat(path)
	dir, de := os.Lstat(filepath.Dir(path))
	if e != nil || de != nil {
		t.Fatal(e, de)
	}
	j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), path, pin)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(t.Context(), id)
	ce := j.Close()
	if e != nil || ce != nil {
		t.Fatal(e, ce)
	}
	return events, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: pin, Directory: dir}
}

func TestNativeScopedAttemptB365Actual(t *testing.T) {
	b := b340New(t)
	o, calls := b312Owner(t, b)
	fake := &b340FakeProvider{}
	factories := 0
	var original map[string]string
	var originalPin journalsqlite.GoalDAGNativeSelectedBirthPinV1
	out, e := b.f.svc.observeOriginalNativeScopedAttemptV1(t.Context(), o, func(cfg config.Config) (ports.Provider, error) {
		factories++
		if cfg.Fingerprint() != b.roster.Members[0].Subject.ConfigFingerprint {
			return nil, ErrTaskConflict
		}
		original = b198SnapshotV1(t, b.f.scopes()...)
		path := b287OriginalJournal(t, b, 0)
		f, fe := os.Lstat(path)
		d, de := os.Lstat(filepath.Dir(path))
		if fe != nil || de != nil {
			t.Fatal(fe, de)
		}
		originalPin = journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: f, Directory: d}
		return fake, nil
	}, nil)
	if e != nil || !out.AttemptConfirmed || out.AskConfirmed || !out.Birth.ParentConfirmed || out.AskHead.Sequence != 8 || out.AttemptHead.Sequence != 9 || out.RunID != domain.RunID(b.roster.Members[0].Subject.RunID) || fake.calls != 1 || factories != 1 || *calls != 1 || o.held.Load() {
		t.Fatal("actual original attempt", e, out.AttemptConfirmed, fake.calls)
	}
	events, pin := b365ColdEvents(t, b, out.RunID)
	if len(events) != 9 || !os.SameFile(originalPin.File, pin.File) || !os.SameFile(originalPin.Directory, pin.Directory) || events[7].EventHash != out.AskHead.EventHash || events[8].EventHash != out.AttemptHead.EventHash {
		t.Fatal("original physical9 identity", len(events))
	}
	birth := out.Birth.Pairs.Children[0].Attempted
	route := out.Birth.Pairs.Artifacts.Draft.Children[0].Route
	observed, e := journalsqlite.ReadColdGoalDAGNativeSelectedAttemptV1(t.Context(), b287OriginalJournal(t, b, 0), originalPin, pin, birth, route, events)
	if e != nil || !reflect.DeepEqual(observed.Events, events) || !reflect.DeepEqual(observed.Attempt, events[8]) {
		t.Fatal("independent cold original9", e)
	}
	p, e := domain.Replay(events)
	op, unresolved := p.UnresolvedScopedApprovalV1()
	var body domain.ScopedApprovalAttemptedPayloadV1
	gd, _ := o.grant.Digest()
	if e != nil || !unresolved || p.PendingApproval == nil || op != p.PendingApproval.OperationID || p.PendingOperation != nil || p.LastMutationSeq != 0 || len(p.StartedOperations()) != 0 || json.Unmarshal(events[8].Payload, &body) != nil || body.GrantDigest != gd || body.TaskID != b.roster.Members[0].Subject.TaskID || body.PatchBefore != "absent" || body.PatchPath != "fixture.txt" || body.PatchBytes != uint64(len("synthetic")) {
		t.Fatal("original pending factual evidence", e)
	}
	_, v := b312Parent(t, b)
	if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("parent ledger changed")
	}
	sib := b287OriginalJournal(t, b, 1)
	sf, se := os.Lstat(sib)
	sd, de := os.Lstat(filepath.Dir(sib))
	if se != nil || de != nil {
		t.Fatal(se, de)
	}
	expected := out.Birth.Pairs.Children[1].Attempted
	sr := out.Birth.Pairs.Artifacts.Draft.Children[1].Route
	pair, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), sib, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: sf, Directory: sd}, expected, sr)
	if e != nil || !reflect.DeepEqual(pair, expected) {
		t.Fatal("sibling changed", e)
	}
	first, sc := b232Child(t, b, task.ID(out.Birth.Pairs.Children[0].TaskID))
	if !first.WorkflowBinding.Attached {
		t.Fatal("task changed")
	}
	if _, e = os.Lstat(filepath.Join(sc.scope.Workspace, "fixture.txt")); !os.IsNotExist(e) {
		t.Fatal("attempt performed file effect", e)
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	jp := b287OriginalJournal(t, b, 0)
	for _, path := range []string{jp, jp + "-wal", jp + "-shm", jp + "-journal", filepath.Dir(jp)} {
		delete(original, path)
		delete(after, path)
	}
	if !reflect.DeepEqual(original, after) {
		t.Fatal("non-Journal state changed")
	}
	trap := func(config.Config) (ports.Provider, error) {
		t.Fatal("original owner replayed factory")
		return nil, nil
	}
	if _, e = b.f.svc.observeOriginalNativeScopedAttemptV1(t.Context(), o, trap, nil); e == nil {
		t.Fatal("attempt owner replay")
	}
	if _, e = b.f.svc.observeOriginalNativeScopedInitialAskV1(t.Context(), o, trap, nil); e == nil {
		t.Fatal("old initial owner replay")
	}
}

func TestNativeScopedAttemptB365Holds(t *testing.T) {
	for _, mode := range []string{"prepare_unknown", "target_drift", "transfer_drift", "sibling_inode_drift", "parent_inode_drift", "after_append_unknown"} {
		t.Run(mode, func(t *testing.T) {
			b := b340New(t)
			o, _ := b312Owner(t, b)
			fake := &b340FakeProvider{}
			var target string
			for j, it := range b.a.items {
				if string(it.TaskID) == b.roster.Members[0].Subject.TaskID {
					target = filepath.Join(b.a.children[j].scope.Workspace, "fixture.txt")
				}
			}
			if target == "" {
				t.Fatal("original selected fixture path")
			}
			checkpoint := func(stage string, seq uint64) error {
				if stage == "attempt_prepared" && seq == 8 {
					if mode == "prepare_unknown" {
						return errors.New("synthetic preparation observation lost")
					}
					if mode == "target_drift" {
						return os.WriteFile(target, []byte("external synthetic drift"), 0600)
					}
				}
				if stage == "attempt_transferred" && seq == 8 && mode == "transfer_drift" {
					return os.WriteFile(target, []byte("external synthetic drift"), 0600)
				}
				if stage == "attempt_transferred" && seq == 8 && (mode == "sibling_inode_drift" || mode == "parent_inode_drift") {
					path := b287OriginalJournal(t, b, 1)
					if mode == "parent_inode_drift" {
						path = b.a.parent.scope.databasePath(b.a.parent.hash)
					}
					old, e := os.Lstat(path)
					if e != nil {
						return e
					}
					raw, e := os.ReadFile(path)
					if e != nil {
						return e
					}
					if e = os.Rename(path, path+".fixture-original"); e != nil {
						return e
					}
					if e = os.WriteFile(path, raw, old.Mode().Perm()); e != nil {
						return e
					}
					current, e := os.Lstat(path)
					if e != nil || os.SameFile(old, current) {
						return errors.New("fixture did not replace original inode")
					}
				}

				if stage == "after_attempt_append" && seq == 9 && mode == "after_append_unknown" {
					return errors.New("synthetic original9 acknowledgement lost")
				}
				return nil
			}
			out, e := b.f.svc.observeOriginalNativeScopedAttemptV1(t.Context(), o, func(config.Config) (ports.Provider, error) { return fake, nil }, checkpoint)
			if e == nil || out.AttemptConfirmed || out.AskConfirmed || out.AttemptHead.Sequence != 0 || !out.Birth.ParentConfirmed || !o.held.Load() || fake.calls != 1 {
				t.Fatal("unknown or stale original confirmed", e, out.AttemptConfirmed, fake.calls)
			}
			events, _ := b365ColdEvents(t, b, out.RunID)
			want := 8
			if mode == "after_append_unknown" {
				want = 9
			}
			if len(events) != want {
				t.Fatalf("wrong original retained seq: got %d want %d", len(events), want)
			}
			p, e := domain.Replay(events)
			_, held := p.UnresolvedScopedApprovalV1()
			if e != nil || held != (want == 9) || p.PendingApproval == nil || p.PendingOperation != nil || p.LastMutationSeq != 0 || len(p.StartedOperations()) != 0 {
				t.Fatal("unknown original facts changed", e)
			}
			_, v := b312Parent(t, b)
			// Owner is poisoned after unknown; independently require physical ledger genesis.
			if v.Sequence != 6 || v.NativeScope.Birth == nil || v.NativeScope.Snapshot.Head != o.head || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("unknown consumed ledger")
			}
			if mode == "target_drift" || mode == "transfer_drift" {
				raw, re := os.ReadFile(target)
				if re != nil || string(raw) != "external synthetic drift" {
					t.Fatal("external fixture drift overwritten", re)
				}
			} else if _, e = os.Lstat(target); !os.IsNotExist(e) {
				t.Fatal("attempt effect", e)
			}
			if _, e = b.f.svc.observeOriginalNativeScopedAttemptV1(t.Context(), o, func(config.Config) (ports.Provider, error) { t.Fatal("unknown owner retry"); return nil, nil }, nil); e == nil {
				t.Fatal("owner rearmed")
			}
		})
	}
}
