package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

type NativeSignalWatchRequest struct {
	MandateID       string `json:"mandate_id"`
	Revision        uint64 `json:"revision"`
	DurationMinutes int    `json:"duration_minutes"`
	MaxChecks       int    `json:"max_checks"`
}
type NativeSignalWatchStartRequest struct {
	NativeSignalWatchRequest
	WatchID         string    `json:"watch_id"`
	CreatedAt       time.Time `json:"created_at"`
	Until           time.Time `json:"until"`
	ValidUntil      time.Time `json:"valid_until"`
	ReviewDigest    string    `json:"review_digest"`
	AllowPublicRead bool      `json:"allow_public_read"`
}
type NativeSignalWatchPreview struct {
	WatchID         string    `json:"watch_id"`
	MandateID       string    `json:"mandate_id"`
	Revision        uint64    `json:"revision"`
	RecordID        string    `json:"record_id"`
	SourceURL       string    `json:"source_url"`
	Match           string    `json:"match"`
	CreatedAt       time.Time `json:"created_at"`
	Until           time.Time `json:"until"`
	ValidUntil      time.Time `json:"valid_until"`
	ReviewDigest    string    `json:"review_digest"`
	Status          string    `json:"status"`
	DurationMinutes int       `json:"duration_minutes"`
	MaxChecks       int       `json:"max_checks"`
	Checks          int       `json:"checks"`
	ChecksPerformed int       `json:"checks_performed"`
	NextAt          time.Time `json:"next_at"`
	IntervalNS      int64     `json:"interval_ns"`
	MandateUntil    time.Time `json:"mandate_until"`
}
type NativeSignalWatchView struct {
	WatchID         string     `json:"watch_id"`
	Status          string     `json:"status"`
	MandateID       string     `json:"mandate_id,omitempty"`
	ReviewDigest    string     `json:"review_digest,omitempty"`
	BaseRevision    uint64     `json:"base_revision,omitempty"`
	LastRevision    uint64     `json:"last_revision,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	MaxChecks       *int       `json:"max_checks,omitempty"`
	ChecksAttempted *int       `json:"checks_attempted,omitempty"`
	ChecksConfirmed *int       `json:"checks_confirmed,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	LastResult      string     `json:"last_result,omitempty"`
}

var errNativeSignalWatch = errors.New("值守原委托、版本或授权窗口已变化，请重新核对")

func validNativeSignalWatch(q NativeSignalWatchRequest) bool {
	return validNativeTrackAction(q.MandateID, q.Revision) && q.DurationMinutes >= 1 && q.DurationMinutes <= 1440 && q.MaxChecks >= 1 && q.MaxChecks <= 8 && q.Revision <= nativeMaxSignalRevision-uint64(q.MaxChecks)
}

// prepareNativeSignalWatch 绑定当前精确委托和原记录，固定同修订只有一个值守槽。
func prepareNativeSignalWatch(root string, m personal.Mandate, f personalFile, base string, q NativeSignalWatchRequest, created, now time.Time) (NativeSignalWatchPreview, error) {
	var out NativeSignalWatchPreview
	if !validNativeSignalWatch(q) || m.ID != q.MandateID || m.Revision != q.Revision || m.Validate() != nil || m.State != "active" || !contract.ValidEvidenceDigest(base) || created.IsZero() || created.After(now) || created.Before(m.Updated) || !nativeSourceText(m.Spec.Title, 256) || q.MaxChecks > m.Spec.Checks-len(m.History) {
		return out, errNativeSignalWatch
	}
	if phase := m.Phase(now); phase != "due" && phase != "waiting" {
		return out, errNativeSignalWatch
	}
	for _, h := range m.History {
		if h.Signal == personal.SignalPending {
			return out, errNativeSignalWatch
		}
	}
	original, e := nativeBoundTrackRecord(f, m, now)
	if e != nil {
		return out, e
	}
	until := created.Add(time.Duration(q.DurationMinutes) * time.Minute).UTC()
	if m.Spec.Until.Before(until) {
		until = m.Spec.Until
	}
	if original.Expires.Before(until) {
		until = *original.Expires
	}
	valid := created.Add(5 * time.Minute).UTC()
	if until.Before(valid) {
		valid = until
	}
	if !now.Before(valid) || !m.Next.Before(until) {
		return out, errNativeSignalWatch
	}
	id, e := nativeSignalWatchID(root, m.ID, q.Revision)
	if e != nil {
		return out, e
	}
	p := NativeSignalWatchPreview{WatchID: id, MandateID: m.ID, Revision: m.Revision, RecordID: original.ID, SourceURL: original.Source, Match: original.Text[:m.Spec.Signal.MatchBytes], CreatedAt: created.UTC(), Until: until, ValidUntil: valid, Status: "reviewable", DurationMinutes: q.DurationMinutes, MaxChecks: q.MaxChecks, Checks: m.Spec.Checks, ChecksPerformed: len(m.History), NextAt: m.Next, IntervalNS: int64(m.Spec.Every), MandateUntil: m.Spec.Until}
	p.ReviewDigest, e = canonicaljson.Fingerprint("yifold-native-signal-watch-review-v1", struct {
		Plan     NativeSignalWatchPreview
		Base     string
		Mandate  personal.Mandate
		Original PersonalRecord
	}{p, base, m, original})
	if e != nil {
		return out, e
	}
	return p, nil
}

