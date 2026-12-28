package app

// Explicit original candidate-author Task receipt; preparation does not authorize execution.
import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const skillAuthorCreateTTL = 15 * time.Minute
const skillAuthorCreateReceiptLimit = 8192

type SkillAuthorCreateDecision struct {
	ReviewDigest string    `json:"review_digest"`
	AcceptedAt   time.Time `json:"accepted_at"`
	Reason       string    `json:"reason"`
}
type SkillAuthorCreateObservation struct {
	Status       string `json:"status"`
	ReviewDigest string `json:"review_digest"`
	TaskID       TaskID `json:"task_id,omitempty"`
	Current      *Task  `json:"current,omitempty"`
}
type authorCreateKey struct {
	WorkspaceHash     string       `json:"workspace_hash"`
	SourceScopeDigest string       `json:"source_scope_digest"`
	TargetScopeDigest string       `json:"target_scope_digest"`
	SourceRunID       domain.RunID `json:"source_run_id"`
	ObservationDigest string       `json:"observation_digest"`
}
type authorCreateReceipt struct {
	Version                  int                       `json:"version"`
	Key                      authorCreateKey           `json:"key"`
	Decision                 SkillAuthorCreateDecision `json:"decision"`
	DefinitionDigest         string                    `json:"definition_digest"`
	ReviewConfigFingerprint  string                    `json:"review_config_fingerprint"`
	ReviewedMaxModelRequests uint64                    `json:"reviewed_max_model_requests"`
	TaskID                   TaskID                    `json:"task_id"`
	CreatedAt                time.Time                 `json:"created_at"`
}
type authorCreateScope struct {
	target                               TaskScope
	source                               string
	hash                                 string
	key                                  authorCreateKey
	workspaceInfo, sourceInfo, stateInfo os.FileInfo
	dir, slot                            string
}

func skillAuthorCreateDecisionValid(d SkillAuthorCreateDecision) bool {
	return contract.ValidEvidenceDigest(d.ReviewDigest) && !d.AcceptedAt.IsZero() && d.AcceptedAt.Location() == time.UTC && taskPlannerTextAllowed(d.Reason)
}
func skillAuthorCreateFresh(d SkillAuthorCreateDecision, now time.Time) bool {
	return skillAuthorCreateDecisionValid(d) && !now.Before(d.AcceptedAt) && now.Before(d.AcceptedAt.Add(skillAuthorCreateTTL))
}
func resolveAuthorCreateScope(source string, target TaskScope, run domain.RunID, observation string) (authorCreateScope, error) {
	return resolveAuthorCreateScopeWithKind(source, target, run, observation, false)
}

