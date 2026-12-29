package tools

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var ErrScopedPatchRejectedV1 = errors.New("scoped patch original physical precondition unavailable")
var ErrScopedPatchUnconfirmedV1 = errors.New("scoped patch publication unconfirmed; preserve exact original state for reconciliation")

// ScopedPatchMetadataV1 binds the exact pin to one reviewed operation; no file
// contents or permission are exposed by the read-only preparation.
type ScopedPatchMetadataV1 struct {
	Path, Mode, BeforeHash, AfterHash, ArgumentsDigest, BindingDigest string
	PatchBytes                                                        uint64
}

// ScopedPatchRetiredV1 is private reconciliation metadata for a verified update.
// No cleanup authority is conveyed; the original inode remains on disk until a
// future durable successful-operation gate separately authorizes exact removal.
type ScopedPatchRetiredV1 struct {
	Name, IdentityDigest, SHA256 string
	Mode                         uint32
	Bytes                        uint64
	OwnerUID, GroupGID           uint32
	MetadataDigest               string
}

// ScopedPatchPublishedObjectV1 describes a physically observed single-link
// regular object on the native successful update path, not a cleanup grant.
// IdentityDigest is the supported live device/inode identity witness, not
// evidence of stable generation across deletion/reuse or cold restarts.
type ScopedPatchPublishedObjectV1 struct {
	IdentityDigest, SHA256, MetadataDigest string
	Bytes                                  uint64
	Mode, OwnerUID, GroupGID               uint32
}

// ScopedPatchPublishedUpdateV1 is a closed historical physical observation
// created only after successful exchange and independent literal readback.
// PublishedAt is the local observation completion timestamp (an upper bound
// on the swap instant). No absolute path, file contents or permission is
// carried. The original remains retained_unresolved, and no cleanup authority
// or current-state inference follows from a copy of this receipt.
type ScopedPatchPublishedUpdateV1 struct {
	Version                                         uint32
	Disposition                                     string
	PatchPath, PatchMode, RetainedName              string
	ExecutionArgumentsDigest, PhysicalBindingDigest string
	PhysicalRootDigest, ParentIdentityDigest        string
	Before, After                                   ScopedPatchPublishedObjectV1
	PublishedAt                                     time.Time
}

type scopedPatchFileIdentityV1 struct {
	UID, GID  uint32
	AuxDigest string
}

type scopedPatchDirV1 struct {
	root         *os.Root
	info         os.FileInfo
	name         string
	fileIdentity scopedPatchFileIdentityV1
}

// ScopedPatchTargetV1 owns literal directory descriptors and the original
// regular file descriptor. It grants no permission and is not registered as a
// model tool. A trusted caller must retain its original live workspace lease
// and revalidate the consumed grant in PublishScopedPatchV1's final callback.
// Cooperating owner only: same-UID hostile directory ABA cannot be prevented by
// advisory locks; post-publication identity mismatch is reported unconfirmed.
type ScopedPatchTargetV1 struct {
	self                  *ScopedPatchTargetV1
	used, closed          atomic.Bool
	workspace             Workspace
	expectedRoot, lockPin os.FileInfo
	lease                 *lock.Lock
	lockPath              string
	dirs                  []scopedPatchDirV1
	parent                *os.Root
	original              *os.File
	originalInfo          os.FileInfo
	fileIdentity          scopedPatchFileIdentityV1
	leaf                  string
	plan                  PatchPlan
	mode                  os.FileMode
	metadata              ScopedPatchMetadataV1
	retired               *ScopedPatchRetiredV1
	publishedUpdate       atomic.Pointer[ScopedPatchPublishedUpdateV1]
}

