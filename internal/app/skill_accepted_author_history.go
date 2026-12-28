package app

import (
	"context"
	"reflect"
)

// ReadAcceptedSkillAuthorHistory 只冷核原已验作者Task和三个Run的事实；
// 不读取当前候选、技能注册、运行配置或模型凭据。
func (service Service) ReadAcceptedSkillAuthorHistory(ctx context.Context, input TaskScope, q WorkspaceSkillCandidateSourceQuery) (WorkspaceSkillCandidateSourceReview, error) {
	var zero WorkspaceSkillCandidateSourceReview
	if ctx == nil || ctx.Err() != nil || !q.Valid() {
		return zero, ErrTaskUnverified
	}
	pinned, e := pinAcceptedSkillTransferScope(input, q.WorkspaceHash)
	if e != nil {
		return zero, ErrTaskUnverified
	}
	current := func() bool { return ctx.Err() == nil && pinned.current() }
	sample := func() (WorkspaceSkillCandidateSourceReview, error) {
		if !current() {
			return zero, ErrTaskUnverified
		}
		v, e := service.readWorkspaceSkillCandidateSourceEvidence(ctx, pinned.scope, pinned.scope.StateDir, pinned.hash, q, current, current)
		if e != nil || !current() || !v.ReviewOnly || v.WorkspaceSkillCandidateInstallSelection != q.WorkspaceSkillCandidateInstallSelection || v.Source.TaskID != q.SourceTaskID || v.Source.TaskRevision != q.SourceTaskRevision || v.Source.WorkspaceHash != q.WorkspaceHash || v.Source.CriterionID != q.SourceCriterionID {
			return zero, ErrTaskUnverified
		}
		return v, nil
	}
	first, e := sample()
	if e != nil {
		return zero, ErrTaskUnverified
	}
	second, e := sample()
	if e != nil || !current() || !reflect.DeepEqual(first, second) {
		return zero, ErrTaskUnverified
	}
	return second, nil
}
