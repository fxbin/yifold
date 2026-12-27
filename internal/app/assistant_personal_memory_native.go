// [INPUT]: 内置角色、原资料分区版本和用户明确录入/更正/撤回。
// [OUTPUT]: 最小本机资料摘要、精确详情、独立核对摘要和实际保存回执。
// [POS]: 只操作当前角色的记忆文件；无模型、网络、其他角色或报告写入。

package app

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

type PersonalMemoryListItem struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	TextPreview string    `json:"text_preview"`
	Truncated   bool      `json:"truncated"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	State       string    `json:"state"`
	Displayable bool      `json:"displayable"`
}

type PersonalMemoryList struct {
	Role       string                   `json:"role"`
	BaseDigest string                   `json:"base_digest"`
	AddKinds   []string                 `json:"add_kinds"`
	Items      []PersonalMemoryListItem `json:"items"`
}

type PersonalMemoryDetailRequest struct {
	Role       string `json:"role"`
	BaseDigest string `json:"base_digest"`
	ID         string `json:"id"`
}

type PersonalMemoryRecordView struct {
	ID          string    `json:"id"`
	Kind        string    `json:"kind"`
	Text        string    `json:"text,omitempty"`
	Source      string    `json:"source,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	ExpiresAt   time.Time `json:"expires_at"`
	State       string    `json:"state"`
	Displayable bool      `json:"displayable"`
	CanCorrect  bool      `json:"can_correct"`
}

type PersonalMemoryDetail struct {
	Role       string                   `json:"role"`
	BaseDigest string                   `json:"base_digest"`
	Record     PersonalMemoryRecordView `json:"record"`
}

type PersonalMemoryChangeRequest struct {
	Role       string `json:"role"`
	BaseDigest string `json:"base_digest"`
	Action     string `json:"action"`
	ID         string `json:"id,omitempty"`
	Kind       string `json:"kind,omitempty"`
	Text       string `json:"text,omitempty"`
	Source     string `json:"source,omitempty"`
	TTLHours   int    `json:"ttl_hours,omitempty"`
}