type nativeSignalWatchSnapshot struct {
	root, base string
	mandate    personal.Mandate
	file       personalFile
}

func readNativeSignalWatchSnapshot(ctx context.Context, state, id string) (nativeSignalWatchSnapshot, error) {
	var out nativeSignalWatchSnapshot
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return out, e
	}
	path, e := assistantRoot(state)
	if e != nil {
		return out, e
	}
	root, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return out, e
	}
	m, ok, e := readNativeSignalTrack(ctx, state, id)
	if e != nil || !ok {
		return out, errNativeSignalWatch
	}
	f, base, e := readNativePersonalFile(state, seed)
	if e != nil {
		return out, e
	}
	current, found, e := readNativeSignalTrack(ctx, state, id)
	if e != nil || !found || !reflect.DeepEqual(m, current) {
		return out, errNativeSignalWatch
	}
	next, e := canonicalNativePersonalRoot(path)
	if e != nil || next != root {
		return out, errNativeSignalWatch
	}
	return nativeSignalWatchSnapshot{root: root, base: base, mandate: m, file: f}, ctx.Err()
}

// 后台已经消费的根是物理授权；初读及等待中的重新观察只借用这个原根。
func readNativeSignalWatchSnapshotWithBackground(ctx context.Context, state, id string, bg *nativeSignalBackgroundWatchLaunchHandle) (nativeSignalWatchSnapshot, error) {
	if bg == nil {
		return readNativeSignalWatchSnapshot(ctx, state, id)
	}
	var out nativeSignalWatchSnapshot
	if bg.anchor == nil || bg.launch.Grant.MandateID != id || ctx.Err() != nil {
		return out, errNativeSignalWatch
	}
	root, canonical := bg.anchor.root, bg.anchor.canonical
	if e := bg.VerifyAgainst(root, canonical); e != nil {
		return out, e
	}
	_, seed, e := nativePersonalMemoryScope(state, "explorer")
	if e != nil {
		return out, e
	}
	name := id + ".json"
	mi, e := root.Lstat(name)
	if e != nil || !nativeSignalBackgroundPrivateData(mi) {
		return out, ErrStateCorrupt
	}
	m, e := nativeTrackCheckpoint(root, id, mi)
	if e != nil || m.AgentDigest != seed.Agent || m.Spec.Signal == nil || bg.VerifyAgainst(root, canonical) != nil {
		return out, ErrStateCorrupt
	}
	fi, e := root.Lstat(seed.name())
	if e != nil || !nativeSignalBackgroundPrivateData(fi) {
		return out, ErrStateCorrupt
	}
	f, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || f.absent || bg.VerifyAgainst(root, canonical) != nil {
		return out, ErrStateCorrupt
	}
	again, e := root.Lstat(name)
	if e != nil || !os.SameFile(mi, again) || !nativeSignalBackgroundPrivateData(again) {
		return out, ErrStateCorrupt
	}
	current, e := nativeTrackCheckpoint(root, id, again)
	if e != nil || !reflect.DeepEqual(m, current) {
		return out, ErrStateCorrupt
	}
	finalInfo, e := root.Lstat(seed.name())
	if e != nil || !os.SameFile(fi, finalInfo) || !nativeSignalBackgroundPrivateData(finalInfo) {
		return out, ErrStateCorrupt
	}
	after, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(f, after) || bg.VerifyAgainst(root, canonical) != nil {
		return out, ErrStateCorrupt
	}
	return nativeSignalWatchSnapshot{root: canonical, base: f.baseDigest, mandate: m, file: f.file}, ctx.Err()
}

