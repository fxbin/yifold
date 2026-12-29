//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func b259OriginalSelectedChild(t *testing.T) (b219Fixture, goalDAGObservedScopeV1, workflow.ID, [3]os.FileInfo) {
	t.Helper()
	b, _, _ := b251ActualPrepared(t)
	row, child := b232Child(t, b, task.ID(b.roster.Members[0].Subject.TaskID))
	pins, e := goalDAGScopedParentDirsV1(child)
	if e != nil {
		t.Fatal(e)
	}
	return b, child, workflow.ID(row.WorkflowBinding.WorkflowID), pins
}

func TestGoalDAGNativeSelectedWorkflowLockB259OutsideSymlink(t *testing.T) {
	_, child, id, pins := b259OriginalSelectedChild(t)
	path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
	outside, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(outside, filepath.Dir(path)); e != nil {
		t.Fatal(e)
	}
	lease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), child, id, pins)
	if lease != nil {
		lease.Release()
	}
	if e == nil {
		t.Error("old generic lock followed original Workflow lock directory symlink")
	}
	entries, e := os.ReadDir(outside)
	if e != nil || len(entries) != 0 {
		t.Fatal("outside synthetic directory changed", e, len(entries))
	}
}

func TestGoalDAGNativeSelectedWorkflowLockB259ExactOriginalLease(t *testing.T) {
	b, child, id, pins := b259OriginalSelectedChild(t)
	path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
	before := b198SnapshotV1(t, b.f.scopes()...)
	lease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), child, id, pins)
	if e != nil || lease == nil || lease.Require(t.Context()) != nil {
		t.Fatal("original selected workflow lease", e)
	}
	file, e := os.Lstat(path)
	if e != nil || !goalDAGNativeWorkflowLockPrivateFileV1(file) {
		t.Fatal("private original lock", e)
	}
	dir, e := projectVerificationPairPrivateDir(filepath.Dir(path))
	if e != nil || !os.SameFile(dir, lease.dirInfo) {
		t.Fatal("private original lock directory", e)
	}
	second, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), child, id, pins)
	if second != nil || !errors.Is(e, lock.ErrHeld) {
		t.Fatal("held original lock was not exclusive", e)
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	if e = lease.Require(t.Context()); e == nil {
		t.Fatal("released lease still usable")
	}
	again, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), child, id, pins)
	if e != nil || again == nil || !os.SameFile(file, again.fileInfo) || again.Require(t.Context()) != nil {
		t.Fatal("known existing exact lock", e)
	}
	if e = again.Release(); e != nil {
		t.Fatal(e)
	}
	after := b198SnapshotV1(t, b.f.scopes()...)
	for _, p := range []string{path, filepath.Dir(path), filepath.Dir(filepath.Dir(path))} {
		delete(before, p)
		delete(after, p)
	}
	if !reflect.DeepEqual(before, after) || goalDAGAttachmentChildHistoryClearV1(t.Context(), child) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
		t.Fatal("selected lock touched non-lock state")
	}
}

func TestGoalDAGNativeSelectedWorkflowLockB259RejectAliasesAndModes(t *testing.T) {
	for _, kind := range []string{"leaf symlink", "leaf hardlink", "world readable directory", "world readable file", "nonempty file", "foreign parent pins", "invalid Workflow ID", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			b, child, id, pins := b259OriginalSelectedChild(t)
			path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
			dir := filepath.Dir(path)
			outside, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			foreign := filepath.Join(outside, "foreign")
			ctx := t.Context()
			switch kind {
			case "leaf symlink", "leaf hardlink":
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(foreign, []byte(""), 0600); e != nil {
					t.Fatal(e)
				}
				if kind == "leaf symlink" {
					e = os.Symlink(foreign, path)
				} else {
					e = os.Link(foreign, path)
				}
				if e != nil {
					t.Fatal(e)
				}
			case "world readable directory":
				if e = os.Mkdir(dir, 0755); e != nil {
					t.Fatal(e)
				}
			case "world readable file", "nonempty file":
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				mode := os.FileMode(0644)
				var raw []byte
				if kind == "nonempty file" {
					mode = 0600
					raw = []byte("not an original lock")
				}
				if e = os.WriteFile(path, raw, mode); e != nil {
					t.Fatal(e)
				}
			case "foreign parent pins":
				_, other := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
				pins, e = goalDAGScopedParentDirsV1(other)
				if e != nil {
					t.Fatal(e)
				}
			case "invalid Workflow ID":
				id = workflow.NewID()
			case "cancelled":
				c, cancel := context.WithCancel(ctx)
				cancel()
				ctx = c
			}
			// Avoid dereferencing symlinks in the snapshot helper; inspect the exact
			// directory entries/metadata and outside target independently instead.
			before, e := os.Lstat(dir)
			if e != nil && !os.IsNotExist(e) {
				t.Fatal(e)
			}
			fileBefore, fe := os.Lstat(path)
			if fe != nil && !os.IsNotExist(fe) {
				t.Fatal(fe)
			}
			lease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(ctx, child, id, pins)
			if lease != nil || e == nil {
				if lease != nil {
					lease.Release()
				}
				t.Fatal("foreign selected lock path accepted", e)
			}
			after, ae := os.Lstat(dir)
			if (before == nil) != (after == nil) || before != nil && !goalDAGNativeWorkflowSameV1(before, after) || ae != nil && !os.IsNotExist(ae) {
				t.Fatal("rejected dir changed")
			}
			fileAfter, fae := os.Lstat(path)
			if (fileBefore == nil) != (fileAfter == nil) || fileBefore != nil && !goalDAGNativeWorkflowSameV1(fileBefore, fileAfter) || fae != nil && !os.IsNotExist(fae) {
				t.Fatal("rejected file changed")
			}
			entries, oe := os.ReadDir(outside)
			if oe != nil {
				t.Fatal(oe)
			}
			if kind == "leaf symlink" || kind == "leaf hardlink" {
				body, re := os.ReadFile(foreign)
				if re != nil || len(body) != 0 || len(entries) != 1 {
					t.Fatal("outside target changed", re)
				}
			} else if len(entries) != 0 {
				t.Fatal("outside target created")
			}
			if goalDAGAttachmentChildHistoryClearV1(t.Context(), child) != nil || goalDAGAttachmentNoJournalV1(child) != nil {
				t.Fatal("rejected lock mutated workflow/run")
			}
		})
	}
}

