package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"

	"github.com/fxbin/yifold/internal/contract"
)

// DiscoveryChoiceRequest 只对一份完整报告记录明确的搁置/重开选择，不影响长期偏好。
type DiscoveryChoiceRequest struct {
	StateDir, ID, Action, Reason, Confirm string
	ExpectedRevision                      uint64
}

func dismissalReason(reason string) bool {
	switch reason {
	case "irrelevant", "not_now", "mistaken":
		return true
	}
	return false
}

// validDiscoveryChoice 旧回执的零值保持有效；每次显式状态转换推进一个版本。
func validDiscoveryChoice(r DiscoveryReceipt) bool {
	switch r.Phase {
	case "dismissed":
		return r.ChoiceRevision%2 == 1 && dismissalReason(r.ChoiceReason)
	case "awaiting_choice", "adopting", "adopted":
		return r.ChoiceRevision%2 == 0 && r.ChoiceReason == ""
	default:
		return r.ChoiceRevision == 0 && r.ChoiceReason == ""
	}
}

func checkDiscoveryChoice(r DiscoveryReport, q DiscoveryChoiceRequest) error {
	if r.ID != q.ID || r.ChoiceRevision != q.ExpectedRevision || r.Digest != q.Confirm || r.Digest == "" {
		return errors.New("报告确认或选择修订已失效")
	}
	if (q.Action == "dismiss" && r.Phase != "awaiting_choice") || (q.Action == "reopen" && r.Phase != "dismissed") {
		return errors.New("当前报告不接受此选择")
	}
	return nil
}

// ChooseDiscovery 将用户选择持久化在报告原锁内，不调用模型或创建任务。
// 搁置不依赖仍有效的资料；重开需要当前资料的重新校验，但不是执行授权。
func (service Service) ChooseDiscovery(ctx context.Context, q DiscoveryChoiceRequest) (DiscoveryReport, error) {
	if !studyID.MatchString(q.ID) || !contract.ValidEvidenceDigest(q.Confirm) || q.ExpectedRevision == math.MaxUint64 ||
		q.Action != "dismiss" && q.Action != "reopen" || q.Action == "dismiss" && !dismissalReason(q.Reason) || q.Action == "reopen" && q.Reason != "" {
		return DiscoveryReport{}, errors.New("请指定报告、当前选择修订、确认摘要及有效动作或搁置原因")
	}
	pre, err := service.DiscoveryHistory(ctx, q.StateDir, q.ID)
	if err != nil {
		return DiscoveryReport{}, err
	}
	if err = checkDiscoveryChoice(pre, q); err != nil {
		return DiscoveryReport{}, err
	}
	var out DiscoveryReport
	name := q.ID + ".json"
	err = withAssistantState(q.StateDir, name, true, func(root *os.Root) error {
		report, err := service.loadDiscovery(ctx, root, q.StateDir, q.ID)
		if err != nil {
			return err
		}
		if err = checkDiscoveryChoice(report, q); err != nil {
			return err
		}
		r := report.DiscoveryReceipt
		apply := func() error {
			if err := ctx.Err(); err != nil {
				return err
			}
			if q.Action == "dismiss" {
				r.Phase, r.ChoiceReason = "dismissed", q.Reason
			} else {
				p, err := service.previewDiscoveryRequest(ctx, q.StateDir, report.Input.Trial, r.Selection)
				if err != nil || !discoveryReceiptMatches(r, p) {
					return errors.Join(errors.New("原探索资料或意愿已失效，不能重开"), err)
				}
				r.Phase, r.ChoiceReason = "awaiting_choice", ""
			}
			r.ChoiceRevision++
			if !validDiscoveryChoice(r) {
				return ErrStateCorrupt
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			if err := saveCheckpoint(root, name, r); err != nil {
				return err
			}
			out, err = service.materializeDiscovery(ctx, q.StateDir, r)
			return err
		}
		if q.Action == "dismiss" {
			return apply()
		}
		// 重开只修改报告状态，同采用入口保持 study→mandate→memory 锁序。
		role, err := SelectAssistant("explorer", "")
		if err != nil {
			return err
		}
		_, file, err := (PersonalScope{StateDir: q.StateDir, Agent: role, Category: contract.CapabilityMemory}).locate()
		if err != nil {
			return err
		}
		mem := func() error {
			return withAssistantState(q.StateDir, file.name(), true, func(_ *os.Root) error { return apply() })
		}
		if r.Selection == nil {
			return mem()
		}
		return withAssistantState(q.StateDir, r.Selection.ID+".json", true, func(_ *os.Root) error { return mem() })
	})
	if err != nil {
		return DiscoveryReport{}, fmt.Errorf("探索选择 %s: %w", q.ID, err)
	}
	return out, nil
}
