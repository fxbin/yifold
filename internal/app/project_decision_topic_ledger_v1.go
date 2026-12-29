package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

const projectTopicReceiptLimitV1 = 16 << 10

// 仅宿主内部的独立身份见证。不能从模型输出、主题历史或本地收据推导。
// 正式入口尚须由原登记/身份事实源在其权限边界持有并提供证明。
type projectTopicScopeProofV1 struct {
	Registration decision.ProjectRegistrationV1
	Principal    string
	Member       decision.ProjectMemberV1
	OriginDigest string
}

// 每次都从独立的现行宿主登记和原记录、证据核验及人工入口冷读。
// 当前只有私有适配器和合成注入测试，不提供面向模型、CLI 或用户的认证入口。
type projectTopicScopeLoaderV1 func(context.Context) (projectTopicScopeProofV1, error)
type projectTopicSourceLoaderV1 func(context.Context, decision.ProjectTopicReviewBindingV1, decision.ProjectTopicHumanReviewV1) (decision.ProjectTopicSourceV1, error)

type projectTopicRegistrationReceiptV1 struct {
	Version      int                            `json:"version"`
	OriginDigest string                         `json:"origin_digest"`
	LockDigest   string                         `json:"lock_digest"`
	Registration decision.ProjectRegistrationV1 `json:"registration"`
}

type projectTopicPrivateOriginV1 struct {
	path, digest string
	root         *os.Root
	info         os.FileInfo
}

// 现存专属本机私有根由宿主明确选择；不创建目录、权限或项目成员关系。
func openProjectTopicOriginV1(path string) (projectTopicPrivateOriginV1, error) {
	var zero projectTopicPrivateOriginV1
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return zero, decision.ErrProjectTopicV1
	}
	canonical, info, err := hostctrl.ResolveDirectory(path)
	if err != nil || canonical != path || info.Mode().Perm() != 0700 {
		return zero, decision.ErrProjectTopicV1
	}
	physical, err := builderParallelPhysicalIdentityV1(info)
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	digest, err := canonicaljson.Fingerprint("yifold-project-topic-private-origin-v1", struct{ Path, Physical string }{path, physical})
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	origin := projectTopicPrivateOriginV1{path: path, digest: digest, root: root, info: info}
	if err := origin.verify(); err != nil {
		_ = root.Close()
		return zero, err
	}
	return origin, nil
}
func (o projectTopicPrivateOriginV1) verify() error {
	if o.root == nil || o.info == nil {
		return decision.ErrProjectTopicV1
	}
	canonical, current, err := hostctrl.ResolveDirectory(o.path)
	if err != nil || canonical != o.path || current.Mode().Perm() != 0700 || !os.SameFile(o.info, current) {
		return decision.ErrProjectTopicV1
	}
	opened, err := o.root.Stat(".")
	if err != nil || opened.Mode().Perm() != 0700 || !os.SameFile(current, opened) {
		return decision.ErrProjectTopicV1
	}
	physical, err := builderParallelPhysicalIdentityV1(current)
	if err != nil {
		return decision.ErrProjectTopicV1
	}
	digest, err := canonicaljson.Fingerprint("yifold-project-topic-private-origin-v1", struct{ Path, Physical string }{o.path, physical})
	if err != nil || digest != o.digest {
		return decision.ErrProjectTopicV1
	}
	return nil
}

func loadProjectTopicScopeV1(ctx context.Context, o projectTopicPrivateOriginV1, load projectTopicScopeLoaderV1) (projectTopicScopeProofV1, error) {
	var zero projectTopicScopeProofV1
	if ctx == nil || ctx.Err() != nil || load == nil || o.verify() != nil {
		return zero, decision.ErrProjectTopicV1
	}
	proof, err := load(ctx)
	if err != nil || proof.Registration.Validate() != nil || proof.Principal != proof.Registration.OwnerID || proof.OriginDigest != o.digest || !contract.ValidEvidenceDigest(proof.OriginDigest) {
		return zero, decision.ErrProjectTopicV1
	}
	found := false
	for _, m := range proof.Registration.Members {
		if m == proof.Member {
			found = true
		}
	}
	if !found {
		return zero, decision.ErrProjectTopicV1
	}
	proof.Registration.Members = append([]decision.ProjectMemberV1{}, proof.Registration.Members...)
	return proof, nil
}
func recheckProjectTopicScopeV1(ctx context.Context, o projectTopicPrivateOriginV1, load projectTopicScopeLoaderV1, expected projectTopicScopeProofV1) error {
	now, err := loadProjectTopicScopeV1(ctx, o, load)
	if err != nil || !reflect.DeepEqual(now, expected) {
		return decision.ErrProjectTopicV1
	}
	return nil
}

