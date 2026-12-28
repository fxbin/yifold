//go:build darwin || linux

package host

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

const testWitnessHost = "0123456789abcdef0123456789abcdef"

type supervisorWitnessFixture struct {
	scope      RuntimeHostControlScope
	base, root *os.Root
	w          SupervisorLaunchWitnessV1
	ctx        context.Context
}

func newSupervisorWitnessFixture(t *testing.T) supervisorWitnessFixture {
	t.Helper()
	physical := func() string {
		t.Helper()
		d, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return d
	}
	ws, state := physical(), physical()
	scope, e := ResolveRuntimeHostControlScope(ws, state)
	if e != nil {
		t.Fatal(e)
	}
	base, e := scope.OpenRuntimeHostControlBase(true)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { base.Close() })
	if e = base.Mkdir(testWitnessHost, 0700); e != nil {
		t.Fatal(e)
	}
	root, _, e := OpenRuntimeHostPrivateDirectory(base, testWitnessHost)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { root.Close() })
	anchors := []RuntimeHostSupervisedAnchor{{Task: "task_a", Revision: 2, Workflow: "wf_a", DefinitionRevision: 1}, {Task: "task_b", Revision: 2, Workflow: "wf_b", DefinitionRevision: 2}}
	raw, e := json.Marshal(anchors)
	if e != nil {
		t.Fatal(e)
	}
	if e = root.WriteFile(RuntimeHostSupervisorScopeFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	for _, n := range []string{HostControlDispatchLock, RuntimeHostSlotStopMarker} {
		if e = WriteRuntimeHostMarker(root, n); e != nil {
			t.Fatal(e)
		}
	}
	cfg := filepath.Join(physical(), "config.yaml")
	if e = os.WriteFile(cfg, []byte("synthetic fixture only"), 0600); e != nil {
		t.Fatal(e)
	}
	info, e := os.Lstat(cfg)
	if e != nil {
		t.Fatal(e)
	}
	pathID, configID, e := SupervisorWitnessConfigIdentity(cfg, info)
	if e != nil {
		t.Fatal(e)
	}
	start := time.Now()
	ctx, cancel := context.WithDeadline(t.Context(), start.Add(time.Minute))
	t.Cleanup(cancel)
	deadline, _ := ctx.Deadline()
	w := SupervisorLaunchWitnessV1{Version: 1, HostID: testWitnessHost, Mode: "wait_accepted", StartedAt: start.UTC(), Deadline: deadline.UTC(), RequestedTimeoutNS: int64(time.Minute),
		ConfigFingerprint: supervisorWitnessDigest([]byte("config")), ConfigPathDigest: pathID, ConfigIdentity: configID}
	for _, a := range anchors {
		w.Slots = append(w.Slots, SupervisorLaunchWitnessSlotV1{RuntimeHostSupervisedAnchor: a, MaxModelRequests: 5,
			ReviewedPlanDigest: supervisorWitnessDigest([]byte("plan")), DefinitionArtifactSHA256: supervisorWitnessDigest([]byte("def")),
			AcceptanceDigest: supervisorWitnessDigest([]byte("criterion")), WorkerAdmissionDigest: supervisorWitnessDigest([]byte("worker-admission")),
			ReviewAdmissionDigest: supervisorWitnessDigest([]byte("review-admission"))})
	}
	return supervisorWitnessFixture{scope, base, root, w, ctx}
}
func (f supervisorWitnessFixture) read(t *testing.T) SupervisorLaunchWitnessViewV1 {
	t.Helper()
	got, e := ReadSupervisorLaunchWitnessV1(f.ctx, f.scope.Workspace, f.scope.StateDir, testWitnessHost)
	if e != nil {
		t.Fatal(e)
	}
	return got
}
func (f supervisorWitnessFixture) write(t *testing.T) SupervisorLaunchWitnessViewV1 {
	t.Helper()
	d, e := WriteSupervisorLaunchWitnessV1(f.ctx, f.scope, f.root, f.w)
	if e != nil {
		t.Fatal(e)
	}
	got := f.read(t)
	if got.Status != "recorded" || got.LaunchDigest != d || got.Witness == nil || got.DeadlineObservation != "deadline_not_reached" {
		t.Fatal("missing exact recorded witness", got)
	}
	return got
}

