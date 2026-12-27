// [INPUT]: 用户明确选择的工作区、已核对报告修订和一项可试验的方案。
// [OUTPUT]: 仅本机任务立项预览及可冷读的窄采用状态。
// [POS]: 独立采用确认绑定工作区和完整任务定义；不保存或运行工作流。

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type DiscoveryAdoptionRequest struct {
	StateDir, Workspace, ID, ReportDigest string
	Pick                                  int
	ExpectedRevision                      uint64
}

// DiscoveryAdoptionPreview 冻结实际将创建的任务，不提供工作流运行授权。
type DiscoveryAdoptionPreview struct {
	ID             string   `json:"id"`
	Pick           int      `json:"pick"`
	ChoiceRevision uint64   `json:"choice_revision"`
	ReportDigest   string   `json:"report_digest"`
	Workspace      string   `json:"workspace"`
	WorkspaceHash  string   `json:"workspace_hash"`
	Goal           string   `json:"goal"`
	Acceptance     []string `json:"acceptance"`
	ConfirmDigest  string   `json:"confirm_digest"`
}

// DiscoveryAdoptionView 只有验证原报告回执和确切持久任务后才返回任务编号。
type DiscoveryAdoptionView struct {
	ID             string `json:"id"`
	Pick           int    `json:"pick"`
	ChoiceRevision uint64 `json:"choice_revision"`
	ReportDigest   string `json:"report_digest"`
	Workspace      string `json:"workspace"`
	WorkspaceHash  string `json:"workspace_hash"`
	State          string `json:"state"`
	TaskID         TaskID `json:"task_id,omitempty"`
	TaskRevision   uint64 `json:"task_revision,omitempty"`
	TaskState      string `json:"task_state,omitempty"`
	PlanDigest     string `json:"plan_digest,omitempty"`
}

func validDiscoveryAdoptionWorkspace(path string) bool {
	if path == "" || strings.TrimSpace(path) != path || !filepath.IsAbs(path) || hasMemoryControl(PersonalEntry{Text: path}) || strings.HasPrefix(path, "//") || strings.HasPrefix(path, `\\`) {
		return false
	}
	for _, part := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		if part == "." || part == ".." {
			return false
		}
	}
	clean := filepath.Clean(path)
	if filepath.Dir(clean) == clean {
		return false
	}
	// 不允许将 Unix 设备目录或其子路径作为工作区。
	if clean == "/dev" || strings.HasPrefix(clean, "/dev/") {
		return false
	}
	return true
}

// 采用的工作区身份与普通任务一致：规范绝对路径哈希，而非跨点击 inode pin。
// 单次操作内另核同一目录对象，拒绝状态根/别名变化。
type discoveryAdoptionScope struct {
	scope           TaskScope
	hash, stateRoot string
	info, stateInfo os.FileInfo
}

func resolveDiscoveryAdoptionScope(state, workspace string) (discoveryAdoptionScope, error) {
	if !validDiscoveryAdoptionWorkspace(workspace) {
		return discoveryAdoptionScope{}, errors.New("请明确选择有效本机绝对工作区")
	}
	scope, hash, err := (TaskScope{StateDir: state, Workspace: workspace, Config: config.Defaults()}).resolve()
	if err != nil {
		return discoveryAdoptionScope{}, err
	}
	if !validDiscoveryAdoptionWorkspace(scope.Workspace) {
		return discoveryAdoptionScope{}, errors.New("规范工作区不符合范围")
	}
	if err = requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return discoveryAdoptionScope{}, err
	}
	root, err := assistantRoot(scope.StateDir)
	if err != nil {
		return discoveryAdoptionScope{}, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return discoveryAdoptionScope{}, err
	}
	info, err := os.Stat(scope.Workspace)
	if err != nil {
		return discoveryAdoptionScope{}, err
	}
	stateInfo, err := os.Stat(root)
	if err != nil {
		return discoveryAdoptionScope{}, err
	}
	if !info.IsDir() || !stateInfo.IsDir() {
		return discoveryAdoptionScope{}, errors.New("采用工作区或状态根不是目录")
	}
	return discoveryAdoptionScope{scope: scope, hash: hash, stateRoot: root, info: info, stateInfo: stateInfo}, nil
}
func (g discoveryAdoptionScope) verify(scope TaskScope, hash string) error {
	if scope.Workspace != g.scope.Workspace || scope.StateDir != g.scope.StateDir || hash != g.hash {
		return errors.New("采用工作区或状态根已经变化")
	}
	fresh, err := resolveDiscoveryAdoptionScope(scope.StateDir, scope.Workspace)
	if err != nil {
		return err
	}
	if fresh.scope.Workspace != g.scope.Workspace || fresh.scope.StateDir != g.scope.StateDir || fresh.hash != g.hash || fresh.stateRoot != g.stateRoot || !os.SameFile(g.info, fresh.info) || !os.SameFile(g.stateInfo, fresh.stateInfo) {
		return errors.New("采用工作区或状态根已经变化")
	}
	return nil
}

