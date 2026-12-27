package app

import (
	"context"
	"errors"
	"reflect"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// NativeTodoItem 是固定本机待办分区的一条展示。无法安全展示的旧正文不回传。
type NativeTodoItem struct {
	ID             string     `json:"id"`
	IdentityDigest string     `json:"identity_digest,omitempty"` // 完整原记录身份，关闭前后不变；不暴露不可展示正文。
	Text           string     `json:"text,omitempty"`
	CreatedAt      time.Time  `json:"created_at"`
	DueAt          *time.Time `json:"due_at,omitempty"`
	ClosedAt       *time.Time `json:"closed_at,omitempty"`
	State          string     `json:"state"`
	Displayable    bool       `json:"displayable"`
	CanComplete    bool       `json:"can_complete"`
}
type NativeTodoList struct {
	BaseDigest string           `json:"base_digest"`
	Status     string           `json:"status"`
	Items      []NativeTodoItem `json:"items"`
}
type NativeTodoAddRequest struct {
	BaseDigest string     `json:"base_digest"`
	Text       string     `json:"text"`
	DueAt      *time.Time `json:"due_at,omitempty"`
}
type NativeTodoAddConfirmRequest struct {
	NativeTodoAddRequest
	RecordID     string    `json:"record_id"`
	CreatedAt    time.Time `json:"created_at"`
	ValidUntil   time.Time `json:"valid_until"`
	ReviewDigest string    `json:"review_digest"`
}
type NativeTodoAddPreview struct {
	BaseDigest   string          `json:"base_digest"`
	Status       string          `json:"status"`
	RecordID     string          `json:"record_id"`
	CreatedAt    *time.Time      `json:"created_at,omitempty"`
	ValidUntil   *time.Time      `json:"valid_until,omitempty"`
	ReviewDigest string          `json:"review_digest,omitempty"`
	Candidate    *NativeTodoItem `json:"candidate,omitempty"`
	Existing     *NativeTodoItem `json:"existing,omitempty"`
}
type NativeTodoCompleteRequest struct {
	BaseDigest string `json:"base_digest"`
	RecordID   string `json:"record_id"`
}
type NativeTodoCompleteConfirmRequest struct {
	NativeTodoCompleteRequest
	ReviewedAt   time.Time `json:"reviewed_at"`
	ValidUntil   time.Time `json:"valid_until"`
	ReviewDigest string    `json:"review_digest"`
}
type NativeTodoCompletePreview struct {
	BaseDigest   string         `json:"base_digest"`
	Status       string         `json:"status"`
	Record       NativeTodoItem `json:"record"`
	ReviewedAt   *time.Time     `json:"reviewed_at,omitempty"`
	ValidUntil   *time.Time     `json:"valid_until,omitempty"`
	ReviewDigest string         `json:"review_digest,omitempty"`
}
type NativeTodoChangeReceipt struct {
	Action       string          `json:"action"`
	RecordID     string          `json:"record_id"`
	BaseDigest   string          `json:"base_digest"`
	ReviewDigest string          `json:"review_digest"`
	Status       string          `json:"status"`
	NewDigest    string          `json:"new_digest,omitempty"`
	Record       *NativeTodoItem `json:"record,omitempty"`
}
type NativeTodoStatusView struct {
	RecordID   string          `json:"record_id"`
	Status     string          `json:"status"`
	BaseDigest string          `json:"base_digest,omitempty"`
	Record     *NativeTodoItem `json:"record,omitempty"`
}

var errNativeTodoReview = errors.New("待办、资料版本或核对摘要已变化，请重新核对")

func nativeTodoItem(r PersonalRecord, now time.Time) NativeTodoItem {
	identity, err := todoIdentity(r)
	if err != nil || !contract.ValidEvidenceDigest(identity) {
		return NativeTodoItem{}
	}
	visible := nativeSourceText(r.Text, 1024)
	v := NativeTodoItem{ID: r.ID, IdentityDigest: identity, CreatedAt: r.Created, DueAt: r.At, ClosedAt: r.Closed, State: "open", Displayable: visible, CanComplete: !now.Before(r.Created)}
	if visible {
		v.Text = r.Text
	}
	if r.Closed != nil {
		v.State = "closed"
		v.CanComplete = false
	}
	return v
}
func nativeTodoRead(ctx context.Context, state string) (personalFile, personalFile, string, bool, error) {
	if e := ctx.Err(); e != nil {
		return personalFile{}, personalFile{}, "", false, e
	}
	seed, e := nativeTodoSeed(state)
	if e != nil {
		return personalFile{}, personalFile{}, "", false, e
	}
	f, base, absent, e := readNativeTodoFile(state, seed)
	if e != nil {
		return personalFile{}, personalFile{}, "", false, e
	}
	return seed, f, base, absent, ctx.Err()
}

// ListNativePersonalTodos 仅只读本机固定组织角色的待办分区，不读取日历或其他角色。
func (Service) ListNativePersonalTodos(ctx context.Context, state string) (NativeTodoList, error) {
	var out NativeTodoList
	_, f, base, absent, e := nativeTodoRead(ctx, state)
	if e != nil {
		return out, e
	}
	now := time.Now().UTC()
	rows := make([]NativeTodoItem, 0, len(f.Records))
	for _, r := range f.Records {
		item := nativeTodoItem(r, now)
		if !contract.ValidEvidenceDigest(item.IdentityDigest) {
			return out, ErrStateCorrupt
		}
		rows = append(rows, item)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if a.State != b.State {
			return a.State == "open"
		}
		if a.State == "open" {
			if (a.DueAt == nil) != (b.DueAt == nil) {
				return a.DueAt != nil
			}
			if a.DueAt != nil && b.DueAt != nil && !a.DueAt.Equal(*b.DueAt) {
				return a.DueAt.Before(*b.DueAt)
			}
		} else if !a.ClosedAt.Equal(*b.ClosedAt) {
			return a.ClosedAt.After(*b.ClosedAt)
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID < b.ID
	})
	status := "checked"
	if absent {
		status = "missing"
	}
	return NativeTodoList{BaseDigest: base, Status: status, Items: rows}, ctx.Err()
}

// ReadNativePersonalTodoStatus 用明确原编号冷读。不确定读取与当前快照中不存在分别表达。
func (Service) ReadNativePersonalTodoStatus(ctx context.Context, state, id string) (NativeTodoStatusView, error) {
	if !decisionRecordID.MatchString(id) {
		return NativeTodoStatusView{}, errNativeTodoReview
	}
	_, f, base, _, e := nativeTodoRead(ctx, state)
	if ce := ctx.Err(); ce != nil {
		return NativeTodoStatusView{}, ce
	}
	if e != nil {
		return NativeTodoStatusView{RecordID: id, Status: "unconfirmed"}, nil
	}
	r, found := nativeFindMemory(f, id)
	if !found {
		return NativeTodoStatusView{RecordID: id, Status: "not_found", BaseDigest: base}, nil
	}
	item := nativeTodoItem(r, time.Now().UTC())
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return NativeTodoStatusView{RecordID: id, Status: "unconfirmed"}, nil
	}
	return NativeTodoStatusView{RecordID: id, Status: "found", BaseDigest: base, Record: &item}, nil
}
func nativeTodoDueValid(due *time.Time) bool {
	return due == nil || !due.IsZero() && due.UTC().Year() >= 1 && due.UTC().Year() <= 9999
}
func nativeTodoAddShape(q NativeTodoAddRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && nativeSourceText(q.Text, 1024) && nativeTodoDueValid(q.DueAt)
}
func nativeTodoWindow(reviewed, now time.Time) (time.Time, error) {
	until := reviewed.Add(5 * time.Minute).UTC()
	if reviewed.IsZero() || reviewed.After(now) || !now.Before(until) || until.Year() > 9999 {
		return time.Time{}, errNativeTodoReview
	}
	return until, nil
}
func nativeTodoProof(agent, base, action string, r PersonalRecord, reviewed, until time.Time) (string, error) {
	return canonicaljson.Fingerprint("yifold-native-todo-review-v1", struct {
		Agent, Base, Action string
		Record              PersonalRecord
		Reviewed, Until     time.Time
	}{agent, base, action, r, reviewed, until})
}
func prepareNativeTodoAdd(f personalFile, base string, q NativeTodoAddRequest, id string, created, now time.Time) (NativeTodoAddPreview, PersonalRecord, error) {
	var out NativeTodoAddPreview
	var record PersonalRecord
	if !nativeTodoAddShape(q) || base != q.BaseDigest || !decisionRecordID.MatchString(id) {
		return out, record, errNativeTodoReview
	}
	until, e := nativeTodoWindow(created, now)
	if e != nil {
		return out, record, e
	}
	var due *time.Time
	if q.DueAt != nil {
		d := q.DueAt.UTC()
		due = &d
	}
	var existing *PersonalRecord
	for i := range f.Records {
		r := &f.Records[i]
		if r.ID == id {
			return out, record, errNativeTodoReview
		}
		if r.Closed == nil && r.Text == q.Text && nativeTodoSameDue(r.At, due) {
			if existing != nil || r.Created.After(now) {
				return out, record, errNativeTodoReview
			}
			existing = r
		}
	}
	if existing != nil {
		item := nativeTodoItem(*existing, now)
		if !contract.ValidEvidenceDigest(item.IdentityDigest) {
			return out, record, ErrStateCorrupt
		}
		return NativeTodoAddPreview{BaseDigest: base, Status: "existing", RecordID: existing.ID, Existing: &item}, record, nil
	}
	if len(f.Records) >= personal.MaxRecords {
		return out, record, errors.New("待办已达本机记录上限")
	}
	record = PersonalRecord{ID: id, Category: contract.CapabilityTodo, Entry: PersonalEntry{Text: q.Text, At: due}, Created: created.UTC()}
	if record.Validate() != nil {
		return out, PersonalRecord{}, errNativeTodoReview
	}
	proof, e := nativeTodoProof(f.Agent, base, "add", record, record.Created, until)
	if e != nil {
		return out, PersonalRecord{}, e
	}
	item := nativeTodoItem(record, now)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return out, PersonalRecord{}, ErrStateCorrupt
	}
	return NativeTodoAddPreview{BaseDigest: base, Status: "reviewable", RecordID: id, CreatedAt: &record.Created, ValidUntil: &until, ReviewDigest: proof, Candidate: &item}, record, nil
}

