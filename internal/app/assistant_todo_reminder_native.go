package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errNativeTodoReminder = errors.New("本机待办提醒、版本或确认已变化，请重新核对")

func nativeTodoReminderRequestOK(q NativeTodoReminderRequest) bool {
	return decisionRecordID.MatchString(q.RecordID) && contract.ValidEvidenceDigest(q.BaseDigest) &&
		q.DurationHours >= 1 && q.DurationHours <= 2160
}

func nativeTodoReminderUnknown(id string) NativeTodoReminderView {
	return NativeTodoReminderView{MandateID: id, Status: "unconfirmed"}
}

func nativeTodoReminderTime(t time.Time) *time.Time {
	v := t.UTC()
	return &v
}

func nativeTodoReminderView(c nativeTodoReminderCheckpoint, now time.Time) NativeTodoReminderView {
	out := NativeTodoReminderView{
		MandateID: c.MandateID, Status: "checked", RecordID: c.RecordID, ReminderID: c.ReminderID,
		State: c.State, Phase: nativeTodoReminderPhase(c, now), Revision: c.Revision,
		CreatedAt: nativeTodoReminderTime(c.CreatedAt), DueAt: nativeTodoReminderTime(c.DueAt),
		Until: nativeTodoReminderTime(c.Until), UpdatedAt: nativeTodoReminderTime(c.UpdatedAt),
	}
	if c.ReminderCreatedAt != nil {
		out.ReminderCreatedAt = nativeTodoReminderTime(*c.ReminderCreatedAt)
		out.ReminderObservation = "unconfirmed"
	}
	if c.State == "pending" {
		out.Status = "unconfirmed"
	}
	return out
}

func nativeTodoReminderSeed(state string) (personalFile, error) {
	d, e := organizer()
	if e != nil {
		return personalFile{}, e
	}
	_, seed, e := (PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityReminder}).locate()
	return seed, e
}

func nativeTodoReminderText(todoID string) string { return "请核对逾期待办 " + todoID }

func nativeTodoReminderFind(f personalFile, id string) (PersonalRecord, bool) {
	for _, r := range f.Records {
		if r.ID == id {
			return r, true
		}
	}
	return PersonalRecord{}, false
}

// 仅核对原提醒编号的现有记录。历史 created 不因用户后续正常完成、
// 删除或无法读取而变成未派发，也不能从 pending 再次尝试写入。
func nativeTodoReminderObserve(ctx context.Context, state string, c nativeTodoReminderCheckpoint) string {
	if c.ReminderCreatedAt == nil {
		return "unconfirmed"
	}
	seed, e := nativeTodoReminderSeed(state)
	if e != nil || seed.Agent != c.RoleDigest {
		return "unconfirmed"
	}
	path, e := assistantRoot(state)
	if e != nil {
		return "unconfirmed"
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return "unconfirmed"
	}
	digest, e := nativeTodoReminderRootDigest(canonical)
	if e != nil || digest != c.RootDigest {
		return "unconfirmed"
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return "unconfirmed"
	}
	defer root.Close()
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalRootCurrent(root, path, canonical, info) {
		return "unconfirmed"
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !nativePersonalRootCurrent(root, path, canonical, info) || ctx.Err() != nil {
		return "unconfirmed"
	}
	record, found := nativeTodoReminderFind(last.file, c.ReminderID)
	if !found {
		return "not_found"
	}
	if record.Category != contract.CapabilityReminder || record.Validate() != nil || record.Text != nativeTodoReminderText(c.RecordID) ||
		record.At == nil || !record.At.Equal(*c.ReminderCreatedAt) || !record.Created.Equal(*c.ReminderCreatedAt) {
		return "unconfirmed"
	}
	return "found"
}

func (s Service) ReadNativeTodoReminderStatus(ctx context.Context, state, id string) (NativeTodoReminderView, error) {
	return s.readNativeTodoReminderStatus(ctx, state, id, time.Now)
}

func (Service) readNativeTodoReminderStatus(ctx context.Context, state, id string, clock func() time.Time) (NativeTodoReminderView, error) {
	if !personal.ValidMandateID(id) || clock == nil {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	c, found, e := readNativeTodoReminder(ctx, state, id)
	if ce := ctx.Err(); ce != nil {
		return nativeTodoReminderUnknown(id), ce
	}
	if e != nil {
		return nativeTodoReminderUnknown(id), nil
	}
	if !found {
		return NativeTodoReminderView{MandateID: id, Status: "not_found"}, nil
	}
	out := nativeTodoReminderView(c, clock().UTC())
	if c.State == "pending" || c.State == "created" {
		out.ReminderObservation = nativeTodoReminderObserve(ctx, state, c)
	}
	current, ok, e := readNativeTodoReminder(ctx, state, id)
	if e != nil || !ok || !reflect.DeepEqual(c, current) {
		return nativeTodoReminderUnknown(id), ctx.Err()
	}
	return out, ctx.Err()
}

type nativeTodoReminderPlan struct {
	view       NativeTodoReminderPreview
	checkpoint nativeTodoReminderCheckpoint
}

// PreviewNativeTodoReminder 固定原待办和一份一次提醒承诺。预览不领号或写资料。
func (s Service) PreviewNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderRequest) (NativeTodoReminderPreview, error) {
	return s.previewNativeTodoReminder(ctx, state, q, time.Now)
}
func (s Service) previewNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderRequest, clock func() time.Time) (NativeTodoReminderPreview, error) {
	if clock == nil {
		return NativeTodoReminderPreview{}, errNativeTodoReminder
	}
	now := clock().UTC()
	p, e := s.prepareNativeTodoReminder(ctx, state, q, domain.NewID("item"), now, now, clock)
	return p.view, e
}

