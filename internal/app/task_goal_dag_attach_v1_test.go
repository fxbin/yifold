//go:build darwin || linux

package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestGoalDAGRootAttachmentActualV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	parentBefore := goalDAGSnapshotV1(t, f.parent)
	for _, item := range f.items {
		got, e := f.svc.reservePrepareAndAttachGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
		if e != nil || !got.Prepared || !got.WorkflowCreated || !got.Attached {
			t.Fatal("original attach", e)
		}
		actual := dagPrepareColdTaskV1(t, item)
		if actual.ID != item.TaskID || actual.Revision != item.Plan.TaskRevision+2 || actual.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || actual.WorkflowBinding == nil || !actual.WorkflowBinding.Attached || actual.WorkflowBinding.GoalDAGClaim.Attachment == nil {
			t.Fatal("wrong original attached row")
		}
		a := actual.WorkflowBinding.GoalDAGClaim.Attachment
		if a.CreatedSequence != 1 || a.CreatedEventHash != got.Created.EventHash || a.CreatedEventID != got.Created.EventID || a.PreparedRevision+1 != actual.Revision {
			t.Fatal("attachment head mismatch")
		}
		scope, hash, e := item.Scope.resolve()
		if e != nil {
			t.Fatal(e)
		}
		path := workflowDBPath(scope.StateDir, hash)
		info, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, hash, workflow.ID(actual.WorkflowBinding.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: a.CreatedEventHash})
		if e != nil || len(chain.Events) != 1 || chain.Snapshot.TaskID != string(actual.ID) || chain.Snapshot.GoalDAGClaimIntent == nil || chain.Snapshot.GoalDAGClaimIntent.WorkerRunID != a.WorkerRunID || chain.Snapshot.GoalDAGClaimIntent.WorkerCreationEventID != a.WorkerCreationEventID {
			t.Fatal("wrong original workflow", e)
		}
		marker := chain.Snapshot.GoalDAGClaimIntent
		md, e := canonicaljson.Fingerprint("yifold.goal-dag.workflow-created-marker.v1", *marker)
		if e != nil || a.CreatedMarkerDigest != md || !a.CreatedAt.Equal(got.Created.OccurredAt) || a.PreparedTaskDigest != marker.PreparedTaskDigest || a.BindingDigest != marker.BindingDigest || a.WorkerConfigFingerprint != marker.WorkerConfigFingerprint || a.SessionID != chain.Snapshot.SessionID {
			t.Fatal("attached marker not exact", e)
		}
		runDB := filepath.Join(scope.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
		if _, e = os.Lstat(runDB); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("attachment created Run DB", e)
		}
		if _, e = f.svc.reservePrepareAndAttachGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
			t.Fatal("attachment repeated")
		}
		// Generic surface must remain fenced even with exact existing attached identity.
		if _, e = f.svc.ContinueTaskWorkflow(t.Context(), item.Scope, item.TaskID, nil); e == nil {
			t.Fatal("generic continue accepted attached DAG")
		}
		if _, e = f.svc.ResumeWorkflow(t.Context(), WorkflowControlOptions{Scope: WorkflowScope(item.Scope), WorkflowID: workflow.ID(actual.WorkflowBinding.WorkflowID), Sequence: 1, Reason: "synthetic blocked"}); e == nil {
			t.Fatal("generic resume accepted attached DAG")
		}
		now, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, hash, workflow.ID(actual.WorkflowBinding.WorkflowID), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: a.CreatedEventHash})
		if e != nil || len(now.Events) != 1 {
			t.Fatal("generic route appended", e)
		}
	}
	parent, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	if parentBefore[parent.databasePath(hash)] != goalDAGSnapshotV1(t, f.parent)[parent.databasePath(hash)] {
		t.Fatal("parent Task DB changed")
	}
}

