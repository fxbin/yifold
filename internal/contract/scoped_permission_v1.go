package contract

import (
	"bytes"
	"encoding/json"
	"errors"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

// ScopedPermissionModeV1 是新授权审阅的四档选择，不是旧 PolicyConfig.Mode 的替代值。
type ScopedPermissionModeV1 string

const (
	ScopedPermissionObserveV1    ScopedPermissionModeV1 = "observe"
	ScopedPermissionReviewModeV1 ScopedPermissionModeV1 = "review"
	ScopedPermissionSmartV1      ScopedPermissionModeV1 = "smart"
	ScopedPermissionAutonomousV1 ScopedPermissionModeV1 = "autonomous"
)

func (m ScopedPermissionModeV1) Valid() bool {
	return m == ScopedPermissionObserveV1 || m == ScopedPermissionReviewModeV1 || m == ScopedPermissionSmartV1 || m == ScopedPermissionAutonomousV1
}

const (
	ScopedPermissionVersionV1       = 1
	ScopedPermissionMaxScopeBytesV1 = 64 << 10
	ScopedPermissionMaxLifetimeV1   = 24 * time.Hour
	ScopedPermissionMaxSubjectsV1   = 32
	ScopedPermissionMaxActionsV1    = 4096
	ScopedPermissionMaxPatchBytesV1 = 64 << 20
)

var ErrScopedPermissionV1 = errors.New("invalid scoped permission review declaration")
var scopedPermissionIDV1 = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)

// ScopedPermissionSubjectV1 显式选定子运行，不能由项目路径、Agent 角色或父授权自动推导。
type ScopedPermissionSubjectV1 struct {
	WorkspaceHash      string `json:"workspace_hash"`
	TaskID             string `json:"task_id"`
	TaskRevision       uint64 `json:"task_revision"`
	SessionID          string `json:"session_id"`
	RunID              string `json:"run_id"`
	Role               string `json:"role"`
	ConfigFingerprint  string `json:"config_fingerprint"`
	ToolManifestDigest string `json:"tool_manifest_digest"`
}

func (s ScopedPermissionSubjectV1) Valid() bool {
	return ValidEvidenceDigest(s.WorkspaceHash) && ValidEvidenceDigest(s.ConfigFingerprint) && ValidEvidenceDigest(s.ToolManifestDigest) && scopedPermissionIDV1.MatchString(s.TaskID) && s.TaskRevision > 0 && scopedPermissionIDV1.MatchString(s.SessionID) && scopedPermissionIDV1.MatchString(s.RunID) && (s.Role == "worker" || s.Role == "program" || s.Role == "standalone" || s.Role == "reviewer")
}

// ScopedPermissionProgramV1 声明固定验证计划的独立命令及运行边界摘要。仅为审阅材料，
// 不能证明实际进程隔离或当次命令来自可信验证器。禁止从普通模型 argv 推导此声明。
type ScopedPermissionProgramV1 struct {
	SubjectRunID         string `json:"subject_run_id"`
	PlanDigest           string `json:"plan_digest"`
	CommandIndex         int    `json:"command_index"`
	ArgumentsDigest      string `json:"arguments_digest"`
	CWD                  string `json:"cwd"`
	WorkspaceObservation string `json:"workspace_observation"`
	ExecutableDigest     string `json:"executable_digest"`
	RunnerDigest         string `json:"runner_digest"`
	NoNetwork            bool   `json:"no_network"`
}

func (p ScopedPermissionProgramV1) Valid() bool {
	return scopedPermissionIDV1.MatchString(p.SubjectRunID) && p.CommandIndex >= 0 && p.CommandIndex < 128 && (p.CWD == "." || ValidScopedPermissionPathV1(p.CWD)) && p.NoNetwork && ValidEvidenceDigest(p.PlanDigest) && ValidEvidenceDigest(p.ArgumentsDigest) && ValidEvidenceDigest(p.WorkspaceObservation) && ValidEvidenceDigest(p.ExecutableDigest) && ValidEvidenceDigest(p.RunnerDigest)
}

// ScopedPermissionBudgetV1 是跨全部显式子运行共享的硬上限；非模型预算的替代品。
type ScopedPermissionBudgetV1 struct {
	MaxActions          uint64 `json:"max_actions"`
	MaxPatchBytes       uint64 `json:"max_patch_bytes"`
	MaxSinglePatchBytes uint64 `json:"max_single_patch_bytes"`
	MaxPrograms         uint64 `json:"max_programs"`
}

