//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const (
	projectVerificationSingleReviewDomain = "yifold.workflow.offline-project-verification-single.review.v1"
	projectVerificationSingleClaimDomain  = "yifold.workflow.offline-project-verification-single.claim.v1"
	projectVerificationSingleResultDomain = "yifold.workflow.offline-project-verification-single.result.v1"
	projectVerificationSingleSlotDomain   = "yifold.workflow.offline-project-verification-single.slot.v1"
)

type ProjectVerificationSingleRequest struct {
	TaskID      TaskID                         `json:"task_id"`
	Anchor      TaskPlanReviewAnchor           `json:"anchor"`
	LaunchID    string                         `json:"launch_id"`
	Program     ProjectVerificationPairProgram `json:"program"`
	FilePaths   []string                       `json:"file_paths"`
	CriterionID string                         `json:"criterion_id"`
	CheckID     string                         `json:"check_id"`
	LocalBase   string                         `json:"local_base"`
}
type ProjectVerificationSinglePreview struct {
	Version      int                                      `json:"version"`
	Plan         workflow.ProjectVerificationSinglePlanV1 `json:"plan"`
	Anchor       TaskPlanReviewAnchor                     `json:"anchor"`
	Definition   WorkflowDefinitionRef                    `json:"definition"`
	PlanDigest   string                                   `json:"plan_digest"`
	Approval     ProjectVerificationPairAsk               `json:"approval"`
	ReviewDigest string                                   `json:"review_digest"`
	ReviewOnly   bool                                     `json:"review_only"`
	SlotDigest   string                                   `json:"slot_digest"`
}
type ProjectVerificationSingleApproval struct {
	ReviewDigest string `json:"review_digest"`
	PlanDigest   string `json:"plan_digest"`
	Fingerprint  string `json:"fingerprint"`
}
type ProjectVerificationSingleClaim struct {
	Version          int                        `json:"version"`
	Mode             string                     `json:"mode"`
	LaunchID         string                     `json:"launch_id"`
	WorkspaceHash    string                     `json:"workspace_hash"`
	StateScopeHash   string                     `json:"state_scope_hash"`
	PlanDigest       string                     `json:"plan_digest"`
	TaskID           string                     `json:"task_id"`
	TaskRevision     uint64                     `json:"task_revision"`
	AcceptanceDigest string                     `json:"acceptance_digest"`
	CriterionID      string                     `json:"criterion_id"`
	CheckID          string                     `json:"check_id"`
	SlotDigest       string                     `json:"slot_digest"`
	PlanRef          contract.Ref               `json:"plan_ref"`
	Anchor           TaskPlanReviewAnchor       `json:"anchor"`
	Definition       WorkflowDefinitionRef      `json:"definition"`
	Approval         ProjectVerificationPairAsk `json:"approval"`
	ReviewDigest     string                     `json:"review_digest"`
	StartedAt        time.Time                  `json:"started_at"`
}
type ProjectVerificationSingleCommandResult struct {
	Version             int                                        `json:"version"`
	Mode                string                                     `json:"mode"`
	LaunchID            string                                     `json:"launch_id"`
	WorkspaceHash       string                                     `json:"workspace_hash"`
	StateScopeHash      string                                     `json:"state_scope_hash"`
	PlanDigest          string                                     `json:"plan_digest"`
	ClaimDigest         string                                     `json:"claim_digest"`
	CriterionID         string                                     `json:"criterion_id"`
	SlotDigest          string                                     `json:"slot_digest"`
	CommandIndex        int                                        `json:"command_index"`
	CommandID           string                                     `json:"command_id"`
	ApprovalFingerprint string                                     `json:"approval_fingerprint"`
	Receipt             tools.ProjectedProgramPairCommandReceiptV1 `json:"receipt"`
	OutputRef           contract.Ref                               `json:"output_ref"`
}
type ProjectVerificationSingleTerminal struct {
	Version          int          `json:"version"`
	Mode             string       `json:"mode"`
	LaunchID         string       `json:"launch_id"`
	WorkspaceHash    string       `json:"workspace_hash"`
	StateScopeHash   string       `json:"state_scope_hash"`
	PlanDigest       string       `json:"plan_digest"`
	ClaimDigest      string       `json:"claim_digest"`
	ClaimRef         contract.Ref `json:"claim_ref"`
	CriterionID      string       `json:"criterion_id"`
	CheckID          string       `json:"check_id"`
	SlotDigest       string       `json:"slot_digest"`
	ResultRef        contract.Ref `json:"result_ref"`
	StartedAt        time.Time    `json:"started_at"`
	FinishedAt       time.Time    `json:"finished_at"`
	CleanupConfirmed bool         `json:"cleanup_confirmed"`
	State            string       `json:"state"`
	Outcome          string       `json:"outcome"`
}
type ProjectVerificationSingleRun struct {
	Claim       ProjectVerificationSingleClaim     `json:"claim"`
	ClaimDigest string                             `json:"claim_digest"`
	ClaimRef    contract.Ref                       `json:"claim_ref"`
	Terminal    *ProjectVerificationSingleTerminal `json:"terminal,omitempty"`
}

