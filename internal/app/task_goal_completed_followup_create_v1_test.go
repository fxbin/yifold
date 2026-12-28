package app

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Pure draft projection and an isolated physical receipt/empty target database;
// not a simulated accepted parent or a claim of a real interrupted business Run.
func TestCompletedGoalFollowupCreationReceiptBoundaryV1(t *testing.T) {
	workspace, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	// Go TempDir numbered children may be 0755; use the explicit private
	// state scope this public operation requires.
	if e = os.Chmod(state, 0700); e != nil {
		t.Fatal(e)
	}
	input := TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
	scope, _, physical, e := goalContinuationScopeV1(input)
	if e != nil {
		t.Fatal(e)
	}
	_, hash, e := scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	dg := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	criterion := contract.AcceptanceCriterion{ID: "original", Statement: "Independent selected test", Required: true, Checks: []string{"check"}}
	frozen, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{criterion})
	if e != nil {
		t.Fatal(e)
	}
	parent, child := TaskID("task_1_AAAAAAAAAAAAAAAAAAAAAA"), TaskID("task_2_BBBBBBBBBBBBBBBBBBBBBB")
	q := CompletedGoalFollowupQueryV1{SourceParentTaskID: parent, ResultRevision: 2, ReviewDigest: dg("a"), DecisionDigest: dg("b"), CriterionIDs: []string{criterion.ID}, Purpose: "New explicit independent purpose", ProposedMaxModelRequests: 3, ProposedTotalModelRequests: 3}
	r := GoalAggregateAcceptanceReceiptV1{DecisionDigest: q.DecisionDigest, Review: GoalAggregateAcceptanceReviewV1{ParentTaskID: parent, ParentTaskRevision: 1, Digest: q.ReviewDigest, ParentAcceptanceDigest: frozen.Digest, ScopeDigest: physical, WorkspaceHash: hash}}
	run := domain.RunID("run-fixture")
	r.Review.Children = []GoalAggregateChildEvidenceV1{{Position: 1, Pin: task.GoalAggregateChildPinV1{TaskID: child, TaskRevision: 5, CriterionID: criterion.ID}, AcceptedCriterion: AcceptedTaskCriterion{WorkspaceHash: hash, TaskID: child, TaskRevision: 5, CriterionID: criterion.ID, ReviewRunID: string(run), ReviewSequence: 9, ReviewEventHash: strings.Repeat("c", 64), AcceptanceDigest: dg("d"), EvidenceSHA256: dg("e")}, Review: GoalAggregateRunAnchorV1{RunID: run, Terminal: workflow.RunAnchor{Sequence: 9, EventHash: strings.Repeat("c", 64)}}}}
	d, e := projectCompletedGoalFollowupDraftV1(q, frozen, r, dg("f"), map[string]bool{"check": true})
	if e != nil {
		t.Fatal(e)
	}
	_, definition, e := completedGoalFollowupCreationInputV1(d)
	if e != nil {
		t.Fatal(e)
	}
	// Historical decision/creation identity does not become fresh at cold read.
	at := time.Now().UTC().Add(-6 * time.Minute)
	decision := CompletedGoalFollowupCreateDecisionV1{DraftDigest: d.Digest, AcceptedAt: at, Reason: "Explicit separate user creation", AllowCreate: true}
	if completedGoalFollowupCreateFreshV1(decision, time.Now().UTC()) || !completedGoalFollowupCreateFreshV1(decision, at) || completedGoalFollowupCreateFreshV1(decision, at.Add(5*time.Minute)) {
		t.Fatal("absolute original decision window")
	}
	current, e := task.New(hash, definition, at.Add(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	receipt, e := completedGoalFollowupReceiptV1(d, decision, current.ID, current.CreatedAt)
	if e != nil {
		t.Fatal("historical valid creation receipt", e)
	}
	body, e := canonicaljson.Marshal(receipt)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Contains(body, []byte(decision.Reason)) {
		t.Fatal("raw reason persisted")
	}
	store, e := tasksqlite.Open(t.Context(), scope.databasePath(hash), false)
	if e != nil {
		t.Fatal(e)
	}
	if e = store.Close(); e != nil {
		t.Fatal(e)
	}
	lease, e := lock.Acquire(workspaceLockPath(scope.StateDir, hash))
	if e != nil {
		t.Fatal(e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	anchor, e := openCompletedGoalFollowupAnchorV1(scope, d)
	if e != nil {
		t.Fatal(e)
	}
	defer anchor.storage.close()
	if _, _, _, e = anchor.readReceipt(d, decision); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing private slot", e)
	}
	// Actual exclusive private receipt publication without any INSERT: the
	// receipt may be recovered, but no target row exists and it cannot be replayed.
	if e = writeResidentReceipt(anchor.storage.leaf(), anchor.slot, body); e != nil {
		t.Fatal(e)
	}
	got, raw, info, e := anchor.readReceipt(d, decision)
	if e != nil || !reflect.DeepEqual(got, receipt) || !bytes.Equal(raw, body) || !anchor.sameReceipt(d, decision, receipt, body, info) {
		t.Fatal("exact historic physical reservation", e)
	}
	if e = writeResidentReceipt(anchor.storage.leaf(), anchor.slot, body); e == nil {
		t.Fatal("exclusive reservation overwritten")
	}
	row, assign, e := tasksqlite.ReadColdTask(t.Context(), scope.databasePath(hash), current.ID)
	if !errors.Is(e, sql.ErrNoRows) || completedGoalFollowupTaskMatchesV1(row, len(assign), definition, receipt) {
		t.Fatal("reservation mistaken for committed target", e)
	}
	other := decision
	other.Reason = "Different approval"
	if _, _, _, e = anchor.readReceipt(d, other); e == nil {
		t.Fatal("changed decision claimed original slot")
	}
	alias := filepath.Join(filepath.Dir(scope.databasePath(hash)), "receipt-hardlink")
	if e = os.Link(filepath.Join(filepath.Dir(scope.databasePath(hash)), anchor.slot), alias); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e = anchor.readReceipt(d, decision); e == nil {
		t.Fatal("multiply-linked receipt accepted")
	}
	if e = os.Remove(alias); e != nil {
		t.Fatal(e)
	}
	if !anchor.sameReceipt(d, decision, receipt, body, info) {
		t.Fatal("original private receipt changed")
	}
	// Draft file exact identity is not transferable to a malformed/rehashed
	// variant; no public creation is invoked against this structural fixture.
	file := filepath.Join(workspace, "draft.json")
	draftRaw, e := canonicaljson.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(file, draftRaw, 0600); e != nil {
		t.Fatal(e)
	}
	if got, e := ReadCompletedGoalFollowupDraftFileV1(file, d.Digest); e != nil || !reflect.DeepEqual(got, d) {
		t.Fatal("typed draft file", e)
	}
	tampered := bytes.Replace(draftRaw, []byte(`"version":1`), []byte(`"version":1,"version":1`), 1)
	if bytes.Equal(tampered, draftRaw) {
		t.Fatal("missing fixture key")
	}
	if e = os.WriteFile(file, tampered, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadCompletedGoalFollowupDraftFileV1(file, d.Digest); e == nil {
		t.Fatal("duplicate field accepted")
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, ctx := range []context.Context{nil, cancelled} {
		if _, e = (Service{}).CreateReviewedCompletedGoalFollowupV1(ctx, scope, d, decision); e == nil {
			t.Fatal("invalid create context")
		}
		if _, e = (Service{}).ReadCompletedGoalFollowupCreationV1(ctx, scope, d, decision); e == nil {
			t.Fatal("invalid read context")
		}
	}
}
