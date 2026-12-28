//go:build darwin || linux

package app

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func taskCoordinatorSaveFixtureV1(t *testing.T) (TaskScope, Task, TaskBuilderCoordinatorCandidateV1) {
	t.Helper()
	dir := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	ctx := t.Context()
	cfg := config.Defaults()
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "fixed-test", Argv: []string{"true"}, CWD: ".", Timeout: "1s", MaxOutputBytes: 1024}}
	scope := TaskScope{Workspace: dir(), StateDir: dir(), Config: cfg}
	service := Service{}
	current, e := service.CreateTask(ctx, scope, TaskDefinition{Goal: "Read exact selected goal", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "Review independent result", Required: true, Checks: []string{"fixed-test"}}}})
	if e != nil {
		t.Fatal(e)
	}
	s, _, e := taskCoordinatorScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	acceptance, ok, e := current.Definition.Contract()
	if e != nil || !ok {
		t.Fatal(e)
	}
	intent, e := taskCoordinatorIntentV1(current.Definition.Goal, acceptance.Criteria)
	if e != nil {
		t.Fatal(e)
	}
	row, e := canonicaljson.Fingerprint("yifold.task.coordinator-source.v1", current)
	if e != nil {
		t.Fatal(e)
	}
	// A synthetic original historical envelope + actual local receipt writes.
	// Real physical provenance is separately exercised by B97 CLI E2E.
	at := time.Now().UTC().Add(-time.Hour)
	r := TaskBuilderCoordinatorReviewV1{Mode: taskCoordinatorModeV1, Workspace: scope.Workspace, WorkspaceHash: s.hash, ScopeDigest: s.digest, TaskID: current.ID, TaskRevision: current.Revision, TaskDigest: row, AcceptanceDigest: acceptance.Digest, Goal: current.Definition.Goal, Criteria: acceptance.Criteria, Intent: intent, IntentDigest: taskCoordinatorSHA256V1([]byte(intent)), Instructions: taskCoordinatorInstructionsV1, ConfigFingerprint: taskCoordinatorSHA256V1([]byte("synthetic historical config")), AdmissionDigest: taskCoordinatorSHA256V1([]byte("synthetic original admission")), Preset: "fixture", Destination: "https://synthetic.invalid/v1", Model: "synthetic-model", Protocol: config.ProtocolOpenAIChatCompletions, Budget: TaskBuilderCoordinatorBudgetV1{1, 4096, 4096, 512, 30, "0"}, AttemptID: domain.NewAttemptID(), ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano), DataScope: "synthetic only"}
	r.ReviewDigest, e = taskCoordinatorReviewDigestV1(r)
	if e != nil {
		t.Fatal(e)
	}
	proposal := []byte(`{"name":"Independent comparison","nodes":[{"id":"a","kind":"analyse","goal":"Read first."},{"id":"b","kind":"analyse","goal":"Read second."},{"id":"j","kind":"summarize","goal":"Compare results.","depends_on":["a","b"]},{"id":"h","kind":"human","goal":"Human review.","depends_on":["j"]}]}`)
	graph, e := workflow.ReviewBuilderDraft(s.hash, intent, proposal)
	if e != nil {
		t.Fatal(e)
	}
	candidate, e := service.sealBuilderAgentDraft(ctx, s.scope, intent, graph)
	if e != nil {
		t.Fatal(e)
	}
	v := TaskBuilderCoordinatorCandidateV1{Source: r, Candidate: candidate, Usage: ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}
	v.CandidateDigest, e = taskCoordinatorCandidateDigestV1(v)
	if e != nil {
		t.Fatal(e)
	}
	h, e := openTaskCoordinatorSendRootV1(s)
	if e != nil {
		t.Fatal(e)
	}
	if e = h.consume(ctx, r); e != nil {
		t.Fatal(e)
	}
	if e = h.record(ctx, v); e != nil {
		t.Fatal(e)
	}
	if e = h.close(); e != nil {
		t.Fatal(e)
	}
	return scope, current, v
}

