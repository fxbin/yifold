//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/domain"
)

// The second pass is a new, explicit authorization of only B, not a
// resurrection of the old host grant, its timing or its in-memory watch.
func b101FreshRemainingArgs(q *b100SupervisorFixture, extra ...string) []string {
	f, v := q.g.f, q.prepared[1]
	b := v.WorkflowBinding
	args := []string{"runtime-host", "service", "supervise", "--workspace", f.workspace, "--state-dir", f.state, "--config", f.config,
		"--timeout", "90s", "--wait-accepted", "--task", fmt.Sprintf("%s:%d:%s:%d", v.ID, v.Revision, b.WorkflowID, b.DefinitionRevision)}
	return append(args, extra...)
}

func b101FreshRemainingCommand(ctx context.Context, q *b100SupervisorFixture, extra ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, q.g.f.binary, b101FreshRemainingArgs(q, extra...)...)
	c.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	return c
}

func b101SupervisorReceipt(t *testing.T, q *b100SupervisorFixture, hostID string) app.RuntimeHostServiceStatus {
	t.Helper()
	v := twoRoundJSON[app.RuntimeHostServiceStatus](t, []byte(q.control(t, "status", hostID, "--json")))
	if v.HostID != hostID || !v.ScopeRecorded || !v.SlotStopSupported || v.SelectedTask != nil {
		t.Fatal("not original ordinary supervisor receipt", v)
	}
	return v
}

func b101OriginalSlot(t *testing.T, slot app.RuntimeHostServiceSlot, index int, v app.TaskView, attempted bool, outcome string) {
	t.Helper()
	b := v.WorkflowBinding
	if b == nil || slot.Index != index || slot.Task != v.ID || slot.Revision != v.Revision || slot.Workflow != b.WorkflowID ||
		slot.DefinitionRevision != b.DefinitionRevision || slot.AttemptRecorded != attempted || slot.Outcome != outcome {
		t.Fatal("unexpected exact original slot receipt", slot)
	}
}

type b101ControlFile struct {
	info os.FileInfo
	body []byte
}

type b101ControlSnapshot struct {
	root  os.FileInfo
	files map[string]b101ControlFile
}

func b101OpenControlBase(t *testing.T, q *b100SupervisorFixture) *os.Root {
	t.Helper()
	scope, err := app.ResolveRuntimeHostControlScope(q.g.f.workspace, q.g.f.state)
	if err != nil {
		t.Fatal(err)
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		t.Fatal(err)
	}
	return base
}

func b101RootEntries(t *testing.T, root *os.Root) []os.DirEntry {
	t.Helper()
	dir, err := root.Open(".")
	if err != nil {
		t.Fatal(err)
	}
	entries, readErr := dir.ReadDir(-1)
	if err := errors.Join(readErr, dir.Close()); err != nil {
		t.Fatal(err)
	}
	return entries
}

func b101HostIDs(t *testing.T, q *b100SupervisorFixture, ids ...string) {
	t.Helper()
	base := b101OpenControlBase(t, q)
	defer base.Close()
	var actual []string
	for _, entry := range b101RootEntries(t, base) {
		if !entry.IsDir() || !app.ValidRuntimeHostControlID(entry.Name()) {
			t.Fatal("unexpected original control-base entry", entry.Name())
		}
		actual = append(actual, entry.Name())
	}
	sort.Strings(actual)
	expected := append([]string(nil), ids...)
	sort.Strings(expected)
	if !reflect.DeepEqual(actual, expected) {
		t.Fatal("unexpected new or removed host", actual, expected)
	}
}

func b101ReadControl(t *testing.T, q *b100SupervisorFixture, id string) b101ControlSnapshot {
	t.Helper()
	base := b101OpenControlBase(t, q)
	defer base.Close()
	root, info, err := app.OpenRuntimeHostPrivateDirectory(base, id)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	snapshot := b101ControlSnapshot{root: info, files: map[string]b101ControlFile{}}
	for _, entry := range b101RootEntries(t, root) {
		fi, err := root.Lstat(entry.Name())
		if err != nil || !fi.Mode().IsRegular() || fi.Mode().Perm() != 0600 || fi.Size() > 8192 {
			t.Fatal("unexpected own host receipt type", entry.Name(), err)
		}
		raw, err := root.ReadFile(entry.Name())
		if err != nil || int64(len(raw)) != fi.Size() {
			t.Fatal("original receipt read", entry.Name(), err)
		}
		snapshot.files[entry.Name()] = b101ControlFile{info: fi, body: raw}
	}
	return snapshot
}