func (s Service) prepareNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderRequest, reminderID string, created, now time.Time, clock func() time.Time) (nativeTodoReminderPlan, error) {
	var none nativeTodoReminderPlan
	if !nativeTodoReminderRequestOK(q) || !decisionRecordID.MatchString(reminderID) || reminderID == q.RecordID || clock == nil ||
		created.IsZero() || now.Before(created) || !now.Before(created.Add(5*time.Minute)) {
		return none, errNativeTodoReminder
	}
	if e := ctx.Err(); e != nil {
		return none, e
	}
	id := nativeTodoReminderMandateID(q.RecordID)
	if !personal.ValidMandateID(id) {
		return none, errNativeTodoReminder
	}
	// The deterministic original slot never receives a new confirmation.
	old, found, e := readNativeTodoReminder(ctx, state, id)
	if e != nil {
		return none, errNativeTodoReminder
	}
	if found {
		if old.RecordID != q.RecordID {
			return none, errNativeTodoReminder
		}
		view, e := s.readNativeTodoReminderStatus(ctx, state, id, clock)
		if e != nil || view.State == "" || view.RecordID != q.RecordID {
			return none, errNativeTodoReminder
		}
		return nativeTodoReminderPlan{view: NativeTodoReminderPreview{NativeTodoReminderRequest: q, Status: "existing", Existing: &view}}, nil
	}
	seed, e := nativeTodoSeed(state)
	if e != nil {
		return none, errNativeTodoReminder
	}
	path, e := assistantRoot(state)
	if e != nil {
		return none, errNativeTodoReminder
	}
	canonical, e := canonicalNativePersonalRoot(path)
	if e != nil {
		return none, errNativeTodoReminder
	}
	root, info, e := openAssistantProbeRoot(path)
	if e != nil {
		return none, errNativeTodoReminder
	}
	defer root.Close()
	current := func() bool { return nativePersonalRootCurrent(root, path, canonical, info) }
	first, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || first.absent || first.baseDigest != q.BaseDigest || !current() {
		return none, errNativeTodoReminder
	}
	r, ok := nativeTodoReminderFind(first.file, q.RecordID)
	until := created.Add(time.Duration(q.DurationHours) * time.Hour).UTC()
	if !ok || !nativeTodoOpenRecord(r) || r.Created.After(now) || !nativeSourceText(r.Text, 1024) || r.At == nil || !r.At.Before(until) || !now.Before(until) {
		return none, errNativeTodoReminder
	}
	legacy, e := findLegacyTodoReminder(ctx, root, q.RecordID)
	if e != nil || legacy || !current() {
		return none, errNativeTodoReminder
	}
	last, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil || !nativePersonalSnapshotsEqual(first, last) || !current() {
		return none, errNativeTodoReminder
	}
	// Legacy same-text reminders are also checked while creating the actual
	// reminder, under the ordinary organizer reminder partition lock.
	rd, e := nativeTodoReminderRecordDigest(r)
	if e != nil {
		return none, errNativeTodoReminder
	}
	rootDigest, e := nativeTodoReminderRootDigest(canonical)
	if e != nil {
		return none, errNativeTodoReminder
	}
	c := nativeTodoReminderCheckpoint{
		MandateID: id, RecordID: q.RecordID, BaseDigest: q.BaseDigest, RecordDigest: rd, RoleDigest: seed.Agent, RootDigest: rootDigest,
		ReminderID: reminderID, DueAt: r.At.UTC(), CreatedAt: created.UTC(), Until: until, ValidUntil: created.Add(5 * time.Minute).UTC(),
		UpdatedAt: created.UTC(), Revision: 1, State: "armed",
	}
	c.ReviewDigest, e = nativeTodoReminderReviewDigest(c)
	if e != nil || !nativeTodoReminderCheckpointValid(c) || !clock().UTC().Before(c.ValidUntil) {
		return none, errNativeTodoReminder
	}
	item := nativeTodoItem(r, now)
	p := NativeTodoReminderPreview{NativeTodoReminderRequest: q, Status: "reviewable", MandateID: id, ReminderID: reminderID,
		RecordDigest: c.RecordDigest, ReviewDigest: c.ReviewDigest, CreatedAt: nativeTodoReminderTime(c.CreatedAt), DueAt: nativeTodoReminderTime(c.DueAt),
		Until: nativeTodoReminderTime(c.Until), ValidUntil: nativeTodoReminderTime(c.ValidUntil), Record: &item}
	return nativeTodoReminderPlan{view: p, checkpoint: c}, ctx.Err()
}