// verifyRoot 校验本次读写真正打开的助手目录，而不是只比较随后路径解析。
// 不声称为任意同账户锁文件交换或 SQLite 内部描述符建立全局 pin。
func (g discoveryAdoptionScope) verifyRoot(root *os.Root) error {
	if root == nil {
		return errors.New("采用状态根不可用")
	}
	info, err := root.Stat(".")
	if err != nil || !os.SameFile(g.stateInfo, info) {
		return errors.Join(errors.New("采用已打开的状态根发生变化"), err)
	}
	return nil
}

type discoveryAdoptionGuard struct {
	q          DiscoveryAdoptionRequest
	identity   discoveryAdoptionScope
	definition TaskDefinition
}

func (g *discoveryAdoptionGuard) checkReport(r DiscoveryReport) error {
	if r.ID != g.q.ID || r.ChoiceRevision != g.q.ExpectedRevision || r.Digest != g.q.ReportDigest || r.Phase != "awaiting_choice" {
		return errors.New("报告或选择修订已经变化")
	}
	return nil
}

// discoveryTaskDefinition 旧 CLI 与原生预览/确认共用同一任务内容。
func discoveryTaskDefinition(report DiscoveryReport, pick int) (TaskDefinition, error) {
	if pick < 1 || pick > len(report.Options) || pick > len(report.Reviews) {
		return TaskDefinition{}, ErrStateCorrupt
	}
	option, review := report.Options[pick-1], report.Reviews[pick-1]
	if review.Verdict != "test" {
		return TaskDefinition{}, errors.New("该方案仍需补证，不能立项")
	}
	return TaskDefinition{
		Goal:       fmt.Sprintf("实验 %s｜对象 %s｜假设 %s｜行动 %s｜来源 %s 第 %d 项", option.Title, option.Customer, option.Claim, option.Experiment, report.ID, pick),
		Acceptance: []string{"记录实际结果并对照成功标准 " + option.Success, "核对停止条件 " + option.Stop, "核对反例 " + review.Objection, "补充或明确标记证据缺口 " + review.Gap},
	}, nil
}
func normalizedDiscoveryDefinition(hash string, r DiscoveryReport, pick int) (TaskDefinition, error) {
	definition, err := discoveryTaskDefinition(r, pick)
	if err != nil {
		return TaskDefinition{}, err
	}
	t, err := task.New(hash, definition, time.Now().UTC())
	if err != nil {
		return TaskDefinition{}, err
	}
	return t.Definition, nil
}

