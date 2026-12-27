package app

import (
	"context"
	"errors"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// NativeTodoReminderAckRequest only names the already-created native reminder.
// Acknowledging the reminder never completes or removes the original todo.
type NativeTodoReminderAckRequest struct {
	MandateID  string `json:"mandate_id"`
	ReminderID string `json:"reminder_id"`
}

type NativeTodoReminderAckView struct {
	NativeTodoReminderAckRequest
	Status     string     `json:"status"`
	BaseDigest string     `json:"base_digest,omitempty"`
	TodoID     string     `json:"todo_id,omitempty"`
	CreatedAt  *time.Time `json:"created_at,omitempty"`
	ClosedAt   *time.Time `json:"closed_at,omitempty"`
}

type NativeTodoReminderAckPreviewRequest struct {
	NativeTodoReminderAckRequest
	BaseDigest string `json:"base_digest"`
}

type NativeTodoReminderAckPreview struct {
	NativeTodoReminderAckPreviewRequest
	Status       string                    `json:"status"`
	View         NativeTodoReminderAckView `json:"view"`
	ReviewedAt   *time.Time                `json:"reviewed_at,omitempty"`
	ValidUntil   *time.Time                `json:"valid_until,omitempty"`
	ReviewDigest string                    `json:"review_digest,omitempty"`
}

type NativeTodoReminderAckConfirmRequest struct {
	NativeTodoReminderAckPreviewRequest
	ReviewedAt            time.Time `json:"reviewed_at"`
	ValidUntil            time.Time `json:"valid_until"`
	ReviewDigest          string    `json:"review_digest"`
	AllowLocalAcknowledge bool      `json:"allow_local_acknowledge"`
}

type NativeTodoReminderAckReceipt struct {
	NativeTodoReminderAckPreviewRequest
	ReviewDigest string     `json:"review_digest"`
	Status       string     `json:"status"`
	NewDigest    string     `json:"new_digest,omitempty"`
	ClosedAt     *time.Time `json:"closed_at,omitempty"`
}

var errNativeTodoReminderAck = errors.New("本机提醒、资料版本或已阅确认已变化，请重新核对")

func nativeTodoReminderAckRequestValid(q NativeTodoReminderAckRequest) bool {
	return personal.ValidMandateID(q.MandateID) && decisionRecordID.MatchString(q.ReminderID)
}

func nativeTodoReminderAckRecordValid(q NativeTodoReminderAckRequest, c nativeTodoReminderCheckpoint, r PersonalRecord, base string) bool {
	return nativeTodoReminderAckRequestValid(q) && nativeTodoReminderCheckpointValid(c) && c.State == "created" &&
		c.MandateID == q.MandateID && c.ReminderID == q.ReminderID && c.ReminderCreatedAt != nil &&
		contract.ValidEvidenceDigest(base) && r.ID == q.ReminderID && r.Category == contract.CapabilityReminder &&
		r.Validate() == nil && r.Text == nativeTodoReminderText(c.RecordID) && r.At != nil &&
		r.At.Equal(*c.ReminderCreatedAt) && r.Created.Equal(*c.ReminderCreatedAt) &&
		nativeTodoReminderHistoryTime(r.Created) && (r.Closed == nil || nativeTodoReminderHistoryTime(*r.Closed))
}

func nativeTodoReminderAckView(q NativeTodoReminderAckRequest, c nativeTodoReminderCheckpoint, r PersonalRecord, base, status string) NativeTodoReminderAckView {
	v := NativeTodoReminderAckView{NativeTodoReminderAckRequest: q, Status: "unconfirmed"}
	switch status {
	case "not_found", "not_created", "unconfirmed":
		// Never project a partially observed record or version.
		v.Status = status
		return v
	case "open", "closed":
		if !nativeTodoReminderAckRecordValid(q, c, r, base) || (status == "closed") != (r.Closed != nil) {
			return v
		}
		v.Status, v.BaseDigest, v.TodoID, v.CreatedAt = status, base, c.RecordID, nativeTodoReminderTime(r.Created)
		if r.Closed != nil {
			v.ClosedAt = nativeTodoReminderTime(*r.Closed)
		}
	}
	return v
}

// ReadNativeTodoReminderAckStatus cold-reads only the original created
// reminder. A historical created checkpoint is not rewritten or demoted.
func (Service) ReadNativeTodoReminderAckStatus(ctx context.Context, state string, q NativeTodoReminderAckRequest) (NativeTodoReminderAckView, error) {
	if !nativeTodoReminderAckRequestValid(q) {
		return NativeTodoReminderAckView{}, errNativeTodoReminderAck
	}
	unknown := NativeTodoReminderAckView{NativeTodoReminderAckRequest: q, Status: "unconfirmed"}
	c, r, base, status, err := readNativeTodoReminderAck(ctx, state, q.MandateID, q.ReminderID)
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	if err != nil {
		return unknown, nil
	}
	return nativeTodoReminderAckView(q, c, r, base, status), nil
}

func nativeTodoReminderAckProof(c nativeTodoReminderCheckpoint, r PersonalRecord, base string, reviewed, until time.Time) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-ack-v1", struct {
		Checkpoint             nativeTodoReminderCheckpoint
		Record                 PersonalRecord
		BaseDigest             string
		ReviewedAt, ValidUntil time.Time
	}{c, r, base, reviewed.UTC(), until.UTC()})
}

