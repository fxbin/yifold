package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// SignalFollowupRequest 明确选择现有决定和一条待办内容，不能自动产生动作。
type SignalFollowupRequest struct {
	SignalReviewRequest
	DecisionVersion uint64
	Text            string
	Due             time.Time
}

// SignalFollowupView 展示一次本地写入的预览或回执。状态读取不回显待办正文。
type SignalFollowupView struct {
	ID              string    `json:"id"`
	Digest          string    `json:"digest"`
	DecisionVersion uint64    `json:"decision_version"`
	Due             time.Time `json:"due"`
	Text            string    `json:"text,omitempty"`
	State           string    `json:"state"`
	TodoID          string    `json:"todo_id,omitempty"`
	TodoStatus      string    `json:"todo_status,omitempty"`
}

type signalFollowupReceipt struct {
	ID              string    `json:"id"`
	Digest          string    `json:"digest"`
	DecisionVersion uint64    `json:"decision_version"`
	Due             time.Time `json:"due"`
	State           string    `json:"state"`
	TodoID          string    `json:"todo_id"`
	TodoDigest      string    `json:"todo_digest"`
	OrganizerDigest string    `json:"organizer_digest"`
}

var followupID = regexp.MustCompile("^followup_[0-9a-f]{64}$")

func todoIdentity(r PersonalRecord) (string, error) {
	// 已完成仍是原待办；关闭字段不改变写入身份。
	r.Closed = nil
	return canonicaljson.Fingerprint("yifold-local-followup-todo-v1", r)
}

