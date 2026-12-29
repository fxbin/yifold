//go:build darwin || linux

// [INPUT]: exact original selected child scope and private directory identities
// captured before any parent claim, plus the original reserved Workflow ID.
// [OUTPUT]: existing pinned workflow FD lease, or HOLD. No Workflow/Task/Run.
// [POS]: never use generic mkdir/open-follow, never adopt a raced creation or
// remove a lock after failure; actual live owner remains separate.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type goalDAGNativeSelectedWorkflowLeaseV1 struct {
	self                *goalDAGNativeSelectedWorkflowLeaseV1
	child               goalDAGObservedScopeV1
	id                  workflow.ID
	dirs                [3]os.FileInfo
	parentRoot, dirRoot *os.Root
	dirInfo, fileInfo   os.FileInfo
	path, name, dbDir   string
	lease               *lock.Lock
}

func goalDAGNativeWorkflowLockPrivateFileV1(info os.FileInfo) bool {
	if info == nil || !info.Mode().IsRegular() || info.Size() != 0 || info.Mode().Perm() != 0600 || info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Uid == uint32(os.Geteuid()) && st.Nlink == 1
}
func goalDAGNativeWorkflowSameV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode()
}

func (p *goalDAGNativeSelectedWorkflowLeaseV1) requireDirs(ctx context.Context) error {
	if ctx == nil || ctx.Err() != nil || p == nil || p.self != p || p.parentRoot == nil || p.path != workflowInstanceLockPath(p.child.scope.StateDir, p.child.hash, p.id) || filepath.Dir(filepath.Dir(p.path)) != p.dbDir || filepath.Base(p.path) != p.name || p.child.recheck() != nil {
		return ErrTaskConflict
	}
	current, e := goalDAGScopedParentDirsV1(p.child)
	if e != nil || !goalDAGScopedSamePinsV1(p.dirs, current) {
		return ErrTaskConflict
	}
	rootInfo, e := p.parentRoot.Stat(".")
	if e != nil || !goalDAGNativeWorkflowSameV1(rootInfo, p.dirs[2]) {
		return ErrTaskConflict
	}
	if p.dirRoot != nil {
		pathInfo, e := projectVerificationPairPrivateDir(filepath.Dir(p.path))
		direct, de := p.parentRoot.Lstat("workflow-locks")
		held, he := p.dirRoot.Stat(".")
		if e != nil || de != nil || he != nil || !goalDAGNativeWorkflowSameV1(p.dirInfo, pathInfo) || !goalDAGNativeWorkflowSameV1(p.dirInfo, direct) || !goalDAGNativeWorkflowSameV1(p.dirInfo, held) {
			return ErrTaskConflict
		}
	}
	return nil
}
func (p *goalDAGNativeSelectedWorkflowLeaseV1) requireFile(ctx context.Context) error {
	if e := p.requireDirs(ctx); e != nil {
		return e
	}
	if p.dirRoot == nil || !goalDAGNativeWorkflowLockPrivateFileV1(p.fileInfo) {
		return ErrTaskConflict
	}
	direct, e := p.dirRoot.Lstat(p.name)
	pathInfo, pe := os.Lstat(p.path)
	resolved, re := filepath.EvalSymlinks(p.path)
	if e != nil || pe != nil || re != nil || resolved != p.path || !goalDAGNativeWorkflowLockPrivateFileV1(direct) || !goalDAGNativeWorkflowLockPrivateFileV1(pathInfo) ||
		!goalDAGNativeWorkflowSameV1(p.fileInfo, direct) || !goalDAGNativeWorkflowSameV1(p.fileInfo, pathInfo) {
		return ErrTaskConflict
	}
	return p.requireDirs(ctx)
}

// Require verifies the original descriptor already held and both anchored
// directories. It never acquires a second lock or authorizes another child.
func (p *goalDAGNativeSelectedWorkflowLeaseV1) Require(ctx context.Context) error {
	if p == nil || p.self != p || p.lease == nil {
		return ErrTaskConflict
	}
	if e := p.requireFile(ctx); e != nil {
		return e
	}
	if e := p.lease.RequireExistingPinned(p.path, p.fileInfo); e != nil {
		return e
	}
	return p.requireFile(ctx)
}

func (p *goalDAGNativeSelectedWorkflowLeaseV1) Release() error {
	if p == nil {
		return nil
	}
	if p.self != p {
		return ErrTaskConflict
	}
	var e error
	if p.lease != nil {
		e = errors.Join(e, p.lease.Release())
		p.lease = nil
	}
	if p.dirRoot != nil {
		e = errors.Join(e, p.dirRoot.Close())
		p.dirRoot = nil
	}
	if p.parentRoot != nil {
		e = errors.Join(e, p.parentRoot.Close())
		p.parentRoot = nil
	}
	return e
}

