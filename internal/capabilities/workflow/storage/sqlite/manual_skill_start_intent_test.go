package sqlite

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func manualSkillStorageDraft(t *testing.T, workspace string) (workflow.EventDraft, *workflow.ManualSkillStartIntentV1) {
	t.Helper()
	d, _ := markedMemoryFixtureDraft(workspace)
	var p workflow.RunCreatedPayload
	if err := json.Unmarshal(d.Payload, &p); err != nil {
		t.Fatal(err)
	}
	digest := func(value string) string { return "sha256:" + strings.Repeat(value, 64) }
	p.GoalWorkerMemoryIntent = nil
	p.ManualSkillStartIntent = &workflow.ManualSkillStartIntentV1{
		PreparedRevision: 2, ReviewDigest: digest("a"), Name: "fixture-verified-skill",
		PackageDigest: digest("b"), SkillSHA256: digest("c"), ContentDigest: digest("d"), SourceDigest: digest("e"),
	}
	d.WorkflowID = workflow.ID(fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(domain.NewID("wf")))))
	d.Payload = contract.MustEncodeRedactedJSON(p)
	return d, p.ManualSkillStartIntent
}

func TestManualSkillStartIntentSQLiteColdAndReservedIsolation(t *testing.T) {
	ctx := t.Context()
	f := makeDecisionDeliverySQLiteFixtureV1(t)
	_, store := decisionDeliverySQLiteOpenV1(t, f)
	workspace := f.events[0].WorkspaceHash
	draft, marker := manualSkillStorageDraft(t, workspace)
	first, err := store.Append(ctx, 0, draft)
	if err != nil || first.SchemaVersion != workflow.ManualSkillStartIntentEventSchemaV1 {
		t.Fatal("真实新schema9未写入", err)
	}
	run := domain.NewRunID()
	step := workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: workspace, Type: workflow.EventStepStarted,
		Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: string(run), CreationEventID: domain.NewID("evt"), ConfigFingerprint: "sha256:" + strings.Repeat("a", 64)})}
	second, err := store.Append(ctx, 1, step)
	if err != nil || second.SchemaVersion != workflow.SchemaVersion {
		t.Fatal("原schema9后续必须为普通schema1", err)
	}
	oldGoal, goalMarker := markedMemoryFixtureDraft(workspace)
	if e, err := store.Append(ctx, 0, oldGoal); err != nil || e.SchemaVersion != 8 {
		t.Fatal("原schema8同根行为变化", err)
	}
	goalEvents, err := store.Load(ctx, oldGoal.WorkflowID)
	goalView, projectErr := workflow.Project(goalEvents)
	if err != nil || projectErr != nil || goalView.ManualSkillStartIntent != nil || !reflect.DeepEqual(goalView.GoalWorkerMemoryIntent, goalMarker) {
		t.Fatal("原schema8冷读污染", err, projectErr)
	}
	loaded, err := store.Load(ctx, draft.WorkflowID)
	view, projectErr := workflow.Project(loaded)
	if err != nil || projectErr != nil || view.GoalWorkerMemoryIntent != nil || !reflect.DeepEqual(view.ManualSkillStartIntent, marker) ||
		view.StepRuns["worker"] != string(run) || len(loaded) != 2 || !reflect.DeepEqual(loaded, []workflow.Event{first, second}) {
		t.Fatal("原schema9冷读事件/投影不同", err, projectErr)
	}
	ids, err := store.ListInstances(ctx, workspace)
	if err != nil || len(ids) != 2 {
		t.Fatal("普通两个创建标记应在原列表", ids, err)
	}
	found := map[workflow.ID]bool{}
	for _, id := range ids {
		found[id] = true
	}
	if !found[draft.WorkflowID] || !found[oldGoal.WorkflowID] {
		t.Fatal("普通列表丢失原标记", ids)
	}
	if err := store.Check(ctx); err != nil {
		t.Fatal("剔除专属保留外的两个普通标记链核对失败", err)
	}
	// 真schema5 reservation仍属于独立保留；普通新marker不被误归类。
	decisionDeliverySQLiteAppendV1(t, store, f, 0, 2)
	if got, err := store.HasTaskParallelRunReservationV2(ctx, workspace, "run_fixture_a"); err != nil || !got {
		t.Fatal("真实原专属保留丢失", got, err)
	}
	if got, err := store.HasTaskParallelRunReservationV2(ctx, workspace, run); err != nil || got {
		t.Fatal("普通schema9原attempt误为专属保留", got, err)
	}
	after, err := store.Load(ctx, draft.WorkflowID)
	if err != nil || !reflect.DeepEqual(after, loaded) {
		t.Fatal("专属保留扫描改写普通新链", err)
	}
	other, _ := manualSkillStorageDraft(t, workspace)
	if _, err := store.Append(ctx, 0, other); err != nil {
		t.Fatal(err)
	}
	step.WorkflowID = other.WorkflowID
	step.Payload = mustPayload(t, workflow.StepStartedPayload{StepID: "worker", Attempt: 1, RunID: "run_fixture_a", CreationEventID: domain.NewID("evt"), ConfigFingerprint: "sha256:" + strings.Repeat("a", 64)})
	if _, err := store.Append(ctx, 1, step); !errors.Is(err, workflow.ErrConflict) {
		t.Fatal("新普通标记绕过原专属Run保留", err)
	}
}

