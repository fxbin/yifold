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
func TestB106TaskBuilderCoordinatorDiagnosticActualCLI(t *testing.T) {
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
	const rawSentinel = "B106-SYNTHETIC-PRIVATE-RAW-RESPONSE"
	const reasonSentinel = "B106-SYNTHETIC-PRIVATE-REASONING"
	const fileSentinel = "B106-SYNTHETIC-PRIVATE-FILE"
	const invalidText = "not valid proposal " + rawSentinel
	const invalidGraph = `{"name":"Independent inventory","nodes":[{"id":"root","kind":"analyse","goal":"Observe inventory independently."},{"id":"human","kind":"human","goal":"Human checks observations.","depends_on":["root"]}]}`
	for _, name := range []string{"AGENTS.md", "unselected.txt"} {
		if e := os.WriteFile(filepath.Join(workspace, name), []byte(fileSentinel), 0600); e != nil {
			t.Fatal(e)
		}
	}
	sourceInfo := map[string]os.FileInfo{}
	for _, name := range []string{"AGENTS.md", "unselected.txt"} {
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
		frame := func(text, finish string, usage bool) {
			choice := map[string]any{"delta": map[string]any{"content": text, "reasoning_content": reasonSentinel}}
			if finish != "" {
				choice["finish_reason"] = finish
			}
			ev := map[string]any{"choices": []any{choice}}
			if usage {
				ev["usage"] = map[string]int{"prompt_tokens": 1, "completion_tokens": 1, "total_tokens": 2}
			}
			raw, _ := json.Marshal(ev)
			fmt.Fprintf(w, "data: %s\n\n", raw)
			w.(http.Flusher).Flush()
		}
		finish := func() { fmt.Fprint(w, "data: [DONE]\n\n"); w.(http.Flusher).Flush() }
		switch m {
		case "length":
			frame(rawSentinel, "length", true)
			finish()
		case "eof":
			frame(rawSentinel, "stop", true)
		case "missing_usage":
			frame(rawSentinel, "stop", false)
			finish()
		case "malformed":
			frame(rawSentinel, "", false)
			fmt.Fprintf(w, "data: {\"malformed\":%s\n\n", reasonSentinel)
			w.(http.Flusher).Flush()
		case "candidate_invalid":
			frame(invalidText, "stop", true)
			finish()
		case "graph_invalid":
			frame(invalidGraph, "stop", true)
			finish()
		case "deadline":
			frame(rawSentinel, "", false)
			select {
			case <-r.Context().Done():
			case <-time.After(10 * time.Second):
				t.Error("configured original short wall did not disconnect")
			}
		case "success":
			frame(b87Proposal, "stop", true)
			finish()
		default:
			t.Error("unexpected coordinator request mode")
		}
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 45s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 512\n  max_wall_time: 3s\nverification:\n  commands:\n    - id: inventory-audit\n      argv: [./never-execute]\n      cwd: .\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	wall, e := cfg.WallTime()
	if e != nil || wall != 3*time.Second {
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
	original, e := svc.CreateTask(ctx, scope, app.TaskDefinition{Goal: "Reconcile two inventory declarations", Criteria: []contract.AcceptanceCriterion{{ID: "inventory-match", Statement: "Compare east and west independently", Required: true, Checks: []string{"inventory-audit"}}}})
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
		if e != nil || len(entries) != 2 {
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
	// 直接使用真实状态 DTO，且记录事实不代表远端结果。
	validUsage := &app.TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}
	observation := func(stage, reason, stop, text string, complete, done, used, deadline bool) *app.TaskBuilderCoordinatorFailureObservationV1 {
		o := &app.TaskBuilderCoordinatorFailureObservationV1{Stage: stage, Reason: reason, StopReason: stop, TextBytes: int64(len(text)), StreamEntered: true, StreamCompleted: complete, DoneObserved: done, UsageObserved: used, ContextDeadline: deadline}
		if used {
			o.Usage = validUsage
		}
		return o
	}
	invalidProposal := observation("graph", "candidate_validation_failed", "stop", invalidText, true, true, true, false)
	invalidProposal.ProposalIssue = "proposal_json_members"
	cases := []struct {
		name string
		want *app.TaskBuilderCoordinatorFailureObservationV1
	}{
		{"length", observation("stream", "stop_length", "length", rawSentinel, false, true, true, false)},
		{"eof", observation("stream", "invalid_response", "", rawSentinel, false, false, true, false)},
		{"missing_usage", observation("stream", "invalid_response", "stop", rawSentinel, false, true, false, false)},
		{"malformed", observation("stream", "invalid_response", "", rawSentinel, false, false, false, false)},
		{"candidate_invalid", invalidProposal},
		{"graph_invalid", observation("graph", "invalid_graph", "stop", invalidGraph, true, true, true, false)},
		{"deadline", observation("stream", "context_deadline", "", rawSentinel, false, false, false, true)},
		{"success", nil},
	}
	seen := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := coords.Load()
			raw := require(t, 0, true, "task", "builder-coordinator-preview", string(original.ID), "--expected-revision", strconv.FormatUint(original.Revision, 10), "--preset", "b87-local")
			var v app.TaskBuilderCoordinatorReviewV1
			if e := json.Unmarshal(raw, &v); e != nil || v.TaskID != original.ID || v.TaskRevision != original.Revision || v.Budget.MaxWallSeconds != 3 || v.Budget.MaxRequests != 1 || seen[string(v.AttemptID)] {
				t.Fatal("wrong fresh exact review", e)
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
			start := time.Now()
			code, b, d := invoke(t, true, args...)
			elapsed := time.Since(start)
			if coords.Load() != before+1 {
				t.Fatal("original attempt physical request count", coords.Load()-before)
			}
			checkNoPrivate(t, []byte(d))
			var candidate app.TaskBuilderCoordinatorCandidateV1
			if tc.want != nil {
				checkNoPrivate(t, b)
				prefix := "task builder-coordinator-generate: original coordinator attempt not confirmed; do not retry this review"
				if tc.want.ContextDeadline {
					prefix = "task builder-coordinator-generate: original coordinator deadline reached; attempt consumed or unconfirmed; do not retry this review"
				}
				wantDiag := prefix + " (local observation: stage=" + tc.want.Stage + ", reason=" + tc.want.Reason
				if tc.want.ProposalIssue != "" {
					wantDiag += ", proposal_issue=" + tc.want.ProposalIssue
				}
				wantDiag += ")"
				if code != cli.ExitFailed || len(b) != 0 || strings.TrimSpace(d) != wantDiag {
					t.Fatalf("original safe failure diagnostic mismatch: actual code=%d got=%q want=%q", code, d, wantDiag)
				}
				if tc.want.ContextDeadline && (elapsed < 2500*time.Millisecond || elapsed > 7*time.Second) {
					t.Fatal("deadline not actually observed under configured original bound", elapsed)
				}
			} else {
				if code != 0 || json.Unmarshal(b, &candidate) != nil || !reflect.DeepEqual(candidate.Source, v) || candidate.CandidateDigest == "" || !candidate.Candidate.Review.ReviewOnly || len(candidate.Candidate.Review.Draft.Nodes) != 4 || candidate.Usage.TotalTokens != 2 {
					t.Fatal("positive original candidate mismatch")
				}
			}
			s, first := cold()
			if !s.ClaimObserved {
				t.Fatal("cold consumed original claim missing")
			}
			if tc.want != nil {
				if s.Status != "unconfirmed" || s.CandidateReceiptObserved || s.CandidateDigest != "" || !reflect.DeepEqual(s.FailureObservation, tc.want) {
					t.Fatalf("cold exact local failure mismatch: got=%+v want=%+v", s.FailureObservation, tc.want)
				}
			} else if s.Status != "candidate_receipt_observed" || !s.CandidateReceiptObserved || s.CandidateDigest != candidate.CandidateDigest || s.FailureObservation != nil {
				t.Fatal("positive status not exact", s)
			}
			dir := filepath.Join(state, "model-sends-v1")
			prefix := fmt.Sprintf("%x", sha256.Sum256([]byte(v.AttemptID)))
			receiptSuffix := "task-builder-failure-observation"
			missingSuffix := "task-builder-candidate"
			if tc.want == nil {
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
			if tc.want != nil {
				t.Logf("actual %s one TLS send, stage=%s reason=%s entered=%v completed=%v done=%v usage=%v text_bytes=%d elapsed=%v; original cold claim only + exact failure observation, no replay", tc.name, tc.want.Stage, tc.want.Reason, tc.want.StreamEntered, tc.want.StreamCompleted, tc.want.DoneObserved, tc.want.UsageObserved, tc.want.TextBytes, elapsed)
			} else {
				t.Log("actual valid SSE one TLS send, original candidate receipt only, no failure, no replay")
			}
		})
	}
	if probes.Load() != 2 || coords.Load() != int32(len(seen)) {
		t.Fatal("unexpected actual physical count", probes.Load(), coords.Load(), len(seen))
	}
}