func nativeTodoReminderAckWindow(reviewed, now time.Time, r PersonalRecord) (time.Time, error) {
	until, err := nativeTodoWindow(reviewed, now)
	if err != nil || reviewed.Before(r.Created) {
		return time.Time{}, errNativeTodoReminderAck
	}
	return until, nil
}

func prepareNativeTodoReminderAck(q NativeTodoReminderAckPreviewRequest, c nativeTodoReminderCheckpoint, r PersonalRecord, base, status string, reviewed, now time.Time) (NativeTodoReminderAckPreview, error) {
	if !contract.ValidEvidenceDigest(q.BaseDigest) || q.BaseDigest != base {
		return NativeTodoReminderAckPreview{}, errNativeTodoReminderAck
	}
	v := nativeTodoReminderAckView(q.NativeTodoReminderAckRequest, c, r, base, status)
	if v.Status != "open" && v.Status != "closed" {
		return NativeTodoReminderAckPreview{}, errNativeTodoReminderAck
	}
	until, err := nativeTodoReminderAckWindow(reviewed, now, r)
	if err != nil || reviewed.Before(c.UpdatedAt) || r.Closed != nil && reviewed.Before(*r.Closed) {
		return NativeTodoReminderAckPreview{}, errNativeTodoReminderAck
	}
	p := NativeTodoReminderAckPreview{NativeTodoReminderAckPreviewRequest: q, View: v}
	if v.Status == "closed" {
		p.Status = "existing"
		return p, nil
	}
	proof, err := nativeTodoReminderAckProof(c, r, base, reviewed, until)
	if err != nil || !validNativeTodoConfirmation(base, proof) {
		return NativeTodoReminderAckPreview{}, errNativeTodoReminderAck
	}
	p.Status, p.ReviewedAt, p.ValidUntil, p.ReviewDigest = "reviewable", nativeTodoReminderTime(reviewed), nativeTodoReminderTime(until), proof
	return p, nil
}

// PreviewNativeTodoReminderAck freezes a single exact reminder and a five
// minute acknowledgement proof. It creates no lock or other state.
func (s Service) PreviewNativeTodoReminderAck(ctx context.Context, state string, q NativeTodoReminderAckPreviewRequest) (NativeTodoReminderAckPreview, error) {
	return s.previewNativeTodoReminderAck(ctx, state, q, time.Now)
}