// A new launch ID or changed local baseline must never retry the same
// original Task revision/criterion/check authorization.
func projectVerificationSingleSlotDigestV1(p workflow.ProjectVerificationSinglePlanV1) (string, error) {
	if p.Validate() != nil {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint(projectVerificationSingleSlotDomain, struct {
		WorkspaceHash  string `json:"workspace_hash"`
		StateScopeHash string `json:"state_scope_hash"`
		TaskID         string `json:"task_id"`
		TaskRevision   uint64 `json:"task_revision"`
		CriterionID    string `json:"criterion_id"`
		CheckID        string `json:"check_id"`
	}{p.WorkspaceHash, p.StateScopeHash, p.TaskID, p.TaskRevision, p.CriterionID, p.Command.ID})
}

func projectVerificationSingleReviewDigestV1(p ProjectVerificationSinglePreview) (string, error) {
	p.ReviewDigest = ""
	return canonicaljson.Fingerprint(projectVerificationSingleReviewDomain, p)
}

func projectVerificationSingleApprovalMatchesV1(p ProjectVerificationSinglePreview, a ProjectVerificationSingleApproval) bool {
	return p.ReviewOnly && p.Plan.Validate() == nil && validIssueDigest(p.ReviewDigest) && validIssueDigest(p.PlanDigest) &&
		validIssueDigest(p.SlotDigest) && p.Approval.Effect == "ask" && p.Approval.RuleID == "verification_process_execution" &&
		validIssueDigest(p.Approval.Fingerprint) && a.ReviewDigest == p.ReviewDigest && a.PlanDigest == p.PlanDigest && a.Fingerprint == p.Approval.Fingerprint
}

// Select one exact original configured command; never reconstruct the config
// with just that command, since its full fingerprint is part of the plan.
func projectVerificationSingleCommandsV1(cfg config.Config) (map[string]contract.VerificationCommandSpec, error) {
	raw := cfg.Verification.Commands
	if len(raw) < 1 || len(raw) > 32 {
		return nil, ErrTaskConflict
	}
	commands, e := verificationCommands(cfg.Verification)
	if e != nil || len(commands) != len(raw) {
		return nil, ErrTaskConflict
	}
	out := make(map[string]contract.VerificationCommandSpec, len(raw))
	for i, c := range commands {
		orig := raw[i]
		if orig.ID == "" || c.ID != orig.ID || orig.CWD != "." || orig.Timeout == "" || orig.MaxOutputBytes <= 0 || len(orig.Env) != 0 {
			return nil, ErrTaskConflict
		}
		if _, ok := out[c.ID]; ok {
			return nil, ErrTaskConflict
		}
		args, e := contract.ParseExecArguments(c.Arguments)
		if e != nil || len(args.Env) != 0 || len(args.EnvRefs) != 0 {
			return nil, ErrTaskConflict
		}
		args.Env = nil
		args.EnvRefs = nil
		body, e := canonicaljson.Marshal(args)
		if e != nil {
			return nil, ErrTaskConflict
		}
		spec := contract.VerificationCommandSpec{ID: c.ID, Arguments: body}
		if _, e = workflow.ProjectVerificationPairCommandArgumentsV1(spec); e != nil {
			return nil, ErrTaskConflict
		}
		out[c.ID] = spec
	}
	return out, nil
}

func projectVerificationSingleCriterionV1(a contract.AcceptanceContract, criterion, check string) bool {
	if a.Validate() != nil || !contract.ValidAcceptanceIdentifier(criterion) || !contract.ValidAcceptanceIdentifier(check) {
		return false
	}
	for _, c := range a.Criteria {
		if c.ID == criterion {
			return len(c.Checks) == 1 && c.Checks[0] == check
		}
	}
	return false
}

func readProjectVerificationSinglePlanV1(ctx context.Context, scope TaskScope, hash string, req ProjectVerificationSingleRequest) (TaskPlanReadiness, TaskView, contract.VerificationCommandSpec, error) {
	var ready TaskPlanReadiness
	var view TaskView
	var spec contract.VerificationCommandSpec
	fail := func() (TaskPlanReadiness, TaskView, contract.VerificationCommandSpec, error) {
		return TaskPlanReadiness{}, TaskView{}, contract.VerificationCommandSpec{}, ErrTaskConflict
	}
	if ctx == nil || ctx.Err() != nil || req.TaskID == "" || !taskPlanDefinitionID(req.TaskID).Valid() ||
		req.Anchor.TaskRevision == 0 || req.Anchor.DefinitionRevision == 0 || !validIssueDigest(req.Anchor.Digest) ||
		len(req.LocalBase) != 40 || strings.Trim(req.LocalBase, "0") == "" || strings.Trim(req.LocalBase, "0123456789abcdef") != "" {
		return fail()
	}
	commands, e := projectVerificationSingleCommandsV1(scope.Config)
	if e != nil {
		return fail()
	}
	spec, ok := commands[req.CheckID]
	if !ok {
		return fail()
	}
	current, assignments, e := tasksqlite.ReadColdTask(ctx, scope.databasePath(hash), req.TaskID)
	if e != nil || current.ID != req.TaskID || current.WorkspaceHash != hash || current.ValidateSchema() != nil ||
		current.SchemaVersion != task.SchemaVersion || current.State != task.Active || current.Revision != req.Anchor.TaskRevision ||
		current.Definition.IssueSource != nil || current.WorkflowBinding != nil || current.Completion != nil || len(assignments) != 0 {
		return fail()
	}
	a, ok, e := current.Definition.Contract()
	if e != nil || !ok || !projectVerificationSingleCriterionV1(a, req.CriterionID, req.CheckID) {
		return fail()
	}
	for _, id := range a.RequiredCheckIDs() {
		if _, ok := commands[id]; !ok {
			return fail()
		}
	}
	view = TaskView{Task: current}
	ref, e := workflowsqlite.ReadColdDefinition(ctx, workflowDBPath(scope.StateDir, hash), hash, taskPlanDefinitionID(req.TaskID))
	if e != nil {
		return fail()
	}
	saved, e := readWorkflowDefinitionArtifact(scope.StateDir, hash, ref)
	if e != nil || !projectVerificationPairOrdinaryDefinition(saved) {
		return fail()
	}
	ready, e = compareSavedTaskPlan(ctx, scope, view, req.Anchor, saved, ref)
	if e != nil {
		return fail()
	}
	ws, actual, e := workspaceFor(scope.Workspace, scope.Config)
	if e != nil || actual != hash {
		return fail()
	}
	b, e := ws.ObservationView(scope.Config.Verification.VolatilePaths).CheckProjectedGitBaseline(ctx, req.LocalBase)
	if e != nil {
		return fail()
	}
	base := workflow.ProjectedPlanBaseline{Base: b.Base, Tree: b.Tree, Observation: b.Observation, Files: b.Files, Bytes: b.Bytes, Omitted: b.Omitted, Projection: b.Projection, ProtectedDigest: b.ProtectedDigest, ConfigFingerprint: scope.Config.Fingerprint()}
	ready.ProjectedBaseline = &base
	return ready, view, spec, nil
}

func projectVerificationSingleProfileV1(p workflow.ProjectVerificationSinglePlanV1) (tools.ProjectedProgramPairProfileV1, error) {
	fp, e := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{p.Command})
	if e != nil {
		return tools.ProjectedProgramPairProfileV1{}, e
	}
	v := p.Program
	return tools.ProjectedProgramPairProfileV1{
		ProjectedProgramProfile: tools.ProjectedProgramProfile{Backend: tools.ExecBackendDocker, ImageID: v.ImageID, MaxPIDs: v.MaxPIDs, UID: v.UID, GID: v.GID, Network: "none", PullPolicy: "never", ReadOnlyRoot: true, WorkspaceMode: "git-free-recursive-readonly", Fallback: "deny", CommandsFingerprint: fp},
		DockerBinaryPath:        v.DockerBinaryPath, DockerBinarySHA256: v.DockerBinarySHA256, DockerSocketPath: v.DockerSocketPath, DockerDaemonID: v.DockerDaemonID, DockerSocketDevice: v.DockerSocketDevice, DockerSocketInode: v.DockerSocketInode,
	}, nil
}