// PreviewNativeSignalWatch 只读取原绑定，不领取、不联网。
func (Service) PreviewNativeSignalWatch(ctx context.Context, state string, q NativeSignalWatchRequest) (NativeSignalWatchPreview, error) {
	var out NativeSignalWatchPreview
	if !validNativeSignalWatch(q) {
		return out, errNativeSignalWatch
	}
	snap, e := readNativeSignalWatchSnapshot(ctx, state, q.MandateID)
	if e != nil {
		return out, e
	}
	now := time.Now().UTC()
	p, e := prepareNativeSignalWatch(snap.root, snap.mandate, snap.file, snap.base, q, now, now)
	if e != nil {
		return out, e
	}
	// 一个修订的槽一旦被领取，即使从未发送请求也不能另开窗口。
	v, e := readNativeSignalWatch(ctx, state, p.WatchID)
	if e != nil || v.Status != "not_found" || nativeSignalWatchBackgroundSlotsAvailable(ctx, state, p.WatchID) != nil {
		return out, errNativeSignalWatch
	}
	return p, ctx.Err()
}

// ReadNativeSignalWatchStatus 仅返回该前台值守的耐久事实，不把孤立的领取解释为正在运行。
func (Service) ReadNativeSignalWatchStatus(ctx context.Context, state, id string) (NativeSignalWatchView, error) {
	unknown := NativeSignalWatchView{WatchID: id, Status: "unconfirmed"}
	if !nativeWatchIDPattern.MatchString(id) {
		return NativeSignalWatchView{}, ErrTaskConflict
	}
	if e := ctx.Err(); e != nil {
		return NativeSignalWatchView{}, e
	}
	// 后台原槽（含不明确的领取）不属于前台回执。私有冷读仍供原结算使用。
	if background, e := nativeSignalWatchIsBackground(ctx, state, id); e != nil || background {
		return unknown, ctx.Err()
	}
	v, e := readNativeSignalWatch(ctx, state, id)
	if e != nil {
		return v, e
	}
	if background, e := nativeSignalWatchIsBackground(ctx, state, id); e != nil || background {
		return unknown, ctx.Err()
	}
	return v, nil
}

// WatchNativeSignalTrack 在调用者生命周期内同步值守，不启动守护进程，不恢复历史领取。
func (Service) WatchNativeSignalTrack(ctx context.Context, state string, q NativeSignalWatchStartRequest) (NativeSignalWatchView, error) {
	return watchNativeSignalTrack(ctx, state, q, time.Now, waitNativeSignalWatch, tools.PublicSource)
}

