// [INPUT]: Explicit literal physical workspace/state of an ordinary accepted-Join Task.
// [OUTPUT]: Same existing task database and workspace lease; no additional registry.
package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

const acceptedJoinLiteralEntryLimitV1 = 4096

// Only directory-entry names of the explicitly selected path's parents are
// observed. No unrelated file content, recursion or directory listing output.
func acceptedJoinLiteralNameV1(root *os.Root, name string) bool {
	if root == nil || name == "" || name == "." || name == ".." || filepath.Base(name) != name {
		return false
	}
	dir, e := root.Open(".")
	if e != nil {
		return false
	}
	defer dir.Close()
	seen := 0
	for {
		entries, e := dir.ReadDir(128)
		if e != nil && !errors.Is(e, io.EOF) {
			return false
		}
		for _, entry := range entries {
			seen++
			if seen > acceptedJoinLiteralEntryLimitV1 {
				return false
			}
			if entry.Name() == name {
				return true
			}
		}
		if errors.Is(e, io.EOF) {
			return false
		}
	}
}
func acceptedJoinLiteralDirectoryV1(path string) (os.FileInfo, error) {
	canonical, expected, e := reviewedSkillPhysicalDirectory(path)
	if e != nil || canonical != path {
		return nil, ErrTaskConflict
	}
	volume := filepath.VolumeName(path) + string(os.PathSeparator)
	relative := strings.TrimPrefix(path, volume)
	if relative == "" || relative == path {
		return nil, ErrTaskConflict
	}
	root, e := os.OpenRoot(volume)
	if e != nil {
		return nil, e
	}
	defer func() { _ = root.Close() }()
	for _, part := range strings.Split(relative, string(os.PathSeparator)) {
		if !acceptedJoinLiteralNameV1(root, part) {
			return nil, ErrTaskConflict
		}
		before, e := root.Lstat(part)
		if e != nil || !before.IsDir() {
			return nil, ErrTaskConflict
		}
		child, e := root.OpenRoot(part)
		if e != nil {
			return nil, e
		}
		actual, e := child.Stat(".")
		if e != nil || !actual.IsDir() || !os.SameFile(before, actual) {
			_ = child.Close()
			return nil, ErrTaskConflict
		}
		_ = root.Close()
		root = child
	}
	actual, e := root.Stat(".")
	if e != nil || !os.SameFile(expected, actual) || !reviewedSkillSameDirectory(path, expected) {
		return nil, ErrTaskConflict
	}
	return expected, nil
}

type acceptedJoinTaskStoreAnchorV1 struct {
	scope builderParallelScopeV1
	roots []*os.Root
	infos []os.FileInfo
	parts []string
}

