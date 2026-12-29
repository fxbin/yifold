package sqlite

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func reservationSelectionFixtureV1() []domain.RunID {
	return []domain.RunID{domain.NewRunID(), domain.NewRunID(), domain.NewRunID()}
}

func TestColdReservationExclusionV1OrdinaryScope(t *testing.T) {
	f := newColdWorkflowFixtureV1(t)
	ids := reservationSelectionFixtureV1()
	// 外工作区的损坏专属正文不需要读取；本工作区只观察保留族标记。
	foreign := "sha256:" + strings.Repeat("b", 64)
	coldWorkflowEditV1(t, f, `UPDATE workflow_events SET workspace_hash=?,schema_version=?,event_type=?,payload_json=? WHERE workflow_id=?`, foreign, workflow.TaskParallelDecisionDeliveryEventSchemaV3, workflow.TaskParallelDecisionDeliveryWaveClaimedV3, []byte(`{`), f.unrelated)
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	pin := coldWorkflowInfoV1(t, f.path)
	if err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), f.path, pin, coldWorkflowWorkspaceV1, ids); err != nil {
		t.Fatal("ordinary marker-free scope unavailable", err)
	}
	if err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), f.path, pin, foreign, ids); !errors.Is(err, ErrColdReservationProofUnavailableV1) {
		t.Fatal("foreign reserved scope was accepted", err)
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("immutable reservation proof mutated state")
	}
}

func TestColdReservationExclusionV1RejectsAnyFamilyMarker(t *testing.T) {
	for _, v := range []struct {
		name, sql string
		args      func(coldWorkflowFixtureV1) []any
	}{
		{"v1 schema malformed missing run", `UPDATE workflow_events SET schema_version=?,payload_json=? WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any {
			return []any{workflow.TaskParallelDecisionDeliveryEventSchemaV1, []byte(`{`), f.unrelated}
		}},
		{"v2 event malformed missing run", `UPDATE workflow_events SET event_type=?,payload_json=? WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any {
			return []any{workflow.TaskParallelDecisionDeliveryWaveClaimedV2, []byte(`{`), f.unrelated}
		}},
		{"v3 event unrelated run", `UPDATE workflow_events SET event_type=?,payload_json=? WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any {
			return []any{workflow.TaskParallelDecisionDeliveryWaveClaimedV3, []byte(`{"claims":[{"run_id":"run_unrelated"}]}`), f.unrelated}
		}},
		{"reserved prefix damaged schema and type", `UPDATE workflow_events SET workflow_id=? WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any {
			return []any{workflow.TaskParallelWorkflowIDPrefixV2 + "damaged", f.unrelated}
		}},
		{"builder specialized marker", `UPDATE workflow_events SET event_type=? WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any {
			return []any{workflow.BuilderAgentParallelRootsClaimedV1, f.unrelated}
		}},
		{"unknown event type", `UPDATE workflow_events SET event_type='unknown_future_event' WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any { return []any{f.unrelated} }},
		{"unknown schema", `UPDATE workflow_events SET schema_version=99 WHERE workflow_id=?`, func(f coldWorkflowFixtureV1) []any { return []any{f.unrelated} }},
		{"invalid store migration", `UPDATE schema_migrations SET sha256='wrong' WHERE version=1`, func(f coldWorkflowFixtureV1) []any { return nil }},
	} {
		t.Run(v.name, func(t *testing.T) {
			f := newColdWorkflowFixtureV1(t)
			coldWorkflowEditV1(t, f, v.sql, v.args(f)...)
			before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
			err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, reservationSelectionFixtureV1())
			if !errors.Is(err, ErrColdReservationProofUnavailableV1) {
				t.Fatal("mixed/unknown reservation scope accepted", err)
			}
			if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
				t.Fatal("unavailable proof changed DB")
			}
		})
	}
}

func TestColdReservationExclusionV1RejectsWrongIdentityAndSidecars(t *testing.T) {
	f := newColdWorkflowFixtureV1(t)
	pin := coldWorkflowInfoV1(t, f.path)
	ids := reservationSelectionFixtureV1()
	before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
	for _, v := range []struct {
		name, path, scope string
		expected          os.FileInfo
		ids               []domain.RunID
	}{
		{"missing workspace", f.path, "sha256:" + strings.Repeat("d", 64), pin, ids},
		{"missing file", filepath.Join(filepath.Dir(f.path), "absent.db"), coldWorkflowWorkspaceV1, pin, ids},
		{"missing physical pin", f.path, coldWorkflowWorkspaceV1, nil, ids},
		{"empty Run selection", f.path, coldWorkflowWorkspaceV1, pin, nil},
		{"duplicate Run selection", f.path, coldWorkflowWorkspaceV1, pin, []domain.RunID{ids[0], ids[0]}},
		{"invalid Run token", f.path, coldWorkflowWorkspaceV1, pin, []domain.RunID{"../bad"}},
	} {
		t.Run(v.name, func(t *testing.T) {
			if err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), v.path, v.expected, v.scope, v.ids); !errors.Is(err, ErrColdReservationProofUnavailableV1) {
				t.Fatal("wrong identity accepted", err)
			}
		})
	}
	if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
		t.Fatal("wrong input changed filesystem")
	}
	t.Run("empty WAL still rejected", func(t *testing.T) {
		f := newColdWorkflowFixtureV1(t)
		if err := os.WriteFile(f.path+"-wal", nil, 0600); err != nil {
			t.Fatal(err)
		}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		if err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, ids); !errors.Is(err, ErrColdReservationProofUnavailableV1) {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("empty WAL changed")
		}
	})
	t.Run("real SQLite hot WAL", func(t *testing.T) {
		f := newColdWorkflowFixtureV1(t)
		store, err := Open(f.path)
		if err != nil {
			t.Fatal(err)
		}
		defer store.Close()
		appendCreated(t, store, workflow.NewID(), coldWorkflowWorkspaceV1)
		if coldWorkflowInfoV1(t, f.path+"-wal").Size() == 0 {
			t.Fatal("fixture WAL not hot")
		}
		before := coldWorkflowSnapshotV1(t, filepath.Dir(f.path))
		if err := RequireColdNoTaskParallelDecisionReservationsV1(t.Context(), f.path, coldWorkflowInfoV1(t, f.path), coldWorkflowWorkspaceV1, ids); !errors.Is(err, ErrColdReservationProofUnavailableV1) {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(before, coldWorkflowSnapshotV1(t, filepath.Dir(f.path))) {
			t.Fatal("hot state modified")
		}
	})
}