func scopedPatchLiteralV1(root *os.Root, name string) (exists bool, ok bool) {
	dir, e := root.Open(".")
	if e != nil {
		return false, false
	}
	entries, re := dir.ReadDir(4097)
	ce := dir.Close()
	if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(entries) > 4096 {
		return false, false
	}
	for _, v := range entries {
		if strings.EqualFold(v.Name(), name) {
			if exists || v.Name() != name {
				return false, false
			}
			exists = true
		}
	}
	return exists, true
}
func scopedPatchDirIdentityV1(root *os.Root, expected os.FileInfo) (scopedPatchFileIdentityV1, bool) {
	d, e := root.Open(".")
	if e != nil {
		return scopedPatchFileIdentityV1{}, false
	}
	info, e := d.Stat()
	id, meta := scopedPatchPlainMetadataV1(d, false)
	ce := d.Close()
	return id, e == nil && ce == nil && meta && reviewedManualGitManagedDirSafe(info) && os.SameFile(expected, info) && info.Mode() == expected.Mode()
}
func scopedPatchSafeDirV1(d scopedPatchDirV1) bool {
	id, ok := scopedPatchDirIdentityV1(d.root, d.info)
	return ok && id == d.fileIdentity
}
func scopedPatchStableFileV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.Mode().IsRegular() && b.Mode().IsRegular() && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime()) && stageTargetSingleLink(a) && stageTargetSingleLink(b) && a.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 && a.Mode().Perm()&022 == 0
}
func scopedPatchReadV1(f *os.File, limit uint64) ([]byte, error) {
	if limit > contract.ScopedPermissionMaxPatchBytesV1 {
		return nil, ErrScopedPatchRejectedV1
	}
	if _, e := f.Seek(0, io.SeekStart); e != nil {
		return nil, e
	}
	raw, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil || uint64(len(raw)) > limit {
		return nil, ErrScopedPatchRejectedV1
	}
	return raw, nil
}