type PersonalMemoryCandidate struct {
	Kind      string     `json:"kind"`
	Text      string     `json:"text"`
	Source    string     `json:"source,omitempty"`
	TTLHours  int        `json:"ttl_hours,omitempty"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

type PersonalMemoryChangePreview struct {
	Role         string                    `json:"role"`
	BaseDigest   string                    `json:"base_digest"`
	Action       string                    `json:"action"`
	Status       string                    `json:"status"`
	ReviewDigest string                    `json:"review_digest,omitempty"`
	Previous     *PersonalMemoryRecordView `json:"previous,omitempty"`
	Candidate    *PersonalMemoryCandidate  `json:"candidate,omitempty"`
	ExistingID   string                    `json:"existing_id,omitempty"`
}

type PersonalMemoryChangeReceipt struct {
	Role         string `json:"role"`
	Action       string `json:"action"`
	RecordID     string `json:"record_id"`
	ReplacedID   string `json:"replaced_id,omitempty"`
	BaseDigest   string `json:"base_digest"`
	NewDigest    string `json:"new_digest"`
	ReviewDigest string `json:"review_digest"`
	State        string `json:"state"`
}

// Native memory always resolves the built-in role, never the user registry
// (which can contain files or custom definitions with conflicting identities).
func nativePersonalMemoryScope(state, role string) (PersonalScope, personalFile, error) {
	if role != "explorer" && role != "organizer" {
		return PersonalScope{}, personalFile{}, errors.New("请选择内置探索或组织角色")
	}
	for _, d := range assistant.Roles() {
		if d.ID != role {
			continue
		}
		builtin, err := config.ResolveAssistantDefinition(d)
		if err != nil {
			return PersonalScope{}, personalFile{}, errors.New("角色资料不可用")
		}
		s := PersonalScope{StateDir: state, Agent: builtin, Category: contract.CapabilityMemory}
		_, seed, err := s.locate()
		if err != nil {
			return PersonalScope{}, personalFile{}, errors.New("角色资料不可用")
		}
		return s, seed, nil
	}
	return PersonalScope{}, personalFile{}, errors.New("角色资料不可用")
}

func nativePersonalMemoryKinds(s PersonalScope) []string {
	kinds := assistant.MemoryKinds(s.Agent)
	// A manually typed public signal must never impersonate the separate
	// observed/bound-source confirmation flow. Existing signals remain
	// inspectable and revocable by their exact original IDs.
	return slices.DeleteFunc(kinds, func(k string) bool { return k == "signal" })
}

func nativeMemoryState(r PersonalRecord, now time.Time) string {
	if now.Before(r.Created) {
		return "future"
	}
	if r.Expires == nil || !now.Before(*r.Expires) {
		return "expired"
	}
	return "active"
}

func nativeMemoryDisplayable(r PersonalRecord) bool {
	return r.Validate() == nil && utf8.ValidString(r.Text) && utf8.ValidString(r.Source) && !hasMemoryControl(r.Entry) &&
		string(contract.Redact([]byte(r.Text))) == r.Text && string(contract.Redact([]byte(r.Source))) == r.Source
}

func nativeExperimentSource(source string) bool { return strings.HasPrefix(source, "实验 study_") }
func nativeReservedManualSource(source string) bool {
	return nativeExperimentSource(source) || strings.HasPrefix(source, "用户自述 chat_")
}

func nativeMemoryRecordView(s PersonalScope, r PersonalRecord, now time.Time) PersonalMemoryRecordView {
	v := PersonalMemoryRecordView{ID: r.ID, Kind: r.Kind, CreatedAt: r.Created, State: nativeMemoryState(r, now), Displayable: nativeMemoryDisplayable(r)}
	if r.Expires != nil {
		v.ExpiresAt = *r.Expires
	}
	if v.Displayable {
		v.Text, v.Source = r.Text, r.Source
		v.CanCorrect = v.State == "active" && slices.Contains(nativePersonalMemoryKinds(s), r.Kind) && !nativeExperimentSource(r.Source)
	}
	return v
}

func nativeMemoryListItem(r PersonalRecord, now time.Time) PersonalMemoryListItem {
	v := PersonalMemoryListItem{ID: r.ID, Kind: r.Kind, CreatedAt: r.Created, State: nativeMemoryState(r, now), Displayable: nativeMemoryDisplayable(r)}
	if r.Expires != nil {
		v.ExpiresAt = *r.Expires
	}
	if v.Displayable {
		text := r.Text
		if len(text) > 256 {
			end := 256
			for !utf8.RuneStart(text[end]) {
				end--
			}
			text = text[:end]
			v.Truncated = true
		}
		v.TextPreview = text
	}
	return v
}

func nativeFindMemory(f personalFile, id string) (PersonalRecord, bool) {
	if !decisionRecordID.MatchString(id) {
		return PersonalRecord{}, false
	}
	for _, r := range f.Records {
		if r.ID == id {
			return r, true
		}
	}
	return PersonalRecord{}, false
}

func (s Service) ListPersonalMemory(ctx context.Context, state, role string) (PersonalMemoryList, error) {
	if err := ctx.Err(); err != nil {
		return PersonalMemoryList{}, err
	}
	scope, seed, err := nativePersonalMemoryScope(state, role)
	if err != nil {
		return PersonalMemoryList{}, err
	}
	f, digest, err := readNativePersonalFile(state, seed)
	if err != nil {
		return PersonalMemoryList{}, errors.New("角色资料不可核验")
	}
	now := time.Now().UTC()
	rows := slices.Clone(f.Records)
	sort.SliceStable(rows, func(i, j int) bool {
		if rows[i].Created.Equal(rows[j].Created) {
			return rows[i].ID < rows[j].ID
		}
		return rows[i].Created.After(rows[j].Created)
	})
	out := PersonalMemoryList{Role: role, BaseDigest: digest, AddKinds: nativePersonalMemoryKinds(scope), Items: make([]PersonalMemoryListItem, 0, len(rows))}
	for _, r := range rows {
		out.Items = append(out.Items, nativeMemoryListItem(r, now))
	}
	if err = ctx.Err(); err != nil {
		return PersonalMemoryList{}, err
	}
	return out, nil
}

func (s Service) ReadPersonalMemoryDetail(ctx context.Context, state string, q PersonalMemoryDetailRequest) (PersonalMemoryDetail, error) {
	if !contract.ValidEvidenceDigest(q.BaseDigest) || !decisionRecordID.MatchString(q.ID) {
		return PersonalMemoryDetail{}, errors.New("无效的资料版本或编号")
	}
	if err := ctx.Err(); err != nil {
		return PersonalMemoryDetail{}, err
	}
	scope, seed, err := nativePersonalMemoryScope(state, q.Role)
	if err != nil {
		return PersonalMemoryDetail{}, err
	}
	f, digest, err := readNativePersonalFile(state, seed)
	if err != nil || digest != q.BaseDigest {
		return PersonalMemoryDetail{}, errors.New("资料版本已变化，请重新核对")
	}
	r, found := nativeFindMemory(f, q.ID)
	if !found || !nativeMemoryDisplayable(r) {
		return PersonalMemoryDetail{}, errors.New("指定资料不可安全展示")
	}
	out := PersonalMemoryDetail{Role: q.Role, BaseDigest: digest, Record: nativeMemoryRecordView(scope, r, time.Now().UTC())}
	if err = ctx.Err(); err != nil {
		return PersonalMemoryDetail{}, err
	}
	return out, nil
}

// Reject malformed role-scoped arguments before opening that role's file.
// The same domain record validation still runs against the actual selected
// record under CAS, so this is only an early no-data-read boundary.
func validateNativeMemoryChangeShape(scope PersonalScope, q PersonalMemoryChangeRequest) error {
	if !contract.ValidEvidenceDigest(q.BaseDigest) {
		return errors.New("无效的资料版本")
	}
	switch q.Action {
	case "add":
		if q.ID != "" || q.TTLHours < 1 || q.TTLHours > 2160 || !slices.Contains(nativePersonalMemoryKinds(scope), q.Kind) || nativeReservedManualSource(q.Source) {
			return errors.New("无效的手工录入参数")
		}
		if (q.Kind == "case" || q.Kind == "counterexample") && q.Source == "" {
			return errors.New("案例和反例需要出处")
		}
	case "correct":
		if !decisionRecordID.MatchString(q.ID) || q.Kind != "" || q.Source != "" || q.TTLHours != 0 {
			return errors.New("更正仅接受原编号和新正文")
		}
	case "withdraw":
		if !decisionRecordID.MatchString(q.ID) || q.Kind != "" || q.Text != "" || q.Source != "" || q.TTLHours != 0 {
			return errors.New("撤回仅接受原资料编号")
		}
		return nil
	default:
		return errors.New("无效的资料操作")
	}
	if q.Text == "" || len(q.Text) > 1024 || len(q.Source) > 512 || !utf8.ValidString(q.Text) || !utf8.ValidString(q.Source) || strings.TrimSpace(q.Text) != q.Text || strings.TrimSpace(q.Source) != q.Source ||
		hasMemoryControl(PersonalEntry{Text: q.Text, Source: q.Source}) || string(contract.Redact([]byte(q.Text))) != q.Text || string(contract.Redact([]byte(q.Source))) != q.Source {
		return errors.New("资料须为不含控制字符或敏感值的单行文字")
	}
	return nil
}

type nativeMemoryPrepared struct {
	preview  PersonalMemoryChangePreview
	entry    PersonalEntry
	previous *PersonalRecord
	ttl      time.Duration
}

func nativeMemoryActiveDuplicates(f personalFile, e PersonalEntry, now time.Time, except string) []PersonalRecord {
	var rows []PersonalRecord
	for _, r := range f.Records {
		if r.ID != except && nativeMemoryState(r, now) == "active" && r.Entry == e {
			rows = append(rows, r)
		}
	}
	return rows
}

// Prepare is called at preview and again under the original role lock. It
// validates an entry with the same personal.Add contract, but does not add
// the ephemeral validation record or purge any unrelated expired records.
func prepareNativeMemoryChange(scope PersonalScope, f personalFile, baseDigest string, q PersonalMemoryChangeRequest, now time.Time) (nativeMemoryPrepared, error) {
	var out nativeMemoryPrepared
	if err := validateNativeMemoryChangeShape(scope, q); err != nil {
		return out, err
	}
	if q.BaseDigest != baseDigest {
		return out, errors.New("资料版本已变化，请重新核对")
	}
	p := PersonalMemoryChangePreview{Role: q.Role, BaseDigest: baseDigest, Action: q.Action, Status: "reviewable"}
	same := func(r PersonalRecord) (nativeMemoryPrepared, error) {
		v := nativeMemoryRecordView(scope, r, now)
		p.Status, p.ExistingID, p.Previous = "existing", r.ID, &v
		return nativeMemoryPrepared{preview: p}, nil
	}
	switch q.Action {
	case "add":
		out.entry = PersonalEntry{Kind: q.Kind, Text: q.Text, Source: q.Source}
		out.ttl = time.Duration(q.TTLHours) * time.Hour
	case "correct":
		old, found := nativeFindMemory(f, q.ID)
		if !found {
			return out, errors.New("原资料已变化")
		}
		previous := nativeMemoryRecordView(scope, old, now)
		if !previous.CanCorrect {
			return out, errors.New("原资料不可普通更正，请通过专属入口或明确撤回")
		}
		if q.Text == old.Text {
			return same(old)
		}
		out.previous = &old
		out.entry = PersonalEntry{Kind: old.Kind, Text: q.Text, Source: old.Source}
		out.ttl = old.Expires.Sub(now)
		p.Previous = &previous
	case "withdraw":
		old, found := nativeFindMemory(f, q.ID)
		if !found {
			return out, errors.New("原资料已变化")
		}
		out.previous = &old
		previous := nativeMemoryRecordView(scope, old, now)
		p.Previous = &previous
	default:
		return out, errors.New("无效的资料操作")
	}
	if q.Action != "withdraw" {
		if hasMemoryControl(out.entry) || out.ttl <= 0 {
			return out, errors.New("资料正文与出处须为不含控制字符的有效单行文字")
		}
		if _, _, err := personal.Add(nil, scope.Category, out.entry, out.ttl, now); err != nil {
			return out, errors.New("资料正文、出处或有效期不符合约束")
		}
		except := ""
		if out.previous != nil {
			except = out.previous.ID
		}
		duplicates := nativeMemoryActiveDuplicates(f, out.entry, now, except)
		if len(duplicates) > 0 {
			if q.Action == "add" && len(duplicates) == 1 {
				return same(duplicates[0])
			}
			return out, errors.New("存在相同有效资料，请先核对原编号")
		}
		if q.Action == "add" && len(f.Records) >= personal.MaxRecords {
			return out, errors.New("资料已达上限，请先明确撤回不再需要的记录")
		}
		p.Candidate = &PersonalMemoryCandidate{Kind: out.entry.Kind, Text: out.entry.Text, Source: out.entry.Source}
		if q.Action == "add" {
			p.Candidate.TTLHours = q.TTLHours
		} else {
			expiry := *out.previous.Expires
			p.Candidate.ExpiresAt = &expiry
		}
	}
	digest, err := canonicaljson.Fingerprint("yifold-native-personal-memory-change-v1", struct {
		Request PersonalMemoryChangeRequest
		Review  PersonalMemoryChangePreview
	}{q, p})
	if err != nil {
		return out, errors.New("资料核对摘要不可用")
	}
	p.ReviewDigest = digest
	out.preview = p
	return out, nil
}

func (s Service) PreviewPersonalMemoryChange(ctx context.Context, state string, q PersonalMemoryChangeRequest) (PersonalMemoryChangePreview, error) {
	if err := ctx.Err(); err != nil {
		return PersonalMemoryChangePreview{}, err
	}
	scope, seed, err := nativePersonalMemoryScope(state, q.Role)
	if err != nil {
		return PersonalMemoryChangePreview{}, err
	}
	if err = validateNativeMemoryChangeShape(scope, q); err != nil {
		return PersonalMemoryChangePreview{}, err
	}
	f, digest, err := readNativePersonalFile(state, seed)
	if err != nil {
		return PersonalMemoryChangePreview{}, errors.New("角色资料不可核验")
	}
	prepared, err := prepareNativeMemoryChange(scope, f, digest, q, time.Now().UTC())
	if err != nil {
		return PersonalMemoryChangePreview{}, err
	}
	if err = ctx.Err(); err != nil {
		return PersonalMemoryChangePreview{}, err
	}
	return prepared.preview, nil
}

func (s Service) ConfirmPersonalMemoryChange(ctx context.Context, state string, q PersonalMemoryChangeRequest, reviewDigest string) (PersonalMemoryChangeReceipt, error) {
	if !contract.ValidEvidenceDigest(reviewDigest) || reviewDigest == q.BaseDigest {
		return PersonalMemoryChangeReceipt{}, errors.New("需独立核对本次资料操作")
	}
	preview, err := s.PreviewPersonalMemoryChange(ctx, state, q)
	if err != nil || preview.Status != "reviewable" || preview.ReviewDigest != reviewDigest {
		return PersonalMemoryChangeReceipt{}, errors.New("资料核对结果已变化，请重新核对")
	}
	scope, seed, err := nativePersonalMemoryScope(state, q.Role)
	if err != nil {
		return PersonalMemoryChangeReceipt{}, err
	}
	actual, record, newDigest, err := withNativePersonalMutation(state, seed, q.BaseDigest, func(f *personalFile, now time.Time) (PersonalRecord, error) {
		if err := ctx.Err(); err != nil {
			return PersonalRecord{}, err
		}
		prepared, err := prepareNativeMemoryChange(scope, *f, q.BaseDigest, q, now)
		if err != nil || prepared.preview.Status != "reviewable" || prepared.preview.ReviewDigest != reviewDigest {
			return PersonalRecord{}, errors.New("资料核对结果已变化")
		}
		var rec PersonalRecord
		switch q.Action {
		case "withdraw":
			f.Records, rec, err = personal.Close(f.Records, q.ID, true, now)
		case "correct":
			// CorrectMemory's pure semantics retain the old expiry, kind
			// and source; native editing never silently prunes unrelated
			// expired entries when recording this explicit replacement.
			rows, _, e := personal.Close(f.Records, q.ID, true, now)
			if e != nil {
				return PersonalRecord{}, e
			}
			_, rec, err = personal.Add(nil, scope.Category, prepared.entry, prepared.ttl, now)
			if err == nil {
				rec.Replaces = q.ID
				if !rec.Expires.Equal(*prepared.previous.Expires) || rec.Validate() != nil || !time.Now().UTC().Before(*prepared.previous.Expires) {
					return PersonalRecord{}, errors.New("原资料已失效")
				}
				f.Records = append(rows, rec)
			}
		case "add":
			_, rec, err = personal.Add(nil, scope.Category, prepared.entry, prepared.ttl, now)
			if err == nil {
				f.Records = append(slices.Clone(f.Records), rec)
			}
		}
		if err != nil {
			return PersonalRecord{}, err
		}
		if err = ctx.Err(); err != nil {
			return PersonalRecord{}, err
		}
		return rec, nil
	})
	if err != nil || !contract.ValidEvidenceDigest(newDigest) || newDigest == q.BaseDigest {
		return PersonalMemoryChangeReceipt{}, errors.New("资料保存结果未核对；请重新读取当前角色")
	}
	if q.Action == "withdraw" {
		if _, found := nativeFindMemory(actual, q.ID); found || record.ID != q.ID {
			return PersonalMemoryChangeReceipt{}, errors.New("资料撤回结果未核对")
		}
	} else {
		saved, found := nativeFindMemory(actual, record.ID)
		if !found || !reflect.DeepEqual(saved, record) {
			return PersonalMemoryChangeReceipt{}, errors.New("资料保存结果未核对")
		}
		if q.Action == "correct" {
			if _, found = nativeFindMemory(actual, q.ID); found || saved.Replaces != q.ID {
				return PersonalMemoryChangeReceipt{}, errors.New("资料更正结果未核对")
			}
		}
	}
	out := PersonalMemoryChangeReceipt{Role: q.Role, Action: q.Action, RecordID: record.ID, BaseDigest: q.BaseDigest, NewDigest: newDigest, ReviewDigest: reviewDigest, State: "applied"}
	if q.Action == "correct" {
		out.ReplacedID = q.ID
	}
	return out, nil
}