func projectVerificationSingleAskV1(scope TaskScope, hash string, p workflow.ProjectVerificationSinglePlanV1) (ProjectVerificationPairAsk, error) {
	var zero ProjectVerificationPairAsk
	if p.Validate() != nil || p.WorkspaceHash != hash || p.Baseline.ConfigFingerprint != scope.Config.Fingerprint() ||
		p.Program.ImageID != scope.Config.Sandbox.DockerImage || p.Program.MaxPIDs != scope.Config.Sandbox.MaxPIDs {
		return zero, ErrTaskConflict
	}
	body, e := workflow.EncodeProjectVerificationSinglePlanV1(p)
	if e != nil {
		return zero, e
	}
	ws, actual, e := workspaceFor(scope.Workspace, scope.Config)
	if e != nil || actual != hash {
		return zero, ErrTaskConflict
	}
	gate, e := policy.New(scope.Config.Policy.Write, scope.Config.Policy.Exec, scope.Config.Policy.ProtectedPaths, tools.ApplyPatch{Workspace: ws})
	if e != nil {
		return zero, ErrTaskConflict
	}
	d, e := gate.DecideVerificationWithObservation(p.Command.Arguments, projectVerificationPairSHA(body), 0, p.Baseline.ConfigFingerprint, p.Baseline.Observation)
	if e != nil || d.Effect != policy.Ask || d.RuleID != "verification_process_execution" || !validIssueDigest(d.Fingerprint) || d.WorkspaceObservation != p.Baseline.Observation {
		return zero, ErrTaskTransition
	}
	return ProjectVerificationPairAsk{CommandID: p.Command.ID, Fingerprint: d.Fingerprint, RuleID: d.RuleID, Effect: string(d.Effect)}, nil
}