func (service Service) previewSignalFollowup(ctx context.Context, q SignalFollowupRequest) (SignalFollowupView, PersonalScope, error) {
	var p SignalFollowupView
	if q.DecisionVersion == 0 || q.Text == "" || !q.Due.After(time.Now()) || hasMemoryControl(PersonalEntry{Text: q.Text}) {
		return p, PersonalScope{}, errors.New("请选择已确认的决定、明确待办文字与未来截止时间")
	}
	v, err := service.ReviewSignal(ctx, q.SignalReviewRequest)
	if err != nil {
		return p, PersonalScope{}, err
	}
	decision, err := service.SignalDecisionStatus(ctx, q.SignalReviewRequest)
	if err != nil {
		return p, PersonalScope{}, err
	}
	if decision.State != "active" || decision.Choice != "follow_up" || decision.Version != q.DecisionVersion || q.Due.After(decision.Until) {
		return p, PersonalScope{}, errors.New("需要有效的 follow_up 决定和期限内的一次明确选择")
	}
	d, err := organizer()
	if err != nil {
		return p, PersonalScope{}, err
	}
	scope := PersonalScope{StateDir: q.StateDir, Agent: d, Category: contract.CapabilityTodo}
	// 复用待办本身的规则验证文本、期限及角色；预览不创建文件。
	due := q.Due.UTC()
	if _, _, err = personal.Add(nil, scope.Category, PersonalEntry{Text: q.Text, At: &due}, 0, time.Now()); err != nil {
		return p, PersonalScope{}, err
	}
	dir, _, err := scope.locate()
	if err != nil {
		return p, PersonalScope{}, err
	}
	binding, err := decisionBinding(v)
	if err != nil {
		return p, PersonalScope{}, err
	}
	event, err := canonicaljson.Fingerprint("yifold-followup-event-v1", struct {
		ID, Role, Change string
		Revision         uint64
	}{v.ID, v.AgentDigest, v.Change.Digest, v.Revision})
	if err != nil {
		return p, PersonalScope{}, err
	}
	p = SignalFollowupView{ID: "followup_" + strings.TrimPrefix(event, "sha256:"), DecisionVersion: q.DecisionVersion, Due: due, Text: q.Text, State: "preview"}
	p.Digest, err = canonicaljson.Fingerprint("yifold-followup-confirm-v1", struct {
		Root, ID, Binding, Organizer, Text string
		Version                            uint64
		Due, DecisionUntil                 time.Time
	}{dir, p.ID, binding, d.Fingerprint(), q.Text, q.DecisionVersion, due, decision.Until})
	if err != nil {
		return SignalFollowupView{}, PersonalScope{}, err
	}
	err = withAssistantState(q.StateDir, p.ID+".json", false, func(root *os.Root) error {
		_, err := root.Lstat(p.ID + ".json")
		if errors.Is(err, os.ErrNotExist) {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		return errors.New("此次变化已领取跟进，请冷读原回执，不会重复创建")
	})
	if err != nil {
		return SignalFollowupView{}, PersonalScope{}, err
	}
	return p, scope, nil
}

// PrepareSignalFollowup 预览须经明确确认后才能创建一个本地 organizer 待办。
// 先锁委托、再锁探索记忆、最后锁待办；先持久化预留回执，未知时永久停止重派。
func (service Service) PrepareSignalFollowup(ctx context.Context, q SignalFollowupRequest, confirm string) (SignalFollowupView, error) {
	return service.prepareSignalFollowup(ctx, q, confirm, nil)
}

type signalFollowupStage string

const (
	followupReserved    signalFollowupStage = "reserved"
	followupTodoWritten signalFollowupStage = "todo_written"
)

// 私有回调仅供精确中断验收；公开入口不提供任何注入途径。
func (service Service) prepareSignalFollowup(ctx context.Context, q SignalFollowupRequest, confirm string, afterPersist func(signalFollowupStage)) (SignalFollowupView, error) {
	p, _, err := service.previewSignalFollowup(ctx, q)
	if err != nil || confirm == "" {
		return p, err
	}
	if !contract.ValidEvidenceDigest(confirm) || confirm != p.Digest {
		return SignalFollowupView{}, errors.New("跟进内容或所选资料已变化，请重新预览")
	}
	explorer, err := SelectAssistant("explorer", "")
	if err != nil {
		return SignalFollowupView{}, err
	}
	_, memoryFile, err := (PersonalScope{StateDir: q.StateDir, Agent: explorer, Category: contract.CapabilityMemory}).locate()
	if err != nil {
		return SignalFollowupView{}, err
	}
	var out SignalFollowupView
	err = withAssistantState(q.StateDir, q.ID+".json", true, func(root *os.Root) error {
		return withAssistantState(q.StateDir, memoryFile.name(), true, func(_ *os.Root) error {
			fresh, todos, err := service.previewSignalFollowup(ctx, q)
			if err != nil {
				return err
			}
			if fresh.Digest != confirm {
				return errors.New("跟进确认已失效")
			}
			name := fresh.ID + ".json"
			var receipt signalFollowupReceipt
			record, err := todos.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
				now := time.Now().UTC()
				if err := ctx.Err(); err != nil {
					return nil, PersonalRecord{}, err
				}
				if !q.Due.After(now) {
					return nil, PersonalRecord{}, errors.New("跟进期限已过")
				}
				// 等待待办写锁期间可能经过有效期；在实际预留之前再次复核。
				checked, _, err := service.previewSignalFollowup(ctx, q)
				if err != nil || checked.Digest != confirm {
					return nil, PersonalRecord{}, errors.Join(errors.New("跟进决定或期限已失效"), err)
				}
				due := fresh.Due
				at := time.Now().UTC()
				if at.Before(now) || !at.Before(due) {
					return nil, PersonalRecord{}, errors.New("跟进期限已过或时钟回退")
				}
				next, todo, err := personal.Add(rows, todos.Category, PersonalEntry{Text: q.Text, At: &due}, 0, at)
				if err != nil {
					return nil, PersonalRecord{}, err
				}
				identity, err := todoIdentity(todo)
				if err != nil {
					return nil, PersonalRecord{}, err
				}
				receipt = signalFollowupReceipt{ID: fresh.ID, Digest: confirm, DecisionVersion: q.DecisionVersion, Due: due, State: "pending", TodoID: todo.ID, TodoDigest: identity, OrganizerDigest: todos.Agent.Fingerprint()}
				if err = saveCheckpoint(root, name, receipt); err != nil {
					return nil, PersonalRecord{}, err
				}
				if afterPersist != nil {
					afterPersist(followupReserved)
				}
				if err = ctx.Err(); err != nil {
					return nil, PersonalRecord{}, err
				}
				if end := time.Now(); end.Before(at) || !end.Before(q.Due) {
					return nil, PersonalRecord{}, errors.New("已预留但跟进过期，结果需人工核对")
				}
				return next, todo, nil
			})
			if err != nil {
				return err
			}
			if record.ID != receipt.TodoID {
				return ErrStateCorrupt
			}
			if afterPersist != nil {
				afterPersist(followupTodoWritten)
			}
			receipt.State = "created"
			if err = saveCheckpoint(root, name, receipt); err != nil {
				return err
			}
			out = fresh
			out.State, out.TodoID, out.TodoStatus = "created", record.ID, "open"
			return nil
		})
	})
	if err != nil {
		return SignalFollowupView{}, fmt.Errorf("跟进 %s: %w", p.ID, err)
	}
	return out, nil
}

