//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	b87Intent     = "Compare two independent inventory records and summarize their disagreement"
	b87APath      = "inventory-east.txt"
	b87BPath      = "inventory-west.txt"
	b87ABody      = "east boxes: 31\n"
	b87BBody      = "west boxes: 27\n"
	b87AAnswer    = "East physical inventory lists 31 boxes."
	b87BAnswer    = "West physical inventory lists 27 boxes."
	b87JoinAnswer = "The declarations differ by four boxes; a human must verify the discrepancy."
	b87Proposal   = `{"name":"Independent inventory reconciliation","nodes":[{"id":"east-root","kind":"analyse","goal":"Examine east inventory independently."},{"id":"west-root","kind":"analyse","goal":"Examine west inventory independently."},{"id":"compare-join","kind":"summarize","goal":"Compare both original inventories without deciding acceptance.","depends_on":["east-root","west-root"]},{"id":"human-gate","kind":"human","goal":"Human reviews original comparison.","depends_on":["compare-join"]}]}`
	b87Model      = "b87-fixture-model"
	b87KeyEnv     = "YIFOLD_B87_FIXTURE_UNUSED_KEY"
)

// Only the explicitly injected TLS transport is test-specific. Each command is
// the real headless cli.Command.Run, in a new OS process, using the ordinary
// persisted Builder, Workflow, admission and Run Journal implementations.
// This is a synthetic in-process model substitute reached over real loopback
// TLS, not production ModelSendTransport, and the Worker steps are serial.
func b87BuilderProvider(endpoint, certPath string) (func(config.Config) (ports.Provider, error), error) {
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || net.ParseIP(target.Hostname()) == nil || !net.ParseIP(target.Hostname()).IsLoopback() || target.Port() == "" || target.Path != "" || target.User != nil || target.RawQuery != "" || target.Fragment != "" {
		return nil, errors.New("invalid private TLS fixture endpoint")
	}
	content, err := os.ReadFile(certPath)
	if err != nil {
		return nil, err
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(content) {
		return nil, errors.New("invalid private TLS fixture CA")
	}
	return func(cfg config.Config) (ports.Provider, error) {
		if cfg.Provider.BaseURL != endpoint || cfg.Provider.Model != b87Model || cfg.Provider.APIKeyEnv != b87KeyEnv || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions {
			return nil, errors.New("foreign provider configuration blocked")
		}
		transport := &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}, Proxy: nil}
		httpClient := &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		return openaicompat.Client{BaseURL: endpoint, HTTPClient: httpClient, DisableRetry: true, Requirements: openaicompat.Requirements{RequireUsage: true, AllowedStopReasons: []string{"stop", "tool_calls"}}}, nil
	}, nil
}

func TestB87DynamicBuilderCLIChild(t *testing.T) {
	if os.Getenv("YIFOLD_B87_CHILD") != "1" {
		return
	}
	factory, err := b87BuilderProvider(os.Getenv("YIFOLD_B87_ENDPOINT"), os.Getenv("YIFOLD_B87_CA"))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Exit((cli.Command{Service: app.Service{NewProvider: factory}, Stdout: os.Stdout, Stderr: os.Stderr}).Run(context.Background(), os.Args[i+1:]))
		}
	}
	os.Exit(1)
}

type b87BuilderWire struct {
	Model    string          `json:"model"`
	Messages []ports.Message `json:"messages"`
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func b87Stream(w http.ResponseWriter, call *ports.ToolCall, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	reason := "stop"
	if call != nil {
		reason = "tool_calls"
		body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": call.ID, "type": "function", "function": map[string]string{"name": call.Name, "arguments": string(call.Arguments)}}}}}}})
		fmt.Fprintf(w, "data: %s\n\n", body)
	} else {
		body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]string{"content": text}}}})
		fmt.Fprintf(w, "data: %s\n\n", body)
	}
	fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n", reason)
	w.(http.Flusher).Flush()
}

func TestB87DynamicBuilderAgentTeamHeadlessE2E(t *testing.T) {
	b87DynamicBuilderTeam(t, false)
}