func (prior b101ControlSnapshot) assertSame(t *testing.T, actual b101ControlSnapshot) {
	t.Helper()
	if !os.SameFile(prior.root, actual.root) || prior.root.Mode() != actual.root.Mode() || len(prior.files) != len(actual.files) {
		t.Fatal("original stopped host directory changed")
	}
	for name, file := range prior.files {
		got, ok := actual.files[name]
		if !ok || !os.SameFile(got.info, file.info) || got.info.Mode() != file.info.Mode() || !bytes.Equal(got.body, file.body) {
			t.Fatal("original stopped host receipt changed", name)
		}
	}
}

func b101StartFreshB(t *testing.T, q *b100SupervisorFixture) (*boundedWatchProcessV3, *boundedWatchProgressV3) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{q.prepared[1].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	out := &boundedWatchProgressV3{}
	w.cmd = b101FreshRemainingCommand(ctx, q)
	w.cmd.Stdout, w.cmd.Stderr = out, w.progress
	if err := w.cmd.Start(); err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() { w.err = w.cmd.Wait(); close(w.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-w.done:
		case <-time.After(5 * time.Second):
			t.Error("own fresh separate supervisor did not exit")
		}
	})
	w.wait(t, q.prepared[1].ID)
	return w, out
}

func b101ExpectDenied(t *testing.T, cmd *exec.Cmd) {
	t.Helper()
	raw, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != cli.ExitDenied ||
		!strings.Contains(string(raw), "Preflight blocked") || strings.Contains(string(raw), "host control:") {
		t.Fatal("existing exact stale/attached first-start refusal not observed", err, string(raw))
	}
}

func b101PriorJournals(t *testing.T, prior, actual map[domain.RunID][]domain.Event) {
	t.Helper()
	for id, events := range prior {
		if !reflect.DeepEqual(actual[id], events) {
			t.Fatal("historical original accepted A Journal changed", id)
		}
	}
}

