//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// Private original same-invocation material receipt. This holds only a
// bounded sanitized procedure envelope; no source raw body, Run authority,
// approval or permission. The original source-pin digest is never expanded
// to include this newly published material.
type verifiedProcedureAssistMaterialV1 struct {
	self                                *verifiedProcedureAssistMaterialV1
	selection                           *verifiedProcedurePreparedSelectionV1
	pins                                *verifiedProcedureSourcePinsV1
	held                                *lock.Lock
	actual                              task.Task
	postTask                            os.FileInfo
	reviewed                            verifiedProcedurePreparedReceiptV1
	raw                                 []byte
	ref                                 contract.Ref
	rootPath, shaPath, prefixPath, name string
	rootPin, shaPin, prefixPin, filePin os.FileInfo
	prefixRoot                          *os.Root
	file                                *os.File
	expires                             time.Time
	confirmed                           atomic.Bool
}

var errVerifiedProcedureMaterialUnconfirmedV1 = errors.New("verified procedure material publication unconfirmed; do not retry")

func (p *verifiedProcedureAssistMaterialV1) close() {
	if p == nil {
		return
	}
	p.confirmed.Store(false)
	if p.file != nil {
		_ = p.file.Close()
	}
	if p.prefixRoot != nil {
		_ = p.prefixRoot.Close()
	}
}
func (p *verifiedProcedureAssistMaterialV1) live(ctx context.Context, held *lock.Lock) bool {
	return ctx != nil && ctx.Err() == nil && p != nil && p.self == p && p.pins != nil && p.pins.materialOwner.Load() == p && p.selection != nil && p.selection.self == p.selection && p.selection.used.Load() && p.pins.selection == p.selection && held != nil && p.held == held && held.RequireExistingPinned(p.pins.lockPath, p.pins.lockPin) == nil && time.Now().UTC().Before(p.expires)
}
func (p *verifiedProcedureAssistMaterialV1) sourceCurrent(ctx context.Context, service Service) bool {
	if !p.live(ctx, p.held) || !p.pins.current(ctx, p.held, p.postTask) || p.actual.WorkflowBinding == nil || p.actual.WorkflowBinding.VerifiedProcedureAssist == nil || p.actual.ValidateSchema() != nil {
		return false
	}
	digest, e := p.pins.fingerprint(p.selection.reference.ScopeDigest)
	if e != nil || digest != p.pins.digest {
		return false
	}
	r, m, e := service.readVerifiedProcedurePreparedHeldV1(ctx, p.selection, p.held, &p.actual, nil)
	return e == nil && r == p.reviewed && bytes.Equal([]byte(m), p.raw) && p.pins.current(ctx, p.held, p.postTask) && p.live(ctx, p.held)
}
func verifiedProcedureMaterialDirCurrentV1(path string, expected os.FileInfo, root *os.Root) bool {
	current, e := projectVerificationPairPrivateDir(path)
	if e != nil || !verifiedProcedureSourceSameV1(expected, current, false) {
		return false
	}
	if root != nil {
		fd, e := root.Stat(".")
		if e != nil || !verifiedProcedureSourceSameV1(expected, fd, false) {
			return false
		}
	}
	return true
}
func (p *verifiedProcedureAssistMaterialV1) rootsCurrent(root, sha *os.Root) bool {
	return p != nil && verifiedProcedureMaterialDirCurrentV1(p.rootPath, p.rootPin, root) && verifiedProcedureMaterialDirCurrentV1(p.shaPath, p.shaPin, sha) && verifiedProcedureMaterialDirCurrentV1(p.prefixPath, p.prefixPin, p.prefixRoot)
}
func verifiedProcedureMaterialFileInfoV1(info os.FileInfo, nlink uint64) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Ino != 0 && uint32(s.Uid) == uint32(os.Geteuid()) && uint64(s.Nlink) == nlink
}
func verifiedProcedureMaterialLinkedSameV1(a, b os.FileInfo, nlink uint64) bool {
	return verifiedProcedureMaterialFileInfoV1(a, 1) && verifiedProcedureMaterialFileInfoV1(b, nlink) && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func verifiedProcedureMaterialReadV1(root *os.Root, name string, raw []byte, expected os.FileInfo) (*os.File, os.FileInfo, error) {
	fail := func() (*os.File, os.FileInfo, error) { return nil, nil, ErrRunExperiencePreviewV1 }
	info, e := root.Lstat(name)
	if e != nil || !verifiedProcedureMaterialFileInfoV1(info, 1) || info.Size() != int64(len(raw)) || expected != nil && !verifiedProcedureSourceSameV1(expected, info, true) {
		return fail()
	}
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return fail()
	}
	opened, e := f.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(info, opened, true) {
		_ = f.Close()
		return fail()
	}
	body := make([]byte, len(raw))
	n, e := f.ReadAt(body, 0)
	after, ae := root.Lstat(name)
	again, fe := f.Stat()
	if e != nil || n != len(raw) || !bytes.Equal(body, raw) || ae != nil || fe != nil || !verifiedProcedureSourceSameV1(info, after, true) || !verifiedProcedureSourceSameV1(info, again, true) {
		_ = f.Close()
		return fail()
	}
	return f, info, nil
}