func TestGoalDAGRootAttachmentConsumedTokenV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	claim, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	token, e := newGoalDAGAttachTokenV1(prepared.Task, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = newGoalDAGAttachTokenV1(prepared.Task, claim.Witness); e == nil {
		t.Fatal("second token minted")
	}
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, e := f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token)
			results <- e
		}()
	}
	wg.Wait()
	close(results)
	success := 0
	for e := range results {
		if e == nil {
			success++
		}
	}
	if success != 1 || claim.Witness.phase.Load() != goalDAGLiveAttachedV1 {
		t.Fatal("attachment token not exactly one-use", success)
	}
	current := dagPrepareColdTaskV1(t, item)
	if current.Revision != item.Plan.TaskRevision+2 || current.WorkflowBinding == nil || !current.WorkflowBinding.Attached {
		t.Fatal("winner did not attach original")
	}
	if _, e = f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token); e == nil {
		t.Fatal("token replay accepted")
	}
}

func dagAttachmentNoWorkflowV1(t *testing.T, item GoalDAGPreviewItemV1, wid string) {
	t.Helper()
	child, e := observeGoalDAGScopeV1(item.Scope)
	if e != nil {
		t.Fatal(e)
	}
	if e = child.pinDatabases(true); e != nil {
		t.Fatal(e)
	}
	if e = goalDAGPreparationNoWorkflowV1(t.Context(), child, wid); e != nil {
		t.Fatal("unexpected Workflow", e)
	}
}

func TestGoalDAGRootAttachmentCrashHoldsV1(t *testing.T) {
	for _, mode := range []string{"claim_only", "prepared_only", "created_only"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := dagPrepareFixtureV1(t)
			item := f.items[0]
			claim, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
			if e != nil {
				t.Fatal(e)
			}
			wid := task.GoalDAGClaimWorkflowIDV1(claim.Record.ClaimDigest)
			if mode == "claim_only" {
				if _, e = f.svc.reservePrepareAndAttachGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
					t.Fatal("historical claim redeemed")
				}
				if got := dagPrepareColdTaskV1(t, item); got.WorkflowBinding != nil {
					t.Fatal("claim-only crash mutated child")
				}
				dagAttachmentNoWorkflowV1(t, item, wid)
				return
			}
			prepared, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, claim.Witness)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "prepared_only" {
				if _, e = f.svc.reservePrepareAndAttachGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
					t.Fatal("historical prepared row redeemed")
				}
				if got := dagPrepareColdTaskV1(t, item); got.WorkflowBinding == nil || got.WorkflowBinding.Attached || got.Revision != prepared.Task.Revision {
					t.Fatal("prepared-only row changed")
				}
				dagAttachmentNoWorkflowV1(t, item, wid)
				return
			}
			token, e := newGoalDAGAttachTokenV1(prepared.Task, claim.Witness)
			if e != nil {
				t.Fatal(e)
			}
			child, e := observeGoalDAGScopeV1(item.Scope)
			if e != nil {
				t.Fatal(e)
			}
			if e = child.pinDatabases(true); e != nil {
				t.Fatal(e)
			}
			raw, e := goalDAGAttachmentDefinitionBytesV1(child, prepared.Task)
			if e != nil {
				t.Fatal(e)
			}
			payload, e := goalDAGPreparedWorkflowPayloadV1(prepared.Task, raw, child.scope.Config, claim.Witness, token.coords)
			if e != nil {
				t.Fatal(e)
			}
			body, e := canonicaljson.Marshal(payload)
			if e != nil {
				t.Fatal(e)
			}
			// Test-only crash fixture: actual dedicated Create, no Task attach, no Run.
			wfLock, e := lockWorkflowInstance(child.scope.StateDir, child.hash, workflow.ID(wid))
			if e != nil {
				t.Fatal(e)
			}
			childLock, e := acquireWorkspaceLock(child.scope.StateDir, child.hash)
			if e != nil {
				wfLock.Release()
				t.Fatal(e)
			}
			created, e := workflowsqlite.AppendGoalDAGClaimCreatedV1(t.Context(), workflowDBPath(child.scope.StateDir, child.hash), child.databaseFiles[1], workflow.EventDraft{WorkflowID: workflow.ID(wid), WorkspaceHash: child.hash, Type: workflow.EventRunCreated, Payload: body, OccurredAt: time.Now().UTC()}, raw)
			childLock.Release()
			wfLock.Release()
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token); e == nil {
				t.Fatal("existing Created redeemed for attachment")
			}
			if claim.Witness.phase.Load() != goalDAGLiveFailedV1 {
				t.Fatal("orphan attempt token not consumed")
			}
			got := dagPrepareColdTaskV1(t, item)
			if got.Revision != prepared.Task.Revision || got.WorkflowBinding.Attached {
				t.Fatal("orphan Created auto-attached")
			}
			info, e := os.Lstat(workflowDBPath(child.scope.StateDir, child.hash))
			if e != nil {
				t.Fatal(e)
			}
			chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), workflowDBPath(child.scope.StateDir, child.hash), info, child.hash, workflow.ID(wid), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash})
			if e != nil || len(chain.Events) != 1 || chain.Events[0].EventID != created.EventID {
				t.Fatal("orphan Created changed", e)
			}
			if _, e = newGoalDAGAttachTokenV1(prepared.Task, claim.Witness); e == nil {
				t.Fatal("new token after orphan failure")
			}
			if _, e = f.svc.ContinueTaskWorkflow(t.Context(), item.Scope, item.TaskID, nil); e == nil {
				t.Fatal("generic continue adopted orphan")
			}
			if _, e = f.svc.ResumeWorkflow(t.Context(), WorkflowControlOptions{Scope: WorkflowScope(item.Scope), WorkflowID: workflow.ID(wid), Sequence: 1, Reason: "synthetic orphan"}); e == nil {
				t.Fatal("generic resume adopted orphan")
			}
			chain, e = workflowsqlite.ReadColdWorkflowChainV1(t.Context(), workflowDBPath(child.scope.StateDir, child.hash), info, child.hash, workflow.ID(wid), &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: created.EventHash})
			if e != nil || len(chain.Events) != 1 {
				t.Fatal("orphan generic route changed chain", e)
			}
		})
	}
}