func TestTaskBuilderCoordinatorSaveV1CurrentTaskAndExpiry(t *testing.T) {
	ctx := t.Context()
	service := Service{}
	scope, current, c := taskCoordinatorSaveFixtureV1(t)
	// Current config deliberately has no original check/provider/admission.
	input := TaskScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: config.Defaults()}
	review, e := service.PreviewTaskBuilderCoordinatorSaveV1(ctx, input, c, c.CandidateDigest, "save")
	if e != nil {
		t.Fatal("historical candidate review expired but local-only save preview should verify", e)
	}
	if _, e = service.PreviewTaskBuilderCoordinatorSaveV1(nil, input, c, c.CandidateDigest, "save"); e == nil {
		t.Fatal("nil context accepted")
	}
	expired := review
	at := time.Now().UTC().Add(-10 * time.Minute)
	expired.ReviewedAt = at.Format(time.RFC3339Nano)
	expired.ValidUntil = at.Add(5 * time.Minute).Format(time.RFC3339Nano)
	expired.SaveReviewDigest, e = taskCoordinatorSaveDigestV1(expired)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.SaveTaskBuilderCoordinatorCandidateV1(ctx, input, expired, expired.SaveReviewDigest); e == nil {
		t.Fatal("expired separate save review accepted")
	}
	forged := review
	forged.SourceReceiptDigest = taskCoordinatorSHA256V1([]byte("other historic receipt"))
	forged.SaveReviewDigest, e = taskCoordinatorSaveDigestV1(forged)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.SaveTaskBuilderCoordinatorCandidateV1(ctx, input, forged, forged.SaveReviewDigest); e == nil {
		t.Fatal("self recomputed foreign receipt accepted")
	}
	db := builderVersionDBPath(scope.StateDir, c.Source.WorkspaceHash)
	if _, e = os.Lstat(db); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("denied save wrote DB", e)
	}
	updated, e := service.UpdateTaskProgress(ctx, scope, current.ID, current.Revision, TaskProgress{Summary: "Independent ordinary current progress", Remaining: current.Definition.Acceptance})
	if e != nil || updated.Revision != current.Revision+1 {
		t.Fatal(updated, e)
	}
	if _, e = service.SaveTaskBuilderCoordinatorCandidateV1(ctx, input, review, review.SaveReviewDigest); e == nil {
		t.Fatal("stale original Task still saved")
	}
	if _, e = service.PreviewTaskBuilderCoordinatorSaveV1(ctx, input, c, c.CandidateDigest, "other"); e == nil {
		t.Fatal("stale original candidate preview")
	}
	if _, e = os.Lstat(db); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("stale save wrote DB", e)
	}
	root := filepath.Join(scope.StateDir, modelSendsDir)
	for _, suffix := range []string{taskCoordinatorSaveClaimSuffixV1, taskCoordinatorSaveResultSuffixV1} {
		if _, e = os.Lstat(filepath.Join(root, taskCoordinatorRecordNameV1(c.Source.AttemptID, suffix))); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("denied request consumed", e)
		}
	}
	unknown, e := service.ReadTaskBuilderCoordinatorSavedV1(ctx, input, review, review.SaveReviewDigest)
	if e != nil || unknown.Status != "unconfirmed" || unknown.Version != nil {
		t.Fatal(unknown, e)
	}
}

func TestTaskBuilderCoordinatorSaveV1LiteralAndCorrupt(t *testing.T) {
	ctx := t.Context()
	service := Service{}
	scope, _, c := taskCoordinatorSaveFixtureV1(t)
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "ExactCandidate.json")
	raw, e := json.Marshal(c)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if got, e := ReadTaskBuilderCoordinatorCandidateFileV1(path, c.CandidateDigest); e != nil || !reflect.DeepEqual(got, c) {
		t.Fatal("original exact candidate could not roundtrip", e)
	}
	if _, e = ReadTaskBuilderCoordinatorCandidateFileV1(filepath.Join(dir, "exactcandidate.json"), c.CandidateDigest); e == nil {
		t.Fatal("alias source accepted")
	}
	bad := bytes.Replace(raw, []byte(`"candidate_digest":`), []byte(`"candidate_digest":"fake","candidate_digest":`), 1)
	if bytes.Equal(raw, bad) {
		t.Fatal("test did not mutate")
	}
	if e = os.WriteFile(path, bad, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadTaskBuilderCoordinatorCandidateFileV1(path, c.CandidateDigest); e == nil {
		t.Fatal("duplicate candidate field accepted")
	}
	receipt := filepath.Join(scope.StateDir, modelSendsDir, taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorResultSuffixV1))
	existing, e := os.ReadFile(receipt)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(receipt, receipt+".backup"); e != nil {
		t.Fatal(e)
	}
	if _, e = service.PreviewTaskBuilderCoordinatorSaveV1(ctx, scope, c, c.CandidateDigest, "save"); e == nil {
		t.Fatal("missing result accepted")
	}
	if e = os.WriteFile(receipt, append(existing, 'x'), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = service.PreviewTaskBuilderCoordinatorSaveV1(ctx, scope, c, c.CandidateDigest, "save"); e == nil {
		t.Fatal("corrupt result accepted")
	}
	if _, e = os.Lstat(builderVersionDBPath(scope.StateDir, c.Source.WorkspaceHash)); !os.IsNotExist(e) {
		t.Fatal("preview wrote DB", e)
	}
}

