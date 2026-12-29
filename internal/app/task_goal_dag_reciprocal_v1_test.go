//go:build darwin || linux

package app

import (
	"bytes"
	"database/sql"
	"errors"
	"os"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

func dagReciprocalPreviewV1(t *testing.T, f goalDAGPreviewFixtureV1) (GoalDAGPreviewV1, goalDAGGrantDecisionV1) {
	t.Helper()
	p, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	return p, goalDAGGrantDecisionV1{GraphDigest: p.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)}
}
func TestGoalDAGReciprocalLegacyWinnerV1(t *testing.T) {
	f, _, raw, choice, _ := legacyFenceFixtureV1(t, false)
	p, d := dagReciprocalPreviewV1(t, f)
	before, e := f.svc.PrepareGoalNextTask(t.Context(), f.parent, raw, choice)
	if e != nil || before.WorkflowBinding == nil {
		t.Fatal("legacy prepare did not win", e)
	}
	if _, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d); e == nil {
		t.Fatal("DAG grant accepted after actual old-mode preparation")
	}
	_, control, _, e := goalContinuationScopeV1(f.parent)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	grant, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
	if _, e = base.Lstat(grant); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("DAG grant slot mutated", e)
	}
	after, e := f.svc.GetTask(t.Context(), f.parent, choice.TaskID)
	if e != nil || !reflect.DeepEqual(after, before) {
		t.Fatal("legacy prepared row changed", e)
	}
}

func TestGoalDAGReciprocalActualRaceV1(t *testing.T) {
	for i := 0; i < 3; i++ {
		f, _, raw, choice, _ := legacyFenceFixtureV1(t, false)
		p, d := dagReciprocalPreviewV1(t, f)
		var wg sync.WaitGroup
		start := make(chan struct{})
		oldResult := make(chan error, 1)
		dagResult := make(chan error, 1)
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, e := f.svc.PrepareGoalNextTask(t.Context(), f.parent, raw, choice)
			oldResult <- e
		}()
		go func() {
			defer wg.Done()
			<-start
			_, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d)
			dagResult <- e
		}()
		close(start)
		wg.Wait()
		oldErr, dagErr := <-oldResult, <-dagResult
		if (oldErr == nil) == (dagErr == nil) {
			t.Fatalf("expected exactly one real mode winner: old=%v DAG=%v", oldErr, dagErr)
		}
		_, control, _, e := goalContinuationScopeV1(f.parent)
		if e != nil {
			t.Fatal(e)
		}
		base, e := control.OpenRuntimeHostControlBase(false)
		if e != nil {
			t.Fatal(e)
		}
		grant, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
		legacy := goalLegacyModeNameV1(f.goal.ID, f.goal.Revision)
		_, ge := base.Lstat(grant)
		_, le := base.Lstat(legacy)
		base.Close()
		if oldErr == nil && (!errors.Is(ge, os.ErrNotExist) || le != nil) || dagErr == nil && (ge != nil || !errors.Is(le, os.ErrNotExist)) {
			t.Fatal("two or no mode receipt", ge, le)
		}
		old, e := f.svc.GetTask(t.Context(), f.parent, choice.TaskID)
		if e != nil {
			t.Fatal(e)
		}
		if (oldErr == nil) != (old.WorkflowBinding != nil) || old.WorkflowBinding != nil && old.WorkflowBinding.Attached {
			t.Fatal("old binding did not reflect winner")
		}
	}
}

func TestGoalDAGReciprocalHistoricalNoMarkerV1(t *testing.T) {
	f, h, _, choice, _ := legacyFenceFixtureV1(t, false)
	p, d := dagReciprocalPreviewV1(t, f)
	scope, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	lock, e := acquireWorkspaceLock(scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	// Exact pre-B133 historical preparation without mode marker.
	old, e := f.svc.prepareReviewedTaskWorkflowLocked(t.Context(), scope, hash, choice.TaskID, h.Sequence.Candidates[0].Plan, choice.ConfigFingerprint)
	lock.Release()
	if e != nil || old.WorkflowBinding == nil {
		t.Fatal("historical preparation absent", e)
	}
	path := scope.databasePath(hash)
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d); e == nil {
		t.Fatal("missing marker was treated as historical absence")
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("history scan changed Task DB", e)
	}
}