func projectVerificationSinglePrepareV1(ctx context.Context, scope TaskScope, hash, stateHash string, req ProjectVerificationSingleRequest) (ProjectVerificationSinglePreview, error) {
	var zero ProjectVerificationSinglePreview
	if !workflow.DefinitionID(req.LaunchID).Valid() || ValidateProjectVerificationPairFilePaths(req.FilePaths) != nil {
		return zero, ErrTaskConflict
	}
	ready, current, cmd, e := readProjectVerificationSinglePlanV1(ctx, scope, hash, req)
	if e != nil {
		return zero, e
	}
	files, e := projectVerificationPairFiles(ctx, scope, *ready.ProjectedBaseline, req.FilePaths)
	if e != nil {
		return zero, e
	}
	p := workflow.ProjectVerificationSinglePlanV1{
		Version: 1, Mode: workflow.ProjectVerificationSingleModeV1, LaunchID: req.LaunchID, WorkspaceHash: hash, StateScopeHash: stateHash,
		TaskID: string(req.TaskID), TaskRevision: current.Revision, AcceptanceDigest: current.Definition.AcceptanceDigest, CriterionID: req.CriterionID,
		ReadScope: workflow.ProjectVerificationSingleReadScopeV1, Baseline: *ready.ProjectedBaseline, Program: req.Program, Command: cmd, Files: files, MaxCommands: 1,
	}
	digest, e := p.Digest()
	if e != nil {
		return zero, e
	}
	slot, e := projectVerificationSingleSlotDigestV1(p)
	if e != nil {
		return zero, e
	}
	profile, e := projectVerificationSingleProfileV1(p)
	if e != nil || tools.ValidateProjectedProgramSingleProfileV1(profile, profile, p.Command) != nil {
		return zero, ErrTaskConflict
	}
	ask, e := projectVerificationSingleAskV1(scope, hash, p)
	if e != nil {
		return zero, e
	}
	last, now, next, e := readProjectVerificationSinglePlanV1(ctx, scope, hash, req)
	if e != nil || !reflect.DeepEqual(ready, last) || !reflect.DeepEqual(current.Task, now.Task) || !reflect.DeepEqual(cmd, next) {
		return zero, ErrTaskConflict
	}
	v := ProjectVerificationSinglePreview{Version: 1, Plan: p, Anchor: req.Anchor, Definition: ready.Definition, PlanDigest: digest, Approval: ask, ReviewOnly: true, SlotDigest: slot}
	v.ReviewDigest, e = projectVerificationSingleReviewDigestV1(v)
	if e != nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	return v, nil
}