// Current physical fact only. The future selected route must additionally
// re-prove the current original source/Task under this same live lock.
func (p *verifiedProcedureAssistMaterialV1) physicalCurrent(ctx context.Context, held *lock.Lock) bool {
	if !p.live(ctx, held) || !p.confirmed.Load() || p.file == nil || p.prefixRoot == nil || !p.rootsCurrent(nil, nil) {
		return false
	}
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(p.raw))
	if p.ref != (contract.Ref{SHA256: digest, Bytes: int64(len(p.raw)), MediaType: "text/plain"}) || p.ref.SHA256 != p.reviewed.MaterialSHA256 || p.ref.Bytes != p.reviewed.MaterialBytes || p.name != strings.TrimPrefix(digest, "sha256:") || p.prefixPath != filepath.Join(p.shaPath, p.name[:2]) || p.shaPath != filepath.Join(p.rootPath, "sha256") || p.rootPath != manifestArtifactRoot(p.selection.scope.StateDir, p.actual.WorkspaceHash) {
		return false
	}
	info, e := p.prefixRoot.Lstat(p.name)
	fd, fe := p.file.Stat()
	if e != nil || fe != nil || !verifiedProcedureSourceSameV1(p.filePin, info, true) || !verifiedProcedureSourceSameV1(p.filePin, fd, true) {
		return false
	}
	b := make([]byte, len(p.raw))
	n, e := p.file.ReadAt(b, 0)
	after, ae := p.prefixRoot.Lstat(p.name)
	fd2, fe2 := p.file.Stat()
	return e == nil && n == len(b) && bytes.Equal(b, p.raw) && ae == nil && fe2 == nil && verifiedProcedureSourceSameV1(p.filePin, after, true) && verifiedProcedureSourceSameV1(p.filePin, fd2, true) && p.rootsCurrent(nil, nil) && p.live(ctx, held)
}

