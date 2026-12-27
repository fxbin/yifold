// [INPUT]: 原探索运行的日志、当前有效资料、用户选项与显式目标工作区。
// [OUTPUT]: 可离线复查的报告，或一项持久实验任务与未执行的工作流预览。
// [POS]: 一次性人审门。先记录创建意图，未确认时不重试。不会启动工作流。

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// loadDiscovery 在任何读取操作前要求外部编号与存储身份、原输入摘要一致。
func (service Service) loadDiscovery(ctx context.Context, root *os.Root, state, id string) (DiscoveryReport, error) {
	return service.loadDiscoveryExact(ctx, root, state, id, nil)
}

// loadDiscoveryExact 共用原编号的规范回执校验。索引必须在读取原日志之前
// 核对已选择的同一份回执；旧按编号查询保持相同路径。
func (service Service) loadDiscoveryExact(ctx context.Context, root *os.Root, state, id string, expected *DiscoveryReceipt) (DiscoveryReport, error) {
	var r DiscoveryReceipt
	var err error
	if expected == nil {
		r, err = loadCheckpoint[DiscoveryReceipt](root, id+".json")
	} else {
		name := id + ".json"
		info, e := root.Lstat(name)
		if e != nil {
			return DiscoveryReport{}, e
		}
		r, _, err = readAdoptedDiscoveryReceiptPinned(root, name, info)
	}
	if err != nil {
		return DiscoveryReport{}, err
	}
	if expected != nil && !reflect.DeepEqual(r, *expected) {
		return DiscoveryReport{}, ErrTaskConflict
	}
	if r.ID != id || r.InputDigest != "sha256:"+strings.TrimPrefix(id, "study_") {
		return DiscoveryReport{}, ErrStateCorrupt
	}
	if r.Selection == nil {
		if r.SelectionConfirm != "" {
			return DiscoveryReport{}, ErrStateCorrupt
		}
	} else if validateSelection(*r.Selection) != nil || !contract.ValidEvidenceDigest(r.SelectionConfirm) {
		return DiscoveryReport{}, ErrStateCorrupt
	}
	if !validDiscoveryChoice(r) || verifyNativeDiscoveryReceipt(r) != nil {
		return DiscoveryReport{}, ErrStateCorrupt
	}
	switch r.Phase {
	case "proposal_started", "proposal_complete", "proposal_stopped", "challenge_started", "challenge_complete", "challenge_stopped", "awaiting_choice", "dismissed":
		if r.TaskID != "" || r.Pick != 0 || r.WorkspaceHash != "" {
			return DiscoveryReport{}, ErrStateCorrupt
		}
	case "adopting", "adopted":
		if r.Pick < 1 || r.Pick > assistant.DiscoveryCandidates || !contract.ValidEvidenceDigest(r.WorkspaceHash) || (r.Phase == "adopted") != (r.TaskID != "") {
			return DiscoveryReport{}, ErrStateCorrupt
		}
	default:
		return DiscoveryReport{}, ErrStateCorrupt
	}
	return service.materializeDiscovery(ctx, state, r)
}

// DiscoveryHistory 从原会话重建报告。没有确认的阶段只显示状态。
func (service Service) DiscoveryHistory(ctx context.Context, state, id string) (out DiscoveryReport, err error) {
	if !studyID.MatchString(id) {
		return out, errors.New("invalid study id")
	}
	err = withAssistantState(state, id+".json", false, func(root *os.Root) error {
		var e error
		out, e = service.loadDiscovery(ctx, root, state, id)
		return e
	})
	return out, err
}

// Adoption 指明只创建哪一项实验，不包含工作流执行权限。
type Adoption struct {
	ID        string
	Pick      int
	Confirm   string
	StateDir  string
	Workspace string
}

// ExperimentTask 把已选择的实验与普通持久任务和工作流预览关联。
type ExperimentTask struct {
	StudyID string   `json:"study_id"`
	Task    Task     `json:"task"`
	Plan    TaskPlan `json:"plan"`
}

// AdoptDiscovery 只在资料未漂移且该项通过独立检查时接受用户明确选择。
func (service Service) AdoptDiscovery(ctx context.Context, a Adoption) (ExperimentTask, error) {
	return service.adoptDiscovery(ctx, a, nil)
}

