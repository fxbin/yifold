package app

import (
	"regexp"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeTodoReminderWaitRequest 只允许等待已授权待办的原修订，在有限窗口内最多调用一次原检查。
type NativeTodoReminderWaitRequest struct {
	MandateID       string `json:"mandate_id"`
	Revision        uint64 `json:"revision"`
	DurationMinutes int    `json:"duration_minutes"`
}
type NativeTodoReminderWaitPreview struct {
	NativeTodoReminderWaitRequest
	Status       string     `json:"status"`
	WaitID       string     `json:"wait_id"`
	RecordID     string     `json:"record_id"`
	ReminderID   string     `json:"reminder_id"`
	ReviewDigest string     `json:"review_digest"`
	DueAt        *time.Time `json:"due_at,omitempty"`
	MandateUntil *time.Time `json:"mandate_until,omitempty"`
	CreatedAt    *time.Time `json:"created_at,omitempty"`
	Until        *time.Time `json:"until,omitempty"`
	ValidUntil   *time.Time `json:"valid_until,omitempty"`
}
type NativeTodoReminderWaitStartRequest struct {
	NativeTodoReminderWaitRequest
	WaitID             string    `json:"wait_id"`
	CreatedAt          time.Time `json:"created_at"`
	Until              time.Time `json:"until"`
	ValidUntil         time.Time `json:"valid_until"`
	ReviewDigest       string    `json:"review_digest"`
	AllowLocalReminder bool      `json:"allow_local_reminder"`
}
type NativeTodoReminderWaitView struct {
	WaitID         string                  `json:"wait_id"`
	Status         string                  `json:"status"`
	MandateID      string                  `json:"mandate_id,omitempty"`
	Revision       uint64                  `json:"revision,omitempty"`
	RecordID       string                  `json:"record_id,omitempty"`
	ReminderID     string                  `json:"reminder_id,omitempty"`
	ReviewDigest   string                  `json:"review_digest,omitempty"`
	DueAt          *time.Time              `json:"due_at,omitempty"`
	StartedAt      *time.Time              `json:"started_at,omitempty"`
	Until          *time.Time              `json:"until,omitempty"`
	EndedAt        *time.Time              `json:"ended_at,omitempty"`
	Reason         string                  `json:"reason,omitempty"`
	CheckAttempted *bool                   `json:"check_attempted,omitempty"`
	Result         *NativeTodoReminderView `json:"result,omitempty"`
}

// 等候领取及一次检查意图分开持久化。原提醒授权没有因开始等待而扩张。
type nativeTodoReminderWaitGrant struct {
	WaitID, MandateID, RecordID, ReminderID, RootDigest, CheckpointDigest, ReviewDigest string
	Revision                                                                            uint64
	DurationMinutes                                                                     int
	DueAt, MandateUntil, CreatedAt, Until, ValidUntil, StartedAt                        time.Time
}
type nativeTodoReminderWaitIntent struct {
	WaitID, MandateID, ReviewDigest, RootDigest, CheckpointDigest string
	Revision                                                      uint64
	At                                                            time.Time
}
type nativeTodoReminderWaitFinal struct {
	WaitID, ReviewDigest string
	EndedAt              time.Time
	Reason               string
	CheckAttempted       bool
	Result               *NativeTodoReminderView
}

var nativeTodoReminderWaitID = regexp.MustCompile(`^wait_[0-9]{1,20}_[A-Za-z0-9_-]{22}$`)

func nativeTodoReminderWaitRootDigest(canonical string) (string, error) {
	if canonical == "" {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-wait-root-v1", canonical)
}
func nativeTodoReminderWaitCheckpointDigest(c nativeTodoReminderCheckpoint) (string, error) {
	if !nativeTodoReminderCheckpointValid(c) {
		return "", ErrTaskConflict
	}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-wait-checkpoint-v1", c)
}
func nativeTodoReminderWaitReviewDigest(g nativeTodoReminderWaitGrant) (string, error) {
	g.ReviewDigest = ""
	g.StartedAt = time.Time{}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-wait-review-v1", g)
}
func nativeTodoReminderWaitMin(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
func nativeTodoReminderWaitGrantValid(g nativeTodoReminderWaitGrant, durable bool) bool {
	if !nativeTodoReminderWaitID.MatchString(g.WaitID) || !personal.ValidMandateID(g.MandateID) || g.MandateID != nativeTodoReminderMandateID(g.RecordID) || !decisionRecordID.MatchString(g.ReminderID) || g.ReminderID == g.RecordID || g.Revision == 0 || g.Revision > nativeTodoReminderMaxRevision-2 || g.DurationMinutes < 1 || g.DurationMinutes > 1440 || !contract.ValidEvidenceDigest(g.RootDigest) || !contract.ValidEvidenceDigest(g.CheckpointDigest) || !contract.ValidEvidenceDigest(g.ReviewDigest) || g.ReviewDigest == g.CheckpointDigest || g.RootDigest == g.ReviewDigest || g.CreatedAt.IsZero() || g.DueAt.IsZero() || g.MandateUntil.IsZero() || !g.Until.After(g.CreatedAt) || !g.DueAt.Add(time.Nanosecond).Before(g.Until) || !g.Until.Equal(nativeTodoReminderWaitMin(g.CreatedAt.Add(time.Duration(g.DurationMinutes)*time.Minute), g.MandateUntil)) || !g.ValidUntil.Equal(nativeTodoReminderWaitMin(g.CreatedAt.Add(5*time.Minute), g.Until)) {
		return false
	}
	if durable {
		if g.StartedAt.IsZero() || g.StartedAt.Before(g.CreatedAt) || !g.StartedAt.Before(g.ValidUntil) {
			return false
		}
	} else if !g.StartedAt.IsZero() {
		return false
	}
	proof, e := nativeTodoReminderWaitReviewDigest(g)
	return e == nil && proof == g.ReviewDigest
}
func nativeTodoReminderWaitIntentValid(g nativeTodoReminderWaitGrant, i nativeTodoReminderWaitIntent) bool {
	return nativeTodoReminderWaitGrantValid(g, true) && i.WaitID == g.WaitID && i.MandateID == g.MandateID && i.ReviewDigest == g.ReviewDigest && i.RootDigest == g.RootDigest && i.CheckpointDigest == g.CheckpointDigest && i.Revision == g.Revision && !i.At.Before(g.StartedAt) && i.At.After(g.DueAt) && i.At.Before(g.Until)
}
func nativeTodoReminderWaitFinalValid(g nativeTodoReminderWaitGrant, f nativeTodoReminderWaitFinal) bool {
	if !nativeTodoReminderWaitGrantValid(g, true) || f.WaitID != g.WaitID || f.ReviewDigest != g.ReviewDigest || f.EndedAt.IsZero() || f.Reason != "clock_regressed" && f.EndedAt.Before(g.StartedAt) {
		return false
	}
	if !f.CheckAttempted {
		if f.Result != nil {
			return false
		}
		switch f.Reason {
		case "stopped", "mandate_changed", "todo_changed", "clock_regressed":
			return true
		case "elapsed":
			return !f.EndedAt.Before(g.Until)
		}
		return false
	}
	r := f.Result
	if r == nil || r.Status != "checked" || r.MandateID != g.MandateID || r.RecordID != g.RecordID || r.ReminderID != g.ReminderID || r.DueAt == nil || !r.DueAt.Equal(g.DueAt) || r.Until == nil || !r.Until.Equal(g.MandateUntil) || r.UpdatedAt == nil || r.UpdatedAt.After(f.EndedAt) {
		return false
	}
	switch f.Reason {
	case "created":
		return r.State == "created" && r.Phase == "created" && r.Revision == g.Revision+2 && r.ReminderCreatedAt != nil && r.ReminderCreatedAt.After(g.DueAt) && !r.ReminderCreatedAt.Before(g.StartedAt) && r.ReminderCreatedAt.Before(g.Until) && (r.ReminderObservation == "found" || r.ReminderObservation == "not_found" || r.ReminderObservation == "unconfirmed")
	case "invalidated":
		return r.State == "invalidated" && r.Phase == "invalidated" && r.Revision == g.Revision+1 && r.ReminderCreatedAt == nil && r.ReminderObservation == ""
	default:
		return false
	}
}
