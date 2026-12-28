// [INPUT]: 原明确有限预授权 + 同范围原任务权威行；仅前台有限观察。
// [OUTPUT]: A 真正人工验收后经既有原 B Advance 一次。等待本身不发模型/工具、不写状态。
// [POS]: 独立于 Runtime 与 Task 完成入口；不后台恢复、续期、重试、批准或对账。
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
)

const goalDeferredWaitPollV1 = 500 * time.Millisecond

// GoalDeferredContinuationWaitOptionsV1 仅约束本次前台观察。
// ReloadConfigPath 非 nil 时按固定常规解析只读重验当前配置（空串表示原缺省选择），
// 只可拒绝原授权，不能提供替代配置；明确值调用者保留原 TaskScope。
// OnWaiting 仅在首次真实确认“尚未验收”后通知一次，不持锁，不授予权限。
type GoalDeferredContinuationWaitOptionsV1 struct {
	ReloadConfigPath *string
	OnWaiting        func()
	OnEvent          EventSink
}

type goalDeferredWaitGrantPinV1 struct {
	decision            GoalDeferredContinuationDecisionV1
	grantRaw            []byte
	baseInfo, grantInfo os.FileInfo
}

// originalWaitGrantV1 在已有私有目录冷查原授予决定与原未消费槽，不创建任何对象。
func originalWaitGrantV1(scope RuntimeHostControlScope, r GoalDeferredContinuationReviewV1, digest string) (goalDeferredWaitGrantPinV1, error) {
	var zero goalDeferredWaitGrantPinV1
	base, e := scope.OpenRuntimeHostControlBase(false)
	if e != nil {
		return zero, e
	}
	defer base.Close()
	bi, e := base.Stat(".")
	if e != nil {
		return zero, e
	}
	grant, raw, gi, e := goalDeferredReadGrant(base, r, digest)
	if e != nil {
		return zero, e
	}
	_, an := goalDeferredNames(r)
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return zero, ErrTaskConflict
	}
	return goalDeferredWaitGrantPinV1{decision: grant.Decision, grantRaw: raw, baseInfo: bi, grantInfo: gi}, nil
}

func (pin goalDeferredWaitGrantPinV1) verify(control RuntimeHostControlScope, r GoalDeferredContinuationReviewV1) error {
	base, e := control.OpenRuntimeHostControlBase(false)
	if e != nil {
		return e
	}
	defer base.Close()
	bi, e := base.Stat(".")
	if e != nil || !os.SameFile(pin.baseInfo, bi) {
		return errors.Join(ErrTaskConflict, e)
	}
	gn, an := goalDeferredNames(r)
	if e = goalDeferredVerifyReceipt(base, gn, pin.grantRaw, pin.grantInfo); e != nil {
		return e
	}
	if _, e = base.Lstat(an); !errors.Is(e, os.ErrNotExist) {
		return ErrTaskConflict
	}
	return nil
}

// goalDeferredWaitRemainingV1 给本次观察固定单调上限；原绝对墙钟期限仍单独在每次样本与 Advance 检查。
func goalDeferredWaitRemainingV1(d GoalDeferredContinuationDecisionV1, now time.Time) (time.Duration, error) {
	if now.Before(d.AcceptedAt) || !now.Before(d.ExpiresAt) || !d.ExpiresAt.Equal(d.AcceptedAt.Add(goalContinuationTTL)) {
		return 0, ErrTaskConflict
	}
	return d.ExpiresAt.Sub(now), nil
}

