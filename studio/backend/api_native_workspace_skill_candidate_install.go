// [INPUT]: 原只读候选摘要、当前本机工作区及用户另行明确停用安装许可。
// [OUTPUT]: 原包禁用发布回执或未知；原名精确冷状态独立于安装归属。
// [POS]: 不接收来源路径/状态目录，不启用、不执行、不自动重试。
package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeWorkspaceSkillCandidateInstallRequest struct {
	Workspace            string `json:"workspace"`
	WorkspaceHash        string `json:"workspace_hash"`
	Name                 string `json:"name"`
	PackageDigest        string `json:"package_digest"`
	PackageFiles         int    `json:"package_files"`
	PackageBytes         int64  `json:"package_bytes"`
	AllowInstallDisabled bool   `json:"allow_install_disabled"`
}

type NativeWorkspaceSkillCandidateInstallAck struct {
	Status        string `json:"status"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
	PackageFiles  int    `json:"package_files"`
	PackageBytes  int64  `json:"package_bytes"`
	ErrorCode     string `json:"error_code,omitempty"`
}

type NativeWorkspaceSkillCandidateInstallReadRequest struct {
	Workspace     string `json:"workspace"`
	WorkspaceHash string `json:"workspace_hash"`
	Name          string `json:"name"`
	PackageDigest string `json:"package_digest"`
}

const CodeWorkspaceSkillCandidateInstallUnconfirmed = "workspace_skill_candidate_install_unconfirmed"

func (q NativeWorkspaceSkillCandidateInstallRequest) selection() app.WorkspaceSkillCandidateInstallSelection {
	return app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest,
		PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes}
}

func nativeWorkspaceSkillCandidateInstallRequestOK(q NativeWorkspaceSkillCandidateInstallRequest) bool {
	return nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest{Workspace: q.Workspace, Name: q.Name}) &&
		q.selection().Valid() && q.AllowInstallDisabled
}
func nativeWorkspaceSkillCandidateInstallReadOK(q NativeWorkspaceSkillCandidateInstallReadRequest) bool {
	return nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest{Workspace: q.Workspace, Name: q.Name}) &&
		contract.ValidEvidenceDigest(q.WorkspaceHash) && contract.ValidEvidenceDigest(q.PackageDigest)
}
func (q *NativeWorkspaceSkillCandidateInstallRequest) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "allow_install_disabled"}) != nil {
		return errInvalid("候选技能停用安装需要原审阅身份及明确许可")
	}
	type plain NativeWorkspaceSkillCandidateInstallRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateInstallRequestOK(NativeWorkspaceSkillCandidateInstallRequest(decoded)) {
		return errInvalid("候选技能停用安装请求无法核对")
	}
	*q = NativeWorkspaceSkillCandidateInstallRequest(decoded)
	return nil
}
func (q *NativeWorkspaceSkillCandidateInstallReadRequest) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "workspace_hash", "name", "package_digest"}) != nil {
		return errInvalid("候选技能冷状态核对需要原身份")
	}
	type plain NativeWorkspaceSkillCandidateInstallReadRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateInstallReadOK(NativeWorkspaceSkillCandidateInstallReadRequest(decoded)) {
		return errInvalid("候选技能冷状态请求无法核对")
	}
	*q = NativeWorkspaceSkillCandidateInstallReadRequest(decoded)
	return nil
}
func nativeWorkspaceSkillCandidateInstallAck(q NativeWorkspaceSkillCandidateInstallRequest, status, code string) NativeWorkspaceSkillCandidateInstallAck {
	return NativeWorkspaceSkillCandidateInstallAck{Status: status, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest,
		PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, ErrorCode: code}
}

func (service *Service) NativeWorkspaceSkillCandidateInstallAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

// The only mutation is the explicit disabled publication through the existing
// App lock/no-replace path. Uncertain success is never retried or upgraded.
func (service *Service) InstallWorkspaceSkillCandidateDisabledNative(ctx context.Context, q NativeWorkspaceSkillCandidateInstallRequest) (NativeWorkspaceSkillCandidateInstallAck, error) {
	var empty NativeWorkspaceSkillCandidateInstallAck
	if !service.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !nativeWorkspaceSkillCandidateInstallRequestOK(q) {
		return empty, errInvalid("仅原生桌面可确认原已审候选的停用安装")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := errInvalid("原工作区或候选身份无法核实，请核对原候选和本机状态")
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
	unknown := nativeWorkspaceSkillCandidateInstallAck(q, "unconfirmed", CodeWorkspaceSkillCandidateInstallUnconfirmed)
	result, err := service.api.service.InstallWorkspaceSkillCandidateDisabled(ctx, canonical, cfg, q.selection())
	if errors.Is(err, app.ErrWorkspaceSkillCandidateInstallUnconfirmed) || ctx.Err() != nil {
		return unknown, nil
	}
	if err != nil {
		return empty, fail
	}
	if result != q.selection() || !current() {
		return unknown, nil
	}
	return nativeWorkspaceSkillCandidateInstallAck(q, "installed_disabled", ""), nil
}

func (service *Service) ReadWorkspaceSkillCandidateInstallNative(ctx context.Context, q NativeWorkspaceSkillCandidateInstallReadRequest) (app.WorkspaceSkillCandidateInstallObservation, error) {
	var empty app.WorkspaceSkillCandidateInstallObservation
	if !service.NativeWorkspaceSkillCandidateInstallAvailable(ctx) || !nativeWorkspaceSkillCandidateInstallReadOK(q) {
		return empty, errInvalid("仅原生桌面可冷核对原候选技能身份")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	// Unlike install, cold observation never reads model/skill configuration.
	observed, err := service.api.service.ReadWorkspaceSkillCandidateInstall(ctx, q.Workspace, q.WorkspaceHash, q.Name, q.PackageDigest)
	if err != nil || observed.WorkspaceHash != q.WorkspaceHash || observed.Name != q.Name || observed.PackageDigest != q.PackageDigest {
		return empty, errInvalid("原候选技能状态无法核对")
	}
	unknown := app.WorkspaceSkillCandidateInstallObservation{Status: "unconfirmed", WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest}
	if ctx.Err() != nil || observed.Status == "unconfirmed" {
		return unknown, nil
	}
	actual := app.WorkspaceSkillCandidateInstallSelection{WorkspaceHash: observed.WorkspaceHash, Name: observed.Name, PackageDigest: observed.PackageDigest,
		PackageFiles: observed.PackageFiles, PackageBytes: observed.PackageBytes}
	if observed.Status != "present" || observed.Enabled == nil || !actual.Valid() {
		return unknown, nil
	}
	return observed, nil
}