func (Service) previewNativeTodoReminderAck(ctx context.Context, state string, q NativeTodoReminderAckPreviewRequest, clock func() time.Time) (NativeTodoReminderAckPreview, error) {
	if !nativeTodoReminderAckRequestValid(q.NativeTodoReminderAckRequest) || !contract.ValidEvidenceDigest(q.BaseDigest) || clock == nil {
		return NativeTodoReminderAckPreview{}, errNativeTodoReminderAck
	}
	c, r, base, status, err := readNativeTodoReminderAck(ctx, state, q.MandateID, q.ReminderID)
	if err != nil {
		return NativeTodoReminderAckPreview{}, err
	}
	if ce := ctx.Err(); ce != nil {
		return NativeTodoReminderAckPreview{}, ce
	}
	now := clock().UTC()
	return prepareNativeTodoReminderAck(q, c, r, base, status, now, now)
}

// ConfirmNativeTodoReminderAck closes only the previously reviewed original
// reminder. It must not restart or check the original mandate.
func (s Service) ConfirmNativeTodoReminderAck(ctx context.Context, state string, q NativeTodoReminderAckConfirmRequest) (NativeTodoReminderAckReceipt, error) {
	return s.confirmNativeTodoReminderAck(ctx, state, q, time.Now)
}

func (Service) confirmNativeTodoReminderAck(ctx context.Context, state string, q NativeTodoReminderAckConfirmRequest, clock func() time.Time) (NativeTodoReminderAckReceipt, error) {
	if !nativeTodoReminderAckRequestValid(q.NativeTodoReminderAckRequest) || !q.AllowLocalAcknowledge ||
		!validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || clock == nil {
		return NativeTodoReminderAckReceipt{}, errNativeTodoReminderAck
	}
	c, r, base, status, err := readNativeTodoReminderAck(ctx, state, q.MandateID, q.ReminderID)
	if err != nil {
		return NativeTodoReminderAckReceipt{}, err
	}
	if ce := ctx.Err(); ce != nil {
		return NativeTodoReminderAckReceipt{}, ce
	}
	reviewed := q.ReviewedAt.UTC()
	// Track every confirmation sample, including the storage preflight
	// and each publication edge. Once regressed, return an invalid time
	// rather than allow a later recovery to disguise the regression.
	var last time.Time
	regressed := false
	trackedClock := func() time.Time {
		now := clock().UTC()
		if now.IsZero() || !last.IsZero() && now.Before(last) {
			regressed = true
		}
		if regressed {
			return time.Time{}
		}
		last = now
		return now
	}
	verify := func(now time.Time) error {
		if ce := ctx.Err(); ce != nil {
			return ce
		}
		p, err := prepareNativeTodoReminderAck(q.NativeTodoReminderAckPreviewRequest, c, r, base, status, reviewed, now.UTC())
		if err != nil || p.Status != "reviewable" || p.ValidUntil == nil || !q.ValidUntil.Equal(*p.ValidUntil) || q.ReviewDigest != p.ReviewDigest {
			return errNativeTodoReminderAck
		}
		return nil
	}
	if err = verify(trackedClock()); err != nil {
		return NativeTodoReminderAckReceipt{}, err
	}
	unknown := NativeTodoReminderAckReceipt{NativeTodoReminderAckPreviewRequest: q.NativeTodoReminderAckPreviewRequest, ReviewDigest: q.ReviewDigest, Status: "unconfirmed"}
	saved, newBase, err := applyNativeTodoReminderAck(ctx, state, c, base, r, reviewed, q.ValidUntil.UTC(), trackedClock, verify)
	if err != nil || regressed || ctx.Err() != nil || !contract.ValidEvidenceDigest(newBase) || newBase == base || newBase == q.ReviewDigest ||
		!nativeTodoReminderAckRecordValid(q.NativeTodoReminderAckRequest, c, saved, newBase) || saved.Closed == nil ||
		saved.Closed.Before(reviewed) || !saved.Closed.Before(q.ValidUntil) {
		return unknown, nil
	}
	expect := r
	expect.Closed = saved.Closed
	if !reflect.DeepEqual(expect, saved) {
		return unknown, nil
	}
	out := unknown
	out.Status, out.NewDigest, out.ClosedAt = "applied", newBase, nativeTodoReminderTime(*saved.Closed)
	return out, nil
}