func resolveAuthorCreateScopeWithKind(source string, target TaskScope, run domain.RunID, observation string, mcp bool) (authorCreateScope, error) {
	var z authorCreateScope
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return z, ErrTaskConflict
	}
	if !learningRunID.MatchString(string(run)) || !contract.ValidEvidenceDigest(observation) {
		return z, ErrTaskConflict
	}
	w, wi, e := reviewedSkillPhysicalDirectory(target.Workspace)
	if e != nil || w != target.Workspace {
		return z, ErrTaskConflict
	}
	s, si, e := reviewedSkillPhysicalDirectory(source)
	if e != nil || s != source {
		return z, ErrTaskConflict
	}
	t, ti, e := reviewedSkillPhysicalDirectory(target.StateDir)
	if e != nil || t != target.StateDir {
		return z, ErrTaskConflict
	}
	if mcp && (os.SameFile(wi, si) || os.SameFile(wi, ti) || os.SameFile(si, ti) || !independentMCPAuthorScopes(w, s, t)) {
		return z, ErrTaskConflict
	}
	resolved, h, e := taskMemoryScope(TaskScope{Workspace: w, StateDir: t, Config: config.Defaults()})
	if e != nil || resolved.Workspace != w || resolved.StateDir != t {
		return z, ErrTaskConflict
	}
	domainPrefix := "yifold-skill-author-scope-v1\x00"
	if mcp {
		domainPrefix = "yifold-skill-mcp-author-scope-v1\x00"
	}
	digest := func(p string) string { return residentDigest([]byte(domainPrefix + h + "\x00" + p)) }
	key := authorCreateKey{h, digest(s), digest(t), run, observation}
	// The physical target root is already the namespace. Do not include path
	// spellings or source copies in the slot: one original Run/command in this target
	// can be claimed once, even through a case-insensitive path alias. The full
	// source/target path digests remain in the exact original receipt for cold read.
	slot, e := canonicaljson.Fingerprint("yifold.skill-author-create.slot.v1", struct {
		WorkspaceHash     string       `json:"workspace_hash"`
		SourceRunID       domain.RunID `json:"source_run_id"`
		ObservationDigest string       `json:"observation_digest"`
	}{h, run, observation})
	if e != nil {
		return z, e
	}
	return authorCreateScope{target: target, source: source, hash: h, key: key, workspaceInfo: wi, sourceInfo: si, stateInfo: ti, dir: "skill-author-claims-" + strings.TrimPrefix(h, "sha256:"), slot: "author-" + strings.TrimPrefix(slot, "sha256:") + ".v1"}, nil
}
func (s authorCreateScope) verify() bool {
	return reviewedSkillSameDirectory(s.target.Workspace, s.workspaceInfo) && reviewedSkillSameDirectory(s.source, s.sourceInfo) && reviewedSkillSameDirectory(s.target.StateDir, s.stateInfo)
}
func (s authorCreateScope) open(create bool) (*os.Root, os.FileInfo, error) {
	if !s.verify() {
		return nil, nil, ErrTaskConflict
	}
	state, e := os.OpenRoot(s.target.StateDir)
	if e != nil {
		return nil, nil, e
	}
	defer state.Close()
	got, e := state.Stat(".")
	if e != nil || !os.SameFile(got, s.stateInfo) {
		return nil, nil, ErrTaskConflict
	}
	if create {
		if e = state.Mkdir(s.dir, 0700); e != nil && !errors.Is(e, os.ErrExist) {
			return nil, nil, e
		}
		d, e := state.Open(".")
		if e != nil {
			return nil, nil, e
		}
		if e = errors.Join(d.Sync(), d.Close()); e != nil {
			return nil, nil, e
		}
	}
	return hostctrl.OpenRuntimeHostPrivateDirectory(state, s.dir)
}
func readAuthorCreateReceipt(root *os.Root, slot string) (authorCreateReceipt, []byte, os.FileInfo, error) {
	var z authorCreateReceipt
	info, e := root.Lstat(slot)
	if e != nil {
		return z, nil, nil, e
	}
	raw, e := hostctrl.ReadReceipt(root, slot, skillAuthorCreateReceiptLimit)
	if e != nil || len(raw) == 0 {
		return z, nil, nil, ErrTaskConflict
	}
	if e = json.Unmarshal(raw, &z); e != nil {
		return z, nil, nil, ErrTaskConflict
	}
	canonical, e := canonicaljson.Marshal(z)
	after, ae := root.Lstat(slot)
	if e != nil || ae != nil || !bytes.Equal(raw, canonical) || !os.SameFile(info, after) || z.Version != 1 || !taskDeliverySelectionTaskID.MatchString(string(z.TaskID)) || z.CreatedAt.IsZero() || !skillAuthorCreateDecisionValid(z.Decision) || !contract.ValidEvidenceDigest(z.DefinitionDigest) || !contract.ValidEvidenceDigest(z.ReviewConfigFingerprint) || z.ReviewedMaxModelRequests == 0 || z.ReviewedMaxModelRequests > maxSkillAuthorRequests {
		return z, nil, nil, ErrTaskConflict
	}
	return z, raw, info, nil
}

// ReadSkillAuthorTaskCreation reads immutable original claim, not current draft or execution.
func (service Service) ReadSkillAuthorTaskCreation(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	return service.readSkillAuthorTaskCreation(ctx, source, target, run, observation, d, false)
}

// ReadSkillMCPAuthorTaskCreation 只读取原MCP作者创建领取，不装配当前目录或授予执行。
func (service Service) ReadSkillMCPAuthorTaskCreation(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	return service.readSkillAuthorTaskCreation(ctx, source, target, run, observation, d, true)
}

