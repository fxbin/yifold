package decision

import (
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

const (
	ProjectTopicSchemaV1      = 1
	ProjectMaxMembersV1       = 32
	ProjectTopicMaxVersionsV1 = 256
	ProjectTopicMaxEvidenceV1 = 64
	projectTopicMaxNumberV1   = (1 << 53) - 1
)

// ErrProjectTopicV1 不包含外部记录正文、物理路径或解析器错误。
var ErrProjectTopicV1 = errors.New("invalid project topic scope, source or predecessor")

// ProjectMemberV1 由宿主独立解析的物理 workspace/state 身份摘要。
// 两者都必须精确匹配；不依据路径、远端、分支或同名目录推断成员资格。
type ProjectMemberV1 struct {
	WorkspaceID  string `json:"workspace_id"`
	StateScopeID string `json:"state_scope_id"`
}

// ProjectRegistrationV1 是显式项目注册的不可变代际快照。项目标识在成员调整时
// 保持稳定，MembershipDigest 封存完整成员集合与代际；本合同不验证注册权限。
type ProjectRegistrationV1 struct {
	Version            int               `json:"version"`
	ProjectID          string            `json:"project_id"`
	OwnerID            string            `json:"owner_id"`
	RegistrationDigest string            `json:"registration_digest"`
	Generation         uint64            `json:"generation"`
	Members            []ProjectMemberV1 `json:"members"`
	MembershipDigest   string            `json:"membership_digest"`
}

func projectTopicDigestV1(v string) bool { return validDigest(v) && v == strings.ToLower(v) }
func projectTopicOpaqueIDV1(v, prefix string) bool {
	raw, ok := strings.CutPrefix(v, prefix+"_")
	return ok && validHexDigest(raw) && raw == strings.ToLower(raw)
}
func projectTopicNumberV1(n uint64) bool { return n > 0 && n <= projectTopicMaxNumberV1 }
func (m ProjectMemberV1) valid() bool {
	return projectTopicDigestV1(m.WorkspaceID) && projectTopicDigestV1(m.StateScopeID)
}
func projectMemberLessV1(a, b ProjectMemberV1) bool {
	if a.WorkspaceID != b.WorkspaceID {
		return a.WorkspaceID < b.WorkspaceID
	}
	return a.StateScopeID < b.StateScopeID
}
func projectIDV1(owner, registration string) (string, error) {
	if !projectTopicOpaqueIDV1(owner, "principal") || !projectTopicDigestV1(registration) {
		return "", ErrProjectTopicV1
	}
	digest, err := canonicaljson.Fingerprint("yifold-project-registration-id-v1", struct {
		Owner        string `json:"owner_id"`
		Registration string `json:"registration_digest"`
	}{owner, registration})
	if err != nil {
		return "", ErrProjectTopicV1
	}
	return "project_" + strings.TrimPrefix(digest, "sha256:"), nil
}
func (r ProjectRegistrationV1) fingerprint() (string, error) {
	r.MembershipDigest = ""
	return canonicaljson.Fingerprint("yifold-project-membership-v1", r)
}

// NewProjectRegistrationV1 封存独立登记的成员快照；调用者保有原切片。
func NewProjectRegistrationV1(owner, registration string, generation uint64, members []ProjectMemberV1) (ProjectRegistrationV1, error) {
	var zero ProjectRegistrationV1
	if len(members) == 0 || len(members) > ProjectMaxMembersV1 {
		return zero, ErrProjectTopicV1
	}
	id, err := projectIDV1(owner, registration)
	if err != nil {
		return zero, err
	}
	copyMembers := append([]ProjectMemberV1{}, members...)
	sort.Slice(copyMembers, func(i, j int) bool { return projectMemberLessV1(copyMembers[i], copyMembers[j]) })
	r := ProjectRegistrationV1{Version: ProjectTopicSchemaV1, ProjectID: id, OwnerID: owner, RegistrationDigest: registration, Generation: generation, Members: copyMembers}
	r.MembershipDigest, err = r.fingerprint()
	if err != nil || r.Validate() != nil {
		return zero, ErrProjectTopicV1
	}
	return r, nil
}

func (r ProjectRegistrationV1) Validate() error {
	id, err := projectIDV1(r.OwnerID, r.RegistrationDigest)
	if err != nil || r.Version != ProjectTopicSchemaV1 || id != r.ProjectID || !projectTopicNumberV1(r.Generation) || len(r.Members) == 0 || len(r.Members) > ProjectMaxMembersV1 {
		return ErrProjectTopicV1
	}
	states := map[string]bool{}
	for i, m := range r.Members {
		if !m.valid() || states[m.StateScopeID] || (i > 0 && !projectMemberLessV1(r.Members[i-1], m)) {
			return ErrProjectTopicV1
		}
		states[m.StateScopeID] = true
	}
	digest, err := r.fingerprint()
	if err != nil || digest != r.MembershipDigest {
		return ErrProjectTopicV1
	}
	return nil
}
func (r ProjectRegistrationV1) includes(m ProjectMemberV1) bool {
	for _, member := range r.Members {
		if member == m {
			return true
		}
	}
	return false
}

// NewProjectTopicIDV1 从显式不透明标识派生主题。项目摘要作为可校验命名空间，
// 后缀是项目与 opaque topic key 的摘要；不接收主题正文或项目路径。
func NewProjectTopicIDV1(projectID, topicKeyDigest string) (string, error) {
	if !projectTopicOpaqueIDV1(projectID, "project") || !projectTopicDigestV1(topicKeyDigest) {
		return "", ErrProjectTopicV1
	}
	digest, err := canonicaljson.Fingerprint("yifold-project-decision-topic-id-v1", struct {
		Project  string `json:"project_id"`
		TopicKey string `json:"topic_key_digest"`
	}{projectID, topicKeyDigest})
	if err != nil {
		return "", ErrProjectTopicV1
	}
	return "topic_" + strings.TrimPrefix(projectID, "project_") + "_" + strings.TrimPrefix(digest, "sha256:"), nil
}

func projectTopicIDInProjectV1(topic, projectID string) bool {
	if !projectTopicOpaqueIDV1(projectID, "project") {
		return false
	}
	prefix := "topic_" + strings.TrimPrefix(projectID, "project_") + "_"
	suffix, ok := strings.CutPrefix(topic, prefix)
	return ok && validHexDigest(suffix) && suffix == strings.ToLower(suffix)
}

// ProjectTopicHeadV1 精确前继版本；零值仅表示空历史。
type ProjectTopicHeadV1 struct {
	Seq  uint64 `json:"seq"`
	Hash string `json:"hash"`
}

func (h ProjectTopicHeadV1) valid() bool {
	return h.Seq == 0 && h.Hash == "" || h.Seq > 0 && h.Seq <= ProjectTopicMaxVersionsV1 && projectTopicDigestV1(h.Hash)
}

// ProjectTopicReviewBindingV1 冻结候选原记录、审查证据及精确作用域。
// CandidateSnapshotDigest 另外绑定 ContentKey 未覆盖的保留期、状态、替代指针。
// 这是审阅定位，绝非审批、更改账本或自动召回的授权。
type ProjectTopicReviewBindingV1 struct {
	Version                 int                `json:"version"`
	ProjectID               string             `json:"project_id"`
	TopicID                 string             `json:"topic_id"`
	MembershipDigest        string             `json:"membership_digest"`
	MembershipGeneration    uint64             `json:"membership_generation"`
	Member                  ProjectMemberV1    `json:"member"`
	Previous                ProjectTopicHeadV1 `json:"previous"`
	CandidateID             string             `json:"candidate_id"`
	ContentDigest           string             `json:"content_digest"`
	CandidateSnapshotDigest string             `json:"candidate_snapshot_digest"`
	EvidenceDigest          string             `json:"evidence_digest"`
	Digest                  string             `json:"digest"`
}

// ProjectTopicHumanReviewV1 须由宿主从独立原人工入口确认并冷读；本类型及
// DecisionRef 摘要仅绑定身份与选择，不验证人类认证或凭据。
type ProjectTopicHumanReviewV1 struct {
	BindingDigest string    `json:"binding_digest"`
	ActorID       string    `json:"actor_id"`
	Action        string    `json:"action"`
	DecisionRef   string    `json:"decision_ref"`
	At            time.Time `json:"at"`
}

// ProjectTopicSourceV1 每次复核必须从外部已确认的原事实提供这些独立材料；
// 不从版本事件重建源事实，不将它们复制到主题历史。
type ProjectTopicSourceV1 struct {
	Candidate   DecisionRecord
	Evidence    EvidenceReport
	HumanReview ProjectTopicHumanReviewV1
}

// ProjectTopicEventV1 只索引已经审阅的候选版本；即使 ActionConfirmed 也不
// 表示现行权威状态。实际确认/拒绝、撤销、过期均由原 Decision Ledger 管理。
type ProjectTopicEventV1 struct {
	Binding ProjectTopicReviewBindingV1 `json:"binding"`
	Review  ProjectTopicHumanReviewV1   `json:"review"`
	Seq     uint64                      `json:"seq"`
	Hash    string                      `json:"hash"`
}

// ProjectTopicProjectionV1 不保存或推断现行记录，只重建主题头及最近确认引用。
// 最近确认引用可能已撤销、过期或未在账本实际激活，不能用作行为指令。
type ProjectTopicProjectionV1 struct {
	Head                     ProjectTopicHeadV1 `json:"head"`
	LastRecordedConfirmation string             `json:"last_recorded_confirmation,omitempty"`
}

// PreviewProjectTopicReviewV1 只校验现有候选和证据报告的闭合形状并封存摘要；
// 不能自证 resolver 可信，确认前应由宿主读取独立事实源。
func PreviewProjectTopicReviewV1(r ProjectRegistrationV1, topic string, member ProjectMemberV1, previous ProjectTopicHeadV1, candidate DecisionRecord, report EvidenceReport) (ProjectTopicReviewBindingV1, error) {
	var zero ProjectTopicReviewBindingV1
	if r.Validate() != nil || !projectTopicIDInProjectV1(topic, r.ProjectID) || !r.includes(member) || !previous.valid() || previous.Seq >= ProjectTopicMaxVersionsV1 ||
		candidate.Project != r.ProjectID || candidate.Owner != r.OwnerID || candidate.Kind != KindAuthoritative || candidate.Status != StatusProposed || candidate.ReviewedAt != nil ||
		len(candidate.Evidence) == 0 || len(candidate.Evidence) > ProjectTopicMaxEvidenceV1 || candidate.Validate() != nil ||
		candidate.CreatedAt.Location() != time.UTC || candidate.ExpiresAt.Location() != time.UTC || report.CheckedAt.IsZero() || report.CheckedAt.Location() != time.UTC ||
		report.CheckedAt.Before(candidate.CreatedAt) || !report.CheckedAt.Before(candidate.ExpiresAt) || len(report.Statuses) != len(candidate.Evidence) {
		return zero, ErrProjectTopicV1
	}
	seen := map[string]bool{}
	resolved, unresolved := 0, 0
	for i, status := range report.Statuses {
		ref := candidate.Evidence[i]
		if seen[ref.Key()] || status.RecordID != candidate.ID || status.Ref != ref {
			return zero, ErrProjectTopicV1
		}
		seen[ref.Key()] = true
		switch status.Status {
		case EvidenceResolutionFound:
			if status.Digest != evidenceRefDigest(ref) {
				return zero, ErrProjectTopicV1
			}
			resolved++
		case EvidenceResolutionMissing, EvidenceResolutionFailed:
			if status.Digest != "" {
				return zero, ErrProjectTopicV1
			}
			unresolved++
		default:
			return zero, ErrProjectTopicV1
		}
	}
	if report.Resolved != resolved || report.Unresolved != unresolved {
		return zero, ErrProjectTopicV1
	}
	content, err := ContentKey(candidate.Project, candidate.Owner, candidate.Kind, candidate.Context, candidate.Decision, candidate.Rationale, candidate.Evidence)
	if err != nil {
		return zero, ErrProjectTopicV1
	}
	snapshot, err := canonicaljson.Fingerprint("yifold-project-topic-candidate-snapshot-v1", candidate)
	if err != nil {
		return zero, ErrProjectTopicV1
	}
	evidenceDigest, err := canonicaljson.Fingerprint("yifold-project-topic-evidence-review-v1", report)
	if err != nil {
		return zero, ErrProjectTopicV1
	}
	b := ProjectTopicReviewBindingV1{Version: ProjectTopicSchemaV1, ProjectID: r.ProjectID, TopicID: topic, MembershipDigest: r.MembershipDigest, MembershipGeneration: r.Generation, Member: member,
		Previous: previous, CandidateID: candidate.ID, ContentDigest: content, CandidateSnapshotDigest: snapshot, EvidenceDigest: evidenceDigest}
	b.Digest, err = canonicaljson.Fingerprint("yifold-project-topic-review-v1", b)
	if err != nil {
		return zero, ErrProjectTopicV1
	}
	return b, nil
}

func projectTopicEventV1(r ProjectRegistrationV1, topic string, member ProjectMemberV1, previous ProjectTopicHeadV1, source ProjectTopicSourceV1) (ProjectTopicEventV1, error) {
	var zero ProjectTopicEventV1
	b, err := PreviewProjectTopicReviewV1(r, topic, member, previous, source.Candidate, source.Evidence)
	h := source.HumanReview
	if err != nil || h.BindingDigest != b.Digest || h.ActorID != r.OwnerID || !projectTopicDigestV1(h.DecisionRef) ||
		h.At.IsZero() || h.At.Location() != time.UTC || h.At.Before(source.Evidence.CheckedAt) || !h.At.Before(source.Candidate.ExpiresAt) {
		return zero, ErrProjectTopicV1
	}
	switch h.Action {
	case ActionConfirmed:
		if source.Evidence.Unresolved != 0 {
			return zero, ErrProjectTopicV1
		}
	case ActionRejected:
	default:
		return zero, ErrProjectTopicV1
	}
	e := ProjectTopicEventV1{Binding: b, Review: h, Seq: previous.Seq + 1}
	e.Hash, err = canonicaljson.Fingerprint("yifold-project-topic-event-v1", e)
	if err != nil {
		return zero, ErrProjectTopicV1
	}
	return e, nil
}

// ReplayProjectTopicV1 逐项从独立原候选快照、证据核查、人工选择重建哈希；
// 缺失源、跨主题/主体、重复版本或旧代际都失败关闭。跨成员变更的历史迁移
// 需要单独的注册事实及授权，不能借当前快照自动重写历史。
func ReplayProjectTopicV1(r ProjectRegistrationV1, topic, principal string, events []ProjectTopicEventV1, sources []ProjectTopicSourceV1) (ProjectTopicProjectionV1, error) {
	var zero, p ProjectTopicProjectionV1
	if r.Validate() != nil || principal != r.OwnerID || !projectTopicIDInProjectV1(topic, r.ProjectID) || len(events) != len(sources) || len(events) > ProjectTopicMaxVersionsV1 {
		return zero, ErrProjectTopicV1
	}
	seenCandidates, seenReviews := map[string]bool{}, map[string]bool{}
	var confirmedContent string
	var lastAt time.Time
	for i, event := range events {
		source := sources[i]
		expected, err := projectTopicEventV1(r, topic, event.Binding.Member, p.Head, source)
		if err != nil || event != expected || seenCandidates[event.Binding.CandidateID] || seenReviews[event.Review.DecisionRef] ||
			source.Candidate.Supersedes != p.LastRecordedConfirmation || (!lastAt.IsZero() && !event.Review.At.After(lastAt)) {
			return zero, ErrProjectTopicV1
		}
		seenCandidates[event.Binding.CandidateID] = true
		seenReviews[event.Review.DecisionRef] = true
		if event.Review.Action == ActionConfirmed {
			if event.Binding.ContentDigest == confirmedContent {
				return zero, ErrProjectTopicV1
			}
			p.LastRecordedConfirmation = event.Binding.CandidateID
			confirmedContent = event.Binding.ContentDigest
		}
		p.Head = ProjectTopicHeadV1{Seq: event.Seq, Hash: event.Hash}
		lastAt = event.Review.At
	}
	return p, nil
}

// AppendProjectTopicV1 是纯 CAS 候选投影，不写入或锁定外部存储；调用者必须
// 在真实事务中独立确认预期头、注册代际及三项原始事实，才可保存候选历史。
func AppendProjectTopicV1(r ProjectRegistrationV1, topic, principal string, events []ProjectTopicEventV1, sources []ProjectTopicSourceV1, expected ProjectTopicHeadV1, member ProjectMemberV1, source ProjectTopicSourceV1) (ProjectTopicEventV1, ProjectTopicProjectionV1, error) {
	var zero ProjectTopicEventV1
	var empty ProjectTopicProjectionV1
	p, err := ReplayProjectTopicV1(r, topic, principal, events, sources)
	if err != nil || p.Head != expected || len(events) >= ProjectTopicMaxVersionsV1 {
		return zero, empty, ErrProjectTopicV1
	}
	e, err := projectTopicEventV1(r, topic, member, expected, source)
	if err != nil {
		return zero, empty, err
	}
	allEvents := append(append([]ProjectTopicEventV1{}, events...), e)
	allSources := append(append([]ProjectTopicSourceV1{}, sources...), source)
	p, err = ReplayProjectTopicV1(r, topic, principal, allEvents, allSources)
	if err != nil {
		return zero, empty, err
	}
	return e, p, nil
}
