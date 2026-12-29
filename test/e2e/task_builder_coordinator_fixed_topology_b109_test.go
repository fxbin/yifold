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
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// 真实本机 TLS（测试注入端口，无生产 HTTP intent/receipt），原 CLI 一次授权。
// 所有响应私密标记均是合成数据，诊断只允许固定事实分类和已核用量。
func TestB109TaskBuilderCoordinatorFixedTopologyTextActualCLI(t *testing.T) {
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
	const rawSentinel = "B109-SYNTHETIC-PRIVATE-RAW-RESPONSE"
	const reasonSentinel = "B109-SYNTHETIC-PRIVATE-REASONING"
	const fileSentinel = "B109-SYNTHETIC-PRIVATE-FILE"
	const eastPath = "inventory-east.txt"
	const westPath = "inventory-west.txt"
	const strictProposal = `{"name":"Independent inventory comparison","nodes":[{"id":"analyse-a","kind":"analyse","goal":"Examine inventory-east.txt independently."},{"id":"analyse-b","kind":"analyse","goal":"Examine inventory-west.txt independently."},{"id":"summarize","kind":"summarize","goal":"Compare both original observations without deciding acceptance.","depends_on":["analyse-a","analyse-b"]},{"id":"human","kind":"human","goal":"Human checks original comparison.","depends_on":["summarize"]}]}`
	// 非规范成员顺序和空白用于证明原响应 SHA/bytes 与宿主图的身份分别绑定。
	const fixedText = "{\n  \"analyse_b\": \"Examine inventory-west.txt independently.\",\n  \"analyse_a\": \"Examine inventory-east.txt independently.\"\n}"
	const fixedGraph = `{"name":"Read-only team evidence review","nodes":[{"id":"analyse-a","kind":"analyse","goal":"Examine inventory-east.txt independently."},{"id":"analyse-b","kind":"analyse","goal":"Examine inventory-west.txt independently."},{"id":"summarize","kind":"summarize","goal":"Summarize and compare evidence from both independent read-only analyses. Identify disagreements and unverified claims; do not claim acceptance.","depends_on":["analyse-a","analyse-b"]},{"id":"human","kind":"human","goal":"Review the combined evidence and explicitly decide whether to accept or reject it.","depends_on":["summarize"]}]}`
	proposals := []struct {
		name, body, issue string
		strict, fixed     bool
	}{
		{"legacy_success", b87Proposal, "", false, false},
		{"strict_success", strictProposal, "", true, false},
		{"fixed_success", fixedText, "", false, true},
		{"fixed_shape", strings.Replace(b87Proposal, "Independent inventory reconciliation", rawSentinel, 1), "text_plan_schema", false, true},
		{"fixed_unknown_member", `{"analyse_a":"Examine A","analyse_b":"Examine B","` + rawSentinel + `":"private-extra"}`, "text_plan_schema", false, true},
		{"fixed_null", `{"analyse_a":"` + rawSentinel + `","analyse_b":null}`, "text_plan_schema", false, true},
		{"fixed_duplicate", `{"analyse_a":"Examine A","analyse_a":"` + rawSentinel + `","analyse_b":"Examine B"}`, "text_plan_schema", false, true},
		{"fixed_identical", `{"analyse_a":"` + rawSentinel + `","analyse_b":"` + rawSentinel + `"}`, "text_plan_root_conflict", false, true},
		{"fixed_overlength", `{"analyse_a":"` + rawSentinel + strings.Repeat("x", 512) + `","analyse_b":"Examine B"}`, "text_plan_bounds", false, true},
	}
	proposalByMode := map[string]string{}
	for _, p := range proposals {
		proposalByMode[p.name] = p.body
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
		body, ok := proposalByMode[m]
		if !ok {
			t.Error("unexpected coordinator proposal mode")
			return
		}
		frame(body, "stop", true)
		finish()
	}))
	defer server.Close()
	cert := filepath.Join(tmp, "fixture-ca.pem")
	if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
		t.Fatal(e)
	}
	cfgPath := filepath.Join(tmp, "config.yaml")
	yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 45s\nbudget:\n  max_turns: 4\n  max_input_tokens: 12000\n  max_output_tokens: 512\n  max_wall_time: 10s\nverification:\n  commands:\n    - id: inventory-audit\n      argv: [./never-execute]\n      cwd: .\n", server.URL, b87Model, b87KeyEnv)
	if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	wall, e := cfg.WallTime()
	if e != nil || wall != 10*time.Second {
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
	// 完整有效 SSE 之后的原候选拒绝类别；仅固定词表和计数写冷读回执。
	wantFailure := func(text, issue string) map[string]any {
		return map[string]any{"stage": "graph", "reason": "candidate_validation_failed", "proposal_issue": issue,
			"stream_entered": true, "stream_completed": true, "done_observed": true, "usage_observed": true,
			"context_deadline": false, "text_bytes": float64(len(text)), "text_overflow": false,
			"stop_reason": "stop", "usage": map[string]any{"prompt_tokens": float64(1), "completion_tokens": float64(1), "total_tokens": float64(2)}}
	}
	seen := map[string]bool{}
	for _, tc := range proposals {
		t.Run(tc.name, func(t *testing.T) {
			before := coords.Load()
			pa := []string{"task", "builder-coordinator-preview", string(original.ID), "--expected-revision", strconv.FormatUint(original.Revision, 10), "--preset", "b87-local"}
			if tc.fixed {
				for _, extra := range [][]string{
					{"--fixed-topology-text", "--fixed-topology-text"},
					{"--fixed-topology-text", "--strict-four-node-schema"},
					{"--strict-four-node-schema", "--fixed-topology-text"},
				} {
					require(t, cli.ExitUsage, true, append(append([]string{}, pa...), extra...)...)
				}
				pa = append(pa, "--fixed-topology-text", "--preserve-reviewed-paths")
			} else if tc.strict {
				pa = append(pa, "--strict-four-node-schema", "--preserve-reviewed-paths")
			}
			raw := require(t, 0, true, pa...)
			var v app.TaskBuilderCoordinatorReviewV1
			if e := json.Unmarshal(raw, &v); e != nil || v.TaskID != original.ID || v.TaskRevision != original.Revision || v.Budget.MaxWallSeconds != 10 || v.Budget.MaxRequests != 1 || seen[string(v.AttemptID)] {
				t.Fatal("wrong fresh exact review", e)
			}
			var previewFields map[string]json.RawMessage
			if e := json.Unmarshal(raw, &previewFields); e != nil {
				t.Fatal(e)
			}
			if tc.fixed {
				if string(previewFields["fixed_topology_text"]) != "true" || previewFields["strict_four_node_schema"] != nil || string(previewFields["preserve_reviewed_paths"]) != "true" || !strings.Contains(v.Instructions, `"analyse_a"`) || !strings.Contains(v.Instructions, `"analyse_b"`) || strings.Contains(v.Instructions, `"nodes":[`) || !strings.Contains(v.Instructions, "原样") {
					t.Fatal("fixed two-text/path-only review not explicitly bound")
				}
			} else if tc.strict {
				if previewFields["fixed_topology_text"] != nil || string(previewFields["strict_four_node_schema"]) != "true" || string(previewFields["preserve_reviewed_paths"]) != "true" || !strings.Contains(v.Instructions, "analyse-a") {
					t.Fatal("old strict full graph changed")
				}
			} else if previewFields["fixed_topology_text"] != nil || previewFields["strict_four_node_schema"] != nil || previewFields["preserve_reviewed_paths"] != nil || strings.Contains(v.Instructions, `"analyse_a"`) {
				t.Fatal("legacy reviewed schema changed")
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
			if tc.fixed {
				require(t, cli.ExitUsage, true, append(append([]string{}, args...), "--fixed-topology-text")...)
				require(t, cli.ExitUsage, false, append(append([]string{}, statusArgs...), "--fixed-topology-text")...)
				if coords.Load() != before {
					t.Fatal("Generate/status mode override dispatched")
				}
			}
			code, b, d := invoke(t, true, args...)
			if coords.Load() != before+1 {
				t.Fatal("original attempt physical request count", coords.Load()-before)
			}
			checkNoPrivate(t, []byte(d))
			var candidate app.TaskBuilderCoordinatorCandidateV1
			if tc.issue != "" {
				checkNoPrivate(t, b)
				wantDiag := "task builder-coordinator-generate: original coordinator attempt not confirmed; do not retry this review (local observation: stage=graph, reason=candidate_validation_failed, proposal_issue=" + tc.issue + ")"
				if code != cli.ExitFailed || len(b) != 0 || strings.TrimSpace(d) != wantDiag {
					t.Fatalf("original fixed failure diagnostic mismatch: actual code=%d got=%q want=%q", code, d, wantDiag)
				}
			} else {
				if code != 0 || json.Unmarshal(b, &candidate) != nil || !reflect.DeepEqual(candidate.Source, v) || candidate.CandidateDigest == "" || !candidate.Candidate.Review.ReviewOnly || len(candidate.Candidate.Review.Draft.Nodes) != 4 || candidate.Usage.TotalTokens != 2 {
					t.Fatal("positive original candidate mismatch")
				}
				expectedGraph := tc.body
				if tc.fixed {
					expectedGraph = fixedGraph
				}
				wantGraph, e := svc.PreviewWorkflowBuilder(t.Context(), app.WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}, v.Intent, []byte(expectedGraph))
				if e != nil || !reflect.DeepEqual(wantGraph, candidate.Candidate.Review) {
					t.Fatal("actual positive graph changed", e)
				}
				if tc.strict || tc.fixed {
					n := candidate.Candidate.Review.Draft.Nodes
					if n[0].ID != "analyse-a" || n[1].ID != "analyse-b" || n[2].ID != "summarize" || n[3].ID != "human" || !strings.Contains(n[0].Goal, eastPath) || !strings.Contains(n[1].Goal, westPath) || len(n[0].DependsOn) != 0 || len(n[1].DependsOn) != 0 || !reflect.DeepEqual(n[2].DependsOn, []string{"analyse-a", "analyse-b"}) || !reflect.DeepEqual(n[3].DependsOn, []string{"summarize"}) {
						t.Fatal("strict actual candidate violated original fixed graph")
					}
				}
				sealed := candidate
				sealed.CandidateDigest = ""
				digest, e := canonicaljson.Fingerprint("yifold.task-builder-coordinator.candidate.v1", sealed)
				if e != nil || digest != candidate.CandidateDigest {
					t.Fatal("candidate digest does not bind original exact envelope", e)
				}
				var fields map[string]json.RawMessage
				if e := json.Unmarshal(b, &fields); e != nil {
					t.Fatal(e)
				}
				if tc.fixed {
					var src map[string]any
					wantSource := map[string]any{"sha256": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(tc.body))), "bytes": float64(len(tc.body))}
					if e := json.Unmarshal(fields["fixed_topology_text_source"], &src); e != nil || !reflect.DeepEqual(src, wantSource) {
						t.Fatal("original fixed text provenance mismatch", e, src, wantSource)
					}
					quotedRaw, e := json.Marshal(tc.body)
					if e != nil || len(fields) != 5 || bytes.Contains(b, []byte(tc.body)) || bytes.Contains(b, quotedRaw) || bytes.Contains(b, []byte(reasonSentinel)) {
						t.Fatal("raw response/reasoning retained beyond compiled candidate")
					}
					candidateFile := filepath.Join(tmp, "fixed-candidate.json")
					if e := os.WriteFile(candidateFile, b, 0600); e != nil {
						t.Fatal(e)
					}
					saveRaw := require(t, 0, false, "task", "builder-coordinator-save-preview", candidateFile, "--candidate-digest", candidate.CandidateDigest, "--draft-id", "b109-fixed-candidate")
					var save app.TaskBuilderCoordinatorSaveReviewV1
					if e := json.Unmarshal(saveRaw, &save); e != nil || save.DraftID != "b109-fixed-candidate" || save.Revision != 1 || !reflect.DeepEqual(save.Original, candidate) || save.SaveReviewDigest == "" || coords.Load() != before+1 {
						t.Fatal("fixed original candidate readonly save preview refused/drifted", e)
					}
					t.Log("actual fixed two-text original provenance exact and host human gate; independently readonly save preview, no save or execution")
				} else if len(fields) != 4 || fields["fixed_topology_text_source"] != nil {
					t.Fatal("legacy/strict candidate acquired fixed text provenance")
				}
			}
			s, first := cold()
			var statusFields map[string]json.RawMessage
			if e := json.Unmarshal(first, &statusFields); e != nil || statusFields["fixed_topology_text_source"] != nil {
				t.Fatal("cold status exposed raw source provenance field", e)
			}
			if !s.ClaimObserved {
				t.Fatal("cold consumed original claim missing")
			}
			if tc.issue != "" {
				var coldFields map[string]json.RawMessage
				var actual map[string]any
				if e := json.Unmarshal(first, &coldFields); e != nil {
					t.Fatal(e)
				}
				if e := json.Unmarshal(coldFields["failure_observation"], &actual); e != nil {
					t.Fatal(e)
				}
				if s.Status != "unconfirmed" || s.CandidateReceiptObserved || s.CandidateDigest != "" || s.FailureObservation == nil || !reflect.DeepEqual(actual, wantFailure(tc.body, tc.issue)) {
					t.Fatalf("cold bounded proposal observation mismatch: got=%+v want=%+v", actual, wantFailure(tc.body, tc.issue))
				}
			} else if s.Status != "candidate_receipt_observed" || !s.CandidateReceiptObserved || s.CandidateDigest != candidate.CandidateDigest || s.FailureObservation != nil {
				t.Fatal("positive status not exact", s)
			}
			dir := filepath.Join(state, "model-sends-v1")
			prefix := fmt.Sprintf("%x", sha256.Sum256([]byte(v.AttemptID)))
			receiptSuffix := "task-builder-failure-observation"
			missingSuffix := "task-builder-candidate"
			if tc.issue == "" {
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
				if suffix == "task-builder-candidate" {
					var r map[string]any
					if e := json.Unmarshal(records[q], &r); e != nil || len(r) != 7 || r["candidate_digest"] != candidate.CandidateDigest || r["proposal_sha256"] != fmt.Sprintf("sha256:%x", sha256.Sum256(candidate.Candidate.Proposal)) || r["proposal_bytes"] != float64(len(candidate.Candidate.Proposal)) || r["fixed_topology_text_source"] != nil {
						t.Fatal("original durable candidate receipt did not bind candidate+compiled proposal", e)
					}
				}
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
			if tc.issue != "" {
				t.Logf("actual %s one TLS send, full stop+valid usage; stage=graph reason=candidate_validation_failed proposal_issue=%s; no body, original cold failure only and replay refused", tc.name, tc.issue)
			} else {
				t.Logf("actual %s one TLS send, strict=%v fixed=%v, original reviewed candidate only, no failure, no replay", tc.name, tc.strict, tc.fixed)
			}
		})
	}
	if probes.Load() != 2 || coords.Load() != int32(len(seen)) {
		t.Fatal("unexpected actual physical count", probes.Load(), coords.Load(), len(seen))
	}
}
