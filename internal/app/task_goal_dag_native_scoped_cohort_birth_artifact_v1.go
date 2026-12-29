//go:build darwin || linux

// [INPUT]: the same original prospectively reviewed, all-bound native scoped cohort.
// [OUTPUT]: exact original private config/link artifact bytes and physical facts.
// [POS]: no Journal, Run, model, permission or detached owner; no generic Put.
package app

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

var errGoalDAGNativeBirthArtifactHoldV1 = errors.New("original native birth artifact publication unconfirmed; retain original facts, do not retry")

const nativeBirthArtifactMaxPrefixesV1 = 256

type goalDAGScopedBirthArtifactChildReceiptV1 struct {
	TaskID                         task.ID
	ConfigRef, TaskRef             contract.Ref
	ConfigConfirmed, TaskConfirmed bool
}
type goalDAGScopedBirthArtifactResultV1 struct {
	ReviewOnly, Complete bool
	Draft                goalDAGScopedBirthDraftResultV1
	Children             []goalDAGScopedBirthArtifactChildReceiptV1
}
type goalDAGScopedBirthArtifactCheckpointV1 func(string, task.ID, contract.Ref) error
type goalDAGScopedBirthArtifactRequestV1 struct {
	out        *goalDAGScopedBirthArtifactResultV1
	original   *goalDAGParentScopedOwnerV1
	states     []goalDAGScopedBirthArtifactChildV1
	attempted  bool
	checkpoint goalDAGScopedBirthArtifactCheckpointV1
	pair       *goalDAGScopedBirthPairRequestV1
}
type goalDAGScopedBirthArtifactObjectV1 struct {
	Ref     contract.Ref
	Raw     []byte
	FilePin os.FileInfo
	file    *os.File
}
type goalDAGScopedBirthArtifactChildV1 struct {
	taskID            task.ID
	dirs              [3]os.FileInfo
	rootPath, shaPath string
	rootPin, shaPin   os.FileInfo
	root, sha         *os.Root
	prefixes          map[string]os.FileInfo
	definition        goalDAGScopedBirthArtifactObjectV1
	objects           [2]goalDAGScopedBirthArtifactObjectV1
}

