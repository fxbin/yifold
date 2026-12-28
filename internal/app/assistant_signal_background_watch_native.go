// [INPUT]: 原公开信号委托、独立后台许可和原三坐标。
// [OUTPUT]: 只读精确预览、一次领取与历史结算事实。
// [POS]: 后台只有一次原来源检查；不启动任务、模型或额外来源。
package app

import (
	"context"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

const nativeSignalBackgroundWatchMode = "background"

type NativeSignalBackgroundWatchPreview struct {
	NativeSignalWatchPreview
	Mode string `json:"mode"`
}

type NativeSignalBackgroundWatchStartRequest struct {
	NativeSignalWatchRequest
	WatchID                   string    `json:"watch_id"`
	CreatedAt                 time.Time `json:"created_at"`
	Until                     time.Time `json:"until"`
	ValidUntil                time.Time `json:"valid_until"`
	ReviewDigest              string    `json:"review_digest"`
	Mode                      string    `json:"mode"`
	AllowBackgroundPublicRead bool      `json:"allow_background_public_read"`
}

type NativeSignalBackgroundWatchStatusRequest struct {
	MandateID string `json:"mandate_id"`
	Revision  uint64 `json:"revision"`
	WatchID   string `json:"watch_id"`
}

type NativeSignalBackgroundWatchReceipt struct {
	MandateID    string `json:"mandate_id"`
	Revision     uint64 `json:"revision"`
	WatchID      string `json:"watch_id"`
	Mode         string `json:"mode"`
	ReviewDigest string `json:"review_digest"`
	Status       string `json:"status"`
}

// Status 只表示原领取或实际结算已核对。没有进程仍在线、已发送或可重新派发的推断。
type NativeSignalBackgroundWatchView struct {
	MandateID       string     `json:"mandate_id"`
	Revision        uint64     `json:"revision"`
	WatchID         string     `json:"watch_id"`
	Status          string     `json:"status"`
	Mode            string     `json:"mode,omitempty"`
	ReviewDigest    string     `json:"review_digest,omitempty"`
	LaunchedAt      *time.Time `json:"launched_at,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	MaxChecks       *int       `json:"max_checks,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	LastRevision    uint64     `json:"last_revision,omitempty"`
	ChecksAttempted *int       `json:"checks_attempted,omitempty"`
	ChecksConfirmed *int       `json:"checks_confirmed,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	LastResult      string     `json:"last_result,omitempty"`
}

func nativeSignalBackgroundWatchReviewDigest(g nativeSignalBackgroundWatchGrant) (string, error) {
	if !nativeSignalBackgroundWatchGrantValid(g) {
		return "", errNativeSignalWatch
	}
	return canonicaljson.Fingerprint("yifold-native-signal-background-watch-review-v1", struct {
		Mode  string
		Grant nativeSignalBackgroundWatchGrant
	}{nativeSignalBackgroundWatchMode, g})
}

func nativeSignalBackgroundStatusRequestOK(q NativeSignalBackgroundWatchStatusRequest) bool {
	return validNativeTrackAction(q.MandateID, q.Revision) && nativeWatchIDPattern.MatchString(q.WatchID)
}

func nativeSignalBackgroundStartRequestOK(q NativeSignalBackgroundWatchStartRequest) bool {
	return q.Mode == nativeSignalBackgroundWatchMode && q.AllowBackgroundPublicRead &&
		nativeSignalBackgroundWatchGrantValid(nativeSignalBackgroundWatchGrant{WatchID: q.WatchID, MandateID: q.MandateID, ReviewDigest: q.ReviewDigest, Revision: q.Revision,
			DurationMinutes: q.DurationMinutes, MaxChecks: q.MaxChecks, CreatedAt: q.CreatedAt, Until: q.Until, ValidUntil: q.ValidUntil})
}

func (s Service) PreviewNativeSignalBackgroundWatch(ctx context.Context, state string, q NativeSignalWatchRequest) (NativeSignalBackgroundWatchPreview, error) {
	var out NativeSignalBackgroundWatchPreview
	if ctx == nil || !validNativeSignalWatch(q) || q.MaxChecks != 1 {
		return out, errNativeSignalWatch
	}
	p, e := s.PreviewNativeSignalWatch(ctx, state, q)
	if e != nil {
		return out, e
	}
	g := nativeSignalBackgroundWatchGrantFromPlan(p)
	proof, e := nativeSignalBackgroundWatchReviewDigest(g)
	if e != nil || !contract.ValidEvidenceDigest(proof) || proof == p.ReviewDigest {
		return out, errNativeSignalWatch
	}
	p.ReviewDigest = proof
	return NativeSignalBackgroundWatchPreview{NativeSignalWatchPreview: p, Mode: nativeSignalBackgroundWatchMode}, ctx.Err()
}

func nativeSignalBackgroundLaunchMatches(l nativeSignalBackgroundWatchLaunch, mandateID string, revision uint64, watchID string) bool {
	g := l.Grant
	return nativeSignalBackgroundWatchLaunchValid(l) && g.MandateID == mandateID && g.Revision == revision && g.WatchID == watchID
}

func (Service) claimNativeSignalBackgroundWatch(ctx context.Context, state string, q NativeSignalBackgroundWatchStartRequest, clock func() time.Time) (nativeSignalBackgroundWatchLaunch, error) {
	var out nativeSignalBackgroundWatchLaunch
	if ctx == nil || clock == nil || !nativeSignalBackgroundStartRequestOK(q) {
		return out, errNativeSignalWatch
	}
	tracked := trackedNativeTodoReminderBackgroundClock(clock)
	initial, e := readNativeSignalWatchSnapshot(ctx, state, q.MandateID)
	if e != nil {
		return out, e
	}
	p, e := prepareNativeSignalWatch(initial.root, initial.mandate, initial.file, initial.base, q.NativeSignalWatchRequest, q.CreatedAt.UTC(), tracked())
	if e != nil || p.WatchID != q.WatchID || !p.Until.Equal(q.Until) || !p.ValidUntil.Equal(q.ValidUntil) {
		return out, errNativeSignalWatch
	}
	g := nativeSignalBackgroundWatchGrantFromPlan(p)
	outer, e := nativeSignalBackgroundWatchReviewDigest(g)
	if e != nil || outer != q.ReviewDigest || outer == p.ReviewDigest {
		return out, errNativeSignalWatch
	}
	l, e := reserveNativeSignalBackgroundWatchLaunch(ctx, state, p, outer, tracked)
	if e != nil {
		return out, e
	}
	if !nativeSignalBackgroundLaunchMatches(l, q.MandateID, q.Revision, q.WatchID) || !reflect.DeepEqual(l.Grant, g) || l.ReviewDigest != outer {
		return out, errNativeSignalBackgroundWatchLaunchUnconfirmed
	}
	return l, nil
}

// ServeNativeSignalBackgroundWatch 仅固定子进程消费原一次领取，不接受新的 URL、内层摘要或额外检查。
func (s Service) ServeNativeSignalBackgroundWatch(ctx context.Context, state, mandateID string, revision uint64, watchID, outer, launchDigest string) error {
	v, e := s.serveNativeSignalBackgroundWatch(ctx, state, mandateID, revision, watchID, outer, launchDigest, time.Now, waitNativeSignalWatch, tools.PublicSource)
	if e != nil {
		return e
	}
	if v.Status != "ended" {
		return errNativeSignalWatch
	}
	return nil
}

// 测试替换明确的读取函数，不改变物理领取、原锁、上下文或一次检查约束。
func (Service) serveNativeSignalBackgroundWatch(ctx context.Context, state, mandateID string, revision uint64, watchID, outer, launchDigest string, clock func() time.Time, wait func(context.Context, time.Duration) error, read nativeSourceReader) (out NativeSignalWatchView, err error) {
	unknown := NativeSignalWatchView{WatchID: watchID, Status: "unconfirmed"}
	if ctx == nil || clock == nil || wait == nil || read == nil ||
		!nativeSignalBackgroundStatusRequestOK(NativeSignalBackgroundWatchStatusRequest{MandateID: mandateID, Revision: revision, WatchID: watchID}) ||
		!contract.ValidEvidenceDigest(outer) || !contract.ValidEvidenceDigest(launchDigest) || outer == launchDigest {
		return unknown, errNativeSignalWatch
	}
	tracked := trackedNativeTodoReminderBackgroundClock(clock)
	h, e := consumeNativeSignalBackgroundWatchLaunch(ctx, state, mandateID, revision, watchID, outer, launchDigest, tracked)
	if e != nil {
		return unknown, e
	}
	defer func() {
		if ce := h.Close(); ce != nil {
			out, err = unknown, errNativeSignalWatch
		}
	}()
	l := h.launch
	if !nativeSignalBackgroundLaunchMatches(l, mandateID, revision, watchID) || l.ReviewDigest != outer || l.LaunchDigest != launchDigest {
		return unknown, errNativeSignalWatch
	}
	g := l.Grant
	q := NativeSignalWatchStartRequest{NativeSignalWatchRequest: NativeSignalWatchRequest{MandateID: g.MandateID, Revision: g.Revision, DurationMinutes: g.DurationMinutes, MaxChecks: g.MaxChecks},
		WatchID: g.WatchID, CreatedAt: g.CreatedAt, Until: g.Until, ValidUntil: g.ValidUntil, ReviewDigest: g.ReviewDigest, AllowPublicRead: true}
	return watchNativeSignalTrackWithBackground(ctx, state, q, tracked, wait, read, h)
}

func signalBackgroundTime(t time.Time) *time.Time {
	at := t.UTC()
	return &at
}

func (Service) ReadNativeSignalBackgroundWatchStatus(ctx context.Context, state string, q NativeSignalBackgroundWatchStatusRequest) (NativeSignalBackgroundWatchView, error) {
	var empty NativeSignalBackgroundWatchView
	if ctx == nil || !nativeSignalBackgroundStatusRequestOK(q) {
		return empty, errNativeSignalWatch
	}
	unknown := NativeSignalBackgroundWatchView{MandateID: q.MandateID, Revision: q.Revision, WatchID: q.WatchID, Status: "unconfirmed"}
	l, found, consumed, inner, e := readNativeSignalBackgroundWatchStatus(ctx, state, q.MandateID, q.Revision, q.WatchID)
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
	if !nativeSignalBackgroundLaunchMatches(l, q.MandateID, q.Revision, q.WatchID) {
		return unknown, nil
	}
	v, g := unknown, l.Grant
	v.Status, v.Mode, v.ReviewDigest = "launch_reserved", nativeSignalBackgroundWatchMode, l.ReviewDigest
	max := g.MaxChecks
	v.LaunchedAt, v.Until, v.MaxChecks = signalBackgroundTime(l.LaunchedAt), signalBackgroundTime(g.Until), &max
	if consumed {
		v.Status = "child_claimed"
	}
	if reflect.DeepEqual(inner, NativeSignalWatchView{WatchID: q.WatchID, Status: "not_found"}) {
		return v, nil
	}
	if !consumed || !nativeSignalBackgroundInnerMatches(inner, l) {
		return unknown, nil
	}
	v.Status, v.StartedAt, v.LastRevision = "watch_claimed", signalBackgroundTime(*inner.StartedAt), inner.LastRevision
	a, b := *inner.ChecksAttempted, *inner.ChecksConfirmed
	v.ChecksAttempted, v.ChecksConfirmed, v.Reason, v.LastResult = &a, &b, inner.Reason, inner.LastResult
	if inner.Status == "ended" {
		v.Status = "ended"
	}
	return v, nil
}

func nativeSignalBackgroundInnerMatches(v NativeSignalWatchView, l nativeSignalBackgroundWatchLaunch) bool {
	g := l.Grant
	if v.WatchID != g.WatchID || v.MandateID != g.MandateID || v.BaseRevision != g.Revision || v.ReviewDigest != l.ReviewDigest ||
		v.StartedAt == nil || v.StartedAt.Before(l.LaunchedAt) || !v.StartedAt.Before(g.ValidUntil) || v.Until == nil || !v.Until.Equal(g.Until) ||
		v.MaxChecks == nil || *v.MaxChecks != 1 || v.ChecksAttempted == nil || v.ChecksConfirmed == nil ||
		!validNativeWatchReason(v.Reason) || (v.Status != "ended" && v.Status != "unconfirmed") {
		return false
	}
	a, b := *v.ChecksAttempted, *v.ChecksConfirmed
	return a >= 0 && a <= 1 && b >= 0 && b <= a && v.LastRevision == g.Revision+uint64(b) &&
		(b == 0 && v.LastResult == "" || b == 1 && validNativeWatchResult(v.LastResult)) &&
		(v.Status != "ended" || a == b && v.Reason != "unknown" && v.Reason != "pending")
}
