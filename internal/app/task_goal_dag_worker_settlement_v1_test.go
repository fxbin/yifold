//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGWorkerSettlementV1(t *testing.T) {
	for _, kind := range []string{"actual_success", "successor_optin", "failed_transport", "pending_ask", "legacy_observe", "journal_replaced", "copied_witness", "artifact_missing"} {
		t.Run(kind, func(t *testing.T) {
			x := newDAGWorkerFixtureV1(t)
			svc := x.f.svc
			var sends atomic.Int32
			svc.NewProvider = func(config.Config) (ports.Provider, error) {
				if kind == "pending_ask" {
					return syntheticTeamAcceptanceProvider(func(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
						sends.Add(1)
						if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "b152-patch", Name: "apply_patch", Arguments: json.RawMessage(`{"path":"created.txt","mode":"create","content":"synthetic"}`)}}); e != nil {
							return e
						}
						return emitTestCompletion(emit)
					}), nil
				}
				return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error {
					sends.Add(1)
					if kind == "failed_transport" {
						return errors.New("synthetic failure")
					}
					return nil
				}}, nil
			}
			child := x.token.witness.child
			if kind == "actual_success" || kind == "successor_optin" || kind == "failed_transport" || kind == "pending_ask" {
				var o goalDAGWorkerSettlementOutcomeV1
				var e error
				if kind == "successor_optin" {
					o, e = svc.dispatchAndSettleGoalDAGWorkerForProgramV1(t.Context(), x.plan, x.item, x.token, nil)
				} else {
					o, e = svc.dispatchAndSettleGoalDAGWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
				}
				if kind == "actual_success" || kind == "successor_optin" {
					if e != nil || !o.Settled || o.Finished.Seq != 3 || o.Finished.Type != workflow.EventStepFinished || sends.Load() != 1 || o.Worker.completion != nil {
						t.Fatalf("expected actual success %+v err=%v", o, e)
					}
					if kind == "successor_optin" {
						if o.settled == nil || o.settled.self != o.settled || o.settled.completion.permit.token != x.token || o.settled.finished.EventHash != o.Finished.EventHash || x.token.witness.phase.Load() != goalDAGLiveWorkerSettledV1 {
							t.Fatal("missing exact successor")
						}
					} else if o.settled != nil || x.token.witness.phase.Load() != goalDAGLiveSettlementConsumedV1 {
						t.Fatal("standard settlement exposed successor")
					}
				} else if e == nil || o.Settled || o.Finished.Seq != 0 {
					t.Fatalf("not successful %+v err=%v", o, e)
				}
				if kind == "pending_ask" {
					var waiting *ports.WaitingApprovalError
					if !errors.As(e, &waiting) || o.Worker.RunPhase != "waiting_approval" || sends.Load() != 1 {
						t.Fatal("original ask not retained", e)
					}
					if _, e := os.Lstat(filepath.Join(child.scope.Workspace, "created.txt")); !os.IsNotExist(e) {
						t.Fatal("unapproved file created", e)
					}
				}
			} else if kind == "legacy_observe" {
				o, e := svc.dispatchGoalDAGFirstWorkerV1(t.Context(), x.plan, x.item, x.token, nil)
				if e != nil || !o.RunObserved || o.RunPhase != "completed" || o.completion != nil || sends.Load() != 1 {
					t.Fatal("legacy dispatch exposed new witness", e)
				}
			} else {
				o, e := svc.dispatchGoalDAGFirstWorkerWithCompletionV1(t.Context(), x.plan, x.item, x.token, nil, true)
				if e != nil || o.completion == nil || sends.Load() != 1 {
					for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
						i, se := os.Lstat(goalDAGWorkerJournalPathV1(child) + suffix)
						if se == nil {
							t.Logf("journal %q mode=%v size=%d", suffix, i.Mode(), i.Size())
						} else {
							t.Logf("journal %q missing=%v", suffix, os.IsNotExist(se))
						}
					}
					t.Fatalf("missing original completion witness phase=%s err=%v", o.RunPhase, e)
				}
				c := o.completion
				switch kind {
				case "journal_replaced":
					path := goalDAGWorkerJournalPathV1(child)
					raw, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, path+".original"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, raw, 0600); e != nil {
						t.Fatal(e)
					}
				case "copied_witness":
					copy := *c
					c = &copy
				case "artifact_missing":
					path := filepath.Join(manifestArtifactRoot(child.scope.StateDir, child.hash), "sha256")
					if e = os.Rename(path, path+".original"); e != nil {
						t.Fatal(e)
					}
				}
				if done, e := svc.settleGoalDAGWorkerCompletionV1(t.Context(), c); e == nil || done.Seq != 0 {
					t.Fatal("invalid witness settled", e)
				}
			}
			path := workflowDBPath(child.scope.StateDir, child.hash)
			info, e := os.Lstat(path)
			if e != nil {
				t.Fatal(e)
			}
			chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, child.hash, x.attached.Created.WorkflowID, nil)
			if e != nil {
				t.Fatal(e)
			}
			if kind == "actual_success" || kind == "successor_optin" {
				if len(chain.Events) != 3 || chain.Snapshot.Finished {
					t.Fatal("wrong actual seq3")
				}
			} else if len(chain.Events) != 2 {
				t.Fatalf("negative unexpectedly advanced %d", len(chain.Events))
			}
			current, assigned, e := tasksqlite.ReadColdTask(t.Context(), child.scope.databasePath(child.hash), x.item.TaskID)
			if e != nil || len(assigned) != 0 || !reflect.DeepEqual(current, x.attached.Task) {
				t.Fatal("Task mutated", e)
			}
			if _, e := svc.dispatchAndSettleGoalDAGWorkerV1(t.Context(), x.plan, x.item, x.token, nil); e == nil {
				t.Fatal("consumed token replay")
			}
		})
	}
}