// SignalFollowupStatus 只冷读回执与确切待办身份，不创建、补跑或自动结算未知写入。
func (s Service) SignalFollowupStatus(ctx context.Context, state, id string) (SignalFollowupView, error) {
	return s.signalFollowupStatus(ctx, state, id, nil)
}

func (Service) signalFollowupStatus(ctx context.Context, state, id string, afterObservation func()) (SignalFollowupView, error) {
	if !followupID.MatchString(id) {
		return SignalFollowupView{}, errors.New("invalid followup id")
	}
	d, err := organizer()
	if err != nil {
		return SignalFollowupView{}, err
	}
	var out SignalFollowupView
	err = withAssistantState(state, id+".json", false, func(root *os.Root) error {
		r, err := loadCheckpoint[signalFollowupReceipt](root, id+".json")
		if err != nil {
			return err
		}
		if r.ID != id || !contract.ValidEvidenceDigest(r.Digest) || !contract.ValidEvidenceDigest(r.TodoDigest) || r.DecisionVersion == 0 || r.Due.IsZero() || !decisionRecordID.MatchString(r.TodoID) || (r.State != "pending" && r.State != "created") {
			return ErrStateCorrupt
		}
		if d.Fingerprint() != r.OrganizerDigest {
			return ErrConfigDrift
		}
		todos := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityTodo}
		_, snapshot, err := todos.locate()
		if err != nil {
			return err
		}
		current := snapshot
		if err = snapshot.read(root); err != nil {
			return err
		}
		status := "missing"
		for _, todo := range snapshot.Records {
			if todo.ID != r.TodoID {
				continue
			}
			digest, err := todoIdentity(todo)
			if err != nil || digest != r.TodoDigest {
				return ErrStateCorrupt
			}
			status = "open"
			if todo.Closed != nil {
				status = "closed"
			}
			break
		}
		if afterObservation != nil {
			afterObservation()
		}
		// 无写锁读取需确认两份快照均稳定；变化期间只返回重试错误，不推断缺失。
		latest, err := loadCheckpoint[signalFollowupReceipt](root, id+".json")
		if err != nil {
			return err
		}
		if latest != r {
			return errors.New("核对期间跟进回执发生变化，请重新读取")
		}
		if err = current.read(root); err != nil {
			return err
		}
		if current.Digest != snapshot.Digest {
			return errors.New("核对期间待办发生变化，请重新读取")
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		out = SignalFollowupView{ID: r.ID, Digest: r.Digest, DecisionVersion: r.DecisionVersion, Due: r.Due, State: r.State, TodoID: r.TodoID, TodoStatus: status}
		return nil
	})
	if err != nil {
		return SignalFollowupView{}, err
	}
	return out, nil
}
