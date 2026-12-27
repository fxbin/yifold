// [INPUT]: 原本机提醒委托、明确后台窗口与独立一次性领取。
// [OUTPUT]: 后台原授权预览、固定子进程使用的原领取、原三坐标冷读。
// [POS]: 复用原一次性本机等待及检查；不访问工作区、配置、凭据、模型或网络。
package app

import (
	"context"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const nativeTodoReminderBackgroundMode = "background"

type NativeTodoReminderBackgroundWaitPreview struct {
	NativeTodoReminderWaitPreview
	Mode string `json:"mode"`
}

type NativeTodoReminderBackgroundWaitStartRequest struct {
	NativeTodoReminderWaitRequest
	WaitID                       string    `json:"wait_id"`
	ReviewDigest                 string    `json:"review_digest"`
	Mode                         string    `json:"mode"`
	CreatedAt                    time.Time `json:"created_at"`
	Until                        time.Time `json:"until"`
	ValidUntil                   time.Time `json:"valid_until"`
	AllowBackgroundLocalReminder bool      `json:"allow_background_local_reminder"`
}

type NativeTodoReminderBackgroundWaitStatusRequest struct {
	MandateID string `json:"mandate_id"`
	Revision  uint64 `json:"revision"`
	WaitID    string `json:"wait_id"`
}

type NativeTodoReminderBackgroundWaitReceipt struct {
	MandateID    string `json:"mandate_id"`
	Revision     uint64 `json:"revision"`
	WaitID       string `json:"wait_id"`
	Mode         string `json:"mode"`
	ReviewDigest string `json:"review_digest"`
	Status       string `json:"status"`
}

// The original launch and consumption are historical facts, not live PID
// observations. Missing terminal evidence never implies no reminder was written.
type NativeTodoReminderBackgroundWaitView struct {
	MandateID      string                  `json:"mandate_id"`
	Revision       uint64                  `json:"revision"`
	WaitID         string                  `json:"wait_id"`
	Status         string                  `json:"status"`
	Mode           string                  `json:"mode,omitempty"`
	ReviewDigest   string                  `json:"review_digest,omitempty"`
	RecordID       string                  `json:"record_id,omitempty"`
	ReminderID     string                  `json:"reminder_id,omitempty"`
	DueAt          *time.Time              `json:"due_at,omitempty"`
	Until          *time.Time              `json:"until,omitempty"`
	LaunchedAt     *time.Time              `json:"launched_at,omitempty"`
	StartedAt      *time.Time              `json:"started_at,omitempty"`
	EndedAt        *time.Time              `json:"ended_at,omitempty"`
	Reason         string                  `json:"reason,omitempty"`
	CheckAttempted *bool                   `json:"check_attempted,omitempty"`
	Result         *NativeTodoReminderView `json:"result,omitempty"`
}

func nativeTodoReminderBackgroundReviewDigest(g nativeTodoReminderWaitGrant) (string, error) {
	if !nativeTodoReminderWaitGrantValid(g, false) {
		return "", errNativeTodoReminderWait
	}
	return canonicaljson.Fingerprint("yifold-native-todo-reminder-background-review-v1", struct {
		Mode  string
		Grant nativeTodoReminderWaitGrant
	}{nativeTodoReminderBackgroundMode, g})
}

func nativeTodoReminderBackgroundStatusRequestOK(q NativeTodoReminderBackgroundWaitStatusRequest) bool {
	return personal.ValidMandateID(q.MandateID) && q.Revision > 0 && q.Revision <= nativeTodoReminderMaxRevision-2 && nativeTodoReminderWaitID.MatchString(q.WaitID)
}
func nativeTodoReminderBackgroundStartRequestOK(q NativeTodoReminderBackgroundWaitStartRequest) bool {
	return q.Mode == nativeTodoReminderBackgroundMode && q.AllowBackgroundLocalReminder && nativeTodoReminderWaitRequestOK(q.NativeTodoReminderWaitRequest) && nativeTodoReminderWaitID.MatchString(q.WaitID) && contract.ValidEvidenceDigest(q.ReviewDigest) &&
		!q.CreatedAt.IsZero() && !q.Until.IsZero() && !q.ValidUntil.IsZero() && q.Until.After(q.CreatedAt) && !q.Until.After(q.CreatedAt.Add(time.Duration(q.DurationMinutes)*time.Minute)) && q.ValidUntil.Equal(nativeTodoReminderWaitMin(q.CreatedAt.Add(5*time.Minute), q.Until))
}

// PreviewNativeTodoReminderBackgroundWait 明确区别于前台等待的摘要。
// 原 B30 摘要仍只存在内部 grant，绝不作为新的后台同意返回。
func (s Service) PreviewNativeTodoReminderBackgroundWait(ctx context.Context, state string, q NativeTodoReminderWaitRequest) (NativeTodoReminderBackgroundWaitPreview, error) {
	return s.previewNativeTodoReminderBackgroundWait(ctx, state, q, time.Now)
}
func (Service) previewNativeTodoReminderBackgroundWait(ctx context.Context, state string, q NativeTodoReminderWaitRequest, clock func() time.Time) (NativeTodoReminderBackgroundWaitPreview, error) {
	if ctx == nil || clock == nil || !nativeTodoReminderWaitRequestOK(q) {
		return NativeTodoReminderBackgroundWaitPreview{}, errNativeTodoReminderWait
	}
	now := clock().UTC()
	p, e := prepareNativeTodoReminderWait(ctx, state, q, domain.NewID("wait"), now, now)
	if e != nil {
		return NativeTodoReminderBackgroundWaitPreview{}, e
	}
	outer, e := nativeTodoReminderBackgroundReviewDigest(p.grant)
	if e != nil || !contract.ValidEvidenceDigest(outer) || outer == p.grant.ReviewDigest {
		return NativeTodoReminderBackgroundWaitPreview{}, errNativeTodoReminderWait
	}
	p.preview.ReviewDigest = outer
	return NativeTodoReminderBackgroundWaitPreview{NativeTodoReminderWaitPreview: p.preview, Mode: nativeTodoReminderBackgroundMode}, ctx.Err()
}

// The caller supplies time once per observation. A cross-boundary regression
// stays invalid for the remainder of this launch or child; no new time budget.
func trackedNativeTodoReminderBackgroundClock(clock func() time.Time) func() time.Time {
	var last time.Time
	regressed := false
	return func() time.Time {
		at := clock().UTC()
		if at.IsZero() || !last.IsZero() && at.Before(last) {
			regressed = true
		}
		if regressed {
			return time.Time{}
		}
		last = at
		return at
	}
}

func (Service) claimNativeTodoReminderBackgroundWait(ctx context.Context, state string, q NativeTodoReminderBackgroundWaitStartRequest, clock func() time.Time) (nativeTodoReminderBackgroundLaunch, error) {
	var empty nativeTodoReminderBackgroundLaunch
	if ctx == nil || clock == nil || !nativeTodoReminderBackgroundStartRequestOK(q) {
		return empty, errNativeTodoReminderWait
	}
	tracked := trackedNativeTodoReminderBackgroundClock(clock)
	p, e := prepareNativeTodoReminderWait(ctx, state, q.NativeTodoReminderWaitRequest, q.WaitID, q.CreatedAt.UTC(), tracked())
	if e != nil || !p.grant.Until.Equal(q.Until) || !p.grant.ValidUntil.Equal(q.ValidUntil) {
		return empty, errNativeTodoReminderWait
	}
	outer, e := nativeTodoReminderBackgroundReviewDigest(p.grant)
	if e != nil || outer != q.ReviewDigest || outer == p.grant.ReviewDigest {
		return empty, errNativeTodoReminderWait
	}
	launch, e := reserveNativeTodoReminderBackgroundLaunch(ctx, state, p.grant, outer, tracked)
	if e != nil {
		return empty, e
	}
	if launch.Mode != nativeTodoReminderBackgroundMode || launch.ReviewDigest != outer || !reflect.DeepEqual(launch.Grant, p.grant) || !contract.ValidEvidenceDigest(launch.LaunchDigest) || !contract.ValidEvidenceDigest(launch.RootIdentity) || launch.LaunchedAt.Before(p.grant.CreatedAt) || !launch.LaunchedAt.Before(p.grant.ValidUntil) {
		return empty, errNativeTodoReminderBackgroundLaunchUnconfirmed
	}
	return launch, nil
}

// ServeNativeTodoReminderBackgroundWait is the sole fixed headless child entry.
// It can never create a fresh grant or upgrade a foreground digest. The child
// consumes the exact durable parent claim once before acquiring the old wait.
func (s Service) ServeNativeTodoReminderBackgroundWait(ctx context.Context, state, mandateID string, revision uint64, waitID, outer, launchDigest string) error {
	v, e := s.serveNativeTodoReminderBackgroundWait(ctx, state, mandateID, revision, waitID, outer, launchDigest, time.Now, waitNativeTodoReminderTimer)
	if e != nil {
		return e
	}
	if v.Status != "ended" {
		return errNativeTodoReminderWait
	}
	return nil
}
func (s Service) serveNativeTodoReminderBackgroundWait(ctx context.Context, state, mandateID string, revision uint64, waitID, outer, launchDigest string, clock func() time.Time, wait func(context.Context, time.Duration) error) (out NativeTodoReminderWaitView, err error) {
	unknown := nativeTodoReminderWaitUnknown(waitID)
	if ctx == nil || clock == nil || wait == nil || !nativeTodoReminderBackgroundStatusRequestOK(NativeTodoReminderBackgroundWaitStatusRequest{MandateID: mandateID, Revision: revision, WaitID: waitID}) || !contract.ValidEvidenceDigest(outer) || !contract.ValidEvidenceDigest(launchDigest) {
		return unknown, errNativeTodoReminderWait
	}
	tracked := trackedNativeTodoReminderBackgroundClock(clock)
	h, e := consumeNativeTodoReminderBackgroundLaunch(ctx, state, mandateID, revision, waitID, outer, launchDigest, tracked)
	if e != nil {
		return unknown, e
	}
	defer func() {
		if ce := h.Close(); ce != nil {
			out, err = unknown, errNativeTodoReminderWait
		}
	}()
	l := h.launch
	g := l.Grant
	proof, e := nativeTodoReminderBackgroundReviewDigest(g)
	if e != nil || proof != outer || l.ReviewDigest != outer || l.Mode != nativeTodoReminderBackgroundMode || l.LaunchDigest != launchDigest || g.MandateID != mandateID || g.Revision != revision || g.WaitID != waitID {
		return unknown, errNativeTodoReminderWait
	}
	// This call is strictly private. The inner foreground-shaped consent
	// is derived only from the consumed background grant, never caller data.
	q := NativeTodoReminderWaitStartRequest{NativeTodoReminderWaitRequest: NativeTodoReminderWaitRequest{MandateID: g.MandateID, Revision: g.Revision, DurationMinutes: g.DurationMinutes}, WaitID: g.WaitID, CreatedAt: g.CreatedAt, Until: g.Until, ValidUntil: g.ValidUntil, ReviewDigest: g.ReviewDigest, AllowLocalReminder: true}
	return s.startNativeTodoReminderWaitWithBackground(ctx, state, q, tracked, wait, h)
}

// ReadNativeTodoReminderBackgroundWaitStatus only reports durable facts for the
// specified launch triple. Never infer process liveness or retry from a lock,
// absent inner wait, or missing final; never reveal the inner review digest.
func (Service) ReadNativeTodoReminderBackgroundWaitStatus(ctx context.Context, state string, q NativeTodoReminderBackgroundWaitStatusRequest) (NativeTodoReminderBackgroundWaitView, error) {
	var empty NativeTodoReminderBackgroundWaitView
	if ctx == nil || !nativeTodoReminderBackgroundStatusRequestOK(q) {
		return empty, errNativeTodoReminderWait
	}
	unknown := NativeTodoReminderBackgroundWaitView{MandateID: q.MandateID, Revision: q.Revision, WaitID: q.WaitID, Status: "unconfirmed"}
	l, found, consumed, e := readNativeTodoReminderBackgroundLaunch(ctx, state, q.MandateID, q.Revision, q.WaitID)
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	if e != nil {
		return unknown, nil
	}
	if !found {
		unknown.Status = "not_found"
		return unknown, nil
	}
	g := l.Grant
	outer, e := nativeTodoReminderBackgroundReviewDigest(g)
	if e != nil || g.MandateID != q.MandateID || g.Revision != q.Revision || g.WaitID != q.WaitID || l.Mode != nativeTodoReminderBackgroundMode || outer != l.ReviewDigest || outer == g.ReviewDigest || !contract.ValidEvidenceDigest(l.LaunchDigest) || !contract.ValidEvidenceDigest(l.RootIdentity) || l.LaunchedAt.Before(g.CreatedAt) || !l.LaunchedAt.Before(g.ValidUntil) {
		return unknown, nil
	}
	v := unknown
	v.Status, v.Mode, v.ReviewDigest, v.RecordID, v.ReminderID = "launch_reserved", nativeTodoReminderBackgroundMode, outer, g.RecordID, g.ReminderID
	v.DueAt, v.Until, v.LaunchedAt = nativeTodoReminderTime(g.DueAt), nativeTodoReminderTime(g.Until), nativeTodoReminderTime(l.LaunchedAt)
	if consumed {
		v.Status = "child_claimed"
	}
	inner, _, final, innerFound, e := readNativeTodoReminderWait(ctx, state, g.WaitID)
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	if e != nil || innerFound && !consumed {
		return unknown, nil
	}
	if innerFound {
		want := g
		want.StartedAt = inner.StartedAt
		if !nativeTodoReminderWaitGrantValid(inner, true) || !reflect.DeepEqual(want, inner) || inner.StartedAt.Before(l.LaunchedAt) {
			return unknown, nil
		}
		v.Status, v.StartedAt = "wait_claimed", nativeTodoReminderTime(inner.StartedAt)
		if final != nil {
			if !nativeTodoReminderWaitFinalValid(inner, *final) {
				return unknown, nil
			}
			attempted := final.CheckAttempted
			v.Status, v.EndedAt, v.Reason, v.CheckAttempted, v.Result = "ended", nativeTodoReminderTime(final.EndedAt), final.Reason, &attempted, final.Result
		}
	}
	// Recheck immutable outer launch+consume after the inner sample.
	// A concurrent claim/changed root cannot turn an observation into a live fact.
	second, again, consumedAgain, e := readNativeTodoReminderBackgroundLaunch(ctx, state, q.MandateID, q.Revision, q.WaitID)
	if ce := ctx.Err(); ce != nil {
		return unknown, ce
	}
	if e != nil || !again || consumedAgain != consumed || !reflect.DeepEqual(second, l) {
		return unknown, nil
	}
	return v, nil
}
