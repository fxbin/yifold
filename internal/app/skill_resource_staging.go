package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"

	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/tools"
	"github.com/fxbin/yifold/internal/runtime/userdir"
)

var errResourceStagingScope = errors.New("skill resource staging requires an exact ordinary standalone coding run and one independent external root")

func resourceStagingRequested(cfg config.Config) bool {
	return cfg.Skills != nil && cfg.Skills.MaterializeResources
}

func validResourceStagingConfig(cfg config.Config) bool {
	return resourceStagingRequested(cfg) && config.Validate(cfg) == nil && (runtime.GOOS == "darwin" || runtime.GOOS == "linux") &&
		cfg.Preset == config.PresetCoding && cfg.Agent == nil && cfg.MCP == nil && len(cfg.Hooks) == 0 && !cfg.Tools.DelegateAsync && !cfg.Tools.ExecSession && !cfg.Tools.VerificationFilesOnly &&
		cfg.Policy.Exec == "ask" && len(cfg.Verification.Commands) == 0 && !cfg.Verification.AutoAfterPatch
}
func (s Service) resourceStagingServiceOrdinary() bool {
	return s.manualSkillStart == nil && s.goalWorkerMemory == nil && s.residentMiniMaxPermit == nil && s.residentHostFirstStart == nil &&
		!s.isolatedRehearsal && s.personalRegistry == nil && s.nativePersonalChatGuard == nil && s.selectedDiscoveryGuard == nil
}
func (s Service) allowResourceStageStart(o RunOptions, hasBind bool) bool {
	return validResourceStagingConfig(o.Config) && s.resourceStagingServiceOrdinary() && !hasBind && o.Acceptance == nil && o.workflowScript == nil && o.workflowLink == nil &&
		o.taskParallelV2 == nil && o.builderParallelRoot == nil && o.PreassignedRunID == "" && o.ParentRunID == "" && o.SessionID == "" && o.PrevRunID == "" &&
		o.PriorContext == "" && o.PriorContextRef == nil && o.ForkSource == nil && o.sideAdmissionStateDir == nil && o.Steering == nil && !o.personalMemoryContext && !o.RequireSessionTail && !o.DisableUserInstructions
}

func existingStagePath(path string) (string, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return "", errResourceStagingScope
	}
	if _, e := os.Lstat(path); e == nil {
		return filepath.EvalSymlinks(path)
	} else if !errors.Is(e, os.ErrNotExist) {
		return "", errResourceStagingScope
	}
	parent := filepath.Dir(path)
	if parent == path {
		return "", errResourceStagingScope
	}
	physical, e := existingStagePath(parent)
	if e != nil {
		return "", e
	}
	return filepath.Join(physical, filepath.Base(path)), nil
}
func resourceDirsOverlap(a, b string) bool {
	if skillAuthorFoldedContains(a, b) || skillAuthorFoldedContains(b, a) {
		return true
	}
	// Existing canonical aliases can still share a physical ancestor on Mac.
	contains := func(root, path string) bool {
		ri, e := os.Stat(root)
		if errors.Is(e, os.ErrNotExist) {
			return false
		}
		if e != nil || !ri.IsDir() {
			return true
		}
		for cur := path; ; cur = filepath.Dir(cur) {
			i, e := os.Stat(cur)
			if e == nil && os.SameFile(ri, i) {
				return true
			}
			if e != nil && !errors.Is(e, os.ErrNotExist) {
				return true
			}
			if filepath.Dir(cur) == cur {
				break
			}
		}
		return false
	}
	return contains(a, b) || contains(b, a)
}

// Resource stage selects the existing ordinary configured view, keeps its one
// external root independent, and rejects even a missing future discovery root.
func (s Service) stageScope(workspace string, cfg config.Config) (string, string, error) {
	if !validResourceStagingConfig(cfg) {
		return "", "", errResourceStagingScope
	}
	ext, _, e := reviewedSkillPhysicalDirectory(cfg.Skills.ExtraDirs[0])
	if e != nil || ext != cfg.Skills.ExtraDirs[0] || resourceDirsOverlap(workspace, ext) {
		return "", "", errResourceStagingScope
	}
	staging := filepath.Join(workspace, "skill-material")
	st, _, e := reviewedSkillPhysicalDirectory(staging)
	if e != nil || st != staging {
		return "", "", errResourceStagingScope
	}
	native, e := s.SkillStoreFor(workspace, "workspace")
	if e != nil {
		return "", "", errResourceStagingScope
	}
	user, e := userdir.Path("skills")
	if e != nil {
		return "", "", errResourceStagingScope
	}
	for _, root := range []string{native.Root, user, ext} {
		physical, e := existingStagePath(root)
		if e != nil || resourceDirsOverlap(staging, root) || resourceDirsOverlap(staging, physical) {
			return "", "", errResourceStagingScope
		}
	}
	return ext, staging, nil
}

func (s Service) skillStageResolver(workspace string, cfg config.Config, tool *skills.Skill) (tools.SkillStageResolver, error) {
	ext, stage, e := s.stageScope(workspace, cfg)
	if e != nil || tool == nil {
		return nil, errResourceStagingScope
	}
	return func(q contract.SkillResourceStageSelector) ([]byte, string, error) {
		currentExt, currentStage, e := s.stageScope(workspace, cfg)
		if e != nil || currentExt != ext || currentStage != stage || !tool.ResourceStageScopeAllows(q.Name, ext, workspace, stage) {
			return nil, "", errResourceStagingScope
		}
		v, e := tool.ResolveActiveStage(skills.SkillResourceStageRef{Name: q.Name, SourceDigest: q.SourceDigest, SkillSHA256: q.SkillSHA256, Path: q.Path, SHA256: q.SHA256, Bytes: q.Bytes})
		if e != nil {
			return nil, "", errResourceStagingScope
		}
		return v.Raw, v.IdentityDigest, nil
	}, nil
}