// goalDeferredWaitRowsV1 不投影其它进程的 Run 存活或进行中工具：只检查原 Task 持久事实。
// active 不表示正在运行；唯一可尝试 Advance 的条件是同原 A 人工验收后的精确新修订。
// 完整 Run、独审、物理工作区和原 B 计划核验仍全部由现有 Advance 完成。
func goalDeferredWaitRowsV1(r GoalDeferredContinuationReviewV1, hash string, parent, a, b task.Task, assignments int) (bool, error) {
	p := r.OriginalA.Checkpoint
	if assignments != 0 || parent.ID != p.GoalTaskID || parent.WorkspaceHash != hash || parent.State != task.Active ||
		parent.Revision != p.GoalRevision || parent.WorkflowBinding != nil || parent.Completion != nil ||
		a.ID != r.SourceTaskID || a.WorkspaceHash != hash || a.WorkflowBinding == nil || !a.WorkflowBinding.Attached ||
		a.WorkflowBinding.WorkflowID != string(r.SourceWorkflowID) || a.Definition.IssueSource != nil || a.WorkerDecisionThroughReviewAcceptance != nil ||
		b.ID != r.Next.TaskID || b.WorkspaceHash != hash || b.Revision != r.Next.TaskRevision || b.State != task.Active ||
		b.WorkflowBinding != nil || b.Completion != nil || b.Definition.IssueSource != nil || b.WorkerDecisionThroughReviewAcceptance != nil {
		return false, ErrTaskConflict
	}
	gd, e := canonicaljson.Fingerprint("yifold.goal-continuation.goal.v1", parent)
	if e != nil || gd != r.GoalDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	bd, e := canonicaljson.Fingerprint("yifold.goal-deferred-continuation.source-binding.v1", *a.WorkflowBinding)
	if e != nil || bd != r.SourceBindingDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	if a.State == task.Active && a.Revision == r.SourceTaskRevision && a.Completion == nil {
		return false, nil
	}
	if a.State == task.Completed && a.Revision == r.SourceTaskRevision+1 && a.Completion != nil {
		return true, nil
	}
	return false, ErrTaskConflict
}

func goalDeferredWaitSampleV1(ctx context.Context, scope TaskScope, r GoalDeferredContinuationReviewV1, pin goalDeferredWaitGrantPinV1) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	if !goalDeferredFresh(pin.decision) {
		return false, ErrTaskConflict
	}
	current, control, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest || current.Config.Fingerprint() != r.Admission.ConfigFingerprint {
		return false, errors.Join(ErrTaskConflict, e)
	}
	if e = pin.verify(control, r); e != nil {
		return false, e
	}
	_, hash, e := current.resolve()
	if e != nil {
		return false, e
	}
	store, e := tasksqlite.Open(ctx, current.databasePath(hash), true)
	if e != nil {
		return false, e
	}
	defer store.Close()
	parent, pa, e := store.Read(ctx, r.OriginalA.Checkpoint.GoalTaskID)
	if e != nil {
		return false, e
	}
	b, ba, e := store.Read(ctx, r.Next.TaskID)
	if e != nil {
		return false, e
	}
	a, aa, e := store.Read(ctx, r.SourceTaskID)
	if e != nil {
		return false, e
	}
	ready, e := goalDeferredWaitRowsV1(r, hash, parent, a, b, len(pa)+len(aa)+len(ba))
	if e != nil {
		return false, e
	}
	_, fresh, sd, e := goalContinuationScopeV1(scope)
	if e != nil || sd != r.ScopeDigest {
		return false, errors.Join(ErrTaskConflict, e)
	}
	if e = pin.verify(fresh, r); e != nil {
		return false, e
	}
	if !goalDeferredFresh(pin.decision) {
		return false, ErrTaskConflict
	}
	return ready, ctx.Err()
}

// goalDeferredWaitConfigV1 固定常规配置解析；不得从新配置选择其它模型、预算或任务。
// 显式/缺省的存在配置需规范普通文件。缺省路径不存在只允许原值指纹仍相等。
func goalDeferredWaitConfigV1(scope TaskScope, configured *string, expected string) error {
	if configured == nil {
		return nil
	}
	path := *configured
	if path == "" {
		path = config.ResolveDefaultPath(scope.Workspace)
	}
	explicit := *configured != ""
	check := func() (os.FileInfo, error) {
		if !filepath.IsAbs(path) || filepath.Clean(path) != path {
			return nil, ErrTaskConflict
		}
		info, e := os.Lstat(path)
		if !explicit && errors.Is(e, os.ErrNotExist) {
			return nil, nil
		}
		if e != nil || !info.Mode().IsRegular() {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		resolved, e := filepath.EvalSymlinks(path)
		if e != nil || resolved != path {
			return nil, errors.Join(ErrTaskConflict, e)
		}
		return info, nil
	}
	before, e := check()
	if e != nil {
		return e
	}
	cfg, e := config.Load(path, config.Overrides{})
	if e != nil || cfg.Fingerprint() != expected {
		return errors.Join(ErrConfigDrift, e)
	}
	after, e := check()
	if e != nil || (before == nil) != (after == nil) || before != nil && (!os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime())) {
		return errors.Join(ErrConfigDrift, e)
	}
	if !explicit && config.ResolveDefaultPath(scope.Workspace) != path {
		return ErrConfigDrift
	}
	return nil
}