func acquireGoalDAGNativeSelectedWorkflowLockV1(ctx context.Context, child goalDAGObservedScopeV1, id workflow.ID, dirs [3]os.FileInfo) (*goalDAGNativeSelectedWorkflowLeaseV1, error) {
	return acquireGoalDAGNativeSelectedWorkflowLockObservedV1(ctx, child, id, dirs, nil)
}

// Synthetic fault checkpoint is only an observer of creation boundaries; it
// cannot supply an identity, grant, path or lock descriptor.
func acquireGoalDAGNativeSelectedWorkflowLockObservedV1(ctx context.Context, child goalDAGObservedScopeV1, id workflow.ID, dirs [3]os.FileInfo, checkpoint func(string) error) (out *goalDAGNativeSelectedWorkflowLeaseV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || child.recheck() != nil || len(child.databaseFiles) != 2 || !workflow.IsGoalDAGClaimWorkflowIDV1(id) ||
		workflow.GoalDAGClaimWorkflowIDV1("sha256:"+strings.TrimPrefix(string(id), workflow.GoalDAGClaimWorkflowIDPrefixV1)) != id {
		return nil, ErrTaskConflict
	}
	dbDir := filepath.Dir(workflowDBPath(child.scope.StateDir, child.hash))
	path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
	name := filepath.Base(path)
	if dbDir != filepath.Dir(child.scope.databasePath(child.hash)) || path != filepath.Join(dbDir, "workflow-locks", name) || name == "" || name == "." {
		return nil, ErrTaskConflict
	}
	current, e := goalDAGScopedParentDirsV1(child)
	if e != nil || !goalDAGScopedSamePinsV1(dirs, current) {
		return nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(dbDir)
	if e != nil {
		return nil, e
	}
	p := &goalDAGNativeSelectedWorkflowLeaseV1{child: child, id: id, dirs: dirs, parentRoot: root, path: path, name: name, dbDir: dbDir}
	p.self = p
	defer func() {
		if out == nil {
			retErr = errors.Join(retErr, p.Release())
		}
	}()
	if e = p.requireDirs(ctx); e != nil {
		return nil, e
	}
	info, e := root.Lstat("workflow-locks")
	if errors.Is(e, os.ErrNotExist) {
		if checkpoint != nil {
			if e = checkpoint("before_mkdir"); e != nil {
				return nil, e
			}
		}
		if e = p.requireDirs(ctx); e != nil {
			return nil, e
		}
		// Exclusive mkdir; an appeared object is never adopted after absence.
		if e = root.Mkdir("workflow-locks", 0700); e != nil {
			return nil, e
		}
		info, e = root.Lstat("workflow-locks")
	}
	if e != nil || info == nil || !info.IsDir() {
		return nil, ErrTaskConflict
	}
	pathInfo, e := projectVerificationPairPrivateDir(filepath.Dir(path))
	if e != nil || !goalDAGNativeWorkflowSameV1(info, pathInfo) {
		return nil, ErrTaskConflict
	}
	dirRoot, e := root.OpenRoot("workflow-locks")
	if e != nil {
		return nil, e
	}
	p.dirRoot, p.dirInfo = dirRoot, info
	if e = p.requireDirs(ctx); e != nil {
		return nil, e
	}
	fileInfo, e := dirRoot.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		if checkpoint != nil {
			if e = checkpoint("before_create"); e != nil {
				return nil, e
			}
		}
		if e = p.requireDirs(ctx); e != nil {
			return nil, e
		}
		// The original private directory descriptor owns O_EXCL; no follow or
		// overwrite, even if the derived path appeared after absence.
		f, e := dirRoot.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if e != nil {
			return nil, e
		}
		created, ce := f.Stat()
		closeErr := f.Close()
		if ce != nil || closeErr != nil || !goalDAGNativeWorkflowLockPrivateFileV1(created) {
			return nil, errors.Join(ErrTaskConflict, ce, closeErr)
		}
		fileInfo, e = dirRoot.Lstat(name)
		if e != nil || !goalDAGNativeWorkflowSameV1(created, fileInfo) {
			return nil, ErrTaskConflict
		}
	}
	if e != nil || !goalDAGNativeWorkflowLockPrivateFileV1(fileInfo) {
		return nil, ErrTaskConflict
	}
	p.fileInfo = fileInfo
	if checkpoint != nil {
		if e = checkpoint("before_acquire"); e != nil {
			return nil, e
		}
	}
	if e = p.requireFile(ctx); e != nil {
		return nil, e
	}
	lease, e := lock.AcquireExistingPinned(path, fileInfo)
	if e != nil {
		return nil, e
	}
	p.lease = lease
	if e = p.Require(ctx); e != nil {
		return nil, e
	}
	return p, nil
}
