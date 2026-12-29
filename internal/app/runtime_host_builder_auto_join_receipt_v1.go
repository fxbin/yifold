// 原 AutoJoin 后台启动使用独立一次性记录，不把领取解释为进程存活。
package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const builderAutoJoinHostModeV1 = "detached_builder_auto_join_v1"
const builderAutoJoinHostReviewLimitV1 = 32 * 1024
const builderAutoJoinHostConfigLimitV1 = 64 * 1024

// BuilderAutoJoinHostReceiptV1 仅是后台领取记录及可独立核实的原团队业务事实。
type BuilderAutoJoinHostReceiptV1 struct {
	Mode                  string                          `json:"mode"`
	Status                string                          `json:"status"`
	LaunchID              string                          `json:"launch_id"`
	WorkspaceHash         string                          `json:"workspace_hash"`
	ReviewDigest          string                          `json:"review_digest"`
	LaunchDigest          string                          `json:"launch_digest"`
	ExpiresAt             time.Time                       `json:"expires_at"`
	RootRunIDs            [2]domain.RunID                 `json:"root_run_ids"`
	JoinRunID             domain.RunID                    `json:"join_run_id"`
	TotalMaxModelRequests uint64                          `json:"total_max_model_requests"`
	Team                  *BuilderAgentParallelJoinViewV1 `json:"team,omitempty"`
}

type builderAutoJoinHostFilePinV1 struct {
	PathDigest string `json:"path_digest"`
	Identity   string `json:"identity"`
	RawDigest  string `json:"raw_digest"`
}

type builderAutoJoinHostLaunchV1 struct {
	Version                 int                                         `json:"version"`
	Mode                    string                                      `json:"mode"`
	WorkspaceHash           string                                      `json:"workspace_hash"`
	ScopeDigest             string                                      `json:"scope_digest"`
	LaunchID                string                                      `json:"launch_id"`
	ReviewDigest            string                                      `json:"review_digest"`
	ConfigFingerprint       string                                      `json:"config_fingerprint"`
	WorkerConfigFingerprint string                                      `json:"worker_config_fingerprint"`
	AdmissionDigest         string                                      `json:"admission_digest"`
	BaseIdentity            string                                      `json:"base_identity"`
	LockIdentity            string                                      `json:"lock_identity"`
	HomeIdentity            string                                      `json:"home_identity"`
	HomePathDigest          string                                      `json:"home_path_digest"`
	Review                  builderAutoJoinHostFilePinV1                `json:"review"`
	Config                  builderAutoJoinHostFilePinV1                `json:"config"`
	RootClaims              [2]workflow.BuilderAgentParallelRootClaimV1 `json:"root_claims"`
	Join                    workflow.BuilderAgentParallelRootClaimV1    `json:"join"`
	TotalMaxModelRequests   uint64                                      `json:"total_max_model_requests"`
	CreatedAt               time.Time                                   `json:"created_at"`
	ExpiresAt               time.Time                                   `json:"expires_at"`
	NonceDigest             string                                      `json:"nonce_digest"`
	LaunchDigest            string                                      `json:"launch_digest"`
}

type builderAutoJoinHostConsumeV1 struct {
	Mode         string    `json:"mode"`
	LaunchDigest string    `json:"launch_digest"`
	At           time.Time `json:"at"`
}

type builderAutoJoinHostWitnessV1 struct {
	launch                 builderAutoJoinHostLaunchV1
	launchPin, consumePin  goalSequenceFilePinV2
	reviewPath, configPath string
}

// 固定源 LaunchID 的单一槽，不能通过新 review digest 或 nonce 重领。
func builderAutoJoinHostNamesV1(launchID string) (string, string) {
	prefix := "builder-auto-join-" + strings.TrimPrefix(residentDigest([]byte(launchID)), "sha256:")
	return prefix + "-launch.v1", prefix + "-consume.v1"
}

// The original private 32-byte nonce is never persisted or returned.
func builderAutoJoinHostNonceV1(value string) (string, error) {
	raw, e := hex.DecodeString(value)
	if e != nil || len(raw) != 32 || hex.EncodeToString(raw) != value {
		return "", ErrTaskConflict
	}
	return residentDigest(raw), nil
}