// WaitDeferredGoalContinuationV1 仅供操作者明确启动的前台有限窗口。
// 观察阶段无工作区排他锁，无provider构造、状态写入或自动恢复；遇原槽已消费/未知立即停。
// 原 Task 验收触发一次现有 Advance，绝不在其错误后重试；它仍核全部独立证据和原期限。
func (service Service) WaitDeferredGoalContinuationV1(ctx context.Context, input TaskScope, r GoalDeferredContinuationReviewV1, grantDigest string, opt GoalDeferredContinuationWaitOptionsV1) (TaskView, error) {
	if ctx == nil || !goalDeferredReviewValid(r) || !validResidentDigest(grantDigest) || !goalDeferredConfigAllowed(input.Config) {
		return TaskView{}, ErrTaskConflict
	}
	if ctx.Err() != nil {
		return TaskView{}, ctx.Err()
	}
	if opt.ReloadConfigPath != nil {
		chosen := *opt.ReloadConfigPath
		opt.ReloadConfigPath = &chosen
	}
	scope, control, sd, e := goalContinuationScopeV1(input)
	if e != nil || sd != r.ScopeDigest || scope.Config.Fingerprint() != r.Admission.ConfigFingerprint {
		return TaskView{}, errors.Join(ErrTaskConflict, e)
	}
	pin, e := originalWaitGrantV1(control, r, grantDigest)
	if e != nil {
		return TaskView{}, e
	}
	remaining, e := goalDeferredWaitRemainingV1(pin.decision, time.Now())
	if e != nil {
		return TaskView{}, e
	}
	// 仅观察拥有自己的单调上限；B真实派发使用原调用ctx和已有V1首派发时钟核验。
	waitCtx, cancel := context.WithTimeout(ctx, remaining)
	defer cancel()
	stop := func() error {
		if e := ctx.Err(); e != nil {
			return e
		}
		return ErrTaskConflict
	}
	notified := false
	for {
		if waitCtx.Err() != nil {
			return TaskView{}, stop()
		}
		ready, e := goalDeferredWaitSampleV1(waitCtx, scope, r, pin)
		if waitCtx.Err() != nil {
			return TaskView{}, stop()
		}
		if e != nil {
			return TaskView{}, e
		}
		if ready {
			if e = goalDeferredWaitConfigV1(scope, opt.ReloadConfigPath, r.Admission.ConfigFingerprint); e != nil {
				return TaskView{}, e
			}
			if waitCtx.Err() != nil || !goalDeferredFresh(pin.decision) {
				return TaskView{}, stop()
			}
			// 原领取及scope最后复核；Advance内部另持锁重查相同事实。
			_, fresh, sd, e := goalContinuationScopeV1(scope)
			if e != nil || sd != r.ScopeDigest {
				return TaskView{}, errors.Join(ErrTaskConflict, e)
			}
			if e = pin.verify(fresh, r); e != nil {
				return TaskView{}, e
			}
			if waitCtx.Err() != nil || !goalDeferredFresh(pin.decision) {
				return TaskView{}, stop()
			}
			return service.AdvanceDeferredGoalContinuationV1(ctx, scope, r, grantDigest, opt.OnEvent)
		}
		if !notified {
			notified = true
			if opt.OnWaiting != nil {
				opt.OnWaiting()
			}
		}
		timer := time.NewTimer(goalDeferredWaitPollV1)
		select {
		case <-waitCtx.Done():
			timer.Stop()
			return TaskView{}, stop()
		case <-timer.C:
		}
	}
}