// PreviewNativeTodoAdd 预分配一条精确候选及五分钟确认窗口，不写文件。
func (Service) PreviewNativeTodoAdd(ctx context.Context, state string, q NativeTodoAddRequest) (NativeTodoAddPreview, error) {
	if !nativeTodoAddShape(q) {
		return NativeTodoAddPreview{}, errNativeTodoReview
	}
	_, f, base, _, e := nativeTodoRead(ctx, state)
	if e != nil {
		return NativeTodoAddPreview{}, e
	}
	now := time.Now().UTC()
	p, _, e := prepareNativeTodoAdd(f, base, q, domain.NewID("item"), now, now)
	return p, e
}

func nativeTodoCompleteShape(q NativeTodoCompleteRequest) bool {
	return contract.ValidEvidenceDigest(q.BaseDigest) && decisionRecordID.MatchString(q.RecordID)
}
func prepareNativeTodoComplete(f personalFile, base string, q NativeTodoCompleteRequest, reviewed, now time.Time) (NativeTodoCompletePreview, PersonalRecord, error) {
	var out NativeTodoCompletePreview
	if !nativeTodoCompleteShape(q) || base != q.BaseDigest {
		return out, PersonalRecord{}, errNativeTodoReview
	}
	until, e := nativeTodoWindow(reviewed, now)
	if e != nil {
		return out, PersonalRecord{}, e
	}
	r, ok := nativeFindMemory(f, q.RecordID)
	if !ok || r.Created.After(now) || reviewed.Before(r.Created) {
		return out, PersonalRecord{}, errNativeTodoReview
	}
	item := nativeTodoItem(r, now)
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return out, PersonalRecord{}, ErrStateCorrupt
	}
	if r.Closed != nil {
		return NativeTodoCompletePreview{BaseDigest: base, Status: "existing", Record: item}, r, nil
	}
	proof, e := nativeTodoProof(f.Agent, base, "complete", r, reviewed.UTC(), until)
	if e != nil {
		return out, PersonalRecord{}, e
	}
	reviewed = reviewed.UTC()
	return NativeTodoCompletePreview{BaseDigest: base, Status: "reviewable", Record: item, ReviewedAt: &reviewed, ValidUntil: &until, ReviewDigest: proof}, r, nil
}

