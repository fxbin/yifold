// [INPUT]: 源于用户明确当前本机工作区和固定候选名称的只读审阅。
// [OUTPUT]: 原 App 归一化包身份，不返回源路径、正文、权限或安装状态。
// [POS]: 不自动枚举、不安装、不启用、不执行技能或模型。
package desktop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

type NativeWorkspaceSkillCandidateReviewRequest struct {
	Workspace string `json:"workspace"`
	Name      string `json:"name"`
}

func nativeWorkspaceSkillCandidateReviewRequestOK(q NativeWorkspaceSkillCandidateReviewRequest) bool {
	return filepath.IsAbs(q.Workspace) && filepath.Clean(q.Workspace) == q.Workspace && len(q.Workspace) <= 4096 &&
		utf8.ValidString(q.Workspace) && strings.TrimSpace(q.Workspace) == q.Workspace &&
		strings.IndexFunc(q.Workspace, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) < 0 &&
		app.ValidReviewedWorkspaceSkillName(q.Name)
}

func (q *NativeWorkspaceSkillCandidateReviewRequest) UnmarshalJSON(raw []byte) error {
	if len(raw) > 8192 || nativeGoalMemoryStartExactJSON(raw, []string{"workspace", "name"}) != nil {
		return errInvalid("候选技能审阅需要明确工作区和名称")
	}
	type plain NativeWorkspaceSkillCandidateReviewRequest
	var decoded plain
	if json.Unmarshal(raw, &decoded) != nil || !nativeWorkspaceSkillCandidateReviewRequestOK(NativeWorkspaceSkillCandidateReviewRequest(decoded)) {
		return errInvalid("候选技能审阅请求无法核对")
	}
	*q = NativeWorkspaceSkillCandidateReviewRequest(decoded)
	return nil
}

func (service *Service) NativeWorkspaceSkillCandidateReviewAvailable(ctx context.Context) bool {
	return nativeGoalWorkerMemoryReceiptEnabled && service != nil && service.api != nil && ctx != nil && ctx.Err() == nil
}

// ReviewWorkspaceSkillCandidateNative accepts only the one fixed relative
// candidate derived from its name. No arbitrary source path or state is accepted.
func (service *Service) ReviewWorkspaceSkillCandidateNative(ctx context.Context, q NativeWorkspaceSkillCandidateReviewRequest) (app.WorkspaceSkillCandidateReview, error) {
	var empty app.WorkspaceSkillCandidateReview
	if !service.NativeWorkspaceSkillCandidateReviewAvailable(ctx) || !nativeWorkspaceSkillCandidateReviewRequestOK(q) {
		return empty, errInvalid("仅原生桌面可审阅明确候选技能")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	fail := errInvalid("当前原工作区配置或候选技能包无法核对；未安装或启用技能")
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
	review, err := service.api.service.ReviewWorkspaceSkillCandidate(ctx, canonical, cfg, q.Name)
	if err != nil || ctx.Err() != nil || !current() || !review.ReviewOnly || review.Name != q.Name ||
		!contract.ValidEvidenceDigest(review.WorkspaceHash) || !contract.ValidEvidenceDigest(review.PackageDigest) || review.PackageFiles <= 0 || review.PackageBytes <= 0 {
		return empty, fail
	}
	return review, nil
}
