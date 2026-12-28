package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"
	"unicode/utf8"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const completedGoalFollowupCreateTTL = 5 * time.Minute
const completedGoalFollowupCreationReceiptLimit = 16 * 1024

// CompletedGoalFollowupCreateDecisionV1 independently confirms creation only.
type CompletedGoalFollowupCreateDecisionV1 struct {
	DraftDigest string    `json:"draft_digest"`
	AcceptedAt  time.Time `json:"accepted_at"`
	Reason      string    `json:"reason"`
	AllowCreate bool      `json:"allow_create"`
}

// CompletedGoalFollowupCreationViewV1 reports an original creation observation,
// not a continuing grant, an execution budget or present acceptance.
type CompletedGoalFollowupCreationViewV1 struct {
	Status                     string     `json:"status"`
	Authorization              string     `json:"authorization"`
	DraftDigest                string     `json:"draft_digest"`
	DecisionDigest             string     `json:"decision_digest"`
	CreationReceiptDigest      string     `json:"creation_receipt_digest,omitempty"`
	SourceParentTaskID         TaskID     `json:"source_parent_task_id"`
	SourceResultRevision       uint64     `json:"source_result_revision"`
	SourceReviewDigest         string     `json:"source_review_digest"`
	SourceDecisionDigest       string     `json:"source_decision_digest"`
	SourceAcceptanceDigest     string     `json:"source_acceptance_digest"`
	WorkspaceHash              string     `json:"workspace_hash"`
	ScopeDigest                string     `json:"scope_digest"`
	ReviewedConfigFingerprint  string     `json:"reviewed_config_fingerprint"`
	ProposedMaxModelRequests   uint64     `json:"proposed_max_model_requests"`
	ProposedTotalModelRequests uint64     `json:"proposed_total_model_requests"`
	TaskID                     TaskID     `json:"task_id,omitempty"`
	TaskRevision               uint64     `json:"task_revision,omitempty"`
	TaskState                  string     `json:"task_state,omitempty"`
	CreatedAt                  *time.Time `json:"created_at,omitempty"`
}

type completedGoalFollowupCreationReceiptV1 struct {
	Version                    int       `json:"version"`
	DraftDigest                string    `json:"draft_digest"`
	DecisionDigest             string    `json:"decision_digest"`
	AcceptedAt                 time.Time `json:"accepted_at"`
	SourceParentTaskID         TaskID    `json:"source_parent_task_id"`
	SourceResultRevision       uint64    `json:"source_result_revision"`
	SourceReviewDigest         string    `json:"source_review_digest"`
	SourceDecisionDigest       string    `json:"source_decision_digest"`
	SourceAcceptanceDigest     string    `json:"source_acceptance_digest"`
	SelectedCriteria           []string  `json:"selected_criteria"`
	ScopeDigest                string    `json:"scope_digest"`
	WorkspaceHash              string    `json:"workspace_hash"`
	ReviewedConfigFingerprint  string    `json:"reviewed_config_fingerprint"`
	ProposedMaxModelRequests   uint64    `json:"proposed_max_model_requests"`
	ProposedTotalModelRequests uint64    `json:"proposed_total_model_requests"`
	TaskID                     TaskID    `json:"task_id"`
	CreatedAt                  time.Time `json:"created_at"`
	DefinitionDigest           string    `json:"definition_digest"`
	Digest                     string    `json:"digest"`
}