func TestManualSkillStartIntentSQLiteRejectsDamagedRoot(t *testing.T) {
	for _, kind := range []string{"schema1", "schema8", "timestamp", "text", "oversize", "duplicate", "null-marker", "both-markers"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "workflow.db")
			store, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer store.Close()
			draft, _ := manualSkillStorageDraft(t, "sha256:"+strings.Repeat("a", 64))
			first, err := store.Append(ctx, 0, draft)
			if err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			switch kind {
			case "schema1", "schema8":
				first.SchemaVersion = 1
				if kind == "schema8" {
					first.SchemaVersion = 8
				}
				first.EventHash, err = workflow.ComputeEventHash(first)
				if err == nil {
					_, err = db.Exec("UPDATE workflow_events SET schema_version=?,event_hash=? WHERE workflow_id=? AND seq=1", first.SchemaVersion, first.EventHash, draft.WorkflowID)
				}
			case "timestamp":
				// 同一时刻但不是规范UTC字面量，排除仅因哈希不同失败。
				_, err = db.Exec("UPDATE workflow_events SET occurred_at=? WHERE workflow_id=? AND seq=1", strings.TrimSuffix(first.OccurredAt.UTC().Format(time.RFC3339Nano), "Z")+"+00:00", draft.WorkflowID)
			case "text":
				_, err = db.Exec("UPDATE workflow_events SET payload_json=CAST(payload_json AS TEXT) WHERE workflow_id=? AND seq=1", draft.WorkflowID)
			case "oversize":
				_, err = db.Exec("UPDATE workflow_events SET payload_json=? WHERE workflow_id=? AND seq=1", []byte(strings.Repeat("a", workflow.MaxManualSkillStartIntentPayloadBytes+1)), draft.WorkflowID)
			default:
				raw := string(first.Payload)
				tail := `,"manual_skill_start_intent_v1":null}`
				if kind == "null-marker" {
					var fields map[string]json.RawMessage
					if err := json.Unmarshal(first.Payload, &fields); err != nil {
						t.Fatal(err)
					}
					fields["manual_skill_start_intent_v1"] = json.RawMessage("null")
					first.Payload = contract.MustEncodeRedactedJSON(fields)
				} else {
					if kind == "both-markers" {
						tail = `,"goal_worker_memory_intent_v1":null}`
					}
					first.Payload = []byte(strings.TrimSuffix(raw, "}") + tail)
				}
				first.EventHash, err = workflow.ComputeEventHash(first)
				if err == nil {
					_, err = db.Exec("UPDATE workflow_events SET payload_json=?,event_hash=? WHERE workflow_id=? AND seq=1", []byte(first.Payload), first.EventHash, draft.WorkflowID)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := store.Load(ctx, draft.WorkflowID); !errors.Is(err, ErrPersistedContent) {
				t.Fatal("损坏marker依然冷读成功", err)
			}
			if err := store.Check(ctx); err == nil {
				t.Fatal("损坏marker通过完整检查")
			}
			pause := workflow.EventDraft{WorkflowID: draft.WorkflowID, WorkspaceHash: draft.WorkspaceHash, Type: workflow.EventWorkflowPaused,
				Payload: mustPayload(t, workflow.ControlPayload{Reason: "isolated corruption fixture"})}
			if _, err := store.Append(ctx, 1, pause); !errors.Is(err, ErrPersistedContent) {
				t.Fatal("损坏marker继续追加成功", err)
			}
			var count int
			if err := db.QueryRow("SELECT count(*) FROM workflow_events WHERE workflow_id=?", draft.WorkflowID).Scan(&count); err != nil || count != 1 {
				t.Fatal("损坏marker拒绝后改变历史", count, err)
			}
		})
	}
}