// ScopedPermissionUsageV1 来自未来可信账本的观察，不从预览推导消费、撤销或真实用户操作。
type ScopedPermissionUsageV1 struct {
	ConsumedActions    uint64 `json:"consumed_actions"`
	ConsumedPatchBytes uint64 `json:"consumed_patch_bytes"`
	ConsumedPrograms   uint64 `json:"consumed_programs"`
	Revoked            bool   `json:"revoked"`
}

func (b ScopedPermissionBudgetV1) Valid() bool {
	return b.MaxActions > 0 && b.MaxActions <= ScopedPermissionMaxActionsV1 && b.MaxPatchBytes <= ScopedPermissionMaxPatchBytesV1 && b.MaxSinglePatchBytes <= b.MaxPatchBytes && (b.MaxPatchBytes == 0) == (b.MaxSinglePatchBytes == 0) && b.MaxPrograms <= b.MaxActions && (b.MaxPatchBytes > 0 || b.MaxPrograms > 0)
}
func (b ScopedPermissionBudgetV1) CanPreview(u ScopedPermissionUsageV1, patchBytes, programs uint64) bool {
	return b.Valid() && !u.Revoked && u.ConsumedActions < b.MaxActions && u.ConsumedPatchBytes <= b.MaxPatchBytes && u.ConsumedPrograms <= b.MaxPrograms && patchBytes <= b.MaxSinglePatchBytes && patchBytes <= b.MaxPatchBytes-u.ConsumedPatchBytes && programs <= b.MaxPrograms-u.ConsumedPrograms
}

// ScopedPermissionPatchRootV1 将路径范围绑定到确切子运行。
type ScopedPermissionPatchRootV1 struct {
	SubjectRunID string `json:"subject_run_id"`
	Path         string `json:"path"`
}

// ScopedPermissionReviewV1 是有界用户审阅声明，非授权或执行凭证。项目/Goal/会话
// 只决定审阅归属；Subjects 是冻结的确切运行名单，不允许隐式扩大到未来子任务。
type ScopedPermissionReviewV1 struct {
	Version           int                           `json:"version"`
	Mode              ScopedPermissionModeV1        `json:"mode"`
	ScopeKind         string                        `json:"scope_kind"`
	ScopeID           string                        `json:"scope_id"`
	ScopeRevision     uint64                        `json:"scope_revision"`
	ScopeAnchorDigest string                        `json:"scope_anchor_digest"`
	IssuedAt          time.Time                     `json:"issued_at"`
	ExpiresAt         time.Time                     `json:"expires_at"`
	Subjects          []ScopedPermissionSubjectV1   `json:"subjects"`
	PatchRoots        []ScopedPermissionPatchRootV1 `json:"patch_roots"`
	Programs          []ScopedPermissionProgramV1   `json:"programs"`
	Budget            ScopedPermissionBudgetV1      `json:"budget"`
}

