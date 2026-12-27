//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func reminderControlWaitNeed(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}
func reminderControlWaitSetup(t *testing.T, action string) nativeTodoReminderStorageFixture {
	t.Helper()
	f := nativeTodoReminderStorageSetup(t)
	c, e := f.register(t.Context())
	reminderControlWaitNeed(t, e)
	f.C = c
	if action == "resume" {
		c, e = f.mutate(t.Context(), f.C.Revision, nativeTodoReminderStorageControl("paused"))
		reminderControlWaitNeed(t, e)
		f.C = c
	}
	return f
}
func reminderControlWaitPath(t *testing.T, f nativeTodoReminderStorageFixture) string {
	t.Helper()
	return filepath.Join(f.path(t), nativeTodoReminderName(f.C.MandateID))
}
func reminderControlWaitHold(t *testing.T, p string) *lock.Lock {
	t.Helper()
	info, e := os.Lstat(p + ".lock")
	reminderControlWaitNeed(t, e)
	l, e := lock.AcquireExistingPinned(p+".lock", info)
	reminderControlWaitNeed(t, e)
	return l
}
func reminderControlWaitState(action string) string {
	switch action {
	case "pause":
		return "paused"
	case "resume":
		return "armed"
	default:
		return "revoked"
	}
}
func reminderControlWaitExactTransition(action string, clock func() time.Time, calls *int) func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error {
	return func(c nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, _ *os.Root, _ string) error {
		(*calls)++
		if e := verify(); e != nil {
			return e
		}
		c.Revision++
		c.UpdatedAt = clock().UTC()
		c.State = reminderControlWaitState(action)
		return save(c)
	}
}
func reminderControlWaitApply(ctx context.Context, f nativeTodoReminderStorageFixture, action string, clock func() time.Time, run func(nativeTodoReminderCheckpoint, func(nativeTodoReminderCheckpoint) error, func() error, *os.Root, string) error) (nativeTodoReminderCheckpoint, error) {
	return withNativeTodoReminderControlMutation(ctx, f.State, f.C.MandateID, f.C.Revision, action, clock, run)
}

func TestNativeTodoReminderControlWaitStorageActualSingleRelease(t *testing.T) {
	for _, action := range []string{"pause", "resume", "revoke"} {
		t.Run(action, func(t *testing.T) {
			f := reminderControlWaitSetup(t, action)
			p := reminderControlWaitPath(t, f)
			holder := reminderControlWaitHold(t, p)
			defer holder.Release()
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			oldLock, e := os.Lstat(p + ".lock")
			reminderControlWaitNeed(t, e)
			samples, calls := 0, 0
			relieved := false
			clock := func() time.Time {
				samples++
				// Two actual pre-acquisition verified samples. The third
				// is reached only after actual lock.ErrHeld, not before.
				if samples == 3 {
					reminderControlWaitNeed(t, holder.Release())
					relieved = true
				}
				return time.Now().UTC()
			}
			c, e := reminderControlWaitApply(t.Context(), f, action, clock, reminderControlWaitExactTransition(action, clock, &calls))
			if e != nil || !relieved || calls != 1 || c.Revision != f.C.Revision+1 || c.State != reminderControlWaitState(action) {
				t.Fatal("single original control did not settle after actual held", e, relieved, calls)
			}
			expected := f.C
			expected.Revision = c.Revision
			expected.UpdatedAt = c.UpdatedAt
			expected.State = c.State
			if !reflect.DeepEqual(expected, c) {
				t.Fatal("unrelated original data changed")
			}
			actual, found, e := f.cold(t.Context())
			if e != nil || !found || !reflect.DeepEqual(actual, c) {
				t.Fatal("exact cold", found, e)
			}
			newLock, e := os.Lstat(p + ".lock")
			reminderControlWaitNeed(t, e)
			if !os.SameFile(oldLock, newLock) {
				t.Fatal("lock inode changed")
			}
			after := todoReminderHistoryAcceptanceTree(t, f.State)
			rel, e := filepath.Rel(f.State, p)
			reminderControlWaitNeed(t, e)
			if before[rel] == after[rel] || after[rel] == "" {
				t.Fatal("exact checkpoint not changed")
			}
			delete(before, rel)
			delete(after, rel)
			if !reflect.DeepEqual(before, after) {
				t.Fatal("non-selected file changed")
			}
			t.Log("one actual original lock held then released in first held verification, one callback, one original control revision")
		})
	}
}