func completedGoalFollowupCreateDecisionDigestV1(d CompletedGoalFollowupCreateDecisionV1) (string, error) {
	if !d.AllowCreate || !contract.ValidEvidenceDigest(d.DraftDigest) || d.AcceptedAt.IsZero() || d.AcceptedAt.Location() != time.UTC ||
		!utf8.ValidString(d.Reason) || strings.TrimSpace(d.Reason) != d.Reason || !taskPlannerTextAllowed(d.Reason) {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold.goal.completed-followup-create-decision.v1", d)
}

func completedGoalFollowupCreateFreshV1(d CompletedGoalFollowupCreateDecisionV1, now time.Time) bool {
	_, e := completedGoalFollowupCreateDecisionDigestV1(d)
	return e == nil && !now.Before(d.AcceptedAt) && now.Before(d.AcceptedAt.Add(completedGoalFollowupCreateTTL))
}

func completedGoalFollowupCreationInputV1(d CompletedGoalFollowupDraftV1) (CompletedGoalFollowupQueryV1, TaskDefinition, error) {
	var q CompletedGoalFollowupQueryV1
	var zero TaskDefinition
	if d.Version != 1 || !d.ReviewOnly || d.Status != "drafted" || !taskDeliverySelectionTaskID.MatchString(string(d.SourceParentTaskID)) ||
		!contract.ValidEvidenceDigest(d.ScopeDigest) || !contract.ValidEvidenceDigest(d.WorkspaceHash) || !contract.ValidEvidenceDigest(d.CurrentConfigFingerprint) ||
		!contract.ValidEvidenceDigest(d.SourceAcceptanceDigest) || !contract.ValidEvidenceDigest(d.Digest) || d.CandidateAcceptance.Validate() != nil ||
		len(d.Items) == 0 || len(d.Items) > GoalAggregateMaxChildrenV1 || len(d.Items) != len(d.CandidateAcceptance.Criteria) {
		return q, zero, ErrTaskConflict
	}
	unsigned := d
	unsigned.Digest = ""
	actual, e := canonicaljson.Fingerprint("yifold.goal.completed-followup-draft.v1", unsigned)
	if e != nil || actual != d.Digest {
		return q, zero, ErrTaskConflict
	}
	q = CompletedGoalFollowupQueryV1{SourceParentTaskID: d.SourceParentTaskID, ResultRevision: d.SourceResultRevision, ReviewDigest: d.SourceReviewDigest, DecisionDigest: d.SourceDecisionDigest,
		Purpose: d.Purpose, ProposedMaxModelRequests: d.ProposedMaxModelRequests, ProposedTotalModelRequests: d.ProposedTotalModelRequests}
	def := TaskDefinition{Goal: d.CandidateGoal, Criteria: contract.CloneAcceptanceCriteria(d.CandidateAcceptance.Criteria), AcceptanceDigest: d.CandidateAcceptance.Digest}
	for i, item := range d.Items {
		if len(item.MissingChecks) != 0 || item.ProposedMaxModelRequests != d.ProposedMaxModelRequests || !item.Criterion.Required ||
			!reflect.DeepEqual(item.Criterion, def.Criteria[i]) {
			return q, zero, ErrTaskConflict
		}
		q.CriterionIDs = append(q.CriterionIDs, item.Criterion.ID)
		def.Acceptance = append(def.Acceptance, item.Criterion.Statement)
	}
	if !completedGoalFollowupQueryValidV1(q) || d.CandidateGoal != "独立复核已验收标准（新的工作范围）："+q.Purpose {
		return q, zero, ErrTaskConflict
	}
	return q, def, nil
}

// ReadCompletedGoalFollowupDraftFileV1 reads a bounded typed original reviewed
// draft only. Its digest is identity, and creation still needs a new decision.
func ReadCompletedGoalFollowupDraftFileV1(path, expected string) (CompletedGoalFollowupDraftV1, error) {
	var zero CompletedGoalFollowupDraftV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, ErrTaskConflict
	}
	parent := filepath.Dir(path)
	info, e := acceptedJoinLiteralDirectoryV1(parent)
	if e != nil {
		return zero, e
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return zero, e
	}
	defer root.Close()
	opened, e := root.Stat(".")
	if e != nil || !os.SameFile(info, opened) || !acceptedJoinLiteralNameV1(root, filepath.Base(path)) {
		return zero, ErrTaskConflict
	}
	d, e := readBuilderParallelReviewFileV1(path, expected, 128*1024, func(v CompletedGoalFollowupDraftV1) string { return v.Digest })
	if e != nil {
		return zero, e
	}
	if _, _, e = completedGoalFollowupCreationInputV1(d); e != nil {
		return zero, e
	}
	if !acceptedJoinLiteralNameV1(root, filepath.Base(path)) || !reviewedSkillSameDirectory(parent, info) {
		return zero, ErrTaskConflict
	}
	return d, nil
}