func TestTaskBuilderCoordinatorSaveV1ExistingSQLiteIdentity(t *testing.T) {
	ctx := t.Context()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(dir, "original.db")
	q := filepath.Join(dir, "foreign.db")
	if e = os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(q, nil, 0600); e != nil {
		t.Fatal(e)
	}
	original, e := os.Stat(p)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(p, p+".held"); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(q, p); e != nil {
		t.Fatal(e)
	}
	if store, e := workflowsqlite.OpenExistingBuilderDraftStore(ctx, p, false, original); e == nil {
		store.Close()
		t.Fatal("physical symlink opened")
	}
	if e = os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(q, p); e != nil {
		t.Fatal(e)
	}
	if store, e := workflowsqlite.OpenExistingBuilderDraftStore(ctx, p, false, original); e == nil {
		store.Close()
		t.Fatal("different existing inode opened")
	}
	if raw, e := os.ReadFile(p); e != nil || len(raw) != 0 {
		t.Fatal("rejected foreign empty DB initialized", e)
	}
	if raw, e := os.ReadFile(p + ".held"); e != nil || len(raw) != 0 {
		t.Fatal("original held DB mutated", e)
	}
	if store, e := workflowsqlite.OpenExistingBuilderDraftStore(ctx, q, false, original); e == nil {
		store.Close()
		t.Fatal("missing DB created")
	}
	if _, e = os.Lstat(q); !os.IsNotExist(e) {
		t.Fatal("missing DB unexpectedly created", e)
	}
}

func TestTaskBuilderCoordinatorSaveV1RejectUnexpectedSchema(t *testing.T) {
	ctx := t.Context()
	service := Service{}
	scope, _, c := taskCoordinatorSaveFixtureV1(t)
	w := WorkflowScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}
	old, e := service.SaveWorkflowBuilderVersion(ctx, w, "old-draft", 0, c.Source.Intent, c.Candidate.Proposal, c.Candidate.Review.Digest)
	if e != nil {
		t.Fatal(e)
	}
	path := builderVersionDBPath(scope.StateDir, c.Source.WorkspaceHash)
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	beforeReview, e := service.PreviewTaskBuilderCoordinatorSaveV1(ctx, scope, c, c.CandidateDigest, "new-draft")
	if e != nil {
		t.Fatal("ordinary physical draft should permit independent review", e)
	}
	db, e := sql.Open("sqlite", "file:"+path+"?mode=rw")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.ExecContext(ctx, `CREATE TRIGGER unknown_extra AFTER INSERT ON builder_draft_revisions BEGIN UPDATE builder_draft_revisions SET digest='unapproved-mutation' WHERE draft_id='old-draft'; END;`); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	beforeRaw, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.PreviewTaskBuilderCoordinatorSaveV1(ctx, scope, c, c.CandidateDigest, "other"); e == nil {
		t.Error("extra trigger accepted for new review")
	}
	if _, e = service.SaveTaskBuilderCoordinatorCandidateV1(ctx, scope, beforeReview, beforeReview.SaveReviewDigest); e == nil {
		t.Error("extra trigger ran during separately authorized save")
	}
	if after, e := os.ReadFile(path); e != nil || !bytes.Equal(beforeRaw, after) {
		t.Error("unexpected schema mutated existing DB bytes", e)
	}
	read, e := service.ReadWorkflowBuilderVersion(ctx, w, old.ID, 1)
	if e != nil || !reflect.DeepEqual(read, old) {
		t.Error("extra trigger modified unrelated old draft", e)
	}
	for _, suffix := range []string{taskCoordinatorSaveClaimSuffixV1, taskCoordinatorSaveResultSuffixV1} {
		if _, e = os.Lstat(filepath.Join(scope.StateDir, modelSendsDir, taskCoordinatorRecordNameV1(c.Source.AttemptID, suffix))); !os.IsNotExist(e) {
			t.Error("unexpected schema consumed original save proof", e)
		}
	}
}
