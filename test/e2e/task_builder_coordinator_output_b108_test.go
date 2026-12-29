//go:build e2e && (darwin || linux)

package e2e_test

import (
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
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 真实本机 TLS（测试注入端口，无生产 HTTP intent/receipt），原 CLI 一次授权。
// 所有响应私密标记均是合成数据，诊断只允许固定事实分类和已核用量。
func TestB108TaskBuilderCoordinatorOutputBudgetActualCLI(t *testing.T) {
	t.Run("high_config", func(t *testing.T) { b108CoordinatorOutputBudgetActual(t, 16384) })
	t.Run("low_generation", func(t *testing.T) { b108CoordinatorOutputBudgetActual(t, 8192) })
}

func b108CoordinatorOutputBudgetActual(t *testing.T, generationCap int) {
	physical := func() string {
		t.Helper()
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
	for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", b87KeyEnv, "YIFOLD_B105_CHILD"} {
		t.Setenv(k, "")
	}
	const rawSentinel = "B108-SYNTHETIC-PRIVATE-RAW-RESPONSE"
	const reasonSentinel = "B108-SYNTHETIC-PRIVATE-REASONING"
	const fileSentinel = "B108-SYNTHETIC-PRIVATE-FILE"
	const eastPath = "inventory-east.txt"
	const westPath = "inventory-west.txt"
	const strictProposal = `{"name":"Independent inventory comparison","nodes":[{"id":"analyse-a","kind":"analyse","goal":"Examine inventory-east.txt independently."},{"id":"analyse-b","kind":"analyse","goal":"Examine inventory-west.txt independently."},{"id":"summarize","kind":"summarize","goal":"Compare both original observations without deciding acceptance.","depends_on":["analyse-a","analyse-b"]},{"id":"human","kind":"human","goal":"Human checks original comparison.","depends_on":["summarize"]}]}`
	type responseCase struct {
		name, body, finish    string
		outputCap, completion int
		explicit              bool
	}
	proposals := []responseCase{
		{"legacy_length", "", "length", 4000, 4000, false},
		{"expanded_length", "", "length", 16384, 16384, true},
		{"expanded_success", strictProposal, "stop", 16384, 6000, true},
	}
	proposalByMode := map[string]responseCase{}
	for _, p := range proposals {
		proposalByMode[p.name] = p
	}
	for _, name := range []string{"AGENTS.md", "unselected.txt", eastPath, westPath} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(fileSentinel), 0600); e != nil {
			t.Fatal(e)
		}
	}
	sourceInfo := map[string]os.FileInfo{}
	for _, name := range []string{"AGENTS.md", "unselected.txt", eastPath, westPath} {
		info, e := os.Lstat(filepath.Join(workspace, name))
		if e != nil {
			t.Fatal(e)
		}
		sourceInfo[name] = info
	}
	var probes, coords atomic.Int32
	var mu sync.Mutex
	var mode, expectedIntent, expectedInstructions string
	var cap int
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var wire struct {
			b87BuilderWire
			MaxTokens int `json:"max_tokens"`
		}
		if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&wire) != nil || wire.Model != b87Model || len(wire.Messages) == 0 {
			t.Error("invalid private TLS wire")
			w.WriteHeader(400)
			return
		}
		if len(wire.Tools) == 1 && wire.Tools[0].Function.Name == "contract_probe" {
			switch probes.Add(1) {
			case 1:
				b87Stream(w, &ports.ToolCall{ID: "probe-id", Name: "contract_probe", Arguments: json.RawMessage(`{"value":7}`)}, "")
				return
			case 2:
				b87Stream(w, nil, "ok")
				return
			}
			t.Error("unexpected probe resend")
			w.WriteHeader(400)
			return
		}
		coords.Add(1)
		mu.Lock()
		m, intent, instructions, output := mode, expectedIntent, expectedInstructions, cap
		mu.Unlock()
		if m == "" || wire.MaxTokens != output || len(wire.Tools) != 0 || len(wire.Messages) != 2 || wire.Messages[0].Role != "system" || wire.Messages[0].Content != instructions || wire.Messages[1].Role != "user" || wire.Messages[1].Content != intent {
			t.Error("actual coordinator data envelope changed")
			w.WriteHeader(400)
			return
		}
		for _, msg := range wire.Messages {
			if strings.Contains(msg.Content, fileSentinel) || strings.Contains(msg.Content, workspace) || strings.Contains(msg.Content, state) || strings.Contains(msg.Content, "task_") {
				t.Error("unreviewed original data sent")
				w.WriteHeader(400)
				return
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(200)
		w.(http.Flusher).Flush()
		frame := func(text, finish string, completion int) {
			choice := map[string]any{"delta": map[string]any{"content": text, "reasoning_content": reasonSentinel}}
			if finish != "" {
				choice["finish_reason"] = finish
			}
			ev := map[string]any{"choices": []any{choice}}
			ev["usage"] = map[string]int{"prompt_tokens": 868, "completion_tokens": completion, "total_tokens": 868 + completion}
			raw, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", raw)
			w.(http.Flusher).Flush()
		}
		finish := func() { fmt.Fprint(w, "data: [DONE]\n\n"); w.(http.Flusher).Flush() }
		response, ok := proposalByMode[m]
		if !ok {
			t.Error("unexpected coordinator proposal mode")
			return
		}
		if wire.MaxTokens != response.outputCap {
			t.Error("actual original output cap not exact")
			return
		}
		frame(response.body, response.finish, response.completion)
		finish()
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n        context_window_tokens: 65536\n        max_output_tokens: 16384\n      generation:\n        max_output_tokens: %d\n      request_timeout: 45s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 16384\n  max_wall_time: 10s\nverification:\n  commands:\n    - id: inventory-audit\n      argv: [./never-execute]\n      cwd: .\n", server.URL, b87Model, b87KeyEnv, generationCap)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	wall, e := cfg.WallTime()
	if e != nil || wall != 10*time.Second || cfg.Budget.MaxOutputTokens != 16384 || cfg.Provider.Capability == nil || cfg.Provider.Capability.MaxOutputTokens != 16384 || cfg.Provider.Capability.ContextWindowTokens != 65536 || cfg.Provider.Generation == nil || cfg.Provider.Generation.MaxOutputTokens == nil || *cfg.Provider.Generation.MaxOutputTokens != generationCap {
		t.Fatal("not actual short configured wall", wall, e)
	}
	factory, e := b105CoordinatorProvider(server.URL, cert)
	if e != nil {
		t.Fatal(e)
	}
	svc := app.Service{NewProvider: factory}
	ctx := t.Context()
	probe, e := svc.CheckProvider(ctx, app.CheckProviderOptions{Config: cfg, Workspace: workspace, StateDir: state, ProbeTools: true})
	if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || probes.Load() != 2 {
		t.Fatal("actual admission", e)
	}
	if _, e = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "isolated synthetic TLS only"}); e != nil {
		t.Fatal(e)
	}
	scope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	original, e := svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: "Reconcile " + eastPath + " and " + westPath, Criteria: []contract.AcceptanceCriterion{{ID: "inventory-match", Statement: "Compare " + eastPath + " and " + westPath + " independently", Required: true, Checks: []string{"inventory-audit"}}}})
	if e != nil {
		t.Fatal(e)
	}
	baseline, e := svc.GetTask(ctx, scope, original.ID)
	if e != nil || baseline.ID != original.ID || baseline.Revision != original.Revision || baseline.WorkspaceHash != original.WorkspaceHash || baseline.Definition.AcceptanceDigest != original.Definition.AcceptanceDigest || len(baseline.Assignments) != 0 {
		t.Fatal("original cold baseline", e)
	}
	var dbPath string
	if e = filepath.WalkDir(state, func(p string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.Name() == "tasks.db" {
			if dbPath != "" {
				return errors.New("duplicate tasks db")
			}
			dbPath = p
		}
		return nil
	}); e != nil || dbPath == "" {
		t.Fatal("original database absent", e)
	}
	dbBytes, e := os.ReadFile(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	dbInfo, e := os.Lstat(dbPath)
	if e != nil {
		t.Fatal(e)
	}
	binary, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	invoke := func(t *testing.T, withConfig bool, args ...string) (int, []byte, string) {
		t.Helper()
		c, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		a := append(append([]string{}, args...), "--workspace", workspace, "--state-dir", state, "--json")
		if withConfig {
			a = append(a, "--config", cfgPath)
		}
		cmd := exec.CommandContext(c, binary, append([]string{"-test.run=^TestB105TaskBuilderCoordinatorReviewedWallActualCLI$", "--"}, a...)...)
		cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B105_CHILD=1", "YIFOLD_B105_ENDPOINT=" + server.URL, "YIFOLD_B105_CA=" + cert}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		raw, e := cmd.Output()
		if c.Err() != nil {
			t.Fatal("test wrapper expired", c.Err())
		}
		code := 0
		if e != nil {
			var x *exec.ExitError
			if !errors.As(e, &x) {
				t.Fatal(e)
			}
			code = x.ExitCode()
		}
		t.Logf("actual CLI %v exit=%d", args[:2], code)
		return code, raw, stderr.String()
	}
	checkNoPrivate := func(t *testing.T, b []byte) {
		t.Helper()
		for _, secret := range []string{rawSentinel, reasonSentinel, fileSentinel, "reasoning_content", "decode SSE JSON", server.URL, workspace, state} {
			if bytes.Contains(b, []byte(secret)) {
				t.Fatal("private or raw provider diagnostic exposed")
			}
		}
	}
	require := func(t *testing.T, want int, withConfig bool, args ...string) []byte {
		t.Helper()
		code, b, d := invoke(t, withConfig, args...)
		if code != want || want != 0 && len(b) != 0 {
			t.Fatalf("actual CLI exit=%d want=%d stderr=%s", code, want, d)
		}
		return b
	}
	checkOriginal := func(t *testing.T) {
		t.Helper()
		got, e := svc.GetTask(t.Context(), scope, original.ID)
		if e != nil || !reflect.DeepEqual(got, baseline) || len(got.Assignments) != 0 {
			t.Fatal("original Task changed", e)
		}
		i, e := os.Lstat(dbPath)
		b, re := os.ReadFile(dbPath)
		if e != nil || re != nil || !os.SameFile(i, dbInfo) || !bytes.Equal(b, dbBytes) {
			t.Fatal("original DB changed", e, re)
		}
		runs, e := svc.ListRuns(t.Context(), workspace, state, cfg)
		if e != nil || len(runs) != 0 {
			t.Fatal("coordinator created Run", e, runs)
		}
		entries, e := os.ReadDir(workspace)
		if e != nil || len(entries) != 4 {
			t.Fatal("workspace changed", e)
		}
		for p, old := range sourceInfo {
			i, e := os.Lstat(filepath.Join(workspace, p))
			b, re := os.ReadFile(filepath.Join(workspace, p))
			if e != nil || re != nil || !os.SameFile(i, old) || i.Mode() != old.Mode() || !i.ModTime().Equal(old.ModTime()) || string(b) != fileSentinel {
				t.Fatal("source changed", p, e, re)
			}
		}
		if e = filepath.WalkDir(state, func(_ string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Name() == "workflow-builder-drafts.db" || d.Name() == "workflow.db" {
				return errors.New("coordinator published graph")
			}
			return nil
		}); e != nil {
			t.Fatal(e)
		}
	}
	// 无正文 terminal length 只核原已观测用量与结束事实，不输出 reasoning。
	wantFailure := func(completion int) map[string]any {
		return map[string]any{"stage": "stream", "reason": "stop_length",
			"stream_entered": true, "stream_completed": false, "done_observed": true, "usage_observed": true,
			"context_deadline": false, "text_bytes": float64(0), "text_overflow": false,
			"stop_reason": "length", "usage": map[string]any{"prompt_tokens": float64(868), "completion_tokens": float64(completion), "total_tokens": float64(868 + completion)}}
	}
	pa := []string{"task", "builder-coordinator-preview", string(original.ID), "--expected-revision", strconv.FormatUint(original.Revision, 10), "--preset", "b87-local", "--strict-four-node-schema", "--preserve-reviewed-paths"}
	if generationCap < 16384 {
		raw := require(t, 0, true, pa...)
		var v app.TaskBuilderCoordinatorReviewV1
		var fields map[string]json.RawMessage
		if e := json.Unmarshal(raw, &v); e != nil || v.Budget.MaxOutputTokens != 4000 || json.Unmarshal(raw, &fields) != nil || fields["requested_max_output_tokens"] != nil {
			t.Fatal("legacy configured clamp not preserved", e)
		}
		p := filepath.Join(tmp, "low-before.json")
		if e := os.WriteFile(p, raw, 0600); e != nil {
			t.Fatal(e)
		}
		statusArgs := []string{"task", "builder-coordinator-status", p, "--confirm-digest", v.ReviewDigest}
		before := require(t, 0, false, statusArgs...)
		var originalStatus app.TaskBuilderCoordinatorStatusV1
		if e := json.Unmarshal(before, &originalStatus); e != nil || originalStatus.Status != "not_observed" || originalStatus.ClaimObserved {
			t.Fatal("low config preview created claim", e)
		}
		require(t, cli.ExitFailed, true, append(append([]string{}, pa...), "--max-output-tokens", "16384")...)
		after := require(t, 0, false, statusArgs...)
		if !bytes.Equal(before, after) || coords.Load() != 0 || probes.Load() != 2 {
			t.Fatal("low generation cap refused only after model send or changed original status")
		}
		files, e := filepath.Glob(filepath.Join(state, "model-sends-v1", "*.task-builder-claim.json"))
		if e != nil || len(files) != 0 {
			t.Fatal("low cap created claim", e)
		}
		checkOriginal(t)
		t.Log("actual explicit 16384 refused against configured generation8192 with base/card16384; 2 admission probes only, 0 Coordinator TLS/claims, no source writes")
		return
	}
	for _, extra := range [][]string{{"--max-output-tokens", "3999"}, {"--max-output-tokens", "16385"}, {"--max-output-tokens", "16384", "--max-output-tokens", "16384"}, {"--max-output-tokens", "016384"}} {
		require(t, cli.ExitUsage, true, append(append([]string{}, pa...), extra...)...)
	}
	if coords.Load() != 0 {
		t.Fatal("invalid output option sent model")
	}
	seen := map[string]bool{}
	for _, tc := range proposals {
		t.Run(tc.name, func(t *testing.T) {
			before := coords.Load()
			reviewArgs := append([]string{}, pa...)
			if tc.explicit {
				reviewArgs = append(reviewArgs, "--max-output-tokens", strconv.Itoa(tc.outputCap))
			}
			raw := require(t, 0, true, reviewArgs...)
			var v app.TaskBuilderCoordinatorReviewV1
			if e := json.Unmarshal(raw, &v); e != nil || v.TaskID != original.ID || v.TaskRevision != original.Revision || v.Budget.MaxWallSeconds != 10 || v.Budget.MaxOutputTokens != tc.outputCap || v.Budget.MaxRequests != 1 || seen[string(v.AttemptID)] {
				t.Fatal("wrong fresh exact review", e)
			}
			var previewFields map[string]json.RawMessage
			if e := json.Unmarshal(raw, &previewFields); e != nil {
				t.Fatal(e)
			}
			if string(previewFields["strict_four_node_schema"]) != "true" || string(previewFields["preserve_reviewed_paths"]) != "true" {
				t.Fatal("strict original review not bound")
			}
			if tc.explicit {
				if string(previewFields["requested_max_output_tokens"]) != strconv.Itoa(tc.outputCap) {
					t.Fatal("new original explicit output cap not sealed")
				}
			} else if previewFields["requested_max_output_tokens"] != nil {
				t.Fatal("legacy acquired new output marker")
			}

			if !strings.Contains(v.Intent, eastPath) || !strings.Contains(v.Intent, westPath) {
				t.Fatal("review lost exact selected path text")
			}
			seen[string(v.AttemptID)] = true
			p := filepath.Join(tmp, tc.name+".json")
			if e := os.WriteFile(p, raw, 0600); e != nil {
				t.Fatal(e)
			}
			statusArgs := []string{"task", "builder-coordinator-status", p, "--confirm-digest", v.ReviewDigest}
			cold := func() (app.TaskBuilderCoordinatorStatusV1, []byte) {
				t.Helper()
				b := require(t, 0, false, statusArgs...)
				checkNoPrivate(t, b)
				var s app.TaskBuilderCoordinatorStatusV1
				if e := json.Unmarshal(b, &s); e != nil || s.AttemptID != v.AttemptID || s.ReviewDigest != v.ReviewDigest || s.TaskID != v.TaskID || s.TaskRevision != v.TaskRevision || s.WorkspaceHash != v.WorkspaceHash || s.SendIntentObserved || s.HTTPObserved || s.HTTPStatus != nil {
					t.Fatal("cold original facts mismatch; injected transport must not fabricate ledger", e, s)
				}
				return s, b
			}
			s, _ := cold()
			if s.Status != "not_observed" || s.ClaimObserved || s.CandidateReceiptObserved || s.CandidateDigest != "" || s.FailureObservation != nil || coords.Load() != before {
				t.Fatal("preview/cold unexpectedly consumed original")
			}
			mu.Lock()
			mode, expectedIntent, expectedInstructions, cap = tc.name, v.Intent, v.Instructions, v.Budget.MaxOutputTokens
			mu.Unlock()
			args := []string{"task", "builder-coordinator-generate", p, "--confirm-digest", v.ReviewDigest, "--allow-task-goal-criteria-send"}
			if tc.explicit {
				require(t, cli.ExitUsage, true, append(append([]string{}, args...), "--max-output-tokens", "16384")...)
				if coords.Load() != before {
					t.Fatal("Generate option dispatched")
				}
			}
			code, b, d := invoke(t, true, args...)
			if coords.Load() != before+1 {
				t.Fatal("original attempt physical request count", coords.Load()-before)
			}
			checkNoPrivate(t, []byte(d))
			var candidate app.TaskBuilderCoordinatorCandidateV1
			if tc.finish == "length" {
				checkNoPrivate(t, b)
				wantDiag := "task builder-coordinator-generate: original coordinator attempt not confirmed; do not retry this review (local observation: stage=stream, reason=stop_length)"
				if code != cli.ExitFailed || len(b) != 0 || strings.TrimSpace(d) != wantDiag {
					t.Fatalf("original fixed failure diagnostic mismatch: actual code=%d got=%q want=%q", code, d, wantDiag)
				}
			} else {
				if code != 0 || json.Unmarshal(b, &candidate) != nil || !reflect.DeepEqual(candidate.Source, v) || candidate.CandidateDigest == "" || !candidate.Candidate.Review.ReviewOnly || len(candidate.Candidate.Review.Draft.Nodes) != 4 || candidate.Usage.PromptTokens != 868 || candidate.Usage.CompletionTokens != 6000 || candidate.Usage.TotalTokens != 6868 {
					t.Fatal("positive original candidate mismatch")
				}
				wantGraph, e := svc.PreviewWorkflowBuilder(t.Context(), app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, v.Intent, []byte(tc.body))
				if e != nil || !reflect.DeepEqual(wantGraph, candidate.Candidate.Review) {
					t.Fatal("actual positive graph changed", e)
				}
				{
					n := candidate.Candidate.Review.Draft.Nodes
					if n[0].ID != "analyse-a" || n[1].ID != "analyse-b" || n[2].ID != "summarize" || n[3].ID != "human" || !strings.Contains(n[0].Goal, eastPath) || !strings.Contains(n[1].Goal, westPath) || len(n[0].DependsOn) != 0 || len(n[1].DependsOn) != 0 || !reflect.DeepEqual(n[2].DependsOn, []string{"analyse-a", "analyse-b"}) || !reflect.DeepEqual(n[3].DependsOn, []string{"summarize"}) {
						t.Fatal("strict actual candidate violated original fixed graph")
					}
				}
				candidateFile := filepath.Join(tmp, "expanded-candidate.json")
				if e := os.WriteFile(candidateFile, b, 0600); e != nil {
					t.Fatal(e)
				}
				saveRaw := require(t, 0, false, "task", "builder-coordinator-save-preview", candidateFile, "--candidate-digest", candidate.CandidateDigest, "--draft-id", "b108-expanded-candidate")
				var save app.TaskBuilderCoordinatorSaveReviewV1
				if e := json.Unmarshal(saveRaw, &save); e != nil || save.DraftID != "b108-expanded-candidate" || save.Revision != 1 || !reflect.DeepEqual(save.Original, candidate) || save.SaveReviewDigest == "" || coords.Load() != before+1 {
					t.Fatal("expanded original read-only save preview refused/drifted", e)
				}
				t.Log("actual expanded candidate read-only save preview accepted original usage and cap; no save, no graph publication")
			}
			s, first := cold()
			if !s.ClaimObserved {
				t.Fatal("cold consumed original claim missing")
			}
			if tc.finish == "length" {
				var coldFields map[string]json.RawMessage
				var actual map[string]any
				if e := json.Unmarshal(first, &coldFields); e != nil {
					t.Fatal(e)
				}
				if e := json.Unmarshal(coldFields["failure_observation"], &actual); e != nil {
					t.Fatal(e)
				}
				if s.Status != "unconfirmed" || s.CandidateReceiptObserved || s.CandidateDigest != "" || s.FailureObservation == nil || !reflect.DeepEqual(actual, wantFailure(tc.completion)) {
					t.Fatalf("cold bounded proposal observation mismatch: got=%+v want=%+v", actual, wantFailure(tc.completion))
				}
			} else if s.Status != "candidate_receipt_observed" || !s.CandidateReceiptObserved || s.CandidateDigest != candidate.CandidateDigest || s.FailureObservation != nil {
				t.Fatal("positive status not exact", s)
			}
			dir := filepath.Join(state, "model-sends-v1")
			prefix := fmt.Sprintf("%x", sha256.Sum256([]byte(v.AttemptID)))
			receiptSuffix := "task-builder-failure-observation"
			missingSuffix := "task-builder-candidate"
			if tc.finish == "stop" {
				receiptSuffix, missingSuffix = missingSuffix, receiptSuffix
			}
			records := map[string][]byte{}
			infos := map[string]os.FileInfo{}
			for _, suffix := range []string{"task-builder-claim", receiptSuffix} {
				q := filepath.Join(dir, prefix+"."+suffix+".json")
				var e error
				records[q], e = os.ReadFile(q)
				if e != nil {
					t.Fatal("original digest receipt missing", suffix, e)
				}
				checkNoPrivate(t, records[q])
				infos[q], e = os.Lstat(q)
				if e != nil {
					t.Fatal(e)
				}
			}
			if _, e := os.Lstat(filepath.Join(dir, prefix+"."+missingSuffix+".json")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("conflicting original receipt", e)
			}
			code, b, d = invoke(t, true, args...)
			if code != cli.ExitFailed || len(b) != 0 || coords.Load() != before+1 || !strings.Contains(d, "do not retry") {
				t.Fatal("consumed attempt replayed", code, d)
			}
			checkNoPrivate(t, []byte(d))
			again, rawAgain := cold()
			if !reflect.DeepEqual(again, s) || !bytes.Equal(rawAgain, first) {
				t.Fatal("cold/replay changed original status")
			}
			for q, old := range records {
				b, e := os.ReadFile(q)
				i, re := os.Lstat(q)
				if e != nil || re != nil || !bytes.Equal(b, old) || !os.SameFile(i, infos[q]) {
					t.Fatal("cold/replay changed original receipt")
				}
			}
			checkOriginal(t)
			if tc.finish == "length" {
				t.Logf("actual %s one TLS send max_tokens=%d; no visible text, terminal length and valid exact usage868+%d; original cold failure only/no replay", tc.name, tc.outputCap, tc.completion)
			} else {
				t.Logf("actual %s one TLS send max_tokens=%d usage868+%d; original strict candidate receipt+readonly save preview, no failure/no replay", tc.name, tc.outputCap, tc.completion)
			}
		})
	}
	if probes.Load() != 2 || coords.Load() != int32(len(seen)) {
		t.Fatal("unexpected actual physical count", probes.Load(), coords.Load(), len(seen))
	}
}