type projectVerificationSingleScopePinV1 struct {
	scope                     TaskScope
	hash, stateHash, lockPath string
	workspace, lockFile       os.FileInfo
}

func projectVerificationSingleScopePin(ctx context.Context, input TaskScope) (projectVerificationSingleScopePinV1, error) {
	var zero projectVerificationSingleScopePinV1
	if ctx == nil || ctx.Err() != nil {
		return zero, ErrTaskConflict
	}
	scope, h, s, e := projectVerificationPairScope(input)
	if e != nil {
		return zero, e
	}
	// The actual workspace and lock inode are pinned for the call in addition
	// to the persistent state identity and complete projected Git observation.
	canonical, wi, e := reviewedSkillPhysicalDirectory(scope.Workspace)
	if e != nil || canonical != scope.Workspace {
		return zero, ErrTaskConflict
	}
	path := workspaceLockPath(scope.StateDir, h)
	li, e := projectVerificationPairPrivateFile(path)
	if e != nil {
		return zero, e
	}
	return projectVerificationSingleScopePinV1{scope: scope, hash: h, stateHash: s, lockPath: path, workspace: wi, lockFile: li}, nil
}
func (p projectVerificationSingleScopePinV1) stable(ctx context.Context) bool {
	if ctx == nil || ctx.Err() != nil {
		return false
	}
	scope, h, s, e := projectVerificationPairScope(p.scope)
	canonical, wi, we := reviewedSkillPhysicalDirectory(p.scope.Workspace)
	li, le := projectVerificationPairPrivateFile(p.lockPath)
	return e == nil && we == nil && le == nil && scope.Workspace == p.scope.Workspace && scope.StateDir == p.scope.StateDir && canonical == scope.Workspace &&
		h == p.hash && s == p.stateHash && os.SameFile(p.workspace, wi) && os.SameFile(p.lockFile, li)
}

// PreviewWorkflowProjectVerificationSingle only derives a reviewed proposal;
// never materializes or creates the original singleton receipt.
func (Service) PreviewWorkflowProjectVerificationSingle(ctx context.Context, input TaskScope, req ProjectVerificationSingleRequest) (out ProjectVerificationSinglePreview, err error) {
	var zero ProjectVerificationSinglePreview
	p, e := projectVerificationSingleScopePin(ctx, input)
	if e != nil {
		return zero, e
	}
	lease, e := lock.AcquireExistingPinned(p.lockPath, p.lockFile)
	if e != nil {
		return zero, e
	}
	defer func() {
		if e := lease.Release(); e != nil {
			out = zero
			err = errors.Join(err, e)
		}
	}()
	v, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, req)
	if e != nil || !p.stable(ctx) {
		return zero, errors.Join(e, ErrTaskConflict)
	}
	return v, nil
}

func projectVerificationSingleReceiptKnownV1(p workflow.ProjectVerificationSinglePlanV1, r tools.ProjectedProgramPairCommandReceiptV1, output []byte) bool {
	args, e := workflow.ProjectVerificationPairCommandArgumentsV1(p.Command)
	return e == nil && r.ID == p.Command.ID && r.CommandIndex == 0 && r.ArgumentsSHA256 == projectVerificationPairSHA(p.Command.Arguments) &&
		r.ImageID == p.Program.ImageID && r.DaemonID == p.Program.DockerDaemonID && validIssueDigest("sha256:"+r.ContainerID) &&
		r.Started && r.Terminal && r.ContainerRemoved && r.RuntimeVerified && r.MountVerified && !r.OutputCapped &&
		r.BeforeObservation == p.Baseline.Observation && r.AfterObservation == p.Baseline.Observation &&
		r.OutputBytes == int64(len(output)) && len(output) <= args.MaxOutputBytes && r.OutputSHA256 == projectVerificationPairSHA(output) &&
		((r.Outcome == "completed" && r.ExitCode == 0) || (r.Outcome == "failed" && r.ExitCode > 0 && r.ExitCode <= 255))
}