// A stage approval belongs to one physical ordinary Run owner, not a
// byte-identical database copied to the same state path. Check all original
// existing roots under the same Boot lease; mutable SQLite size/time is not
// an identity predicate. This is not a guarantee against arbitrary same-UID ABA.
type stageResumeOwnerPath struct {
	path string
	info os.FileInfo
}

type stageResumeOwner struct {
	workspace, hash, state string
	paths                  []stageResumeOwnerPath
	lockInfo               os.FileInfo
}

func stageResumePathCurrent(path string, info os.FileInfo) bool {
	canonical, e := filepath.EvalSymlinks(path)
	current, statErr := os.Lstat(path)
	return e == nil && canonical == path && statErr == nil &&
		(info.IsDir() && current.IsDir() || info.Mode().IsRegular() && current.Mode().IsRegular()) &&
		os.SameFile(info, current)
}

func captureStageResumeOwner(o ResumeOptions) (*stageResumeOwner, error) {
	if !validResourceStagingConfig(o.Config) {
		return nil, errResourceStagingScope
	}
	ws, hash, e := workspaceFor(o.Workspace, o.Config)
	if e != nil {
		return nil, errResourceStagingScope
	}
	state := o.StateDir
	if state == "" {
		state = DefaultStateDir()
	}
	if !filepath.IsAbs(state) || filepath.Clean(state) != state {
		return nil, errResourceStagingScope
	}
	scope := filepath.Join(state, "workspaces", safeWorkspaceDir(hash))
	owner := &stageResumeOwner{workspace: ws.Root, hash: hash, state: state}
	for i, path := range []string{ws.Root, state, filepath.Join(state, "workspaces"), scope, filepath.Join(scope, "runs.db"), filepath.Join(scope, "run.lock"), filepath.Join(scope, "artifacts")} {
		info, e := os.Lstat(path)
		if e != nil || (i < 4 || i == 6) && !info.IsDir() ||
			(i == 4 || i == 5) && !info.Mode().IsRegular() || !stageResumePathCurrent(path, info) {
			return nil, errResourceStagingScope
		}
		owner.paths = append(owner.paths, stageResumeOwnerPath{path: path, info: info})
		if i == 5 {
			owner.lockInfo = info
		}
	}
	if !owner.current(ws.Root, hash, state) {
		return nil, errResourceStagingScope
	}
	return owner, nil
}

func (owner *stageResumeOwner) current(workspace, hash, state string) bool {
	if owner == nil {
		return true
	}
	if state == "" {
		state = DefaultStateDir()
	}
	if owner.workspace != workspace || owner.hash != hash || owner.state != state {
		return false
	}
	for _, pinned := range owner.paths {
		if !stageResumePathCurrent(pinned.path, pinned.info) {
			return false
		}
	}
	return true
}

// Confirm the original independent owner before and again under the original
// Boot lease. Matching config fingerprint binds newly introduced opt-in bit.
func (s Service) resourceStageResumeEvents(ctx context.Context, o ResumeOptions) ([]domain.Event, error) {
	if !validResourceStagingConfig(o.Config) || !s.resourceStagingServiceOrdinary() || o.Steering != nil || o.verificationSubject != "" || o.sideAdmissionStateDir != nil || o.residentRecoveryGuard != nil {
		return nil, errResourceStagingScope
	}
	ws, hash, e := workspaceFor(o.Workspace, o.Config)
	if e != nil {
		return nil, errResourceStagingScope
	}
	if _, _, e = s.stageScope(ws.Root, o.Config); e != nil {
		return nil, e
	}
	j, e := openReadOnlyJournalContext(ctx, o.StateDir, hash)
	if e != nil {
		return nil, errResourceStagingScope
	}
	defer j.Close()
	events, e := j.Load(ctx, o.RunID)
	if e != nil || len(events) == 0 {
		return nil, errResourceStagingScope
	}
	p, e := domain.Replay(events)
	if e != nil || p.ID != o.RunID || p.Workspace != ws.Root || p.WorkspaceHash != hash || p.State != domain.RunRunning || p.SessionID != "" || p.PrevRunID != "" || p.ParentRunID != "" || p.ForkSource != nil || len(p.Children) != 0 || p.ConfigFingerprint != o.Config.Fingerprint() {
		return nil, errResourceStagingScope
	}
	var members map[string]json.RawMessage
	if json.Unmarshal(events[0].Payload, &members) != nil || len(members["task_ref"]) != 0 || len(members["prior_context_ref"]) != 0 ||
		s.RequireStandaloneRun(ctx, WorkflowScope{Workspace: o.Workspace, StateDir: o.StateDir, Config: o.Config}, o.RunID) != nil || checkFrozenRunContract(events, o.StateDir, hash) != nil {
		return nil, errResourceStagingScope
	}
	again, e := j.Load(ctx, o.RunID)
	if e != nil || !reflect.DeepEqual(again, events) || ctx.Err() != nil {
		return nil, errResourceStagingScope
	}
	return events, nil
}