// ConfirmNativeTodoReminder 只登记，不检查或发提醒。重复编号须冷读原事实。
func (s Service) ConfirmNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderConfirmRequest) (NativeTodoReminderView, error) {
	return s.confirmNativeTodoReminder(ctx, state, q, time.Now)
}
func (s Service) confirmNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderConfirmRequest, clock func() time.Time) (NativeTodoReminderView, error) {
	if !nativeTodoReminderRequestOK(q.NativeTodoReminderRequest) || clock == nil || !q.AllowLocalReminder ||
		q.MandateID != nativeTodoReminderMandateID(q.RecordID) || !decisionRecordID.MatchString(q.ReminderID) || q.ReminderID == q.RecordID ||
		!contract.ValidEvidenceDigest(q.RecordDigest) || !contract.ValidEvidenceDigest(q.ReviewDigest) {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	p, e := s.prepareNativeTodoReminder(ctx, state, q.NativeTodoReminderRequest, q.ReminderID, q.CreatedAt.UTC(), clock().UTC(), clock)
	c := p.checkpoint
	if e != nil || p.view.Status != "reviewable" || c.MandateID != q.MandateID || c.ReminderID != q.ReminderID ||
		c.RecordDigest != q.RecordDigest || c.ReviewDigest != q.ReviewDigest ||
		!c.CreatedAt.Equal(q.CreatedAt) || !c.DueAt.Equal(q.DueAt) || !c.Until.Equal(q.Until) || !c.ValidUntil.Equal(q.ValidUntil) {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	actual, e := registerNativeTodoReminder(ctx, state, c, q.BaseDigest, clock)
	if e != nil || !reflect.DeepEqual(c, actual) {
		return nativeTodoReminderUnknown(q.MandateID), nil
	}
	return nativeTodoReminderView(actual, clock().UTC()), nil
}

func nativeTodoReminderControlOK(c nativeTodoReminderCheckpoint, action string, now time.Time) bool {
	if now.Before(c.UpdatedAt) {
		return false
	}
	switch action {
	case "pause":
		return c.State == "armed" && now.Before(c.Until)
	case "resume":
		return c.State == "paused" && now.Before(c.Until)
	case "revoke":
		return c.State == "armed" || c.State == "paused"
	default:
		return false
	}
}

func (s Service) ControlNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderControlRequest) (NativeTodoReminderView, error) {
	return s.controlNativeTodoReminder(ctx, state, q, time.Now)
}
func (s Service) controlNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderControlRequest, clock func() time.Time) (NativeTodoReminderView, error) {
	if ctx == nil || !personal.ValidMandateID(q.MandateID) || q.Revision == 0 || q.Revision >= nativeTodoReminderMaxRevision || clock == nil || (q.Action != "pause" && q.Action != "resume" && q.Action != "revoke") {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	// Keep every clock sample across the original lock acquisition and
	// publication monotonic. A regressed clock cannot regain eligibility.
	var last time.Time
	regressed := false
	tracked := func() time.Time {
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
	attempted := false
	c, e := withNativeTodoReminderControlMutation(ctx, state, q.MandateID, q.Revision, q.Action, tracked, func(m nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, _ *os.Root, _ string) error {
		now := tracked()
		if !nativeTodoReminderControlOK(m, q.Action, now) || verify() != nil || ctx.Err() != nil {
			return errNativeTodoReminder
		}
		m.Revision++
		m.UpdatedAt = now
		switch q.Action {
		case "pause":
			m.State = "paused"
		case "resume":
			m.State = "armed"
		case "revoke":
			m.State = "revoked"
		}
		attempted = true
		return save(m)
	})
	if e != nil {
		if attempted {
			return nativeTodoReminderUnknown(q.MandateID), nil
		}
		// Only the exact, known pre-mutation lock cap may release the
		// caller's one-attempt ledger. Joined cleanup errors are unknown.
		if e == errNativeTodoReminderControlBusy && ctx.Err() == nil && !regressed {
			return NativeTodoReminderView{MandateID: q.MandateID, Revision: q.Revision, Status: "control_busy", ControlAction: q.Action}, nil
		}
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	return nativeTodoReminderView(c, tracked()), nil
}

// CheckNativeTodoReminder 只有原待办到期后一次明确的本机检查；没有定时器、
// 背景宿主、通知外联或模型。检查和控制由同一个原委托修订串行化。
func (s Service) CheckNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderCheckRequest) (NativeTodoReminderView, error) {
	return s.checkNativeTodoReminder(ctx, state, q, time.Now)
}
func (s Service) checkNativeTodoReminder(ctx context.Context, state string, q NativeTodoReminderCheckRequest, clock func() time.Time) (NativeTodoReminderView, error) {
	return s.checkNativeTodoReminderGuarded(ctx, state, q, clock, nil)
}

// The optional private wait guard binds one live foreground grant and its
// shorter absolute deadline to the original 29 lock and publication edges.
// The ordinary explicit single check continues to use its unchanged nil path.
func (s Service) checkNativeTodoReminderGuarded(ctx context.Context, state string, q NativeTodoReminderCheckRequest, clock func() time.Time, guard func(*os.Root, string) error) (NativeTodoReminderView, error) {
	if !personal.ValidMandateID(q.MandateID) || q.Revision == 0 || !q.AllowLocalReminder || clock == nil {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	initial, found, e := readNativeTodoReminder(ctx, state, q.MandateID)
	if e != nil || !found || initial.Revision != q.Revision || initial.State != "armed" {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	now := clock().UTC()
	phase := nativeTodoReminderPhase(initial, now)
	if phase == "waiting" {
		return nativeTodoReminderView(initial, now), ctx.Err()
	}
	if phase != "due" {
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	attempted := false
	c, e := withNativeTodoReminderMutation(ctx, state, q.MandateID, q.Revision, clock, func(m nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, root *os.Root, canonical string) error {
		if m.State != "armed" || m.Revision != q.Revision {
			return errNativeTodoReminder
		}
		switch nativeTodoReminderPhase(m, clock().UTC()) {
		case "due":
		default:
			return errNativeTodoReminder
		}
		checkedVerify := verify
		if guard != nil {
			checkedVerify = func() error {
				if e := verify(); e != nil {
					return e
				}
				if e := guard(root, canonical); e != nil {
					return e
				}
				return verify()
			}
		}
		return applyNativeTodoReminder(ctx, state, m, root, canonical, clock, checkedVerify, func(next nativeTodoReminderCheckpoint) error {
			if guard != nil {
				if e := checkedVerify(); e != nil {
					return e
				}
			}
			attempted = true
			return save(next)
		})
	})
	if e != nil {
		if attempted {
			// Do not turn an interrupted pending into retryable intent.
			v, _ := s.readNativeTodoReminderStatus(context.WithoutCancel(ctx), state, q.MandateID, clock)
			if v.State == "pending" && v.Status == "unconfirmed" {
				return v, nil
			}
			return nativeTodoReminderUnknown(q.MandateID), nil
		}
		return NativeTodoReminderView{}, errNativeTodoReminder
	}
	if c.State == "created" {
		v, e := s.readNativeTodoReminderStatus(ctx, state, q.MandateID, clock)
		if e != nil {
			return nativeTodoReminderUnknown(q.MandateID), nil
		}
		return v, nil
	}
	return nativeTodoReminderView(c, clock().UTC()), nil
}

// 与既有CLI写者保持一致的锁顺序：已固定的本机委托→原待办→提醒。
// 这里只读取精确选定记录；其余记录只作为原分区CAS及不丢失校验。
func applyNativeTodoReminder(ctx context.Context, state string, m nativeTodoReminderCheckpoint, root *os.Root, canonical string, clock func() time.Time, verifyMandate func() error, save func(nativeTodoReminderCheckpoint) error) (err error) {
	path, e := assistantRoot(state)
	if e != nil {
		return e
	}
	seed, e := nativeTodoSeed(state)
	if e != nil || m.RoleDigest != seed.Agent || verifyMandate() != nil {
		return errNativeTodoReminder
	}
	todoLock := seed.name() + ".lock"
	ti, e := root.Lstat(todoLock)
	if e != nil || !nativeTrackLockInfo(ti) {
		return ErrStateCorrupt
	}
	tl, e := lock.AcquireExistingPinned(filepath.Join(path, todoLock), ti)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, tl.Release()) }()
	todo, e := readNativePersonalPinned(root, canonical, seed)
	if e != nil {
		return e
	}
	verifyTodo := func() error {
		at, e := root.Lstat(todoLock)
		if e != nil || !nativeTrackLockInfo(at) || !os.SameFile(ti, at) || verifyMandate() != nil || ctx.Err() != nil {
			return ErrStateCorrupt
		}
		current, e := readNativePersonalPinned(root, canonical, seed)
		if e != nil || !nativePersonalSnapshotsEqual(todo, current) {
			return ErrStateCorrupt
		}
		return verifyMandate()
	}
	due := func(now time.Time) bool {
		return !now.Before(m.UpdatedAt) && now.After(m.DueAt) && now.Before(m.Until)
	}
	invalidate := func() error {
		now := clock().UTC()
		if !due(now) || verifyTodo() != nil {
			return errNativeTodoReminder
		}
		m.State, m.UpdatedAt = "invalidated", now
		m.Revision++
		return save(m)
	}
	if e = verifyTodo(); e != nil || !due(clock().UTC()) {
		return errNativeTodoReminder
	}
	r, found := nativeTodoReminderFind(todo.file, m.RecordID)
	digest, e := nativeTodoReminderRecordDigest(r)
	if todo.absent || !found || e != nil || !nativeTodoOpenRecord(r) || r.At == nil || !r.At.Equal(m.DueAt) ||
		r.Created.After(clock().UTC()) || !nativeSourceText(r.Text, 1024) || digest != m.RecordDigest {
		return invalidate()
	}
	legacy, e := findLegacyTodoReminder(ctx, root, m.RecordID)
	if e != nil {
		return e
	}
	if legacy {
		return invalidate()
	}
	remSeed, e := nativeTodoReminderSeed(state)
	if e != nil || remSeed.Agent != m.RoleDigest {
		return errNativeTodoReminder
	}
	remBefore, e := readNativePersonalPinned(root, canonical, remSeed)
	if e != nil {
		return e
	}
	remLock := remSeed.name() + ".lock"
	ri, e := root.Lstat(remLock)
	var rl *lock.Lock
	if errors.Is(e, os.ErrNotExist) && remBefore.absent {
		rl, e = lock.AcquirePrivate(filepath.Join(path, remLock))
		if e == nil {
			ri, e = root.Lstat(remLock)
		}
	} else if e == nil && nativeTrackLockInfo(ri) {
		rl, e = lock.AcquireExistingPinned(filepath.Join(path, remLock), ri)
	} else {
		return ErrStateCorrupt
	}
	if rl != nil {
		defer func() { err = errors.Join(err, rl.Release()) }()
	}
	if e != nil || !nativeTrackLockInfo(ri) {
		return ErrStateCorrupt
	}
	verifyRemLock := func() error {
		at, e := root.Lstat(remLock)
		if e != nil || !nativeTrackLockInfo(at) || !os.SameFile(ri, at) || verifyTodo() != nil {
			return ErrStateCorrupt
		}
		return nil
	}
	verifyRem := func() error {
		if e := verifyRemLock(); e != nil {
			return e
		}
		now, e := readNativePersonalPinned(root, canonical, remSeed)
		if e != nil || !nativePersonalSnapshotsEqual(remBefore, now) {
			return ErrStateCorrupt
		}
		return verifyRemLock()
	}
	if verifyRem() != nil {
		return ErrStateCorrupt
	}
	for _, old := range remBefore.file.Records {
		if old.ID == m.ReminderID || old.Text == nativeTodoReminderText(m.RecordID) {
			if e := verifyRem(); e != nil {
				return e
			}
			return invalidate()
		}
	}
	if len(remBefore.file.Records) >= personal.MaxRecords {
		if e := verifyRem(); e != nil {
			return e
		}
		return invalidate()
	}
	now := clock().UTC()
	if !due(now) {
		return errNativeTodoReminder
	}
	_, reminder, e := personal.Add(nil, contract.CapabilityReminder, PersonalEntry{Text: nativeTodoReminderText(m.RecordID), At: &now}, 0, now)
	if e != nil {
		return e
	}
	reminder.ID = m.ReminderID
	if reminder.Validate() != nil {
		return ErrStateCorrupt
	}
	next := remBefore.file
	next.Records = append(slices.Clone(next.Records), reminder)
	raw, e := next.prepareWrite()
	if e != nil {
		return e
	}
	decoded := remSeed
	if e = decoded.decode(raw); e != nil || !reflect.DeepEqual(decoded, next) || verifyRem() != nil {
		return ErrStateCorrupt
	}
	// 先持久冻结一次待写编号和时间。此后任意中断都不得再创建提醒。
	m.State, m.UpdatedAt, m.ReminderCreatedAt = "pending", now, &now
	m.Revision++
	if e = save(m); e != nil {
		return e
	}
	// 原来已到期但尚未提交的精确提醒必须仍在绝对授权窗口内。
	at := clock().UTC()
	legacy, e = findLegacyTodoReminder(ctx, root, m.RecordID)
	if e != nil || legacy || !due(at) || verifyRem() != nil || !due(clock().UTC()) {
		return errNativeTodoReminder
	}
	if e = writeAssistantData(root, remSeed.name(), raw); e != nil {
		return e
	}
	if e = syncAssistantProbeDir(root); e != nil {
		return e
	}
	cold, e := readNativePersonalPinned(root, canonical, remSeed)
	if e != nil || cold.absent || !reflect.DeepEqual(cold.file, next) || cold.baseDigest == remBefore.baseDigest || verifyRemLock() != nil {
		return ErrStateCorrupt
	}
	actual, ok := nativeTodoReminderFind(cold.file, reminder.ID)
	if !ok || !reflect.DeepEqual(actual, reminder) {
		return ErrStateCorrupt
	}
	// 此步只结算实际已冷读核验的事实，不再执行提醒。
	if clock().UTC().Before(m.UpdatedAt) || ctx.Err() != nil {
		return ErrStateCorrupt
	}
	m.State = "created"
	m.Revision++
	return save(m)
}
