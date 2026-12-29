//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGRootWorkerControllerV1(t *testing.T) {
	for _, mode := range []string{"completed", "preflight", "factory_hold"} {
		t.Run(mode, func(t *testing.T) {
			f := goalDAGWorkerPreviewFixtureV1(t, 2)
			p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
			if e != nil {
				t.Fatal(e)
			}
			at := time.Now().UTC()
			g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
			if e != nil {
				t.Fatal(e)
			}
			item := f.items[0]
			var factories, sends atomic.Int32
			f.svc.NewProvider = func(c config.Config) (ports.Provider, error) {
				factories.Add(1)
				if mode == "factory_hold" {
					return nil, errors.New("synthetic factory failure")
				}
				return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return nil }}, nil
			}
			before := goalDAGSnapshotV1(t, f.parent, item.Scope)
			if mode == "preflight" {
				wrong := item
				wrong.GoalCriterionID = "not-original"
				o, e := f.svc.runGoalDAGRootFirstWorkerV1(t.Context(), f.parent, p.Plan, g.GrantDigest, wrong, nil)
				if e == nil || o.Phase != "preflight_hold" || o.ClaimRecorded || o.Worker.RunObserved || factories.Load() != 0 || sends.Load() != 0 || !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
					t.Fatalf("unexpected preflight observation %+v err=%v", o, e)
				}
				return
			}
			o, e := f.svc.runGoalDAGRootFirstWorkerV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item, nil)
			if !o.ClaimRecorded || !o.Preparation.Prepared || !o.Attachment.Attached || o.ClaimDigest != o.Attachment.ClaimDigest || o.Attachment.Task.ID != item.TaskID || factories.Load() != 1 {
				t.Fatalf("missing original evidence %+v err=%v", o, e)
			}
			child, ce := observeGoalDAGScopeV1(item.Scope)
			if ce != nil {
				t.Fatal(ce)
			}
			current, assigned, ce := tasksqlite.ReadColdTask(t.Context(), child.scope.databasePath(child.hash), item.TaskID)
			if ce != nil || len(assigned) != 0 || !reflect.DeepEqual(current, o.Attachment.Task) {
				t.Fatal("original Task drift", ce)
			}
			path := workflowDBPath(child.scope.StateDir, child.hash)
			info, ce := os.Lstat(path)
			if ce != nil {
				t.Fatal(ce)
			}
			chain, ce := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, child.hash, o.Attachment.Created.WorkflowID, nil)
			if ce != nil || chain.Snapshot.Finished || chain.Events[0].EventHash != o.Attachment.Created.EventHash {
				t.Fatal("unexpected workflow settlement", ce)
			}
			if mode == "completed" {
				if e != nil || o.Phase != "worker_observed" || !o.Worker.AttemptRecorded || !o.Worker.RunObserved || o.Worker.RunPhase != "completed" || sends.Load() != 1 || len(chain.Events) != 2 || chain.Events[1].Type != workflow.EventStepStarted || string(o.Worker.RunID) != current.WorkflowBinding.GoalDAGClaim.Attachment.WorkerRunID {
					t.Fatalf("worker not observed %+v err=%v", o, e)
				}
			} else {
				if e == nil || o.Phase != "worker_hold" || o.Worker.RunObserved || o.Worker.AttemptRecorded || sends.Load() != 0 || len(chain.Events) != 1 {
					t.Fatalf("factory should HOLD %+v err=%v", o, e)
				}
			}
			after := goalDAGSnapshotV1(t, f.parent, item.Scope)
			if again, ae := f.svc.runGoalDAGRootFirstWorkerV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item, nil); ae == nil || again.Phase != "claim_hold" || again.ClaimRecorded || factories.Load() != 1 || !reflect.DeepEqual(after, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
				t.Fatalf("historical claim replay %+v err=%v", again, ae)
			}
		})
	}
}