func TestGoalDAGRootAttachmentDriftV1(t *testing.T) {
	for _, mode := range []string{"parent_mode", "parent_task", "child_db", "journal", "coordinates", "wrong_child", "child_lock"} {
		t.Run(mode, func(t *testing.T) {
			f, p, g := dagPrepareFixtureV1(t)
			item := f.items[0]
			claim, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
			if e != nil {
				t.Fatal(e)
			}
			prepared, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, claim.Witness)
			if e != nil {
				t.Fatal(e)
			}
			token, e := newGoalDAGAttachTokenV1(prepared.Task, claim.Witness)
			if e != nil {
				t.Fatal(e)
			}
			originalCoords := token.coords
			switch mode {
			case "parent_mode":
				_, control, _, e := goalContinuationScopeV1(f.parent)
				if e != nil {
					t.Fatal(e)
				}
				base, e := control.OpenRuntimeHostControlBase(false)
				if e != nil {
					t.Fatal(e)
				}
				defer base.Close()
				if e = writeResidentReceipt(base, goalLegacyModeNameV1(f.goal.ID, f.goal.Revision), []byte("unknown legacy mode")); e != nil {
					t.Fatal(e)
				}
			case "parent_task":
				if _, e = f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision); e != nil {
					t.Fatal(e)
				}
			case "child_db":
				sc, hash, e := item.Scope.resolve()
				if e != nil {
					t.Fatal(e)
				}
				path := workflowDBPath(sc.StateDir, hash)
				backup := path + ".synthetic-original"
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				info, e := os.Lstat(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, backup); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, info.Mode().Perm()); e != nil {
					t.Fatal(e)
				}
				defer func() { _ = os.Remove(path); _ = os.Rename(backup, path) }()
			case "journal":
				sc, hash, e := item.Scope.resolve()
				if e != nil {
					t.Fatal(e)
				}
				path := filepath.Join(sc.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
				if e = os.WriteFile(path, []byte("existing synthetic journal"), 0600); e != nil {
					t.Fatal(e)
				}
				defer func() {
					raw, e := os.ReadFile(path)
					if e != nil || !bytes.Equal(raw, []byte("existing synthetic journal")) {
						t.Error("existing Journal changed", e)
					}
				}()
			case "coordinates":
				token.coords.RunID = domain.NewRunID()
			case "wrong_child":
				item = f.items[1]
			case "child_lock":
				sc, hash, e := item.Scope.resolve()
				if e != nil {
					t.Fatal(e)
				}
				lock, e := acquireWorkspaceLock(sc.StateDir, hash)
				if e != nil {
					t.Fatal(e)
				}
				defer lock.Release()
			}
			if _, e = f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token); e == nil {
				t.Fatal("drift/foreign scope attached")
			}
			token.coords = originalCoords
			if _, e = f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, f.items[0], token); e == nil {
				t.Fatal("consumed token retried")
			}
			if claim.Witness.phase.Load() != goalDAGLiveFailedV1 {
				t.Fatal("failure did not consume live phase")
			}
			got := dagPrepareColdTaskV1(t, f.items[0])
			if got.Revision != prepared.Task.Revision || got.WorkflowBinding == nil || got.WorkflowBinding.Attached {
				t.Fatal("drift changed child preparation")
			}
			// Replaced Workflow file is a byte-identical independent inode; its events
			// must remain absent too, even though the original live token is dead.
			dagAttachmentNoWorkflowV1(t, f.items[0], prepared.Task.WorkflowBinding.WorkflowID)
		})
	}
}