func TestGoalDAGReciprocalPostGrantAndClaimV1(t *testing.T) {
	for _, mode := range []string{"marker_after_grant", "marker_after_claim", "history_after_grant", "history_after_claim", "orphan_after_grant", "orphan_after_claim"} {
		t.Run(mode, func(t *testing.T) {
			f, h, _, choice, _ := legacyFenceFixtureV1(t, false)
			p, d := dagReciprocalPreviewV1(t, f)
			_, hash, e := f.parent.resolve()
			if e != nil {
				t.Fatal(e)
			}
			for _, suffix := range []string{"-wal", "-shm"} {
				if info, e := os.Lstat(workflowDBPath(f.parent.StateDir, hash) + suffix); e == nil {
					t.Logf("existing saved-plan sidecar %s bytes=%d", suffix, info.Size())
				}
			}
			g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d)
			if e != nil {
				t.Fatal(e)
			}
			item := f.items[0]
			var attempt goalDAGClaimAttemptV1
			afterClaim := strings.HasSuffix(mode, "after_claim")
			if afterClaim {
				attempt, e = f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
				if e != nil {
					t.Fatal(e)
				}
			}
			_, control, _, e := goalContinuationScopeV1(f.parent)
			if e != nil {
				t.Fatal(e)
			}
			base, e := control.OpenRuntimeHostControlBase(false)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			grantName, _ := goalDeferredNamesForGoalV1(f.goal.ID, f.goal.Revision)
			_, grantRaw, grantInfo, e := goalDeferredReceipt[goalDAGGrantRecordV1](base, grantName)
			if e != nil {
				t.Fatal(e)
			}
			if strings.HasPrefix(mode, "marker") {
				if e = writeResidentReceipt(base, goalLegacyModeNameV1(f.goal.ID, f.goal.Revision), []byte("unknown legacy marker")); e != nil {
					t.Fatal(e)
				}
			} else if strings.HasPrefix(mode, "orphan") {
				scope, hash, e := f.parent.resolve()
				if e != nil {
					t.Fatal(e)
				}
				store, e := workflowsqlite.Open(workflowDBPath(scope.StateDir, hash))
				if e != nil {
					t.Fatal(e)
				}
				_, e = store.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "fixture", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: hash, ConfigFingerprint: hash, AuthorizationSource: "synthetic-fixture-only"})})
				if e != nil {
					_ = store.Close()
					t.Fatal(e)
				}
				if e = store.Close(); e != nil {
					t.Fatal(e)
				}
			} else {
				scope, hash, e := f.parent.resolve()
				if e != nil {
					t.Fatal(e)
				}
				lock, e := acquireWorkspaceLock(scope.StateDir, hash)
				if e != nil {
					t.Fatal(e)
				}
				old, e := f.svc.prepareReviewedTaskWorkflowLocked(t.Context(), scope, hash, choice.TaskID, h.Sequence.Candidates[0].Plan, choice.ConfigFingerprint)
				lock.Release()
				if e != nil || old.WorkflowBinding == nil {
					t.Fatal("historical cross-version binding fixture", e)
				}
			}
			if afterClaim {
				if _, e = f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, p.Plan, item, attempt.Witness); e == nil {
					t.Fatal("postclaim ambiguity prepared child")
				}
				if attempt.Witness.phase.Load() != goalDAGLiveFailedV1 {
					t.Fatal("witness not consumed")
				}
				n, _ := goalDAGFindNodeV1(p.Plan, item.TaskID)
				claim, pin, e := readGoalDAGClaimV1(base, p.Plan, g, n)
				if e != nil || claim.ClaimDigest != attempt.Record.ClaimDigest || !os.SameFile(pin.Info, attempt.Witness.claimPin.Info) {
					t.Fatal("consumed claim changed", e)
				}
			} else {
				if _, e = f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item); e == nil {
					t.Fatal("postgrant ambiguity claimed child")
				}
				name := goalContinuationClaimNameForCriterionV1(f.goal.ID, f.goal.Revision, item.GoalCriterionID)
				if _, e = base.Lstat(name); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("claim created despite ambiguity", e)
				}
			}
			_, after, info, e := goalDeferredReceipt[goalDAGGrantRecordV1](base, grantName)
			if e != nil || !bytes.Equal(grantRaw, after) || !os.SameFile(grantInfo, info) {
				t.Fatal("existing grant changed", e)
			}
			if got := dagPrepareColdTaskV1(t, item); got.WorkflowBinding != nil {
				t.Fatal("ambiguous child changed")
			}
		})
	}
}