func waitNativeSignalWatch(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func watchNativeSignalTrack(ctx context.Context, state string, q NativeSignalWatchStartRequest, clock func() time.Time, wait func(context.Context, time.Duration) error, read nativeSourceReader) (NativeSignalWatchView, error) {
	return watchNativeSignalTrackWithBackground(ctx, state, q, clock, wait, read, nil)
}

func watchNativeSignalTrackWithBackground(ctx context.Context, state string, q NativeSignalWatchStartRequest, clock func() time.Time, wait func(context.Context, time.Duration) error, read nativeSourceReader, background *nativeSignalBackgroundWatchLaunchHandle) (out NativeSignalWatchView, err error) {
	if !validNativeSignalWatch(q.NativeSignalWatchRequest) || !q.AllowPublicRead || clock == nil || wait == nil || read == nil || !contract.ValidEvidenceDigest(q.ReviewDigest) || q.CreatedAt.IsZero() || q.Until.IsZero() || q.ValidUntil.IsZero() {
		return out, errNativeSignalWatch
	}
	initial, e := readNativeSignalWatchSnapshotWithBackground(ctx, state, q.MandateID, background)
	if e != nil {
		return out, e
	}
	p, e := prepareNativeSignalWatch(initial.root, initial.mandate, initial.file, initial.base, q.NativeSignalWatchRequest, q.CreatedAt.UTC(), clock().UTC())
	if e != nil {
		return out, e
	}
	if q.WatchID != p.WatchID || q.ReviewDigest != p.ReviewDigest || !q.Until.Equal(p.Until) || !q.ValidUntil.Equal(p.ValidUntil) {
		return out, errNativeSignalWatch
	}
	reviewDigest := p.ReviewDigest
	var h *nativeSignalWatchHandle
	if background == nil {
		h, e = claimNativeSignalWatch(ctx, state, p)
	} else {
		// 内层前台形状仅由已消费的后台原领取派生；实际起始回执绑定外层原同意。
		if p.MaxChecks != 1 || !reflect.DeepEqual(background.launch.Grant, nativeSignalBackgroundWatchGrantFromPlan(p)) {
			return out, errNativeSignalWatch
		}
		reviewDigest = background.launch.ReviewDigest
		h, e = claimNativeSignalBackgroundWatch(ctx, state, p, background)
	}
	if e != nil {
		return out, e
	}
	unknown := NativeSignalWatchView{WatchID: p.WatchID, Status: "unconfirmed", MandateID: p.MandateID, ReviewDigest: reviewDigest, BaseRevision: p.Revision, Reason: "unknown"}
	defer func() {
		if e := h.Close(); e != nil {
			out, err = unknown, nil
		}
	}()
	finish := func(reason string) (NativeSignalWatchView, error) {
		result, e := h.Finish(reason)
		if e != nil {
			return unknown, nil
		}
		return result, nil
	}
	watch, cancel := context.WithDeadline(ctx, p.Until)
	defer cancel()
	expected := initial.mandate
	previousClock := clock().UTC()
	for completed := 0; completed < p.MaxChecks; {
		now := clock().UTC()
		if now.Before(previousClock) {
			return finish("control_changed")
		}
		previousClock = now
		if ctx.Err() != nil {
			return finish("cancelled")
		}
		if !now.Before(p.Until) || watch.Err() != nil {
			return finish("elapsed")
		}
		current, e := readNativeSignalWatchSnapshotWithBackground(watch, state, p.MandateID, background)
		if e != nil {
			return finish("control_changed")
		}
		if current.root != initial.root || !reflect.DeepEqual(current.mandate, expected) {
			return finish("control_changed")
		}
		original, e := nativeBoundTrackRecord(current.file, expected, now)
		if e != nil {
			return finish("source_lost")
		}
		if current.base != initial.base {
			return finish("control_changed")
		}
		if original.ID != p.RecordID || original.Source != p.SourceURL || original.Text[:expected.Spec.Signal.MatchBytes] != p.Match {
			return finish("control_changed")
		}
		if expected.State != "active" {
			return finish("control_changed")
		}
		if n := len(expected.History); n > 0 && expected.History[n-1].Signal == personal.SignalPending {
			return finish("pending")
		}
		if expected.Phase(now) == "exhausted" {
			return finish("budget")
		}
		if expected.Phase(now) == "expired" {
			return finish("elapsed")
		}
		if expected.Phase(now) == "waiting" {
			d := min(expected.Next.Sub(now), p.Until.Sub(now), 10*time.Second)
			if d <= 0 {
				return finish("control_changed")
			}
			if e = wait(watch, d); e != nil {
				if ctx.Err() != nil {
					return finish("cancelled")
				}
				if !clock().UTC().Before(p.Until) || watch.Err() != nil {
					return finish("elapsed")
				}
				return finish("unknown")
			}
			continue
		}
		if !nativeSignalTickDue(expected, now) {
			return finish("control_changed")
		}
		if e = h.BeginRound(watch, expected.Revision); e != nil {
			return finish("unknown")
		}
		guardedRead := func(call context.Context, url string) ([]byte, error) {
			at := clock().UTC()
			if call.Err() != nil || !at.Before(p.Until) || at.Before(now) || url != p.SourceURL {
				return nil, errNativeSignalWatch
			}
			if e := h.VerifyRound(); e != nil {
				return nil, e
			}
			raw, e := read(call, url)
			if e != nil {
				return nil, e
			}
			if e = h.VerifyRound(); e != nil {
				return nil, e
			}
			return raw, nil
		}
		var rootGuard func(*os.Root, string) error
		if background != nil {
			rootGuard = background.VerifyAgainst
		}
		receipt, e := checkNativeSignalTrackWithRootGuard(watch, state, NativeSignalTrackCheckRequest{MandateID: p.MandateID, Revision: expected.Revision, AllowPublicRead: true}, clock, guardedRead, rootGuard)
		if e != nil || receipt.Status != "applied" || receipt.View == nil || receipt.View.LastCheck == nil || receipt.NewRevision != expected.Revision+1 {
			return finish("unknown")
		}
		last := receipt.View.LastCheck
		predicted := expected
		predicted.History = slices.Clone(expected.History)
		if predicted.BeginSignal(last.At) != nil || predicted.FinishSignal(last.Result, last.Digest) != nil {
			return finish("unknown")
		}
		if e = h.FinishRound(watch, receipt); e != nil {
			return finish("unknown")
		}
		completed++
		expected = predicted
		switch last.Result {
		case personal.SignalSame:
			if completed >= p.MaxChecks || len(expected.History) >= expected.Spec.Checks {
				return finish("budget")
			}
		case personal.SignalChanged:
			return finish("changed")
		case personal.SignalLost:
			return finish("source_lost")
		case personal.SignalUnavailable:
			return finish("unavailable")
		default:
			return finish("unknown")
		}
	}
	return finish("budget")
}
