// [INPUT]: Original accepted Join receipt, explicit independent target goal and structured checks.
// [OUTPUT]: One reviewed ordinary Task with initial historical data, no execution or new schema.
package app

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type AcceptedJoinTaskDraftV1 struct {
	ReviewOnly              bool                                        `json:"review_only"`
	Authorization           string                                      `json:"authorization"`
	SourceWorkspace         string                                      `json:"source_workspace"`
	SourceStateDir          string                                      `json:"source_state_dir"`
	Source                  BuilderAgentParallelAcceptedHandoffSourceV1 `json:"source"`
	SourceSummaryDigest     string                                      `json:"source_summary_digest"`
	TargetWorkspace         string                                      `json:"target_workspace"`
	TargetStateDir          string                                      `json:"target_state_dir"`
	TargetWorkspaceHash     string                                      `json:"target_workspace_hash"`
	TargetScopeDigest       string                                      `json:"target_scope_digest"`
	TargetConfigFingerprint string                                      `json:"target_config_fingerprint"`
	TaskID                  TaskID                                      `json:"task_id"`
	Definition              TaskDefinition                              `json:"definition"`
	InitialProgress         TaskProgress                                `json:"initial_progress"`
	ReviewedAt              string                                      `json:"reviewed_at"`
	ValidUntil              string                                      `json:"valid_until"`
	ReviewDigest            string                                      `json:"review_digest"`
}
type AcceptedJoinTaskCreateViewV1 struct {
	Status        string     `json:"status"`
	TaskID        TaskID     `json:"task_id"`
	ReviewDigest  string     `json:"review_digest"`
	Revision      uint64     `json:"revision,omitempty"`
	State         string     `json:"state,omitempty"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	Authorization string     `json:"authorization"`
}

var acceptedJoinTaskIDV1 = regexp.MustCompile(`^task_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func acceptedJoinDraftDigestV1(d AcceptedJoinTaskDraftV1) (string, error) {
	d.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold.accepted-join-task-draft.v1", d)
}
func acceptedJoinDraftTimeV1(d AcceptedJoinTaskDraftV1, now time.Time, fresh bool) bool {
	r, e := time.Parse(time.RFC3339Nano, d.ReviewedAt)
	u, ue := time.Parse(time.RFC3339Nano, d.ValidUntil)
	if e != nil || ue != nil || r.IsZero() || d.ReviewedAt != r.UTC().Format(time.RFC3339Nano) || d.ValidUntil != u.UTC().Format(time.RFC3339Nano) || !u.Equal(r.Add(5*time.Minute)) {
		return false
	}
	return !fresh || !now.Before(r) && now.Before(u)
}
func acceptedJoinDistinctPathsV1(paths []string, infos []os.FileInfo) bool {
	if len(paths) != len(infos) {
		return false
	}
	for i := range paths {
		for j := 0; j < i; j++ {
			if os.SameFile(infos[i], infos[j]) {
				return false
			}
			for _, pair := range [][2]string{{paths[i], paths[j]}, {paths[j], paths[i]}} {
				rel, e := filepath.Rel(pair[0], pair[1])
				if e != nil || rel == "." || rel != ".." && !strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
					return false
				}
			}
		}
	}
	return true
}
func acceptedJoinTargetScopeV1(source WorkflowScope, target TaskScope) (builderParallelScopeV1, TaskScope, error) {
	var zero builderParallelScopeV1
	source.Config = config.Defaults()
	ss, e := resolveBuilderParallelScopeV1(source)
	if e != nil {
		return zero, target, e
	}
	sw, e := acceptedJoinLiteralDirectoryV1(ss.scope.Workspace)
	if e != nil || !os.SameFile(sw, ss.workspaceInfo) {
		return zero, target, ErrTaskConflict
	}
	sst, e := acceptedJoinLiteralDirectoryV1(ss.scope.StateDir)
	if e != nil || !os.SameFile(sst, ss.stateInfo) {
		return zero, target, ErrTaskConflict
	}
	ts, e := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: target.Workspace, StateDir: target.StateDir, Config: target.Config})
	if e != nil {
		return zero, target, e
	}
	w, e := acceptedJoinLiteralDirectoryV1(ts.scope.Workspace)
	if e != nil || !os.SameFile(w, ts.workspaceInfo) {
		return zero, target, ErrTaskConflict
	}
	state, e := acceptedJoinLiteralDirectoryV1(ts.scope.StateDir)
	if e != nil || !os.SameFile(state, ts.stateInfo) || !detachedObservationDirectoryInfo(state) {
		return zero, target, ErrTaskConflict
	}
	if !acceptedJoinDistinctPathsV1([]string{ss.scope.Workspace, ss.scope.StateDir, ts.scope.Workspace, ts.scope.StateDir}, []os.FileInfo{ss.workspaceInfo, ss.stateInfo, ts.workspaceInfo, ts.stateInfo}) {
		return zero, target, ErrTaskConflict
	}
	locked, h, e := target.resolve()
	if e != nil || locked.Workspace != ts.scope.Workspace || locked.StateDir != ts.scope.StateDir || h != ts.hash {
		return zero, target, ErrTaskConflict
	}
	return ts, locked, nil
}
func acceptedJoinInitialTaskV1(hash string, definition TaskDefinition, summary string, at time.Time, id TaskID) (Task, error) {
	if definition.IssueSource != nil || len(definition.Criteria) == 0 {
		return Task{}, ErrTaskConflict
	}
	for _, c := range definition.Criteria {
		if !c.Required || len(c.Checks) == 0 {
			return Task{}, ErrTaskConflict
		}
	}
	current, e := task.New(hash, definition, at)
	if e != nil {
		return Task{}, e
	}
	if id != "" {
		if !acceptedJoinTaskIDV1.MatchString(string(id)) {
			return Task{}, ErrTaskConflict
		}
		current.ID = id
	}
	if e = current.RecordProgress(TaskProgress{Summary: summary, Remaining: slices.Clone(current.Definition.Acceptance)}); e != nil || current.Progress.Summary != summary || !slices.Equal(current.Progress.Remaining, current.Definition.Acceptance) {
		return Task{}, ErrTaskConflict
	}
	return current, nil
}
func acceptedJoinChecksV1(current Task, cfg config.Config) error {
	acceptance, found, e := current.Definition.Contract()
	if e != nil || !found {
		return ErrTaskConflict
	}
	available := map[string]bool{}
	for i, c := range cfg.Verification.Commands {
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("verification-%d", i+1)
		}
		available[id] = true
	}
	for _, id := range acceptance.RequiredCheckIDs() {
		if !available[id] {
			return ErrTaskConflict
		}
	}
	return nil
}