func (service Service) readSkillAuthorTaskCreation(ctx context.Context, source string, target TaskScope, run domain.RunID, observation string, d SkillAuthorCreateDecision, mcp bool) (SkillAuthorCreateObservation, error) {
	z := SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}
	if ctx == nil || ctx.Err() != nil || !skillAuthorCreateDecisionValid(d) {
		return z, ErrTaskConflict
	}
	s, e := resolveAuthorCreateScopeWithKind(source, target, run, observation, mcp)
	if e != nil {
		return z, e
	}
	root, dirInfo, e := s.open(false)
	if e != nil {
		return z, e
	}
	defer root.Close()
	rec, raw, info, e := readAuthorCreateReceipt(root, s.slot)
	if e != nil || rec.Key != s.key || rec.Decision.ReviewDigest != d.ReviewDigest || !rec.Decision.AcceptedAt.Equal(d.AcceptedAt) || rec.Decision.Reason != d.Reason {
		return z, ErrTaskConflict
	}
	// MCP claim and Task time must belong to the explicitly accepted window,
	// even when read long after that window. Legacy CLI receipts are unchanged.
	if mcp && (rec.CreatedAt.Location() != time.UTC || !skillAuthorCreateFresh(d, rec.CreatedAt)) {
		return z, ErrTaskConflict
	}
	z.Status = "reserved"
	z.TaskID = rec.TaskID
	// DB absent or unreadable -> reserved, no additional write and no guessed outcome.
	current, _, e := tasksqlite.ReadColdTask(ctx, s.target.databasePath(s.hash), rec.TaskID)
	if e != nil {
		return z, nil
	}
	digest, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", current.Definition)
	if e != nil || current.ID != rec.TaskID || current.WorkspaceHash != s.hash || !current.CreatedAt.Equal(rec.CreatedAt) || digest != rec.DefinitionDigest {
		return z, nil
	}
	fresh, freshInfo, e := s.open(false)
	if e != nil {
		return z, nil
	}
	defer fresh.Close()
	again, againRaw, againInfo, e := readAuthorCreateReceipt(fresh, s.slot)
	if e != nil || !os.SameFile(dirInfo, freshInfo) || !os.SameFile(info, againInfo) || again != rec || !bytes.Equal(raw, againRaw) || ctx.Err() != nil {
		return z, nil
	}
	z.Status = "created"
	z.Current = &current
	return z, nil
}

// CreateSkillAuthorTask creates only the explicitly reviewed Task (not a Run).
type authorCreationDraftFacts struct {
	ReviewDigest, SourceScopeDigest, TargetScopeDigest, ConfigFingerprint string
	MaxModelRequests                                                      uint64
	Definition                                                            TaskDefinition
}

