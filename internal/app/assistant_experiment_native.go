// [INPUT]: 已采用的实验报告、明确工作区和任务修订，以及用户的复盘陈述。
// [OUTPUT]: 单份当前复盘事实、独立确认的记忆预览与冷读保存结果。
// [POS]: 只写探索角色的用户自述；不改变任务、验收、运行或工作流。

package app

import (
	"context"
	"errors"
	"os"
	"reflect"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// ExperimentOutcomeReviewRequest 显式绑定旧复盘编号，空值表示所见没有当前复盘。
type ExperimentOutcomeReviewRequest struct {
	ExperimentOutcome
	ReportDigest         string
	TaskID               TaskID
	ExpectedTaskRevision uint64
	ExpectedReportID     string
}

// ExperimentOutcomeNativeView 不传递任务配置、会话或其他个人记录。
type ExperimentOutcomeNativeView struct {
	StudyID         string                   `json:"study_id"`
	Pick            int                      `json:"pick"`
	ReportDigest    string                   `json:"report_digest"`
	Workspace       string                   `json:"workspace"`
	WorkspaceHash   string                   `json:"workspace_hash"`
	TaskID          TaskID                   `json:"task_id"`
	TaskRevision    uint64                   `json:"task_revision"`
	TaskState       string                   `json:"task_state"`
	ReportState     string                   `json:"report_state"`
	ReportAuthority string                   `json:"report_authority"`
	Report          *ExperimentOutcomeReport `json:"report,omitempty"`
	SavedRecordID   string                   `json:"saved_record_id,omitempty"`
}

type ExperimentOutcomeReviewPreview struct {
	ExperimentOutcomeNativeView
	ExpectedReportID string `json:"expected_report_id"`
	Decision         string `json:"decision"`
	Minutes          int    `json:"minutes"`
	EntryKind        string `json:"entry_kind"`
	EntryText        string `json:"entry_text"`
	ConfirmDigest    string `json:"confirm_digest"`
}

func (s Service) nativeOutcomeSnapshot(ctx context.Context, g discoveryAdoptionScope, id string) (DiscoveryReport, TaskView, ExperimentOutcomeNativeView, error) {
	r, t, err := s.adoptedExperiment(ctx, g.scope.StateDir, g.scope.Workspace, id)
	if err != nil {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, err
	}
	definition, err := normalizedDiscoveryDefinition(g.hash, r, r.Pick)
	if err != nil || r.WorkspaceHash != g.hash || t.WorkspaceHash != g.hash || !reflect.DeepEqual(t.Definition, definition) || !contract.ValidEvidenceDigest(r.Digest) {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, errors.Join(ErrStateCorrupt, err)
	}
	view, err := s.ExperimentOutcomeStatus(ctx, g.scope.StateDir, g.scope.Workspace, id)
	if err != nil {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, err
	}
	if view.StudyID != r.ID || view.Pick != r.Pick || view.TaskID != t.ID || view.TaskRevision != t.Revision || view.TaskState != string(t.State) {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, errors.New("实验任务或复盘已变化")
	}
	if err = s.verifyDiscoveryReviewSnapshot(ctx, g.scope.StateDir, id, r); err != nil {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, err
	}
	current, err := s.ExperimentOutcomeStatus(ctx, g.scope.StateDir, g.scope.Workspace, id)
	if err != nil || !reflect.DeepEqual(view, current) {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, errors.Join(errors.New("实验任务或复盘已变化"), err)
	}
	if err = g.verify(g.scope, g.hash); err != nil {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, err
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryReport{}, TaskView{}, ExperimentOutcomeNativeView{}, err
	}
	out := ExperimentOutcomeNativeView{StudyID: r.ID, Pick: r.Pick, ReportDigest: r.Digest, Workspace: g.scope.Workspace, WorkspaceHash: g.hash,
		TaskID: t.ID, TaskRevision: t.Revision, TaskState: string(t.State), ReportState: view.ReportState, ReportAuthority: view.ReportAuthority, Report: view.Report}
	return r, t, out, nil
}

// NativeExperimentOutcomeStatus 只按明确工作区冷读已采用实验及当前源记录。
func (s Service) NativeExperimentOutcomeStatus(ctx context.Context, state, workspace, id string) (ExperimentOutcomeNativeView, error) {
	if !studyID.MatchString(id) {
		return ExperimentOutcomeNativeView{}, errors.New("无效报告编号")
	}
	if err := ctx.Err(); err != nil {
		return ExperimentOutcomeNativeView{}, err
	}
	g, err := resolveDiscoveryAdoptionScope(state, workspace)
	if err != nil {
		return ExperimentOutcomeNativeView{}, err
	}
	_, _, p, err := s.nativeOutcomeSnapshot(ctx, g, id)
	return p, err
}

type experimentOutcomeReviewGuard struct {
	identity discoveryAdoptionScope
	report   DiscoveryReport
	task     TaskView
	memory   MemoryReview
}

func currentOutcomeID(p ExperimentOutcomeNativeView) string {
	if p.Report == nil {
		return ""
	}
	return p.Report.ID
}
func memoryOutcomePreviousID(p MemoryReview) string {
	if p.Previous == nil {
		return ""
	}
	return p.Previous.ID
}

func (s Service) prepareExperimentOutcomeReview(ctx context.Context, q ExperimentOutcomeReviewRequest) (ExperimentOutcomeReviewPreview, *experimentOutcomeReviewGuard, error) {
	if !studyID.MatchString(q.ID) || !contract.ValidEvidenceDigest(q.ReportDigest) || q.TaskID == "" || q.ExpectedTaskRevision == 0 || (q.ExpectedReportID != "" && !decisionRecordID.MatchString(q.ExpectedReportID)) {
		return ExperimentOutcomeReviewPreview{}, nil, errors.New("请明确选择实验报告、任务修订及所见复盘编号")
	}
	if err := validateExperimentOutcome(q.ExperimentOutcome); err != nil {
		return ExperimentOutcomeReviewPreview{}, nil, err
	}
	if err := ctx.Err(); err != nil {
		return ExperimentOutcomeReviewPreview{}, nil, err
	}
	g, err := resolveDiscoveryAdoptionScope(q.StateDir, q.Workspace)
	if err != nil {
		return ExperimentOutcomeReviewPreview{}, nil, err
	}
	r, t, v, err := s.nativeOutcomeSnapshot(ctx, g, q.ID)
	if err != nil {
		return ExperimentOutcomeReviewPreview{}, nil, err
	}
	if r.Digest != q.ReportDigest || t.ID != q.TaskID || t.Revision != q.ExpectedTaskRevision || currentOutcomeID(v) != q.ExpectedReportID {
		return ExperimentOutcomeReviewPreview{}, nil, errors.New("报告、任务修订或原复盘已经变化")
	}
	o := q.ExperimentOutcome
	o.StateDir, o.Workspace = g.scope.StateDir, g.scope.Workspace
	memory, err := s.ReviewOutcome(ctx, o, "")
	if err != nil || memoryOutcomePreviousID(memory) != q.ExpectedReportID || memory.RecordID != "" || !contract.ValidEvidenceDigest(memory.Digest) {
		return ExperimentOutcomeReviewPreview{}, nil, errors.Join(errors.New("原复盘或个人资料已变化"), err)
	}
	if memory.Previous != nil && (v.Report == nil || memory.Previous.Text != v.Report.Text || memory.Previous.Kind != v.Report.Kind || !memory.Previous.Expires.Equal(v.Report.ExpiresAt) || !memory.Previous.Created.Equal(v.Report.CreatedAt)) {
		return ExperimentOutcomeReviewPreview{}, nil, errors.New("原复盘与当前记录不一致")
	}
	currentReport, currentTask, current, err := s.nativeOutcomeSnapshot(ctx, g, q.ID)
	if err != nil || !reflect.DeepEqual(r, currentReport) || t.Revision != currentTask.Revision || !reflect.DeepEqual(v, current) {
		return ExperimentOutcomeReviewPreview{}, nil, errors.Join(errors.New("复盘预览期间材料发生变化"), err)
	}
	digest, err := canonicaljson.Fingerprint("yifold-native-experiment-outcome-confirm-v1", struct {
		Root, Workspace, WorkspaceHash, StudyID, ReportDigest, ExpectedReportID, Decision, Text, Source, MemoryDigest string
		TaskID                                                                                                        TaskID
		TaskRevision, ChoiceRevision                                                                                  uint64
		Pick, Minutes                                                                                                 int
	}{g.stateRoot, g.scope.Workspace, g.hash, r.ID, r.Digest, q.ExpectedReportID, q.Decision, q.Text, q.Source, memory.Digest, t.ID, t.Revision, r.ChoiceRevision, r.Pick, q.Minutes})
	if err != nil {
		return ExperimentOutcomeReviewPreview{}, nil, err
	}
	preview := ExperimentOutcomeReviewPreview{ExperimentOutcomeNativeView: v, ExpectedReportID: q.ExpectedReportID, Decision: q.Decision, Minutes: q.Minutes, EntryKind: memory.Entry.Kind, EntryText: memory.Entry.Text, ConfirmDigest: digest}
	return preview, &experimentOutcomeReviewGuard{identity: g, report: r, task: t, memory: memory}, nil
}

func (s Service) PreviewExperimentOutcomeReview(ctx context.Context, q ExperimentOutcomeReviewRequest) (ExperimentOutcomeReviewPreview, error) {
	p, _, err := s.prepareExperimentOutcomeReview(ctx, q)
	return p, err
}

// ConfirmExperimentOutcomeReview 仅记录明确用户自述。study→记忆→工作区锁
// 内重验原任务修订和实际打开的根；不写任何任务事实，不自动重试。
func (s Service) ConfirmExperimentOutcomeReview(ctx context.Context, q ExperimentOutcomeReviewRequest, confirm string) (ExperimentOutcomeNativeView, error) {
	if !contract.ValidEvidenceDigest(confirm) {
		return ExperimentOutcomeNativeView{}, errors.New("请确认独立复盘预览")
	}
	p, guard, err := s.prepareExperimentOutcomeReview(ctx, q)
	if err != nil {
		return ExperimentOutcomeNativeView{}, err
	}
	if p.ConfirmDigest != confirm {
		return ExperimentOutcomeNativeView{}, errors.New("复盘内容、任务或工作区发生变化，请重新核对")
	}
	g := guard.identity
	role, err := SelectAssistant("explorer", "")
	if err != nil {
		return ExperimentOutcomeNativeView{}, err
	}
	scope := PersonalScope{StateDir: g.scope.StateDir, Agent: role, Category: contract.CapabilityMemory}
	_, file, err := scope.locate()
	if err != nil {
		return ExperimentOutcomeNativeView{}, err
	}
	var saved MemoryReview
	name := q.ID + ".json"
	verify := func(roots ...*os.Root) error {
		for _, root := range roots {
			if err := g.verifyRoot(root); err != nil {
				return err
			}
		}
		return g.verify(g.scope, g.hash)
	}
	err = withAssistantState(g.scope.StateDir, name, true, func(studyRoot *os.Root) error {
		if err := verify(studyRoot); err != nil {
			return err
		}
		return withAssistantState(g.scope.StateDir, file.name(), true, func(memoryRoot *os.Root) (err error) {
			if err = verify(studyRoot, memoryRoot); err != nil {
				return err
			}
			held, err := acquireWorkspaceLock(g.scope.StateDir, g.hash)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, held.Release()) }()
			check := func(review MemoryReview) error {
				if err := verify(studyRoot, memoryRoot); err != nil {
					return err
				}
				r, err := s.loadDiscovery(ctx, studyRoot, g.scope.StateDir, q.ID)
				if err != nil || !reflect.DeepEqual(r, guard.report) {
					return errors.Join(errors.New("已采用报告发生变化"), err)
				}
				t, err := s.GetTask(ctx, g.scope, q.TaskID)
				if err != nil || t.ID != guard.task.ID || t.WorkspaceHash != g.hash || t.Revision != q.ExpectedTaskRevision || !reflect.DeepEqual(t.Definition, guard.task.Definition) || t.State != guard.task.State {
					return errors.Join(errors.New("实验任务修订发生变化"), err)
				}
				if memoryOutcomePreviousID(review) != q.ExpectedReportID || !reflect.DeepEqual(review.Previous, guard.memory.Previous) || review.Entry != guard.memory.Entry {
					return errors.New("原复盘或新陈述发生变化")
				}
				if err = verify(studyRoot, memoryRoot); err != nil {
					return err
				}
				return ctx.Err()
			}
			saved, err = scope.reviewMemoryInRoot(ctx, memoryRoot, &file, guard.memory.Entry, "", guard.memory.Digest, check)
			return err
		})
	})
	if saved.RecordID == "" {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("复盘保存结果需冷读，请不要自动重试"), err)
	}
	if scopeErr := verify(); scopeErr != nil {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("复盘范围变化，结果需重新核对"), err, scopeErr)
	}
	out, coldErr := s.NativeExperimentOutcomeStatus(ctx, g.scope.StateDir, g.scope.Workspace, q.ID)
	if coldErr != nil {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("复盘保存结果需冷读，请不要自动重试"), err, coldErr)
	}
	if scopeErr := verify(); scopeErr != nil {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("复盘范围变化，结果需重新核对"), err, scopeErr)
	}
	if out.StudyID != p.StudyID || out.ReportDigest != p.ReportDigest || out.Pick != p.Pick || out.Workspace != p.Workspace || out.WorkspaceHash != p.WorkspaceHash ||
		out.TaskID != p.TaskID || out.TaskRevision != p.TaskRevision || out.ReportAuthority != "user_reported_unverified" || out.ReportState != "reported" || out.Report == nil || out.Report.ID != saved.RecordID || out.Report.Kind != p.EntryKind || out.Report.Text != p.EntryText {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("复盘结果或当前记录发生变化，请冷读核对，不要自动重试"), err)
	}
	if p.Report != nil && !out.Report.ExpiresAt.Equal(p.Report.ExpiresAt) {
		return ExperimentOutcomeNativeView{}, errors.Join(errors.New("更正复盘期限无法核实，请冷读核对，不要自动重试"), err)
	}
	out.SavedRecordID = saved.RecordID
	return out, nil
}
