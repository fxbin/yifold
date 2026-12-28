// [INPUT]: 已准备普通任务的精确原绑定及用户明确选择的已审本机手动技能。
// [OUTPUT]: 只读首启审阅，或以原计划边界启动单个选定技能的第一 Worker。
// [POS]: 沿用既有普通任务、技能存储及准入护栏；不扩大工具、权限、历史或自动恢复。

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/skills"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// ErrManualSkillFirstDispatchUnconfirmed 不允许已领取的技能首启降级为普通派发。
var ErrManualSkillFirstDispatchUnconfirmed = errors.New("reviewed manual skill first dispatch is unconfirmed; inspect the original task and do not start again")

// PreparedTaskSkillStartReview 仅投影原准备、实际选定包及本机已存配置；不暴露正文、原路径或凭据。
// MaxModelRequests 为既有跨 Worker 与独审的逻辑请求上限。
type PreparedTaskSkillStartReview struct {
	ReviewDigest            string      `json:"review_digest"`
	ReviewOnly              bool        `json:"review_only"`
	WorkspaceHash           string      `json:"workspace_hash"`
	TaskID                  TaskID      `json:"task_id"`
	PreparedRevision        uint64      `json:"prepared_revision"`
	WorkflowID              workflow.ID `json:"workflow_id"`
	DefinitionRevision      uint64      `json:"definition_revision"`
	ReviewedTaskRevision    uint64      `json:"reviewed_task_revision"`
	ReviewedPlanDigest      string      `json:"reviewed_plan_digest"`
	DefinitionSHA256        string      `json:"definition_sha256"`
	ConfigFingerprint       string      `json:"config_fingerprint"`
	AcceptanceDigest        string      `json:"acceptance_digest"`
	Name                    string      `json:"name"`
	PackageDigest           string      `json:"package_digest"`
	SkillSHA256             string      `json:"skill_sha256"`
	ContentDigest           string      `json:"content_digest"`
	SourceDigest            string      `json:"source_digest"`
	ReferencePath           string      `json:"reference_path,omitempty"`
	ReferenceSHA256         string      `json:"reference_sha256,omitempty"`
	ReferenceBytes          int64       `json:"reference_bytes,omitempty"`
	PackageFiles            int         `json:"package_files"`
	PackageBytes            int64       `json:"package_bytes"`
	MaxModelRequests        uint64      `json:"max_model_requests"`
	ProviderOrigin          string      `json:"provider_origin"`
	ProviderModel           string      `json:"provider_model"`
	ProviderProtocol        string      `json:"provider_protocol"`
	ProviderAdmission       string      `json:"provider_admission"`
	ProviderAdmissionStatus string      `json:"provider_admission_status"`
	MaxInputTokens          int         `json:"max_input_tokens"`
	MaxOutputTokens         int         `json:"max_output_tokens"`
	MaxWallTime             string      `json:"max_wall_time"`
}

type manualSkillStartRequest struct {
	intent         workflow.ManualSkillStartIntentV1
	taskID         TaskID
	workflowID     workflow.ID
	admissionGuard goalWorkerMemoryStartAdmissionGuard
	review         PreparedTaskSkillStartReview
	packageInfo    os.FileInfo
}

func manualSkillStartOptionsValid(options PreparedTaskFirstStartOptions) bool {
	return options.Revision >= 2 && options.Revision <= goalWorkerMemoryStartMaxExactInteger && options.DefinitionRevision > 0 && options.DefinitionRevision <= goalWorkerMemoryStartMaxExactInteger && workflow.DefinitionID(options.WorkflowID).Valid() && options.goal == nil && options.recurringClaim == nil && !options.manualHost && options.hostLaunchDigest == "" && options.fanoutRoots == nil && options.continuationGuard == nil
}

func manualSkillStartConfigValid(cfg config.Config) bool {
	return cfg.Preset == config.PresetCoding && cfg.Skills != nil && cfg.Skills.Enabled && !cfg.Tools.DelegateAsync && cfg.MCP == nil && len(cfg.Hooks) == 0 && config.Validate(cfg) == nil
}

// recheckPreparedManualSkill 严格定位 native 包，只允许同名原目标根；其它发现根只观测名称。
func (service Service) recheckPreparedManualSkill(ctx context.Context, scope TaskScope, name, packageDigest string) (skills.ReviewedSkillPackage, contract.SkillContent, error) {
	return service.recheckPreparedManualSkillMode(ctx, scope, name, packageDigest, false, nil)
}