func projectTopicRegistrationNameV1(r decision.ProjectRegistrationV1) string {
	return "project-topic-registration-" + r.ProjectID + ".v1"
}
func projectTopicLockNameV1(r decision.ProjectRegistrationV1) string {
	return "project-topic-lock-" + r.ProjectID + ".v1"
}
func projectTopicEventNameV1(topic string, seq uint64) string {
	return fmt.Sprintf("project-topic-event-%s-%03d.v1", topic, seq)
}

type projectTopicLedgerLeaseV1 struct {
	held         *lock.Lock
	name, digest string
	info         os.FileInfo
}

func projectTopicLockFingerprintV1(o projectTopicPrivateOriginV1, name string, info os.FileInfo) (string, error) {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != 0 {
		return "", decision.ErrProjectTopicV1
	}
	pathHash, physical, err := hostctrl.SupervisorWitnessConfigIdentity(filepath.Join(o.path, name), info)
	if err != nil || physical == "" {
		return "", decision.ErrProjectTopicV1
	}
	return canonicaljson.Fingerprint("yifold-project-topic-lock-v1", struct{ Path, Physical string }{pathHash, physical})
}
func acquireProjectTopicLedgerV1(o projectTopicPrivateOriginV1, p projectTopicScopeProofV1) (projectTopicLedgerLeaseV1, error) {
	var zero projectTopicLedgerLeaseV1
	if o.verify() != nil {
		return zero, decision.ErrProjectTopicV1
	}
	name := projectTopicLockNameV1(p.Registration)
	info, err := o.root.Lstat(name)
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	digest, err := projectTopicLockFingerprintV1(o, name, info)
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	held, err := lock.AcquireExistingPinned(filepath.Join(o.path, name), info)
	if err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	lease := projectTopicLedgerLeaseV1{held: held, name: name, digest: digest, info: info}
	if lease.verify(o) != nil {
		_ = held.Release()
		return zero, decision.ErrProjectTopicV1
	}
	return lease, nil
}
func (l projectTopicLedgerLeaseV1) verify(o projectTopicPrivateOriginV1) error {
	if l.held == nil || o.verify() != nil {
		return decision.ErrProjectTopicV1
	}
	current, err := o.root.Lstat(l.name)
	if err != nil || !os.SameFile(l.info, current) {
		return decision.ErrProjectTopicV1
	}
	digest, err := projectTopicLockFingerprintV1(o, l.name, current)
	if err != nil || digest != l.digest {
		return decision.ErrProjectTopicV1
	}
	return nil
}
func projectTopicRegistrationRecordV1(p projectTopicScopeProofV1, lease projectTopicLedgerLeaseV1) projectTopicRegistrationReceiptV1 {
	return projectTopicRegistrationReceiptV1{Version: 1, OriginDigest: p.OriginDigest, LockDigest: lease.digest, Registration: p.Registration}
}

// Read only a private single-link receipt belonging to the local effective
// owner, with the topic-specific bound enforced before and during I/O.
func projectTopicReceiptIdentityV1(o projectTopicPrivateOriginV1, name string, info os.FileInfo) (string, error) {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() <= 0 || info.Size() > projectTopicReceiptLimitV1 || filepath.Base(name) != name {
		return "", decision.ErrProjectTopicV1
	}
	_, physical, err := hostctrl.SupervisorWitnessConfigIdentity(filepath.Join(o.path, name), info)
	if err != nil || physical == "" {
		return "", decision.ErrProjectTopicV1
	}
	return physical, nil
}

