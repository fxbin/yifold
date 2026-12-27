package app

import (
	"context"
	"errors"
	"os"
	"reflect"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

var errNativeTodoReminderWait = errors.New("本机等待原委托、版本或明确授权窗口已变化，请重新核对")

func nativeTodoReminderWaitRequestOK(q NativeTodoReminderWaitRequest) bool {
	return personal.ValidMandateID(q.MandateID) && q.Revision > 0 && q.Revision <= nativeTodoReminderMaxRevision-2 &&
		q.DurationMinutes >= 1 && q.DurationMinutes <= 1440
}

func nativeTodoReminderWaitUnknown(id string) NativeTodoReminderWaitView {
	return NativeTodoReminderWaitView{WaitID: id, Status: "unconfirmed"}
}

// A durable start or intent alone never implies a live process, actual check,
// or reminder creation. Only the exact terminal receipt can establish either.
func nativeTodoReminderWaitView(g nativeTodoReminderWaitGrant, final *nativeTodoReminderWaitFinal) NativeTodoReminderWaitView {
	v := NativeTodoReminderWaitView{
		WaitID: g.WaitID, Status: "unconfirmed", MandateID: g.MandateID, Revision: g.Revision,
		RecordID: g.RecordID, ReminderID: g.ReminderID, ReviewDigest: g.ReviewDigest,
		DueAt: nativeTodoReminderTime(g.DueAt), StartedAt: nativeTodoReminderTime(g.StartedAt), Until: nativeTodoReminderTime(g.Until),
	}
	if final != nil {
		attempted := final.CheckAttempted
		v.Status, v.Reason, v.EndedAt, v.CheckAttempted, v.Result = "ended", final.Reason, nativeTodoReminderTime(final.EndedAt), &attempted, final.Result
	}
	return v
}

// ReadNativeTodoReminderWaitStatus 冷读已领取窗口，不自动恢复、不宣称正在运行。
func (Service) ReadNativeTodoReminderWaitStatus(ctx context.Context, state, id string) (NativeTodoReminderWaitView, error) {
	if !nativeTodoReminderWaitID.MatchString(id) {
		return NativeTodoReminderWaitView{}, errNativeTodoReminderWait
	}
	g, _, final, found, e := readNativeTodoReminderWait(ctx, state, id)
	if ce := ctx.Err(); ce != nil {
		return nativeTodoReminderWaitUnknown(id), ce
	}
	if e != nil {
		return nativeTodoReminderWaitUnknown(id), nil
	}
	if !found {
		return NativeTodoReminderWaitView{WaitID: id, Status: "not_found"}, nil
	}
	if !nativeTodoReminderWaitGrantValid(g, true) || g.WaitID != id {
		return nativeTodoReminderWaitUnknown(id), nil
	}
	// A background-owned inner start uses the original B30 durable format.
	// The foreground cold API must never disclose its internal review digest.
	background, backgroundErr := nativeTodoReminderWaitIsBackground(ctx, state, g)
	if ce := ctx.Err(); ce != nil {
		return nativeTodoReminderWaitUnknown(id), ce
	}
	if backgroundErr != nil || background {
		return nativeTodoReminderWaitUnknown(id), nil
	}
	if final != nil && !nativeTodoReminderWaitFinalValid(g, *final) {
		return nativeTodoReminderWaitUnknown(id), nil
	}
	return nativeTodoReminderWaitView(g, final), nil
}

type nativeTodoReminderWaitSnapshot struct {
	canonical  string
	rootDigest string
	checkpoint nativeTodoReminderCheckpoint
	selectedOK bool
}

// Read only the original checkpoint and selected record. The todo partition
// decoding is bounded, does not enumerate other role/category data or return
// any record contents to the caller.
func readNativeTodoReminderWaitSnapshot(ctx context.Context, state, id string) (nativeTodoReminderWaitSnapshot, error) {
	var out nativeTodoReminderWaitSnapshot
	c, found, e := readNativeTodoReminder(ctx, state, id)
	if e != nil || !found {
		return out, errNativeTodoReminderWait
	}
	seed, e := nativeTodoSeed(state)
	if e != nil || c.RoleDigest != seed.Agent {
		return out, errNativeTodoReminderWait
	}
	path, e := assistantRoot(state)
	if e != nil {
		return out, errNativeTodoReminderWait
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return out, errNativeTodoReminderWait
	}
	canonicalDigest, e := nativeTodoReminderRootDigest(canonical)
	if e != nil || canonicalDigest != c.RootDigest {
		return out, errNativeTodoReminderWait
	}
	rootDigest, e := nativeTodoReminderWaitRootDigest(canonical)
	if e != nil {
		return out, errNativeTodoReminderWait
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return out, errNativeTodoReminderWait
	}
	defer root.Close()
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalRootCurrent(root, path, canonical, info) {
		return out, errNativeTodoReminderWait
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return out, errNativeTodoReminderWait
	}
	record, ok := nativeTodoReminderFind(last.file, c.RecordID)
	selected := false
	if !last.absent && ok && nativeTodoOpenRecord(record) && record.At != nil && record.At.Equal(c.DueAt) && nativeSourceText(record.Text, 1024) {
		digest, e := nativeTodoReminderRecordDigest(record)
		selected = e == nil && digest == c.RecordDigest
	}
	current, found, e := readNativeTodoReminder(ctx, state, id)
	if e != nil || !found || !reflect.DeepEqual(current, c) || !nativePersonalRootCurrent(root, path, canonical, info) {
		return out, errNativeTodoReminderWait
	}
	return nativeTodoReminderWaitSnapshot{canonical: canonical, rootDigest: rootDigest, checkpoint: c, selectedOK: selected}, ctx.Err()
}

type nativeTodoReminderWaitPlan struct {
	preview  NativeTodoReminderWaitPreview
	grant    nativeTodoReminderWaitGrant
	snapshot nativeTodoReminderWaitSnapshot
}

// PreviewNativeTodoReminderWait 只冻结原待办与有限的前台等待窗口。
func (s Service) PreviewNativeTodoReminderWait(ctx context.Context, state string, q NativeTodoReminderWaitRequest) (NativeTodoReminderWaitPreview, error) {
	return s.previewNativeTodoReminderWait(ctx, state, q, time.Now)
}

func (s Service) previewNativeTodoReminderWait(ctx context.Context, state string, q NativeTodoReminderWaitRequest, clock func() time.Time) (NativeTodoReminderWaitPreview, error) {
	if clock == nil {
		return NativeTodoReminderWaitPreview{}, errNativeTodoReminderWait
	}
	now := clock().UTC()
	p, e := prepareNativeTodoReminderWait(ctx, state, q, domain.NewID("wait"), now, now)
	return p.preview, e
}

func prepareNativeTodoReminderWait(ctx context.Context, state string, q NativeTodoReminderWaitRequest, id string, created, now time.Time) (nativeTodoReminderWaitPlan, error) {
	return prepareNativeTodoReminderWaitWithBackground(ctx, state, q, id, created, now, nil)
}

func prepareNativeTodoReminderWaitWithBackground(ctx context.Context, state string, q NativeTodoReminderWaitRequest, id string, created, now time.Time, background *nativeTodoReminderBackgroundLaunchHandle) (nativeTodoReminderWaitPlan, error) {
	var none nativeTodoReminderWaitPlan
	if !nativeTodoReminderWaitRequestOK(q) || !nativeTodoReminderWaitID.MatchString(id) || created.IsZero() || now.Before(created) {
		return none, errNativeTodoReminderWait
	}
	if e := ctx.Err(); e != nil {
		return none, e
	}
	snap, e := readNativeTodoReminderWaitSnapshot(ctx, state, q.MandateID)
	if e != nil || !snap.selectedOK {
		return none, errNativeTodoReminderWait
	}
	c := snap.checkpoint
	if c.MandateID != q.MandateID || c.Revision != q.Revision || c.State != "armed" || created.Before(c.UpdatedAt) {
		return none, errNativeTodoReminderWait
	}
	phase := nativeTodoReminderPhase(c, now)
	if phase != "waiting" && phase != "due" {
		return none, errNativeTodoReminderWait
	}
	until := created.Add(time.Duration(q.DurationMinutes) * time.Minute).UTC()
	if c.Until.Before(until) {
		until = c.Until.UTC()
	}
	valid := created.Add(5 * time.Minute).UTC()
	if until.Before(valid) {
		valid = until
	}
	// The check requires strictly after due, and strictly before window end.
	if !c.DueAt.Add(time.Nanosecond).Before(until) || !now.Before(valid) {
		return none, errNativeTodoReminderWait
	}
	digest, e := nativeTodoReminderWaitCheckpointDigest(c)
	if e != nil {
		return none, errNativeTodoReminderWait
	}
	g := nativeTodoReminderWaitGrant{
		WaitID: id, MandateID: c.MandateID, RecordID: c.RecordID, ReminderID: c.ReminderID, RootDigest: snap.rootDigest,
		CheckpointDigest: digest, Revision: q.Revision, DurationMinutes: q.DurationMinutes,
		DueAt: c.DueAt.UTC(), MandateUntil: c.Until.UTC(), CreatedAt: created.UTC(), Until: until, ValidUntil: valid,
	}
	g.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(g)
	if e != nil || !nativeTodoReminderWaitGrantValid(g, false) {
		return none, errNativeTodoReminderWait
	}
	if background == nil {
		e = nativeTodoReminderWaitCheckAvailable(ctx, state, q.MandateID, q.Revision)
	} else {
		if !reflect.DeepEqual(background.launch.Grant, g) {
			return none, errNativeTodoReminderWait
		}
		e = nativeTodoReminderBackgroundWaitCheckAvailable(ctx, state, q.MandateID, q.Revision, background)
	}
	if e != nil {
		return none, errNativeTodoReminderWait
	}
	p := NativeTodoReminderWaitPreview{
		NativeTodoReminderWaitRequest: q, Status: "reviewable", WaitID: id, RecordID: g.RecordID, ReminderID: g.ReminderID, ReviewDigest: g.ReviewDigest,
		DueAt: nativeTodoReminderTime(g.DueAt), MandateUntil: nativeTodoReminderTime(g.MandateUntil), CreatedAt: nativeTodoReminderTime(g.CreatedAt),
		Until: nativeTodoReminderTime(g.Until), ValidUntil: nativeTodoReminderTime(g.ValidUntil),
	}
	return nativeTodoReminderWaitPlan{preview: p, grant: g, snapshot: snap}, ctx.Err()
}

func waitNativeTodoReminderTimer(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

// StartNativeTodoReminderWait 只在调用者前台生命周期内等待。不会安装定时任务，
// 不会恢复旧等待许可，也不会在一次检查不明时再次调用。
func (s Service) StartNativeTodoReminderWait(ctx context.Context, state string, q NativeTodoReminderWaitStartRequest) (NativeTodoReminderWaitView, error) {
	return s.startNativeTodoReminderWait(ctx, state, q, time.Now, waitNativeTodoReminderTimer)
}

func (s Service) startNativeTodoReminderWait(ctx context.Context, state string, q NativeTodoReminderWaitStartRequest, clock func() time.Time, wait func(context.Context, time.Duration) error) (out NativeTodoReminderWaitView, err error) {
	return s.startNativeTodoReminderWaitWithBackground(ctx, state, q, clock, wait, nil)
}

func (s Service) startNativeTodoReminderWaitWithBackground(ctx context.Context, state string, q NativeTodoReminderWaitStartRequest, clock func() time.Time, wait func(context.Context, time.Duration) error, background *nativeTodoReminderBackgroundLaunchHandle) (out NativeTodoReminderWaitView, err error) {
	if !nativeTodoReminderWaitRequestOK(q.NativeTodoReminderWaitRequest) || !q.AllowLocalReminder ||
		!nativeTodoReminderWaitID.MatchString(q.WaitID) || !contract.ValidEvidenceDigest(q.ReviewDigest) ||
		q.CreatedAt.IsZero() || q.Until.IsZero() || q.ValidUntil.IsZero() || clock == nil || wait == nil {
		return out, errNativeTodoReminderWait
	}
	p, e := prepareNativeTodoReminderWaitWithBackground(ctx, state, q.NativeTodoReminderWaitRequest, q.WaitID, q.CreatedAt.UTC(), clock().UTC(), background)
	if e != nil || p.grant.ReviewDigest != q.ReviewDigest || !p.grant.Until.Equal(q.Until) || !p.grant.ValidUntil.Equal(q.ValidUntil) {
		return out, errNativeTodoReminderWait
	}
	var h *nativeTodoReminderWaitHandle
	if background == nil {
		h, e = reserveNativeTodoReminderWait(ctx, state, p.grant, clock)
	} else {
		h, e = reserveNativeTodoReminderBackgroundWait(ctx, state, p.grant, clock, background)
	}
	if e != nil {
		return out, e
	}
	g := h.grant
	unknown := nativeTodoReminderWaitView(g, nil)
	defer func() {
		if e := h.Close(); e != nil {
			out, err = nativeTodoReminderWaitUnknown(g.WaitID), nil
		}
	}()
	watch, cancel := context.WithDeadline(ctx, g.Until)
	defer cancel()
	lastNow := g.StartedAt
	finish := func(reason string, attempted bool, result *NativeTodoReminderView) (NativeTodoReminderWaitView, error) {
		if e := h.Verify(); e != nil {
			return nativeTodoReminderWaitUnknown(g.WaitID), nil
		}
		at := clock().UTC()
		// Preserve the actual wall-clock observation on regression; never
		// synthesize an end timestamp. After an attempted check its result
		// must be independently durable or the wait is left unknown.
		if at.Before(lastNow) {
			if attempted {
				return unknown, nil
			}
			reason = "clock_regressed"
		}
		f := nativeTodoReminderWaitFinal{WaitID: g.WaitID, ReviewDigest: g.ReviewDigest, EndedAt: at, Reason: reason, CheckAttempted: attempted, Result: result}
		if !nativeTodoReminderWaitFinalValid(g, f) || h.Finish(f) != nil {
			return unknown, nil
		}
		return nativeTodoReminderWaitView(g, &f), nil
	}
	for {
		now := clock().UTC()
		if now.Before(lastNow) {
			return finish("clock_regressed", false, nil)
		}
		lastNow = now
		if !now.Before(g.Until) {
			return finish("elapsed", false, nil)
		}
		if ctx.Err() != nil {
			return finish("stopped", false, nil)
		}
		if watch.Err() != nil {
			return finish("elapsed", false, nil)
		}
		if e = h.Verify(); e != nil {
			return nativeTodoReminderWaitUnknown(g.WaitID), nil
		}
		current, e := readNativeTodoReminderWaitSnapshot(watch, state, g.MandateID)
		if e != nil || current.rootDigest != g.RootDigest || current.canonical != p.snapshot.canonical || !reflect.DeepEqual(current.checkpoint, p.snapshot.checkpoint) {
			if ctx.Err() != nil {
				return finish("stopped", false, nil)
			}
			if watch.Err() != nil || !clock().UTC().Before(g.Until) {
				return finish("elapsed", false, nil)
			}
			return finish("mandate_changed", false, nil)
		}
		if !current.selectedOK {
			return finish("todo_changed", false, nil)
		}
		now = clock().UTC()
		if now.Before(lastNow) {
			return finish("clock_regressed", false, nil)
		}
		lastNow = now
		if !now.Before(g.Until) || watch.Err() != nil && ctx.Err() == nil {
			return finish("elapsed", false, nil)
		}
		if ctx.Err() != nil {
			return finish("stopped", false, nil)
		}
		if !now.After(g.DueAt) {
			d := min(g.DueAt.Add(time.Nanosecond).Sub(now), g.Until.Sub(now), time.Second)
			if d <= 0 {
				return finish("elapsed", false, nil)
			}
			if e = wait(watch, d); e != nil {
				if ctx.Err() != nil {
					return finish("stopped", false, nil)
				}
				if !clock().UTC().Before(g.Until) || watch.Err() != nil {
					return finish("elapsed", false, nil)
				}
				return unknown, nil
			}
			continue
		}
		// The irreversible per-original-revision intent slot is consumed
		// before the one 29 check, regardless of the ultimate outcome.
		// The intent writer and original check also sample time while locked.
		// Track all of those samples, not just the previous outer-loop poll.
		regressed := false
		trackedClock := func() time.Time {
			at := clock().UTC()
			if at.Before(lastNow) {
				regressed = true
			} else {
				lastNow = at
			}
			return at
		}
		if e = h.ClaimCheck(trackedClock); e != nil || watch.Err() != nil || regressed {
			return unknown, nil
		}
		guard := func(root *os.Root, canonical string) error {
			at := trackedClock()
			if watch.Err() != nil || regressed || !at.Before(g.Until) || !at.After(g.DueAt) {
				return errNativeTodoReminderWait
			}
			if e := h.VerifyAgainst(root, canonical); e != nil {
				return e
			}
			at = trackedClock()
			if watch.Err() != nil || regressed || !at.Before(g.Until) {
				return errNativeTodoReminderWait
			}
			return nil
		}
		result, e := s.checkNativeTodoReminderGuarded(watch, state, NativeTodoReminderCheckRequest{MandateID: g.MandateID, Revision: g.Revision, AllowLocalReminder: true}, trackedClock, guard)
		if regressed {
			return unknown, nil
		}
		if e != nil || result.Status != "checked" || result.MandateID != g.MandateID ||
			result.RecordID != g.RecordID || result.ReminderID != g.ReminderID {
			return unknown, nil
		}
		switch result.State {
		case "created":
			if result.Revision != g.Revision+2 || result.ReminderCreatedAt == nil || !result.ReminderCreatedAt.Before(g.Until) {
				return unknown, nil
			}
			return finish("created", true, &result)
		case "invalidated":
			if result.Revision != g.Revision+1 {
				return unknown, nil
			}
			return finish("invalidated", true, &result)
		default:
			return unknown, nil
		}
	}
}
