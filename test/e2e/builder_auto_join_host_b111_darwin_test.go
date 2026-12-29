//go:build e2e && darwin

package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// TestMain is a test-only same-executable dispatch. Production Builder
// requires HTTPS and the real detached launcher forwards no CA/environment
// injection. Only explicit fixture-owned raw routes can use the ordinary CLI
// with a lazily constructed loopback TLS substitute; other tests run normally.
func TestMain(m *testing.M) {
	args := os.Args[1:]
	if len(args) >= 2 && (args[0] == "workflow" || args[0] == "runtime-host") {
		allowed := false
		if args[0] == "workflow" {
			switch args[1] {
			case "builder-agent-draft-preview", "builder-agent-draft-generate", "builder-save", "builder-agent-parallel-auto-join-preview", "builder-agent-parallel-auto-join-start":
				allowed = true
			}
		} else if len(args) >= 3 && args[1] == "service" {
			switch args[2] {
			case "builder-auto-join-start", "builder-auto-join-status":
				allowed = true
			case "builder-auto-join-child-v1":
				allowed = len(args) == 3 && os.Getenv("YIFOLD_BUILDER_AUTO_JOIN_CHILD_FDS_V1") == "1"
			}
		}
		home, e := os.UserHomeDir()
		physical, pe := filepath.EvalSymlinks(home)
		hi, he := os.Lstat(home)
		marker := filepath.Join(home, "b111-dispatch.marker")
		mi, me := os.Lstat(marker)
		if !allowed || e != nil || pe != nil || he != nil || me != nil || home != physical || !filepath.IsAbs(home) || !hi.IsDir() || hi.Mode().Perm() != 0700 || !mi.Mode().IsRegular() || mi.Mode().Perm() != 0600 {
			os.Exit(cli.ExitDenied)
		}
		hs, hok := hi.Sys().(*syscall.Stat_t)
		ms, mok := mi.Sys().(*syscall.Stat_t)
		raw, re := os.ReadFile(marker)
		if !hok || !mok || hs.Uid != uint32(os.Geteuid()) || ms.Uid != uint32(os.Geteuid()) || ms.Nlink != 1 || re != nil || string(raw) != "b111-isolated-loopback-test-only\n" {
			os.Exit(cli.ExitDenied)
		}
		factory := func(cfg config.Config) (ports.Provider, error) {
			// No model factory, credential, or carrier metadata is opened on
			// a cold command unless it actually attempts a provider operation.
			endpoint, e := os.ReadFile(filepath.Join(home, "b111-endpoint.fixture"))
			if e != nil {
				return nil, e
			}
			local, e := b87BuilderProvider(string(endpoint), filepath.Join(home, "b111-ca.fixture.pem"))
			if e != nil {
				return nil, e
			}
			return local(cfg)
		}
		os.Exit((cli.Command{Service: app.Service{NewProvider: factory}, Stdout: os.Stdout, Stderr: os.Stderr}).Run(context.Background(), args))
	}
	os.Exit(m.Run())
}

// Real OS detached child, production CLI/FD/lease code, synthetic TLS factory.
// The actual production cmd/yifold transport is not replaced or claimed here.
func TestB111BuilderAutoJoinHostActualCLI(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"survives_launcher_exit", "killed_after_original_requests", "reserved_without_consume_wrong_nonce"} {
		t.Run(mode, func(t *testing.T) { b111BuilderHostScenario(t, binary, mode) })
	}
}

