//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB89DynamicParallelBuilderRootsE2E(t *testing.T) { b89DynamicParallelBuilderRoots(t, false) }
func TestB89DynamicParallelBuilderRootsInterruptedE2E(t *testing.T) {
	b89DynamicParallelBuilderRoots(t, true)
}
func b89DynamicParallelBuilderRoots(t *testing.T, interrupted bool) {
	t.Helper()
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, state, home, tmp := physical(), physical(), physical(), physical()
	// This process's admission call also uses an isolated HOME and never loads a
	// real user configuration or API key. Child processes receive only the allowlist.
	for key, value := range map[string]string{"HOME": home, "YIFOLD_HOME": filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state")} {
		t.Setenv(key, value)
	}
	for key := range map[string]bool{"AGENT_BASE_URL": true, "AGENT_MODEL": true, "AGENT_API_KEY_ENV": true, "AGENT_PROVIDER": true, "AGENT_PROFILE": true, "HTTP_PROXY": true, "HTTPS_PROXY": true, "ALL_PROXY": true, b87KeyEnv: true} {
		t.Setenv(key, "")
	}
	for name, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
		if err := os.WriteFile(filepath.Join(workspace, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var mu sync.Mutex
	var order []string
	var observedReads [2]string
	bothReached, releaseRoots, westDisconnected := make(chan struct{}), make(chan struct{}), make(chan struct{})
	firstRoots := map[string]bool{}
	allowRootRequests := false
	snapshot := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), order...) }
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func(msg string) { t.Error(msg); w.WriteHeader(http.StatusBadRequest) }
		var req b87BuilderWire
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req) != nil || req.Model != b87Model || len(req.Messages) == 0 {
			reject("wrong actual fixture request")
			return
		}
		last := req.Messages[len(req.Messages)-1]
		label := ""
		if len(req.Tools) == 1 && req.Tools[0].Function.Name == "contract_probe" {
			label = "probe"
		} else if len(req.Tools) == 0 {
			label = "coordinator"
		} else {
			if len(req.Tools) != 3 {
				reject("worker did not expose fixed file tools only")
				return
			}
			tools := map[string]bool{}
			for _, tool := range req.Tools {
				tools[tool.Function.Name] = true
			}
			if !tools["read_file"] || !tools["list_files"] || !tools["search_text"] || len(tools) != 3 {
				reject("worker tools not read-only file surface")
				return
			}
			for _, m := range req.Messages {
				if m.Role != "user" {
					continue
				}
				switch {
				case strings.Contains(m.Content, "Examine east inventory independently."):
					label = "east"
				case strings.Contains(m.Content, "Examine west inventory independently."):
					label = "west"
				case strings.Contains(m.Content, "Compare both original inventories without deciding acceptance."):
					label = "join"
				}
			}
		}
		ordinal := 0
		for _, s := range order {
			if strings.HasPrefix(s, label+":") {
				ordinal++
			}
		}
		ordinal++
		order = append(order, fmt.Sprintf("%s:%d", label, ordinal))
		switch label {
		case "probe":
			if ordinal == 1 && last.Role == "user" {
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
				return
			}
			if ordinal == 2 && last.Role == "tool" && last.Content == `{"value":7}` {
				b87Stream(w, nil, "ok")
				return
			}
		case "coordinator":
			if ordinal == 1 && len(req.Messages) == 2 && req.Messages[0].Role == "system" && last.Role == "user" && last.Content == b87Intent {
				b87Stream(w, nil, b87Proposal)
				return
			}
		case "east", "west":
			if !allowRootRequests {
				reject("unexpected model send before exact review file")
				return
			}
			path, body, answer, index, foreign := b87APath, b87ABody, b87AAnswer, 0, b87BAnswer
			if label == "west" {
				path, body, answer, index, foreign = b87BPath, b87BBody, b87BAnswer, 1, b87AAnswer
			}
			for _, m := range req.Messages {
				if strings.Contains(m.Content, foreign) {
					reject("independent roots leaked each other's response")
					return
				}
			}
			if ordinal == 1 && last.Role == "user" {
				if firstRoots[label] {
					reject("duplicate first root request")
					return
				}
				firstRoots[label] = true
				if len(firstRoots) == 2 {
					close(bothReached)
				}
				mu.Unlock()
				select {
				case <-releaseRoots:
				case <-time.After(8 * time.Second):
					t.Error("physical parallel barrier not released")
					mu.Lock()
					return
				}
				if interrupted && label == "west" {
					select {
					case <-r.Context().Done():
					case <-time.After(12 * time.Second):
						t.Error("West client not disconnected")
					}
					close(westDisconnected)
					mu.Lock()
					return
				}
				mu.Lock()
				args, _ := json.Marshal(map[string]string{"path": path})
				b87Stream(w, &ports.ToolCall{ID: "read-" + label, Name: "read_file", Arguments: args}, "")
				return
			}
			if ordinal == 2 && last.Role == "tool" {
				var result contract.ToolResult
				var read struct {
					Path, Content      string
					Offset, TotalBytes int64
				}
				if json.Unmarshal([]byte(last.Content), &result) == nil && result.OK && result.Code == "ok" && !result.Truncated && result.SHA256 == fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) && result.Bytes == int64(len(body)) && json.Unmarshal(result.Data, &read) == nil && read.Path == path && read.Content == body && read.Offset == 0 {
					observedReads[index] = result.SHA256
					b87Stream(w, nil, answer)
					return
				}
			}
		}
		reject(fmt.Sprintf("unexpected synthetic call %s/%d, last=%s", label, ordinal, last.Role))
	}))
	defer server.Close()
	certPath := filepath.Join(tmp, "fixture-ca.pem")
	if err := os.WriteFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 4000\n", server.URL, b87Model, b87KeyEnv)
	if err := os.WriteFile(cfgPath, []byte(yaml), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(cfgPath, config.Overrides{})
	if err != nil {
		t.Fatal(err)
	}
	factory, err := b87BuilderProvider(server.URL, certPath)
	if err != nil {
		t.Fatal(err)
	}
	svc := app.Service{NewProvider: factory}
	ctx := t.Context()
	var probe app.ProviderProbeResult
	probe, err = svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if err != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || !probe.UsageStreamed || probe.EvidenceFingerprint == "" {
		t.Fatalf("actual probe failed: %+v %v", probe, err)
	}
	if _, err := svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "isolated synthetic TLS probe only"}); err != nil {
		t.Fatal(err)
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	newCommand := func(callCtx context.Context, configFlag bool, args ...string) *exec.Cmd {
		args = append(append([]string(nil), args...), "--workspace", workspace, "--state-dir", state, "--json")
		if configFlag {
			args = append(args, "--config", cfgPath)
		}
		command := exec.CommandContext(callCtx, binary, append([]string{"-test.run=^TestB87DynamicBuilderCLIChild$", "--"}, args...)...)
		command.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B87_CHILD=1", "YIFOLD_B87_ENDPOINT=" + server.URL, "YIFOLD_B87_CA=" + certPath}
		return command
	}
	invoke := func(success bool, configFlag bool, args ...string) []byte {
		t.Helper()
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		command := newCommand(callCtx, configFlag, args...)
		var stderr bytes.Buffer
		command.Stderr = &stderr
		out, e := command.Output()
		if (e == nil) != success {
			t.Fatalf("CLI %v success=%v actual=%v stdout=%s stderr=%s", args[:2], success, e, out, stderr.String())
		}
		return out
	}
	read := func(out []byte, dest any) {
		t.Helper()
		if err := json.Unmarshal(out, dest); err != nil {
			t.Fatalf("decode actual CLI response: %s %v", out, err)
		}
	}
	count := func(want []string) {
		t.Helper()
		if actual := snapshot(); !reflect.DeepEqual(want, actual) {
			t.Fatalf("actual TLS calls = %v, want %v", actual, want)
		}
	}
	expected := []string{"probe:1", "probe:2"}
	var source app.BuilderAgentDraftSourceReview
	read(invoke(true, true, "workflow", "builder-agent-draft-preview", "--preset", "b87-local", "--intent", b87Intent), &source)
	count(expected)
	if source.Intent != b87Intent || source.Digest == "" || source.Destination != server.URL {
		t.Fatal("wrong coordinator review")
	}
	invoke(false, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", "sha256:"+strings.Repeat("a", 64))
	count(expected)
	raw := invoke(true, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", source.Digest)
	expected = append(expected, "coordinator:1")
	count(expected)
	var candidate app.BuilderAgentDraftCandidate
	read(raw, &candidate)
	if !candidate.Review.ReviewOnly || len(candidate.Review.Draft.Nodes) != 4 || candidate.Review.Draft.Nodes[0].ID != "east-root" || candidate.Review.Draft.Nodes[1].ID != "west-root" || !reflect.DeepEqual(candidate.Review.Draft.Nodes[2].DependsOn, []string{"east-root", "west-root"}) || candidate.Review.Draft.Nodes[3].ID != "human-gate" {
		t.Fatal("dynamic proposal was not preserved")
	}
	const draft, launch = "b89-parallel-draft", "b89-parallel-launch"
	candidatePath := filepath.Join(tmp, "candidate.json")
	if err := os.WriteFile(candidatePath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	saveArgs := []string{"workflow", "builder-save", draft, candidatePath, "--from-agent-candidate", "--intent", b87Intent, "--expected-revision", "0", "--confirm-digest"}
	invoke(false, true, append(saveArgs, "sha256:"+strings.Repeat("b", 64))...)
	count(expected)
	var saved app.WorkflowBuilderVersion
	read(invoke(true, true, append(saveArgs, candidate.Review.Digest)...), &saved)
	count(expected)
	if saved.ID != draft || saved.Revision != 1 || saved.Review.Digest != candidate.Review.Digest || !reflect.DeepEqual(saved.Review.Draft, candidate.Review.Draft) {
		t.Fatal("frozen saved candidate differs")
	}
	var coldDraft app.WorkflowBuilderVersion
	read(invoke(true, true, "workflow", "builder-get", draft, "--revision", "1"), &coldDraft)
	if !reflect.DeepEqual(saved, coldDraft) {
		t.Fatal("cold draft differs")
	}
	launchArgs := []string{draft, "--revision", "1", "--preset", "b87-local", "--launch-id", launch}
	var reviewed app.BuilderAgentParallelRootsReviewV1
	read(invoke(true, true, append([]string{"workflow", "builder-agent-parallel-roots-preview"}, launchArgs...)...), &reviewed)
	count(expected)
	if reviewed.Claim.DraftDigest != saved.Review.Digest || len(reviewed.Claim.Claims) != 2 || reviewed.Claim.Claims[0].StepID != "east-root" || reviewed.Claim.Claims[1].StepID != "west-root" || reviewed.Destination != server.URL {
		t.Fatal("wrong reviewed parallel graph")
	}
	reviewFile := filepath.Join(tmp, "parallel-review.json")
	rawReview, err := json.Marshal(reviewed)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(reviewFile, rawReview, 0600); err != nil {
		t.Fatal(err)
	}
	start := []string{"workflow", "builder-agent-parallel-roots-start", reviewFile, "--confirm-digest", reviewed.Claim.ReviewDigest}
	invoke(false, true, append(append([]string{}, start[:len(start)-1]...), "sha256:"+strings.Repeat("c", 64))...)
	count(expected)
	// Exact human-visible reviewed DTO required. Go's case-insensitive
	// struct decoding alone previously accepted this different member.
	aliasPath := filepath.Join(tmp, "alias-review.json")
	alias := bytes.Replace(rawReview, []byte(`"workspace":`), []byte(`"Workspace":`), 1)
	if bytes.Equal(alias, rawReview) {
		t.Fatal("test alias missing")
	}
	if err = os.WriteFile(aliasPath, alias, 0600); err != nil {
		t.Fatal(err)
	}
	aliasStart := append([]string{}, start...)
	aliasStart[2] = aliasPath
	invoke(false, true, aliasStart...)
	count(expected)
	// The reader itself must reject invalid UTF-8, even when Go's JSON
	// normalization would give the same typed value as a valid review file.
	// No dispatch is attempted with either synthetic reader-only document.
	invalidUTF8Path := filepath.Join(tmp, "invalid-utf8-review.json")
	replacement := reviewed
	replacement.Model = "synthetic-\uFFFD"
	replacementRaw, err := json.Marshal(replacement)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(invalidUTF8Path, replacementRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if got, e := app.ReadBuilderAgentParallelRootsReviewFileV1(invalidUTF8Path, reviewed.Claim.ReviewDigest); e != nil || !reflect.DeepEqual(replacement, got) {
		t.Fatalf("valid UTF-8 reader control: %v", e)
	}
	invalidUTF8 := bytes.Replace(replacementRaw, []byte("\uFFFD"), []byte{0xff}, 1)
	if bytes.Equal(invalidUTF8, replacementRaw) {
		t.Fatal("invalid UTF-8 fixture missing")
	}
	if err = os.WriteFile(invalidUTF8Path, invalidUTF8, 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := app.ReadBuilderAgentParallelRootsReviewFileV1(invalidUTF8Path, reviewed.Claim.ReviewDigest); e == nil {
		t.Fatal("reader accepted invalid UTF-8 through JSON replacement")
	}
	aliasStart[2] = invalidUTF8Path
	invoke(false, true, aliasStart...)
	count(expected)
	// A user-selected symlink must not follow a different physical file.
	linkPath := filepath.Join(tmp, "symlink-review.json")
	if err = os.Symlink(reviewFile, linkPath); err != nil {
		t.Fatal(err)
	}
	aliasStart[2] = linkPath
	invoke(false, true, aliasStart...)
	count(expected)
	fifoPath := filepath.Join(tmp, "fifo-review.json")
	if err = syscall.Mkfifo(fifoPath, 0600); err != nil {
		t.Fatal(err)
	}
	aliasStart[2] = fifoPath
	invoke(false, true, aliasStart...)
	count(expected)
	tamperedPath := filepath.Join(tmp, "tampered-review.json")
	tampered := reviewed
	tampered.Destination = "https://different.invalid"
	tamperedRaw, _ := json.Marshal(tampered)
	if err = os.WriteFile(tamperedPath, tamperedRaw, 0600); err != nil {
		t.Fatal(err)
	}
	aliasStart[2] = tamperedPath
	invoke(false, true, aliasStart...)
	count(expected)
	mu.Lock()
	allowRootRequests = true
	mu.Unlock()
	status := func() app.BuilderAgentParallelRootsViewV1 {
		var v app.BuilderAgentParallelRootsViewV1
		read(invoke(true, false, "workflow", "builder-agent-parallel-roots-status", launch), &v)
		return v
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cmd := newCommand(callCtx, true, start...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	select {
	case <-bothReached:
	case <-time.After(8 * time.Second):
		t.Fatal("two first physical root requests did not overlap", snapshot(), stderr.String())
	}
	// Both handlers are blocked; neither model response has been released.
	live := status()
	if live.Status != "unconfirmed" || live.ReviewDigest != reviewed.Claim.ReviewDigest || live.Roots[0].RunID == live.Roots[1].RunID {
		t.Fatal("wrong durable pair", live)
	}
	var initial [2][]domain.Event
	for i, root := range live.Roots {
		want := reviewed.Claim.Claims[i]
		if root.RunID != want.RunID || root.Status != "run_unconfirmed" || root.ModelAttempts != 1 || root.Reads != 0 || root.Sequence == 0 {
			t.Fatal("not exact original before first response", root)
		}
		v, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, root.RunID, true)
		if e != nil || len(v.Events) == 0 || v.Events[0].EventID != want.CreationEventID || v.Projection.SessionID != want.SessionID {
			t.Fatal("original real creation missing", e)
		}
		initial[i] = v.Events
	}
	actual := snapshot()
	if len(actual) != len(expected)+2 || !reflect.DeepEqual(actual[:len(expected)], expected) || actual[len(expected)] == actual[len(expected)+1] {
		t.Fatal("unexpected overlap calls", actual)
	}
	// Both real model streams are held at the fixture; the ordinary writer
	// must still be unable to acquire the original canonical workspace lease.
	if _, e := svc.Run(ctx, app.RunOptions{Task: "ordinary run must remain blocked", Workspace: workspace, StateDir: state, Config: cfg}); e == nil {
		t.Fatal("ordinary root bypassed canonical live lease")
	}
	invoke(false, true, start...)
	if !reflect.DeepEqual(snapshot(), actual) {
		t.Fatal("ordinary/concurrent same-launch request dispatched")
	}
	close(releaseRoots)
	if interrupted {
		var partial app.BuilderAgentParallelRootsViewV1
		deadline := time.Now().Add(5 * time.Second)
		for {
			partial = status()
			if partial.Roots[0].Status == "succeeded" {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("East not real terminal while West held", partial, stderr.String())
			}
			time.Sleep(20 * time.Millisecond)
		}
		if partial.Roots[1].Status != "run_unconfirmed" || partial.Roots[1].ModelAttempts != 1 || partial.Roots[1].Reads != 0 {
			t.Fatal("West not original uncertain", partial)
		}
		if err = cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if err = cmd.Wait(); err == nil {
			t.Fatal("killed process appeared successful")
		}
		waited = true
		select {
		case <-westDisconnected:
		case <-time.After(5 * time.Second):
			t.Fatal("West did not disconnect")
		}
		cold := status()
		if !reflect.DeepEqual(cold, partial) {
			t.Fatal("cold claim/Run heads changed", cold, partial)
		}
		before := snapshot()
		invoke(false, true, start...)
		invoke(false, true, "resume", string(cold.Roots[1].RunID))
		var serial app.BuilderAgentReview
		read(invoke(true, true, append([]string{"workflow", "builder-agent-preview"}, launchArgs...)...), &serial)
		invoke(false, true, append(append([]string{"workflow", "builder-agent-start"}, launchArgs...), "--confirm-digest", serial.Digest)...)
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("old/duplicate generic dispatch sent more requests")
		}
		cancelArgs := []string{"workflow", "builder-agent-parallel-roots-cancel", launch, "--run-id", string(cold.Roots[1].RunID), "--expected-seq", strconv.FormatUint(cold.Roots[1].Sequence, 10), "--expected-event-hash", cold.Roots[1].EventHash, "--reason", "explicit original interrupted read-only run stop"}
		stale := append([]string{}, cancelArgs...)
		stale[6] = "1"
		invoke(false, true, stale...)
		var stopped app.BuilderAgentParallelRootsViewV1
		read(invoke(true, true, cancelArgs...), &stopped)
		if stopped.Roots[0] != cold.Roots[0] || stopped.Roots[1].RunID != cold.Roots[1].RunID || stopped.Roots[1].Status != "failed" || stopped.Roots[1].Sequence <= cold.Roots[1].Sequence || stopped.Status != "roots_stopped" {
			t.Fatal("original explicit stop not settled", stopped)
		}
		if !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("explicit stop generated a request")
		}
		invoke(false, true, cancelArgs...)
		invoke(false, true, start...)
		if !reflect.DeepEqual(status(), stopped) || !reflect.DeepEqual(before, snapshot()) {
			t.Fatal("stale stop or replay changed original facts")
		}
	} else {
		if err = cmd.Wait(); err != nil {
			t.Fatal(err, stdout.String(), stderr.String())
		}
		waited = true
		var completed app.BuilderAgentParallelRootsViewV1
		read(stdout.Bytes(), &completed)
		if completed.Status != "roots_succeeded" || !reflect.DeepEqual(status(), completed) {
			t.Fatal("real parallel root result mismatch", completed)
		}
		before := snapshot()
		if len(before) != len(expected)+4 {
			t.Fatal("exact physical requests differ", before)
		}
		mu.Lock()
		reads := observedReads
		mu.Unlock()
		for i, root := range completed.Roots {
			if root.RunID != reviewed.Claim.Claims[i].RunID || root.ModelAttempts != 2 || root.Reads != 1 || root.Status != "succeeded" || root.ResponseDigest == "" || reads[i] == "" {
				t.Fatal("missing actual independent read/result", root, reads)
			}
			v, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, root.RunID, true)
			if e != nil || len(v.Events) < len(initial[i]) || !reflect.DeepEqual(v.Events[:len(initial[i])], initial[i]) {
				t.Fatal("original Run prefix changed", e)
			}
		}
		invoke(false, true, start...)
		if !reflect.DeepEqual(snapshot(), before) || !reflect.DeepEqual(status(), completed) {
			t.Fatal("replay changed original pair")
		}
	}
	for path, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
		raw, e := os.ReadFile(filepath.Join(workspace, path))
		if e != nil || string(raw) != body {
			t.Fatal("readonly root modified original file", e)
		}
	}
	rows, err := os.ReadDir(workspace)
	if err != nil || len(rows) != 2 {
		t.Fatal("root wrote workspace", rows, err)
	}
	callsBefore := snapshot()
	for _, root := range reviewed.Claim.Claims {
		if _, e := svc.Run(ctx, app.RunOptions{Task: "forbidden generic reuse", Workspace: workspace, StateDir: state, Config: cfg, PreassignedRunID: root.RunID}); e == nil {
			t.Fatal("generic preassigned Run identity reuse")
		}
	}
	if !reflect.DeepEqual(callsBefore, snapshot()) {
		t.Fatal("generic identity takeover sent request")
	}
	runs, err := (app.Service{}).ListRuns(ctx, workspace, state, cfg)
	if err != nil || len(runs) != 2 {
		t.Fatal("not exactly two original root Runs; no downstream", runs, err)
	}
	t.Logf("physical overlap confirmed before release, interrupted=%v calls=%v; no downstream or real model", interrupted, snapshot())
}
