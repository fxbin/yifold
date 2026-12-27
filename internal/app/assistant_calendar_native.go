package app

import (
	"context"
	"errors"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// NativeCalendarItem represents a saved, uncancelled or cancelled local
// appointment; open does not mean that an event has not already happened.
type NativeCalendarItem struct {
	ID             string     `json:"id"`
	IdentityDigest string     `json:"identity_digest,omitempty"` // 原日程身份，取消与冲突投影不改变摘要。
	Text           string     `json:"text,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	StartAt        time.Time  `json:"start_at"`
	EndAt          time.Time  `json:"end_at"`
	CancelledAt    *time.Time `json:"cancelled_at,omitempty"`
	State          string     `json:"state"`
	Displayable    bool       `json:"displayable"`
	CanCancel      bool       `json:"can_cancel"`
	Conflicts      []string   `json:"conflicts"`
}

type NativeCalendarList struct {
	BaseDigest string               `json:"base_digest"`
	Status     string               `json:"status"`
	Items      []NativeCalendarItem `json:"items"`
}
type NativeCalendarStatusView struct {
	RecordID   string              `json:"record_id"`
	Status     string              `json:"status"`
	BaseDigest string              `json:"base_digest,omitempty"`
	Record     *NativeCalendarItem `json:"record,omitempty"`
}
type NativeCalendarAddRequest struct {
	BaseDigest string `json:"base_digest"`
	Text       string `json:"text"`
	StartAt    string `json:"start_at"`
	EndAt      string `json:"end_at"`
}
type NativeCalendarAddPreview struct {
	BaseDigest   string              `json:"base_digest"`
	Status       string              `json:"status"`
	RecordID     string              `json:"record_id"`
	CreatedAt    *time.Time          `json:"created_at,omitempty"`
	ValidUntil   *time.Time          `json:"valid_until,omitempty"`
	ReviewDigest string              `json:"review_digest,omitempty"`
	Candidate    *NativeCalendarItem `json:"candidate,omitempty"`
	Existing     *NativeCalendarItem `json:"existing,omitempty"`
}
type NativeCalendarAddConfirmRequest struct {
	NativeCalendarAddRequest
	RecordID           string    `json:"record_id"`
	CreatedAt          time.Time `json:"created_at"`
	ValidUntil         time.Time `json:"valid_until"`
	ReviewDigest       string    `json:"review_digest"`
	AllowLocalCalendar bool      `json:"allow_local_calendar"`
}
type NativeCalendarCancelRequest struct {
	BaseDigest string `json:"base_digest"`
	RecordID   string `json:"record_id"`
}
type NativeCalendarCancelPreview struct {
	NativeCalendarCancelRequest
	Status       string             `json:"status"`
	Record       NativeCalendarItem `json:"record"`
	ReviewedAt   *time.Time         `json:"reviewed_at,omitempty"`
	ValidUntil   *time.Time         `json:"valid_until,omitempty"`
	ReviewDigest string             `json:"review_digest,omitempty"`
}
type NativeCalendarCancelConfirmRequest struct {
	NativeCalendarCancelRequest
	ReviewedAt         time.Time `json:"reviewed_at"`
	ValidUntil         time.Time `json:"valid_until"`
	ReviewDigest       string    `json:"review_digest"`
	AllowLocalCalendar bool      `json:"allow_local_calendar"`
}
type NativeCalendarChangeReceipt struct {
	Action       string              `json:"action"`
	RecordID     string              `json:"record_id"`
	BaseDigest   string              `json:"base_digest"`
	ReviewDigest string              `json:"review_digest"`
	Status       string              `json:"status"`
	NewDigest    string              `json:"new_digest,omitempty"`
	Record       *NativeCalendarItem `json:"record,omitempty"`
}

var errNativeCalendarReview = errors.New("本机日程、资料版本或核对摘要已变化，请重新核对")
var nativeCalendarTimePattern = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T([01][0-9]|2[0-3]):[0-5][0-9]:[0-5][0-9](\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// Explicit offsets only; never infer a time zone or silently round fractions.
func parseNativeCalendarTime(raw string) (time.Time, error) {
	if !nativeCalendarTimePattern.MatchString(raw) || strings.HasSuffix(raw, "-00:00") {
		return time.Time{}, errNativeCalendarReview
	}
	t, e := time.Parse(time.RFC3339Nano, raw)
	if e != nil || t.Year() < 1 || t.Year() > 9999 || !nativeTodoReminderHistoryTime(t) {
		return time.Time{}, errNativeCalendarReview
	}
	return t.UTC(), nil
}
func nativeCalendarAddTimes(q NativeCalendarAddRequest) (time.Time, time.Time, error) {
	if !contract.ValidEvidenceDigest(q.BaseDigest) || !nativeSourceText(q.Text, 1024) {
		return time.Time{}, time.Time{}, errNativeCalendarReview
	}
	start, e := parseNativeCalendarTime(q.StartAt)
	if e != nil {
		return time.Time{}, time.Time{}, e
	}
	end, e := parseNativeCalendarTime(q.EndAt)
	if e != nil || !end.After(start) {
		return time.Time{}, time.Time{}, errNativeCalendarReview
	}
	return start, end, nil
}
func nativeCalendarRecordValid(r PersonalRecord) bool {
	return r.Category == contract.CapabilityCalendar && r.Validate() == nil &&
		r.At != nil && r.Until != nil && nativeTodoReminderHistoryTime(r.Created) &&
		nativeTodoReminderHistoryTime(*r.At) && nativeTodoReminderHistoryTime(*r.Until) &&
		(r.Closed == nil || nativeTodoReminderHistoryTime(*r.Closed))
}
func nativeCalendarProjectionValid(f personalFile) bool {
	if len(f.Records) > personal.MaxRecords {
		return false
	}
	seen := map[string]bool{}
	for _, r := range f.Records {
		if !nativeCalendarRecordValid(r) || seen[r.ID] {
			return false
		}
		seen[r.ID] = true
	}
	return true
}
func nativeCalendarRead(ctx context.Context, state string) (personalFile, personalFile, string, bool, error) {
	if e := ctx.Err(); e != nil {
		return personalFile{}, personalFile{}, "", false, e
	}
	seed, e := nativeCalendarSeed(state)
	if e != nil {
		return personalFile{}, personalFile{}, "", false, e
	}
	f, base, absent, e := readNativeCalendarFile(state, seed)
	if e != nil || !nativeCalendarProjectionValid(f) || !contract.ValidEvidenceDigest(base) {
		return personalFile{}, personalFile{}, "", false, errNativeCalendarReview
	}
	return seed, f, base, absent, ctx.Err()
}
func nativeCalendarConflicts(r PersonalRecord, rows []PersonalRecord) []string {
	out := []string{}
	if r.Closed != nil {
		return out
	}
	for _, other := range rows {
		if other.ID != r.ID && other.Closed == nil && other.At.Before(*r.Until) && r.At.Before(*other.Until) {
			out = append(out, other.ID)
		}
	}
	sort.Strings(out)
	return out
}
func nativeCalendarIdentity(r PersonalRecord) (string, error) {
	r.Closed = nil
	return canonicaljson.Fingerprint("yifold-native-calendar-identity-v1", r)
}
func nativeCalendarItem(r PersonalRecord, rows []PersonalRecord, now time.Time) NativeCalendarItem {
	identity, err := nativeCalendarIdentity(r)
	if err != nil || !contract.ValidEvidenceDigest(identity) {
		return NativeCalendarItem{}
	}
	visible := nativeSourceText(r.Text, 1024)
	v := NativeCalendarItem{ID: r.ID, IdentityDigest: identity, CreatedAt: r.Created.UTC(), StartAt: r.At.UTC(), EndAt: r.Until.UTC(), State: "open",
		Displayable: visible, CanCancel: !now.Before(r.Created), Conflicts: nativeCalendarConflicts(r, rows)}
	if visible {
		v.Text = r.Text
	}
	if r.Closed != nil {
		v.State, v.CanCancel, v.CancelledAt = "cancelled", false, nativeTodoReminderTime(*r.Closed)
	}
	return v
}

// ListNativePersonalCalendar reads only the built-in organizer calendar.
func (Service) ListNativePersonalCalendar(ctx context.Context, state string) (NativeCalendarList, error) {
	_, f, base, absent, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarList{}, e
	}
	now := time.Now().UTC()
	items := make([]NativeCalendarItem, 0, len(f.Records))
	for _, r := range f.Records {
		item := nativeCalendarItem(r, f.Records, now)
		if !contract.ValidEvidenceDigest(item.IdentityDigest) {
			return NativeCalendarList{}, ErrStateCorrupt
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := items[i], items[j]
		if a.State != b.State {
			return a.State == "open"
		}
		if a.State == "cancelled" && !a.CancelledAt.Equal(*b.CancelledAt) {
			return a.CancelledAt.After(*b.CancelledAt)
		}
		if !a.StartAt.Equal(b.StartAt) {
			return a.StartAt.Before(b.StartAt)
		}
		if !a.EndAt.Equal(b.EndAt) {
			return a.EndAt.Before(b.EndAt)
		}
		return a.ID < b.ID
	})
	status := "checked"
	if absent {
		status = "missing"
	}
	return NativeCalendarList{BaseDigest: base, Status: status, Items: items}, ctx.Err()
}

func (Service) ReadNativePersonalCalendarStatus(ctx context.Context, state, id string) (NativeCalendarStatusView, error) {
	if !decisionRecordID.MatchString(id) {
		return NativeCalendarStatusView{}, errNativeCalendarReview
	}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if ce := ctx.Err(); ce != nil {
		return NativeCalendarStatusView{RecordID: id, Status: "unconfirmed"}, ce
	}
	if e != nil {
		return NativeCalendarStatusView{RecordID: id, Status: "unconfirmed"}, nil
	}
	r, ok := nativeFindMemory(f, id)
	if !ok {
		return NativeCalendarStatusView{RecordID: id, Status: "not_found", BaseDigest: base}, nil
	}
	item := nativeCalendarItem(r, f.Records, time.Now().UTC())
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return NativeCalendarStatusView{RecordID: id, Status: "unconfirmed"}, nil
	}
	return NativeCalendarStatusView{RecordID: id, Status: "found", BaseDigest: base, Record: &item}, nil
}

func nativeCalendarProof(agent, base, action string, r PersonalRecord, conflicts []string, reviewed, until time.Time) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-calendar-review-v1", struct {
		Agent, Base, Action string
		Record              PersonalRecord
		Conflicts           []string
		Reviewed, Until     time.Time
	}{agent, base, action, r, conflicts, reviewed.UTC(), until.UTC()})
}

func prepareNativeCalendarAdd(f personalFile, base string, q NativeCalendarAddRequest, id string, created, now time.Time) (NativeCalendarAddPreview, PersonalRecord, error) {
	var none NativeCalendarAddPreview
	start, end, e := nativeCalendarAddTimes(q)
	if e != nil || base != q.BaseDigest || !decisionRecordID.MatchString(id) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	until, e := nativeTodoWindow(created, now)
	if e != nil {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	var existing *PersonalRecord
	for _, r := range f.Records {
		if r.ID == id {
			return none, PersonalRecord{}, errNativeCalendarReview
		}
		if r.Closed == nil && r.Text == q.Text && r.At.Equal(start) && r.Until.Equal(end) {
			if existing != nil || r.Created.After(now) {
				return none, PersonalRecord{}, errNativeCalendarReview
			}
			copy := r
			existing = &copy
		}
	}
	if existing != nil {
		item := nativeCalendarItem(*existing, f.Records, now)
		if !contract.ValidEvidenceDigest(item.IdentityDigest) {
			return none, PersonalRecord{}, ErrStateCorrupt
		}
		return NativeCalendarAddPreview{BaseDigest: base, Status: "existing", RecordID: existing.ID, Existing: &item}, PersonalRecord{}, nil
	}
	if len(f.Records) >= personal.MaxRecords {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	r := PersonalRecord{ID: id, Category: contract.CapabilityCalendar, Entry: PersonalEntry{Text: q.Text, At: &start, Until: &end}, Created: created.UTC()}
	if !nativeCalendarRecordValid(r) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	item := nativeCalendarItem(r, f.Records, now)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return none, PersonalRecord{}, ErrStateCorrupt
	}
	proof, e := nativeCalendarProof(f.Agent, base, "add", r, item.Conflicts, r.Created, until)
	if e != nil || !validNativeTodoConfirmation(base, proof) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	return NativeCalendarAddPreview{BaseDigest: base, Status: "reviewable", RecordID: id, CreatedAt: nativeTodoReminderTime(r.Created), ValidUntil: &until, ReviewDigest: proof, Candidate: &item}, r, nil
}
func prepareNativeCalendarCancel(f personalFile, base string, q NativeCalendarCancelRequest, reviewed, now time.Time) (NativeCalendarCancelPreview, PersonalRecord, error) {
	var none NativeCalendarCancelPreview
	if !contract.ValidEvidenceDigest(q.BaseDigest) || base != q.BaseDigest || !decisionRecordID.MatchString(q.RecordID) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	until, e := nativeTodoWindow(reviewed, now)
	r, ok := nativeFindMemory(f, q.RecordID)
	if e != nil || !ok || reviewed.Before(r.Created) || r.Closed != nil && reviewed.Before(*r.Closed) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	item := nativeCalendarItem(r, f.Records, now)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return none, PersonalRecord{}, ErrStateCorrupt
	}
	p := NativeCalendarCancelPreview{NativeCalendarCancelRequest: q, Status: "existing", Record: item}
	if r.Closed != nil {
		return p, r, nil
	}
	proof, e := nativeCalendarProof(f.Agent, base, "cancel", r, item.Conflicts, reviewed, until)
	if e != nil || !validNativeTodoConfirmation(base, proof) {
		return none, PersonalRecord{}, errNativeCalendarReview
	}
	p.Status, p.ReviewedAt, p.ValidUntil, p.ReviewDigest = "reviewable", nativeTodoReminderTime(reviewed), &until, proof
	return p, r, nil
}

func (s Service) PreviewNativeCalendarAdd(ctx context.Context, state string, q NativeCalendarAddRequest) (NativeCalendarAddPreview, error) {
	return s.previewNativeCalendarAdd(ctx, state, q, time.Now)
}
func (Service) previewNativeCalendarAdd(ctx context.Context, state string, q NativeCalendarAddRequest, clock func() time.Time) (NativeCalendarAddPreview, error) {
	if _, _, e := nativeCalendarAddTimes(q); e != nil || clock == nil {
		return NativeCalendarAddPreview{}, errNativeCalendarReview
	}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarAddPreview{}, e
	}
	now := clock().UTC()
	p, _, e := prepareNativeCalendarAdd(f, base, q, domain.NewID("item"), now, now)
	return p, e
}
func (s Service) PreviewNativeCalendarCancel(ctx context.Context, state string, q NativeCalendarCancelRequest) (NativeCalendarCancelPreview, error) {
	return s.previewNativeCalendarCancel(ctx, state, q, time.Now)
}
func (Service) previewNativeCalendarCancel(ctx context.Context, state string, q NativeCalendarCancelRequest, clock func() time.Time) (NativeCalendarCancelPreview, error) {
	if !contract.ValidEvidenceDigest(q.BaseDigest) || !decisionRecordID.MatchString(q.RecordID) || clock == nil {
		return NativeCalendarCancelPreview{}, errNativeCalendarReview
	}
	_, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarCancelPreview{}, e
	}
	now := clock().UTC()
	p, _, e := prepareNativeCalendarCancel(f, base, q, now, now)
	return p, e
}

func (s Service) ConfirmNativeCalendarAdd(ctx context.Context, state string, q NativeCalendarAddConfirmRequest) (NativeCalendarChangeReceipt, error) {
	return s.confirmNativeCalendarAdd(ctx, state, q, time.Now)
}
func (Service) confirmNativeCalendarAdd(ctx context.Context, state string, q NativeCalendarAddConfirmRequest, clock func() time.Time) (NativeCalendarChangeReceipt, error) {
	if _, _, e := nativeCalendarAddTimes(q.NativeCalendarAddRequest); e != nil || !q.AllowLocalCalendar || !validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || !decisionRecordID.MatchString(q.RecordID) || clock == nil {
		return NativeCalendarChangeReceipt{}, errNativeCalendarReview
	}
	seed, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarChangeReceipt{}, e
	}
	prepare := func(now time.Time) (PersonalRecord, error) {
		p, r, e := prepareNativeCalendarAdd(f, base, q.NativeCalendarAddRequest, q.RecordID, q.CreatedAt.UTC(), now)
		if e != nil || p.Status != "reviewable" || p.ValidUntil == nil || !q.ValidUntil.Equal(*p.ValidUntil) || q.ReviewDigest != p.ReviewDigest {
			return PersonalRecord{}, errNativeCalendarReview
		}
		return r, nil
	}
	return commitNativeCalendar(ctx, state, seed, base, "add", q.RecordID, q.ReviewDigest, q.CreatedAt.UTC(), q.ValidUntil.UTC(), clock, prepare)
}
func (s Service) ConfirmNativeCalendarCancel(ctx context.Context, state string, q NativeCalendarCancelConfirmRequest) (NativeCalendarChangeReceipt, error) {
	return s.confirmNativeCalendarCancel(ctx, state, q, time.Now)
}
func (Service) confirmNativeCalendarCancel(ctx context.Context, state string, q NativeCalendarCancelConfirmRequest, clock func() time.Time) (NativeCalendarChangeReceipt, error) {
	if !validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || !decisionRecordID.MatchString(q.RecordID) || !q.AllowLocalCalendar || clock == nil {
		return NativeCalendarChangeReceipt{}, errNativeCalendarReview
	}
	seed, f, base, _, e := nativeCalendarRead(ctx, state)
	if e != nil {
		return NativeCalendarChangeReceipt{}, e
	}
	prepare := func(now time.Time) (PersonalRecord, error) {
		p, r, e := prepareNativeCalendarCancel(f, base, q.NativeCalendarCancelRequest, q.ReviewedAt.UTC(), now)
		if e != nil || p.Status != "reviewable" || p.ValidUntil == nil || !q.ValidUntil.Equal(*p.ValidUntil) || q.ReviewDigest != p.ReviewDigest {
			return PersonalRecord{}, errNativeCalendarReview
		}
		return r, nil
	}
	return commitNativeCalendar(ctx, state, seed, base, "cancel", q.RecordID, q.ReviewDigest, q.ReviewedAt.UTC(), q.ValidUntil.UTC(), clock, prepare)
}
func commitNativeCalendar(ctx context.Context, state string, seed personalFile, base, action, id, proof string, reviewed, until time.Time, clock func() time.Time, prepare func(time.Time) (PersonalRecord, error)) (NativeCalendarChangeReceipt, error) {
	if e := ctx.Err(); e != nil {
		return NativeCalendarChangeReceipt{}, e
	}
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
	r, e := prepare(tracked())
	if e != nil || r.ID != id {
		return NativeCalendarChangeReceipt{}, errNativeCalendarReview
	}
	verify := func(now time.Time) error {
		if ce := ctx.Err(); ce != nil {
			return ce
		}
		current, e := prepare(now.UTC())
		if e != nil || !reflect.DeepEqual(r, current) {
			return errNativeCalendarReview
		}
		return nil
	}
	unknown := NativeCalendarChangeReceipt{Action: action, RecordID: id, BaseDigest: base, ReviewDigest: proof, Status: "unconfirmed"}
	f, saved, newBase, e := applyNativeCalendarChange(ctx, state, seed, base, action, r, reviewed, until, tracked, verify)
	if e != nil || regressed || ctx.Err() != nil || !contract.ValidEvidenceDigest(newBase) || newBase == base || newBase == proof ||
		!nativeCalendarRecordValid(saved) || !nativeCalendarProjectionValid(f) {
		return unknown, nil
	}
	cold, ok := nativeFindMemory(f, id)
	if !ok || !reflect.DeepEqual(cold, saved) {
		return unknown, nil
	}
	expected := r
	if action == "cancel" {
		if saved.Closed == nil || saved.Closed.Before(reviewed) || !saved.Closed.Before(until) {
			return unknown, nil
		}
		expected.Closed = saved.Closed
	}
	if !reflect.DeepEqual(expected, saved) {
		return unknown, nil
	}
	item := nativeCalendarItem(saved, f.Records, last)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return unknown, nil
	}
	out := unknown
	out.Status, out.NewDigest, out.Record = "applied", newBase, &item
	return out, nil
}
