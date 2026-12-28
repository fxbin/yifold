//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/contract"
)

type b102LaunchWitnessSlotWire struct {
	app.RuntimeHostSupervisedAnchor
	MaxModelRequests         uint64 `json:"max_model_requests"`
	ReviewedPlanDigest       string `json:"reviewed_plan_digest"`
	DefinitionArtifactSHA256 string `json:"definition_artifact_sha256"`
	AcceptanceDigest         string `json:"acceptance_digest"`
	WorkerAdmissionDigest    string `json:"worker_admission_digest"`
	ReviewAdmissionDigest    string `json:"review_admission_digest"`
}
type b102LaunchWitnessWire struct {
	Version             int                         `json:"version"`
	HostID              string                      `json:"host_id"`
	Mode                string                      `json:"mode"`
	StartedAt           time.Time                   `json:"started_at"`
	Deadline            time.Time                   `json:"deadline"`
	RequestedTimeoutNS  int64                       `json:"requested_timeout_ns"`
	ConfigFingerprint   string                      `json:"config_fingerprint"`
	ScopeSHA256         string                      `json:"scope_sha256"`
	ScopeDigest         string                      `json:"scope_digest"`
	WorkspaceIdentity   string                      `json:"workspace_identity"`
	StateIdentity       string                      `json:"state_identity"`
	ControlBaseIdentity string                      `json:"control_base_identity"`
	HostIdentity        string                      `json:"host_identity"`
	ConfigPathDigest    string                      `json:"config_path_digest"`
	ConfigIdentity      string                      `json:"config_identity"`
	ScopeIdentity       string                      `json:"scope_identity"`
	WitnessIdentity     string                      `json:"witness_identity"`
	Slots               []b102LaunchWitnessSlotWire `json:"slots"`
}
type b102LaunchWitnessViewWire struct {
	HostID              string                 `json:"host_id"`
	Status              string                 `json:"status"`
	LaunchDigest        string                 `json:"launch_digest,omitempty"`
	DeadlineObservation string                 `json:"deadline_observation,omitempty"`
	Witness             *b102LaunchWitnessWire `json:"witness,omitempty"`
}