func (service Service) prepareAcceptedJoinTaskDraftV1(ctx context.Context, source WorkflowScope, target TaskScope, launch, decisionHead string, definition TaskDefinition, prior *AcceptedJoinTaskDraftV1, fresh bool) (out AcceptedJoinTaskDraftV1, s builderParallelScopeV1, locked TaskScope, err error) {
	if ctx == nil || ctx.Err() != nil {
		return out, s, locked, ErrTaskConflict
	}
	handoff, e := service.ReadAcceptedBuilderParallelJoinHandoffV1(ctx, source, launch, decisionHead)
	if e != nil {
		return out, s, locked, e
	}
	s, locked, e = acceptedJoinTargetScopeV1(source, target)
	if e != nil {
		return out, s, locked, e
	}
	now := time.Now().UTC()
	reviewed, until := now, now.Add(5*time.Minute)
	id := TaskID("")
	if prior != nil {
		if !acceptedJoinDraftTimeV1(*prior, now, fresh) || !acceptedJoinTaskIDV1.MatchString(string(prior.TaskID)) {
			return out, s, locked, ErrTaskConflict
		}
		reviewed, _ = time.Parse(time.RFC3339Nano, prior.ReviewedAt)
		until, _ = time.Parse(time.RFC3339Nano, prior.ValidUntil)
		id = prior.TaskID
	}
	current, e := acceptedJoinInitialTaskV1(s.hash, definition, handoff.TaskProgressSummary, now, id)
	if e != nil {
		return out, s, locked, e
	}
	fingerprint := ""
	if fresh {
		if e = config.Validate(locked.Config); e != nil {
			return out, s, locked, e
		}
		if e = acceptedJoinChecksV1(current, locked.Config); e != nil {
			return out, s, locked, e
		}
		fingerprint = locked.Config.Fingerprint()
	} else if prior != nil {
		fingerprint = prior.TargetConfigFingerprint
	} // historical cold read never parses current provider/check config.
	out = AcceptedJoinTaskDraftV1{ReviewOnly: true, Authorization: "none", SourceWorkspace: source.Workspace, SourceStateDir: source.StateDir, Source: handoff.Source, SourceSummaryDigest: handoff.SummaryDigest, TargetWorkspace: s.scope.Workspace, TargetStateDir: s.scope.StateDir, TargetWorkspaceHash: s.hash, TargetScopeDigest: s.digest, TargetConfigFingerprint: fingerprint, TaskID: current.ID, Definition: current.Definition, InitialProgress: current.Progress, ReviewedAt: reviewed.Format(time.RFC3339Nano), ValidUntil: until.Format(time.RFC3339Nano)}
	out.ReviewDigest, e = acceptedJoinDraftDigestV1(out)
	if e != nil || !contract.ValidEvidenceDigest(fingerprint) || !s.unchanged() || ctx.Err() != nil {
		return AcceptedJoinTaskDraftV1{}, s, locked, ErrTaskConflict
	}
	return out, s, locked, nil
}