// 私有 guard 只为独立原生采用确认服务；原 CLI 继续通过报告摘要与明确工作区。
func (service Service) adoptDiscovery(ctx context.Context, a Adoption, guard *discoveryAdoptionGuard) (out ExperimentTask, err error) {
	if !studyID.MatchString(a.ID) || !contract.ValidEvidenceDigest(a.Confirm) || a.Pick < 1 || a.Pick > assistant.DiscoveryCandidates || strings.TrimSpace(a.Workspace) == "" {
		return out, errors.New("需要核对的报告、选项编号和明确的工作区")
	}
	scope, hash, err := (TaskScope{Workspace: a.Workspace, StateDir: a.StateDir, Config: config.Defaults()}).resolve()
	if err != nil {
		return out, err
	}
	if err = requireIsolatedVerificationState(scope.Workspace, scope.StateDir); err != nil {
		return out, err
	}
	if guard != nil {
		if err = guard.identity.verify(scope, hash); err != nil {
			return out, err
		}
	}
	name := a.ID + ".json"
	err = withAssistantState(a.StateDir, name, true, func(root *os.Root) error {
		verifyGuard := func(opened *os.Root) error {
			if guard == nil {
				return nil
			}
			if err := guard.identity.verifyRoot(opened); err != nil {
				return err
			}
			return guard.identity.verify(scope, hash)
		}
		if err := verifyGuard(root); err != nil {
			return err
		}
		report, err := service.loadDiscovery(ctx, root, a.StateDir, a.ID)
		if err != nil {
			return err
		}
		r := report.DiscoveryReceipt
		if r.Phase != "awaiting_choice" || report.Digest != a.Confirm {
			return errors.New("报告已经处理或摘要不匹配")
		}
		if guard != nil {
			if err = guard.checkReport(report); err != nil || guard.q.Pick != a.Pick {
				return errors.Join(errors.New("采用方案或报告修订已经变化"), err)
			}
		}
		adopt := func() error {
			definition, err := discoveryTaskDefinition(report, a.Pick)
			if err != nil {
				return err
			}
			current, err := service.previewDiscoveryRequest(ctx, a.StateDir, report.Input.Trial, r.Selection)
			if err != nil || !discoveryReceiptMatches(r, current) {
				return errors.Join(errors.New("资料已撤销、过期或变更，请重新探索"), err)
			}
			if guard != nil {
				currentDefinition, err := normalizedDiscoveryDefinition(hash, report, a.Pick)
				if err != nil || !reflect.DeepEqual(currentDefinition, guard.definition) {
					return errors.Join(errors.New("采用任务定义已经变化"), err)
				}
				if err = guard.identity.verify(scope, hash); err != nil {
					return err
				}
			}
			if err = ctx.Err(); err != nil {
				return err
			}
			r.Phase, r.Pick, r.WorkspaceHash = "adopting", a.Pick, hash
			if err = verifyGuard(root); err != nil {
				return err
			}
			if err = saveCheckpoint(root, name, r); err != nil {
				return err
			}
			if r.Selection != nil {
				// 已预留而选定决定到期时停止，不创建任务，也不自动重派。
				latest, err := service.previewDiscoveryRequest(ctx, a.StateDir, report.Input.Trial, r.Selection)
				if err != nil || !discoveryReceiptMatches(r, latest) {
					return errors.Join(errors.New("选定资料或决定已失效，立项未执行，请核对原回执"), err)
				}
			}
			var task Task
			if r.Selection == nil && guard == nil {
				task, err = service.CreateTask(ctx, scope, definition)
			} else {
				task, err = service.createTaskChecked(ctx, scope, definition, func(actual TaskScope, actualHash string, current Task) error {
					if guard != nil {
						if err := guard.identity.verifyRoot(root); err != nil {
							return err
						}
						if err := guard.identity.verify(actual, actualHash); err != nil {
							return err
						}
						if current.WorkspaceHash != guard.identity.hash || !reflect.DeepEqual(current.Definition, guard.definition) {
							return errors.New("采用任务定义或工作区已经变化")
						}
					}
					// 原工作区锁内最后校验，不能在等待工作区时沿用过期决定。
					latest, err := service.previewDiscoveryRequest(ctx, a.StateDir, report.Input.Trial, r.Selection)
					if err != nil || !discoveryReceiptMatches(r, latest) {
						return errors.Join(errors.New("选定资料或决定已失效，禁止立项"), err)
					}
					return ctx.Err()
				})
			}
			if err != nil {
				return fmt.Errorf("立项状态未确认，请检查任务清单，不自动重试: %w", err)
			}
			r.Phase, r.TaskID = "adopted", task.ID
			if err = verifyGuard(root); err != nil {
				return fmt.Errorf("任务 %s 已创建，回执未确认: %w", task.ID, err)
			}
			if err = saveCheckpoint(root, name, r); err != nil {
				return fmt.Errorf("任务 %s 已创建，回执未确认: %w", task.ID, err)
			}
			plan, err := service.PreviewTaskPlan(ctx, scope, task.ID, 0)
			if err != nil {
				return fmt.Errorf("任务 %s 已创建，计划预览失败: %w", task.ID, err)
			}
			out = ExperimentTask{StudyID: a.ID, Task: task, Plan: plan}
			return nil
		}
		if r.Selection == nil && guard == nil {
			return adopt()
		}
		// 只在本地采用阶段持委托→记忆锁；模型运行期间不持这些锁。
		d, err := SelectAssistant("explorer", "")
		if err != nil {
			return err
		}
		_, file, err := (PersonalScope{StateDir: a.StateDir, Agent: d, Category: contract.CapabilityMemory}).locate()
		if err != nil {
			return err
		}
		memory := func() error {
			return withAssistantState(a.StateDir, file.name(), true, func(opened *os.Root) error {
				if err := verifyGuard(opened); err != nil {
					return err
				}
				return adopt()
			})
		}
		if r.Selection == nil {
			return memory()
		}
		return withAssistantState(a.StateDir, r.Selection.ID+".json", true, func(opened *os.Root) error {
			if err := verifyGuard(opened); err != nil {
				return err
			}
			return memory()
		})
	})
	return out, err
}