func readProjectTopicPrivateRawV1(o projectTopicPrivateOriginV1, name string) ([]byte, os.FileInfo, error) {
	if o.verify() != nil {
		return nil, nil, decision.ErrProjectTopicV1
	}
	before, err := o.root.Lstat(name)
	if err != nil {
		return nil, nil, decision.ErrProjectTopicV1
	}
	identity, err := projectTopicReceiptIdentityV1(o, name, before)
	if err != nil {
		return nil, nil, err
	}
	raw, err := hostctrl.ReadReceipt(o.root, name, projectTopicReceiptLimitV1)
	if err != nil || int64(len(raw)) != before.Size() {
		return nil, nil, decision.ErrProjectTopicV1
	}
	after, err := o.root.Lstat(name)
	if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return nil, nil, decision.ErrProjectTopicV1
	}
	fresh, err := projectTopicReceiptIdentityV1(o, name, after)
	if err != nil || fresh != identity || o.verify() != nil {
		return nil, nil, decision.ErrProjectTopicV1
	}
	return raw, before, nil
}

func readProjectTopicPrivateReceiptV1[T any](o projectTopicPrivateOriginV1, name string) (T, []byte, os.FileInfo, error) {
	var zero, value T
	raw, info, err := readProjectTopicPrivateRawV1(o, name)
	if err != nil || json.Unmarshal(raw, &value) != nil {
		return zero, nil, nil, decision.ErrProjectTopicV1
	}
	canonical, err := canonicaljson.Marshal(value)
	if err != nil || !bytes.Equal(raw, canonical) {
		return zero, nil, nil, decision.ErrProjectTopicV1
	}
	return value, raw, info, nil
}

func verifyProjectTopicReceiptPinV1(o projectTopicPrivateOriginV1, pin goalSequenceFilePinV2) error {
	raw, info, err := readProjectTopicPrivateRawV1(o, pin.Name)
	if err != nil || pin.Info == nil || !os.SameFile(info, pin.Info) || !bytes.Equal(raw, pin.Raw) {
		return decision.ErrProjectTopicV1
	}
	return nil
}

// Reject untrusted locator fields before invoking any independent source
// loader. Shape checks are not evidence or human authentication.
func projectTopicSourceShapeV1(p projectTopicScopeProofV1, topic string, previous decision.ProjectTopicHeadV1, b decision.ProjectTopicReviewBindingV1, h decision.ProjectTopicHumanReviewV1) bool {
	if b.Version != decision.ProjectTopicSchemaV1 || b.ProjectID != p.Registration.ProjectID || b.TopicID != topic ||
		b.MembershipGeneration != p.Registration.Generation || b.MembershipDigest != p.Registration.MembershipDigest ||
		b.Previous != previous || previous.Seq >= decision.ProjectTopicMaxVersionsV1 ||
		(previous.Seq == 0 && previous.Hash != "") || (previous.Seq != 0 && !contract.ValidEvidenceDigest(previous.Hash)) ||
		h.ActorID != p.Principal || h.ActorID != p.Registration.OwnerID || h.BindingDigest != b.Digest ||
		h.At.IsZero() || h.At.Location() != time.UTC || (h.Action != decision.ActionConfirmed && h.Action != decision.ActionRejected) {
		return false
	}
	member := false
	for _, m := range p.Registration.Members {
		if m == b.Member {
			member = true
			break
		}
	}
	candidate, ok := strings.CutPrefix(b.CandidateID, "dec_")
	if !member || !ok || !contract.ValidEvidenceDigest("sha256:"+candidate) {
		return false
	}
	for _, digest := range []string{b.ContentDigest, b.CandidateSnapshotDigest, b.EvidenceDigest, b.Digest, h.DecisionRef} {
		if !contract.ValidEvidenceDigest(digest) {
			return false
		}
	}
	want := b.Digest
	b.Digest = ""
	digest, err := canonicaljson.Fingerprint("yifold-project-topic-review-v1", b)
	return err == nil && digest == want
}