func (service Service) recheckPreparedManualSkillMode(ctx context.Context, scope TaskScope, name, packageDigest string, reference bool, rawReference *string) (skills.ReviewedSkillPackage, contract.SkillContent, error) {
	var z skills.ReviewedSkillPackage
	var c contract.SkillContent
	if err := ctx.Err(); err != nil {
		return z, c, err
	}
	if !manualSkillStartConfigValid(scope.Config) || !ValidReviewedWorkspaceSkillName(name) || !contract.ValidEvidenceDigest(packageDigest) {
		return z, c, ErrTaskConflict
	}
	selected, err := service.reviewedExistingWorkspaceSkill(scope.Workspace, name)
	if err != nil {
		return z, c, err
	}
	homePath, err := os.UserHomeDir()
	if err != nil {
		return z, c, errReviewedSkillRoot
	}
	home, homeInfo, err := reviewedSkillPhysicalDirectory(homePath)
	if err != nil {
		return z, c, err
	}
	roots, err := reviewedSkillDiscoveryPaths(selected.workspace, home, *scope.Config.Skills)
	if err != nil || roots[0] != selected.store.Root {
		return z, c, errReviewedSkillRoot
	}
	obs := make([]reviewedSkillRootObservation, len(roots))
	observe := func(index int, path string) (reviewedSkillRootObservation, error) {
		var allowed os.FileInfo
		if index == 0 {
			allowed = selected.packageInfo
		}
		return observeReviewedSkillRootSelection(path, name, allowed)
	}
	for index, path := range roots {
		obs[index], err = observe(index, path)
		if err != nil {
			return z, c, err
		}
	}
	var report skills.ReviewedSkillPackage
	var content contract.SkillContent
	var raw string
	expectedFiles := 1
	if reference {
		expectedFiles = 2
		report, content, raw, err = selected.store.ReadReviewedManualReferenceInstalled(name)
	} else {
		report, content, err = selected.store.ReadReviewedManualInstalled(name)
	}
	if err != nil {
		return z, c, err
	}
	if report.Name != name || report.PackageDigest != packageDigest || report.PackageFiles != expectedFiles || report.PackageBytes <= 0 || content.Name != name || content.Scope != "workspace" ||
		!contract.ValidEvidenceDigest(content.SHA256) || !contract.ValidEvidenceDigest(content.SourceDigest) {
		return z, c, ErrTaskConflict
	}
	if !reviewedSkillSameDirectory(selected.workspace, selected.workspaceInfo) || !reviewedSkillSameDirectory(selected.packagePath, selected.packageInfo) || !reviewedSkillSameDirectory(home, homeInfo) {
		return z, c, errReviewedSkillRoot
	}
	for index, previous := range obs {
		if !reviewedSkillSameDirectory(previous.ancestor, previous.ancestorInfo) {
			return z, c, errReviewedSkillRoot
		}
		observed, err := observe(index, previous.path)
		if err != nil {
			return z, c, err
		}
		if previous.info == nil && observed.info != nil || previous.info != nil && (observed.info == nil || !os.SameFile(previous.info, observed.info)) {
			return z, c, errReviewedSkillRoot
		}
	}
	if err := ctx.Err(); err != nil {
		return z, c, err
	}
	if rawReference != nil {
		*rawReference = raw
	}
	return report, content, nil
}

func manualSkillOrdinaryBinding(view TaskView, scope TaskScope, hash string, options PreparedTaskFirstStartOptions, attached bool) bool {
	b := view.WorkflowBinding
	revision := options.Revision
	if attached {
		revision++
	}
	return view.WorkspaceHash == hash && view.Revision == revision && view.State == task.Active && view.Completion == nil && len(view.Assignments) == 0 && view.Definition.IssueSource == nil && b != nil && b.Attached == attached && b.WorkflowID == string(options.WorkflowID) &&
		b.WorkflowID == limitedReviewedWorkflowID(*b) && b.DefinitionRevision == options.DefinitionRevision && b.AuthorizedRevision+1 == options.Revision && b.ConfigFingerprint == scope.Config.Fingerprint() &&
		b.PlanMode == "" && b.GoalSequenceDigest == "" && b.RecurringSeriesID == "" && b.RecurringSlotIndex == 0 && b.ReworkAttempts == 0 && !legacyTaskMemorySourceExcluded(b) &&
		b.MaxModelRequests > 0 && b.MaxModelRequests <= goalWorkerMemoryStartMaxExactInteger && contract.ValidEvidenceDigest(b.ReviewedPlanDigest) && contract.ValidEvidenceDigest(b.DefinitionArtifact.SHA256) && contract.ValidEvidenceDigest(view.Definition.AcceptanceDigest)
}

