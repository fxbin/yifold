// [INPUT]: 用户已核对的原本机候选和明确源 Task/标准坐标。
// [OUTPUT]: 原 App 只读历史文件与当前包同一性回执。
// [POS]: 不赋予安装、启用、验证或执行权限，不读取任意源路径。
package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeWorkspaceSkillCandidateSourceReviewRequest 只接受原默认状态下明确的任务来源。
type NativeWorkspaceSkillCandidateSourceReviewRequest struct {
	Workspace          string `json:"workspace"`
	WorkspaceHash      string `json:"workspace_hash"`
	Name               string `json:"name"`
	PackageDigest      string `json:"package_digest"`
	PackageFiles       int    `json:"package_files"`
	PackageBytes       int64  `json:"package_bytes"`
	SourceTaskID       string `json:"source_task_id"`
	SourceTaskRevision uint64 `json:"source_task_revision"`
	SourceCriterionID  string `json:"source_criterion_id"`
}

func (q NativeWorkspaceSkillCandidateSourceReviewRequest) appQuery() app.WorkspaceSkillCandidateSourceQuery {
	return app.WorkspaceSkillCandidateSourceQuery{
		WorkspaceSkillCandidateInstallSelection: app.WorkspaceSkillCandidateInstallSelection{
			WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes,
		},
		SourceTaskID: app.TaskID(q.SourceTaskID), SourceTaskRevision: q.SourceTaskRevision, SourceCriterionID: q.SourceCriterionID,
	}
}

func nativeWorkspaceSkillCandidateSourceRequestOK(q NativeWorkspaceSkillCandidateSourceReviewRequest) bool {
	return nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest{Workspace: q.Workspace, Name: q.Name}) && q.appQuery().Valid()
}

func (q *NativeWorkspaceSkillCandidateSourceReviewRequest) UnmarshalJSON(raw []byte) error {
	invalid := errInvalid("候选来源核对需要明确当前包与原任务标准")
	fields := []string{"workspace", "workspace_hash", "name", "package_digest", "package_files", "package_bytes", "source_task_id", "source_task_revision", "source_criterion_id"}
	if len(raw) > 16384 || nativeGoalMemoryStartExactJSON(raw, fields) != nil {
		return invalid
	}
	type plain NativeWorkspaceSkillCandidateSourceReviewRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateSourceRequestOK(NativeWorkspaceSkillCandidateSourceReviewRequest(decoded)) {
		return invalid
	}
	*q = NativeWorkspaceSkillCandidateSourceReviewRequest(decoded)
	return nil
}

func nativeWorkspaceSkillCandidateSourceResultOK(q NativeWorkspaceSkillCandidateSourceReviewRequest, v app.WorkspaceSkillCandidateSourceReview) bool {
	source := v.Source
	if !v.ReviewOnly || v.WorkspaceSkillCandidateInstallSelection != q.appQuery().WorkspaceSkillCandidateInstallSelection ||
		source.WorkspaceHash != q.WorkspaceHash || string(source.TaskID) != q.SourceTaskID || source.TaskRevision != q.SourceTaskRevision || source.CriterionID != q.SourceCriterionID ||
		!nativeGoalWorkerMemoryReceiptRunID.MatchString(source.ReviewRunID) || !nativeGoalWorkerMemoryReceiptRunID.MatchString(string(v.WorkerRunID)) ||
		!nativeGoalWorkerMemoryReceiptRunID.MatchString(string(v.ProgramRunID)) || v.WorkerRunID == v.ProgramRunID || string(v.WorkerRunID) == source.ReviewRunID ||
		string(v.ProgramRunID) == source.ReviewRunID || source.ReviewSequence == 0 || source.ReviewSequence > 1<<53-1 || v.WorkerPatchSequence == 0 ||
		v.WorkerPatchSequence > 1<<53-1 || v.ReviewReadSequence == 0 || v.ReviewReadSequence >= source.ReviewSequence ||
		!contract.ValidEvidenceDigest("sha256:"+source.ReviewEventHash) || !contract.ValidEvidenceDigest("sha256:"+v.WorkerPatchEventHash) ||
		!contract.ValidEvidenceDigest("sha256:"+v.ReviewReadEventHash) || v.ReviewReadEventHash == source.ReviewEventHash ||
		!contract.ValidEvidenceDigest(source.AcceptanceDigest) || !contract.ValidEvidenceDigest(source.EvidenceSHA256) ||
		!contract.ValidEvidenceDigest(v.ProgramEvidenceSHA256) || !contract.ValidEvidenceDigest(v.SkillSHA256) ||
		len(v.CheckIDs) == 0 || len(v.CheckIDs) > contract.MaxAcceptanceChecks {
		return false
	}
	seen := map[string]bool{}
	for _, id := range v.CheckIDs {
		if !contract.ValidAcceptanceIdentifier(id) || string(contract.Redact([]byte(id))) != id || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// NativeWorkspaceSkillCandidateSourceReviewAvailable 仅表示本机绑定存在，不读取状态。
func (service *Service) NativeWorkspaceSkillCandidateSourceReviewAvailable(ctx context.Context) bool {
	return service.NativeWorkspaceSkillCandidateReviewAvailable(ctx)
}

// ReviewWorkspaceSkillCandidateSourceNative 复用默认本机状态，不接受状态目录或任意制品。
func (service *Service) ReviewWorkspaceSkillCandidateSourceNative(ctx context.Context, q NativeWorkspaceSkillCandidateSourceReviewRequest) (app.WorkspaceSkillCandidateSourceReview, error) {
	var empty app.WorkspaceSkillCandidateSourceReview
	if !service.NativeWorkspaceSkillCandidateSourceReviewAvailable(ctx) || !nativeWorkspaceSkillCandidateSourceRequestOK(q) {
		return empty, errInvalid("仅原生桌面可核对明确候选来源")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := errInvalid("当前候选与所选原任务的来源证据无法核实；未安装或启用技能")
	canonical, err := filepath.EvalSymlinks(q.Workspace)
	if err != nil || canonical != q.Workspace {
		return empty, fail
	}
	original, err := os.Lstat(canonical)
	if err != nil || !original.IsDir() {
		return empty, fail
	}
	current := func() bool {
		fresh, err := os.Lstat(canonical)
		return ctx.Err() == nil && err == nil && fresh.IsDir() && os.SameFile(original, fresh)
	}
	scope, _, err := desktopWorkflowScope(q.Workspace, "")
	if err != nil || scope.Workspace != canonical || !current() {
		return empty, fail
	}
	got, err := service.api.service.ReviewWorkspaceSkillCandidateSource(ctx, app.TaskScope(scope), q.appQuery())
	if err != nil || !current() || !nativeWorkspaceSkillCandidateSourceResultOK(q, got) {
		return empty, fail
	}
	return got, nil
}