func b111BuilderHostScenario(t *testing.T, binary, mode string) {
	t.Helper()
	const key = "b111-local-synthetic-fixture-only"
	const launch = "b111-original-auto-join"
	const draft = "b111-original-draft"
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, state, home, tmp := physical(), physical(), physical(), physical()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state")} {
		t.Setenv(k, v)
	}
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", b87KeyEnv} {
		t.Setenv(k, "")
	}
	keyDir := filepath.Join(home, ".yifold")
	if e := os.Mkdir(keyDir, 0700); e != nil {
		t.Fatal(e)
	}
	keyPath := filepath.Join(keyDir, "keys.env")
	if e := os.WriteFile(keyPath, []byte(b87KeyEnv+"="+key+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(home, "b111-dispatch.marker"), []byte("b111-isolated-loopback-test-only\n"), 0600); e != nil {
		t.Fatal(e)
	}
	for name, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
	}
	type sourcePin struct {
		info os.FileInfo
		raw  []byte
	}
	pins := map[string]sourcePin{}
	for _, name := range []string{b87APath, b87BPath} {
		p := filepath.Join(workspace, name)
		i, e := os.Lstat(p)
		b, be := os.ReadFile(p)
		if e != nil || be != nil {
			t.Fatal(e, be)
		}
		pins[name] = sourcePin{i, b}
	}
	var mu sync.Mutex
	counts := map[string]int{}
	var joinContext string
	allowRoots := false
	both := make(chan struct{})
	release := make(chan struct{})
	disconnect := make(chan string, 2)
	var releaseOnce sync.Once
	releaseRoots := func() { releaseOnce.Do(func() { close(release) }) }
	count := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		out := map[string]int{}
		for k, v := range counts {
			out[k] = v
		}
		return out
	}
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire b87BuilderWire
		reject := func(s string) { t.Error(s); w.WriteHeader(400) }
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&wire) != nil || wire.Model != b87Model || len(wire.Messages) == 0 {
			reject("unexpected actual local synthetic TLS model request")
			return
		}
		last := wire.Messages[len(wire.Messages)-1]
		label := ""
		if len(wire.Tools) == 1 && wire.Tools[0].Function.Name == "contract_probe" {
			label = "probe"
		} else if len(wire.Tools) == 0 {
			if last.Content == b87Intent {
				label = "coordinator"
			}
		} else {
			tools := map[string]bool{}
			for _, tool := range wire.Tools {
				tools[tool.Function.Name] = true
			}
			if len(wire.Tools) != 3 || len(tools) != 3 || !tools["read_file"] || !tools["list_files"] || !tools["search_text"] {
				reject("unexpected writable/non-file tool surface")
				return
			}
			if last.Role == "user" && last.Content == "Compare both original inventories without deciding acceptance." {
				label = "join"
			} else {
				for _, m := range wire.Messages {
					if m.Role == "user" {
						if strings.Contains(m.Content, "Examine east inventory independently.") {
							label = "east"
						}
						if strings.Contains(m.Content, "Examine west inventory independently.") {
							if label != "" {
								reject("both independent goals on one root")
								return
							}
							label = "west"
						}
					}
				}
			}
		}
		mu.Lock()
		counts[label]++
		n := counts[label]
		allowed := allowRoots
		jc := joinContext
		if (label == "east" || label == "west") && n == 1 && counts["east"] == 1 && counts["west"] == 1 {
			close(both)
		}
		mu.Unlock()
		switch label {
		case "probe":
			if n == 1 && last.Role == "user" {
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
				return
			}
			if n == 2 && last.Role == "tool" && last.Content == `{"value":7}` {
				b87Stream(w, nil, "ok")
				return
			}
		case "coordinator":
			if n == 1 && len(wire.Messages) == 2 && wire.Messages[0].Role == "system" && last.Role == "user" {
				b87Stream(w, nil, b87Proposal)
				return
			}
		case "east", "west":
			if !allowed {
				reject("root request without original authorization")
				return
			}
			path, body, answer, foreign := b87APath, b87ABody, b87AAnswer, b87BAnswer
			if label == "west" {
				path, body, answer, foreign = b87BPath, b87BBody, b87BAnswer, b87AAnswer
			}
			for _, m := range wire.Messages {
				if strings.Contains(m.Content, foreign) {
					reject("root received peer answer before Join")
					return
				}
			}
			if n == 1 && last.Role == "user" {
				select {
				case <-r.Context().Done():
					disconnect <- label
					return
				case <-release:
				case <-time.After(40 * time.Second):
					reject("original physical root barrier timed out")
					return
				}
				args, _ := json.Marshal(map[string]string{"path": path})
				b87Stream(w, &ports.ToolCall{ID: "read-" + label, Name: "read_file", Arguments: args}, "")
				return
			}
			if n == 2 && last.Role == "tool" {
				var result contract.ToolResult
				var read struct {
					Path, Content      string
					Offset, TotalBytes int64
				}
				if json.Unmarshal([]byte(last.Content), &result) == nil && result.OK && result.Code == "ok" && !result.Truncated && result.SHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) && result.Bytes == int64(len(body)) && json.Unmarshal(result.Data, &read) == nil && read.Path == path && read.Content == body && read.Offset == 0 {
					b87Stream(w, nil, answer)
					return
				}
			}
		case "join":
			if allowed && n == 1 && len(wire.Tools) == 3 && len(wire.Messages) == 3 && wire.Messages[0].Role == "system" && wire.Messages[1].Role == "user" && wire.Messages[1].Content == agent.SessionContextBlock(jc) && last.Role == "user" {
				b87Stream(w, nil, "east=31; west=27; difference=4")
				return
			}
		}
		reject(fmt.Sprintf("unexpected local synthetic stage %q/%d", label, n))
	}))
	t.Cleanup(func() { releaseRoots(); server.Close() })
	endpointPath, caPath := filepath.Join(home, "b111-endpoint.fixture"), filepath.Join(home, "b111-ca.fixture.pem")
	if e := os.WriteFile(endpointPath, []byte(server.URL), 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(caPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	factory, e := b87BuilderProvider(server.URL, caPath)
	if e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 45s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 4000\n  max_wall_time: 60s\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil || cfg.Provider.BaseURL != server.URL {
		t.Fatal("isolated config", e)
	}
	// The two physical admission requests are separate from the five possible
	// original Team sends. The synthetic TLS factory uses no credential; the
	// deliberately fake, private key file exercises the host path geometry.
	svc := app.Service{NewProvider: factory}
	probe, e := svc.CheckProvider(t.Context(), app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK {
		t.Fatal("actual local provider admission", probe, e)
	}
	if _, e = svc.ConfirmProviderAdmission(t.Context(), app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "isolated synthetic original admission"}); e != nil {
		t.Fatal(e)
	}
	t.Setenv(b87KeyEnv, "")
	env := []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "USERPROFILE=" + home, "YIFOLD_HOME=" + keyDir, "TMPDIR=" + tmp}
	command := func(ctx context.Context, withConfig bool, args ...string) *exec.Cmd {
		a := append(append([]string{}, args...), "--workspace", workspace, "--state-dir", state, "--json")
		if withConfig {
			a = append(a, "--config", cfgPath)
		}
		c := exec.CommandContext(ctx, binary, a...)
		c.Dir = workspace
		c.Env = env
		return c
	}
	invoke := func(want int, withConfig bool, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		c := command(ctx, withConfig, args...)
		var stderr bytes.Buffer
		c.Stderr = &stderr
		b, e := c.Output()
		var x *exec.ExitError
		if ctx.Err() != nil || want == 0 && e != nil || want > 0 && (!errors.As(e, &x) || x.ExitCode() != want) || want < 0 && e == nil || want != 0 && len(b) != 0 {
			t.Fatalf("actual CLI %v want=%d exit=%v stdout=%s stderr=%s", args[:2], want, e, b, stderr.String())
		}
		return b
	}
	read := func(b []byte, v any) {
		t.Helper()
		if e := json.Unmarshal(b, v); e != nil {
			t.Fatal(e, string(b))
		}
	}
	checkCounts := func(want map[string]int) {
		t.Helper()
		if got := count(); !reflect.DeepEqual(got, want) {
			t.Fatal("physical HTTP counts", got, want)
		}
	}
	before := map[string]int{"probe": 2}
	checkCounts(before)
	var source app.BuilderAgentDraftSourceReview
	read(invoke(0, true, "workflow", "builder-agent-draft-preview", "--preset", "b87-local", "--intent", b87Intent), &source)
	var candidate app.BuilderAgentDraftCandidate
	raw := invoke(0, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", source.Digest)
	read(raw, &candidate)
	before["coordinator"] = 1
	checkCounts(before)
	candidatePath := filepath.Join(tmp, "candidate.json")
	if e := os.WriteFile(candidatePath, raw, 0600); e != nil {
		t.Fatal(e)
	}
	var saved app.WorkflowBuilderVersion
	read(invoke(0, true, "workflow", "builder-save", draft, candidatePath, "--from-agent-candidate", "--intent", b87Intent, "--expected-revision", "0", "--confirm-digest", candidate.Review.Digest), &saved)
	if saved.ID != draft || saved.Revision != 1 || !reflect.DeepEqual(saved.Review.Draft, candidate.Review.Draft) {
		t.Fatal("original reviewed frozen draft differs")
	}
	var reviewed app.BuilderAgentParallelRootsReviewV1
	read(invoke(0, true, "workflow", "builder-agent-parallel-auto-join-preview", draft, "--revision", "1", "--preset", "b87-local", "--launch-id", launch), &reviewed)
	claim := reviewed.Claim
	permit := claim.AutoJoin
	if permit == nil || permit.TotalMaxModelRequests != 5 || permit.Join.RunID == claim.Claims[0].RunID || permit.Join.RunID == claim.Claims[1].RunID || claim.Claims[0].RunID == claim.Claims[1].RunID || claim.DraftDigest != saved.Review.Digest || reviewed.Destination != server.URL {
		t.Fatal("wrong original AutoJoin review")
	}
	deadline, e := workflow.BuilderAgentParallelAutoJoinDeadlineV1(claim)
	if e != nil {
		t.Fatal(e)
	}
	reviewPath := filepath.Join(tmp, "original-review.json")
	reviewRaw, e := json.Marshal(reviewed)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(reviewPath, reviewRaw, 0600); e != nil {
		t.Fatal(e)
	}
	var material [2]struct {
		StepID string       `json:"step_id"`
		RunID  domain.RunID `json:"run_id"`
		Answer string       `json:"answer"`
	}
	for i, a := range []string{b87AAnswer, b87BAnswer} {
		material[i].StepID = claim.Claims[i].StepID
		material[i].RunID = claim.Claims[i].RunID
		material[i].Answer = a
	}
	m, e := canonicaljson.Marshal(material)
	if e != nil {
		t.Fatal(e)
	}
	mu.Lock()
	joinContext = string(m)
	mu.Unlock()
	start := []string{"runtime-host", "service", "builder-auto-join-start", reviewPath, "--expect-review-digest", claim.ReviewDigest, "--allow-background-builder-auto-join"}
	foreground := []string{"workflow", "builder-agent-parallel-auto-join-start", reviewPath, "--confirm-digest", claim.ReviewDigest, "--allow-original-root-answers"}
	coldArgs := []string{"runtime-host", "service", "builder-auto-join-status", launch, "--expect-review-digest", claim.ReviewDigest}
	var receipt app.BuilderAutoJoinHostReceiptV1
	checkReceipt := func(v app.BuilderAutoJoinHostReceiptV1, want string) {
		t.Helper()
		if v.Mode != "detached_builder_auto_join_v1" || v.Status != want || v.LaunchID != launch || v.WorkspaceHash != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(workspace))) || v.ReviewDigest != claim.ReviewDigest || !contract.ValidEvidenceDigest(v.LaunchDigest) || !v.ExpiresAt.Equal(deadline) || v.RootRunIDs != [2]domain.RunID{claim.Claims[0].RunID, claim.Claims[1].RunID} || v.JoinRunID != permit.Join.RunID || v.TotalMaxModelRequests != permit.TotalMaxModelRequests {
			t.Fatal("original launch receipt differs", v)
		}
	}
	cold := func() app.BuilderAutoJoinHostReceiptV1 {
		t.Helper()
		var v app.BuilderAutoJoinHostReceiptV1
		read(invoke(0, false, coldArgs...), &v)
		return v
	}
	noRuns := func() {
		t.Helper()
		runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
		if e != nil || len(runs) != 0 {
			t.Fatal("unexpected original Runs before claim", runs, e)
		}
	}
	noRuns()
	checkCounts(before)
	invoke(-1, false, coldArgs...)
	invoke(cli.ExitUsage, true, start[:len(start)-1]...)
	bad := append([]string{}, start...)
	bad[5] = "sha256:" + strings.Repeat("b", 64)
	invoke(-1, true, bad...)
	noRuns()
	checkCounts(before)

	if mode == "reserved_without_consume_wrong_nonce" {
		// Direct original App reservation is deliberately not a simulated kill:
		// no child has been dispatched. A valid physical FD handshake without GO
		// verifies the exact test framing, then a different valid nonce with GO
		// must not consume the immutable original reservation or dispatch a Run.
		const nonce = "abababababababababababababababababababababababababababababababab"
		scope := app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}
		receipt, e = svc.ReserveBuilderAutoJoinHostV1(t.Context(), scope, reviewed, claim.ReviewDigest, reviewPath, cfgPath, nonce)
		if e != nil {
			t.Fatal("actual original reserve without spawn", e)
		}
		checkReceipt(receipt, "launch_reserved")
		if v := cold(); !reflect.DeepEqual(v, receipt) {
			t.Fatal("cold reserve differs", v)
		}
		invoke(-1, true, foreground...)
		invoke(-1, true, start...)
		noRuns()
		checkCounts(before)
		b111BuilderPrivateHandshake(t, binary, env, workspace, state, reviewPath, cfgPath, launch, claim.ReviewDigest, receipt.LaunchDigest, nonce, false)
		b111BuilderPrivateHandshake(t, binary, env, workspace, state, reviewPath, cfgPath, launch, claim.ReviewDigest, receipt.LaunchDigest, strings.Repeat("cd", 32), true)
		if v := cold(); !reflect.DeepEqual(v, receipt) || v.Team != nil {
			t.Fatal("wrong or abandoned child consumed original", v)
		}
		noRuns()
		checkCounts(before)
		invoke(-1, true, foreground...)
		invoke(-1, true, start...)
		noRuns()
		checkCounts(before)
		t.Log("Actual original launch reservation, real private child READY but no GO, separate valid wrong-nonce GO refused; no consume, no Run or root/Join HTTP, foreground and detached same-launch refused")
	} else {
		mu.Lock()
		allowRoots = true
		mu.Unlock()
		// Output waits for the actual initiating process to exit and be reaped.
		// Root HTTP barriers remain held until after that process is gone.
		read(invoke(0, true, start...), &receipt)
		checkReceipt(receipt, "child_consumed")
		select {
		case <-both:
		case <-time.After(12 * time.Second):
			t.Fatal("two original physical roots never reached held request")
		}
		held := cold()
		checkReceipt(held, "child_consumed")
		if held.LaunchDigest != receipt.LaunchDigest {
			t.Fatal("original launch digest drift")
		}
		expectedHeld := map[string]int{"probe": 2, "coordinator": 1, "east": 1, "west": 1}
		checkCounts(expectedHeld)
		// Original host is consumed while the exact two root HTTP calls are
		// blocked: neither foreground nor another detached start may dispatch.
		invoke(-1, true, foreground...)
		invoke(-1, true, start...)
		checkCounts(expectedHeld)
		if mode == "killed_after_original_requests" {
			// The binary path is generated uniquely for this test and the command
			// is exact. Never signal an unrelated or ambiguous process/PID.
			pid := b111OwnedDetachedChildPID(t, binary)
			if e := syscall.Kill(pid, syscall.SIGKILL); e != nil {
				t.Fatal("kill only exact fixture child", e)
			}
			seen := map[string]bool{}
			for len(seen) < 2 {
				select {
				case v := <-disconnect:
					seen[v] = true
				case <-time.After(12 * time.Second):
					t.Fatal("original physical child connections not disconnected", seen)
				}
			}
			if !seen["east"] || !seen["west"] {
				t.Fatal("wrong original killed requests")
			}
			v := cold()
			checkReceipt(v, "child_consumed")
			if v.Team != nil && (v.Team.Decision != nil || v.Team.Join != nil || v.Team.Status == "waiting_human" || v.Team.Status == "accepted") {
				t.Fatal("unknown killed original promoted", v)
			}
			invoke(-1, true, foreground...)
			invoke(-1, true, start...)
			checkCounts(expectedHeld)
			runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
			if e != nil || len(runs) != 2 {
				t.Fatal("killed child should have only original two Runs", runs, e)
			}
			ids := map[domain.RunID]bool{}
			for _, r := range runs {
				ids[r.ID] = true
			}
			if !ids[claim.Claims[0].RunID] || !ids[claim.Claims[1].RunID] {
				t.Fatal("unknown original Run identities changed", ids)
			}
			t.Log("Actual exact fixture detached child killed after two original physical HTTP starts, both clients disconnected; original child_consumed cold not success/liveness; two original Runs, no Join/new send/replay")
		} else {
			// Detached child already accepted the original host slot and the
			// launcher is gone. Release only our local physical root barriers.
			releaseRoots()
			var final app.BuilderAutoJoinHostReceiptV1
			until := time.Now().Add(25 * time.Second)
			for time.Now().Before(until) {
				final = cold()
				if final.Team != nil && final.Team.Status == "waiting_human" {
					break
				}
				time.Sleep(80 * time.Millisecond)
			}
			checkReceipt(final, "child_consumed")
			v := final.Team
			if v == nil || v.Status != "waiting_human" || v.Sequence != 2 || v.Decision != nil || v.HumanStepID != "human-gate" || v.Join == nil || v.Join.RunID != permit.Join.RunID || v.Join.Status != "succeeded" || v.Join.ModelAttempts != 1 || v.Join.Reads != 0 || v.Roots[0].RunID != claim.Claims[0].RunID || v.Roots[1].RunID != claim.Claims[1].RunID || v.Roots[0].Status != "succeeded" || v.Roots[1].Status != "succeeded" || v.Roots[0].ModelAttempts != 2 || v.Roots[1].ModelAttempts != 2 || v.Roots[0].Reads != 1 || v.Roots[1].Reads != 1 {
				t.Fatal("same original detached Team did not reach human gate", v)
			}
			expected := map[string]int{"probe": 2, "coordinator": 1, "east": 2, "west": 2, "join": 1}
			checkCounts(expected)
			invoke(-1, true, foreground...)
			invoke(-1, true, start...)
			checkCounts(expected)
			runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
			if e != nil || len(runs) != 3 {
				t.Fatal("extra/missing original Runs", runs, e)
			}
			ids := map[domain.RunID]bool{}
			for _, r := range runs {
				ids[r.ID] = true
			}
			if !ids[claim.Claims[0].RunID] || !ids[claim.Claims[1].RunID] || !ids[permit.Join.RunID] {
				t.Fatal("wrong three original Run identities", ids)
			}
			t.Log("Actual original production launcher reaped before releasing both physical roots; exactly two+two+one model HTTP, same three reviewed Runs, one Join waiting_human, no human acceptance or replay")
		}
	}
	// Exact original history is cold without the current credential or review/
	// config file, and never gains authority. Only fixture-owned files move.
	prior := count()
	beforeCold := cold()
	for _, p := range []string{keyPath, cfgPath, reviewPath, endpointPath, caPath} {
		if e := os.Rename(p, p+".absent-fixture"); e != nil {
			t.Fatal(e)
		}
	}
	v := cold()
	checkReceipt(v, receipt.Status)
	if v.LaunchDigest != receipt.LaunchDigest || !reflect.DeepEqual(v, beforeCold) {
		t.Fatal("exact original cold fact changed without current config or key", v, beforeCold)
	}
	var exact app.BuilderAutoJoinHostReceiptV1
	read(invoke(0, false, append(append([]string{}, coldArgs...), "--launch-digest", receipt.LaunchDigest)...), &exact)
	if !reflect.DeepEqual(exact, v) {
		t.Fatal("optional lost-ACK original locator differs")
	}
	invoke(-1, false, append(append([]string{}, coldArgs...), "--launch-digest", "sha256:"+strings.Repeat("c", 64))...)
	checkCounts(prior)
	for name, pin := range pins {
		p := filepath.Join(workspace, name)
		i, e := os.Lstat(p)
		b, be := os.ReadFile(p)
		if e != nil || be != nil || !os.SameFile(pin.info, i) || pin.info.Mode() != i.Mode() || !bytes.Equal(pin.raw, b) {
			t.Fatal("worker changed original source", name, e, be)
		}
	}
	entries, e := os.ReadDir(workspace)
	if e != nil || len(entries) != 2 {
		t.Fatal("unexpected source writes", entries, e)
	}
}