func (service Service) ReviewPreparedTaskSkillStart(ctx context.Context, input TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest string) (PreparedTaskSkillStartReview, error) {
	return service.reviewPreparedTaskSkillStart(ctx, input, id, options, name, packageDigest, nil)
}

// ReviewPreparedTaskReferenceSkillStart is separate from the single-file review.
func (service Service) ReviewPreparedTaskReferenceSkillStart(ctx context.Context, input TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest string) (PreparedTaskSkillStartReview, error) {
	return service.reviewPreparedTaskSkillStartMode(ctx, input, id, options, name, packageDigest, nil, true)
}

func (service Service) reviewPreparedTaskSkillStart(ctx context.Context, input TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest string, capture *manualSkillStartRequest) (PreparedTaskSkillStartReview, error) {
	return service.reviewPreparedTaskSkillStartMode(ctx, input, id, options, name, packageDigest, capture, false)
}

func (service Service) reviewPreparedTaskSkillStartMode(ctx context.Context, input TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest string, capture *manualSkillStartRequest, reference bool) (PreparedTaskSkillStartReview, error) {
	var z PreparedTaskSkillStartReview
	if ctx == nil || !manualSkillStartOptionsValid(options) || !workflow.DefinitionID(id).Valid() || !manualSkillStartConfigValid(input.Config) || !ValidReviewedWorkspaceSkillName(name) || !contract.ValidEvidenceDigest(packageDigest) {
		return z, ErrTaskConflict
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return z, err
	}
	anchor := PreparedTaskBindingAnchor{TaskID: id, TaskRevision: options.Revision, WorkflowID: options.WorkflowID, DefinitionRevision: options.DefinitionRevision}
	facts, err := service.ReadPreparedTaskBinding(ctx, scope, anchor)
	if err != nil {
		return z, err
	}
	if facts.Status != "verified" || facts.Facts == nil || facts.Facts.InstanceObservation != "not_observed" || !facts.Facts.ConfigMatches {
		return z, ErrTaskConflict
	}
	view, err := service.GetTask(ctx, scope, id)
	if err != nil {
		return z, err
	}
	if view.ID != id || !manualSkillOrdinaryBinding(view, scope, hash, options, false) {
		return z, ErrTaskConflict
	}
	b := view.WorkflowBinding
	if facts.Facts.PreparedTaskBindingAnchor != anchor || facts.Facts.ReviewedTaskRevision != b.AuthorizedRevision || facts.Facts.ReviewedPlanDigest != b.ReviewedPlanDigest || facts.Facts.FrozenArtifactDigest != b.DefinitionArtifact.SHA256 || facts.Facts.MaxModelRequests != b.MaxModelRequests {
		return z, ErrTaskConflict
	}
	def, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
	if err != nil {
		return z, err
	}
	if validateDeliveryPlan(view.Task, &def) != nil || def.MaxModelRequests != b.MaxModelRequests {
		return z, ErrStateCorrupt
	}
	packagePath := filepath.Join(scope.Workspace, ".agent", "skills", name)
	_, packageInfo, err := reviewedSkillPhysicalDirectory(packagePath)
	if err != nil {
		return z, err
	}
	pkg, content, err := service.recheckPreparedManualSkillMode(ctx, scope, name, packageDigest, reference, nil)
	if err != nil {
		return z, err
	}
	if !reviewedSkillSameDirectory(packagePath, packageInfo) {
		return z, errReviewedSkillRoot
	}
	contentDigest, err := skills.ReviewedManualContentDigest(content)
	if reference {
		contentDigest, err = skills.ReviewedManualReferenceContentDigest(content)
	}
	if err != nil || !contract.ValidEvidenceDigest(contentDigest) {
		return z, ErrStateCorrupt
	}
	var provider GoalWorkerMemoryStartReview
	seal, err := reviewGoalWorkerMemoryStartProvider(scope, hash, def, &provider)
	if err != nil {
		return z, err
	}
	out := PreparedTaskSkillStartReview{ReviewOnly: true, WorkspaceHash: hash, TaskID: id, PreparedRevision: options.Revision, WorkflowID: options.WorkflowID, DefinitionRevision: options.DefinitionRevision, ReviewedTaskRevision: b.AuthorizedRevision, ReviewedPlanDigest: b.ReviewedPlanDigest, DefinitionSHA256: b.DefinitionArtifact.SHA256, ConfigFingerprint: b.ConfigFingerprint, AcceptanceDigest: view.Definition.AcceptanceDigest,
		Name: name, PackageDigest: packageDigest, SkillSHA256: content.SHA256, ContentDigest: contentDigest, SourceDigest: content.SourceDigest, PackageFiles: pkg.PackageFiles, PackageBytes: pkg.PackageBytes, MaxModelRequests: b.MaxModelRequests,
		ProviderOrigin: provider.ProviderOrigin, ProviderModel: provider.ProviderModel, ProviderProtocol: provider.ProviderProtocol, ProviderAdmission: provider.ProviderAdmission, ProviderAdmissionStatus: provider.ProviderAdmissionStatus, MaxInputTokens: provider.MaxInputTokens, MaxOutputTokens: provider.MaxOutputTokens, MaxWallTime: provider.MaxWallTime}
	if reference {
		out.ReferencePath = content.Resources[1].Path
		out.ReferenceSHA256 = content.Resources[1].SHA256
		out.ReferenceBytes = content.Resources[1].Bytes
	}
	fresh, err := service.ReadPreparedTaskBinding(ctx, scope, anchor)
	if err != nil {
		return z, err
	}
	if fresh.Status != "verified" || fresh.Facts == nil || fresh.Facts.InstanceObservation != "not_observed" || !fresh.Facts.ConfigMatches || fresh.Facts.ReviewedPlanDigest != out.ReviewedPlanDigest || fresh.Facts.FrozenArtifactDigest != out.DefinitionSHA256 || !reviewedSkillSameDirectory(packagePath, packageInfo) {
		return z, ErrTaskConflict
	}
	domain := "yifold.task.manual-skill-start-review.v1"
	if reference {
		domain = "yifold.task.manual-reference-skill-start-review.v1"
	}
	out.ReviewDigest, err = canonicaljson.Fingerprint(domain, struct {
		StateDir  string                       `json:"state_dir"`
		Review    PreparedTaskSkillStartReview `json:"review"`
		Admission admissionCheckSeal           `json:"admission"`
	}{scope.StateDir, out, seal})
	if err != nil {
		return z, err
	}
	if err := ctx.Err(); err != nil {
		return z, err
	}
	if capture != nil {
		*capture = manualSkillStartRequest{intent: workflow.ManualSkillStartIntentV1{PreparedRevision: out.PreparedRevision, ReviewDigest: out.ReviewDigest, Name: name, PackageDigest: packageDigest, SkillSHA256: out.SkillSHA256, ContentDigest: out.ContentDigest, SourceDigest: out.SourceDigest, ReferencePath: out.ReferencePath, ReferenceSHA256: out.ReferenceSHA256, ReferenceBytes: out.ReferenceBytes}, taskID: id, workflowID: options.WorkflowID, admissionGuard: goalWorkerMemoryStartAdmissionGuard{seal: seal, mode: out.ProviderAdmission, status: out.ProviderAdmissionStatus}, review: out, packageInfo: packageInfo}
	}
	return out, nil
}