func completedGoalFollowupReceiptV1(d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1, id TaskID, created time.Time) (completedGoalFollowupCreationReceiptV1, error) {
	var zero completedGoalFollowupCreationReceiptV1
	q, def, e := completedGoalFollowupCreationInputV1(d)
	digest, de := completedGoalFollowupCreateDecisionDigestV1(decision)
	if e != nil || de != nil || decision.DraftDigest != d.Digest || !taskDeliverySelectionTaskID.MatchString(string(id)) || id == d.SourceParentTaskID || created.Location() != time.UTC ||
		!completedGoalFollowupCreateFreshV1(decision, created) {
		return zero, ErrTaskConflict
	}
	for _, item := range d.Items {
		if item.Source.TaskID == id {
			return zero, ErrTaskConflict
		}
	}
	dd, e := canonicaljson.Fingerprint("yifold.goal.completed-followup-definition.v1", def)
	if e != nil {
		return zero, e
	}
	r := completedGoalFollowupCreationReceiptV1{Version: 1, DraftDigest: d.Digest, DecisionDigest: digest, AcceptedAt: decision.AcceptedAt,
		SourceParentTaskID: d.SourceParentTaskID, SourceResultRevision: d.SourceResultRevision, SourceReviewDigest: d.SourceReviewDigest, SourceDecisionDigest: d.SourceDecisionDigest,
		SourceAcceptanceDigest: d.SourceAcceptanceDigest, SelectedCriteria: append([]string(nil), q.CriterionIDs...), ScopeDigest: d.ScopeDigest, WorkspaceHash: d.WorkspaceHash,
		ReviewedConfigFingerprint: d.CurrentConfigFingerprint, ProposedMaxModelRequests: d.ProposedMaxModelRequests, ProposedTotalModelRequests: d.ProposedTotalModelRequests,
		TaskID: id, CreatedAt: created, DefinitionDigest: dd}
	r.Digest, e = canonicaljson.Fingerprint("yifold.goal.completed-followup-creation.v1", r)
	return r, e
}

func completedGoalFollowupCreationView(d CompletedGoalFollowupDraftV1, decision string) CompletedGoalFollowupCreationViewV1 {
	return CompletedGoalFollowupCreationViewV1{Status: "unconfirmed", Authorization: "none", DraftDigest: d.Digest, DecisionDigest: decision,
		SourceParentTaskID: d.SourceParentTaskID, SourceResultRevision: d.SourceResultRevision, SourceReviewDigest: d.SourceReviewDigest, SourceDecisionDigest: d.SourceDecisionDigest,
		SourceAcceptanceDigest: d.SourceAcceptanceDigest, WorkspaceHash: d.WorkspaceHash, ScopeDigest: d.ScopeDigest, ReviewedConfigFingerprint: d.CurrentConfigFingerprint,
		ProposedMaxModelRequests: d.ProposedMaxModelRequests, ProposedTotalModelRequests: d.ProposedTotalModelRequests}
}

type completedGoalFollowupAnchorV1 struct {
	scope                TaskScope
	hash, physical, slot string
	control              RuntimeHostControlScope
	storage              *acceptedJoinTaskStoreAnchorV1
	db, lease            os.FileInfo
}

