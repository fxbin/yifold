//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

func TestProjectVerificationSingleReservationClaimModeV1(t *testing.T) {
	mode := workflow.ProjectVerificationSingleModeV1
	for _, c := range []struct {
		name string
		body string
		want string
		bad  bool
	}{
		{"legacy absent", `{"version":1}`, "", false},
		{"literal single", `{"mode":"` + mode + `","version":1}`, mode, false},
		{"unknown", `{"mode":"unknown","version":1}`, "", true},
		{"empty", `{"mode":"","version":1}`, "", true},
		{"null", `{"mode":null,"version":1}`, "", true},
		{"number", `{"mode":1,"version":1}`, "", true},
		{"alias", `{"Mode":"` + mode + `","version":1}`, "", true},
		{"duplicate exact", `{"mode":"` + mode + `","mode":"` + mode + `","version":1}`, "", true},
		{"duplicate alias", `{"Mode":"unknown","mode":"` + mode + `","version":1}`, "", true},
		{"unordered", `{"version":1,"mode":"` + mode + `"}`, "", true},
		{"not object", `[]`, "", true},
		{"trailing", `{}{}`, "", true},
		{"overflow", strings.Repeat(" ", projectVerificationPairReviewRecordMax+1), "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := projectVerificationReservationClaimModeV1(workflowsqlite.ScheduleContinuationRecord{Body: []byte(c.body)})
			if c.bad {
				if !errors.Is(err, ErrStateCorrupt) {
					t.Fatalf("mode corruption not rejected: %v", err)
				}
				return
			}
			if err != nil || got != c.want {
				t.Fatalf("mode dispatch: %q, %v", got, err)
			}
		})
	}
}

func singleReservationFixtureV1(t *testing.T, launchID, criterionID, checkID, containerID string) (pairReviewTestReader, map[string]workflowsqlite.ScheduleContinuationRecord, string) {
	t.Helper()
	reader, records, slot := newSingleReviewTestFixtureForReservation(t, launchID, criterionID, checkID, containerID)
	typed, ok := reader.(pairReviewTestReader)
	if !ok || !projectVerificationPairReviewDigestPin(slot) || len(records) != 2 {
		t.Fatal("invalid independently reconstructed synthetic single fixture")
	}
	gotSlot, gotContainer, err := readProjectVerificationSingleReservationEvidenceV1(typed, launchID, pairReviewTestPin("a"), pairReviewTestPin("b"), records)
	if err != nil || gotSlot != slot || gotContainer != containerID {
		t.Fatalf("historical single fixture not independently verified: %v", err)
	}
	return typed, records, slot
}

func mergeSingleReservationFixtureV1(t *testing.T, reader pairReviewTestReader, records map[string]workflowsqlite.ScheduleContinuationRecord, otherReader pairReviewTestReader, otherRecords map[string]workflowsqlite.ScheduleContinuationRecord) {
	t.Helper()
	for key, raw := range otherReader {
		if existing, ok := reader[key]; ok && !bytes.Equal(existing, raw) {
			t.Fatal("synthetic artifact digest collision")
		}
		reader[key] = raw
	}
	for key, record := range otherRecords {
		if _, ok := records[key]; ok {
			t.Fatal("synthetic launch collision")
		}
		records[key] = record
	}
}