// StartPreparedTaskWithReviewedSkill 重审精确选择并转交既有原首启路径；不恢复旧领取。
func (service Service) StartPreparedTaskWithReviewedSkill(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest, expectedReviewDigest string) (TaskView, error) {
	return service.startPreparedTaskWithReviewedSkillMode(ctx, scope, id, options, name, packageDigest, expectedReviewDigest, false)
}

// StartPreparedTaskWithReviewedReferenceSkill performs just the separately
// confirmed original first Worker dispatch for a two-document selection.
func (service Service) StartPreparedTaskWithReviewedReferenceSkill(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest, expectedReviewDigest string) (TaskView, error) {
	return service.startPreparedTaskWithReviewedSkillMode(ctx, scope, id, options, name, packageDigest, expectedReviewDigest, true)
}
func (service Service) startPreparedTaskWithReviewedSkillMode(ctx context.Context, scope TaskScope, id TaskID, options PreparedTaskFirstStartOptions, name, packageDigest, expectedReviewDigest string, reference bool) (TaskView, error) {
	if service.manualSkillStart != nil || service.goalWorkerMemory != nil || !contract.ValidEvidenceDigest(expectedReviewDigest) {
		return TaskView{}, ErrTaskConflict
	}
	var request manualSkillStartRequest
	actual, err := service.reviewPreparedTaskSkillStartMode(ctx, scope, id, options, name, packageDigest, &request, reference)
	if err != nil {
		return TaskView{}, err
	}
	if actual.ReviewDigest != expectedReviewDigest {
		return TaskView{}, ErrTaskConflict
	}
	service.manualSkillStart = &request
	return service.StartPreparedTaskWorkflow(ctx, scope, id, options)
}