func builderAutoJoinHostDigestV1(l builderAutoJoinHostLaunchV1) (string, error) {
	l.LaunchDigest = ""
	return canonicaljson.Fingerprint("yifold.builder-auto-join-host.launch.v1", l)
}

func (l builderAutoJoinHostLaunchV1) receipt(status string) BuilderAutoJoinHostReceiptV1 {
	return BuilderAutoJoinHostReceiptV1{Mode: l.Mode, Status: status, LaunchID: l.LaunchID,
		WorkspaceHash: l.WorkspaceHash, ReviewDigest: l.ReviewDigest, LaunchDigest: l.LaunchDigest, ExpiresAt: l.ExpiresAt,
		RootRunIDs: [2]domain.RunID{l.RootClaims[0].RunID, l.RootClaims[1].RunID}, JoinRunID: l.Join.RunID,
		TotalMaxModelRequests: l.TotalMaxModelRequests}
}

func builderAutoJoinHostRecordValidV1(l builderAutoJoinHostLaunchV1, s builderParallelScopeV1, launch, review, expected string) bool {
	d, e := builderAutoJoinHostDigestV1(l)
	if e != nil || !contract.ValidEvidenceDigest(d) || l.LaunchDigest != d || expected != "" && expected != d ||
		l.Version != 1 || l.Mode != builderAutoJoinHostModeV1 || l.WorkspaceHash != s.hash || l.ScopeDigest != s.digest ||
		l.LaunchID != launch || !workflow.DefinitionID(launch).Valid() || l.ReviewDigest != review ||
		l.CreatedAt.IsZero() || l.CreatedAt.Location() != time.UTC || l.ExpiresAt.Location() != time.UTC ||
		!l.CreatedAt.Before(l.ExpiresAt) || l.ExpiresAt.Sub(l.CreatedAt) > 180*time.Second || l.CreatedAt.After(time.Now().UTC()) {
		return false
	}
	for _, digest := range []string{l.ReviewDigest, l.ConfigFingerprint, l.WorkerConfigFingerprint, l.AdmissionDigest,
		l.NonceDigest, l.BaseIdentity, l.LockIdentity, l.HomeIdentity, l.HomePathDigest, l.Review.PathDigest, l.Review.Identity, l.Review.RawDigest,
		l.Config.PathDigest, l.Config.Identity, l.Config.RawDigest} {
		if !contract.ValidEvidenceDigest(digest) {
			return false
		}
	}
	ids, sessions, creations := map[domain.RunID]bool{}, map[string]bool{}, map[string]bool{}
	for _, member := range []workflow.BuilderAgentParallelRootClaimV1{l.RootClaims[0], l.RootClaims[1], l.Join} {
		if member.RunID == "" || member.SessionID == "" || member.CreationEventID == "" || !workflow.DefinitionID(member.StepID).Valid() ||
			!contract.ValidEvidenceDigest(member.GoalDigest) || ids[member.RunID] || sessions[member.SessionID] || creations[member.CreationEventID] ||
			member.Allowance == 0 || member.Allowance > 4 {
			return false
		}
		ids[member.RunID], sessions[member.SessionID], creations[member.CreationEventID] = true, true, true
	}
	return l.Join.Allowance == 1 && l.RootClaims[0].StepID != l.RootClaims[1].StepID && l.Join.StepID != l.RootClaims[0].StepID &&
		l.Join.StepID != l.RootClaims[1].StepID && l.TotalMaxModelRequests == l.RootClaims[0].Allowance+l.RootClaims[1].Allowance+1 &&
		l.TotalMaxModelRequests <= 9
}

func builderAutoJoinHostClaimMatchesV1(l builderAutoJoinHostLaunchV1, c workflow.BuilderAgentParallelRootsClaimV1) bool {
	deadline, e := workflow.BuilderAgentParallelAutoJoinDeadlineV1(c)
	reviewed, re := time.Parse(time.RFC3339Nano, c.ReviewedAt)
	return e == nil && re == nil && c.AutoJoin != nil && c.LaunchID == l.LaunchID && c.ScopeDigest == l.ScopeDigest &&
		c.ReviewDigest == l.ReviewDigest && c.ConfigFingerprint == l.ConfigFingerprint &&
		c.WorkerConfigFingerprint == l.WorkerConfigFingerprint && c.AdmissionDigest == l.AdmissionDigest &&
		c.Claims == l.RootClaims && c.AutoJoin.Join == l.Join && c.AutoJoin.TotalMaxModelRequests == l.TotalMaxModelRequests &&
		l.ExpiresAt.Equal(deadline) && !l.CreatedAt.Before(reviewed)
}

