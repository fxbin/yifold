package app

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// 锁顺序为委托、待办、提醒。检查和写入之间不能完成待办或撤销授权。
// 两个文件不能一起提交，先扣检查额度并保留提醒编号。中断后只允许人工核对。
func applyDueReminder(ctx context.Context, state string, root *os.Root, m *personal.Mandate, b AssistantBrief, d contract.AgentDefinition, clock func() time.Time) (bool, error) {
	if m.Spec.RemindTodo == "" || m.ReminderID != "" {
		return false, nil
	}
	for _, item := range b.Items {
		if item.ID == m.Spec.RemindTodo && item.Category == contract.CapabilityTodo && item.Status == "overdue" {
			// 提醒分区不可写也要扣除本次检查。只有预留编号后才可能产生写入。
			m.ReminderState = "blocked"
			if err := saveCheckpoint(root, m.ID+".json", *m); err != nil {
				return false, err
			}
			return createDueReminder(ctx, state, root, m, item.Record, d, clock)
		}
	}
	return false, nil
}

func createDueReminder(ctx context.Context, state string, root *os.Root, m *personal.Mandate, todo PersonalRecord, d contract.AgentDefinition, clock func() time.Time) (bool, error) {
	_, file, err := (PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityTodo}).locate()
	if err != nil {
		return false, err
	}
	err = withAssistantState(state, file.name(), true, func(locked *os.Root) error {
		if err := file.read(locked); err != nil {
			return err
		}
		for _, r := range file.Records {
			if r.ID != todo.ID || r.Closed != nil || r.At == nil || !r.At.Equal(*todo.At) || !r.Created.Equal(todo.Created) || r.Text != todo.Text {
				continue
			}
			reminders := PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityReminder}
			_, err := reminders.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
				at := clock().UTC()
				if at.Before(m.Updated) || !at.Before(m.Spec.Until) {
					return nil, PersonalRecord{}, errors.New("委托已过期或时钟回退")
				}
				next, reminder, err := personal.Add(rows, reminders.Category, PersonalEntry{Text: "请核对逾期待办 " + r.ID, At: &at}, 0, at)
				if err != nil {
					return nil, PersonalRecord{}, err
				}
				if err = ctx.Err(); err != nil {
					return nil, PersonalRecord{}, err
				}
				m.ReminderID, m.ReminderState = reminder.ID, "pending"
				if err = m.Validate(); err != nil {
					return nil, PersonalRecord{}, err
				}
				if err = saveCheckpoint(root, m.ID+".json", *m); err != nil {
					return nil, PersonalRecord{}, err
				}
				if now := clock(); now.Before(at) || !now.Before(m.Spec.Until) {
					return nil, PersonalRecord{}, errors.New("委托已失效，提醒未写入")
				}
				return next, reminder, ctx.Err()
			})
			if err != nil {
				return err
			}
			m.ReminderState = "created"
			return nil
		}
		return errors.New("待办已变化，请重新检查")
	})
	return m.ReminderState == "created", err
}