// PreviewNativeTodoComplete 核对明确选择的原记录。完成不表示执行了某项外部任务。
func (Service) PreviewNativeTodoComplete(ctx context.Context, state string, q NativeTodoCompleteRequest) (NativeTodoCompletePreview, error) {
	if !nativeTodoCompleteShape(q) {
		return NativeTodoCompletePreview{}, errNativeTodoReview
	}
	_, f, base, _, e := nativeTodoRead(ctx, state)
	if e != nil {
		return NativeTodoCompletePreview{}, e
	}
	now := time.Now().UTC()
	p, _, e := prepareNativeTodoComplete(f, base, q, now, now)
	return p, e
}
func validNativeTodoConfirmation(base, proof string) bool {
	return contract.ValidEvidenceDigest(base) && contract.ValidEvidenceDigest(proof) && base != proof
}

// ConfirmNativeTodoAdd 保存同一个预分配身份；陈旧或不匹配的核对不能添加别的待办。
func (Service) ConfirmNativeTodoAdd(ctx context.Context, state string, q NativeTodoAddConfirmRequest) (NativeTodoChangeReceipt, error) {
	var out NativeTodoChangeReceipt
	if !nativeTodoAddShape(q.NativeTodoAddRequest) || !decisionRecordID.MatchString(q.RecordID) || !validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || q.ValidUntil.IsZero() {
		return out, errNativeTodoReview
	}
	seed, f, base, _, e := nativeTodoRead(ctx, state)
	if e != nil {
		return out, e
	}
	p, r, e := prepareNativeTodoAdd(f, base, q.NativeTodoAddRequest, q.RecordID, q.CreatedAt.UTC(), time.Now().UTC())
	if e != nil || p.Status != "reviewable" || p.ValidUntil == nil || !q.ValidUntil.Equal(*p.ValidUntil) || q.ReviewDigest != p.ReviewDigest {
		return out, errNativeTodoReview
	}
	return commitNativeTodo(ctx, state, seed, base, "add", r, q.ReviewDigest, q.CreatedAt, *p.ValidUntil)
}