func b102Physical(t *testing.T, path string) string {
	t.Helper()
	p, e := filepath.EvalSymlinks(path)
	if e != nil || !filepath.IsAbs(p) {
		t.Fatal("isolated canonical fixture path", e)
	}
	return p
}
func b102WitnessCommand(t *testing.T, ctx context.Context, q *b100SupervisorFixture, extra ...string) *exec.Cmd {
	t.Helper()
	args := q.args(extra...)
	for i, s := range args {
		if s == "--workspace" || s == "--state-dir" || s == "--config" {
			args[i+1] = b102Physical(t, args[i+1])
		}
	}
	c := exec.CommandContext(ctx, q.g.f.binary, args...)
	c.Env = append(os.Environ(), "YIFOLD_E2E_SIGNAL_KEY=e2e-task-fixture")
	return c
}
func b102StartWitness(t *testing.T, q *b100SupervisorFixture, record bool) (*boundedWatchProcessV3, *boundedWatchProgressV3) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{q.prepared[0].ID: make(chan struct{}), q.prepared[1].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	out := &boundedWatchProgressV3{}
	args := []string{"--wait-accepted"}
	if record {
		args = append(args, "--record-launch-witness")
	}
	w.cmd = b102WitnessCommand(t, ctx, q, args...)
	w.cmd.Stdout, w.cmd.Stderr = out, w.progress
	if e := w.cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	go func() { w.err = w.cmd.Wait(); close(w.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-w.done:
		case <-time.After(5 * time.Second):
			t.Error("own test supervisor did not exit")
		}
	})
	w.wait(t, q.prepared[0].ID)
	return w, out
}
func b102ReadWitness(t *testing.T, q *b100SupervisorFixture, id string) (b102LaunchWitnessViewWire, []byte) {
	t.Helper()
	f := q.g.f
	args := []string{"runtime-host", "service", "supervisor-witness", id, "--workspace", b102Physical(t, f.workspace), "--state-dir", b102Physical(t, f.state), "--json"}
	c := exec.CommandContext(t.Context(), f.binary, args...)
	// Historical cold read has no credential, no config argument or model.
	c.Env = []string{"HOME=" + os.Getenv("HOME"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
	raw, e := c.Output()
	if e != nil {
		t.Fatal("original witness cold read", e)
	}
	var v b102LaunchWitnessViewWire
	if e = json.Unmarshal(raw, &v); e != nil || v.HostID != id {
		t.Fatal("invalid original witness view", e, string(raw))
	}
	return v, raw
}

func TestB102SupervisorLaunchWitnessActualE2E(t *testing.T) {
	for _, mode := range []string{"kill", "stop", "expiry", "legacy"} {
		t.Run(mode, func(t *testing.T) {
			q := newB100SupervisorFixture(t)
			f, g := q.g.f, q.g
			if mode == "expiry" {
				q.timeout = "8s"
			} else {
				q.timeout = "40s"
			}
			before := time.Now().UTC()
			w, out := b102StartWitness(t, q, mode != "legacy")
			a := q.waiting(t, 0)
			q.count(t, 2, 0, 0, 0)
			original := g.journals(t, 1)
			id := b100SupervisorID(t, out.text())
			b101HostIDs(t, q, id)
			v, raw := b102ReadWitness(t, q, id)
			if mode == "legacy" {
				if v.Status != "not_recorded" || v.Witness != nil || v.LaunchDigest != "" || v.DeadlineObservation != "" {
					t.Fatal("old receipt inferred launch witness", v)
				}
			} else {
				p := v.Witness
				timeout, e := time.ParseDuration(q.timeout)
				if e != nil || v.Status != "recorded" || p == nil || p.Version != 1 || p.HostID != id || p.Mode != "wait_accepted" || v.DeadlineObservation != "deadline_not_reached" || p.RequestedTimeoutNS != int64(timeout) || p.StartedAt.Before(before) || p.StartedAt.After(time.Now()) || !p.Deadline.Equal(p.StartedAt.Add(timeout)) || p.ConfigFingerprint != q.g.scope.Config.Fingerprint() || len(p.Slots) != 2 || !contract.ValidEvidenceDigest(v.LaunchDigest) {
					t.Fatal("actual original launch mode/deadline/config/order not recorded", v)
				}
				for _, d := range []string{p.ScopeSHA256, p.ScopeDigest, p.WorkspaceIdentity, p.StateIdentity, p.ControlBaseIdentity, p.HostIdentity, p.ConfigPathDigest, p.ConfigIdentity, p.ScopeIdentity, p.WitnessIdentity} {
					if !contract.ValidEvidenceDigest(d) {
						t.Fatal("original exact witness missing physical digest")
					}
				}
				for i, slot := range p.Slots {
					original := q.prepared[i]
					b := original.WorkflowBinding
					if slot.Task != original.ID || slot.Revision != original.Revision || slot.Workflow != b.WorkflowID || slot.DefinitionRevision != b.DefinitionRevision || slot.MaxModelRequests != b.MaxModelRequests || slot.ReviewedPlanDigest != b.ReviewedPlanDigest || slot.DefinitionArtifactSHA256 != b.DefinitionArtifact.SHA256 || slot.AcceptanceDigest != original.Definition.AcceptanceDigest || !contract.ValidEvidenceDigest(slot.WorkerAdmissionDigest) || !contract.ValidEvidenceDigest(slot.ReviewAdmissionDigest) {
						t.Fatal("wrong original prepared coordinates", i, slot)
					}
				}
				for _, secret := range []string{f.workspace, f.state, f.config, "e2e-task-fixture", q.prepared[0].Definition.Goal, q.prepared[1].Definition.Goal} {
					if bytes.Contains(raw, []byte(secret)) {
						t.Fatal("cold witness disclosed private body/path/key")
					}
				}
				files := b101ReadControl(t, q, id).files
				fact, ok := files["supervisor-wait-accepted-launch-v1.json"]
				if !ok || !bytes.Equal(fact.body, func() []byte {
					body, e := json.Marshal(p)
					if e != nil {
						t.Fatal(e)
					}
					return body
				}()) || p.ScopeSHA256 != b91SHA(string(files[app.RuntimeHostSupervisorScopeFile].body)) {
					t.Fatal("original canonical durable witness differs from cold view")
				}
			}
			switch mode {
			case "kill":
				if e := w.cmd.Process.Kill(); e != nil {
					t.Fatal(e)
				}
				select {
				case <-w.done:
				case <-time.After(10 * time.Second):
					t.Fatal("own child not reaped")
				}
				var exit *exec.ExitError
				if !errors.As(w.err, &exit) {
					t.Fatal("actual kill not observed", w.err)
				}
				old := b101SupervisorReceipt(t, q, id)
				if old.CloseRecorded || old.SupervisorExitCode != nil || old.StopRequestRecorded {
					t.Fatal("kill invented closure/stop", old)
				}
				q.control(t, "stop", id, "--expect-slot", "1")
			case "expiry":
				select {
				case <-w.done:
				case <-time.After(15 * time.Second):
					t.Fatal("original deadline did not stop")
				}
				q.assertStopped(t, w, out, q.prepared[1], cli.ExitCancelled)
			default:
				q.control(t, "stop", id, "--expect-slot", "1")
				q.assertStopped(t, w, out, q.prepared[1], cli.ExitCancelled)
			}
			old := b101SupervisorReceipt(t, q, id)
			if old.Slots[1].AttemptRecorded || old.Slots[1].Outcome != "" {
				t.Fatal("future original B dispatched", old)
			}
			prior := b101ReadControl(t, q, id)
			movedConfig := f.config + ".withheld"
			if e := os.Rename(f.config, movedConfig); e != nil {
				t.Fatal(e)
			} // own fixture only; cold must not read current config.
			again, againRaw := b102ReadWitness(t, q, id)
			if !reflect.DeepEqual(v.Witness, again.Witness) || v.Status != again.Status || v.LaunchDigest != again.LaunchDigest {
				t.Fatal("historical witness changed after original stop/config disappearance", again)
			}
			if mode == "expiry" {
				if again.DeadlineObservation != "deadline_reached" {
					t.Fatal("original deadline not observed", again)
				}
			} else if mode != "legacy" && again.DeadlineObservation != "deadline_not_reached" {
				t.Fatal("unexpected original deadline", again)
			}
			if mode == "legacy" && !bytes.Equal(raw, againRaw) {
				t.Fatal("old no-witness state changed")
			}
			prior.assertSame(t, b101ReadControl(t, q, id))
			if e := os.Rename(movedConfig, f.config); e != nil {
				t.Fatal(e)
			}
			if !reflect.DeepEqual(original, g.journals(t, 1)) || !reflect.DeepEqual(a, f.get(t, a.ID)) || !reflect.DeepEqual(q.prepared[1], f.get(t, q.prepared[1].ID)) {
				t.Fatal("cold launch witness changed original state")
			}
			q.count(t, 2, 0, 0, 0)
			t.Logf("Actual %s original foreground host %s; immutable historical launch recorded=%v, no new Run or B, no current config or credential needed for exact cold read", mode, id, v.Witness != nil)
		})
	}
}

func TestB102SupervisorWitnessPreflightActualE2E(t *testing.T) {
	q := newB100SupervisorFixture(t)
	for _, extra := range [][]string{{"--record-launch-witness"}, {"--wait-accepted", "--record-launch-witness=true"}, {"--wait-accepted", "--record-launch-witness", "--record-launch-witness"}} {
		raw, e := b102WitnessCommand(t, t.Context(), q, extra...).CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(e, &exit) || exit.ExitCode() != cli.ExitUsage || strings.Contains(string(raw), "host control:") {
			t.Fatal("invalid witness opt-in not refused", e, string(raw))
		}
	}
	raw, e := b102WitnessCommand(t, t.Context(), q, "--wait-accepted", "--record-launch-witness", "--check-only").CombinedOutput()
	if e != nil || !bytes.Contains(raw, []byte("Preflight passed")) || strings.Contains(string(raw), "host control:") {
		t.Fatal("read-only original witness preflight", e, string(raw))
	}
	scope, e := app.ResolveRuntimeHostControlScope(q.g.f.workspace, q.g.f.state)
	if e != nil {
		t.Fatal(e)
	}
	if base, e := scope.OpenRuntimeHostControlBase(false); !errors.Is(e, os.ErrNotExist) {
		if base != nil {
			base.Close()
		}
		t.Fatal("preflight did not leave host control base truly absent", e)
	}
	q.count(t, 0, 0, 0, 0)
	q.g.journals(t, 0)
	for _, v := range q.prepared {
		if !reflect.DeepEqual(v, q.g.f.get(t, v.ID)) {
			t.Fatal("preflight changed original task")
		}
	}
	t.Log(fmt.Sprintf("Actual explicit original witness preflight accepted, no host/run/model; original prepared anchors remain %d", len(q.prepared)))
}