func TestSupervisorLaunchWitnessV1HistoricalRead(t *testing.T) {
	f := newSupervisorWitnessFixture(t)
	if got := f.read(t); got.Status != "not_recorded" || got.Witness != nil || got.LaunchDigest != "" {
		t.Fatal("old scope falsely became witness", got)
	}
	got := f.write(t)
	orig, e := f.root.ReadFile(SupervisorLaunchWitnessFileV1)
	if e != nil || supervisorWitnessLaunchDigest(orig) != got.LaunchDigest {
		t.Fatal("wrong canonical original", e)
	}
	if _, e = WriteSupervisorLaunchWitnessV1(f.ctx, f.scope, f.root, f.w); e == nil {
		t.Fatal("duplicate original launch overwritten")
	}
	if e = WriteRuntimeHostMarker(f.root, "slot-01.attempting"); e != nil {
		t.Fatal(e)
	}
	if e = WriteRuntimeHostMarker(f.root, RuntimeHostCancelMarker); e != nil {
		t.Fatal(e)
	}
	if e = WriteRuntimeHostMarker(f.root, RuntimeHostClosedMarker); e != nil {
		t.Fatal(e)
	}
	if cold := f.read(t); !reflect.DeepEqual(got, cold) {
		t.Fatal("later control changed original historical witness", cold)
	}
	after, e := f.root.ReadFile(SupervisorLaunchWitnessFileV1)
	if e != nil || !bytes.Equal(orig, after) {
		t.Fatal("historical read rewrote witness", e)
	}
	if foreign, e := ReadSupervisorLaunchWitnessV1(f.ctx, f.scope.Workspace, f.scope.StateDir, "abcdef0123456789abcdef0123456789"); e != nil || foreign.Status != "not_found" || foreign.Witness != nil {
		t.Fatal("foreign host attributed", foreign, e)
	}
}

func TestSupervisorLaunchWitnessV1StrictWriteBeforeAttempt(t *testing.T) {
	for _, arm := range []string{"already-attempted", "wrong-order", "wrong-deadline", "duplicate", "invalid-digest", "zero-budget", "nonordinary-mode"} {
		t.Run(arm, func(t *testing.T) {
			f := newSupervisorWitnessFixture(t)
			switch arm {
			case "already-attempted":
				if e := WriteRuntimeHostMarker(f.root, "slot-01.attempting"); e != nil {
					t.Fatal(e)
				}
			case "wrong-order":
				f.w.Slots[0], f.w.Slots[1] = f.w.Slots[1], f.w.Slots[0]
			case "wrong-deadline":
				f.w.Deadline = f.w.Deadline.Add(time.Second)
			case "duplicate":
				f.w.Slots[1] = f.w.Slots[0]
			case "invalid-digest":
				f.w.Slots[0].ReviewAdmissionDigest = "malformed"
			case "zero-budget":
				f.w.Slots[0].MaxModelRequests = 0
			case "nonordinary-mode":
				f.w.Mode = "recover"
			}
			if _, e := WriteSupervisorLaunchWitnessV1(f.ctx, f.scope, f.root, f.w); e == nil {
				t.Fatal("invalid scope witnessed", arm)
			}
			cold := f.read(t)
			if cold.Status != "not_recorded" || cold.Witness != nil {
				t.Fatal("invalid partial became authority", cold)
			}
		})
	}
}

