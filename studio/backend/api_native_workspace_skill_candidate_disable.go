// [INPUT]: 原已启用安装包精确冷读摘要、当前工作区及用户另行明确停用许可。
// [OUTPUT]: 原包明确停用回执或未知，仅原名冷读继续核对。
// [POS]: 不删除包、不停止已运行任务或技能、不调用模型、不自动重试。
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

type NativeWorkspaceSkillCandidateDisableRequest struct {
	Workspace     string `json:"workspace"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	AllowDisable  bool   `json:"allow_disable"`
}

type NativeWorkspaceSkillCandidateDisableAck struct {
	Status        string `json:"status"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	ErrorCode     string `json:"error_code,omitempty"`
}

const CodeWorkspaceSkillCandidateDisableUnconfirmed = "workspace_skill_candidate_disable_unconfirmed"

func (q NativeWorkspaceSkillCandidateDisableRequest) selection() app.WorkspaceSkillCandidateInstallSelection {
	return app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes}
}

func nativeWorkspaceSkillCandidateDisableRequestOK(q NativeWorkspaceSkillCandidateDisableRequest) bool {
	return nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest{Workspace: q.Workspace, Name: q.Name}) &&
		q.selection().Valid() && q.AllowDisable
}
func (q *NativeWorkspaceSkillCandidateDisableRequest) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_disable"}) != nil {
		return errInvalid("候选技能停用需要原已启用包身份及明确许可")
	}
	type plain NativeWorkspaceSkillCandidateDisableRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateDisableRequestOK(NativeWorkspaceSkillCandidateDisableRequest(decoded)) {
		return errInvalid("候选技能停用请求无法核对")
	}
	*q = NativeWorkspaceSkillCandidateDisableRequest(decoded)
	return nil
}
func nativeWorkspaceSkillCandidateDisableAck(q NativeWorkspaceSkillCandidateDisableRequest, status, code string) NativeWorkspaceSkillCandidateDisableAck {
	return NativeWorkspaceSkillCandidateDisableAck{Status: status, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest,
		PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, ErrorCode: code}
}
func (service *Service) NativeWorkspaceSkillCandidateDisableAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

func (service *Service) DisableWorkspaceSkillCandidateNative(ctx context.Context, q NativeWorkspaceSkillCandidateDisableRequest) (NativeWorkspaceSkillCandidateDisableAck, error) {
	var empty NativeWorkspaceSkillCandidateDisableAck
	if !service.NativeWorkspaceSkillCandidateDisableAvailable(ctx) || !nativeWorkspaceSkillCandidateDisableRequestOK(q) {
		return empty, errInvalid("仅原生桌面可单独确认原已启用候选技能的停用")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := errInvalid("原工作区或已启用候选技能身份无法核实，请冷核对当前状态")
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
	// 精确本机停用不需要模型或技能发现配置。
	if !current() || ctx.Err() != nil {
		return empty, fail
	}
	unknown := nativeWorkspaceSkillCandidateDisableAck(q, "unconfirmed", CodeWorkspaceSkillCandidateDisableUnconfirmed)
	result, err := service.api.service.DisableWorkspaceSkillCandidate(ctx, canonical, q.selection())
	if errors.Is(err, app.ErrWorkspaceSkillCandidateDisableUnconfirmed) || ctx.Err() != nil {
		return unknown, nil
	}
	if err != nil {
		return empty, fail
	}
	if result != q.selection() || !current() {
		return unknown, nil
	}
	return nativeWorkspaceSkillCandidateDisableAck(q, "disabled", ""), nil
}