func projectTopicEventShapeV1(p projectTopicScopeProofV1, topic string, previous decision.ProjectTopicHeadV1, event decision.ProjectTopicEventV1) bool {
	if event.Seq != previous.Seq+1 || !contract.ValidEvidenceDigest(event.Hash) || !projectTopicSourceShapeV1(p, topic, previous, event.Binding, event.Review) {
		return false
	}
	want := event.Hash
	event.Hash = ""
	digest, err := canonicaljson.Fingerprint("yifold-project-topic-event-v1", event)
	return err == nil && digest == want
}

func readProjectTopicRegistrationV1(o projectTopicPrivateOriginV1, p projectTopicScopeProofV1, lease projectTopicLedgerLeaseV1) (goalSequenceFilePinV2, error) {
	var zero goalSequenceFilePinV2
	if lease.verify(o) != nil {
		return zero, decision.ErrProjectTopicV1
	}
	name := projectTopicRegistrationNameV1(p.Registration)
	got, raw, info, err := readProjectTopicPrivateReceiptV1[projectTopicRegistrationReceiptV1](o, name)
	if err != nil || len(raw) > projectTopicReceiptLimitV1 || !reflect.DeepEqual(got, projectTopicRegistrationRecordV1(p, lease)) {
		return zero, decision.ErrProjectTopicV1
	}
	return goalSequenceFilePinV2{Name: name, Raw: raw, Info: info}, nil
}

// 显式初始化一次原登记快照及专属固定空锁；既有/未知回执不覆写或补造。
// 成员变化须另建真实的代际授权与迁移合同；此处不接受自动跨代复用。
func initializeProjectTopicLedgerV1(ctx context.Context, o projectTopicPrivateOriginV1, load projectTopicScopeLoaderV1) error {
	p, err := loadProjectTopicScopeV1(ctx, o, load)
	if err != nil {
		return err
	}
	if _, err := o.root.Lstat(projectTopicRegistrationNameV1(p.Registration)); !errors.Is(err, os.ErrNotExist) {
		return decision.ErrProjectTopicV1
	}
	if recheckProjectTopicScopeV1(ctx, o, load, p) != nil {
		return decision.ErrProjectTopicV1
	}
	if err := writeResidentReceipt(o.root, projectTopicLockNameV1(p.Registration), nil); err != nil {
		return decision.ErrProjectTopicV1
	}
	lease, err := acquireProjectTopicLedgerV1(o, p)
	if err != nil {
		return err
	}
	defer lease.held.Release()
	raw, err := canonicaljson.Marshal(projectTopicRegistrationRecordV1(p, lease))
	if err != nil || len(raw) > projectTopicReceiptLimitV1 || recheckProjectTopicScopeV1(ctx, o, load, p) != nil || lease.verify(o) != nil {
		return decision.ErrProjectTopicV1
	}
	if err := writeResidentReceipt(o.root, projectTopicRegistrationNameV1(p.Registration), raw); err != nil {
		return decision.ErrProjectTopicV1
	}
	pin, err := readProjectTopicRegistrationV1(o, p, lease)
	if err != nil || verifyProjectTopicReceiptPinV1(o, pin) != nil || recheckProjectTopicScopeV1(ctx, o, load, p) != nil || lease.verify(o) != nil {
		return decision.ErrProjectTopicV1
	}
	return nil
}

type projectTopicLedgerReadV1 struct {
	events     []decision.ProjectTopicEventV1
	sources    []decision.ProjectTopicSourceV1
	projection decision.ProjectTopicProjectionV1
	pins       []goalSequenceFilePinV2
}