// Bound every intermediate replacement before allocating it; use the existing
// exact replacement implementation, not a new patch-language interpretation.
func scopedPatchApplyBoundedV1(before []byte, replacements []Replacement, budget uint64) ([]byte, error) {
	if uint64(len(before)) > budget {
		return nil, ErrScopedPatchRejectedV1
	}
	limit := int64(budget - uint64(len(before)))
	current := before
	for _, r := range replacements {
		count := strings.Count(string(current), r.Old)
		want := r.Occurrence
		if want == 0 {
			want = 1
		}
		if r.Old == "" || want < 1 || count != want {
			return nil, ErrScopedPatchRejectedV1
		}
		size := int64(len(current)) + int64(count)*(int64(len(r.New))-int64(len(r.Old)))
		if size < 0 || size > limit {
			return nil, ErrScopedPatchRejectedV1
		}
		next, e := applyReplacements(current, []Replacement{r})
		if e != nil || int64(len(next)) != size {
			return nil, ErrScopedPatchRejectedV1
		}
		current = next
	}
	return current, nil
}
func scopedPatchExactKeysV1(raw []byte, required, optional []string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for _, k := range required {
		if v, ok := fields[k]; !ok || bytes.Equal(v, []byte("null")) {
			return false
		}
	}
	for k, v := range fields {
		if bytes.Equal(v, []byte("null")) {
			return false
		}
		found := false
		for _, n := range required {
			if k == n {
				found = true
			}
		}
		for _, n := range optional {
			if k == n {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func parseScopedPatchV1(raw json.RawMessage) (PatchArguments, error) {
	var q PatchArguments
	if len(raw) == 0 || len(raw) > 1<<20 {
		return q, ErrScopedPatchRejectedV1
	}
	n, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil || decodeArguments(n, &q) != nil || !contract.ValidScopedPermissionPathV1(q.Path) || !utf8.ValidString(q.Path) || strings.IndexFunc(q.Path, func(r rune) bool { return unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control) }) >= 0 {
		return q, ErrScopedPatchRejectedV1
	}
	scrub, e := canonicaljson.NormalizeObjectMembers(contract.RedactJSON(n))
	if e != nil || !bytes.Equal(n, scrub) {
		return q, ErrScopedPatchRejectedV1
	}
	common := []string{"path", "mode", "expected_sha256"}
	switch q.Mode {
	case "create":
		if q.ExpectedSHA256 != "absent" || q.Content == nil || !scopedPatchExactKeysV1(n, append(common, "content"), nil) {
			return q, ErrScopedPatchRejectedV1
		}
	case "update":
		if !contract.ValidEvidenceDigest(q.ExpectedSHA256) || len(q.Replacements) == 0 || !scopedPatchExactKeysV1(n, append(common, "replacements"), nil) {
			return q, ErrScopedPatchRejectedV1
		}
		var p struct {
			Replacements []json.RawMessage `json:"replacements"`
		}
		if json.Unmarshal(n, &p) != nil {
			return q, ErrScopedPatchRejectedV1
		}
		for _, r := range p.Replacements {
			if !scopedPatchExactKeysV1(r, []string{"old", "new"}, []string{"occurrence"}) {
				return q, ErrScopedPatchRejectedV1
			}
		}
	default:
		return q, ErrScopedPatchRejectedV1
	}
	return q, nil
}

func (t *ScopedPatchTargetV1) leaseCurrent() bool {
	return t != nil && t.self == t && !t.closed.Load() && t.lease != nil && scopedPatchLeaseCurrentV1(t.lease, t.lockPath, t.lockPin)
}
func (t *ScopedPatchTargetV1) parentsCurrent() bool {
	if !t.leaseCurrent() || len(t.dirs) == 0 || t.parent == nil || t.workspace.Ignore(filepath.FromSlash(t.plan.Path)) || contract.GuardWorkspaceWrite(t.workspace.Root, "apply_patch") != nil {
		return false
	}
	canonical, e := filepath.EvalSymlinks(t.workspace.Root)
	info, e2 := os.Lstat(t.workspace.Root)
	if e != nil || e2 != nil || canonical != t.workspace.Root || !os.SameFile(info, t.expectedRoot) || info.Mode() != t.expectedRoot.Mode() || !scopedPatchSafeDirV1(t.dirs[0]) {
		return false
	}
	for i := 1; i < len(t.dirs); i++ {
		d := t.dirs[i]
		prev := t.dirs[i-1].root
		exists, ok := scopedPatchLiteralV1(prev, d.name)
		l, e := prev.Lstat(d.name)
		if !exists || !ok || e != nil || !l.IsDir() || !os.SameFile(l, d.info) || l.Mode() != d.info.Mode() || !scopedPatchSafeDirV1(d) {
			return false
		}
	}
	return t.leaseCurrent()
}
func (t *ScopedPatchTargetV1) currentOriginal() bool {
	if !t.parentsCurrent() {
		return false
	}
	exists, ok := scopedPatchLiteralV1(t.parent, t.leaf)
	info, e := t.parent.Lstat(t.leaf)
	if !ok {
		return false
	}
	if t.plan.Mode == "create" {
		return !exists && errors.Is(e, os.ErrNotExist) && t.parentsCurrent()
	}
	if e != nil || !exists || t.original == nil || !scopedPatchStableFileV1(t.originalInfo, info) {
		return false
	}
	fd, e := t.original.Stat()
	id, meta := scopedPatchPlainMetadataV1(t.original, true)
	if e != nil || !meta || id != t.fileIdentity || !scopedPatchStableFileV1(t.originalInfo, fd) {
		return false
	}
	body, e := scopedPatchReadV1(t.original, uint64(len(t.plan.Before)))
	after, ae := t.original.Stat()
	newID, newMeta := scopedPatchPlainMetadataV1(t.original, true)
	leaf, le := t.parent.Lstat(t.leaf)
	exists, ok = scopedPatchLiteralV1(t.parent, t.leaf)
	return e == nil && ae == nil && le == nil && newMeta && newID == t.fileIdentity && ok && exists && bytes.Equal(body, t.plan.Before) && scopedPatchStableFileV1(t.originalInfo, after) && scopedPatchStableFileV1(t.originalInfo, leaf) && t.parentsCurrent()
}

// PrepareScopedPatchV1 performs a strictly read-only prepublication pin. The
// external original workspace lock must already be held; it is never acquired
// or released by this helper. Parent directories must already exist.
func PrepareScopedPatchV1(ctx context.Context, workspace Workspace, expectedRoot os.FileInfo, lease *lock.Lock, lockPath string, lockPin os.FileInfo, raw json.RawMessage, maxBytes uint64) (out *ScopedPatchTargetV1, err error) {
	q, e := parseScopedPatchV1(raw)
	if ctx == nil || ctx.Err() != nil || e != nil || !scopedPatchPlatformSupportedV1() || expectedRoot == nil || !expectedRoot.IsDir() || lease == nil || !scopedPatchLeaseCurrentV1(lease, lockPath, lockPin) || maxBytes == 0 || maxBytes > contract.ScopedPermissionMaxPatchBytesV1 || workspace.Ignore(filepath.FromSlash(q.Path)) || contract.GuardWorkspaceWrite(workspace.Root, "apply_patch") != nil {
		return nil, ErrScopedPatchRejectedV1
	}
	resolved, relative, e := workspace.Resolve(q.Path)
	if e != nil || relative != q.Path || resolved != filepath.Join(workspace.Root, filepath.FromSlash(q.Path)) {
		return nil, ErrScopedPatchRejectedV1
	}
	root, e := os.OpenRoot(workspace.Root)
	if e != nil {
		return nil, ErrScopedPatchRejectedV1
	}
	t := &ScopedPatchTargetV1{workspace: workspace, expectedRoot: expectedRoot, lease: lease, lockPath: lockPath, lockPin: lockPin, dirs: []scopedPatchDirV1{{root: root, info: expectedRoot}}, parent: root, leaf: filepath.Base(q.Path), mode: 0600, plan: PatchPlan{Path: q.Path, Mode: q.Mode, BeforeHash: "absent"}}
	t.self = t
	defer func() {
		if out == nil {
			_ = t.Close()
		}
	}()
	rootID, rootOK := scopedPatchDirIdentityV1(root, expectedRoot)
	if !rootOK {
		return nil, ErrScopedPatchRejectedV1
	}
	t.dirs[0].fileIdentity = rootID
	parts := strings.Split(q.Path, "/")
	for _, name := range parts[:len(parts)-1] {
		exists, ok := scopedPatchLiteralV1(t.parent, name)
		info, e := t.parent.Lstat(name)
		if !exists || !ok || e != nil || !info.IsDir() || !reviewedManualGitManagedDirSafe(info) {
			return nil, ErrScopedPatchRejectedV1
		}
		child, e := t.parent.OpenRoot(name)
		if e != nil {
			return nil, ErrScopedPatchRejectedV1
		}
		t.dirs = append(t.dirs, scopedPatchDirV1{root: child, info: info, name: name})
		t.parent = child
		childID, ok := scopedPatchDirIdentityV1(child, info)
		if !ok {
			return nil, ErrScopedPatchRejectedV1
		}
		t.dirs[len(t.dirs)-1].fileIdentity = childID
	}
	if q.Mode == "create" {
		if !t.currentOriginal() {
			return nil, ErrScopedPatchRejectedV1
		}
		t.plan.After = []byte(*q.Content)
	} else {
		exists, ok := scopedPatchLiteralV1(t.parent, t.leaf)
		info, e := t.parent.Lstat(t.leaf)
		if e != nil || !exists || !ok || !scopedPatchStableFileV1(info, info) || info.Size() < 0 || uint64(info.Size()) > maxBytes {
			return nil, ErrScopedPatchRejectedV1
		}
		f, e := openStageObservationRegular(t.parent, t.leaf)
		if e != nil {
			return nil, ErrScopedPatchRejectedV1
		}
		t.original = f
		t.originalInfo = info
		fd, e := f.Stat()
		id, meta := scopedPatchPlainMetadataV1(f, true)
		if e != nil || !meta || !scopedPatchStableFileV1(info, fd) {
			return nil, ErrScopedPatchRejectedV1
		}
		t.fileIdentity = id
		t.mode = info.Mode().Perm()
		t.plan.Exists = true
		t.plan.Before, e = scopedPatchReadV1(f, maxBytes)
		if e != nil {
			return nil, ErrScopedPatchRejectedV1
		}
		t.plan.BeforeHash = sha256Reference(t.plan.Before)
		if t.plan.BeforeHash != q.ExpectedSHA256 || !t.currentOriginal() {
			return nil, ErrScopedPatchRejectedV1
		}
		t.plan.After, e = scopedPatchApplyBoundedV1(t.plan.Before, q.Replacements, maxBytes)
		if e != nil {
			return nil, e
		}
	}
	for _, b := range [][]byte{t.plan.Before, t.plan.After} {
		if !utf8.Valid(b) || bytes.ContainsRune(b, 0) || !bytes.Equal(contract.Redact(b), b) {
			return nil, ErrScopedPatchRejectedV1
		}
	}
	footprint := max(1, uint64(len(t.plan.Before))+uint64(len(t.plan.After)))
	if footprint > maxBytes || ctx.Err() != nil || !t.currentOriginal() {
		return nil, ErrScopedPatchRejectedV1
	}
	t.plan.AfterHash = sha256Reference(t.plan.After)
	infos := make([]os.FileInfo, 0, len(t.dirs)+2)
	dirs := make([]scopedPatchFileIdentityV1, 0, len(t.dirs))
	modes := make([]uint32, 0, len(t.dirs))
	for _, d := range t.dirs {
		infos = append(infos, d.info)
		dirs = append(dirs, d.fileIdentity)
		modes = append(modes, uint32(d.info.Mode()))
	}
	infos = append(infos, lockPin)
	if t.originalInfo != nil {
		infos = append(infos, t.originalInfo)
	}
	ident := stageTargetIdentityDigest(infos)
	if !contract.ValidEvidenceDigest(ident) {
		return nil, ErrScopedPatchRejectedV1
	}
	t.metadata = ScopedPatchMetadataV1{Path: q.Path, Mode: q.Mode, BeforeHash: t.plan.BeforeHash, AfterHash: t.plan.AfterHash, ArgumentsDigest: sha256Reference(raw), PatchBytes: footprint}
	binding, e := canonicaljson.Fingerprint("yifold-scoped-patch-physical-binding-v1", struct {
		Meta                     ScopedPatchMetadataV1
		Identity, Root, LockPath string
		DirMetadata              []scopedPatchFileIdentityV1
		DirModes                 []uint32
		Perm                     uint32
		FileIdentity             scopedPatchFileIdentityV1
	}{t.metadata, ident, workspace.Root, lockPath, dirs, modes, uint32(t.mode), t.fileIdentity})
	if e != nil || !contract.ValidEvidenceDigest(binding) {
		return nil, ErrScopedPatchRejectedV1
	}
	t.metadata.BindingDigest = binding
	return t, nil
}
func (t *ScopedPatchTargetV1) Metadata() ScopedPatchMetadataV1 {
	if t == nil || t.self != t {
		return ScopedPatchMetadataV1{}
	}
	return t.metadata
}
func (t *ScopedPatchTargetV1) RetiredMetadata() (ScopedPatchRetiredV1, bool) {
	if t == nil || t.self != t || t.retired == nil {
		return ScopedPatchRetiredV1{}, false
	}
	return *t.retired, true
}

// PublishedUpdateMetadata returns an immutable value copy of the observed
// successful update, not a claim that those names still identify the objects.
// Preparation, create, first refusal or unconfirmed publication has none.
func (t *ScopedPatchTargetV1) PublishedUpdateMetadata() (ScopedPatchPublishedUpdateV1, bool) {
	if t == nil || t.self != t {
		return ScopedPatchPublishedUpdateV1{}, false
	}
	observed := t.publishedUpdate.Load()
	if observed == nil {
		return ScopedPatchPublishedUpdateV1{}, false
	}
	return *observed, true
}
func (t *ScopedPatchTargetV1) Current() bool {
	return t != nil && t.self == t && !t.used.Load() && t.currentOriginal()
}
func (t *ScopedPatchTargetV1) Close() error {
	if t == nil || t.self != t || !t.closed.CompareAndSwap(false, true) {
		return nil
	}
	var e error
	if t.original != nil {
		e = t.original.Close()
	}
	for i := len(t.dirs) - 1; i >= 0; i-- {
		e = errors.Join(e, t.dirs[i].root.Close())
	}
	return e
}

type scopedPatchPublishOpsV1 struct {
	link     func(*os.Root, string, string) error
	exchange func(*os.Root, string, string) (bool, error)
	sync     func(*os.Root) error
}

// PublishScopedPatchV1 is single-use even on refusal. The final host-owned gate
// must authenticate the consumed ledger and serialize revocation against effect
// admission; this primitive does not obtain a grant or execute an ordinary tool.
func (t *ScopedPatchTargetV1) PublishScopedPatchV1(ctx context.Context, binding string, final func() bool) (contract.ToolResult, error) {
	return t.publish(ctx, binding, final, scopedPatchPublishOpsV1{link: skillStageLink, exchange: scopedPatchExchangeV1, sync: syncSkillStageDir})
}
func (t *ScopedPatchTargetV1) publish(ctx context.Context, binding string, final func() bool, ops scopedPatchPublishOpsV1) (result contract.ToolResult, err error) {
	reject := func() (contract.ToolResult, error) {
		return contract.ToolFailure("stale_precondition", "scoped patch original physical state changed"), ErrScopedPatchRejectedV1
	}
	unknown := func() (contract.ToolResult, error) {
		return contract.ToolFailure(contract.CodeWorkspacePublicationUnconfirmed, "scoped patch publication unconfirmed"), ErrScopedPatchUnconfirmedV1
	}
	if t == nil || t.self != t || !t.used.CompareAndSwap(false, true) || ctx == nil || ctx.Err() != nil || !contract.ValidEvidenceDigest(binding) || binding != t.metadata.BindingDigest || final == nil || ops.link == nil || ops.exchange == nil || ops.sync == nil || !t.currentOriginal() {
		return reject()
	}
	var nonce [16]byte
	if _, e := rand.Read(nonce[:]); e != nil {
		return reject()
	}
	tmp := ".yifold-scoped-patch-" + hex.EncodeToString(nonce[:])
	f, e := t.parent.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if e != nil {
		return reject()
	}
	own, e := f.Stat()
	removed, preserve := false, false
	var observedUpdate *ScopedPatchPublishedUpdateV1
	defer func() {
		if !removed && !preserve {
			now, e := t.parent.Lstat(tmp)
			if e != nil || own == nil || !os.SameFile(own, now) || !stageTargetSingleLink(now) || t.parent.Remove(tmp) != nil || ops.sync(t.parent) != nil {
				result, err = unknown()
			}
		}
		if e := f.Close(); e != nil {
			result, err = unknown()
		}
		if err != nil {
			t.retired = nil
			t.publishedUpdate.Store(nil)
		} else if result.OK && observedUpdate != nil {
			// Publish the immutable observation only after final native close
			// and prior durability checks succeeded.
			t.publishedUpdate.Store(observedUpdate)
		}
	}()
	if e != nil || !own.Mode().IsRegular() || f.Chmod(t.mode) != nil {
		return reject()
	}
	id, meta := scopedPatchPlainMetadataV1(f, true)
	if !meta || (t.plan.Mode == "update" && (id != t.fileIdentity)) {
		return reject()
	}
	n, e := f.Write(t.plan.After)
	if e != nil || n != len(t.plan.After) || f.Sync() != nil {
		return reject()
	}
	newInfo, e := f.Stat()
	if e != nil || newInfo.Mode().Perm() != t.mode {
		return reject()
	}
	tempCurrent := func() bool {
		before, e := f.Stat()
		leaf, le := t.parent.Lstat(tmp)
		beforeID, bm := scopedPatchPlainMetadataV1(f, true)
		if e != nil || le != nil || !bm || beforeID != id || !os.SameFile(own, before) || !scopedPatchStableFileV1(newInfo, before) || !scopedPatchStableFileV1(newInfo, leaf) {
			return false
		}
		raw, re := scopedPatchReadV1(f, uint64(len(t.plan.After)))
		after, ae := f.Stat()
		afterID, am := scopedPatchPlainMetadataV1(f, true)
		at, te := t.parent.Lstat(tmp)
		return re == nil && ae == nil && te == nil && am && afterID == id && bytes.Equal(raw, t.plan.After) && scopedPatchStableFileV1(newInfo, after) && scopedPatchStableFileV1(newInfo, at)
	}
	if !tempCurrent() || !t.currentOriginal() || ctx.Err() != nil || !final() || !t.currentOriginal() || !tempCurrent() || !t.leaseCurrent() || ctx.Err() != nil {
		return reject()
	}

	// No overwrite fallback. Link creates only when absent. Exchange retains the
	// actual occupant at tmp until both sides have been independently checked.
	if t.plan.Mode == "create" {
		e = ops.link(t.parent, tmp, t.leaf)
		if e != nil {
			leaf, le := t.parent.Lstat(t.leaf)
			cur, ce := t.parent.Lstat(tmp)
			if !t.parentsCurrent() || le == nil && os.SameFile(own, leaf) || le != nil && !errors.Is(le, os.ErrNotExist) || ce != nil || !os.SameFile(own, cur) || !stageTargetSingleLink(cur) {
				preserve = true
				return unknown()
			}
			return reject()
		}
	}
	if t.plan.Mode == "update" {
		swapped, se := ops.exchange(t.parent, tmp, t.leaf)
		if se != nil || !swapped {
			cur, ce := t.parent.Lstat(tmp)
			if swapped || ce != nil || !os.SameFile(own, cur) || !t.currentOriginal() {
				preserve = true
				return unknown()
			}
			return reject()
		}
	}
	preserve = true // Never remove an uncertain destination or retired inode.
	if !t.parentsCurrent() || ctx.Err() != nil {
		return unknown()
	}
	leaf, le := t.parent.Lstat(t.leaf)
	retired, re := t.parent.Lstat(tmp)
	if le != nil || re != nil || !os.SameFile(own, leaf) || !leaf.Mode().IsRegular() || leaf.Mode().Perm() != t.mode {
		return unknown()
	}
	if t.plan.Mode == "create" {
		if !os.SameFile(own, retired) {
			return unknown()
		}
	} else {
		oldFD, e := t.original.Stat()
		body, be := scopedPatchReadV1(t.original, uint64(len(t.plan.Before)))
		oi, om := scopedPatchPlainMetadataV1(t.original, true)
		if e != nil || be != nil || !om || oi != t.fileIdentity || !scopedPatchStableFileV1(t.originalInfo, oldFD) || !scopedPatchStableFileV1(t.originalInfo, retired) || !bytes.Equal(body, t.plan.Before) {
			return unknown()
		}
	}
	if ops.sync(t.parent) != nil || !t.parentsCurrent() || ctx.Err() != nil {
		return unknown()
	}
	// For create, remove only the extra link to our own new inode. For update,
	// retain the original inode at tmp even on success: only a separately
	// reviewed durable operation-succeeded cleanup may remove it later.
	if t.plan.Mode == "create" {
		check, e := t.parent.Lstat(tmp)
		if e != nil || !os.SameFile(retired, check) || t.parent.Remove(tmp) != nil {
			return unknown()
		}
		removed = true
		if ops.sync(t.parent) != nil || !t.parentsCurrent() || ctx.Err() != nil {
			return unknown()
		}
	}
	// Independent literal readback: confirm the newly published inode, bytes,
	// mode and metadata, rather than trusting the temp descriptor alone.
	exists, ok := scopedPatchLiteralV1(t.parent, t.leaf)
	if !exists || !ok {
		return unknown()
	}
	actual, e := openStageObservationRegular(t.parent, t.leaf)
	if e != nil {
		return unknown()
	}
	actualInfo, e := actual.Stat()
	actualBytes, be := scopedPatchReadV1(actual, uint64(len(t.plan.After)))
	ai, am := scopedPatchPlainMetadataV1(actual, true)
	closeErr := actual.Close()
	pathInfo, pe := t.parent.Lstat(t.leaf)
	if e != nil || be != nil || closeErr != nil || pe != nil || !am || ai != id || !os.SameFile(own, actualInfo) || !scopedPatchStableFileV1(actualInfo, pathInfo) || actualInfo.Mode().Perm() != t.mode || !bytes.Equal(actualBytes, t.plan.After) || sha256Reference(actualBytes) != t.plan.AfterHash || !t.parentsCurrent() || ctx.Err() != nil {
		return unknown()
	}
	if t.plan.Mode == "update" {
		old, e := t.parent.Lstat(tmp)
		fd, fe := t.original.Stat()
		body, be := scopedPatchReadV1(t.original, uint64(len(t.plan.Before)))
		oldID, om := scopedPatchPlainMetadataV1(t.original, true)
		after, ae := t.parent.Lstat(tmp)
		if e != nil || fe != nil || be != nil || ae != nil || !om || oldID != t.fileIdentity || !bytes.Equal(body, t.plan.Before) || !scopedPatchStableFileV1(t.originalInfo, old) || !scopedPatchStableFileV1(t.originalInfo, fd) || !scopedPatchStableFileV1(t.originalInfo, after) || !t.parentsCurrent() || ctx.Err() != nil {
			return unknown()
		}
		// Do not rely only on the held old FD plus a path stat. Open the
		// actual retained literal under the same pinned parent independently
		// and authenticate both sides before describing a known publication.
		literalExists, literalOK := scopedPatchLiteralV1(t.parent, tmp)
		if !literalExists || !literalOK {
			return unknown()
		}
		literal, e := openStageObservationRegular(t.parent, tmp)
		if e != nil {
			return unknown()
		}
		literalInfo, lie := literal.Stat()
		literalBody, lbe := scopedPatchReadV1(literal, uint64(len(t.plan.Before)))
		literalID, lim := scopedPatchPlainMetadataV1(literal, true)
		literalAfter, lae := literal.Stat()
		literalClose := literal.Close()
		lastOld, loe := t.parent.Lstat(tmp)
		lastNew, lne := t.parent.Lstat(t.leaf)
		if lie != nil || lbe != nil || lae != nil || literalClose != nil || loe != nil || lne != nil || !lim || literalID != t.fileIdentity || !bytes.Equal(literalBody, t.plan.Before) || sha256Reference(literalBody) != t.plan.BeforeHash || !scopedPatchStableFileV1(t.originalInfo, literalInfo) || !scopedPatchStableFileV1(t.originalInfo, literalAfter) || !scopedPatchStableFileV1(t.originalInfo, lastOld) || !scopedPatchStableFileV1(actualInfo, lastNew) || os.SameFile(lastOld, lastNew) || !t.parentsCurrent() || ctx.Err() != nil {
			return unknown()
		}
		identity := stageTargetIdentityDigest([]os.FileInfo{literalInfo})
		afterIdentity := stageTargetIdentityDigest([]os.FileInfo{actualInfo})
		if len(t.dirs) == 0 {
			return unknown()
		}
		rootIdentity := stageTargetIdentityDigest([]os.FileInfo{t.dirs[0].info})
		parentIdentity := stageTargetIdentityDigest([]os.FileInfo{t.dirs[len(t.dirs)-1].info})
		for _, digest := range []string{identity, afterIdentity, rootIdentity, parentIdentity, t.fileIdentity.AuxDigest, ai.AuxDigest} {
			if !contract.ValidEvidenceDigest(digest) {
				return unknown()
			}
		}
		if identity == afterIdentity {
			return unknown()
		}
		at := time.Now().UTC()
		if deadline, ok := ctx.Deadline(); ctx.Err() != nil || ok && !at.Before(deadline) {
			return unknown()
		}
		t.retired = &ScopedPatchRetiredV1{Name: tmp, IdentityDigest: identity, SHA256: t.plan.BeforeHash, Mode: uint32(t.mode), Bytes: uint64(len(t.plan.Before)), OwnerUID: t.fileIdentity.UID, GroupGID: t.fileIdentity.GID, MetadataDigest: t.fileIdentity.AuxDigest}
		observedUpdate = &ScopedPatchPublishedUpdateV1{Version: 1, Disposition: "retained_unresolved", PatchPath: t.plan.Path, PatchMode: t.plan.Mode, RetainedName: tmp, ExecutionArgumentsDigest: t.metadata.ArgumentsDigest, PhysicalBindingDigest: t.metadata.BindingDigest, PhysicalRootDigest: rootIdentity, ParentIdentityDigest: parentIdentity, Before: ScopedPatchPublishedObjectV1{IdentityDigest: identity, SHA256: t.plan.BeforeHash, MetadataDigest: t.fileIdentity.AuxDigest, Bytes: uint64(len(literalBody)), Mode: uint32(t.mode), OwnerUID: t.fileIdentity.UID, GroupGID: t.fileIdentity.GID}, After: ScopedPatchPublishedObjectV1{IdentityDigest: afterIdentity, SHA256: t.plan.AfterHash, MetadataDigest: ai.AuxDigest, Bytes: uint64(len(actualBytes)), Mode: uint32(actualInfo.Mode().Perm()), OwnerUID: ai.UID, GroupGID: ai.GID}, PublishedAt: at}
	}
	return contract.ToolSuccess(struct {
		Path       string `json:"path"`
		BeforeHash string `json:"before_hash"`
		AfterHash  string `json:"after_hash"`
	}{t.plan.Path, t.plan.BeforeHash, t.plan.AfterHash}, "scoped patch published", int64(len(actualBytes)), t.plan.AfterHash, false), nil
}