func (r *goalDAGScopedBirthArtifactRequestV1) close() {
	if r == nil {
		return
	}
	for i := range r.states {
		c := &r.states[i]
		for _, o := range []*goalDAGScopedBirthArtifactObjectV1{&c.definition, &c.objects[0], &c.objects[1]} {
			if o.file != nil {
				_ = o.file.Close()
				o.file = nil
			}
		}
		if c.sha != nil {
			_ = c.sha.Close()
			c.sha = nil
		}
		if c.root != nil {
			_ = c.root.Close()
			c.root = nil
		}
	}
}
func (s Service) claimPrepareAttachBindPublishNativeScopedArtifactsV1(ctx context.Context, o *goalDAGParentScopedOwnerV1) (goalDAGScopedBirthArtifactResultV1, error) {
	return s.claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(ctx, o, nil, nil)
}
func (s Service) claimPrepareAttachBindPublishNativeScopedArtifactsObservedV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, beforeDraft func() error, checkpoint goalDAGScopedBirthArtifactCheckpointV1) (out goalDAGScopedBirthArtifactResultV1, err error) {
	out.ReviewOnly = true
	out.Draft.ReviewOnly = true
	out.Draft.Binding.ReviewOnly = true
	out.Draft.Binding.Attachment.ReviewOnly = true
	a := &goalDAGScopedBirthArtifactRequestV1{out: &out, original: o, checkpoint: checkpoint}
	defer a.close()
	req := &goalDAGScopedNativeAttachRequestV1{out: &out.Draft.Binding.Attachment, binding: &goalDAGScopedNativeBindRequestV1{out: &out.Draft.Binding, draft: &goalDAGScopedBirthDraftRequestV1{out: &out.Draft, beforeDraft: beforeDraft, artifact: a}}}
	out.Draft.Binding.Attachment.Preparation, err = s.claimPrepareNativeScopedCohortInlineV1(ctx, o, nil, nil, req)
	return out, err
}
func nativeBirthArtifactPrefixV1(name string) bool {
	if len(name) != 2 {
		return false
	}
	for _, c := range name {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func nativeBirthArtifactNameV1(ref contract.Ref) (string, error) {
	if !validResidentDigest(ref.SHA256) || ref.Bytes <= 0 || ref.TruncatedPreview != "" {
		return "", ErrTaskConflict
	}
	n := strings.TrimPrefix(ref.SHA256, "sha256:")
	if len(n) != 64 || !nativeBirthArtifactPrefixV1(n[:2]) {
		return "", ErrTaskConflict
	}
	return n, nil
}
func nativeBirthArtifactPlainFileV1(info os.FileInfo, nlink uint64) bool {
	return verifiedProcedureMaterialFileInfoV1(info, nlink) && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0
}
func nativeBirthArtifactDirEntriesV1(root *os.Root, limit int) ([]os.DirEntry, error) {
	f, e := root.Open(".")
	if e != nil {
		return nil, e
	}
	defer f.Close()
	v, e := f.ReadDir(limit + 1)
	if e != nil && !errors.Is(e, io.EOF) {
		return nil, e
	}
	if len(v) > limit {
		return nil, ErrTaskConflict
	}
	return v, nil
}
func (c *goalDAGScopedBirthArtifactChildV1) readPrefixes() (map[string]os.FileInfo, error) {
	if c == nil || c.root == nil || c.sha == nil || !verifiedProcedureMaterialDirCurrentV1(c.rootPath, c.rootPin, c.root) || !verifiedProcedureMaterialDirCurrentV1(c.shaPath, c.shaPin, c.sha) {
		return nil, ErrTaskConflict
	}
	r, e := nativeBirthArtifactDirEntriesV1(c.root, 1)
	if e != nil || len(r) != 1 || r[0].Name() != "sha256" || !r[0].IsDir() {
		return nil, ErrTaskConflict
	}
	dirs, e := nativeBirthArtifactDirEntriesV1(c.sha, nativeBirthArtifactMaxPrefixesV1)
	if e != nil {
		return nil, e
	}
	out := make(map[string]os.FileInfo, len(dirs))
	for _, x := range dirs {
		n := x.Name()
		if !nativeBirthArtifactPrefixV1(n) || !x.IsDir() {
			return nil, ErrTaskConflict
		}
		info, e := c.sha.Lstat(n)
		private, pe := projectVerificationPairPrivateDir(filepath.Join(c.shaPath, n))
		if e != nil || pe != nil || !verifiedProcedureSourceSameV1(info, private, false) {
			return nil, ErrTaskConflict
		}
		out[n] = private
	}
	if !verifiedProcedureMaterialDirCurrentV1(c.rootPath, c.rootPin, c.root) || !verifiedProcedureMaterialDirCurrentV1(c.shaPath, c.shaPin, c.sha) {
		return nil, ErrTaskConflict
	}
	return out, nil
}
func (c *goalDAGScopedBirthArtifactChildV1) prefixCurrent() bool {
	now, e := c.readPrefixes()
	if e != nil || len(now) != len(c.prefixes) {
		return false
	}
	for k, v := range c.prefixes {
		if !verifiedProcedureSourceSameV1(v, now[k], false) {
			return false
		}
	}
	return true
}
func (c *goalDAGScopedBirthArtifactChildV1) openPrefix(name string) (*os.Root, error) {
	pin := c.prefixes[name]
	if pin == nil || !nativeBirthArtifactPrefixV1(name) {
		return nil, ErrTaskConflict
	}
	r, e := c.sha.OpenRoot(name)
	if e != nil {
		return nil, e
	}
	if !verifiedProcedureMaterialDirCurrentV1(filepath.Join(c.shaPath, name), pin, r) {
		r.Close()
		return nil, ErrTaskConflict
	}
	return r, nil
}
func (c *goalDAGScopedBirthArtifactChildV1) captureDefinition(ref contract.Ref) (goalDAGScopedBirthArtifactObjectV1, error) {
	var out goalDAGScopedBirthArtifactObjectV1
	// Existing definition references may have a preview: only this exact ref is read.
	clean := ref
	clean.TruncatedPreview = ""
	n, e := nativeBirthArtifactNameV1(clean)
	if e != nil || ref.Bytes > workflow.MaxDefinitionArtifactBytes {
		return out, ErrTaskConflict
	}
	r, e := c.openPrefix(n[:2])
	if e != nil {
		return out, e
	}
	defer r.Close()
	pin, e := r.Lstat(n)
	if e != nil || !nativeBirthArtifactPlainFileV1(pin, 1) || pin.Size() != ref.Bytes {
		return out, ErrTaskConflict
	}
	f, e := r.OpenFile(n, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return out, e
	}
	ok := false
	defer func() {
		if !ok {
			f.Close()
		}
	}()
	fd, e := f.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(pin, fd, true) {
		return out, ErrTaskConflict
	}
	raw := make([]byte, int(ref.Bytes))
	got, e := f.ReadAt(raw, 0)
	after, ae := r.Lstat(n)
	fd2, fe := f.Stat()
	if e != nil || got != len(raw) || ae != nil || fe != nil || !verifiedProcedureSourceSameV1(pin, after, true) || !verifiedProcedureSourceSameV1(pin, fd2, true) || goalDAGScopedBirthExpectedRefV1(raw, ref.MediaType).SHA256 != ref.SHA256 {
		return out, ErrTaskConflict
	}
	ok = true
	return goalDAGScopedBirthArtifactObjectV1{Ref: clean, Raw: raw, FilePin: pin, file: f}, nil
}
func (c *goalDAGScopedBirthArtifactChildV1) objectCurrent(o *goalDAGScopedBirthArtifactObjectV1) bool {
	if o.Ref.SHA256 == "" {
		return o.file == nil && o.FilePin == nil && len(o.Raw) == 0
	}
	n, e := nativeBirthArtifactNameV1(o.Ref)
	if e != nil || goalDAGScopedBirthExpectedRefV1(o.Raw, o.Ref.MediaType) != o.Ref {
		return false
	}
	if c.prefixes[n[:2]] == nil {
		return o.file == nil && o.FilePin == nil
	}
	r, e := c.openPrefix(n[:2])
	if e != nil {
		return false
	}
	defer r.Close()
	if o.file == nil {
		_, e = r.Lstat(n)
		return o.FilePin == nil && errors.Is(e, os.ErrNotExist)
	}
	pin, e := r.Lstat(n)
	fd, fe := o.file.Stat()
	if e != nil || fe != nil || !nativeBirthArtifactPlainFileV1(pin, 1) || !nativeBirthArtifactPlainFileV1(fd, 1) || !verifiedProcedureSourceSameV1(o.FilePin, pin, true) || !verifiedProcedureSourceSameV1(o.FilePin, fd, true) {
		return false
	}
	raw := make([]byte, len(o.Raw))
	nread, e := o.file.ReadAt(raw, 0)
	last, le := r.Lstat(n)
	lastFD, lfe := o.file.Stat()
	return e == nil && nread == len(raw) && bytes.Equal(raw, o.Raw) && le == nil && lfe == nil && verifiedProcedureSourceSameV1(o.FilePin, last, true) && verifiedProcedureSourceSameV1(o.FilePin, lastFD, true)
}
func (c *goalDAGScopedBirthArtifactChildV1) current(ctx context.Context, child *goalDAGNativeSelectedChildFactsV1, index int) bool {
	if ctx == nil || ctx.Err() != nil || c == nil || child == nil || c.taskID != child.original.ID || child.child.recheck() != nil || !goalDAGSelectedLockCurrentV1(child.lockPath(), child.locker) || c.rootPath != manifestArtifactRoot(child.child.scope.StateDir, child.child.hash) || c.shaPath != filepath.Join(c.rootPath, "sha256") {
		return false
	}
	dirs, e := goalDAGScopedParentDirsV1(child.child)
	if e != nil || !goalDAGScopedSamePinsV1(c.dirs, dirs) || !c.prefixCurrent() || !c.objectCurrent(&c.definition) {
		return false
	}
	for j := range c.objects {
		if j != index && !c.objectCurrent(&c.objects[j]) {
			return false
		}
	}
	return c.prefixCurrent() && ctx.Err() == nil
}

// All original artifacts roots and their existing prefix identities are pinned
// before any claim. This is a physical fact only; original reviewed authority
// is checked by the caller under its already existing parent/child lease.
func (s Service) preflightNativeScopedBirthArtifactDirsV1(ctx context.Context, o *goalDAGParentScopedOwnerV1, children []goalDAGNativeSelectedChildFactsV1, req *goalDAGScopedNativeAttachRequestV1) error {
	a := req.binding.draft.artifact
	if a == nil || a.out == nil || a.original != o || a.attempted || len(a.states) != 0 || len(children) != len(req.states) {
		return ErrTaskConflict
	}
	a.states = make([]goalDAGScopedBirthArtifactChildV1, len(children))
	for j := range children {
		child := &children[j]
		c := &a.states[j]
		e := func() (err error) {
			held, e := lock.AcquireExistingPinned(child.lockPath(), child.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, held.Release()) }()
			if e = held.RequireExistingPinned(child.lockPath(), child.locker); e != nil {
				return e
			}
			c.taskID = child.original.ID
			c.dirs = req.states[j].dirs
			c.rootPath = manifestArtifactRoot(child.child.scope.StateDir, child.child.hash)
			c.shaPath = filepath.Join(c.rootPath, "sha256")
			c.rootPin, e = projectVerificationPairPrivateDir(c.rootPath)
			if e != nil {
				return e
			}
			c.shaPin, e = projectVerificationPairPrivateDir(c.shaPath)
			if e != nil {
				return e
			}
			// Enter from the original already pinned state workspace directory.
			basePath := filepath.Dir(child.child.scope.databasePath(child.child.hash))
			base, e := os.OpenRoot(basePath)
			if e != nil {
				return e
			}
			defer base.Close()
			if !verifiedProcedureMaterialDirCurrentV1(basePath, c.dirs[2], base) || c.rootPath != filepath.Join(basePath, "artifacts") {
				return ErrTaskConflict
			}
			c.root, e = base.OpenRoot("artifacts")
			if e != nil {
				return e
			}
			c.sha, e = c.root.OpenRoot("sha256")
			if e != nil {
				return e
			}
			c.prefixes, e = c.readPrefixes()
			if e != nil {
				return e
			}
			c.definition, e = c.captureDefinition(child.node.Definition.Artifact)
			if e != nil || !c.current(ctx, child, -1) || held.RequireExistingPinned(child.lockPath(), child.locker) != nil {
				return ErrTaskConflict
			}
			return nil
		}()
		if e != nil {
			return e
		}
	}
	for j := range children {
		if !a.states[j].current(ctx, &children[j], -1) {
			return ErrTaskConflict
		}
	}
	return nil
}
func (a *goalDAGScopedBirthArtifactRequestV1) exact(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, index, object int) bool {
	if ctx == nil || ctx.Err() != nil || a == nil || p == nil || a.original == nil || a.original != p.scopedOwner || a.original.held.Load() || a.out == nil || len(a.states) != len(p.scopedChildren) {
		return false
	}
	for j := range a.states {
		skip := -1
		if j == index {
			skip = object
		}
		if !a.states[j].current(ctx, p.child(j), skip) {
			return false
		}
	}
	return true
}

// Read-only physical fact checker. Compose with the phase-specific original
// parent/child and Journal proof; it conveys no permission.
func (s Service) recheckNativeScopedBirthArtifactsV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) error {
	if req == nil || req.binding == nil || req.binding.draft == nil || p == nil || req.binding.draft.artifact == nil || !req.binding.draft.artifact.exact(ctx, p, -1, -1) {
		return ErrTaskConflict
	}
	return nil
}
func (a *goalDAGScopedBirthArtifactRequestV1) observe(stage string, id task.ID, ref contract.Ref) error {
	if a.checkpoint != nil {
		return a.checkpoint(stage, id, ref)
	}
	return nil
}
func (s Service) publishNativeScopedBirthArtifactsV1(ctx context.Context, p *goalDAGNativeSelectedChildrenV1, req *goalDAGScopedNativeAttachRequestV1) (retErr error) {
	a := req.binding.draft.artifact
	if a == nil || a.out == nil || a.attempted || a.out.Complete || !req.binding.draft.out.Complete || len(a.out.Children) != 0 || len(a.states) != len(req.binding.draft.out.Children) || !a.exact(ctx, p, -1, -1) {
		return ErrTaskConflict
	}
	// Derive both exact references from the actual B280 facts, frozen original
	// Task/Workflow/config and current native scope; prove ALL names absent before
	// first write. No same-content or other old object adoption.
	for j, f := range req.binding.draft.out.Children {
		c, st := p.child(j), &req.states[j]
		parent, _, _, _, e := goalDAGScopedNativeAttachParentV1(ctx, p)
		if e != nil {
			return e
		}
		again, e := goalDAGScopedBirthDraftsV1(p, c, st, parent, f.Drafts[0].OccurredAt, f.Drafts[1].OccurredAt, f.Drafts[1].EventID)
		if e != nil || !reflectBirthArtifactFactV1(f, again) || validateGoalDAGScopedBirthDraftFactsV1(f) != nil || f.ConfigRef.SHA256 == f.TaskRef.SHA256 || f.ConfigRef.Bytes > 128<<10 || f.TaskRef.Bytes > 16<<10 {
			return ErrTaskConflict
		}
		a.states[j].objects = [2]goalDAGScopedBirthArtifactObjectV1{{Ref: f.ConfigRef, Raw: append([]byte(nil), f.ConfigJSON...)}, {Ref: f.TaskRef, Raw: append([]byte(nil), f.TaskJSON...)}}
		a.out.Children = append(a.out.Children, goalDAGScopedBirthArtifactChildReceiptV1{TaskID: f.TaskID, ConfigRef: f.ConfigRef, TaskRef: f.TaskRef})
	}
	for _, r := range a.out.Children {
		if e := a.observe("before_all_publish", r.TaskID, r.ConfigRef); e != nil {
			return e
		}
		if e := a.observe("before_all_publish", r.TaskID, r.TaskRef); e != nil {
			return e
		}
	}
	source := func() error { return s.recheckNativeScopedAttachmentChildrenV1(ctx, p, req.states) }
	check := func(index, object int) error {
		if e := source(); e != nil {
			return e
		}
		if !a.exact(ctx, p, index, object) {
			return ErrTaskConflict
		}
		return nil
	}
	if e := check(-1, -1); e != nil {
		return e
	}
	a.attempted = true
	defer func() {
		if !a.out.Complete {
			retErr = errors.Join(retErr, errGoalDAGNativeBirthArtifactHoldV1)
		}
	}()
	for j := range a.states {
		child, st := p.child(j), &req.states[j]
		e := func() (err error) {
			wf, e := reacquireGoalDAGNativeSelectedWorkflowLockV1(ctx, child.child, st.created.WorkflowID, st.dirs, st.workflowLockDir, st.workflowLockFile)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, wf.Release()) }()
			held, e := lock.AcquireExistingPinned(child.lockPath(), child.locker)
			if e != nil {
				return e
			}
			defer func() { err = errors.Join(err, held.Release()) }()
			require := func() error {
				return errors.Join(wf.Require(ctx), held.RequireExistingPinned(child.lockPath(), child.locker))
			}
			if e = require(); e != nil {
				return e
			}
			if e = check(-1, -1); e != nil {
				return e
			}
			for k := 0; k < 2; k++ {
				if e = a.publishOne(ctx, j, k, check, require); e != nil {
					return e
				}
				if k == 0 {
					a.out.Children[j].ConfigConfirmed = true
				} else {
					a.out.Children[j].TaskConfirmed = true
				}
			}
			if e = check(-1, -1); e != nil {
				return e
			}
			return require()
		}()
		if e != nil {
			return e
		}
	}
	if e := check(-1, -1); e != nil {
		return e
	}
	a.out.Complete = true
	if a.pair != nil {
		return s.publishNativeScopedBirthPairsV1(ctx, p, req)
	}
	return nil
}
func reflectBirthArtifactFactV1(a, b goalDAGScopedBirthDraftFactV1) bool {
	return reflect.DeepEqual(a, b)
}
func (a *goalDAGScopedBirthArtifactRequestV1) publishOne(ctx context.Context, j, k int, check func(int, int) error, require func() error) error {
	c := &a.states[j]
	o := &c.objects[k]
	name, e := nativeBirthArtifactNameV1(o.Ref)
	if e != nil {
		return e
	}
	if e = check(-1, -1); e != nil {
		return e
	}
	if e = require(); e != nil {
		return e
	}
	prefix := name[:2]
	if c.prefixes[prefix] == nil {
		if e = c.sha.Mkdir(prefix, 0700); e != nil {
			return e
		}
		if e = syncAssistantProbeDir(c.sha); e != nil {
			return e
		}
		pin, e := c.sha.Lstat(prefix)
		private, pe := projectVerificationPairPrivateDir(filepath.Join(c.shaPath, prefix))
		if e != nil || pe != nil || !verifiedProcedureSourceSameV1(pin, private, false) {
			return ErrTaskConflict
		}
		c.prefixes[prefix] = private
	}
	r, e := c.openPrefix(prefix)
	if e != nil {
		return e
	}
	defer r.Close()
	if e = check(-1, -1); e != nil {
		return e
	}
	if e = require(); e != nil {
		return e
	}
	tmp := ".yi-native-birth-" + domain.NewID("artifact") + ".tmp"
	f, e := r.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0600)
	if e != nil {
		return e
	}
	created, e := f.Stat()
	if e != nil || !nativeBirthArtifactPlainFileV1(created, 1) {
		f.Close()
		return ErrTaskConflict
	}
	n, we := f.Write(o.Raw)
	se, ce := f.Sync(), f.Close()
	if n != len(o.Raw) || we != nil || se != nil || ce != nil {
		return ErrTaskConflict
	}
	staged, stagePin, e := verifiedProcedureMaterialReadV1(r, tmp, o.Raw, nil)
	if e != nil {
		return e
	}
	if e = staged.Close(); e != nil || !nativeBirthArtifactPlainFileV1(stagePin, 1) || !os.SameFile(created, stagePin) {
		return ErrTaskConflict
	}
	if e = check(-1, -1); e != nil {
		return e
	}
	if e = require(); e != nil {
		return e
	}
	last, e := r.Lstat(tmp)
	if e != nil || !nativeBirthArtifactPlainFileV1(last, 1) || !verifiedProcedureSourceSameV1(stagePin, last, true) {
		return ErrTaskConflict
	}
	if e = a.observe("before_link", c.taskID, o.Ref); e != nil {
		return e
	}
	// Revalidate original authority after the synthetic observation; only
	// current target absence is delegated to the atomic no-replace link.
	if e = check(j, k); e != nil {
		return e
	}
	if e = require(); e != nil {
		return e
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	last, e = r.Lstat(tmp)
	if e != nil || !nativeBirthArtifactPlainFileV1(last, 1) || !verifiedProcedureSourceSameV1(stagePin, last, true) {
		return ErrTaskConflict
	}
	// Atomic no-replace even if an unexpected competitor appears after checks.
	if e = r.Link(tmp, name); e != nil {
		return e
	}
	if e = a.observe("after_link", c.taskID, o.Ref); e != nil {
		return e
	}
	linkedExact := func() bool {
		target, te := r.Lstat(name)
		stage, st := r.Lstat(tmp)
		return te == nil && st == nil && nativeBirthArtifactPlainFileV1(target, 2) && nativeBirthArtifactPlainFileV1(stage, 2) && verifiedProcedureMaterialLinkedSameV1(stagePin, target, 2) && verifiedProcedureMaterialLinkedSameV1(stagePin, stage, 2) && verifiedProcedureMaterialDirCurrentV1(filepath.Join(c.shaPath, prefix), c.prefixes[prefix], r)
	}
	if !linkedExact() || check(j, k) != nil || require() != nil {
		return ErrTaskConflict
	}
	if e = syncAssistantProbeDir(r); e != nil {
		return e
	}
	if !linkedExact() || check(j, k) != nil || require() != nil {
		return ErrTaskConflict
	}
	// Only known successful own same-inode temporary cleanup; unknown retains.
	if e = r.Remove(tmp); e != nil {
		return e
	}
	if e = syncAssistantProbeDir(r); e != nil {
		return e
	}
	o.file, o.FilePin, e = verifiedProcedureMaterialReadV1(r, name, o.Raw, stagePin)
	if e != nil || !nativeBirthArtifactPlainFileV1(o.FilePin, 1) || !c.objectCurrent(o) {
		return ErrTaskConflict
	}
	if e = a.observe("after_confirm", c.taskID, o.Ref); e != nil {
		return e
	}
	if e = check(-1, -1); e != nil {
		return e
	}
	return require()
}