func TestGoalDAGReciprocalParentWorkflowHistoryV1(t *testing.T) {
	for _, mode := range []string{"orphan_event", "unknown_schema"} {
		t.Run(mode, func(t *testing.T) {
			f, _, _, _, _ := legacyFenceFixtureV1(t, false)
			p, d := dagReciprocalPreviewV1(t, f)
			scope, hash, e := f.parent.resolve()
			if e != nil {
				t.Fatal(e)
			}
			path := workflowDBPath(scope.StateDir, hash)
			if mode == "orphan_event" {
				store, e := workflowsqlite.Open(path)
				if e != nil {
					t.Fatal(e)
				}
				_, e = store.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: workflow.NewID(), WorkspaceHash: hash, Type: workflow.EventRunCreated, Payload: contract.MustEncodeRedactedJSON(workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "fixture", Index: 0, Kind: workflow.StepKindExecute}}, PlanSHA256: hash, ConfigFingerprint: hash, AuthorizationSource: "synthetic-fixture-only"})})
				if e != nil {
					_ = store.Close()
					t.Fatal(e)
				}
				if e = store.Close(); e != nil {
					t.Fatal(e)
				}
			} else {
				db, e := sql.Open("sqlite", "file:"+path+"?mode=rw")
				if e != nil {
					t.Fatal(e)
				}
				if _, e = db.ExecContext(t.Context(), `CREATE TABLE unknown_history_v136(body BLOB)`); e != nil {
					_ = db.Close()
					t.Fatal(e)
				}
				if e = db.Close(); e != nil {
					t.Fatal(e)
				}
			}
			before, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, p, f.items, d); e == nil {
				t.Fatal("ambiguous Workflow parent history granted")
			}
			after, e := os.ReadFile(path)
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("parent Workflow changed", e)
			}
		})
	}
}

func TestGoalDAGReciprocalHistoricalStatusV1(t *testing.T) {
	f, p, g := dagPrepareFixtureV1(t)
	item := f.items[0]
	got, e := f.svc.reserveAndPrepareGoalDAGRootV1(t.Context(), f.parent, p.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	_, control, _, e := goalContinuationScopeV1(f.parent)
	if e != nil {
		t.Fatal(e)
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	// A newer historical marker never deletes preparation evidence, but it
	// permanently blocks the current live mode gate.
	if e = writeResidentReceipt(base, goalLegacyModeNameV1(f.goal.ID, f.goal.Revision), []byte("unknown historical mode")); e != nil {
		t.Fatal(e)
	}
	before := goalDAGSnapshotV1(t, f.parent, item.Scope)
	cold, e := f.svc.readGoalDAGRootPreparationV1(t.Context(), f.parent, p.Plan, g.GrantDigest, got.ClaimDigest, item)
	if e != nil || !cold.Prepared || cold.ModeClear || !cold.ParentCurrent {
		t.Fatal("historical status was conflated with current mode", e)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.parent, item.Scope)) {
		t.Fatal("historical status wrote state")
	}
}