// RunWorkflowProjectVerificationSingle spends one separately reviewed local
// command under the original lease. Unknown consumes the slot; no retry.
func (Service) RunWorkflowProjectVerificationSingle(ctx context.Context, input TaskScope, req ProjectVerificationSingleRequest, approval ProjectVerificationSingleApproval) (run ProjectVerificationSingleRun, err error) {
	p, e := projectVerificationSingleScopePin(ctx, input)
	if e != nil {
		return run, e
	}
	lease, e := lock.AcquireExistingPinned(p.lockPath, p.lockFile)
	if e != nil {
		return run, e
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	if !p.stable(ctx) {
		return run, ErrTaskConflict
	}
	reviewed, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, req)
	if e != nil || !projectVerificationSingleApprovalMatchesV1(reviewed, approval) {
		return run, ErrTaskConflict
	}
	if e = projectVerificationSingleCheckNewLaunch(ctx, p.scope, p.hash, p.stateHash, req.LaunchID, reviewed.SlotDigest); e != nil {
		return run, e
	}
	plan := reviewed.Plan
	ws, h, e := workspaceFor(p.scope.Workspace, p.scope.Config)
	if e != nil || h != p.hash {
		return run, ErrTaskConflict
	}
	ws = ws.ObservationView(p.scope.Config.Verification.VolatilePaths)
	view, files, e := projectVerificationPairNewView(ctx, ws, projectVerificationPairBaseline(plan.Baseline), req.FilePaths)
	if e != nil {
		return run, e
	}
	keep := false
	defer func() {
		if !keep {
			err = errors.Join(err, view.close())
		}
	}()
	if !reflect.DeepEqual(files, plan.Files) || view.view == nil || view.parentInfo == nil {
		return run, ErrTaskConflict
	}
	profile, e := projectVerificationSingleProfileV1(plan)
	if e != nil {
		return run, e
	}
	parent := filepath.Dir(view.view.Path())
	info, e := projectVerificationPairPrivateDir(parent)
	if e != nil || !os.SameFile(view.parentInfo, info) {
		return run, ErrStateCorrupt
	}
	if e = tools.CheckProjectedProgramSingleRuntimeV1(ctx, parent, profile, profile, plan.Command); e != nil {
		return run, e
	}
	// Check all original facts once again before any persistent claim.
	preview, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, req)
	if e != nil || !reflect.DeepEqual(preview, reviewed) || !p.stable(ctx) {
		return run, ErrTaskConflict
	}
	store, e := openProjectVerificationPairStore(ctx, p.scope, p.hash, false)
	if e != nil {
		return run, e
	}
	defer func() { err = errors.Join(err, store.Close()) }()
	if e = projectVerificationSingleReservationsAvailable(ctx, store, p.scope, p.hash, p.stateHash, req.LaunchID, reviewed.SlotDigest); e != nil {
		return run, e
	}
	body, e := workflow.EncodeProjectVerificationSinglePlanV1(plan)
	if e != nil {
		return run, e
	}
	planRef, e := putProjectVerificationPairArtifact(p.scope, p.hash, body, "application/json")
	if e != nil {
		return run, e
	}
	claim := ProjectVerificationSingleClaim{Version: 1, Mode: workflow.ProjectVerificationSingleModeV1, LaunchID: plan.LaunchID, WorkspaceHash: p.hash, StateScopeHash: p.stateHash,
		PlanDigest: reviewed.PlanDigest, TaskID: plan.TaskID, TaskRevision: plan.TaskRevision, AcceptanceDigest: plan.AcceptanceDigest, CriterionID: plan.CriterionID, CheckID: plan.Command.ID, SlotDigest: reviewed.SlotDigest,
		PlanRef: planRef, Anchor: reviewed.Anchor, Definition: reviewed.Definition, Approval: reviewed.Approval, ReviewDigest: reviewed.ReviewDigest, StartedAt: time.Now().UTC()}
	claimBody, e := canonicaljson.Marshal(claim)
	if e != nil {
		return run, e
	}
	claimRef, e := putProjectVerificationPairArtifact(p.scope, p.hash, claimBody, "application/json")
	if e != nil {
		return run, e
	}
	final, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, req)
	if e != nil || !reflect.DeepEqual(final, reviewed) || !p.stable(ctx) {
		return run, ErrTaskConflict
	}
	digest, e := projectVerificationPairInsertOnce(ctx, store, "start:"+plan.LaunchID, projectVerificationSingleClaimDomain, claim, claim.StartedAt)
	if e != nil {
		return run, fmt.Errorf("single project verification claim unconfirmed; never retry: %w", e)
	}
	run = ProjectVerificationSingleRun{Claim: claim, ClaimDigest: digest, ClaimRef: claimRef}
	if !p.stable(ctx) {
		return run, ErrTaskUnverified
	}
	r, output, e := tools.RunProjectedProgramSingleCommandV1(ctx, view.view, projectVerificationPairBaseline(plan.Baseline), profile, profile, plan.Command)
	if !r.ContainerRemoved && (r.Outcome != "not_started" || r.ContainerID != "") {
		keep = true
	}
	if e != nil || !projectVerificationSingleReceiptKnownV1(plan, r, output) || keep || ctx.Err() != nil {
		return run, errors.Join(e, ctx.Err(), ErrTaskUnverified)
	}
	if e = view.close(); e != nil {
		return run, errors.Join(e, ErrTaskUnverified)
	}
	after, e := projectVerificationSinglePrepareV1(ctx, p.scope, p.hash, p.stateHash, req)
	if e != nil || !reflect.DeepEqual(after, reviewed) || !p.stable(ctx) {
		return run, ErrTaskConflict
	}
	outputRef, e := putProjectVerificationPairArtifact(p.scope, p.hash, output, "application/octet-stream")
	if e != nil || outputRef.SHA256 != r.OutputSHA256 || outputRef.Bytes != r.OutputBytes {
		return run, ErrTaskUnverified
	}
	result := ProjectVerificationSingleCommandResult{Version: 1, Mode: claim.Mode, LaunchID: claim.LaunchID, WorkspaceHash: p.hash, StateScopeHash: p.stateHash, PlanDigest: claim.PlanDigest, ClaimDigest: digest, CriterionID: claim.CriterionID, SlotDigest: claim.SlotDigest, CommandIndex: 0, CommandID: claim.CheckID, ApprovalFingerprint: claim.Approval.Fingerprint, Receipt: r, OutputRef: outputRef}
	raw, e := canonicaljson.Marshal(result)
	if e != nil {
		return run, e
	}
	resultRef, e := putProjectVerificationPairArtifact(p.scope, p.hash, raw, "application/json")
	if e != nil {
		return run, e
	}
	outcome := "check_passed"
	if r.Outcome == "failed" {
		outcome = "check_failed"
	}
	terminal := ProjectVerificationSingleTerminal{Version: 1, Mode: claim.Mode, LaunchID: claim.LaunchID, WorkspaceHash: p.hash, StateScopeHash: p.stateHash, PlanDigest: claim.PlanDigest, ClaimDigest: digest, ClaimRef: claimRef, CriterionID: claim.CriterionID, CheckID: claim.CheckID, SlotDigest: claim.SlotDigest, ResultRef: resultRef, StartedAt: claim.StartedAt, FinishedAt: time.Now().UTC(), CleanupConfirmed: true, State: projectVerificationPairRecorded, Outcome: outcome}
	if !terminal.FinishedAt.After(terminal.StartedAt) || !p.stable(ctx) {
		return run, ErrTaskUnverified
	}
	commit, cancel := context.WithTimeout(context.WithoutCancel(ctx), projectVerificationPairCommitTimeout)
	defer cancel()
	if _, e = projectVerificationPairInsertOnce(commit, store, "result:"+plan.LaunchID, projectVerificationSingleResultDomain, terminal, terminal.StartedAt); e != nil {
		return run, e
	}
	run.Terminal = &terminal
	return run, ctx.Err()
}