// Exclusive no-replace material publication from the actual reserved Task
// and same original source descriptors. Generic artifact.Store.Put is not
// used: it chmods a prefix and a Unix rename could replace a competing name.
// No Workspace file, Workflow event, Task transition or Run is performed.
func (service Service) publishVerifiedProcedureAssistMaterialV1(ctx context.Context, c *verifiedProcedurePreparedSelectionV1, pins *verifiedProcedureSourcePinsV1, held *lock.Lock, actual task.Task, postTask os.FileInfo, reviewed verifiedProcedurePreparedReceiptV1, material []byte) (out *verifiedProcedureAssistMaterialV1, err error) {
	fail := func() (*verifiedProcedureAssistMaterialV1, error) { return nil, ErrRunExperiencePreviewV1 }
	if ctx == nil || ctx.Err() != nil || c == nil || c.self != c || !c.used.Load() || pins == nil || pins.selection != c || held == nil || postTask == nil || actual.WorkflowBinding == nil || actual.WorkflowBinding.VerifiedProcedureAssist == nil || actual.ValidateSchema() != nil || actual.ID != c.target || actual.WorkspaceHash != c.source.Scope.WorkspaceHash || len(material) < 1 || len(material) > workflow.MaxVerifiedProcedureAssistIntentPayloadBytesV1 {
		return fail()
	}
	i := actual.WorkflowBinding.VerifiedProcedureAssist
	digest := fmt.Sprintf("sha256:%x", sha256.Sum256(material))
	if !reviewed.ReviewOnly || reviewed.Digest != i.Receipt.Digest || reviewed.MaterialSHA256 != i.Receipt.MaterialSHA256 || reviewed.MaterialBytes != i.Receipt.MaterialBytes || digest != reviewed.MaterialSHA256 || int64(len(material)) != reviewed.MaterialBytes || !bytes.Equal(material, contract.Redact(material)) || !time.Now().UTC().Before(i.ExpiresAt) {
		return fail()
	}
	rootPath := manifestArtifactRoot(c.scope.StateDir, actual.WorkspaceHash)
	shaPath := filepath.Join(rootPath, "sha256")
	name := strings.TrimPrefix(digest, "sha256:")
	prefixPath := filepath.Join(shaPath, name[:2])
	rootPin, rok := pins.objects[rootPath]
	shaPin, sok := pins.objects[shaPath]
	if !rok || !sok || rootPin.kind != "dir" || shaPin.kind != "dir" {
		return fail()
	}
	p := &verifiedProcedureAssistMaterialV1{selection: c, pins: pins, held: held, actual: actual, postTask: postTask, reviewed: reviewed, raw: append([]byte(nil), material...), ref: contract.Ref{SHA256: digest, Bytes: int64(len(material)), MediaType: "text/plain"}, rootPath: rootPath, shaPath: shaPath, prefixPath: prefixPath, name: name, rootPin: rootPin.info, shaPin: shaPin.info, expires: i.ExpiresAt}
	p.self = p
	if !pins.materialOwner.CompareAndSwap(nil, p) {
		return fail()
	}
	attempted := false
	defer func() {
		if out == nil {
			p.close()
			if attempted {
				err = errors.Join(err, errVerifiedProcedureMaterialUnconfirmedV1)
			}
		}
	}()
	if !p.sourceCurrent(ctx, service) {
		return fail()
	}
	root, e := os.OpenRoot(rootPath)
	if e != nil {
		return fail()
	}
	defer root.Close()
	if !verifiedProcedureMaterialDirCurrentV1(rootPath, p.rootPin, root) {
		return fail()
	}
	sha, e := root.OpenRoot("sha256")
	if e != nil {
		return fail()
	}
	defer sha.Close()
	if !verifiedProcedureMaterialDirCurrentV1(shaPath, p.shaPin, sha) {
		return fail()
	}
	prefix := name[:2]
	info, e := sha.Lstat(prefix)
	if errors.Is(e, os.ErrNotExist) {
		if !p.sourceCurrent(ctx, service) || !verifiedProcedureMaterialDirCurrentV1(rootPath, p.rootPin, root) || !verifiedProcedureMaterialDirCurrentV1(shaPath, p.shaPin, sha) {
			return fail()
		}
		attempted = true
		if e = sha.Mkdir(prefix, 0700); e != nil {
			return fail()
		}
		if e = syncAssistantProbeDir(sha); e != nil {
			return fail()
		}
		info, e = sha.Lstat(prefix)
	}
	if e != nil {
		return fail()
	}
	private, e := projectVerificationPairPrivateDir(prefixPath)
	if e != nil || !verifiedProcedureSourceSameV1(info, private, false) {
		return fail()
	}
	if prior, ok := pins.objects[prefixPath]; ok && !verifiedProcedureSourceSameV1(prior.info, private, false) {
		return fail()
	}
	p.prefixPin = private
	p.prefixRoot, e = sha.OpenRoot(prefix)
	if e != nil || !p.rootsCurrent(root, sha) {
		return fail()
	}
	// An already existing exact private content object is read-only, not
	// overwritten, chmodded, refreshed or silently accepted through an alias.
	if _, e = p.prefixRoot.Lstat(name); e == nil {
		p.file, p.filePin, e = verifiedProcedureMaterialReadV1(p.prefixRoot, name, p.raw, nil)
		if e != nil || !p.sourceCurrent(ctx, service) || !p.rootsCurrent(root, sha) {
			return fail()
		}
		p.confirmed.Store(true)
		if !p.physicalCurrent(ctx, held) {
			return fail()
		}
		return p, nil
	} else if !errors.Is(e, os.ErrNotExist) {
		return fail()
	}
	if !p.sourceCurrent(ctx, service) || !p.rootsCurrent(root, sha) {
		return fail()
	}
	// Random exact temporary name within the root; publish atomically with a
	// rooted hard link, never a replace-capable rename.
	temporary := ".yi-procedure-" + domain.NewID("material") + ".tmp"
	attempted = true
	f, e := p.prefixRoot.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return fail()
	}
	createdPin, e := f.Stat()
	if e != nil || !verifiedProcedureMaterialFileInfoV1(createdPin, 1) {
		_ = f.Close()
		return fail()
	}
	n, we := f.Write(p.raw)
	se, ce := f.Sync(), f.Close()
	if n != len(p.raw) || we != nil || se != nil || ce != nil {
		return fail()
	}
	stage, stagePin, e := verifiedProcedureMaterialReadV1(p.prefixRoot, temporary, p.raw, nil)
	if e != nil {
		return fail()
	}
	e = stage.Close()
	if e != nil || !os.SameFile(createdPin, stagePin) || !p.sourceCurrent(ctx, service) || !p.rootsCurrent(root, sha) {
		return fail()
	}
	// The only permitted cleanup is exactly our same-inode stage after the
	// known successful link. All earlier or ambiguous failures retain facts.
	last, e := p.prefixRoot.Lstat(temporary)
	if e != nil || !verifiedProcedureSourceSameV1(stagePin, last, true) {
		return fail()
	}
	if e = p.prefixRoot.Link(temporary, name); e != nil {
		return fail()
	}
	target, e := p.prefixRoot.Lstat(name)
	linked, le := p.prefixRoot.Lstat(temporary)
	if e != nil || le != nil || !verifiedProcedureMaterialLinkedSameV1(stagePin, target, 2) || !verifiedProcedureMaterialLinkedSameV1(stagePin, linked, 2) || !p.rootsCurrent(root, sha) || !p.live(ctx, held) {
		return fail()
	}
	if e = syncAssistantProbeDir(p.prefixRoot); e != nil {
		return fail()
	}
	// Reobserve the exact known publication at the owned cleanup boundary.
	target, e = p.prefixRoot.Lstat(name)
	linked, le = p.prefixRoot.Lstat(temporary)
	if e != nil || le != nil || !verifiedProcedureMaterialLinkedSameV1(stagePin, target, 2) || !verifiedProcedureMaterialLinkedSameV1(stagePin, linked, 2) || !p.rootsCurrent(root, sha) {
		return fail()
	}
	if e = p.prefixRoot.Remove(temporary); e != nil {
		return fail()
	}
	if e = syncAssistantProbeDir(p.prefixRoot); e != nil {
		return fail()
	}
	p.file, p.filePin, e = verifiedProcedureMaterialReadV1(p.prefixRoot, name, p.raw, stagePin)
	if e != nil || !p.sourceCurrent(ctx, service) || !p.rootsCurrent(root, sha) {
		return fail()
	}
	p.confirmed.Store(true)
	if !p.physicalCurrent(ctx, held) {
		return fail()
	}
	return p, nil
}