// ValidScopedPermissionPathV1 只接收确定的相对路径；实际物理身份与链接需宿主另核。
func ValidScopedPermissionPathV1(v string) bool {
	if len(v) == 0 || len(v) > 512 || path.IsAbs(v) || path.Clean(v) != v || strings.ContainsAny(v, "\\:\x00\r\n\t") || v == "." || strings.HasPrefix(v, "../") || v == ".." {
		return false
	}
	for _, part := range strings.Split(v, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.TrimSpace(part) != part {
			return false
		}
	}
	return true
}
func (p ScopedPermissionReviewV1) Validate() error {
	if p.Version != ScopedPermissionVersionV1 || (p.Mode != ScopedPermissionSmartV1 && p.Mode != ScopedPermissionAutonomousV1) || (p.ScopeKind != "project" && p.ScopeKind != "goal" && p.ScopeKind != "session") || !scopedPermissionIDV1.MatchString(p.ScopeID) || p.ScopeRevision == 0 || !ValidEvidenceDigest(p.ScopeAnchorDigest) || p.IssuedAt.IsZero() || p.IssuedAt.Location() != time.UTC || p.ExpiresAt.Location() != time.UTC || !p.ExpiresAt.After(p.IssuedAt) || p.ExpiresAt.Sub(p.IssuedAt) > ScopedPermissionMaxLifetimeV1 || !p.Budget.Valid() || len(p.Subjects) == 0 || len(p.Subjects) > ScopedPermissionMaxSubjectsV1 || len(p.PatchRoots) > 64 || len(p.Programs) > 128 || ((len(p.PatchRoots) > 0) != (p.Budget.MaxPatchBytes > 0)) || ((len(p.Programs) > 0) != (p.Budget.MaxPrograms > 0)) {
		return ErrScopedPermissionV1
	}
	subjects := make(map[string]ScopedPermissionSubjectV1, len(p.Subjects))
	for _, s := range p.Subjects {
		if !s.Valid() || (p.ScopeKind == "session" && s.SessionID != p.ScopeID) {
			return ErrScopedPermissionV1
		}
		if _, ok := subjects[s.RunID]; ok {
			return ErrScopedPermissionV1
		}
		subjects[s.RunID] = s
	}
	roots := map[ScopedPermissionPatchRootV1]bool{}
	for _, r := range p.PatchRoots {
		role := subjects[r.SubjectRunID].Role
		if !ValidScopedPermissionPathV1(r.Path) || roots[r] || (role != "worker" && role != "standalone") {
			return ErrScopedPermissionV1
		}
		roots[r] = true
	}
	type key struct {
		run, plan string
		index     int
	}
	seen := map[key]bool{}
	for _, v := range p.Programs {
		k := key{v.SubjectRunID, v.PlanDigest, v.CommandIndex}
		if !v.Valid() || seen[k] || subjects[v.SubjectRunID].Role != "program" {
			return ErrScopedPermissionV1
		}
		seen[k] = true
	}
	return nil
}
func (p ScopedPermissionReviewV1) ContainsSubject(s ScopedPermissionSubjectV1) bool {
	if !s.Valid() {
		return false
	}
	for _, v := range p.Subjects {
		if v == s {
			return true
		}
	}
	return false
}
func (p ScopedPermissionReviewV1) ContainsPatchPath(runID, v string) bool {
	if !ValidScopedPermissionPathV1(v) {
		return false
	}
	for _, r := range p.PatchRoots {
		if r.SubjectRunID == runID && (v == r.Path || strings.HasPrefix(v, r.Path+"/")) {
			return true
		}
	}
	return false
}
func (p ScopedPermissionReviewV1) ContainsProgram(v ScopedPermissionProgramV1) bool {
	if !v.Valid() {
		return false
	}
	for _, f := range p.Programs {
		if f == v {
			return true
		}
	}
	return false
}
func (p ScopedPermissionReviewV1) ActiveAt(now time.Time) bool {
	return !now.IsZero() && !now.Before(p.IssuedAt) && now.Before(p.ExpiresAt)
}
func (p ScopedPermissionReviewV1) ReviewDigest() (string, error) {
	if _, e := EncodeScopedPermissionReviewV1(p); e != nil {
		return "", e
	}
	return canonicaljson.Fingerprint("yifold-scoped-permission-review-v1", p)
}
func EncodeScopedPermissionReviewV1(p ScopedPermissionReviewV1) ([]byte, error) {
	if e := p.Validate(); e != nil {
		return nil, e
	}
	b, e := canonicaljson.Marshal(p)
	if e != nil || len(b) > ScopedPermissionMaxScopeBytesV1 {
		return nil, ErrScopedPermissionV1
	}
	return b, nil
}
func DecodeScopedPermissionReviewV1(b []byte) (ScopedPermissionReviewV1, error) {
	var p ScopedPermissionReviewV1
	if len(b) == 0 || len(b) > ScopedPermissionMaxScopeBytesV1 {
		return p, ErrScopedPermissionV1
	}
	n, e := canonicaljson.NormalizeObjectMembers(b)
	if e != nil || json.Unmarshal(n, &p) != nil {
		return p, ErrScopedPermissionV1
	}
	typed, e := EncodeScopedPermissionReviewV1(p)
	if e != nil || !bytes.Equal(n, typed) {
		return ScopedPermissionReviewV1{}, ErrScopedPermissionV1
	}
	return p, nil
}

// ScopedPermissionAttentionV1 是真实审计的计数视图；预览不会增加计数或把预计节省当事实。
type ScopedPermissionAttentionV1 struct {
	GoalID          string `json:"goal_id"`
	GoalRevision    uint64 `json:"goal_revision"`
	ManualAsks      uint64 `json:"manual_asks"`
	ScopedDecisions uint64 `json:"scoped_decisions"`
}