// ConfirmNativeTodoComplete 仅在当前原记录上写入真实完成时间，保留正文、原截止和历史。
func (Service) ConfirmNativeTodoComplete(ctx context.Context, state string, q NativeTodoCompleteConfirmRequest) (NativeTodoChangeReceipt, error) {
	var out NativeTodoChangeReceipt
	if !nativeTodoCompleteShape(q.NativeTodoCompleteRequest) || !validNativeTodoConfirmation(q.BaseDigest, q.ReviewDigest) || q.ValidUntil.IsZero() {
		return out, errNativeTodoReview
	}
	seed, f, base, _, e := nativeTodoRead(ctx, state)
	if e != nil {
		return out, e
	}
	p, r, e := prepareNativeTodoComplete(f, base, q.NativeTodoCompleteRequest, q.ReviewedAt.UTC(), time.Now().UTC())
	if e != nil || p.Status != "reviewable" || p.ValidUntil == nil || !q.ValidUntil.Equal(*p.ValidUntil) || q.ReviewDigest != p.ReviewDigest {
		return out, errNativeTodoReview
	}
	return commitNativeTodo(ctx, state, seed, base, "complete", r, q.ReviewDigest, q.ReviewedAt, *p.ValidUntil)
}

func commitNativeTodo(ctx context.Context, state string, seed personalFile, base, action string, record PersonalRecord, proof string, reviewed, validUntil time.Time) (NativeTodoChangeReceipt, error) {
	if e := ctx.Err(); e != nil {
		return NativeTodoChangeReceipt{}, e
	}
	now := time.Now().UTC()
	if now.Before(reviewed) || !now.Before(validUntil) {
		return NativeTodoChangeReceipt{}, errNativeTodoReview
	}
	unknown := NativeTodoChangeReceipt{Action: action, RecordID: record.ID, BaseDigest: base, ReviewDigest: proof, Status: "unconfirmed"}
	f, r, newBase, e := applyNativeTodoChange(ctx, state, seed, base, action, record, validUntil)
	if e != nil || ctx.Err() != nil || !contract.ValidEvidenceDigest(newBase) || newBase == base {
		return unknown, nil
	}
	saved, ok := nativeFindMemory(f, record.ID)
	if !ok || !reflect.DeepEqual(saved, r) {
		return unknown, nil
	}
	expected := record
	if action == "complete" {
		if r.Closed == nil || r.Closed.Before(reviewed) || !r.Closed.Before(validUntil) {
			return unknown, nil
		}
		expected.Closed = r.Closed
	}
	if !reflect.DeepEqual(expected, r) {
		return unknown, nil
	}
	item := nativeTodoItem(r, time.Now().UTC())
	if !contract.ValidEvidenceDigest(item.IdentityDigest) {
		return unknown, nil
	}
	out := unknown
	out.Status = "applied"
	out.NewDigest = newBase
	out.Record = &item
	return out, nil
}