func TestB101StoppedSupervisorFreshExplicitRemainingActualE2E(t *testing.T) {
	for _, mode := range []string{"explicit-stop", "caller-killed-then-stop"} {
		t.Run(mode, func(t *testing.T) {
			q := newB100SupervisorFixture(t)
			g, f := q.g, q.g.f
			original, out := b100StartSupervisorWait(t, q)
			originalA := q.waiting(t, 0)
			b := q.prepared[1]
			originalHead := f.git(t, "rev-parse", "HEAD")
			initialJournals := g.journals(t, 1)
			q.count(t, 2, 0, 0, 0)
			oldID := b100SupervisorID(t, out.text())
			b101HostIDs(t, q, oldID)
			before := b101SupervisorReceipt(t, q, oldID)
			if before.StopRequestRecorded || before.CloseRecorded || before.SupervisorExitCode != nil || len(before.Slots) != 2 {
				t.Fatal("unexpected original live observation", before)
			}
			b101OriginalSlot(t, before.Slots[0], 1, q.prepared[0], true, "")
			b101OriginalSlot(t, before.Slots[1], 2, b, false, "")
			oldRawBefore := b101ReadControl(t, q, oldID)
			switch mode {
			case "explicit-stop":
				q.control(t, "stop", oldID, "--expect-slot", "1")
				q.assertStopped(t, original, out, b, cli.ExitCancelled)
			case "caller-killed-then-stop":
				// Only our actual test-owned child. No production PID/liveness
				// inference and no fabricated closure/outcome.
				if err := original.cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				select {
				case <-original.done:
				case <-time.After(10 * time.Second):
					t.Fatal("own original child not reaped")
				}
				var exit *exec.ExitError
				if !errors.As(original.err, &exit) || exit.ExitCode() == 0 {
					t.Fatal("original physical kill not observed", original.err)
				}
				cold := b101SupervisorReceipt(t, q, oldID)
				if !reflect.DeepEqual(before, cold) {
					t.Fatal("abrupt exit invented original receipt", cold)
				}
				oldRawBefore.assertSame(t, b101ReadControl(t, q, oldID))
				q.control(t, "stop", oldID, "--expect-slot", "1")
			}
			stopped := b101SupervisorReceipt(t, q, oldID)
			if !stopped.StopRequestRecorded || len(stopped.Slots) != 2 {
				t.Fatal("no original exact old stop fence", stopped)
			}
			if mode == "explicit-stop" {
				if !stopped.CloseRecorded || stopped.SupervisorExitCode == nil || *stopped.SupervisorExitCode != cli.ExitCancelled {
					t.Fatal("old graceful receipt", stopped)
				}
				b101OriginalSlot(t, stopped.Slots[0], 1, q.prepared[0], true, "requires_readback")
			} else {
				if stopped.CloseRecorded || stopped.SupervisorExitCode != nil {
					t.Fatal("killed old process fabricated closure", stopped)
				}
				b101OriginalSlot(t, stopped.Slots[0], 1, q.prepared[0], true, "")
			}
			b101OriginalSlot(t, stopped.Slots[1], 2, b, false, "")
			old := b101ReadControl(t, q, oldID)
			if !reflect.DeepEqual(originalA, f.get(t, originalA.ID)) || !reflect.DeepEqual(b, f.get(t, b.ID)) ||
				!reflect.DeepEqual(initialJournals, g.journals(t, 1)) || f.git(t, "rev-parse", "HEAD") != originalHead || f.git(t, "status", "--porcelain") != "" {
				t.Fatal("old fence changed original approval/Journal or physical workspace")
			}
			q.count(t, 2, 0, 0, 0)
			q.approveAndAccept(t, 0, func() {
				if !reflect.DeepEqual(b, f.get(t, b.ID)) {
					t.Fatal("unselected original B moved after old A workflow gate")
				}
				q.count(t, 3, 2, 0, 0)
			})
			a := f.get(t, originalA.ID)
			if a.State != task.Completed || a.Completion == nil || a.Workflow.Verification.WorkerRunID != originalA.Workflow.PendingApproval.RunID ||
				a.Revision != originalA.Revision+1 || a.Completion.RunID != a.Workflow.Verification.ReviewRunID {
				t.Fatal("original A not separately accepted", a)
			}
			acceptedA := g.journals(t, 3)
			headA := f.git(t, "rev-parse", "HEAD")
			if headA == originalHead || f.git(t, "status", "--porcelain") != "" {
				t.Fatal("independently accepted A Git changed unexpectedly")
			}
			verifyOld := func(t *testing.T) {
				t.Helper()
				if !reflect.DeepEqual(stopped, b101SupervisorReceipt(t, q, oldID)) {
					t.Fatal("old supervisor unexpectedly advanced")
				}
				old.assertSame(t, b101ReadControl(t, q, oldID))
				if !reflect.DeepEqual(a, f.get(t, a.ID)) {
					t.Fatal("original independently accepted A changed")
				}
			}
			verifyOld(t)
			assertUntouchedB := func() {
				t.Helper()
				if !reflect.DeepEqual(b, f.get(t, b.ID)) || !reflect.DeepEqual(acceptedA, g.journals(t, 3)) ||
					f.git(t, "rev-parse", "HEAD") != headA || f.git(t, "status", "--porcelain") != "" {
					t.Fatal("fresh preflight or stale selection changed original tasks")
				}
				q.count(t, 3, 2, 0, 0)
				b101HostIDs(t, q, oldID)
				verifyOld(t)
			}
			assertUntouchedB()
			// Actual existing refusal, not a fake missing flag or a claim
			// this historical old authorization can be reconstructed.
			b101ExpectDenied(t, q.command(t.Context(), "--wait-accepted", "--check-only"))
			b101ExpectDenied(t, q.command(t.Context(), "--wait-accepted"))
			assertUntouchedB()
			// Explicit new scope, only originally untouched B. Its original
			// prepared cap has not changed; fresh timeout is separate.
			preview, err := b101FreshRemainingCommand(t.Context(), q, "--check-only").CombinedOutput()
			if err != nil || !strings.Contains(string(preview), fmt.Sprintf("slot 1: task %s workflow %s request limit 5", b.ID, b.WorkflowBinding.WorkflowID)) ||
				!strings.Contains(string(preview), "Preflight passed") || strings.Contains(string(preview), string(a.ID)) {
				t.Fatal("separate explicit B-only read-only preflight", err, string(preview))
			}
			assertUntouchedB()
			fresh, freshOut := b101StartFreshB(t, q)
			newID := b100SupervisorID(t, freshOut.text())
			if oldID == newID {
				t.Fatal("old host authorization resurrected")
			}
			freshStatus := b101SupervisorReceipt(t, q, newID)
			if len(freshStatus.Slots) != 1 || freshStatus.StopRequestRecorded || freshStatus.CloseRecorded || freshStatus.SupervisorExitCode != nil {
				t.Fatal("not new independent B-only host", freshStatus)
			}
			b101OriginalSlot(t, freshStatus.Slots[0], 1, b, true, "")
			b101HostIDs(t, q, oldID, newID)
			bWaiting := q.waiting(t, 1)
			if bWaiting.Revision != b.Revision+1 || bWaiting.WorkflowBinding.MaxModelRequests != 5 {
				t.Fatal("new B first start changed frozen cap/revision", bWaiting)
			}
			bWaitingRuns := g.journals(t, 4)
			b101PriorJournals(t, acceptedA, bWaitingRuns)
			q.count(t, 3, 2, 2, 0)
			b101ExpectDenied(t, b101FreshRemainingCommand(t.Context(), q, "--check-only"))
			b101ExpectDenied(t, b101FreshRemainingCommand(t.Context(), q))
			if !reflect.DeepEqual(bWaiting, f.get(t, b.ID)) || !reflect.DeepEqual(bWaitingRuns, g.journals(t, 4)) ||
				f.git(t, "rev-parse", "HEAD") != headA || f.git(t, "status", "--porcelain") != "" {
				t.Fatal("attached B duplicate moved original state")
			}
			q.count(t, 3, 2, 2, 0)
			b101HostIDs(t, q, oldID, newID)
			verifyOld(t)
			q.approveAndAccept(t, 1, func() { fresh.still(t); q.count(t, 3, 2, 3, 2) })
			select {
			case <-fresh.done:
			case <-time.After(20 * time.Second):
				t.Fatal("own separate B-only supervisor did not finish")
			}
			if fresh.err != nil || !strings.Contains(freshOut.text(), "slot 1:") || !strings.Contains(freshOut.text(), " completed") || strings.Contains(freshOut.text(), "slot 2:") {
				t.Fatal("new independent B-only pass did not complete", fresh.err, freshOut.text(), fresh.progress.text())
			}
			finalB := f.get(t, b.ID)
			if finalB.State != task.Completed || finalB.Completion == nil || finalB.Workflow.Verification.WorkerRunID != bWaiting.Workflow.PendingApproval.RunID || finalB.Revision != bWaiting.Revision+1 {
				t.Fatal("B was not independently accepted under its one original fresh first-start", finalB)
			}
			newFinal := b101SupervisorReceipt(t, q, newID)
			if !newFinal.CloseRecorded || newFinal.StopRequestRecorded || newFinal.SupervisorExitCode == nil || *newFinal.SupervisorExitCode != cli.ExitOK || len(newFinal.Slots) != 1 {
				t.Fatal("new B-only final receipt", newFinal)
			}
			b101OriginalSlot(t, newFinal.Slots[0], 1, b, true, "completed")
			finalRuns := g.journals(t, 6)
			b101PriorJournals(t, acceptedA, finalRuns)
			oldRawNew := b101ReadControl(t, q, newID)
			finalHead := f.git(t, "rev-parse", "HEAD")
			if finalHead == headA || f.git(t, "status", "--porcelain") != "" {
				t.Fatal("original B independent Git delivery missing")
			}
			b101ExpectDenied(t, b101FreshRemainingCommand(t.Context(), q, "--check-only"))
			b101ExpectDenied(t, b101FreshRemainingCommand(t.Context(), q))
			if !reflect.DeepEqual(finalB, f.get(t, b.ID)) || !reflect.DeepEqual(finalRuns, g.journals(t, 6)) ||
				f.git(t, "rev-parse", "HEAD") != finalHead || f.git(t, "status", "--porcelain") != "" {
				t.Fatal("duplicate accepted B changed original state")
			}
			q.count(t, 3, 2, 3, 2)
			b101HostIDs(t, q, oldID, newID)
			oldRawNew.assertSame(t, b101ReadControl(t, q, newID))
			verifyOld(t)
			t.Log("Actual old stopped independent supervisor:", mode, "; original A separately accepted; stale old A+B denied; separately explicit new B-only original prepared cap5 passed all human gates; old receipt and A history unchanged; attached/accepted B duplicates denied, 2 admission+10 synthetic physical model requests, 6 original Runs. No old grant recovery.")
		})
	}
}