func b111OwnedDetachedChildPID(t *testing.T, binary string) int {
	t.Helper()
	want := binary + " runtime-host service builder-auto-join-child-v1"
	out, e := exec.Command("/usr/bin/pgrep", "-f", "-x", regexp.QuoteMeta(want)).Output()
	ids := strings.Fields(string(out))
	if e != nil || len(ids) != 1 {
		t.Fatal("no uniquely identifiable exact test child; refusing to signal", e, len(ids))
	}
	pid, e := strconv.Atoi(ids[0])
	if e != nil || pid <= 1 || pid == os.Getpid() {
		t.Fatal("invalid detached fixture pid")
	}
	out, e = exec.Command("/bin/ps", "-ww", "-p", strconv.Itoa(pid), "-o", "command=").Output()
	if e != nil || strings.TrimSpace(string(out)) != want {
		t.Fatal("exact detached fixture process identity unavailable; refusing signal", e)
	}
	return pid
}

func b111BuilderPrivateHandshake(t *testing.T, binary string, env []string, workspace, state, reviewPath, configPath, launch, reviewDigest, launchDigest, nonce string, sendGo bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	input, write, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer input.Close()
	defer write.Close()
	read, output, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer read.Close()
	defer output.Close()
	fds := []*os.File{input, output}
	for _, p := range []string{workspace, state, reviewPath, configPath} {
		f, e := os.Open(p)
		if e != nil {
			t.Fatal(e)
		}
		defer f.Close()
		fds = append(fds, f)
	}
	cmd := exec.CommandContext(ctx, binary, "runtime-host", "service", "builder-auto-join-child-v1")
	cmd.Dir = workspace
	cmd.Env = append(append([]string{}, env...), "YIFOLD_BUILDER_AUTO_JOIN_CHILD_FDS_V1=1")
	cmd.ExtraFiles = fds
	var stderr, stdout bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	_ = input.Close()
	_ = output.Close()
	_ = read.SetReadDeadline(time.Now().Add(5 * time.Second))
	_ = write.SetWriteDeadline(time.Now().Add(5 * time.Second))
	q := struct {
		Nonce        string `json:"nonce"`
		Workspace    string `json:"workspace"`
		StateDir     string `json:"state_dir"`
		ReviewPath   string `json:"review_path"`
		ConfigPath   string `json:"config_path"`
		LaunchID     string `json:"launch_id"`
		ReviewDigest string `json:"review_digest"`
		LaunchDigest string `json:"launch_digest"`
	}{nonce, workspace, state, reviewPath, configPath, launch, reviewDigest, launchDigest}
	if e := json.NewEncoder(write).Encode(q); e != nil {
		t.Fatal(e)
	}
	reader := bufio.NewReader(read)
	frame, e := reader.ReadBytes('\n')
	type msg struct {
		Phase  string `json:"phase"`
		Nonce  string `json:"nonce"`
		Digest string `json:"digest"`
	}
	ready := msg{"READY", nonce, launchDigest}
	var got msg
	if e != nil || json.Unmarshal(frame, &got) != nil || got != ready {
		t.Fatal("actual exact original private child did not reach READY", e, string(frame), stderr.String())
	}
	if sendGo {
		if e := json.NewEncoder(write).Encode(msg{"GO", nonce, launchDigest}); e != nil {
			t.Fatal(e)
		}
	}
	_ = write.Close()
	tail, e := reader.ReadBytes('\n')
	if len(tail) != 0 || e == nil {
		t.Fatal("unexpected private child ACK", string(tail), e)
	}
	e = cmd.Wait()
	var exit *exec.ExitError
	if ctx.Err() != nil || !errors.As(e, &exit) || exit.ExitCode() == 0 || stdout.Len() != 0 {
		t.Fatal("abandoned or wrong-nonce actual child not refused", e, stdout.String(), stderr.String())
	}
}