func (s Service) prepareDiscoveryAdoption(ctx context.Context, q DiscoveryAdoptionRequest) (DiscoveryAdoptionPreview, *discoveryAdoptionGuard, error) {
	if !studyID.MatchString(q.ID) || !contract.ValidEvidenceDigest(q.ReportDigest) || q.Pick < 1 || q.Pick > assistant.DiscoveryCandidates {
		return DiscoveryAdoptionPreview{}, nil, errors.New("请明确选择报告修订、确认摘要和方案")
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	g, err := resolveDiscoveryAdoptionScope(q.StateDir, q.Workspace)
	if err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	r, err := s.DiscoveryHistory(ctx, g.scope.StateDir, q.ID)
	if err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	guard := discoveryAdoptionGuard{q: q, identity: g}
	if err = guard.checkReport(r); err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	definition, err := normalizedDiscoveryDefinition(g.hash, r, q.Pick)
	if err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	p, err := s.previewDiscoveryRequest(ctx, g.scope.StateDir, r.Input.Trial, r.Selection)
	if err != nil || !discoveryReceiptMatches(r.DiscoveryReceipt, p) {
		return DiscoveryAdoptionPreview{}, nil, errors.Join(errors.New("原探索资料或决定已失效"), err)
	}
	if err = s.verifyDiscoveryReviewSnapshot(ctx, g.scope.StateDir, q.ID, r); err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	if err = g.verify(g.scope, g.hash); err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	guard.definition = definition
	digest, err := canonicaljson.Fingerprint("yifold-discovery-adoption-confirm-v1", struct {
		Root, Workspace, WorkspaceHash, ID, ReportDigest string
		Pick                                             int
		ChoiceRevision                                   uint64
		Definition                                       TaskDefinition
	}{g.stateRoot, g.scope.Workspace, g.hash, r.ID, r.Digest, q.Pick, r.ChoiceRevision, definition})
	if err != nil {
		return DiscoveryAdoptionPreview{}, nil, err
	}
	return DiscoveryAdoptionPreview{ID: r.ID, Pick: q.Pick, ChoiceRevision: r.ChoiceRevision, ReportDigest: r.Digest, Workspace: g.scope.Workspace, WorkspaceHash: g.hash, Goal: definition.Goal, Acceptance: definition.Acceptance, ConfirmDigest: digest}, &guard, nil
}

// PreviewDiscoveryAdoption 只读取历史和当前材料，构造任务预览不保存任何任务。
func (s Service) PreviewDiscoveryAdoption(ctx context.Context, q DiscoveryAdoptionRequest) (DiscoveryAdoptionPreview, error) {
	p, _, err := s.prepareDiscoveryAdoption(ctx, q)
	return p, err
}

// DiscoveryAdoptionStatus 只从原报告回执定位任务；没有任务编号的预留永不猜测或重派。
func (s Service) DiscoveryAdoptionStatus(ctx context.Context, state, workspace, id string) (DiscoveryAdoptionView, error) {
	if !studyID.MatchString(id) {
		return DiscoveryAdoptionView{}, errors.New("无效报告编号")
	}
	if err := ctx.Err(); err != nil {
		return DiscoveryAdoptionView{}, err
	}
	g, err := resolveDiscoveryAdoptionScope(state, workspace)
	if err != nil {
		return DiscoveryAdoptionView{}, err
	}
	r, err := s.DiscoveryHistory(ctx, g.scope.StateDir, id)
	if err != nil {
		return DiscoveryAdoptionView{}, err
	}
	p, err := s.projectDiscoveryAdoptionStatus(ctx, g, r, true)
	if err != nil {
		return DiscoveryAdoptionView{}, err
	}
	if err = s.verifyDiscoveryReviewSnapshot(ctx, g.scope.StateDir, id, r); err != nil {
		return DiscoveryAdoptionView{}, err
	}
	if err = g.verify(g.scope, g.hash); err != nil {
		return DiscoveryAdoptionView{}, err
	}
	if err = ctx.Err(); err != nil {
		return DiscoveryAdoptionView{}, err
	}
	return p, nil
}

// projectDiscoveryAdoptionStatus shares the original adopted-task identity
// and frozen definition check with the read-only history index. The index
// does not need a plan preview; the original by-ID reader still returns it.
func (s Service) projectDiscoveryAdoptionStatus(ctx context.Context, g discoveryAdoptionScope, r DiscoveryReport, includePlan bool) (DiscoveryAdoptionView, error) {
	if !contract.ValidEvidenceDigest(r.Digest) {
		return DiscoveryAdoptionView{}, errors.New("报告尚未完整")
	}
	p := DiscoveryAdoptionView{ID: r.ID, ChoiceRevision: r.ChoiceRevision, ReportDigest: r.Digest, Workspace: g.scope.Workspace, WorkspaceHash: g.hash}
	switch r.Phase {
	case "awaiting_choice", "dismissed":
		p.State = "not_applied"
	case "adopting", "adopted":
		p.Pick = r.Pick
		if r.WorkspaceHash != g.hash {
			p.State = "changed"
			break
		}
		p.State = "pending"
		if r.Phase == "adopting" {
			break
		}
		definition, err := normalizedDiscoveryDefinition(g.hash, r, r.Pick)
		if err != nil {
			return DiscoveryAdoptionView{}, err
		}
		view, err := s.GetTask(ctx, g.scope, r.TaskID)
		if err != nil || view.ID != r.TaskID || view.WorkspaceHash != g.hash || !reflect.DeepEqual(view.Definition, definition) {
			break
		}
		p.State, p.TaskID, p.TaskRevision, p.TaskState = "created", view.ID, view.Revision, string(view.State)
		if includePlan {
			plan, err := s.PreviewTaskPlan(ctx, g.scope, view.ID, 0)
			if err == nil && plan.TaskID == view.ID && plan.TaskRevision == view.Revision && contract.ValidEvidenceDigest(plan.Digest) {
				p.PlanDigest = plan.Digest
			}
		}
	default:
		return DiscoveryAdoptionView{}, errors.New("报告尚未完整")
	}
	return p, nil
}

// ConfirmDiscoveryAdoption 只有独立精确摘要才进入旧采用核心。随后权威冷读，
// 计划预览失败不抹除已持久任务；结果不明不自动重试。
func (s Service) ConfirmDiscoveryAdoption(ctx context.Context, q DiscoveryAdoptionRequest, confirm string) (DiscoveryAdoptionView, error) {
	if !contract.ValidEvidenceDigest(confirm) {
		return DiscoveryAdoptionView{}, errors.New("请确认独立采用预览")
	}
	p, guard, err := s.prepareDiscoveryAdoption(ctx, q)
	if err != nil {
		return DiscoveryAdoptionView{}, err
	}
	if p.ConfirmDigest != confirm {
		return DiscoveryAdoptionView{}, errors.New("采用工作区、方案或报告已变化，请重新核对")
	}
	_, applyErr := s.adoptDiscovery(ctx, Adoption{StateDir: guard.identity.scope.StateDir, Workspace: p.Workspace, ID: p.ID, Pick: p.Pick, Confirm: p.ReportDigest}, guard)
	if err = guard.identity.verify(guard.identity.scope, guard.identity.hash); err != nil {
		return DiscoveryAdoptionView{}, errors.Join(errors.New("采用范围变化，结果需重新冷读，不要自动重试"), applyErr, err)
	}
	out, err := s.DiscoveryAdoptionStatus(ctx, guard.identity.scope.StateDir, p.Workspace, p.ID)
	if err != nil {
		return DiscoveryAdoptionView{}, errors.Join(errors.New("采用结果需冷读核对，不要自动重试"), applyErr, err)
	}
	if err = guard.identity.verify(guard.identity.scope, guard.identity.hash); err != nil {
		return DiscoveryAdoptionView{}, errors.Join(errors.New("采用范围变化，请重新冷读；不要自动重试"), applyErr, err)
	}
	if out.State == "not_applied" {
		return DiscoveryAdoptionView{}, errors.Join(errors.New("采用结果需冷读核对，不要自动重试"), applyErr)
	}
	if out.ID != p.ID || out.ChoiceRevision != p.ChoiceRevision || out.ReportDigest != p.ReportDigest || out.Workspace != p.Workspace || out.WorkspaceHash != p.WorkspaceHash || (out.Pick != 0 && out.Pick != p.Pick) {
		out.State, out.TaskID, out.TaskRevision, out.TaskState, out.PlanDigest = "changed", "", 0, "", ""
	}
	return out, nil
}