// P0 original child workspace must be fresh of Workflow events. A saved
// definition alone is valid; unrelated prior execution/orphan is not.
func TestGoalDAGRootAttachmentChildHistoryV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	attempt, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	prepared, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness)
	if e != nil {
		t.Fatal(e)
	}
	token, e := newGoalDAGAttachTokenV1(prepared.Task, attempt.Witness)
	if e != nil {
		t.Fatal(e)
	}
	scope, hash, e := item.Scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	path := workflowDBPath(scope.StateDir, hash)
	store, e := workflowsqlite.Open(path)
	if e != nil {
		t.Fatal(e)
	}
	// An unrelated historical Workflow marker, no Worker/Run.
	legacy, e := store.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "fixture", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: hash, ConfigFingerprint: hash, AuthorizationSource: "synthetic history"})})
	if e != nil {
		_ = store.Close()
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	child, e := observeGoalDAGScopeV1(item.Scope)
	if e != nil {
		t.Fatal(e)
	}
	if e = child.pinDatabases(true); e != nil {
		t.Fatal(e)
	}
	if e = goalDAGAttachmentChildHistoryClearV1(t.Context(), child); e == nil {
		t.Fatal("App cold precheck independently accepted child history")
	}
	if _, e = f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, p.Plan, item, token); e == nil {
		t.Fatal("fresh child accepted prior unrelated Workflow event")
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected child history changed Workflow DB", e)
	}
	got := dagPrepareColdTaskV1(t, item)
	if got.Revision != prepared.Task.Revision || got.WorkflowBinding == nil || got.WorkflowBinding.Attached {
		t.Fatal("history rejection changed prepared Task")
	}
	if attempt.Witness.phase.Load() != goalDAGLiveFailedV1 {
		t.Fatal("history failure did not consume witness")
	}
	info, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, info, hash, legacy.WorkflowID, &workflowsqlite.ColdWorkflowHeadV1{Sequence: 1, EventHash: legacy.EventHash})
	if e != nil || len(chain.Events) != 1 {
		t.Fatal("prior Workflow chain changed", e)
	}
	dagAttachmentNoWorkflowV1(t, item, prepared.Task.WorkflowBinding.WorkflowID)
}
