//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func checkCompletedGoalFollowupCreationB102(t *testing.T, f twoRoundGoalFixture, g *goalContinuationFixture, parent app.TaskView, receipt app.GoalAggregateAcceptanceReceiptV1, manual app.Task, runs map[domain.RunID][]domain.Event, counts func() [4]int, retain func()) {
	t.Helper()
	service := app.Service{}
	purpose := "Independently review a fresh integrated regression question"
	raw := f.run(t, 0, "task", "review-completed-goal-followup", string(parent.ID), "--result-revision", "2", "--expect-review-digest", receipt.Review.Digest, "--expect-decision-digest", receipt.DecisionDigest, "--criterion", "large-composition", "--purpose", purpose, "--max-model-requests", "3", "--total-model-requests", "3")
	draft := twoRoundJSON[app.CompletedGoalFollowupDraftV1](t, raw)
	q := app.CompletedGoalFollowupQueryV1{SourceParentTaskID: parent.ID, ResultRevision: 2, ReviewDigest: receipt.Review.Digest, DecisionDigest: receipt.DecisionDigest, CriterionIDs: []string{"large-composition"}, Purpose: purpose, ProposedMaxModelRequests: 3, ProposedTotalModelRequests: 3}
	direct, e := service.ReviewCompletedGoalFollowupDraftV1(t.Context(), g.scope, q)
	if e != nil || !reflect.DeepEqual(direct, draft) || len(draft.Items) != 1 || draft.Items[0].Source != receipt.Review.Children[1].AcceptedCriterion || draft.ProposedTotalModelRequests != 3 {
		t.Fatal("new selected independent reviewed draft", e)
	}
	file := filepath.Join(t.TempDir(), "selected-followup-draft.json")
	if e = os.WriteFile(file, raw, 0600); e != nil {
		t.Fatal(e)
	}
	d := app.CompletedGoalFollowupCreateDecisionV1{DraftDigest: draft.Digest, AcceptedAt: time.Now().UTC(), Reason: "Explicitly select this separate unstarted Goal", AllowCreate: true}
	args := func(action, path string, decision app.CompletedGoalFollowupCreateDecisionV1, consent bool) []string {
		a := []string{"task", action, path, "--expect-draft-digest", decision.DraftDigest, "--accepted-at", decision.AcceptedAt.Format(time.RFC3339Nano), "--reason", decision.Reason}
		if consent {
			a = append(a, "--allow-create")
		}
		return a
	}
	create, read := "create-reviewed-completed-goal-followup", "read-completed-goal-followup-creation"
	catalog := func() app.TaskCatalogPage {
		return twoRoundJSON[app.TaskCatalogPage](t, f.run(t, 0, "task", "list", "--limit", "100"))
	}
	beforeCatalog := catalog()
	leaf := filepath.Join(f.state, "workspaces", draft.WorkspaceHash)
	dbPath, lockPath := filepath.Join(leaf, "tasks.db"), filepath.Join(leaf, "run.lock")
	slot := filepath.Join(leaf, "goal-followup-create-"+strings.TrimPrefix(draft.Digest, "sha256:")+".v1")
	type pin struct {
		info os.FileInfo
		body []byte
	}
	pinFile := func(p string) pin {
		t.Helper()
		i, e := os.Lstat(p)
		if e != nil || !i.Mode().IsRegular() {
			t.Fatal("missing original physical file", p, e)
		}
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		return pin{i, b}
	}
	same := func(p string, b pin) {
		t.Helper()
		a := pinFile(p)
		if !os.SameFile(a.info, b.info) || !bytes.Equal(a.body, b.body) || a.info.Mode() != b.info.Mode() {
			t.Fatal("physical evidence drift", p)
		}
	}
	head, tree := f.git(t, "rev-parse", "HEAD"), f.git(t, "rev-parse", "HEAD^{tree}")
	if f.git(t, "status", "--porcelain") != "" {
		t.Fatal("original workspace not clean")
	}
	dbPin, leasePin, indexPin := pinFile(dbPath), pinFile(lockPath), pinFile(filepath.Join(f.workspace, ".git", "index"))
	// This synthetic TempDir child may have inherited 0755 from testing.
	// Set the required private scope only on this isolated test state dir,
	// without changing the accepted source, storage identity or bytes.
	stateBefore, e := os.Lstat(f.state)
	if e != nil || !stateBefore.IsDir() {
		t.Fatal("original test state scope", e)
	}
	if e = os.Chmod(f.state, 0700); e != nil {
		t.Fatal(e)
	}
	stateAfter, e := os.Lstat(f.state)
	if e != nil || !os.SameFile(stateBefore, stateAfter) || stateAfter.Mode().Perm() != 0700 {
		t.Fatal("private original state fixture", e)
	}
	same(dbPath, dbPin)
	same(lockPath, leasePin)
	if got := f.get(t, parent.ID); !reflect.DeepEqual(got.Task, parent.Task) {
		t.Fatal("private fixture setup changed original source")
	}
	t.Logf("B102 isolated fixture state mode %04o -> %04o, original inode and DB/lease bytes unchanged", stateBefore.Mode().Perm(), stateAfter.Mode().Perm())
	checkAbsent := func() {
		t.Helper()
		if _, e := os.Lstat(slot); !os.IsNotExist(e) {
			t.Fatal("nonpublication expectation", e)
		}
		same(dbPath, dbPin)
		same(lockPath, leasePin)
		same(filepath.Join(f.workspace, ".git", "index"), indexPin)
		if got := catalog(); !reflect.DeepEqual(got, beforeCatalog) {
			t.Fatal("declined creation changed Task catalog")
		}
	}
	beforeRead, e := service.ReadCompletedGoalFollowupCreationV1(t.Context(), g.scope, draft, d)
	if e != nil || beforeRead.Status != "unconfirmed" || beforeRead.TaskID != "" {
		t.Fatal("actual direct original absent cold", beforeRead.Status, e)
	}
	none := twoRoundJSON[app.CompletedGoalFollowupCreationViewV1](t, f.run(t, 0, args(read, file, d, false)...))
	if !reflect.DeepEqual(none, beforeRead) || none.Status != "unconfirmed" || none.TaskID != "" || none.CreationReceiptDigest != "" || none.Authorization != "none" {
		t.Fatal("absence mistaken for creation", none)
	}
	bad := d
	bad.DraftDigest = "sha256:" + strings.Repeat("a", 64)
	if out := f.run(t, cli.ExitFailed, args(create, file, bad, true)...); len(out) != 0 {
		t.Fatal("wrong exact digest returned receipt")
	}
	if out := f.run(t, cli.ExitUsage, args(create, file, d, false)...); len(out) != 0 {
		t.Fatal("no explicit consent")
	}
	if out := f.run(t, cli.ExitUsage, append(args(create, file, d, true), "--allow-create")...); len(out) != 0 {
		t.Fatal("duplicate consent")
	}
	if out := f.run(t, cli.ExitUsage, args(read, file, d, true)...); len(out) != 0 {
		t.Fatal("read accepted create authorization")
	}
	bad = d
	bad.AcceptedAt = time.Now().UTC().Add(-6 * time.Minute)
	if out := f.run(t, cli.ExitFailed, args(create, file, bad, true)...); len(out) != 0 {
		t.Fatal("expired decision produced receipt")
	}
	// Rehashing a caller-modified draft is not the original independently reviewed candidate.
	forged := draft
	forged.Items = append([]app.CompletedGoalFollowupDraftItemV1(nil), draft.Items...)
	forged.Items[0].Deliverable = "different caller-provided output"
	forged.Digest = ""
	forged.Digest, e = canonicaljson.Fingerprint("yifold.goal.completed-followup-draft.v1", forged)
	if e != nil {
		t.Fatal(e)
	}
	forgedRaw, e := json.Marshal(forged)
	if e != nil {
		t.Fatal(e)
	}
	forgedFile := filepath.Join(filepath.Dir(file), "forged.json")
	if e = os.WriteFile(forgedFile, forgedRaw, 0600); e != nil {
		t.Fatal(e)
	}
	bad = d
	bad.DraftDigest = forged.Digest
	if out := f.run(t, cli.ExitFailed, args(create, forgedFile, bad, true)...); len(out) != 0 {
		t.Fatal("rehashed forged projection created")
	}
	if _, e = os.Lstat(filepath.Join(leaf, "goal-followup-create-"+strings.TrimPrefix(forged.Digest, "sha256:")+".v1")); !os.IsNotExist(e) {
		t.Fatal("forged receipt reserved", e)
	}
	foreign := f
	foreign.state = t.TempDir()
	if out := foreign.run(t, cli.ExitFailed, args(create, file, d, true)...); len(out) != 0 {
		t.Fatal("foreign state accepted")
	}
	if entries, e := os.ReadDir(foreign.state); e != nil || len(entries) != 0 {
		t.Fatal("foreign state mutated", e)
	}
	alias := f
	alias.workspace = filepath.Join(t.TempDir(), "workspace-alias")
	if e = os.Symlink(f.workspace, alias.workspace); e != nil {
		t.Fatal(e)
	}
	if out := alias.run(t, cli.ExitFailed, args(create, file, d, true)...); len(out) != 0 {
		t.Fatal("alias scope accepted")
	}
	configuration, e := os.ReadFile(f.config)
	if e != nil {
		t.Fatal(e)
	}
	if bytes.Count(configuration, []byte("model: signal-model\n")) != 1 {
		t.Fatal("expected exact current config oracle")
	}
	drift := f
	drift.config = filepath.Join(filepath.Dir(file), "drift.yaml")
	if e = os.WriteFile(drift.config, bytes.Replace(configuration, []byte("model: signal-model\n"), []byte("model: signal-model-b102-drift\n"), 1), 0600); e != nil {
		t.Fatal(e)
	}
	if out := drift.run(t, cli.ExitFailed, args(create, file, d, true)...); len(out) != 0 {
		t.Fatal("current valid config drift erroneously created")
	}
	missing := g.scope
	missing.Config.Verification.Commands = nil
	for _, c := range g.scope.Config.Verification.Commands {
		if c.ID != "all-test" {
			missing.Config.Verification.Commands = append(missing.Config.Verification.Commands, c)
		}
	}
	mv, e := service.ReviewCompletedGoalFollowupDraftV1(t.Context(), missing, q)
	if e != nil || mv.Status != "checks_missing" {
		t.Fatal("actual missing current check draft", e)
	}
	bad = d
	bad.DraftDigest = mv.Digest
	if _, e = service.CreateReviewedCompletedGoalFollowupV1(t.Context(), missing, mv, bad); e == nil {
		t.Fatal("missing check could create")
	}
	checkAbsent()
	// Real existing workspace contention happens before any reservation. This is
	// known no-publication; a separately explicit fresh decision follows.
	held, e := lock.AcquireExistingPinned(lockPath, leasePin.info)
	if e != nil {
		t.Fatal(e)
	}
	if out := f.run(t, cli.ExitFailed, args(create, file, d, true)...); len(out) != 0 {
		t.Fatal("held original lease created")
	}
	checkAbsent()
	if e = held.Release(); e != nil {
		t.Fatal(e)
	}
	decision := d
	decision.AcceptedAt = time.Now().UTC()
	decision.Reason = "Explicit fresh independent creation after known nonpublication"
	// Deliberately discard successful stdout, then use only the original exact
	// typed draft and independent decision to recover the actual new Task ID.
	f.run(t, 0, args(create, file, decision, true)...)
	cold := twoRoundJSON[app.CompletedGoalFollowupCreationViewV1](t, f.run(t, 0, args(read, file, decision, false)...))
	actual, e := service.ReadCompletedGoalFollowupCreationV1(t.Context(), g.scope, draft, decision)
	if e != nil || !reflect.DeepEqual(cold, actual) || cold.Status != "recorded_initial" || cold.Authorization != "none" || cold.TaskID == "" || cold.TaskID == parent.ID || cold.TaskID == manual.ID || cold.TaskRevision != 1 || cold.TaskState != "active" || cold.CreatedAt == nil ||
		cold.DraftDigest != draft.Digest || cold.SourceReviewDigest != receipt.Review.Digest || cold.SourceDecisionDigest != receipt.DecisionDigest || cold.ProposedMaxModelRequests != 3 || cold.ProposedTotalModelRequests != 3 || !contract.ValidEvidenceDigest(cold.CreationReceiptDigest) {
		t.Fatal("original exact cold creation", cold, e)
	}
	newTask := f.get(t, cold.TaskID)
	if newTask.SchemaVersion != task.SchemaVersion || newTask.State != task.Active || newTask.Revision != 1 || newTask.WorkflowBinding != nil || newTask.Completion != nil || newTask.GoalAggregateAcceptance != nil ||
		len(newTask.Assignments) != 0 || newTask.Workflow != nil || newTask.Definition.IssueSource != nil || newTask.Definition.Goal != draft.CandidateGoal || newTask.Definition.AcceptanceDigest != draft.CandidateAcceptance.Digest ||
		!reflect.DeepEqual(newTask.Definition.Criteria, draft.CandidateAcceptance.Criteria) || !newTask.CreatedAt.Equal(*cold.CreatedAt) {
		t.Fatal("new independent ordinary Task not pristine", newTask)
	}
	receiptPin := pinFile(slot)
	var physical struct {
		DraftDigest        string     `json:"draft_digest"`
		DecisionDigest     string     `json:"decision_digest"`
		Digest             string     `json:"digest"`
		SourceParentTaskID app.TaskID `json:"source_parent_task_id"`
		SourceReviewDigest string     `json:"source_review_digest"`
		SelectedCriteria   []string   `json:"selected_criteria"`
		TaskID             app.TaskID `json:"task_id"`
		CreatedAt          time.Time  `json:"created_at"`
		DefinitionDigest   string     `json:"definition_digest"`
	}
	if json.Unmarshal(receiptPin.body, &physical) != nil || receiptPin.info.Mode().Perm() != 0600 || physical.TaskID != cold.TaskID || physical.Digest != cold.CreationReceiptDigest || physical.DraftDigest != draft.Digest ||
		physical.DecisionDigest != cold.DecisionDigest || physical.SourceParentTaskID != parent.ID || physical.SourceReviewDigest != receipt.Review.Digest || !reflect.DeepEqual(physical.SelectedCriteria, []string{"large-composition"}) ||
		!physical.CreatedAt.Equal(*cold.CreatedAt) || !contract.ValidEvidenceDigest(physical.DefinitionDigest) || bytes.Contains(receiptPin.body, []byte(decision.Reason)) ||
		bytes.Contains(receiptPin.body, []byte(receipt.Decision.Reason)) || bytes.Contains(receiptPin.body, []byte(parent.Definition.Goal)) {
		t.Fatal("physical creation receipt coordinates/privacy")
	}
	fd, e := canonicaljson.Fingerprint("yifold.goal.completed-followup-definition.v1", newTask.Definition)
	if e != nil || fd != physical.DefinitionDigest {
		t.Fatal("receipt new definition anchor", e)
	}
	if out := f.run(t, cli.ExitFailed, args(create, file, decision, true)...); len(out) != 0 {
		t.Fatal("exact replay consumed again")
	}
	other := decision
	other.AcceptedAt = time.Now().UTC()
	other.Reason = "Different decision on identical already reserved draft"
	if out := f.run(t, cli.ExitFailed, args(create, file, other, true)...); len(out) != 0 {
		t.Fatal("different reason/time bypassed exact original slot")
	}
	if out := f.run(t, cli.ExitFailed, args(read, file, other, false)...); len(out) != 0 {
		t.Fatal("cold misattributed other decision")
	}
	// A current configuration is neither loaded nor proof of this original
	// creation. The original draft file, exact decisions and physical scope suffice.
	absent := f
	absent.config = filepath.Join(filepath.Dir(file), "nonexistent-config.yaml")
	if got := twoRoundJSON[app.CompletedGoalFollowupCreationViewV1](t, absent.run(t, 0, args(read, file, decision, false)...)); !reflect.DeepEqual(got, cold) {
		t.Fatal("config absence blocked exact historical cold")
	}
	if got := twoRoundJSON[app.CompletedGoalFollowupCreationViewV1](t, drift.run(t, 0, args(read, file, decision, false)...)); !reflect.DeepEqual(got, cold) {
		t.Fatal("config drift changed original receipt")
	}
	plan := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(cold.TaskID), "--expected-revision", "0", "--max-model-requests", "3"))
	if plan.TaskID != newTask.ID || plan.TaskRevision != 1 || plan.ExpectedDefinitionRevision != 0 || plan.Definition.MaxModelRequests != 3 || !reflect.DeepEqual(plan.Acceptance, newTask.Definition.Acceptance) {
		t.Fatal("separate ordinary read-only plan mismatch")
	}
	if got := f.get(t, cold.TaskID); !reflect.DeepEqual(got, newTask) {
		t.Fatal("plan preview prepared or dispatched")
	}
	after := catalog()
	var prior []app.TaskCatalogItem
	found := false
	for _, item := range after.Tasks {
		if item.ID == cold.TaskID {
			found = true
			if item.LatestRun != nil || item.WorkflowID != "" || item.Revision != 1 || item.State != task.Active {
				t.Fatal("new task already dispatched")
			}
			continue
		}
		prior = append(prior, item)
	}
	if !found || !reflect.DeepEqual(prior, beforeCatalog.Tasks) || after.NextCursor != "" {
		t.Fatal("more than one new ordinary row")
	}
	newDB := pinFile(dbPath)
	if !os.SameFile(newDB.info, dbPin.info) || bytes.Equal(newDB.body, dbPin.body) {
		t.Fatal("expected one ordinary durable insert into original physical DB")
	}
	for _, s := range []string{"-wal", "-shm", "-journal"} {
		if _, e = os.Lstat(dbPath + s); !os.IsNotExist(e) {
			t.Fatal("unexpected DB sidecar", e)
		}
	}
	same(slot, receiptPin)
	same(lockPath, leasePin)
	same(filepath.Join(f.workspace, ".git", "index"), indexPin)
	if got := f.get(t, manual.ID); !reflect.DeepEqual(got.Task, manual) {
		t.Fatal("B101 manual ordinary Task changed")
	}
	if got := f.get(t, parent.ID); !reflect.DeepEqual(got.Task, parent.Task) {
		t.Fatal("source parent changed")
	}
	now, e := service.ReadGoalAggregateAcceptanceV1(t.Context(), g.scope, parent.ID, 2, receipt.Review.Digest, receipt.DecisionDigest)
	if e != nil || !reflect.DeepEqual(now, receipt) || !reflect.DeepEqual(g.journals(t, 18), runs) || counts() != ([4]int{3, 2, 3, 2}) {
		t.Fatal("new creation reused historical authority or changed actual Runs", e)
	}
	retain()
	if f.git(t, "rev-parse", "HEAD") != head || f.git(t, "rev-parse", "HEAD^{tree}") != tree || f.git(t, "status", "--porcelain") != "" {
		t.Fatal("new ordinary creation altered workspace")
	}
	t.Log("B102 actual selected typed completed Goal draft + new explicit user consent -> exactly one ordinary unstarted row via own immutable creation receipt; discarded successful output recovered by exact cold original, replay and changed time/reason refused; separate plan preview only; original two accepted parents/six children/18 Journals/3 grants/4 claims and 30 physical substitutes unchanged")
}