func builderAutoJoinHostConsumeMatchesV1(m builderAutoJoinHostConsumeV1, l builderAutoJoinHostLaunchV1) bool {
	return m.Mode == l.Mode && m.LaunchDigest == l.LaunchDigest && m.At.Location() == time.UTC &&
		!m.At.Before(l.CreatedAt) && m.At.Before(l.ExpiresAt) && !m.At.After(time.Now().UTC())
}

// 查找时仅扫描私有控制目录的一层名字；大小写别名、不足以证明不存在均拒绝。
func builderAutoJoinHostLiteralStateV1(base *os.Root, name string) (bool, error) {
	d, e := base.Open(".")
	if e != nil {
		return false, e
	}
	defer d.Close()
	found := false
	count := 0
	for {
		rows, e := d.ReadDir(128)
		if e != nil && !errors.Is(e, io.EOF) {
			return false, e
		}
		for _, row := range rows {
			count++
			if count > acceptedJoinLiteralEntryLimitV1 {
				return false, ErrTaskConflict
			}
			if strings.EqualFold(row.Name(), name) {
				if row.Name() != name || found {
					return false, ErrTaskConflict
				}
				found = true
			}
		}
		if errors.Is(e, io.EOF) {
			break
		}
	}
	_, e = base.Lstat(name)
	if found && e != nil || !found && !errors.Is(e, os.ErrNotExist) {
		return false, ErrTaskConflict
	}
	return found, nil
}

func builderAutoJoinHostReadPinV1[T any](base *os.Root, name string) (T, goalSequenceFilePinV2, error) {
	var zero T
	found, e := builderAutoJoinHostLiteralStateV1(base, name)
	if e != nil || !found {
		return zero, goalSequenceFilePinV2{}, ErrTaskConflict
	}
	got, pin, e := goalWatchReadV1[T](base, name)
	found, se := builderAutoJoinHostLiteralStateV1(base, name)
	if e != nil || se != nil || !found || !goalWatchPinOKV1(base, pin) {
		return zero, goalSequenceFilePinV2{}, ErrTaskConflict
	}
	return got, pin, nil
}

func builderAutoJoinHostPinCurrentV1(base *os.Root, pin goalSequenceFilePinV2) bool {
	found, e := builderAutoJoinHostLiteralStateV1(base, pin.Name)
	return e == nil && found && goalWatchPinOKV1(base, pin)
}

// 只读取明确提供的私有审阅/配置文件；不记录正文、路径原文或凭据。
func builderAutoJoinHostFileV1(path string, limit int64) (builderAutoJoinHostFilePinV1, []byte, error) {
	var zero builderAutoJoinHostFilePinV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, nil, ErrTaskConflict
	}
	parent, pi, e := reviewedSkillPhysicalDirectory(filepath.Dir(path))
	if e != nil || parent != filepath.Dir(path) {
		return zero, nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(parent)
	if e != nil {
		return zero, nil, e
	}
	defer root.Close()
	actual, e := root.Stat(".")
	name := filepath.Base(path)
	before, be := root.Lstat(name)
	physical, pe := filepath.EvalSymlinks(path)
	if e != nil || be != nil || pe != nil || physical != path || !os.SameFile(pi, actual) ||
		!detachedObservationFileInfo(before) || !acceptedJoinLiteralNameV1(root, name) {
		return zero, nil, ErrTaskConflict
	}
	raw, e := hostctrl.ReadReceipt(root, name, limit)
	after, ae := root.Lstat(name)
	if e != nil || ae != nil || !detachedObservationFileInfo(after) || !os.SameFile(before, after) ||
		before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) ||
		int64(len(raw)) != before.Size() || len(raw) == 0 || !utf8.Valid(raw) || !reviewedSkillSameDirectory(parent, pi) ||
		!acceptedJoinLiteralNameV1(root, name) {
		return zero, nil, ErrTaskConflict
	}
	id := goalWatchObjectIdentityV1(before)
	if !contract.ValidEvidenceDigest(id) {
		return zero, nil, ErrTaskConflict
	}
	return builderAutoJoinHostFilePinV1{residentDigest([]byte(path)), id, residentDigest(raw)}, raw, nil
}