func TestB87DynamicBuilderAgentTeamInterruptedE2E(t *testing.T) {
	b87DynamicBuilderTeam(t, true)
}

func b87DynamicBuilderTeam(t *testing.T, interrupted bool) {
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
	var joinPrompt string
	var observedReads [2]string
	westReached, westDisconnected := make(chan struct{}), make(chan struct{})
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
				if interrupted && label == "west" {
					// This request physically reached the local TLS endpoint, but
					// no response is returned. East had already settled and West
					// has an original active attempt. The test will kill the CLI.
					close(westReached)
					mu.Unlock()
					select {
					case <-r.Context().Done():
					case <-time.After(12 * time.Second):
						t.Error("interrupted client did not disconnect within the bounded fixture")
					}
					close(westDisconnected)
					mu.Lock()
					return
				}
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
		case "join":
			if ordinal == 1 && last.Role == "user" && strings.Contains(last.Content, b87AAnswer) && strings.Contains(last.Content, b87BAnswer) && strings.Contains(last.Content, "节点 east-root，尝试 1，制品 sha256:") && strings.Contains(last.Content, "节点 west-root，尝试 1，制品 sha256:") {
				joinPrompt = last.Content
				b87Stream(w, nil, b87JoinAnswer)
				return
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
	const draft, launch = "b87-dynamic-draft", "b87-dynamic-launch"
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
	var review app.BuilderAgentReview
	read(invoke(true, true, append([]string{"workflow", "builder-agent-preview"}, launchArgs...)...), &review)
	count(expected)
	if review.DraftDigest != saved.Review.Digest || len(review.Nodes) != 4 || !review.Nodes[0].ReadOnly || !review.Nodes[1].ReadOnly || !review.Nodes[2].ReadOnly || review.Nodes[3].ReadOnly {
		t.Fatal("role/read-only review mismatch")
	}
	start := append(append([]string{"workflow", "builder-agent-start"}, launchArgs...), "--confirm-digest")
	invoke(false, true, append(start, "sha256:"+strings.Repeat("c", 64))...)
	count(expected)
	if interrupted {
		callCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := newCommand(callCtx, true, append(start, review.Digest)...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Start(); err != nil {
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
		case <-westReached:
		case <-time.After(8 * time.Second):
			t.Fatal("West request never reached pinned TLS fixture")
		}
		expected = append(expected, "east:1", "east:2", "west:1")
		count(expected)
		var active app.WorkflowStatusView
		read(invoke(true, false, "workflow", "builder-agent-status", launch), &active)
		if active.WorkflowID == "" || len(active.Steps) != 4 || active.ResumeIndex != 1 || active.Finished || active.Steps[0].State != "succeeded" || active.Steps[0].RunID == "" || active.Steps[1].State != "running" || active.Steps[1].RunID == "" || len(active.Steps[1].Attempts) != 1 || active.Steps[1].Attempts[0].Terminal != nil || active.Steps[2].RunID != "" || active.Steps[3].RunID != "" {
			t.Fatalf("original West attempt not durable before interruption: %+v", active)
		}
		east, west := active.Steps[0].RunID, active.Steps[1].RunID
		x, err := (app.Service{}).Inspect(ctx, workspace, state, cfg, east, true)
		if err != nil || x.Projection.State != domain.RunCompleted {
			t.Fatal("East not completed before interruption", err)
		}
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil {
			t.Fatal("killed process reported success")
		}
		waited = true
		select {
		case <-westDisconnected:
		case <-time.After(5 * time.Second):
			t.Fatal("killed original TLS request did not disconnect")
		}
		var cold app.WorkflowStatusView
		read(invoke(true, false, "workflow", "builder-agent-status", launch), &cold)
		if cold.WorkflowID != active.WorkflowID || cold.Sequence != active.Sequence || cold.Steps[0].RunID != east || cold.Steps[1].RunID != west || cold.Steps[1].Attempts[0].Terminal != nil || cold.Finished || cold.Steps[2].RunID != "" {
			t.Fatalf("cold read rewrote the original interrupted attempt: %+v", cold)
		}
		unknown, err := (app.Service{}).Inspect(ctx, workspace, state, cfg, west, true)
		if err != nil || unknown.Projection.State != domain.RunRunning {
			t.Fatal("cannot verify original interrupted West run", err)
		}
		started, responses := 0, 0
		for _, event := range unknown.Events {
			switch event.Type {
			case domain.EventModelRequestStarted:
				started++
			case domain.EventModelResponseFinished:
				responses++
			}
		}
		if started != 1 || responses != 0 {
			t.Fatalf("unknown original response facts: starts=%d responses=%d", started, responses)
		}
		seq := strconv.FormatUint(cold.Sequence, 10)
		invoke(false, true, append(start, review.Digest)...)
		invoke(false, true, "workflow", "builder-agent-settle", cold.WorkflowID, "--seq", seq, "--run", string(west))
		invoke(false, true, "workflow", "builder-agent-step-run", cold.WorkflowID, "--confirm-digest", review.Digest)
		invoke(false, true, "workflow", "cancel", cold.WorkflowID, "--seq", strconv.FormatUint(cold.Sequence-1, 10), "--reason", "stale cancel must fail")
		count(expected)
		var unchanged app.WorkflowStatusView
		read(invoke(true, false, "workflow", "builder-agent-status", launch), &unchanged)
		if !reflect.DeepEqual(cold, unchanged) {
			t.Fatal("rejected recovery changed original workflow")
		}
		var closed app.WorkflowOutcome
		read(invoke(true, true, "workflow", "cancel", cold.WorkflowID, "--seq", seq, "--reason", "explicitly cancel original interrupted read-only attempt; do not replay"), &closed)
		count(expected)
		if closed.View.WorkflowID != cold.WorkflowID || !closed.View.Finished || closed.View.FinishState != "cancelled" || closed.View.Steps[0].RunID != east || closed.View.Steps[1].RunID != west || len(closed.View.Steps[1].Attempts) != 1 || closed.View.Steps[1].Attempts[0].Terminal == nil || closed.View.Steps[2].RunID != "" || closed.View.Steps[3].RunID != "" {
			t.Fatalf("explicit original cancel did not settle without replay: %+v", closed)
		}
		finalEast, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, east, true)
		if e != nil || !reflect.DeepEqual(finalEast.Events, x.Events) {
			t.Fatal("prior settled root changed", e)
		}
		finalWest, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, west, true)
		if e != nil || !finalWest.Projection.Terminal() || len(finalWest.Events) <= len(unknown.Events) || !reflect.DeepEqual(finalWest.Events[:len(unknown.Events)], unknown.Events) {
			t.Fatal("original interrupted run not settled from retained prefix", e)
		}
		for _, event := range finalWest.Events[len(unknown.Events):] {
			if event.Type == domain.EventModelRequestStarted || event.Type == domain.EventModelResponseFinished || event.Type == domain.EventOperationStarted {
				t.Fatal("cancel replayed an original send or started an operation")
			}
		}
		for path, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
			actual, e := os.ReadFile(filepath.Join(workspace, path))
			if e != nil || string(actual) != body {
				t.Fatal("source changed on cancellation", e)
			}
		}
		files, e := os.ReadDir(workspace)
		if e != nil || len(files) != 2 {
			t.Fatal("source tree changed on cancellation", e)
		}
		t.Logf("actual process killed after first Worker terminal and second physical TLS request started; original unknown response kept, explicit same-sequence workflow cancel; calls=%v, no replay or join", snapshot())
		return
	}
	var outcome app.WorkflowOutcome
	read(invoke(true, true, append(start, review.Digest)...), &outcome)
	expected = append(expected, "east:1", "east:2", "west:1", "west:2", "join:1")
	count(expected)
	view := outcome.View
	if view.WorkflowID == "" || view.Definition == nil || len(view.Steps) != 4 || view.ResumeIndex != 3 || view.Finished || view.Phase != "waiting_human" || view.Verification != nil || view.TaskID != "" {
		t.Fatalf("expected original human gate, not Task acceptance: %+v", view)
	}
	var cold app.WorkflowStatusView
	read(invoke(true, false, "workflow", "builder-agent-status", launch), &cold)
	if !reflect.DeepEqual(view, cold) {
		t.Fatal("cold original workflow differs")
	}
	count(expected)
	var wave app.BuilderAgentWaveView
	read(invoke(true, false, "workflow", "builder-agent-status", launch, "--ready-wave"), &wave)
	if wave.Wave == nil || wave.Wave.HumanReview != "human-gate" || len(wave.Wave.ReadyWorkers) != 0 {
		t.Fatal("human gate not dependency ready", wave)
	}
	runIDs, sessions := map[domain.RunID]bool{}, map[string]bool{}
	originalHistories := map[domain.RunID][]domain.Event{}
	answers := []string{b87AAnswer, b87BAnswer, b87JoinAnswer}
	for i, step := range view.Steps[:3] {
		if step.State != "succeeded" || step.RunID == "" || runIDs[step.RunID] || len(step.Attempts) != 1 || step.Attempts[0].Terminal == nil || step.Output.Ref == "" {
			t.Fatal("missing distinct original Worker identity", step)
		}
		runIDs[step.RunID] = true
		observed, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, step.RunID, true)
		if e != nil {
			t.Fatal(e)
		}
		p, e := domain.Replay(observed.Events)
		if e != nil || p.State != domain.RunCompleted || p.ID != step.RunID || p.WorkspaceHash != view.WorkspaceHash || p.SessionID == "" || sessions[p.SessionID] {
			t.Fatal("unverified independent Journal", e)
		}
		sessions[p.SessionID] = true
		tail := observed.Events[len(observed.Events)-1]
		a := step.Attempts[0]
		if tail.Seq != a.Terminal.Sequence || tail.EventHash != a.Terminal.EventHash || tail.Type != domain.EventRunCompleted {
			t.Fatal("terminal anchor differs")
		}
		var final struct {
			FinalResponse string `json:"final_response"`
		}
		if json.Unmarshal(tail.Payload, &final) != nil || final.FinalResponse != answers[i] {
			t.Fatal("actual Worker answer differs", i)
		}
		originalHistories[step.RunID] = observed.Events
	}
	if view.Steps[3].State != "pending" || view.Steps[3].RunID != "" || len(view.Steps[3].Attempts) != 0 {
		t.Fatal("human approval fabricated")
	}
	mu.Lock()
	joined, reads := joinPrompt, observedReads
	mu.Unlock()
	if reads[0] == "" || reads[1] == "" || !strings.Contains(joined, view.Steps[0].Output.Ref) || !strings.Contains(joined, view.Steps[1].Output.Ref) {
		t.Fatal("actual join lacks both original read/receipt identities")
	}
	invoke(false, true, append(start, review.Digest)...)
	count(expected)
	invoke(false, true, "workflow", "builder-agent-step-run", view.WorkflowID, "--confirm-digest", review.Digest)
	count(expected)
	var finalView app.WorkflowStatusView
	read(invoke(true, false, "workflow", "builder-agent-status", launch), &finalView)
	if !reflect.DeepEqual(cold, finalView) {
		t.Fatal("replay modified original workflow")
	}
	for id, original := range originalHistories {
		after, e := (app.Service{}).Inspect(ctx, workspace, state, cfg, id, true)
		if e != nil || !reflect.DeepEqual(after.Events, original) {
			t.Fatal("original Run changed", e)
		}
	}
	files, err := os.ReadDir(workspace)
	if err != nil || len(files) != 2 {
		t.Fatal("read-only source modified", err)
	}
	for path, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
		actual, e := os.ReadFile(filepath.Join(workspace, path))
		if e != nil || string(actual) != body {
			t.Fatal("source changed", e)
		}
	}
	t.Logf("actual fresh headless CLI subprocesses: TLS calls=%v; 3 distinct real serial Runs and exact joins to human gate; no Task acceptance, overlap or real external model claim", snapshot())
}