func (a *acceptedJoinTaskStoreAnchorV1) close() {
	for i := len(a.roots) - 1; i >= 0; i-- {
		_ = a.roots[i].Close()
	}
}
func (a *acceptedJoinTaskStoreAnchorV1) leaf() *os.Root { return a.roots[len(a.roots)-1] }
func (a *acceptedJoinTaskStoreAnchorV1) current() bool {
	w, e := acceptedJoinLiteralDirectoryV1(a.scope.scope.Workspace)
	if e != nil || !os.SameFile(w, a.scope.workspaceInfo) {
		return false
	}
	st, e := acceptedJoinLiteralDirectoryV1(a.scope.scope.StateDir)
	if e != nil || !os.SameFile(st, a.scope.stateInfo) || !detachedObservationDirectoryInfo(st) {
		return false
	}
	for i, r := range a.roots {
		actual, e := r.Stat(".")
		if e != nil || !detachedObservationDirectoryInfo(actual) || !os.SameFile(a.infos[i], actual) {
			return false
		}
		if i > 0 {
			parent := a.roots[i-1]
			name := a.parts[i-1]
			current, e := parent.Lstat(name)
			if e != nil || !detachedObservationDirectoryInfo(current) || !os.SameFile(current, actual) || !acceptedJoinLiteralNameV1(parent, name) {
				return false
			}
		}
	}
	return true
}
func openAcceptedJoinTaskStoreV1(s builderParallelScopeV1, create bool) (*acceptedJoinTaskStoreAnchorV1, error) {
	info, e := acceptedJoinLiteralDirectoryV1(s.scope.StateDir)
	if e != nil || !detachedObservationDirectoryInfo(info) || !os.SameFile(info, s.stateInfo) {
		return nil, ErrTaskConflict
	}
	base, e := os.OpenRoot(s.scope.StateDir)
	if e != nil {
		return nil, e
	}
	a := &acceptedJoinTaskStoreAnchorV1{scope: s, roots: []*os.Root{base}, infos: []os.FileInfo{info}, parts: []string{"workspaces", safeWorkspaceDir(s.hash)}}
	fail := func(e error) (*acceptedJoinTaskStoreAnchorV1, error) { a.close(); return nil, e }
	for _, part := range a.parts {
		if !a.current() {
			return fail(ErrTaskConflict)
		}
		parent := a.leaf()
		before, e := parent.Lstat(part)
		if errors.Is(e, os.ErrNotExist) {
			if !create {
				if _, again := parent.Lstat(part); errors.Is(again, os.ErrNotExist) && a.current() {
					return fail(os.ErrNotExist)
				}
				return fail(ErrTaskConflict)
			}
			if e = parent.Mkdir(part, 0700); e != nil && !errors.Is(e, os.ErrExist) {
				return fail(e)
			}
			if e = syncAssistantProbeDir(parent); e != nil {
				return fail(e)
			}
			before, e = parent.Lstat(part)
		}
		if e != nil || !detachedObservationDirectoryInfo(before) || !acceptedJoinLiteralNameV1(parent, part) {
			return fail(ErrTaskConflict)
		}
		child, e := parent.OpenRoot(part)
		if e != nil {
			return fail(e)
		}
		actual, e := child.Stat(".")
		if e != nil || !detachedObservationDirectoryInfo(actual) || !os.SameFile(before, actual) {
			_ = child.Close()
			return fail(ErrTaskConflict)
		}
		a.roots = append(a.roots, child)
		a.infos = append(a.infos, before)
	}
	if !a.current() {
		return fail(ErrTaskConflict)
	}
	return a, nil
}

func (a *acceptedJoinTaskStoreAnchorV1) privateFile(name string, create bool) (os.FileInfo, error) {
	if !a.current() {
		return nil, ErrTaskConflict
	}
	leaf := a.leaf()
	info, e := leaf.Lstat(name)
	if errors.Is(e, os.ErrNotExist) && create {
		f, ce := leaf.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if ce == nil {
			ce = errors.Join(f.Sync(), f.Close(), syncAssistantProbeDir(leaf))
		}
		if ce != nil && !errors.Is(ce, os.ErrExist) {
			return nil, ce
		}
		info, e = leaf.Lstat(name)
	}
	if errors.Is(e, os.ErrNotExist) && !create {
		if _, again := leaf.Lstat(name); errors.Is(again, os.ErrNotExist) && a.current() {
			return nil, os.ErrNotExist
		}
		return nil, ErrTaskConflict
	}
	if e != nil || !detachedObservationFileInfo(info) || !acceptedJoinLiteralNameV1(leaf, name) || !a.current() {
		return nil, ErrTaskConflict
	}
	return info, nil
}
func (a *acceptedJoinTaskStoreAnchorV1) acquire() (*lock.Lock, os.FileInfo, error) {
	info, e := a.privateFile("run.lock", true)
	if e != nil {
		return nil, nil, e
	}
	lease, e := lock.AcquireExistingPinned(workspaceLockPath(a.scope.scope.StateDir, a.scope.hash), info)
	if e != nil {
		return nil, nil, e
	}
	if !a.fileCurrent("run.lock", info) {
		_ = lease.Release()
		return nil, nil, ErrTaskConflict
	}
	return lease, info, nil
}
func (a *acceptedJoinTaskStoreAnchorV1) fileCurrent(name string, want os.FileInfo) bool {
	f, e := a.privateFile(name, false)
	return e == nil && os.SameFile(f, want)
}
func (a *acceptedJoinTaskStoreAnchorV1) noDBSidecars() bool {
	if !a.current() {
		return false
	}
	for _, suffix := range []string{"-journal", "-wal", "-shm"} {
		if _, e := a.leaf().Lstat("tasks.db" + suffix); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return a.current()
}
