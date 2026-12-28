package app

import (
	"context"
	"path/filepath"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// PreparedTaskSkillOptionQuery 仅接显式确定的历史任务及不同当前准备任务，不接受任意技能或原 Run。
type PreparedTaskSkillOptionQuery struct {
	WorkspaceHash      string
	SourceStateDir     string
	SourceTaskID       TaskID
	SourceTaskRevision uint64
	SourceCriterionID  string
	TaskID             TaskID
	Options            PreparedTaskFirstStartOptions
}

func (q PreparedTaskSkillOptionQuery) Valid() bool {
	const prefix = "wf_reviewed_limit_"
	id := string(q.Options.WorkflowID)
	return contract.ValidEvidenceDigest(q.WorkspaceHash) && filepath.IsAbs(q.SourceStateDir) && filepath.Clean(q.SourceStateDir) == q.SourceStateDir &&
		taskDeliverySelectionTaskID.MatchString(string(q.SourceTaskID)) && taskDeliverySelectionTaskID.MatchString(string(q.TaskID)) && q.SourceTaskID != q.TaskID &&
		q.SourceTaskRevision > 0 && q.SourceTaskRevision <= taskDeliverySelectionMaxJSInteger && skillCandidateSourceIdentifier(q.SourceCriterionID) &&
		manualSkillStartOptionsValid(q.Options) && q.Options.OnEvent == nil && strings.HasPrefix(id, prefix) && contract.ValidEvidenceDigest("sha256:"+strings.TrimPrefix(id, prefix))
}

// PreparedTaskSkillOptionTarget 只暴露本次可审资格的身份，不输出可用于首启的审阅摘要。
type PreparedTaskSkillOptionTarget struct {
	WorkspaceHash        string      `json:"workspace_hash"`
	TaskID               TaskID      `json:"task_id"`
	PreparedRevision     uint64      `json:"prepared_revision"`
	WorkflowID           workflow.ID `json:"workflow_id"`
	DefinitionRevision   uint64      `json:"definition_revision"`
	ReviewedTaskRevision uint64      `json:"reviewed_task_revision"`
	ReviewedPlanDigest   string      `json:"reviewed_plan_digest"`
	DefinitionSHA256     string      `json:"definition_sha256"`
	ConfigFingerprint    string      `json:"config_fingerprint"`
	AcceptanceDigest     string      `json:"acceptance_digest"`
	Name                 string      `json:"name"`
	PackageDigest        string      `json:"package_digest"`
	SkillSHA256          string      `json:"skill_sha256"`
	PackageFiles         int         `json:"package_files"`
	PackageBytes         int64       `json:"package_bytes"`
	MaxModelRequests     uint64      `json:"max_model_requests"`
}

// PreparedTaskSkillOption 从指定的已验收 Task 取回一项当前可独立审阅的选项。
// 不是语义推荐、效果证明、选择或首启确认。
type PreparedTaskSkillOption struct {
	Version                     int                             `json:"version"`
	ReviewOnly                  bool                            `json:"review_only"`
	EffectNotMeasured           bool                            `json:"effect_not_measured"`
	ApplicabilityNotEstablished bool                            `json:"applicability_not_established"`
	SelectionNotAuthorized      bool                            `json:"selection_not_authorized"`
	Source                      AcceptedManualSkillReuseReceipt `json:"source"`
	Target                      PreparedTaskSkillOptionTarget   `json:"target"`
}

func (service Service) acceptedTaskSkillOptionSource(ctx context.Context, scope TaskScope, q PreparedTaskSkillOptionQuery) (AcceptedManualSkillReuseReceipt, error) {
	var zero AcceptedManualSkillReuseReceipt
	// 仅从原精确已验收任务的权威首次选择记录派生身份。
	view, e := service.GetTask(ctx, scope, q.SourceTaskID)
	if e != nil || view.ID != q.SourceTaskID || view.Revision != q.SourceTaskRevision || view.State != task.Completed || view.WorkspaceHash != q.WorkspaceHash || view.WorkflowBinding == nil || view.Workflow == nil || !view.Workflow.ReviewedManualSkillSelectedV1 {
		return zero, ErrTaskUnverified
	}
	snap, e := readTaskWorkflowSnapshot(ctx, scope.StateDir, q.WorkspaceHash, view.Task)
	if e != nil || snap.LastSeq != view.Workflow.Sequence || string(snap.WorkflowID) != view.Workflow.WorkflowID || snap.SessionID != view.Workflow.SessionID || !snap.Finished || snap.FinishState != workflow.RunStateCompleted || snap.HostLaunch != nil || snap.GoalWorkerMemoryIntent != nil || snap.ManualSkillStartIntent == nil || snap.ManualSkillStartIntent.HasReference() {
		return zero, ErrTaskUnverified
	}
	intent := *snap.ManualSkillStartIntent
	query := AcceptedManualSkillReuseQuery{WorkspaceHash: q.WorkspaceHash, TaskID: q.SourceTaskID, TaskRevision: q.SourceTaskRevision, CriterionID: q.SourceCriterionID, Name: intent.Name, PackageDigest: intent.PackageDigest}
	if !query.Valid() || !acceptedManualSkillReuseOrdinary(view, query) || intent.PreparedRevision != view.WorkflowBinding.AuthorizedRevision+1 || !contract.ValidEvidenceDigest(intent.ReviewDigest) {
		return zero, ErrTaskUnverified
	}
	// 原完整 B85 证明仍是唯一资格：实际 loaded、独立 Program/Review 与人工验收。
	proof, e := service.ReadAcceptedManualSkillReuse(ctx, scope, query)
	if e != nil || !proof.HistoricalOnly || !proof.EffectNotMeasured || proof.Source.WorkspaceHash != q.WorkspaceHash || proof.Source.TaskID != q.SourceTaskID || proof.Source.TaskRevision != q.SourceTaskRevision || proof.Source.CriterionID != q.SourceCriterionID || proof.Name != intent.Name || proof.PackageDigest != intent.PackageDigest || proof.SkillSHA256 != intent.SkillSHA256 || proof.SourceDigest != intent.SourceDigest || proof.ContentDigest != intent.ContentDigest || proof.WorkflowSequence != snap.LastSeq || proof.WorkflowID != snap.WorkflowID {
		return zero, ErrTaskUnverified
	}
	fresh, e := service.GetTask(ctx, scope, q.SourceTaskID)
	if e != nil || !reflect.DeepEqual(view, fresh) {
		return zero, ErrTaskUnverified
	}
	return proof, nil
}

func preparedSkillOptionMatches(q PreparedTaskSkillOptionQuery, source AcceptedManualSkillReuseReceipt, target PreparedTaskSkillStartReview) bool {
	return source.HistoricalOnly && source.EffectNotMeasured && source.Source.WorkspaceHash == q.WorkspaceHash && source.Source.TaskID == q.SourceTaskID && source.Source.TaskRevision == q.SourceTaskRevision && source.Source.CriterionID == q.SourceCriterionID &&
		target.ReviewOnly && contract.ValidEvidenceDigest(target.ReviewDigest) && target.WorkspaceHash == q.WorkspaceHash && target.TaskID == q.TaskID && target.PreparedRevision == q.Options.Revision && target.WorkflowID == q.Options.WorkflowID && target.DefinitionRevision == q.Options.DefinitionRevision &&
		target.Name == source.Name && target.PackageDigest == source.PackageDigest && target.SkillSHA256 == source.SkillSHA256 && target.PackageFiles == 1 && target.PackageBytes > 0 && target.PackageBytes == source.PackageBytes
}

// ReviewPreparedTaskSkillOptionFromAccepted 从一个显式历史任务找回选项，并独立核对当前 B59 资格。
// 两次观察都不生成领取或权限；另行显式 B59 review/start 仍是必需步骤。
func (service Service) ReviewPreparedTaskSkillOptionFromAccepted(ctx context.Context, input TaskScope, q PreparedTaskSkillOptionQuery) (PreparedTaskSkillOption, error) {
	var zero PreparedTaskSkillOption
	if ctx == nil || ctx.Err() != nil || !q.Valid() || !manualSkillStartConfigValid(input.Config) {
		return zero, ErrTaskUnverified
	}
	ws, wi, e := reviewedSkillPhysicalDirectory(input.Workspace)
	if e != nil || ws != input.Workspace {
		return zero, ErrTaskUnverified
	}
	state, si, e := reviewedSkillPhysicalDirectory(input.StateDir)
	if e != nil || state != input.StateDir {
		return zero, ErrTaskUnverified
	}
	old, oi, e := reviewedSkillPhysicalDirectory(q.SourceStateDir)
	if e != nil || old != q.SourceStateDir {
		return zero, ErrTaskUnverified
	}
	target, h, e := taskMemoryScope(input)
	if e != nil || target.Workspace != ws || target.StateDir != state || h != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	source, h, e := taskMemoryScope(TaskScope{Workspace: ws, StateDir: old, Config: config.Defaults()})
	if e != nil || source.Workspace != ws || source.StateDir != old || h != q.WorkspaceHash {
		return zero, ErrTaskUnverified
	}
	current := func() bool {
		return ctx.Err() == nil && reviewedSkillSameDirectory(ws, wi) && reviewedSkillSameDirectory(state, si) && reviewedSkillSameDirectory(old, oi)
	}
	if !current() {
		return zero, ErrTaskUnverified
	}
	s, e := service.acceptedTaskSkillOptionSource(ctx, source, q)
	if e != nil || !current() {
		return zero, ErrTaskUnverified
	}
	packagePath := filepath.Join(ws, ".agent", "skills", s.Name)
	actual, pi, e := reviewedSkillPhysicalDirectory(packagePath)
	if e != nil || actual != packagePath {
		return zero, ErrTaskUnverified
	}
	packageCurrent := func() bool { return current() && reviewedSkillSameDirectory(packagePath, pi) }
	if !packageCurrent() {
		return zero, ErrTaskUnverified
	}
	tr, e := service.ReviewPreparedTaskSkillStart(ctx, target, q.TaskID, q.Options, s.Name, s.PackageDigest)
	if e != nil || !preparedSkillOptionMatches(q, s, tr) || !packageCurrent() {
		return zero, ErrTaskUnverified
	}
	freshSource, e := service.acceptedTaskSkillOptionSource(ctx, source, q)
	if e != nil || !reflect.DeepEqual(s, freshSource) || !packageCurrent() {
		return zero, ErrTaskUnverified
	}
	freshTarget, e := service.ReviewPreparedTaskSkillStart(ctx, target, q.TaskID, q.Options, s.Name, s.PackageDigest)
	if e != nil || !reflect.DeepEqual(tr, freshTarget) || !packageCurrent() {
		return zero, ErrTaskUnverified
	}
	return PreparedTaskSkillOption{Version: 1, ReviewOnly: true, EffectNotMeasured: true, ApplicabilityNotEstablished: true, SelectionNotAuthorized: true, Source: s,
		Target: PreparedTaskSkillOptionTarget{WorkspaceHash: tr.WorkspaceHash, TaskID: tr.TaskID, PreparedRevision: tr.PreparedRevision, WorkflowID: tr.WorkflowID, DefinitionRevision: tr.DefinitionRevision, ReviewedTaskRevision: tr.ReviewedTaskRevision, ReviewedPlanDigest: tr.ReviewedPlanDigest, DefinitionSHA256: tr.DefinitionSHA256, ConfigFingerprint: tr.ConfigFingerprint, AcceptanceDigest: tr.AcceptanceDigest, Name: tr.Name, PackageDigest: tr.PackageDigest, SkillSHA256: tr.SkillSHA256, PackageFiles: tr.PackageFiles, PackageBytes: tr.PackageBytes, MaxModelRequests: tr.MaxModelRequests}}, nil
}