// 从只读选中主题读取有界连续版本；遇到缺口、溢出或半写收据时失败关闭。
func readProjectTopicLedgerFactsV1(ctx context.Context, o projectTopicPrivateOriginV1, p projectTopicScopeProofV1, topic string, lease projectTopicLedgerLeaseV1, source projectTopicSourceLoaderV1) (projectTopicLedgerReadV1, error) {
	var zero, out projectTopicLedgerReadV1
	if ctx == nil || ctx.Err() != nil || source == nil {
		return zero, decision.ErrProjectTopicV1
	}
	if _, err := decision.ReplayProjectTopicV1(p.Registration, topic, p.Principal, nil, nil); err != nil {
		return zero, decision.ErrProjectTopicV1
	}
	registration, err := readProjectTopicRegistrationV1(o, p, lease)
	if err != nil {
		return zero, err
	}
	out.pins = append(out.pins, registration)
	gap := false
	var previous decision.ProjectTopicHeadV1
	for seq := uint64(1); seq <= decision.ProjectTopicMaxVersionsV1+1; seq++ {
		if ctx.Err() != nil {
			return zero, decision.ErrProjectTopicV1
		}
		name := projectTopicEventNameV1(topic, seq)
		if _, err := o.root.Lstat(name); errors.Is(err, os.ErrNotExist) {
			gap = true
			continue
		} else if err != nil || gap || seq > decision.ProjectTopicMaxVersionsV1 {
			return zero, decision.ErrProjectTopicV1
		}
		event, raw, info, err := readProjectTopicPrivateReceiptV1[decision.ProjectTopicEventV1](o, name)
		if err != nil || event.Seq != seq || !projectTopicEventShapeV1(p, topic, previous, event) {
			return zero, decision.ErrProjectTopicV1
		}
		original, err := source(ctx, event.Binding, event.Review)
		if err != nil {
			return zero, decision.ErrProjectTopicV1
		}
		out.events = append(out.events, event)
		out.sources = append(out.sources, original)
		out.pins = append(out.pins, goalSequenceFilePinV2{Name: name, Raw: raw, Info: info})
		previous = decision.ProjectTopicHeadV1{Seq: event.Seq, Hash: event.Hash}
	}
	out.projection, err = decision.ReplayProjectTopicV1(p.Registration, topic, p.Principal, out.events, out.sources)
	if err != nil || verifyProjectTopicLedgerPinsV1(o, topic, lease, out) != nil {
		return zero, decision.ErrProjectTopicV1
	}
	return out, nil
}

func verifyProjectTopicLedgerPinsV1(o projectTopicPrivateOriginV1, topic string, lease projectTopicLedgerLeaseV1, r projectTopicLedgerReadV1) error {
	if lease.verify(o) != nil {
		return decision.ErrProjectTopicV1
	}
	for _, pin := range r.pins {
		if verifyProjectTopicReceiptPinV1(o, pin) != nil {
			return decision.ErrProjectTopicV1
		}
	}
	// 再查空槽，读取期间有另一个 CAS 或新的缺口不得把旧前缀当作现行头。
	for seq := r.projection.Head.Seq + 1; seq <= decision.ProjectTopicMaxVersionsV1+1; seq++ {
		if _, err := o.root.Lstat(projectTopicEventNameV1(topic, seq)); !errors.Is(err, os.ErrNotExist) {
			return decision.ErrProjectTopicV1
		}
	}
	return nil
}

// 只读回放指定项目主题；返回历史引用而非现行活跃 Decision Ledger 权威。
func readProjectTopicLedgerV1(ctx context.Context, o projectTopicPrivateOriginV1, topic string, expected decision.ProjectTopicHeadV1, scope projectTopicScopeLoaderV1, source projectTopicSourceLoaderV1) (decision.ProjectTopicProjectionV1, error) {
	var zero decision.ProjectTopicProjectionV1
	p, err := loadProjectTopicScopeV1(ctx, o, scope)
	if err != nil {
		return zero, err
	}
	lease, err := acquireProjectTopicLedgerV1(o, p)
	if err != nil {
		return zero, err
	}
	defer lease.held.Release()
	r, err := readProjectTopicLedgerFactsV1(ctx, o, p, topic, lease, source)
	if err != nil || r.projection.Head != expected || recheckProjectTopicScopeV1(ctx, o, scope, p) != nil || verifyProjectTopicLedgerPinsV1(o, topic, lease, r) != nil {
		return zero, decision.ErrProjectTopicV1
	}
	return r.projection, nil
}

