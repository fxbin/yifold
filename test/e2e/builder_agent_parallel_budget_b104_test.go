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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func b104BudgetStreamTools(w http.ResponseWriter, calls ...ports.ToolCall) {
	w.Header().Set("Content-Type", "text/event-stream")
	wire := make([]any, 0, len(calls))
	for i, c := range calls {
		wire = append(wire, map[string]any{"index": i, "id": c.ID, "type": "function", "function": map[string]string{"name": c.Name, "arguments": string(c.Arguments)}})
	}
	body, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": map[string]any{"tool_calls": wire}}}})
	fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n", body)
	w.(http.Flusher).Flush()
}

func b104BudgetToolResult(messages []ports.Message, id string) (contract.ToolResult, bool) {
	var result contract.ToolResult
	count := 0
	for _, m := range messages {
		if m.Role == "tool" && m.ToolCallID == id {
			count++
			if json.Unmarshal([]byte(m.Content), &result) != nil {
				return contract.ToolResult{}, false
			}
		}
	}
	return result, count == 1 && result.OK && result.Code == "ok" && !result.Truncated
}

// 同一真实公开 CLI 子进程入口、只向私有loopback TLS代身发请求。
// 旧nil预算保留停止；显式扩展仅增加原只读工具的有界轮数，不授予写、执行或验收。
func TestB104BuilderParallelExplicitReadBudgetActualCLI(t *testing.T) {
	for _, mode := range []string{"legacy_nil_stops", "insufficient_total_refuses", "expanded_read_only_waiting_human", "budget_aware_expanded"} {
		t.Run(mode, func(t *testing.T) {
			budgetAware := mode == "budget_aware_expanded"
			expanded := mode == "expanded_read_only_waiting_human" || budgetAware
			const cueMarker = "[Host read-only budget]"
			const cueGuidance = " Model turns and requests include this request. Tool starts count attempted executions, including failed ones. Reserve the final request for your answer, not tools. Use directly named paths first; avoid speculative or repeated reads. Never exceed the remaining tool starts in a batch. If this is your last model request or no tool starts remain, request no tools. Report observed evidence and state any gaps; do not guess. This is guidance only, not additional permission."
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
			for _, k := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy", b87KeyEnv} {
				t.Setenv(k, "")
			}
			const eastDetail = "inventory-east-detail.txt"
			const westDetail = "inventory-west-detail.txt"
			bodies := map[string]string{b87APath: b87ABody, b87BPath: b87BBody, eastDetail: "east independent detail: 19 + 12\n", westDetail: "west independent detail: 20 + 7\n"}
			infos := map[string]os.FileInfo{}
			for n, s := range bodies {
				p := filepath.Join(workspace, n)
				if e := os.WriteFile(p, []byte(s), 0600); e != nil {
					t.Fatal(e)
				}
				i, e := os.Lstat(p)
				if e != nil {
					t.Fatal(e)
				}
				infos[n] = i
			}
			assertSource := func() {
				t.Helper()
				entries, e := os.ReadDir(workspace)
				if e != nil || len(entries) != len(bodies) {
					t.Fatal("unexpected workspace changes", e)
				}
				for n, s := range bodies {
					p := filepath.Join(workspace, n)
					i, e := os.Lstat(p)
					raw, re := os.ReadFile(p)
					if e != nil || re != nil || !os.SameFile(i, infos[n]) || i.Mode() != infos[n].Mode() || !i.ModTime().Equal(infos[n].ModTime()) || string(raw) != s {
						t.Fatal("original source changed", n, e, re)
					}
				}
			}
			var mu sync.Mutex
			requests := map[string]int{}
			cueSystems := map[string]string{}
			cueWires := map[string][]string{}
			roundReached := [2]int{}
			roundReady := [2]chan struct{}{make(chan struct{}), make(chan struct{})}
			order := []string{}
			calls := func() map[string]int {
				mu.Lock()
				defer mu.Unlock()
				o := map[string]int{}
				for k, v := range requests {
					o[k] = v
				}
				return o
			}
			assertCalls := func(expected map[string]int) {
				t.Helper()
				if got := calls(); !reflect.DeepEqual(got, expected) {
					t.Fatal("actual physical TLS sends", got, expected)
				}
			}
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				bad := func(msg string) { t.Error("synthetic wire: " + msg); w.WriteHeader(http.StatusBadRequest) }
				var req b87BuilderWire
				if r.Method != "POST" || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256*1024)).Decode(&req) != nil || req.Model != b87Model || len(req.Messages) == 0 {
					bad("invalid request")
					return
				}
				last := req.Messages[len(req.Messages)-1]
				label := ""
				if len(req.Tools) == 1 && req.Tools[0].Function.Name == "contract_probe" {
					label = "probe"
				} else if len(req.Tools) == 0 {
					label = "coordinator"
				} else {
					surface := map[string]bool{}
					for _, x := range req.Tools {
						surface[x.Function.Name] = true
					}
					if len(req.Tools) != 3 || len(surface) != 3 || !surface["list_files"] || !surface["search_text"] || !surface["read_file"] {
						bad("authority widened")
						return
					}
					for _, m := range req.Messages {
						if m.Role == "user" {
							switch {
							case strings.Contains(m.Content, "Examine east inventory independently."):
								label = "east"
							case strings.Contains(m.Content, "Examine west inventory independently."):
								label = "west"
							case m.Content == "Compare both original inventories without deciding acceptance.":
								label = "join"
							}
						}
					}
				}
				mu.Lock()
				requests[label]++
				ordinal := requests[label]
				order = append(order, fmt.Sprintf("%s:%d", label, ordinal))
				var barrier chan struct{}
				if (label == "east" || label == "west") && ordinal <= 2 {
					roundReached[ordinal-1]++
					barrier = roundReady[ordinal-1]
					if roundReached[ordinal-1] == 2 {
						close(barrier)
					}
				}
				// 仅根节点的本次宿主 system 副本可携带精确动态提示；探测、
				// Coordinator、Join、旧默认及未选择提示的扩展组都必须没有。
				validCue := true
				if budgetAware && (label == "east" || label == "west") {
					if ordinal < 1 || ordinal > 3 || len(req.Messages) == 0 || req.Messages[0].Role != "system" {
						validCue = false
					} else {
						n := 5 - ordinal
						want := fmt.Sprintf("\n%s remaining model turns=%d; remaining model requests=%d; remaining tool starts=%d.", cueMarker, n, n, 8-2*ordinal) + cueGuidance
						m := req.Messages[0].Content
						if !strings.HasSuffix(m, want) || strings.Count(m, cueMarker) != 1 {
							validCue = false
						} else {
							base := strings.TrimSuffix(m, want)
							if ordinal == 1 {
								cueSystems[label] = base
							} else if cueSystems[label] != base {
								validCue = false
							}
							cueWires[label] = append(cueWires[label], strings.TrimSuffix(want, cueGuidance))
						}
						for _, msg := range req.Messages[1:] {
							if strings.Contains(msg.Content, cueMarker) {
								validCue = false
							}
						}
					}
				} else {
					for _, msg := range req.Messages {
						if strings.Contains(msg.Content, cueMarker) {
							validCue = false
						}
					}
				}
				mu.Unlock()
				if !validCue {
					bad("unreviewed, stale, duplicate or misplaced dynamic root budget cue")
					return
				}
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
					if ordinal == 1 && len(req.Messages) == 2 && last.Role == "user" && last.Content == b87Intent {
						b87Stream(w, nil, b87Proposal)
						return
					}
				case "join":
					if !expanded || ordinal != 1 || len(req.Messages) != 3 || !strings.Contains(req.Messages[1].Content, b87AAnswer) || !strings.Contains(req.Messages[1].Content, b87BAnswer) || last.Content != "Compare both original inventories without deciding acceptance." {
						bad("unexpected Join before both original answers")
						return
					}
					b87Stream(w, nil, b87JoinAnswer)
					return
				case "east", "west":
					if mode == "insufficient_total_refuses" {
						bad("low aggregate dispatched")
						return
					}
					path, detail, answer := b87APath, eastDetail, b87AAnswer
					if label == "west" {
						path, detail, answer = b87BPath, westDetail, b87BAnswer
					}
					tool := func(id, name string, args map[string]string) ports.ToolCall {
						raw, _ := json.Marshal(args)
						return ports.ToolCall{ID: label + "-" + id, Name: name, Arguments: raw}
					}
					waitBoth := func() bool {
						select {
						case <-barrier:
							return true
						case <-r.Context().Done():
							bad("original parallel request context closed before barrier")
							return false
						case <-time.After(8 * time.Second):
							bad("missing original sibling round")
							return false
						}
					}
					switch ordinal {
					case 1:
						if last.Role != "user" || !waitBoth() {
							return
						}
						b104BudgetStreamTools(w, tool("list", "list_files", map[string]string{"path": ".", "glob": "inventory-" + label + "*.txt"}), tool("search", "search_text", map[string]string{"path": ".", "glob": "inventory-" + label + "*.txt", "query": strings.TrimSpace(bodies[path])}))
						return
					case 2:
						list, ok := b104BudgetToolResult(req.Messages, label+"-list")
						search, found := b104BudgetToolResult(req.Messages, label+"-search")
						var fileList struct {
							Files []string `json:"files"`
						}
						var hits struct {
							Matches []struct{ Path, Preview string } `json:"matches"`
						}
						want := []string{path, detail}
						sort.Strings(want)
						if !ok || !found || last.Role != "tool" || json.Unmarshal(list.Data, &fileList) != nil || json.Unmarshal(search.Data, &hits) != nil {
							bad("first real list/search results absent")
							return
						}
						sort.Strings(fileList.Files)
						if !reflect.DeepEqual(fileList.Files, want) || len(hits.Matches) != 1 || hits.Matches[0].Path != path || hits.Matches[0].Preview != strings.TrimSpace(bodies[path]) {
							bad("incorrect actual list/search payloads")
							return
						}
						if !waitBoth() {
							return
						}
						b104BudgetStreamTools(w, tool("read-main", "read_file", map[string]string{"path": path}), tool("read-detail", "read_file", map[string]string{"path": detail}))
						return
					case 3:
						if !expanded {
							bad("legacy attempted extra model request")
							return
						}
						for id, p := range map[string]string{"read-main": path, "read-detail": detail} {
							v, ok := b104BudgetToolResult(req.Messages, label+"-"+id)
							var data struct {
								Path, Content string
								Offset        int64
							}
							if !ok || json.Unmarshal(v.Data, &data) != nil || data.Path != p || data.Content != bodies[p] || data.Offset != 0 || v.Bytes != int64(len(bodies[p])) || v.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(bodies[p]))) {
								bad("second-round actual read evidence mismatch")
								return
							}
						}
						b87Stream(w, nil, answer)
						return
					}
				}
				bad(fmt.Sprintf("unexpected call %s/%d", label, ordinal))
			}))
			defer server.Close()
			cert := filepath.Join(tmp, "fixture-ca.pem")
			if e := os.WriteFile(cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw}), 0600); e != nil {
				t.Fatal(e)
			}
			cfgPath := filepath.Join(tmp, "config.yaml")
			yaml := fmt.Sprintf("version: 2\nprovider:\n  use: b87-local\n  presets:\n    b87-local:\n      id: custom\n      admission: required\n      base_url: %q\n      model: %s\n      api_key_env: %s\n      capability:\n        tool_calls: true\n        streaming_usage: true\n      request_timeout: 10s\nbudget:\n  max_turns: 4\n  max_tool_calls: 6\n  max_input_tokens: 12000\n  max_output_tokens: 4000\n", server.URL, b87Model, b87KeyEnv)
			if e := os.WriteFile(cfgPath, []byte(yaml), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(cfgPath, config.Overrides{})
			if e != nil {
				t.Fatal(e)
			}
			if cfg.Budget.MaxTurns != 4 || cfg.Budget.MaxToolCalls != 6 {
				t.Fatal("base cap fixture not exact")
			}
			factory, e := b87BuilderProvider(server.URL, cert)
			if e != nil {
				t.Fatal(e)
			}
			svc := app.Service{NewProvider: factory}
			ctx := t.Context()
			probe, e := svc.CheckProvider(ctx, app.CheckProviderOptions{Workspace: workspace, StateDir: state, Config: cfg, ProbeTools: true})
			if e != nil || probe.Result != app.ProviderProbePass || probe.ToolRoundtrip != app.ToolRoundtripOK || !probe.UsageStreamed {
				t.Fatal("actual fixture admission", e)
			}
			if _, e = svc.ConfirmProviderAdmission(ctx, app.ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: probe.ConfigFingerprint, RequestProfileFingerprint: probe.RequestProfileFingerprint, EvidenceFingerprint: probe.EvidenceFingerprint, Reason: "independent synthetic TLS probe"}); e != nil {
				t.Fatal(e)
			}
			binary, e := os.Executable()
			if e != nil {
				t.Fatal(e)
			}
			invoke := func(configFlag bool, args ...string) (int, []byte, string) {
				t.Helper()
				cctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				defer cancel()
				a := append(append([]string{}, args...), "--workspace", workspace, "--state-dir", state, "--json")
				if configFlag {
					a = append(a, "--config", cfgPath)
				}
				cmd := exec.CommandContext(cctx, binary, append([]string{"-test.run=^TestB87DynamicBuilderCLIChild$", "--"}, a...)...)
				cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "YIFOLD_HOME=" + filepath.Join(home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "XDG_DATA_HOME=" + filepath.Join(home, "data"), "XDG_STATE_HOME=" + filepath.Join(home, "state"), "TMPDIR=" + tmp, "YIFOLD_B87_CHILD=1", "YIFOLD_B87_ENDPOINT=" + server.URL, "YIFOLD_B87_CA=" + cert}
				var stderr bytes.Buffer
				cmd.Stderr = &stderr
				out, e := cmd.Output()
				if cctx.Err() != nil {
					t.Fatal(cctx.Err())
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
				return code, out, stderr.String()
			}
			require := func(want int, configFlag bool, args ...string) []byte {
				t.Helper()
				c, b, d := invoke(configFlag, args...)
				if c != want || (want != 0 && len(b) != 0) {
					t.Fatalf("wrong CLI exit=%d want=%d stderr=%s", c, want, d)
				}
				return b
			}
			decode := func(raw []byte, output any) {
				t.Helper()
				if e := json.Unmarshal(raw, output); e != nil {
					t.Fatal("decode actual CLI", e)
				}
			}
			write := func(name string, raw []byte) string {
				t.Helper()
				p := filepath.Join(tmp, name)
				if e := os.WriteFile(p, raw, 0600); e != nil {
					t.Fatal(e)
				}
				return p
			}
			var source app.BuilderAgentDraftSourceReview
			decode(require(0, true, "workflow", "builder-agent-draft-preview", "--preset", "b87-local", "--intent", b87Intent), &source)
			assertCalls(map[string]int{"probe": 2})
			raw := require(0, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", source.Digest)
			var candidate app.BuilderAgentDraftCandidate
			decode(raw, &candidate)
			const draft = "b104-budget-draft"
			const launch = "b104-budget-launch"
			var saved app.WorkflowBuilderVersion
			decode(require(0, true, "workflow", "builder-save", draft, write("candidate.json", raw), "--from-agent-candidate", "--intent", b87Intent, "--expected-revision", "0", "--confirm-digest", candidate.Review.Digest), &saved)
			if saved.ID != draft || saved.Revision != 1 || saved.Review.Digest != candidate.Review.Digest || len(saved.Review.Draft.Nodes) != 4 {
				t.Fatal("wrong saved original graph")
			}
			before := map[string]int{"probe": 2, "coordinator": 1}
			assertCalls(before)
			noRuns := func() {
				t.Helper()
				if x, e := svc.ListRuns(ctx, workspace, state, cfg); e != nil || len(x) != 0 {
					t.Fatal("preview created Run", x, e)
				}
			}
			noRuns()
			preview := []string{"workflow", "builder-agent-parallel-auto-join-preview", draft, "--revision", "1", "--preset", "b87-local", "--launch-id", launch}
			if mode == "insufficient_total_refuses" {
				require(cli.ExitUsage, true, append(preview, "--root-max-turns", "4", "--root-max-tool-calls", "6", "--total-max-model-requests", "6")...)
				// Invalid aggregate must not reserve identity, create Run or send.
				if _, e = svc.ReadBuilderAgentParallelRootsV1(ctx, app.WorkflowScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}, launch); e == nil {
					t.Fatal("low aggregate reserved a launch")
				}
				noRuns()
				assertCalls(before)
				assertSource()
				t.Log("actual 4/6/6 explicit aggregate refused prior to allocation or model dispatch")
				return
			}
			if budgetAware {
				require(cli.ExitUsage, true, append(append([]string{}, preview...), "--budget-aware")...)
				require(cli.ExitUsage, true, append(append([]string{}, preview...), "--root-max-turns", "4", "--root-max-tool-calls", "6", "--total-max-model-requests", "9", "--budget-aware", "--budget-aware")...)
				noRuns()
				assertCalls(before)
			}
			if expanded {
				preview = append(preview, "--root-max-turns", "4", "--root-max-tool-calls", "6", "--total-max-model-requests", "9")
				if budgetAware {
					preview = append(preview, "--budget-aware")
				}
			}
			var reviewed app.BuilderAgentParallelRootsReviewV1
			raw = require(0, true, preview...)
			decode(raw, &reviewed)
			noRuns()
			assertCalls(before)
			permit := reviewed.Claim.AutoJoin
			if permit == nil || permit.TotalMaxModelRequests != 5 && !expanded || permit.TotalMaxModelRequests != 9 && expanded || permit.Join.Allowance != 1 || reviewed.Claim.DraftDigest != saved.Review.Digest {
				t.Fatal("incorrect reviewed aggregate", reviewed)
			}
			allowance := uint64(2)
			if expanded {
				allowance = 4
				if reviewed.Claim.Budget == nil || reviewed.Claim.Budget.RootMaxTurns != 4 || reviewed.Claim.Budget.RootMaxToolCalls != 6 || reviewed.Claim.Budget.TotalMaxModelRequests != 9 {
					t.Fatal("explicit reviewed cap not exact")
				}
				if budgetAware && reviewed.Claim.Budget.CueVersion != 1 || !budgetAware && reviewed.Claim.Budget.CueVersion != 0 {
					t.Fatal("wrong original reviewed budget cue marker")
				}
			} else if reviewed.Claim.Budget != nil {
				t.Fatal("legacy claim gained budget field")
			}
			for _, root := range reviewed.Claim.Claims {
				if root.Allowance != allowance {
					t.Fatal("wrong reserved root allowance")
				}
			}
			// No current launch exists before the explicit original confirmation.
			if _, e = svc.ReadBuilderAgentParallelRootsV1(ctx, app.WorkflowScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}, launch); e == nil {
				t.Fatal("preview reserved actual launch")
			}
			start := []string{"workflow", "builder-agent-parallel-auto-join-start", write("auto-review.json", raw), "--confirm-digest", reviewed.Claim.ReviewDigest, "--allow-original-root-answers"}
			code, out, diag := invoke(true, start...)
			if expanded && code != 0 || !expanded && code != cli.ExitCancelled && code != cli.ExitFailed {
				t.Fatalf("unexpected original start exit=%d %s", code, diag)
			}
			if !expanded && len(out) != 0 {
				t.Fatal("old stopped launch produced successful output")
			}
			var roots app.BuilderAgentParallelRootsViewV1
			decode(require(0, false, "workflow", "builder-agent-parallel-roots-status", launch), &roots)
			var join app.BuilderAgentParallelJoinViewV1
			decode(require(0, false, "workflow", "builder-agent-parallel-join-status", launch), &join)
			if roots.ReviewDigest != reviewed.Claim.ReviewDigest || join.Roots != roots.Roots || join.AutoJoin == nil || join.AutoJoin.RunID != permit.Join.RunID || join.AutoJoin.Deadline != permit.Deadline || join.Decision != nil {
				t.Fatal("wrong original cold status")
			}
			expected := map[string]int{"probe": 2, "coordinator": 1, "east": 2, "west": 2}
			wantRuns := 2
			if expanded {
				expected["east"], expected["west"], expected["join"] = 3, 3, 1
				wantRuns = 3
				var actual app.BuilderAgentParallelJoinViewV1
				decode(out, &actual)
				if !reflect.DeepEqual(actual, join) || roots.Status != "roots_succeeded" || join.Status != "waiting_human" || join.Sequence != 2 || join.Join == nil || join.Join.RunID != permit.Join.RunID || join.Join.ModelAttempts != 1 || join.Join.Reads != 0 {
					t.Fatal("expanded original not at independent human gate", roots, join)
				}
			} else if roots.Status != "roots_stopped" || join.Status != "auto_join_unconfirmed" || join.Sequence != 1 || join.Join != nil {
				t.Fatal("legacy nil cap did not stop original without Join", roots, join)
			}
			assertCalls(expected)
			histories := map[domain.RunID][]domain.Event{}
			var budgetStop bool
			for i, v := range roots.Roots {
				original := reviewed.Claim.Claims[i]
				ins, e := svc.Inspect(ctx, workspace, state, cfg, original.RunID, true)
				if e != nil || len(ins.Events) == 0 || ins.Events[0].EventID != original.CreationEventID || ins.Projection.SessionID != original.SessionID || ins.Projection.LastMutationSeq != 0 || ins.Projection.ParentRunID != "" || ins.Projection.PrevRunID != "" || v.RunID != original.RunID {
					t.Fatal("wrong original root Journal", e)
				}
				models, ops, reads := 0, 0, 0
				for _, ev := range ins.Events {
					if bytes.Contains(ev.Payload, []byte(cueMarker)) {
						t.Fatal("request-only budget cue persisted into original root event")
					}
					switch ev.Type {
					case domain.EventModelRequestStarted:
						models++
					case domain.EventApprovalRequested, domain.EventApprovalGranted, domain.EventOperationReconciled:
						t.Fatal("read-only root acquired extra authority")
					case domain.EventOperationStarted:
						var p struct {
							ToolName        string `json:"tool_name"`
							SideEffectClass string `json:"side_effect_class"`
						}
						if json.Unmarshal(ev.Payload, &p) != nil || p.SideEffectClass != "none" || (p.ToolName != "list_files" && p.ToolName != "search_text" && p.ToolName != "read_file") {
							t.Fatal("non-read-only operation")
						}
						ops++
					case domain.EventOperationSucceeded:
						reads++
					case domain.EventRunCancelRequested, domain.EventRunFailed:
						var p struct {
							Dimension string `json:"budget_dimension"`
						}
						if json.Unmarshal(ev.Payload, &p) == nil && p.Dimension == "tool_calls" {
							budgetStop = true
						}
					}
				}
				wantModels, wantReads := 2, 2
				if expanded {
					wantModels, wantReads = 3, 4
				}
				if models != wantModels || ops != wantReads || reads != wantReads || v.ModelAttempts != models || v.Reads != reads {
					t.Fatal("actual original root counts", models, ops, reads, v)
				}
				if expanded && v.Status != "succeeded" || !expanded && v.Status != "failed" && v.Status != "cancelled" {
					t.Fatal("incorrect root terminal status", v)
				}
				histories[original.RunID] = ins.Events
			}
			if !expanded && !budgetStop {
				t.Fatal("legacy did not persist actual tool_calls budget stop")
			}
			if expanded {
				ins, e := svc.Inspect(ctx, workspace, state, cfg, permit.Join.RunID, true)
				if e != nil || len(ins.Events) == 0 || ins.Events[0].EventID != permit.Join.CreationEventID || ins.Projection.SessionID != permit.Join.SessionID || ins.Projection.State != domain.RunCompleted || ins.Projection.LastAssistantMessage != b87JoinAnswer || ins.Projection.LastMutationSeq != 0 {
					t.Fatal("exact original Join not completed once", e)
				}
				models := 0
				for _, ev := range ins.Events {
					if ev.Type == domain.EventModelRequestStarted {
						models++
					}
					if ev.Type == domain.EventOperationStarted || ev.Type == domain.EventApprovalGranted || ev.Type == domain.EventApprovalRequested {
						t.Fatal("Join gained tool authority")
					}
				}
				if models != 1 {
					t.Fatal("Join model count", models)
				}
				histories[permit.Join.RunID] = ins.Events
			}
			if runs, e := svc.ListRuns(ctx, workspace, state, cfg); e != nil || len(runs) != wantRuns {
				t.Fatal("original Run cardinality", runs, e)
			}
			var againRoots app.BuilderAgentParallelRootsViewV1
			var againJoin app.BuilderAgentParallelJoinViewV1
			decode(require(0, false, "workflow", "builder-agent-parallel-roots-status", launch), &againRoots)
			decode(require(0, false, "workflow", "builder-agent-parallel-join-status", launch), &againJoin)
			if !reflect.DeepEqual(roots, againRoots) || !reflect.DeepEqual(join, againJoin) {
				t.Fatal("original cold state drift")
			}
			replay, reply, _ := invoke(true, start...)
			if replay == 0 || len(reply) != 0 {
				t.Fatal("original launch replay not refused")
			}
			for id, events := range histories {
				later, e := svc.Inspect(ctx, workspace, state, cfg, id, true)
				if e != nil || !reflect.DeepEqual(events, later.Events) {
					t.Fatal("cold read/replay changed original Journal", e)
				}
			}
			var savedAgain app.WorkflowBuilderVersion
			decode(require(0, true, "workflow", "builder-get", draft, "--revision", "1"), &savedAgain)
			if !reflect.DeepEqual(saved, savedAgain) {
				t.Fatal("original graph changed")
			}
			assertSource()
			assertCalls(expected)
			mu.Lock()
			if budgetAware {
				if len(cueWires["east"]) != 3 || len(cueWires["west"]) != 3 {
					mu.Unlock()
					t.Fatal("actual root cue count differs")
				}
				t.Logf("actual immutable cue opt-in: east=%q west=%q; cue only host system wire, no cue on probe/Coordinator/Join, original root journals unchanged", cueWires["east"], cueWires["west"])
			}
			t.Logf("actual %s immutable root/Join journal and physical reads, original aggregate=%d actual wire=%v; only explicit human gate, no real model or source writes", mode, permit.TotalMaxModelRequests, order)
			mu.Unlock()
		})
	}
}
