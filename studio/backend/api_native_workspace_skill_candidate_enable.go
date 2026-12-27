// [INPUT]: 原已停用安装包精确冷读摘要、当前工作区及用户另行明确启用许可。
// [OUTPUT]: 原包明确启用回执或未知，仅原名冷读继续核对。
// [POS]: 不安装、不加载/执行技能、不调用模型、不自动重试。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

type NativeWorkspaceSkillCandidateEnableRequest struct {
	Workspace     string `json:"workspace"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	AllowEnable   bool   `json:"allow_enable"`
}

type NativeWorkspaceSkillCandidateEnableAck struct {
	Status        string `json:"status"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	ErrorCode     string `json:"error_code,omitempty"`
}

const CodeWorkspaceSkillCandidateEnableUnconfirmed = "workspace_skill_candidate_enable_unconfirmed"

func (q NativeWorkspaceSkillCandidateEnableRequest) selection() app.WorkspaceSkillCandidateInstallSelection {
	return app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes}
}

func nativeWorkspaceSkillCandidateEnableRequestOK(q NativeWorkspaceSkillCandidateEnableRequest) bool {
	return nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest{Workspace: q.Workspace, Name: q.Name}) &&
		q.selection().Valid() && q.AllowEnable
}
func (q *NativeWorkspaceSkillCandidateEnableRequest) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_enable"}) != nil {
		return errInvalid("候选技能启用需要原停用包身份及明确许可")
	}
	type plain NativeWorkspaceSkillCandidateEnableRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateEnableRequestOK(NativeWorkspaceSkillCandidateEnableRequest(decoded)) {
		return errInvalid("候选技能启用请求无法核对")
	}
	*q = NativeWorkspaceSkillCandidateEnableRequest(decoded)
	return nil
}
func nativeWorkspaceSkillCandidateEnableAck(q NativeWorkspaceSkillCandidateEnableRequest, status, code string) NativeWorkspaceSkillCandidateEnableAck {
	return NativeWorkspaceSkillCandidateEnableAck{Status: status, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest,
		PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, ErrorCode: code}
}
func (service *Service) NativeWorkspaceSkillCandidateEnableAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

func (service *Service) EnableWorkspaceSkillCandidateNative(ctx context.Context, q NativeWorkspaceSkillCandidateEnableRequest) (NativeWorkspaceSkillCandidateEnableAck, error) {
	var empty NativeWorkspaceSkillCandidateEnableAck
	if !service.NativeWorkspaceSkillCandidateEnableAvailable(ctx) || !nativeWorkspaceSkillCandidateEnableRequestOK(q) {
		return empty, errInvalid("仅原生桌面可单独确认原停用候选技能的启用")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := errInvalid("原工作区或停用候选技能身份无法核实，请冷核对当前状态")
	canonical, err := filepath.EvalSymlinks(q.Workspace)
	if err != nil || canonical != q.Workspace || ctx.Err() != nil {
		return empty, fail
	}
	before, err := os.Lstat(canonical)
	if err != nil || !before.IsDir() {
		return empty, fail
	}
	current := func() bool {
		after, err := os.Lstat(canonical)
		return err == nil && after.IsDir() && os.SameFile(before, after)
	}
	cfg, err := loadConfiguration(canonical, "")
	if err != nil || !current() || ctx.Err() != nil {
		return empty, fail
	}
	unknown := nativeWorkspaceSkillCandidateEnableAck(q, "unconfirmed", CodeWorkspaceSkillCandidateEnableUnconfirmed)
	result, err := service.api.service.EnableWorkspaceSkillCandidate(ctx, canonical, cfg, q.selection())
	if errors.Is(err, app.ErrWorkspaceSkillCandidateEnableUnconfirmed) || ctx.Err() != nil {
		return unknown, nil
	}
	if err != nil {
		return empty, fail
	}
	if result != q.selection() || !current() {
		return unknown, nil
	}
	return nativeWorkspaceSkillCandidateEnableAck(q, "enabled", ""), nil
}