func TestProjectVerificationSingleReservationMixedHistoryV1(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		change func(*pairReviewTestFixture, pairReviewTestReader, map[string]workflowsqlite.ScheduleContinuationRecord)
		want   error
	}{
		{"distinct verified mixed history", nil, nil},
		{"single unresolved", func(_ *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			delete(rows, "result:single_first")
		}, ErrTaskUnverified},
		{"single orphan result", func(_ *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			delete(rows, "start:single_first")
		}, ErrStateCorrupt},
		{"pair unresolved", func(f *pairReviewTestFixture, _ pairReviewTestReader, _ map[string]workflowsqlite.ScheduleContinuationRecord) {
			delete(f.records, "result:"+f.plan.LaunchID)
		}, ErrTaskUnverified},
		{"pair terminal under single key", func(f *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			rows["result:single_first"] = f.records["result:"+f.plan.LaunchID]
		}, ErrStateCorrupt},
		{"single terminal under pair key", func(f *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			f.records["result:"+f.plan.LaunchID] = rows["result:single_first"]
		}, ErrStateCorrupt},
		{"malformed explicit mode", func(_ *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			row := rows["start:single_first"]
			row.Body = []byte(`{"mode":"unsupported"}`)
			rows["start:single_first"] = row
		}, ErrStateCorrupt},
		{"revoked historical single", func(_ *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			row := rows["result:single_first"]
			at := row.ConfirmedAt.Add(time.Second)
			row.RevokedAt = &at
			rows["result:single_first"] = row
		}, ErrStateCorrupt},
		{"missing selected original artifacts", func(_ *pairReviewTestFixture, reader pairReviewTestReader, _ map[string]workflowsqlite.ScheduleContinuationRecord) {
			for k := range reader {
				delete(reader, k)
			}
		}, ErrStateCorrupt},
		{"foreign row key", func(_ *pairReviewTestFixture, _ pairReviewTestReader, rows map[string]workflowsqlite.ScheduleContinuationRecord) {
			rows["start:alien"] = rows["start:single_first"]
			rows["result:alien"] = rows["result:single_first"]
			delete(rows, "start:single_first")
			delete(rows, "result:single_first")
		}, ErrStateCorrupt},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newPairReviewTestFixture(t)
			r, rows, slot := singleReservationFixtureV1(t, "single_first", "one", "first", strings.Repeat("a", 64))
			if tc.change != nil {
				tc.change(&f, r, rows)
			}
			mergeSingleReservationFixtureV1(t, f.reader, f.records, r, rows)
			pairErr := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "launch_new", f.records)
			singleErr := validateProjectVerificationReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "launch_new", pairReviewTestPin("9"), f.records)
			if !errors.Is(pairErr, tc.want) || !errors.Is(singleErr, tc.want) {
				t.Fatalf("mixed mode gate pair=%v single=%v want=%v", pairErr, singleErr, tc.want)
			}
			if tc.want == nil {
				// Legacy pair decoder alone rejected the new valid record; the shared dispatch must retain both histories.
				if _, err := decodeProjectVerificationPairReviewRecord[ProjectVerificationPairClaim](rows["start:single_first"], projectVerificationPairReviewClaimDomain); !errors.Is(err, ErrStateCorrupt) {
					t.Fatal("legacy codec unexpectedly interprets explicit single claim as pair")
				}
				if err := validateProjectVerificationReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "fresh_different_launch", slot, f.records); !errors.Is(err, ErrTaskConflict) {
					t.Fatalf("same original single slot reused under new launch: %v", err)
				}
				if err := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "single_first", f.records); !errors.Is(err, ErrTaskConflict) {
					t.Fatalf("single historical launch reused by pair: %v", err)
				}
			}
		})
	}
	t.Run("foreign scope", func(t *testing.T) {
		r, rows, _ := singleReservationFixtureV1(t, "single_first", "one", "first", strings.Repeat("a", 64))
		if err := validateProjectVerificationPairReservationSnapshotV1(ctx, r, pairReviewTestPin("a"), pairReviewTestPin("9"), "launch_new", rows); !errors.Is(err, ErrStateCorrupt) {
			t.Fatalf("foreign state accepted: %v", err)
		}
	})
	t.Run("duplicate container across modes", func(t *testing.T) {
		f := newPairReviewTestFixture(t)
		r, rows, _ := singleReservationFixtureV1(t, "single_first", "one", "first", f.results[0].Receipt.ContainerID)
		mergeSingleReservationFixtureV1(t, f.reader, f.records, r, rows)
		if err := validateProjectVerificationPairReservationSnapshotV1(ctx, f.reader, f.plan.WorkspaceHash, f.plan.StateScopeHash, "launch_new", f.records); !errors.Is(err, ErrStateCorrupt) {
			t.Fatalf("cross-mode container reuse accepted: %v", err)
		}
	})
	for _, sameContainer := range []bool{false, true} {
		name := "distinct original slots"
		if sameContainer {
			name = "single container reused for another slot"
		}
		t.Run(name, func(t *testing.T) {
			r, rows, firstSlot := singleReservationFixtureV1(t, "single_first", "one", "first", strings.Repeat("a", 64))
			container := strings.Repeat("b", 64)
			if sameContainer {
				container = strings.Repeat("a", 64)
			}
			r2, rows2, nextSlot := singleReservationFixtureV1(t, "single_second", "other", "second", container)
			if firstSlot == nextSlot {
				t.Fatal("distinct original checks lost slot identity")
			}
			mergeSingleReservationFixtureV1(t, r, rows, r2, rows2)
			err := validateProjectVerificationPairReservationSnapshotV1(ctx, r, pairReviewTestPin("a"), pairReviewTestPin("b"), "launch_new", rows)
			if sameContainer {
				if !errors.Is(err, ErrStateCorrupt) {
					t.Fatalf("container reused for distinct slots: %v", err)
				}
			} else if err != nil {
				t.Fatalf("distinct settled slots unexpectedly denied: %v", err)
			}
		})
	}
	t.Run("duplicate original slot in history", func(t *testing.T) {
		r, rows, slot := singleReservationFixtureV1(t, "single_first", "one", "first", strings.Repeat("a", 64))
		r2, rows2, slot2 := singleReservationFixtureV1(t, "single_second", "one", "first", strings.Repeat("b", 64))
		if slot != slot2 {
			t.Fatal("slot identity changed across launch")
		}
		mergeSingleReservationFixtureV1(t, r, rows, r2, rows2)
		if err := validateProjectVerificationPairReservationSnapshotV1(ctx, r, pairReviewTestPin("a"), pairReviewTestPin("b"), "launch_new", rows); !errors.Is(err, ErrStateCorrupt) {
			t.Fatalf("duplicate original slot disguised as settled history: %v", err)
		}
	})
}