func TestNativeTodoReminderControlWaitStorageBusyOnlyAndOldImmediate(t *testing.T) {
	f := reminderControlWaitSetup(t, "pause")
	p := reminderControlWaitPath(t, f)
	holder := reminderControlWaitHold(t, p)
	defer holder.Release()
	before := todoReminderHistoryAcceptanceTree(t, f.State)
	calls := 0
	run := reminderControlWaitExactTransition("pause", time.Now, &calls)
	// Existing unprivileged original mutation/Check helper remains the
	// immediate ErrHeld path, not a retry or control-busy receipt.
	_, e := withNativeTodoReminderMutation(t.Context(), f.State, f.C.MandateID, f.C.Revision, time.Now, run)
	if !errors.Is(e, lock.ErrHeld) || e == errNativeTodoReminderControlBusy || calls != 0 {
		t.Fatal("old path no longer immediate held", e, calls)
	}
	start := time.Now()
	got, e := reminderControlWaitApply(t.Context(), f, "pause", time.Now, run)
	elapsed := time.Since(start)
	if e != errNativeTodoReminderControlBusy || got.MandateID != "" || calls != 0 || elapsed < nativeTodoReminderControlLockWait || elapsed > 3*time.Second {
		t.Fatal("non-exact busy or callback executed", e, calls, elapsed)
	}
	nativePersonalDayJourneyNoWrite(t, f.State, before)
	t.Log("actual lock remains continuously held past bounded monotonic cap; exact bare busy, zero callback/checkpoint writes")
}
func TestNativeTodoReminderControlWaitStorageHeldCauseOnly(t *testing.T) {
	if !nativeTodoReminderControlHeld(lock.ErrHeld) || !nativeTodoReminderControlHeld(errors.Join(lock.ErrHeld, nil)) || !nativeTodoReminderControlHeld(fmt.Errorf("wrapped: %w", lock.ErrHeld)) ||
		nativeTodoReminderControlHeld(errors.Join(lock.ErrHeld, context.Canceled)) || nativeTodoReminderControlHeld(errors.New("same words")) || nativeTodoReminderControlHeld(nil) {
		t.Fatal("sole actual ErrHeld recognition weakened")
	}
}

func TestNativeTodoReminderControlWaitStorageDriftAndTimeWhileHeld(t *testing.T) {
	for _, mode := range []string{"record-samebytes", "writer-revision", "lock-inode", "root", "cancel", "expiry", "regression"} {
		t.Run(mode, func(t *testing.T) {
			f := reminderControlWaitSetup(t, "pause")
			p := reminderControlWaitPath(t, f)
			holder := reminderControlWaitHold(t, p)
			defer holder.Release()
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			raw, e := os.ReadFile(p)
			reminderControlWaitNeed(t, e)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			at := f.C.UpdatedAt.Add(2 * time.Second)
			var advanced *nativeTodoReminderCheckpoint
			samples, calls := 0, 0
			changed := false
			clock := func() time.Time {
				samples++
				if samples != 3 {
					return at
				}
				changed = true
				switch mode {
				case "record-samebytes", "writer-revision":
					root, _, e := openAssistantProbeRoot(f.path(t))
					reminderControlWaitNeed(t, e)
					defer root.Close()
					body := raw
					if mode == "writer-revision" {
						n := f.C
						n.Revision++
						n.State = "paused"
						n.UpdatedAt = at
						body, e = checkpointBytes(filepath.Base(p), n)
						reminderControlWaitNeed(t, e)
						advanced = &n
					}
					// Real competing original lock holder writes; the new
					// control may neither adopt the revision nor its inode.
					reminderControlWaitNeed(t, writeAssistantData(root, filepath.Base(p), body))
				case "lock-inode":
					reminderControlWaitNeed(t, os.Rename(p+".lock", p+".lock.old"))
					reminderControlWaitNeed(t, os.WriteFile(p+".lock", nil, 0600))
				case "root":
					old := f.path(t)
					reminderControlWaitNeed(t, os.Rename(old, old+".old"))
					reminderControlWaitNeed(t, os.Mkdir(old, 0700))
				case "cancel":
					cancel()
				case "expiry":
					at = f.C.Until
				case "regression":
					at = f.C.UpdatedAt.Add(time.Second)
				}
				return at
			}
			got, e := reminderControlWaitApply(ctx, f, "pause", clock, reminderControlWaitExactTransition("pause", clock, &calls))
			if e == nil || e == errNativeTodoReminderControlBusy || got.MandateID != "" || calls != 0 || !changed {
				t.Fatal("unsafe drift was called busy or executed", mode, e, calls, changed)
			}
			if mode == "root" {
				rows, e := os.ReadDir(f.path(t))
				if e != nil || len(rows) != 0 {
					t.Fatal("new root modified", e)
				}
				old, e := os.ReadFile(filepath.Join(f.path(t)+".old", filepath.Base(p)))
				if e != nil || !bytes.Equal(old, raw) {
					t.Fatal("retired root modified", e)
				}
				return
			}
			actual, found, e := f.cold(t.Context())
			if e != nil || !found {
				t.Fatal(found, e)
			}
			want := f.C
			if advanced != nil {
				want = *advanced
			}
			if !reflect.DeepEqual(actual, want) {
				t.Fatal("control changed original on rejected precondition")
			}
			if mode != "writer-revision" && mode != "lock-inode" {
				nativePersonalDayJourneyNoWrite(t, f.State, before)
			}
		})
	}
}

