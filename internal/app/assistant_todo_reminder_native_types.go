package app

import (
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeTodoReminderRequest 只绑定固定组织角色的一条待办及有限授权期限。
type NativeTodoReminderRequest struct {
	BaseDigest    string `json:"base_digest"`
	RecordID      string `json:"record_id"`
	DurationHours int    `json:"duration_hours"`
}

type NativeTodoReminderPreview struct {
	NativeTodoReminderRequest
	Status       string                  `json:"status"`
	MandateID    string                  `json:"mandate_id,omitempty"`
	ReminderID   string                  `json:"reminder_id,omitempty"`
	RecordDigest string                  `json:"record_digest,omitempty"`
	ReviewDigest string                  `json:"review_digest,omitempty"`
	CreatedAt    *time.Time              `json:"created_at,omitempty"`
	DueAt        *time.Time              `json:"due_at,omitempty"`
	Until        *time.Time              `json:"until,omitempty"`
	ValidUntil   *time.Time              `json:"valid_until,omitempty"`
	Record       *NativeTodoItem         `json:"record,omitempty"`
	Existing     *NativeTodoReminderView `json:"existing,omitempty"`
}

type NativeTodoReminderConfirmRequest struct {
	NativeTodoReminderRequest
	MandateID          string    `json:"mandate_id"`
	ReminderID         string    `json:"reminder_id"`
	RecordDigest       string    `json:"record_digest"`
	ReviewDigest       string    `json:"review_digest"`
	CreatedAt          time.Time `json:"created_at"`
	DueAt              time.Time `json:"due_at"`
	Until              time.Time `json:"until"`
	ValidUntil         time.Time `json:"valid_until"`
	AllowLocalReminder bool      `json:"allow_local_reminder"`
}

type NativeTodoReminderCheckRequest struct {
	MandateID          string `json:"mandate_id"`
	Revision           uint64 `json:"revision"`
	AllowLocalReminder bool   `json:"allow_local_reminder"`
}

type NativeTodoReminderControlRequest struct {
	MandateID string `json:"mandate_id"`
	Revision  uint64 `json:"revision"`
	Action    string `json:"action"`
}

type NativeTodoReminderView struct {
	MandateID           string     `json:"mandate_id"`
	Status              string     `json:"status"`
	ControlAction       string     `json:"control_action,omitempty"` // 仅明确控制在进入写入前确认锁竞争超时；不表示当前委托状态。
	RecordID            string     `json:"record_id,omitempty"`
	ReminderID          string     `json:"reminder_id,omitempty"`
	Revision            uint64     `json:"revision,omitempty"`
	State               string     `json:"state,omitempty"`
	Phase               string     `json:"phase,omitempty"`
	ReminderObservation string     `json:"reminder_observation,omitempty"`
	CreatedAt           *time.Time `json:"created_at,omitempty"`
	DueAt               *time.Time `json:"due_at,omitempty"`
	Until               *time.Time `json:"until,omitempty"`
	UpdatedAt           *time.Time `json:"updated_at,omitempty"`
	ReminderCreatedAt   *time.Time `json:"reminder_created_at,omitempty"`
}

// 原生提醒领取使用独立 checkpoint 命名空间，不允许旧CLI委托控制路径继承此授权。
// 只保存原绑定摘要和唯一拟提醒编号，不复制待办正文或无关资料。
type nativeTodoReminderCheckpoint struct {
	MandateID, RecordID, BaseDigest, RecordDigest, RoleDigest, RootDigest, ReviewDigest, ReminderID string
	DueAt, CreatedAt, Until, ValidUntil, UpdatedAt                                                  time.Time
	Revision                                                                                        uint64
	State                                                                                           string
	ReminderCreatedAt                                                                               *time.Time
}

const nativeTodoReminderMaxRevision = uint64(1<<53 - 1)

func nativeTodoReminderMandateID(todoID string) string {
	if !decisionRecordID.MatchString(todoID) || !strings.HasPrefix(todoID, "item_") {
		return ""
	}
	id := "mandate_" + strings.TrimPrefix(todoID, "item_")
	if !personal.ValidMandateID(id) {
		return ""
	}
	return id
}
func nativeTodoReminderRecordDigest(r PersonalRecord) (string, error) {
	if r.Validate() != nil || r.Category != contract.CapabilityTodo || r.At == nil {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-record-v1", r)
}
func nativeTodoReminderRootDigest(canonical string) (string, error) {
	if canonical == "" {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-root-v1", canonical)
}
func nativeTodoReminderReviewDigest(c nativeTodoReminderCheckpoint) (string, error) {
	c.State = "armed"
	c.Revision = 1
	c.UpdatedAt = c.CreatedAt
	c.ReminderCreatedAt = nil
	c.ReviewDigest = ""
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-review-v1", c)
}
func nativeTodoReminderCheckpointValid(c nativeTodoReminderCheckpoint) bool {
	if c.MandateID == "" || c.MandateID != nativeTodoReminderMandateID(c.RecordID) || !decisionRecordID.MatchString(c.ReminderID) || c.ReminderID == c.RecordID ||
		!contract.ValidEvidenceDigest(c.BaseDigest) || !contract.ValidEvidenceDigest(c.RecordDigest) || !contract.ValidEvidenceDigest(c.RoleDigest) || !contract.ValidEvidenceDigest(c.RootDigest) || !contract.ValidEvidenceDigest(c.ReviewDigest) || c.ReviewDigest == c.BaseDigest || c.ReviewDigest == c.RecordDigest || c.BaseDigest == c.RecordDigest ||
		c.CreatedAt.IsZero() || c.DueAt.IsZero() || c.UpdatedAt.Before(c.CreatedAt) || !c.Until.After(c.DueAt) || !c.ValidUntil.Equal(c.CreatedAt.Add(5*time.Minute)) || c.Revision == 0 || c.Revision > nativeTodoReminderMaxRevision {
		return false
	}
	duration := c.Until.Sub(c.CreatedAt)
	if duration < time.Hour || duration > 2160*time.Hour || duration%time.Hour != 0 {
		return false
	}
	if c.Revision == 1 && (c.State != "armed" || !c.UpdatedAt.Equal(c.CreatedAt)) {
		return false
	}
	switch c.State {
	case "armed", "paused", "revoked", "invalidated":
		if c.ReminderCreatedAt != nil {
			return false
		}
	case "pending", "created":
		if c.ReminderCreatedAt == nil || !c.ReminderCreatedAt.After(c.DueAt) || c.ReminderCreatedAt.Before(c.CreatedAt) || !c.ReminderCreatedAt.Before(c.Until) || c.UpdatedAt.Before(*c.ReminderCreatedAt) || c.State == "pending" && !c.UpdatedAt.Equal(*c.ReminderCreatedAt) {
			return false
		}
	default:
		return false
	}
	proof, e := nativeTodoReminderReviewDigest(c)
	return e == nil && proof == c.ReviewDigest
}
func nativeTodoReminderPhase(c nativeTodoReminderCheckpoint, now time.Time) string {
	switch c.State {
	case "revoked", "pending", "created", "invalidated":
		return c.State
	}
	if now.Before(c.UpdatedAt) {
		return "clock_regressed"
	}
	if !now.Before(c.Until) {
		return "expired"
	}
	if c.State == "paused" {
		return "paused"
	}
	if !now.After(c.DueAt) {
		return "waiting"
	}
	return "due"
}