func (service Service) CreateSkillAuthorTask(ctx context.Context, source string, target TaskScope, q SkillAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	if !q.Valid() {
		return SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.createSkillAuthorTaskFromReview(ctx, source, target, q.Learning.RunID, q.CommandDigest, q.Learning.WorkspaceHash, d, false, func(scope TaskScope) (authorCreationDraftFacts, error) {
		v, e := service.ReviewSkillAuthorDraft(ctx, source, scope, q)
		return authorCreationDraftFacts{v.ReviewDigest, v.SourceScopeDigest, v.TargetScopeDigest, v.ConfigFingerprint, v.MaxModelRequests, v.Definition}, e
	})
}

// CreateSkillMCPAuthorTask 只在独立明确审阅后创建普通原作者任务，仍不授予模型/执行权限。
func (service Service) CreateSkillMCPAuthorTask(ctx context.Context, source string, target TaskScope, q SkillMCPAuthorDraftQuery, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	if !q.Valid() {
		return SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.createSkillAuthorTaskFromReview(ctx, source, target, q.Learning.RunID, q.ObservationDigest, q.Learning.WorkspaceHash, d, true, func(scope TaskScope) (authorCreationDraftFacts, error) {
		v, e := service.ReviewSkillMCPAuthorDraft(ctx, source, scope, q)
		if e == nil && (!v.ReviewOnly || v.TaskCreated || v.CandidateCreated || v.ReuseAuthority || !v.CurrentCapabilityNotVerified || v.ValidationScope != "candidate_procedure_only") {
			e = ErrTaskConflict
		}
		return authorCreationDraftFacts{v.ReviewDigest, v.SourceScopeDigest, v.TargetScopeDigest, v.ConfigFingerprint, v.MaxModelRequests, v.Definition}, e
	})
}
func (service Service) createSkillAuthorTaskFromReview(ctx context.Context, source string, target TaskScope, run domain.RunID, observation, workspaceHash string, d SkillAuthorCreateDecision, mcp bool, review func(TaskScope) (authorCreationDraftFacts, error)) (SkillAuthorCreateObservation, error) {
	z := SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}
	if ctx == nil || ctx.Err() != nil || review == nil || !skillAuthorCreateFresh(d, time.Now().UTC()) {
		return z, ErrTaskConflict
	}
	s, e := resolveAuthorCreateScopeWithKind(source, target, run, observation, mcp)
	if e != nil || s.hash != workspaceHash {
		return z, ErrTaskConflict
	}
	// Early read-only duplicate check; absence isn't authority; O_EXCL under actual lock decides.
	if root, _, err := s.open(false); err == nil {
		_, statErr := root.Lstat(s.slot)
		root.Close()
		if !errors.Is(statErr, os.ErrNotExist) {
			return z, ErrTaskConflict
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return z, ErrTaskConflict
	}
	draft, e := review(target)
	if e != nil || draft.ReviewDigest != d.ReviewDigest || draft.SourceScopeDigest != s.key.SourceScopeDigest || draft.TargetScopeDigest != s.key.TargetScopeDigest || draft.ConfigFingerprint != target.Config.Fingerprint() {
		return z, ErrTaskConflict
	}
	originalDef, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", draft.Definition)
	if e != nil {
		return z, e
	}
	check := func(locked TaskScope, h string, current Task) error {
		if mcp && (current.CreatedAt.Location() != time.UTC || !skillAuthorCreateFresh(d, current.CreatedAt)) {
			return ErrTaskConflict
		}
		if locked.Workspace != target.Workspace || locked.StateDir != target.StateDir || h != s.hash || locked.Config.Fingerprint() != draft.ConfigFingerprint || !s.verify() || !skillAuthorCreateFresh(d, time.Now().UTC()) || ctx.Err() != nil {
			return ErrTaskConflict
		}
		again, e := review(locked)
		exact, e2 := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", current.Definition)
		if e != nil || e2 != nil || again.ReviewDigest != draft.ReviewDigest || exact != originalDef {
			return ErrTaskConflict
		}
		return nil
	}
	beforeStore := func(locked TaskScope, h string, current Task) error {
		if e := check(locked, h, current); e != nil {
			return e
		}
		root, dirInfo, e := s.open(true)
		if e != nil {
			return e
		}
		defer root.Close()
		rec := authorCreateReceipt{Version: 1, Key: s.key, Decision: d, DefinitionDigest: originalDef, ReviewConfigFingerprint: draft.ConfigFingerprint, ReviewedMaxModelRequests: draft.MaxModelRequests, TaskID: current.ID, CreatedAt: current.CreatedAt}
		raw, e := canonicaljson.Marshal(rec)
		if e != nil || len(raw) > skillAuthorCreateReceiptLimit {
			return ErrTaskConflict
		}
		if e = writeResidentReceipt(root, s.slot, raw); e != nil {
			return e
		}
		actual, actualRaw, info, e := readAuthorCreateReceipt(root, s.slot)
		if e != nil || actual.TaskID != current.ID || !bytes.Equal(raw, actualRaw) {
			return ErrTaskConflict
		}
		if e := check(locked, h, current); e != nil {
			return e
		}
		fresh, freshInfo, e := s.open(false)
		if e != nil {
			return e
		}
		defer fresh.Close()
		_, again, againInfo, e := readAuthorCreateReceipt(fresh, s.slot)
		if e != nil || !os.SameFile(dirInfo, freshInfo) || !os.SameFile(info, againInfo) || !bytes.Equal(raw, again) {
			return ErrTaskConflict
		}
		return ctx.Err()
	}
	created, e := service.createTaskCheckedBeforeStore(ctx, target, draft.Definition, check, beforeStore)
	if e != nil {
		return z, e
	}
	observed, e := service.readSkillAuthorTaskCreation(ctx, source, target, run, observation, d, mcp)
	if e != nil || observed.Status != "created" || observed.TaskID != created.ID {
		return z, ErrTaskConflict
	}
	return observed, nil
}