func TestNativeTodoReminderControlWaitStorageAbsolutePublicationFence(t *testing.T) {
	for _, action := range []string{"pause", "resume"} {
		for _, mode := range []string{"first-save-expiry", "second-save-expiry", "first-save-regress", "second-save-regress"} {
			t.Run(action+"/"+mode, func(t *testing.T) {
				f := reminderControlWaitSetup(t, action)
				before := todoReminderHistoryAcceptanceTree(t, f.State)
				at := f.C.Until.Add(-time.Second)
				calls, saveSamples := 0, 0
				clock := func() time.Time {
					if calls == 1 {
						saveSamples++
						if (mode == "first-save-expiry" || mode == "first-save-regress") && saveSamples == 1 ||
							(mode == "second-save-expiry" || mode == "second-save-regress") && saveSamples == 2 {
							if mode == "first-save-expiry" || mode == "second-save-expiry" {
								return f.C.Until
							}
							return at.Add(-time.Nanosecond)
						}
					}
					return at
				}
				run := func(c nativeTodoReminderCheckpoint, save func(nativeTodoReminderCheckpoint) error, verify func() error, _ *os.Root, _ string) error {
					calls++
					if e := verify(); e != nil {
						return e
					}
					c.UpdatedAt = at
					c.Revision++
					c.State = reminderControlWaitState(action)
					return save(c)
				}
				got, e := reminderControlWaitApply(t.Context(), f, action, clock, run)
				if e == nil || e == errNativeTodoReminderControlBusy || got.MandateID != "" || calls != 1 || saveSamples < 1 {
					t.Fatal("expired/regressed prepublish succeeded", e, calls, saveSamples)
				}
				nativePersonalDayJourneyNoWrite(t, f.State, before)
			})
		}
	}
	// Revoke after the original expiry is intentionally still an explicit
	// control authority (old contract); no new check or extension.
	f := reminderControlWaitSetup(t, "revoke")
	at := f.C.Until.Add(time.Second)
	calls := 0
	clock := func() time.Time { return at }
	c, e := reminderControlWaitApply(t.Context(), f, "revoke", clock, reminderControlWaitExactTransition("revoke", clock, &calls))
	if e != nil || calls != 1 || c.State != "revoked" || c.Revision != f.C.Revision+1 {
		t.Fatal("expired revoke narrowed incorrectly", e, calls)
	}
}

func TestNativeTodoReminderControlWaitStorageExactActionOnly(t *testing.T) {
	for _, wrong := range []string{"revoked", "pending", "invalidated"} {
		t.Run(wrong, func(t *testing.T) {
			f := reminderControlWaitSetup(t, "pause")
			before := todoReminderHistoryAcceptanceTree(t, f.State)
			got, e := reminderControlWaitApply(t.Context(), f, "pause", time.Now, nativeTodoReminderStorageControl(wrong))
			if e == nil || e == errNativeTodoReminderControlBusy || got.MandateID != "" {
				t.Fatal("control-only wrapper broadened to other action", e)
			}
			nativePersonalDayJourneyNoWrite(t, f.State, before)
		})
	}
}