func (service Service) PreviewAcceptedJoinTaskV1(ctx context.Context, source WorkflowScope, target TaskScope, launch, decisionHead string, definition TaskDefinition) (AcceptedJoinTaskDraftV1, error) {
	d, _, _, e := service.prepareAcceptedJoinTaskDraftV1(ctx, source, target, launch, decisionHead, definition, nil, true)
	return d, e
}
func ReadAcceptedJoinTaskDraftFileV1(path, expected string) (AcceptedJoinTaskDraftV1, error) {
	return readBuilderParallelReviewFileV1(path, expected, 128*1024, func(d AcceptedJoinTaskDraftV1) string { return d.ReviewDigest })
}
func acceptedJoinUnconfirmedV1(d AcceptedJoinTaskDraftV1) AcceptedJoinTaskCreateViewV1 {
	return AcceptedJoinTaskCreateViewV1{Status: "unconfirmed", TaskID: d.TaskID, ReviewDigest: d.ReviewDigest, Authorization: "none"}
}
func acceptedJoinTaskDraftExactV1(a, b AcceptedJoinTaskDraftV1, expected string) bool {
	return expected != "" && expected == a.ReviewDigest && a.ReviewOnly && a.Authorization == "none" && reflect.DeepEqual(a, b)
}

// This is one INSERT of the normal Task, not a pre-dispatch claim. A missing
// record after an uncertain response does not prove an attempted INSERT never
// occurred. Never automatically retry or issue a new preview to cover unknown.
func (service Service) CreateAcceptedJoinTaskV1(ctx context.Context, source WorkflowScope, target TaskScope, draft AcceptedJoinTaskDraftV1, expected string) (out AcceptedJoinTaskCreateViewV1, retErr error) {
	out = acceptedJoinUnconfirmedV1(draft)
	if ctx == nil || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	start := time.Now().UTC()
	fresh, s, locked, e := service.prepareAcceptedJoinTaskDraftV1(ctx, source, target, draft.Source.LaunchID, draft.Source.DecisionHeadHash, draft.Definition, &draft, true)
	if e != nil || !acceptedJoinTaskDraftExactV1(fresh, draft, expected) {
		return out, ErrTaskConflict
	}
	if e = rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir); e != nil {
		return out, e
	}
	anchor, e := openAcceptedJoinTaskStoreV1(s, true)
	if e != nil {
		return out, e
	}
	defer anchor.close()
	lease, lockInfo, e := anchor.acquire()
	if e != nil {
		return out, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = acceptedJoinUnconfirmedV1(draft)
			retErr = errors.Join(retErr, e)
		}
	}()
	if e = rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir); e != nil {
		return out, e
	}
	check := func() error {
		now := time.Now().UTC()
		if now.Before(start) || !acceptedJoinDraftTimeV1(draft, now, true) || !anchor.fileCurrent("run.lock", lockInfo) || !anchor.noDBSidecars() || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil || ctx.Err() != nil {
			return ErrTaskConflict
		}
		start = now
		again, current, _, e := service.prepareAcceptedJoinTaskDraftV1(ctx, source, locked, draft.Source.LaunchID, draft.Source.DecisionHeadHash, draft.Definition, &draft, true)
		if e != nil || current.digest != s.digest || !acceptedJoinTaskDraftExactV1(again, draft, expected) || !anchor.current() {
			return ErrTaskConflict
		}
		return nil
	}
	if e = check(); e != nil {
		return out, e
	}
	dbinfo, e := anchor.privateFile("tasks.db", true)
	if e != nil {
		return out, e
	}
	path := locked.databasePath(s.hash)
	store, e := tasksqlite.Open(ctx, path, false)
	if e != nil {
		return out, e
	}
	closed := false
	defer func() {
		if !closed {
			if e := store.Close(); e != nil {
				out = acceptedJoinUnconfirmedV1(draft)
				retErr = errors.Join(retErr, e)
			}
		}
	}()
	if !anchor.fileCurrent("tasks.db", dbinfo) {
		return out, ErrTaskConflict
	}
	if _, _, e = store.Read(ctx, draft.TaskID); !errors.Is(e, sql.ErrNoRows) {
		return out, ErrTaskConflict
	}
	if e = check(); e != nil || !anchor.fileCurrent("tasks.db", dbinfo) {
		return out, ErrTaskConflict
	}
	now := time.Now().UTC()
	if now.Before(start) || !acceptedJoinDraftTimeV1(draft, now, true) || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	current, e := acceptedJoinInitialTaskV1(s.hash, draft.Definition, draft.InitialProgress.Summary, now, draft.TaskID)
	if e != nil || !reflect.DeepEqual(current.Definition, draft.Definition) || !reflect.DeepEqual(current.Progress, draft.InitialProgress) {
		return out, ErrTaskConflict
	}
	// The only ordinary Task mutation is this INSERT under its existing lease.
	if e = store.Create(ctx, current); e != nil {
		return out, e
	}
	e = store.Close()
	closed = true
	if e != nil {
		return out, e
	}
	if !anchor.fileCurrent("tasks.db", dbinfo) || !anchor.noDBSidecars() {
		return out, ErrTaskConflict
	}
	coldctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer cancel()
	cold, assign, e := tasksqlite.ReadColdTask(coldctx, path, draft.TaskID)
	if e != nil || len(assign) != 0 || !reflect.DeepEqual(current, cold) || !anchor.fileCurrent("tasks.db", dbinfo) || !anchor.fileCurrent("run.lock", lockInfo) || !anchor.noDBSidecars() {
		return out, ErrTaskConflict
	}
	out.Status = "created"
	out.Revision, out.State, out.CreatedAt = cold.Revision, string(cold.State), &cold.CreatedAt
	return out, nil
}