// 从精确已审阅的 binding/review 重新定位独立事实并尝试一次原槽 CAS。
// O_EXCL 的成功即历史记录，不创建或确认 DecisionRecord；写入不明不得删除或自动重试。
func appendProjectTopicLedgerV1(ctx context.Context, o projectTopicPrivateOriginV1, topic string, expected decision.ProjectTopicHeadV1, binding decision.ProjectTopicReviewBindingV1, review decision.ProjectTopicHumanReviewV1, scope projectTopicScopeLoaderV1, source projectTopicSourceLoaderV1) (decision.ProjectTopicEventV1, decision.ProjectTopicProjectionV1, error) {
	var zero decision.ProjectTopicEventV1
	var empty decision.ProjectTopicProjectionV1
	p, err := loadProjectTopicScopeV1(ctx, o, scope)
	if err != nil {
		return zero, empty, err
	}
	if source == nil || binding.Member != p.Member || !projectTopicSourceShapeV1(p, topic, expected, binding, review) {
		return zero, empty, decision.ErrProjectTopicV1
	}
	lease, err := acquireProjectTopicLedgerV1(o, p)
	if err != nil {
		return zero, empty, err
	}
	defer lease.held.Release()
	r, err := readProjectTopicLedgerFactsV1(ctx, o, p, topic, lease, source)
	if err != nil || r.projection.Head != expected {
		return zero, empty, decision.ErrProjectTopicV1
	}
	original, err := source(ctx, binding, review)
	if err != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	event, projection, err := decision.AppendProjectTopicV1(p.Registration, topic, p.Principal, r.events, r.sources, expected, p.Member, original)
	if err != nil || event.Binding != binding || event.Review != review {
		return zero, empty, decision.ErrProjectTopicV1
	}
	// 追加前再次重读所有原事实，防止候选、证据、人工选择或登记代际漂移。
	fresh, err := readProjectTopicLedgerFactsV1(ctx, o, p, topic, lease, source)
	if err != nil || fresh.projection != r.projection {
		return zero, empty, decision.ErrProjectTopicV1
	}
	original, err = source(ctx, binding, review)
	if err != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	again, next, err := decision.AppendProjectTopicV1(p.Registration, topic, p.Principal, fresh.events, fresh.sources, expected, p.Member, original)
	if err != nil || again != event || next != projection || recheckProjectTopicScopeV1(ctx, o, scope, p) != nil || verifyProjectTopicLedgerPinsV1(o, topic, lease, fresh) != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	raw, err := canonicaljson.Marshal(event)
	if err != nil || len(raw) > projectTopicReceiptLimitV1 {
		return zero, empty, decision.ErrProjectTopicV1
	}
	name := projectTopicEventNameV1(topic, event.Seq)
	if err := writeResidentReceipt(o.root, name, raw); err != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	saved, body, info, err := readProjectTopicPrivateReceiptV1[decision.ProjectTopicEventV1](o, name)
	if err != nil || saved != event || !bytes.Equal(body, raw) || recheckProjectTopicScopeV1(ctx, o, scope, p) != nil || lease.verify(o) != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	// The slot is consumed. Repeat the entire original-source replay under the
	// same lock and require the exact committed head, not merely local new bytes.
	post, err := readProjectTopicLedgerFactsV1(ctx, o, p, topic, lease, source)
	if err != nil || post.projection != projection || len(post.events) != len(fresh.events)+1 ||
		post.events[len(post.events)-1] != event || recheckProjectTopicScopeV1(ctx, o, scope, p) != nil ||
		verifyProjectTopicLedgerPinsV1(o, topic, lease, post) != nil ||
		verifyProjectTopicReceiptPinV1(o, goalSequenceFilePinV2{Name: name, Raw: body, Info: info}) != nil {
		return zero, empty, decision.ErrProjectTopicV1
	}
	for _, prior := range fresh.pins {
		if verifyProjectTopicReceiptPinV1(o, prior) != nil {
			return zero, empty, decision.ErrProjectTopicV1
		}
	}
	return event, projection, nil
}