func TestSupervisorLaunchWitnessV1StrictCold(t *testing.T) {
	for _, arm := range []string{"empty", "truncated", "extra", "duplicate", "wrong-mode", "order", "scope-drift", "same-bytes-new-inode", "hardlink", "symlink", "fifo", "mode", "host-copy", "ancestor-alias"} {
		t.Run(arm, func(t *testing.T) {
			f := newSupervisorWitnessFixture(t)
			orig := f.write(t)
			path := SupervisorLaunchWitnessFileV1
			raw, e := f.root.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			mutate := func(body []byte) {
				t.Helper()
				if e := f.root.WriteFile(path, body, 0600); e != nil {
					t.Fatal(e)
				}
			}
			switch arm {
			case "empty":
				mutate(nil)
			case "truncated":
				mutate(raw[:len(raw)/2])
			case "extra":
				mutate(append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"unexpected":"x"}`)...))
			case "duplicate":
				mutate([]byte(strings.Replace(string(raw), `"version":1`, `"version":1,"version":1`, 1)))
			case "wrong-mode":
				mutate([]byte(strings.Replace(string(raw), `"mode":"wait_accepted"`, `"mode":"recover"`, 1)))
			case "order":
				w := *orig.Witness
				w.Slots[0], w.Slots[1] = w.Slots[1], w.Slots[0]
				body, e := json.Marshal(w)
				if e != nil {
					t.Fatal(e)
				}
				mutate(body)
			case "scope-drift":
				body, _ := json.Marshal([]RuntimeHostSupervisedAnchor{f.w.Slots[1].RuntimeHostSupervisedAnchor, f.w.Slots[0].RuntimeHostSupervisedAnchor})
				if e = f.root.WriteFile(RuntimeHostSupervisorScopeFile, body, 0600); e != nil {
					t.Fatal(e)
				}
			case "same-bytes-new-inode":
				if e = f.root.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				mutate(raw)
			case "hardlink":
				if e = f.root.Link(path, path+".link"); e != nil {
					t.Fatal(e)
				}
			case "symlink":
				if e = f.root.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = f.root.Symlink(path+".old", path); e != nil {
					t.Fatal(e)
				}
			case "fifo":
				if e = f.root.Rename(path, path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = syscall.Mkfifo(filepath.Join(f.root.Name(), path), 0600); e != nil {
					t.Fatal(e)
				}
			case "mode":
				if e = f.root.Chmod(path, 0644); e != nil {
					t.Fatal(e)
				}
			case "host-copy":
				if e = f.base.Rename(testWitnessHost, testWitnessHost+".old"); e != nil {
					t.Fatal(e)
				}
				newRoot := filepath.Join(f.base.Name(), testWitnessHost)
				if e = os.Mkdir(newRoot, 0700); e != nil {
					t.Fatal(e)
				}
				if e = os.CopyFS(newRoot, os.DirFS(filepath.Join(f.base.Name(), testWitnessHost+".old"))); e != nil {
					t.Fatal(e)
				}
				for _, n := range []string{path, RuntimeHostSupervisorScopeFile, HostControlDispatchLock, RuntimeHostSlotStopMarker} {
					if e = os.Chmod(filepath.Join(newRoot, n), 0600); e != nil {
						t.Fatal(e)
					}
				}
			case "ancestor-alias":
				if e = f.base.Rename(testWitnessHost, testWitnessHost+".old"); e != nil {
					t.Fatal(e)
				}
				if e = f.base.Symlink(testWitnessHost+".old", testWitnessHost); e != nil {
					t.Fatal(e)
				}
			}
			got := f.read(t)
			if got.Status != "unconfirmed" || got.Witness != nil || got.LaunchDigest != "" || got.DeadlineObservation != "" {
				t.Fatal("unsafe original receipt inferred", arm, got)
			}
		})
	}
}

func TestSupervisorWitnessV1ConfigPhysicalPin(t *testing.T) {
	p, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(p, "config.yaml")
	if e = os.WriteFile(path, []byte("only synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	i, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = SupervisorWitnessConfigIdentity(path, i); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("only synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, e = SupervisorWitnessConfigIdentity(path, i); e == nil {
		t.Fatal("same-byte replacement accepted")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(path+".old", path); e != nil {
		t.Fatal(e)
	}
	if _, _, e = SupervisorWitnessConfigIdentity(path, i); e == nil {
		t.Fatal("alias accepted")
	}
}