// Read the original selected ID even after review expiry, without configuration
// loading, lock creation, model calls or writing. Ordinary later progress can
// overwrite its initial summary; report current ID/definition only then.
func (service Service) ReadAcceptedJoinTaskV1(ctx context.Context, source WorkflowScope, target TaskScope, draft AcceptedJoinTaskDraftV1, expected string) (out AcceptedJoinTaskCreateViewV1, err error) {
	out = acceptedJoinUnconfirmedV1(draft)
	if ctx == nil || ctx.Err() != nil {
		return out, ErrTaskConflict
	}
	target.Config = config.Defaults()
	fresh, s, locked, e := service.prepareAcceptedJoinTaskDraftV1(ctx, source, target, draft.Source.LaunchID, draft.Source.DecisionHeadHash, draft.Definition, &draft, false)
	if e != nil || !acceptedJoinTaskDraftExactV1(fresh, draft, expected) {
		return out, ErrTaskConflict
	}
	anchor, e := openAcceptedJoinTaskStoreV1(s, false)
	if e != nil {
		return out, nil
	}
	defer anchor.close()
	dbinfo, e := anchor.privateFile("tasks.db", false)
	if e != nil || !anchor.noDBSidecars() {
		return out, nil
	}
	current, assign, e := tasksqlite.ReadColdTask(ctx, locked.databasePath(s.hash), draft.TaskID)
	if e != nil || current.ID != draft.TaskID || current.WorkspaceHash != s.hash || !reflect.DeepEqual(current.Definition, draft.Definition) || current.CreatedAt.Location() != time.UTC || !acceptedJoinDraftTimeV1(draft, current.CreatedAt, true) || !anchor.fileCurrent("tasks.db", dbinfo) || !anchor.noDBSidecars() || ctx.Err() != nil {
		return out, nil
	}
	if current.Revision == 1 {
		if current.State != task.Active || current.WorkflowBinding != nil || current.Completion != nil || len(assign) != 0 || !reflect.DeepEqual(current.Progress, draft.InitialProgress) {
			return out, nil
		}
		out.Status = "recorded_initial"
	} else if current.Revision > 1 {
		out.Status = "present_current_only"
	} else {
		return out, nil
	}
	out.Revision, out.State, out.CreatedAt = current.Revision, string(current.State), &current.CreatedAt
	return out, nil
}