func TestProjectVerificationSingleReservationSharedStoreV1(t *testing.T) {
	ctx := context.Background()
	reader, records, slot := singleReservationFixtureV1(t, "single_first", "one", "first", strings.Repeat("a", 64))
	hash, stateHash := pairReviewTestPin("a"), pairReviewTestPin("b")
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	scope := TaskScope{StateDir: state}
	dir := filepath.Dir(scope.databasePath(hash))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "project-verification-pair.db")
	if err := projectVerificationSingleCheckNewLaunch(ctx, scope, hash, stateHash, "launch_new", slot); err != nil {
		t.Fatalf("explicit absent cold store: %v", err)
	}
	if _, err := os.Lstat(db); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cold check created index")
	}
	if err := projectVerificationSingleCheckNewLaunch(ctx, scope, hash, stateHash, "launch_new", ""); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("missing single identity accepted: %v", err)
	}
	store, err := openProjectVerificationPairStore(ctx, scope, hash, false)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if store != nil {
			_ = store.Close()
		}
	}()
	for digest, raw := range reader {
		media := "application/octet-stream"
		if json.Valid(raw) {
			media = "application/json"
		}
		ref, err := putProjectVerificationPairArtifact(scope, hash, raw, media)
		if err != nil || ref.SHA256 != digest {
			t.Fatalf("synthetic private artifact: %v", err)
		}
	}
	if err := projectVerificationSingleReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new", slot); !errors.Is(err, ErrStateCorrupt) {
		t.Fatalf("retained artifacts with empty index accepted: %v", err)
	}
	if err := store.InsertOnce(ctx, "start:single_first", records["start:single_first"]); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); !errors.Is(err, ErrTaskUnverified) {
		t.Fatalf("pair ignored unresolved single: %v", err)
	}
	if err := projectVerificationSingleReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new", pairReviewTestPin("9")); !errors.Is(err, ErrTaskUnverified) {
		t.Fatalf("single ignored unresolved original: %v", err)
	}
	if err := store.InsertOnce(ctx, "result:single_first", records["result:single_first"]); err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationPairReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new"); err != nil {
		t.Fatalf("resolved single blocked unrelated pair: %v", err)
	}
	if err := projectVerificationSingleReservationsAvailable(ctx, store, scope, hash, stateHash, "launch_new", slot); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("resolved slot reopened via new launch: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	store = nil
	before, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if err := projectVerificationSingleCheckNewLaunch(ctx, scope, hash, stateHash, "launch_new", slot); !errors.Is(err, ErrTaskConflict) {
		t.Fatalf("cold original slot replay accepted: %v", err)
	}
	if err := projectVerificationSingleCheckNewLaunch(ctx, scope, hash, stateHash, "unrelated_launch", pairReviewTestPin("9")); err != nil {
		t.Fatalf("distinct slot blocked by valid settled history: %v", err)
	}
	after, err := os.Stat(db)
	if err != nil {
		t.Fatal(err)
	}
	afterRaw, err := os.ReadFile(db)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) || before.Mode() != after.Mode() || !bytes.Equal(raw, afterRaw) {
		t.Fatal("cold reservation gate changed durable index")
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(db + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("cold reservation gate created SQLite sidecar")
		}
	}
}