func openCompletedGoalFollowupAnchorV1(input TaskScope, d CompletedGoalFollowupDraftV1) (completedGoalFollowupAnchorV1, error) {
	var zero completedGoalFollowupAnchorV1
	scope, control, physical, e := goalContinuationScopeV1(input)
	if e != nil || physical != d.ScopeDigest {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	_, hash, e := scope.resolve()
	if e != nil || hash != d.WorkspaceHash {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	s, e := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
	if e != nil || s.hash != hash || !os.SameFile(s.workspaceInfo, hostctrl.WorkspaceIdentity(control)) || !os.SameFile(s.stateInfo, hostctrl.StateIdentity(control)) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	a, e := openAcceptedJoinTaskStoreV1(s, false)
	if e != nil {
		return zero, e
	}
	fail := func(e error) (completedGoalFollowupAnchorV1, error) {
		a.close()
		return zero, errors.Join(ErrTaskConflict, e)
	}
	db, e := a.privateFile("tasks.db", false)
	if e != nil || !a.noDBSidecars() {
		return fail(e)
	}
	lease, e := a.privateFile("run.lock", false)
	if e != nil {
		return fail(e)
	}
	if !a.fileCurrent("tasks.db", db) || !a.fileCurrent("run.lock", lease) {
		return fail(nil)
	}
	return completedGoalFollowupAnchorV1{scope: scope, hash: hash, physical: physical, slot: "goal-followup-create-" + strings.TrimPrefix(d.Digest, "sha256:") + ".v1", control: control, storage: a, db: db, lease: lease}, nil
}

func (a completedGoalFollowupAnchorV1) current() bool {
	live, e := goalContinuationPhysicalScopeV1(a.control)
	return e == nil && live == a.physical && a.storage.current() && a.storage.fileCurrent("tasks.db", a.db) && a.storage.fileCurrent("run.lock", a.lease) && a.storage.noDBSidecars()
}

func (a completedGoalFollowupAnchorV1) readReceipt(d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1) (completedGoalFollowupCreationReceiptV1, []byte, os.FileInfo, error) {
	var r completedGoalFollowupCreationReceiptV1
	if !a.current() {
		return r, nil, nil, ErrTaskConflict
	}
	info, e := a.storage.privateFile(a.slot, false)
	if e != nil {
		return r, nil, nil, e
	}
	raw, e := hostctrl.ReadReceipt(a.storage.leaf(), a.slot, completedGoalFollowupCreationReceiptLimit)
	if e != nil || len(raw) == 0 || !utf8.Valid(raw) || json.Unmarshal(raw, &r) != nil {
		return completedGoalFollowupCreationReceiptV1{}, nil, nil, errors.Join(ErrTaskConflict, e)
	}
	body, e := canonicaljson.Marshal(r)
	want, we := completedGoalFollowupReceiptV1(d, decision, r.TaskID, r.CreatedAt)
	if e != nil || we != nil || !bytes.Equal(body, raw) || !reflect.DeepEqual(want, r) || !a.storage.fileCurrent(a.slot, info) || !a.current() {
		return completedGoalFollowupCreationReceiptV1{}, nil, nil, ErrTaskConflict
	}
	return r, raw, info, nil
}

func (a completedGoalFollowupAnchorV1) sameReceipt(d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1, r completedGoalFollowupCreationReceiptV1, raw []byte, info os.FileInfo) bool {
	got, body, now, e := a.readReceipt(d, decision)
	return e == nil && os.SameFile(info, now) && bytes.Equal(raw, body) && reflect.DeepEqual(got, r)
}

func (a completedGoalFollowupAnchorV1) sourceParent(ctx context.Context, d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1) (Task, error) {
	var zero Task
	if !a.current() {
		return zero, ErrTaskConflict
	}
	row, assign, e := tasksqlite.ReadColdTask(ctx, a.scope.databasePath(a.hash), d.SourceParentTaskID)
	r := row.GoalAggregateAcceptance
	if e != nil || len(assign) != 0 || row.ID != d.SourceParentTaskID || row.Revision != d.SourceResultRevision || row.WorkspaceHash != a.hash || r == nil ||
		r.ReviewDigest != d.SourceReviewDigest || r.DecisionDigest != d.SourceDecisionDigest || r.ParentAcceptanceDigest != d.SourceAcceptanceDigest ||
		!decision.AcceptedAt.After(r.AcceptedAt) || !a.current() {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return row, nil
}

// historicalDraft verifies the recorded configuration fingerprint only as a
// historical identity; it never loads current provider/check configuration.
func (service Service) completedGoalFollowupHistoricalDraftV1(ctx context.Context, a completedGoalFollowupAnchorV1, d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1) (Task, error) {
	var zero Task
	q, _, e := completedGoalFollowupCreationInputV1(d)
	if e != nil {
		return zero, e
	}
	parent, e := a.sourceParent(ctx, d, decision)
	if e != nil {
		return zero, e
	}
	prior, e := task.GoalAggregatePriorTaskV1(parent)
	if e != nil {
		return zero, e
	}
	r, e := service.ReadGoalAggregateAcceptanceV1(ctx, a.scope, d.SourceParentTaskID, d.SourceResultRevision, d.SourceReviewDigest, d.SourceDecisionDigest)
	if e != nil || r.Review.WorkspaceHash != a.hash || r.Review.ScopeDigest != a.physical {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	pd, e := task.GoalAggregateTaskDigestV1(prior)
	if e != nil || r.Review.ParentTaskDigest != pd {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	frozen, found, e := prior.Definition.Contract()
	if e != nil || !found {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	known := map[string]bool{}
	for _, criterion := range d.CandidateAcceptance.Criteria {
		for _, id := range criterion.Checks {
			known[id] = true
		}
	}
	projected, e := projectCompletedGoalFollowupDraftV1(q, frozen, r, d.CurrentConfigFingerprint, known)
	if e != nil || !reflect.DeepEqual(projected, d) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	latest, e := a.sourceParent(ctx, d, decision)
	if e != nil || !reflect.DeepEqual(latest, parent) {
		return zero, errors.Join(ErrTaskConflict, e)
	}
	return parent, nil
}

func completedGoalFollowupTaskMatchesV1(row Task, assignments int, def TaskDefinition, r completedGoalFollowupCreationReceiptV1) bool {
	if row.ID != r.TaskID || row.WorkspaceHash != r.WorkspaceHash || !row.CreatedAt.Equal(r.CreatedAt) || !reflect.DeepEqual(row.Definition, def) || row.Revision == 0 {
		return false
	}
	dg, e := canonicaljson.Fingerprint("yifold.goal.completed-followup-definition.v1", row.Definition)
	if e != nil || dg != r.DefinitionDigest {
		return false
	}
	if row.Revision == 1 {
		return assignments == 0 && task.ValidateGoalAggregateParentV1(row) == nil
	}
	return row.SchemaVersion == task.SchemaVersion
}

// CreateReviewedCompletedGoalFollowupV1 reserves the exact reviewed draft once
// and creates one ordinary unstarted Task using a separately explicit decision.
// Reservation and SQLite INSERT are not a single transaction. Any uncertainty
// after reservation stops and is recoverable only through the original cold read.
func (service Service) CreateReviewedCompletedGoalFollowupV1(ctx context.Context, input TaskScope, d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1) (out CompletedGoalFollowupCreationViewV1, retErr error) {
	q, def, e := completedGoalFollowupCreationInputV1(d)
	digest, de := completedGoalFollowupCreateDecisionDigestV1(decision)
	unknown := completedGoalFollowupCreationView(d, digest)
	out = unknown
	start := time.Now().UTC()
	if ctx == nil || ctx.Err() != nil || e != nil || de != nil || decision.DraftDigest != d.Digest || !completedGoalFollowupCreateFreshV1(decision, start) {
		return out, ErrTaskConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(input.StateDir); e != nil {
		return out, e
	}
	fresh, e := service.ReviewCompletedGoalFollowupDraftV1(ctx, input, q)
	if e != nil || !reflect.DeepEqual(fresh, d) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	a, e := openCompletedGoalFollowupAnchorV1(input, d)
	if e != nil {
		return out, e
	}
	defer a.storage.close()
	held, e := lock.AcquireExistingPinned(workspaceLockPath(a.scope.StateDir, a.hash), a.lease)
	if e != nil {
		return out, e
	}
	reserved := unknown
	defer func() {
		if e := held.Release(); e != nil {
			out = reserved
			retErr = errors.Join(retErr, e)
		}
	}()
	sample := func() bool {
		now := time.Now().UTC()
		ok := !now.Before(start) && completedGoalFollowupCreateFreshV1(decision, now) && ctx.Err() == nil
		start = now
		return ok
	}
	var original Task
	check := func() error {
		if !sample() || !a.current() || rejectResidentMiniMaxReservedMutationV1(a.scope.StateDir) != nil {
			return ErrTaskConflict
		}
		fresh, e := service.ReviewCompletedGoalFollowupDraftV1(ctx, a.scope, q)
		if e != nil || !reflect.DeepEqual(fresh, d) {
			return errors.Join(ErrTaskConflict, e)
		}
		parent, e := a.sourceParent(ctx, d, decision)
		if e != nil || !sample() || !a.current() {
			return errors.Join(ErrTaskConflict, e)
		}
		if original.ID == "" {
			original = parent
		} else if !reflect.DeepEqual(original, parent) {
			return ErrTaskConflict
		}
		return nil
	}
	if e = check(); e != nil {
		return out, e
	}
	if _, e = a.storage.leaf().Lstat(a.slot); !errors.Is(e, os.ErrNotExist) || !a.current() {
		return out, ErrTaskConflict
	}
	now := time.Now().UTC()
	if now.Before(start) || !completedGoalFollowupCreateFreshV1(decision, now) {
		return out, ErrTaskConflict
	}
	current, e := task.New(a.hash, def, now)
	if e != nil || !reflect.DeepEqual(current.Definition, def) || task.ValidateGoalAggregateParentV1(current) != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	rec, e := completedGoalFollowupReceiptV1(d, decision, current.ID, current.CreatedAt)
	if e != nil {
		return out, e
	}
	raw, e := canonicaljson.Marshal(rec)
	if e != nil || len(raw) > completedGoalFollowupCreationReceiptLimit || !sample() || !a.current() {
		return out, errors.Join(ErrTaskConflict, e)
	}
	// No replay after any actual reservation publication (even without a confirmed row).
	writeErr := writeResidentReceipt(a.storage.leaf(), a.slot, raw)
	got, body, info, readErr := a.readReceipt(d, decision)
	if readErr != nil || !bytes.Equal(body, raw) || !reflect.DeepEqual(got, rec) {
		return out, errors.Join(ErrTaskConflict, writeErr, readErr)
	}
	reserved.Status = "reserved"
	reserved.TaskID = rec.TaskID
	reserved.CreationReceiptDigest = rec.Digest
	created := rec.CreatedAt
	reserved.CreatedAt = &created
	out = reserved
	if writeErr != nil {
		return out, writeErr
	}
	store, e := tasksqlite.OpenExistingPinned(ctx, a.scope.databasePath(a.hash), a.db)
	if e != nil {
		return out, e
	}
	closed := false
	defer func() {
		if !closed {
			if e := store.Close(); e != nil {
				out = reserved
				retErr = errors.Join(retErr, e)
			}
		}
	}()
	if e = check(); e != nil || !a.sameReceipt(d, decision, rec, raw, info) || !sample() {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if e = store.CreateExistingGoalFollowupV1(ctx, current, original, decision.AcceptedAt, decision.AcceptedAt.Add(completedGoalFollowupCreateTTL)); e != nil {
		return out, e
	}
	e = store.Close()
	closed = true
	if e != nil {
		return out, e
	}
	persisted, assign, e := tasksqlite.ReadColdTask(ctx, a.scope.databasePath(a.hash), current.ID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(persisted, current) || !a.sameReceipt(d, decision, rec, raw, info) || !a.current() || ctx.Err() != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	parent, e := service.completedGoalFollowupHistoricalDraftV1(ctx, a, d, decision)
	if e != nil || !reflect.DeepEqual(parent, original) || !a.sameReceipt(d, decision, rec, raw, info) {
		return out, errors.Join(ErrTaskConflict, e)
	}
	last, assigned, e := tasksqlite.ReadColdTask(ctx, a.scope.databasePath(a.hash), current.ID)
	if e != nil || len(assigned) != 0 || !reflect.DeepEqual(last, current) || !a.current() || ctx.Err() != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	out.Status = "created"
	out.TaskRevision = 1
	out.TaskState = string(task.Active)
	return out, nil
}

// ReadCompletedGoalFollowupCreationV1 is the exact original-identity recovery
// path. It does not reuse the creation window or load current configuration.
func (service Service) ReadCompletedGoalFollowupCreationV1(ctx context.Context, input TaskScope, d CompletedGoalFollowupDraftV1, decision CompletedGoalFollowupCreateDecisionV1) (CompletedGoalFollowupCreationViewV1, error) {
	_, def, e := completedGoalFollowupCreationInputV1(d)
	digest, de := completedGoalFollowupCreateDecisionDigestV1(decision)
	out := completedGoalFollowupCreationView(d, digest)
	if ctx == nil || ctx.Err() != nil || e != nil || de != nil || decision.DraftDigest != d.Digest {
		return out, ErrTaskConflict
	}
	input.Config = config.Defaults()
	a, e := openCompletedGoalFollowupAnchorV1(input, d)
	if e != nil {
		return out, e
	}
	defer a.storage.close()
	parent, e := service.completedGoalFollowupHistoricalDraftV1(ctx, a, d, decision)
	if e != nil {
		return out, e
	}
	rec, raw, info, e := a.readReceipt(d, decision)
	if errors.Is(e, os.ErrNotExist) && a.current() {
		return out, nil
	}
	if e != nil {
		return out, e
	}
	reserved := out
	reserved.Status = "reserved"
	reserved.TaskID = rec.TaskID
	reserved.CreatedAt = &rec.CreatedAt
	reserved.CreationReceiptDigest = rec.Digest
	next, assign, readErr := tasksqlite.ReadColdTask(ctx, a.scope.databasePath(a.hash), rec.TaskID)
	again, e := service.completedGoalFollowupHistoricalDraftV1(ctx, a, d, decision)
	if e != nil || !reflect.DeepEqual(parent, again) || !a.sameReceipt(d, decision, rec, raw, info) || ctx.Err() != nil {
		return out, errors.Join(ErrTaskConflict, e)
	}
	if readErr != nil || !completedGoalFollowupTaskMatchesV1(next, len(assign), def, rec) {
		return reserved, nil
	}
	last, assigned, e := tasksqlite.ReadColdTask(ctx, a.scope.databasePath(a.hash), rec.TaskID)
	if !a.sameReceipt(d, decision, rec, raw, info) || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	if e != nil || !reflect.DeepEqual(next, last) || !reflect.DeepEqual(assign, assigned) {
		return reserved, nil
	}
	reserved.TaskRevision = next.Revision
	if next.Revision == 1 {
		reserved.Status = "recorded_initial"
		reserved.TaskState = string(task.Active)
	} else {
		reserved.Status = "present_current_only"
	}
	return reserved, nil
}