func TestGoalDAGNativeSelectedWorkflowLockB259RacedCreationNoAdoption(t *testing.T) {
	for _, kind := range []string{"directory appears", "file appears", "file replaced", "directory replaced"} {
		t.Run(kind, func(t *testing.T) {
			_, child, id, pins := b259OriginalSelectedChild(t)
			path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
			directory := filepath.Dir(path)
			outside, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			injected := false
			lease, e := acquireGoalDAGNativeSelectedWorkflowLockObservedV1(t.Context(), child, id, pins, func(phase string) error {
				var e error
				switch {
				case kind == "directory appears" && phase == "before_mkdir":
					e = os.Mkdir(directory, 0700)
				case kind == "file appears" && phase == "before_create":
					e = os.WriteFile(path, []byte("foreign raced lock"), 0600)
				case kind == "file replaced" && phase == "before_acquire":
					if e = os.Rename(path, path+".retained"); e == nil {
						e = os.WriteFile(path, nil, 0600)
					}
				case kind == "directory replaced" && phase == "before_create":
					if e = os.Rename(directory, directory+".retained"); e == nil {
						e = os.Symlink(outside, directory)
					}
				default:
					return nil
				}
				injected = e == nil
				return e
			})
			if !injected || e == nil || lease != nil {
				if lease != nil {
					lease.Release()
				}
				t.Fatal("raced object adopted", e)
			}
			entries, e := os.ReadDir(outside)
			if e != nil || len(entries) != 0 {
				t.Fatal("outside lock created", e)
			}
			switch kind {
			case "directory appears":
				if _, e = os.Lstat(path); !os.IsNotExist(e) {
					t.Fatal("raced directory adopted")
				}
			case "file appears":
				raw, e := os.ReadFile(path)
				if e != nil || string(raw) != "foreign raced lock" {
					t.Fatal("raced file overwritten", e)
				}
			case "file replaced":
				a, e := os.Lstat(path)
				if e != nil {
					t.Fatal(e)
				}
				b, e := os.Lstat(path + ".retained")
				if e != nil || os.SameFile(a, b) {
					t.Fatal("raced replacement/retained file lost", e)
				}
			case "directory replaced":
				if _, e = os.Lstat(filepath.Join(directory+".retained", filepath.Base(path))); !os.IsNotExist(e) {
					t.Fatal("write after directory path drift")
				}
			}
		})
	}
}

func TestGoalDAGNativeSelectedWorkflowLockB259HeldDescriptorPathReplacement(t *testing.T) {
	_, child, id, pins := b259OriginalSelectedChild(t)
	lease, e := acquireGoalDAGNativeSelectedWorkflowLockV1(t.Context(), child, id, pins)
	if e != nil {
		t.Fatal(e)
	}
	path := workflowInstanceLockPath(child.scope.StateDir, child.hash, id)
	if e = os.Rename(path, path+".retained"); e != nil {
		lease.Release()
		t.Fatal(e)
	}
	if e = os.WriteFile(path, nil, 0600); e != nil {
		lease.Release()
		t.Fatal(e)
	}
	if e = lease.Require(t.Context()); e == nil {
		lease.Release()
		t.Fatal("held descriptor accepted replacement path")
	}
	if e = lease.Release(); e != nil {
		t.Fatal(e)
	}
	a, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.Lstat(path + ".retained")
	if e != nil || os.SameFile(a, b) {
		t.Fatal("held lock release removed replacement/retained file", e)
	}
}