func builderAutoJoinHostReviewedFileV1(path, expected string) (builderAutoJoinHostFilePinV1, BuilderAgentParallelRootsReviewV1, error) {
	var z BuilderAgentParallelRootsReviewV1
	pin, raw, e := builderAutoJoinHostFileV1(path, builderAutoJoinHostReviewLimitV1)
	if e != nil {
		return pin, z, e
	}
	normal, e := canonicaljson.Marshal(json.RawMessage(raw))
	if e != nil || json.Unmarshal(normal, &z) != nil || z.Claim.ReviewDigest != expected {
		return pin, BuilderAgentParallelRootsReviewV1{}, ErrTaskConflict
	}
	canonical, e := canonicaljson.Marshal(z)
	if e != nil || !bytes.Equal(canonical, normal) {
		return pin, BuilderAgentParallelRootsReviewV1{}, ErrTaskConflict
	}
	return pin, z, nil
}

// 旧普通前台入口在非支持平台保持原有行为。
func builderAutoJoinHostAllowedV1(ctx context.Context, s builderParallelScopeV1, c workflow.BuilderAgentParallelRootsClaimV1, w *builderAutoJoinHostWitnessV1) error {
	if !goalWatchPlatformV1() {
		if w == nil {
			return nil
		}
		return ErrTaskConflict
	}
	if ctx == nil || ctx.Err() != nil || !s.unchanged() || !workflow.DefinitionID(c.LaunchID).Valid() {
		return ErrTaskConflict
	}
	// The detached scope cannot ever reserve when state is a workspace ancestor.
	// Preserve the historical foreground contract for this exact physical shape.
	if w == nil && s.scope.StateDir != s.scope.Workspace && hostctrl.PathWithin(s.scope.StateDir, s.scope.Workspace) {
		return nil
	}
	control, e := ResolveRuntimeHostControlScope(s.scope.Workspace, s.scope.StateDir)
	if e != nil {
		return e
	}
	base, e := control.OpenRuntimeHostControlBase(false)
	if errors.Is(e, os.ErrNotExist) && w == nil && s.unchanged() {
		return nil
	}
	if e != nil {
		return e
	}
	defer base.Close()
	ln, cn := builderAutoJoinHostNamesV1(c.LaunchID)
	if w == nil {
		a, ae := builderAutoJoinHostLiteralStateV1(base, ln)
		b, be := builderAutoJoinHostLiteralStateV1(base, cn)
		if ae != nil || be != nil || a || b || !s.unchanged() {
			return ErrTaskConflict
		}
		return nil
	}
	l := w.launch
	if !builderAutoJoinHostRecordValidV1(l, s, c.LaunchID, c.ReviewDigest, l.LaunchDigest) ||
		!builderAutoJoinHostClaimMatchesV1(l, c) || !builderParallelAutoGrantLiveV1(ctx, c) ||
		!builderAutoJoinHostPhysicalV1(base, s, l) ||
		w.launchPin.Name != ln || w.consumePin.Name != cn ||
		!builderAutoJoinHostPinCurrentV1(base, w.launchPin) || !builderAutoJoinHostPinCurrentV1(base, w.consumePin) {
		return ErrTaskConflict
	}
	rp, cp, home, hp, e := builderAutoJoinHostInputPinsV1(s, c, w.reviewPath, w.configPath)
	if e != nil || rp != l.Review || cp != l.Config || home != l.HomeIdentity || hp != l.HomePathDigest ||
		!builderAutoJoinHostPhysicalV1(base, s, l) || !builderAutoJoinHostPinCurrentV1(base, w.launchPin) ||
		!builderAutoJoinHostPinCurrentV1(base, w.consumePin) || !builderParallelAutoGrantLiveV1(ctx, c) {
		return ErrTaskConflict
	}
	return nil
}