// recheckPreparedManualSkillIntent 只允许本次显式选择在创建前及第一 Worker 创建绑定时重核。
func (service Service) recheckPreparedManualSkillIntent(ctx context.Context, input TaskScope, id TaskID, wf workflow.ID, attached bool) (contract.SkillContent, error) {
	var z contract.SkillContent
	request := service.manualSkillStart
	if request == nil || request.taskID != id || request.workflowID != wf {
		return z, fmt.Errorf("%w: %w", ErrTaskConflict, ErrManualSkillFirstDispatchUnconfirmed)
	}
	scope, hash, err := taskMemoryScope(input)
	if err != nil {
		return z, err
	}
	r := request.review
	opts := PreparedTaskFirstStartOptions{Revision: r.PreparedRevision, WorkflowID: r.WorkflowID, DefinitionRevision: r.DefinitionRevision}
	if !attached {
		checked, err := service.reviewPreparedTaskSkillStartMode(ctx, scope, id, opts, r.Name, r.PackageDigest, nil, request.intent.HasReference())
		if err != nil {
			return z, err
		}
		if checked != r {
			return z, ErrTaskConflict
		}
	} else {
		view, err := service.GetTask(ctx, scope, id)
		if err != nil {
			return z, err
		}
		if view.ID != id || !manualSkillOrdinaryBinding(view, scope, hash, opts, true) {
			return z, ErrTaskConflict
		}
		b := view.WorkflowBinding
		if b.ReviewedPlanDigest != r.ReviewedPlanDigest || b.DefinitionArtifact.SHA256 != r.DefinitionSHA256 || b.ConfigFingerprint != r.ConfigFingerprint || b.MaxModelRequests != r.MaxModelRequests || view.Definition.AcceptanceDigest != r.AcceptanceDigest {
			return z, ErrTaskConflict
		}
		snapshot, err := readTaskWorkflowSnapshot(ctx, scope.StateDir, hash, view.Task)
		if err != nil {
			return z, err
		}
		if snapshot.ManualSkillStartIntent == nil || *snapshot.ManualSkillStartIntent != request.intent || snapshot.GoalWorkerMemoryIntent != nil || snapshot.LastSeq != firstDispatchSequence || len(snapshot.Attempts[taskWorkerStepID]) != 0 {
			return z, ErrTaskConflict
		}
		definition, err := readWorkflowDefinitionArtifact(scope.StateDir, hash, taskWorkflowDefinitionRef(*b))
		if err != nil {
			return z, err
		}
		if err := request.admissionGuard.verify(scope, hash, definition); err != nil {
			return z, err
		}
	}
	path := filepath.Join(scope.Workspace, ".agent", "skills", r.Name)
	if request.packageInfo == nil || !reviewedSkillSameDirectory(path, request.packageInfo) {
		return z, errReviewedSkillRoot
	}
	pkg, content, err := service.recheckPreparedManualSkillMode(ctx, scope, r.Name, r.PackageDigest, request.intent.HasReference(), nil)
	if err != nil {
		return z, err
	}
	digest, err := skills.ReviewedManualContentDigest(content)
	if request.intent.HasReference() {
		digest, err = skills.ReviewedManualReferenceContentDigest(content)
	}
	if err != nil || verifyManualSkillContent(&request.intent, content) != nil || digest != r.ContentDigest || content.SHA256 != r.SkillSHA256 || content.SourceDigest != r.SourceDigest || pkg.PackageBytes != r.PackageBytes || pkg.PackageFiles != r.PackageFiles || !reviewedSkillSameDirectory(path, request.packageInfo) {
		return z, ErrTaskConflict
	}
	return content, nil
}
