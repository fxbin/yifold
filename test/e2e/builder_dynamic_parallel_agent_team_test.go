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
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestB89DynamicParallelBuilderRootsE2E(t *testing.T) { b89DynamicParallelBuilderRoots(t, false) }
func TestB89DynamicParallelBuilderRootsInterruptedE2E(t *testing.T) {
	b89DynamicParallelBuilderRoots(t, true)
}
func b89DynamicParallelBuilderRoots(t *testing.T, interrupted bool) {
	b90DynamicParallelBuilderTeam(t, interrupted, "")
}
func TestB90DynamicParallelBuilderJoinE2E(t *testing.T) {
	b90DynamicParallelBuilderTeam(t, false, "accept")
}
func TestB90DynamicParallelBuilderJoinRejectedE2E(t *testing.T) {
	b90DynamicParallelBuilderTeam(t, false, "reject")
}
func TestB90DynamicParallelBuilderJoinInterruptedE2E(t *testing.T) {
	b90DynamicParallelBuilderTeam(t, false, "interrupt")
}
func TestB90DynamicParallelBuilderJoinToolRefusedE2E(t *testing.T) {
	b90DynamicParallelBuilderTeam(t, false, "tool")
}

// Optional test-only continuation uses the same exact accepted original source
// in a separate target workspace. It never supplies runtime authority.
type b90TeamDecisionFixture struct {
	Workspace, State, Launch string
	View                     app.BuilderAgentParallelJoinViewV1
	Invoke                   func(success, configFlag bool, args ...string) []byte
	Status                   func() app.BuilderAgentParallelJoinViewV1
	// Optional stricter oracle for a source which already has ordinary Tasks.
	CheckSource            func()
	PrivateSourceSentinels []string
	// Optional original-Task progress adoption fixture; no execution grant.
	OriginalSaveReviewFile, OriginalSaveReviewDigest string
	OriginalTask                                     app.Task
	NewCommand                                       func(context.Context, bool, ...string) *exec.Cmd
	CheckSourceHistory                               func()
}

// Neutral test-only fixture handoff. It delegates no production authority;
// the Runtime lane drives its separate actual original-root process.
type b95RootFaultFixture struct {
	Workspace, State, Launch, ReviewFile, ConfigPath, TempDir string
	Config                                                    config.Config
	Review                                                    app.BuilderAgentParallelRootsReviewV1
	Invoke                                                    func(success, configFlag bool, args ...string) []byte
	Status                                                    func() app.BuilderAgentParallelRootsViewV1
	NewCommand                                                func(context.Context, bool, ...string) *exec.Cmd
	Snapshot                                                  func() []string
	Expected                                                  []string
	BothReached                                               <-chan struct{}
	ReleaseRoots, ReleaseWestFinal                            chan struct{}
}

func b90DynamicParallelBuilderTeamWithRootFault(t *testing.T, rootFault func(b95RootFaultFixture)) {
	t.Helper()
	if rootFault == nil {
		t.Fatal("missing explicit test-only original root fault callback")
	}
	b90DynamicParallelBuilderTeamMode(t, false, "", "", rootFault)
}

func b90DynamicParallelBuilderTeam(t *testing.T, interrupted bool, joinMode string, follow ...func(b90TeamDecisionFixture)) {
	t.Helper()
	b90DynamicParallelBuilderTeamMode(t, interrupted, joinMode, "", nil, follow...)
}

func TestB95DynamicParallelBuilderAutoJoinE2E(t *testing.T) {
	b90DynamicParallelBuilderTeamMode(t, false, "", "success", nil)
}

// B98 composes the original Task-derived candidate and local saved-version
// receipts with the existing independently authorized B95 execution.
func TestB98TaskBoundCoordinatorSavedAutoJoinE2E(t *testing.T) {
	b90DynamicParallelBuilderTeamMode(t, false, "", "task-bound-success", nil)
}
func TestB95DynamicParallelBuilderAutoRootInterruptedE2E(t *testing.T) {
	b90DynamicParallelBuilderTeamMode(t, true, "", "root-kill", nil)
}
func TestB95DynamicParallelBuilderAutoJoinInterruptedE2E(t *testing.T) {
	b90DynamicParallelBuilderTeamMode(t, false, "interrupt", "join-kill", nil)
}
func TestB95DynamicParallelBuilderAutoJoinDeadlineE2E(t *testing.T) {
	b90DynamicParallelBuilderTeamMode(t, false, "", "deadline", nil)
}
func b90DynamicParallelBuilderTeamMode(t *testing.T, interrupted bool, joinMode, autoMode string, rootFault func(b95RootFaultFixture), follow ...func(b90TeamDecisionFixture)) {
	t.Helper()
	evidenceMode := autoMode == "task-bound-evidence-note"
	correctionNote := autoMode == "task-bound-progress-note" || evidenceMode
	adoptProgress := autoMode == "task-bound-progress" || autoMode == "task-bound-progress-note"
	deliverTask := autoMode == "task-bound-delivery" || adoptProgress || evidenceMode
	fromTask := autoMode == "task-bound-success" || deliverTask
	if fromTask {
		autoMode = "success"
	}
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, state, home, tmp := physical(), physical(), physical(), physical()
	if fromTask {
		for _, path := range []string{workspace, state, home, tmp} {
			if e := os.Chmod(path, 0700); e != nil {
				t.Fatal(e)
			}
		}
	}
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
	releaseWestFinal := make(chan struct{})
	deadlineDisconnected := make(chan string, 2)
	firstRoots := map[string]bool{}
	allowRootRequests := false
	allowJoinRequests := false
	var expectedJoinContext string
	var taskSource app.TaskBuilderCoordinatorReviewV1
	const taskProgressSentinel = "B98-private-task-progress-sentinel"
	const unrelatedTaskSentinel = "B98-unrelated-task-sentinel"
	const verifierArgvSentinel = "./never-run-b98-verification"
	joinReached, joinDisconnected := make(chan struct{}), make(chan struct{})
	snapshot := func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), order...) }
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		reject := func(msg string) { t.Error(msg); w.WriteHeader(http.StatusBadRequest) }
		var req struct {
			b87BuilderWire
			MaxTokens int `json:"max_tokens"`
		}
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
		if fromTask && label != "probe" && label != "coordinator" {
			for _, message := range req.Messages {
				for _, forbidden := range []string{taskProgressSentinel, unrelatedTaskSentinel, verifierArgvSentinel, state, string(taskSource.TaskID)} {
					if strings.Contains(message.Content, forbidden) {
						reject("independently reviewed Worker/Join inherited private Task data")
						return
					}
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
			if fromTask {
				if taskSource.ReviewDigest == "" || ordinal != 1 || len(req.Messages) != 2 || req.Messages[0].Role != "system" || req.Messages[0].Content != taskSource.Instructions || last.Role != "user" || last.Content != taskSource.Intent || req.MaxTokens != taskSource.Budget.MaxOutputTokens {
					reject("Task-bound actual Coordinator differs from reviewed exact source")
					return
				}
				for _, message := range req.Messages {
					for _, forbidden := range []string{taskProgressSentinel, unrelatedTaskSentinel, verifierArgvSentinel, workspace, state, string(taskSource.TaskID), b87ABody, b87BBody} {
						if strings.Contains(message.Content, forbidden) {
							reject("unreviewed private Task/workspace material reached Coordinator")
							return
						}
					}
				}
				b87Stream(w, nil, b87Proposal)
				return
			}
			if ordinal == 1 && len(req.Messages) == 2 && req.Messages[0].Role == "system" && last.Role == "user" && last.Content == b87Intent {
				b87Stream(w, nil, b87Proposal)
				return
			}
		case "join":
			if !allowJoinRequests || ordinal != 1 || len(req.Messages) != 3 || req.Messages[0].Role != "system" || req.Messages[1].Role != "user" || req.Messages[1].Content != agent.SessionContextBlock(expectedJoinContext) || last.Role != "user" || last.Content != "Compare both original inventories without deciding acceptance." {
				reject("unexpected join or context")
				return
			}
			if joinMode == "interrupt" {
				close(joinReached)
				mu.Unlock()
				select {
				case <-r.Context().Done():
				case <-time.After(12 * time.Second):
					t.Error("Join client not disconnected")
				}
				close(joinDisconnected)
				mu.Lock()
				return
			}
			if joinMode == "tool" {
				b87Stream(w, &ports.ToolCall{ID: "forbidden-join-tool", Name: "read_file", Arguments: json.RawMessage(`{"path":"east.txt"}`)}, "")
				return
			}
			b87Stream(w, nil, "east=31; west=27; difference=4")
			return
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
				if autoMode == "deadline" {
					select {
					case <-r.Context().Done():
						deadlineDisconnected <- label
					case <-time.After(12 * time.Second):
						t.Error("original absolute deadline did not close physical root")
					}
					mu.Lock()
					return
				}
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
					if rootFault != nil && label == "west" {
						mu.Unlock()
						select {
						case <-releaseWestFinal:
						case <-r.Context().Done():
							mu.Lock()
							return
						case <-time.After(12 * time.Second):
							t.Error("test-only original West final barrier not released")
							mu.Lock()
							return
						}
						mu.Lock()
					}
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
	if autoMode == "deadline" {
		yaml += "  max_wall_time: 8s\n"
	}
	if fromTask {
		// Registered solely for the original ordinary Task contract; B95 read-only
		// workers cannot execute it, and the actual program does not exist.
		yaml += "verification:\n  commands:\n    - id: inventory-audit\n      argv: [" + verifierArgvSentinel + "]\n      cwd: .\n"
	}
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
	const draft, launch = "b89-parallel-draft", "b89-parallel-launch"
	var raw []byte
	var candidate app.BuilderAgentDraftCandidate
	var saved app.WorkflowBuilderVersion
	var taskCandidate app.TaskBuilderCoordinatorCandidateV1
	var taskSaveView app.TaskBuilderCoordinatorSavedViewV1
	var privateSourceSentinels []string
	checkOriginalTask := func() {}
	checkOtherTask := func() {}
	var originalTask app.Task
	var originalSaveReviewFile, originalSaveReviewDigest string
	checkOriginalSave := func() {}
	if fromTask {
		taskScope := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
		criteria := []contract.AcceptanceCriterion{
			{ID: "inventory-match", Statement: "Compare both physical inventory counts independently", Required: true, Checks: []string{"inventory-audit"}},
			{ID: "report-gap", Statement: "Report the discrepancy without deciding ordinary Task acceptance", Required: false, Checks: []string{"inventory-audit"}},
		}
		original, e := svc.CreateTask(ctx, taskScope, app.TaskDefinition{Goal: "Reconcile two physical inventory sources", Criteria: criteria})
		if e != nil {
			t.Fatal(e)
		}
		original, e = svc.UpdateTaskProgress(ctx, taskScope, original.ID, original.Revision, app.TaskProgress{Summary: taskProgressSentinel, Remaining: original.Definition.Acceptance})
		if e != nil {
			t.Fatal(e)
		}
		originalTask = original
		other, e := svc.CreateTask(ctx, taskScope, app.TaskDefinition{Goal: unrelatedTaskSentinel, Acceptance: []string{"Unrelated task"}})
		if e != nil {
			t.Fatal(e)
		}
		before, e := svc.GetTask(ctx, taskScope, original.ID)
		if e != nil || !reflect.DeepEqual(before.Task, original) || string(before.State) != "active" || before.WorkflowBinding != nil || before.Completion != nil || before.Workflow != nil || len(before.Assignments) != 0 {
			t.Fatal("original ordinary Task fixture", before, e)
		}
		otherBefore, e := svc.GetTask(ctx, taskScope, other.ID)
		if e != nil {
			t.Fatal(e)
		}
		var dbPath string
		if e = filepath.WalkDir(state, func(path string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Name() == "tasks.db" {
				if dbPath != "" {
					return fmt.Errorf("duplicate Task database")
				}
				dbPath = path
			}
			return nil
		}); e != nil || dbPath == "" {
			t.Fatal(dbPath, e)
		}
		dbBytes, e := os.ReadFile(dbPath)
		if e != nil {
			t.Fatal(e)
		}
		checkOtherTask = func() {
			t.Helper()
			otherAfter, e := svc.GetTask(ctx, taskScope, other.ID)
			if e != nil || !reflect.DeepEqual(otherAfter, otherBefore) {
				t.Fatal("unrelated Task changed", otherAfter, e)
			}
			if adoptProgress {
				catalog, e := svc.ListTasks(ctx, taskScope, app.TaskCatalogOptions{Limit: 10})
				if e != nil || len(catalog.Tasks) != 2 || catalog.NextCursor != "" {
					t.Fatal("unexpected Task creation", catalog, e)
				}
				ids := map[app.TaskID]bool{}
				for _, row := range catalog.Tasks {
					ids[row.ID] = true
				}
				if !ids[original.ID] || !ids[other.ID] {
					t.Fatal("original Tasks displaced", catalog)
				}
			}
		}
		checkOriginalTask = func() {
			t.Helper()
			after, e := svc.GetTask(ctx, taskScope, original.ID)
			if e != nil || !reflect.DeepEqual(after, before) {
				t.Fatal("source Task changed by separate Builder execution", after, e)
			}
			otherAfter, e := svc.GetTask(ctx, taskScope, other.ID)
			if e != nil || !reflect.DeepEqual(otherAfter, otherBefore) {
				t.Fatal("unrelated Task changed", otherAfter, e)
			}
			current, e := os.ReadFile(dbPath)
			if e != nil || !bytes.Equal(current, dbBytes) {
				t.Fatal("original Task database bytes changed", e)
			}
		}
		noRuns := func() {
			t.Helper()
			runs, e := svc.ListRuns(ctx, workspace, state, cfg)
			if e != nil || len(runs) != 0 {
				t.Fatal("premature independent Runs", runs, e)
			}
		}
		writeReview := func(name string, v any) string {
			t.Helper()
			p := filepath.Join(tmp, name)
			raw, e := json.Marshal(v)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(p, raw, 0600); e != nil {
				t.Fatal(e)
			}
			return p
		}
		var source app.TaskBuilderCoordinatorReviewV1
		read(invoke(true, true, "task", "builder-coordinator-preview", string(original.ID), "--expected-revision", strconv.FormatUint(original.Revision, 10), "--preset", "b87-local"), &source)
		independent, e := canonicaljson.Marshal(struct {
			Goal     string                         `json:"goal"`
			Criteria []contract.AcceptanceCriterion `json:"criteria"`
		}{original.Definition.Goal, original.Definition.Criteria})
		if e != nil || source.TaskID != original.ID || source.TaskRevision != original.Revision || source.Goal != original.Definition.Goal || !reflect.DeepEqual(source.Criteria, original.Definition.Criteria) || source.AcceptanceDigest != original.Definition.AcceptanceDigest || source.Intent != string(independent) || source.IntentDigest != fmt.Sprintf("sha256:%x", sha256.Sum256(independent)) || source.Destination != server.URL || source.Model != b87Model || source.Budget.MaxRequests != 1 || source.ReviewDigest == "" {
			t.Fatal("wrong exact Task-bound review", source, e)
		}
		mu.Lock()
		taskSource = source
		mu.Unlock()
		privateSourceSentinels = []string{taskProgressSentinel, unrelatedTaskSentinel, verifierArgvSentinel, state, string(original.ID), string(other.ID), source.Goal, source.Intent}
		for _, criterion := range source.Criteria {
			privateSourceSentinels = append(privateSourceSentinels, criterion.Statement)
		}
		sourceFile := writeReview("original-task-coordinator-review.json", source)
		gen := []string{"task", "builder-coordinator-generate", sourceFile, "--confirm-digest", source.ReviewDigest, "--allow-task-goal-criteria-send"}
		invoke(false, true, gen[:len(gen)-1]...)
		count(expected)
		noRuns()
		raw = invoke(true, true, gen...)
		read(raw, &taskCandidate)
		expected = append(expected, "coordinator:1")
		count(expected)
		if !reflect.DeepEqual(taskCandidate.Source, source) || taskCandidate.CandidateDigest == "" || taskCandidate.Candidate.Review.IntentDigest != source.IntentDigest || taskCandidate.Usage.TotalTokens != 2 {
			t.Fatal("original candidate proof differs", taskCandidate)
		}
		candidate = taskCandidate.Candidate
		invoke(false, true, gen...)
		count(expected)
		checkOriginalTask()
		noRuns()
		candidateFile := writeReview("original-task-candidate.json", taskCandidate)
		var saveReview app.TaskBuilderCoordinatorSaveReviewV1
		read(invoke(true, false, "task", "builder-coordinator-save-preview", candidateFile, "--candidate-digest", taskCandidate.CandidateDigest, "--draft-id", draft), &saveReview)
		if saveReview.DraftID != draft || saveReview.Revision != 1 || saveReview.SaveReviewDigest == "" || saveReview.SourceReceiptDigest == "" || !reflect.DeepEqual(saveReview.Original, taskCandidate) {
			t.Fatal("different original local save proof", saveReview)
		}
		count(expected)
		noRuns()
		checkOriginalTask()
		saveFile := writeReview("original-task-save-review.json", saveReview)
		originalSaveReviewFile, originalSaveReviewDigest = saveFile, saveReview.SaveReviewDigest
		var notYet app.TaskBuilderCoordinatorSavedViewV1
		read(invoke(true, false, "task", "builder-coordinator-save-status", saveFile, "--confirm-digest", saveReview.SaveReviewDigest), &notYet)
		if notYet.Status != "unconfirmed" || notYet.Version != nil {
			t.Fatal("premature save result", notYet)
		}
		invoke(false, false, "task", "builder-coordinator-save", saveFile, "--confirm-digest", "sha256:"+strings.Repeat("b", 64))
		count(expected)
		read(invoke(true, false, "task", "builder-coordinator-save", saveFile, "--confirm-digest", saveReview.SaveReviewDigest), &taskSaveView)
		if taskSaveView.Status != "saved" || taskSaveView.Version == nil || taskSaveView.DraftID != draft || taskSaveView.Revision != 1 || taskSaveView.CandidateDigest != taskCandidate.CandidateDigest || taskSaveView.SaveReviewDigest != saveReview.SaveReviewDigest {
			t.Fatal("wrong saved original", taskSaveView)
		}
		saved = *taskSaveView.Version
		receiptBytes := map[string][]byte{}
		receiptInfo := map[string]os.FileInfo{}
		checkOriginalSave = func() {
			t.Helper()
			var cold app.TaskBuilderCoordinatorSavedViewV1
			read(invoke(true, false, "task", "builder-coordinator-save-status", saveFile, "--confirm-digest", saveReview.SaveReviewDigest), &cold)
			if !reflect.DeepEqual(cold, taskSaveView) {
				t.Fatal("original historical save differs", cold)
			}
			for _, suffix := range []string{"task-builder-claim", "task-builder-candidate", "task-builder-save-claim", "task-builder-save-result"} {
				paths, e := filepath.Glob(filepath.Join(state, "model-sends-v1", "*."+suffix+".json"))
				if e != nil || len(paths) != 1 {
					t.Fatal("missing/duplicate original Coordinator/save receipt", suffix, paths, e)
				}
				b, e := os.ReadFile(paths[0])
				if e != nil || bytes.Contains(b, []byte(taskProgressSentinel)) || bytes.Contains(b, []byte(unrelatedTaskSentinel)) {
					t.Fatal("private data present in original digest receipt", suffix, e)
				}
				info, e := os.Lstat(paths[0])
				if e != nil {
					t.Fatal(e)
				}
				if prior, ok := receiptBytes[suffix]; ok {
					if !bytes.Equal(prior, b) || !os.SameFile(receiptInfo[suffix], info) {
						t.Fatal("original Coordinator/save receipt changed", suffix)
					}
				} else {
					receiptBytes[suffix] = b
					receiptInfo[suffix] = info
				}
			}
		}
		checkOriginalSave()
		invoke(false, false, "task", "builder-coordinator-save", saveFile, "--confirm-digest", saveReview.SaveReviewDigest)
		count(expected)
		checkOriginalTask()
		noRuns()
	} else {
		var source app.BuilderAgentDraftSourceReview
		read(invoke(true, true, "workflow", "builder-agent-draft-preview", "--preset", "b87-local", "--intent", b87Intent), &source)
		count(expected)
		if source.Intent != b87Intent || source.Digest == "" || source.Destination != server.URL {
			t.Fatal("wrong coordinator review")
		}
		invoke(false, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", "sha256:"+strings.Repeat("a", 64))
		count(expected)
		raw = invoke(true, true, "workflow", "builder-agent-draft-generate", "--preset", "b87-local", "--intent", b87Intent, "--confirm-digest", source.Digest)
		expected = append(expected, "coordinator:1")
		count(expected)
		read(raw, &candidate)
		if !candidate.Review.ReviewOnly || len(candidate.Review.Draft.Nodes) != 4 || candidate.Review.Draft.Nodes[0].ID != "east-root" || candidate.Review.Draft.Nodes[1].ID != "west-root" || !reflect.DeepEqual(candidate.Review.Draft.Nodes[2].DependsOn, []string{"east-root", "west-root"}) || candidate.Review.Draft.Nodes[3].ID != "human-gate" {
			t.Fatal("dynamic proposal was not preserved")
		}
		candidatePath := filepath.Join(tmp, "candidate.json")
		if err := os.WriteFile(candidatePath, raw, 0600); err != nil {
			t.Fatal(err)
		}
		saveArgs := []string{"workflow", "builder-save", draft, candidatePath, "--from-agent-candidate", "--intent", b87Intent, "--expected-revision", "0", "--confirm-digest"}
		invoke(false, true, append(saveArgs, "sha256:"+strings.Repeat("b", 64))...)
		count(expected)
		read(invoke(true, true, append(saveArgs, candidate.Review.Digest)...), &saved)
		count(expected)
		if saved.ID != draft || saved.Revision != 1 || saved.Review.Digest != candidate.Review.Digest || !reflect.DeepEqual(saved.Review.Draft, candidate.Review.Draft) {
			t.Fatal("frozen saved candidate differs")
		}
	}
	if !candidate.Review.ReviewOnly || len(candidate.Review.Draft.Nodes) != 4 || candidate.Review.Draft.Nodes[0].ID != "east-root" || candidate.Review.Draft.Nodes[1].ID != "west-root" || !reflect.DeepEqual(candidate.Review.Draft.Nodes[2].DependsOn, []string{"east-root", "west-root"}) || candidate.Review.Draft.Nodes[3].ID != "human-gate" {
		t.Fatal("dynamic proposal was not preserved")
	}
	if saved.ID != draft || saved.Revision != 1 || saved.Review.Digest != candidate.Review.Digest || !reflect.DeepEqual(saved.Review.Draft, candidate.Review.Draft) || saved.Review.IntentDigest != candidate.Review.IntentDigest {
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
	if rootFault != nil {
		rootFault(b95RootFaultFixture{Workspace: workspace, State: state, Launch: launch, ReviewFile: reviewFile, ConfigPath: cfgPath, TempDir: tmp, Config: cfg, Review: reviewed, Invoke: invoke, Status: status, NewCommand: newCommand, Snapshot: snapshot, Expected: append([]string(nil), expected...), BothReached: bothReached, ReleaseRoots: releaseRoots, ReleaseWestFinal: releaseWestFinal})
		return
	}
	if autoMode != "" {
		// Original manual reviews above are controls only; no launch or model dispatch.
		// Start one NEW explicit auto review after them, using same graph and launch.
		var auto app.BuilderAgentParallelRootsReviewV1
		read(invoke(true, true, append([]string{"workflow", "builder-agent-parallel-auto-join-preview"}, launchArgs...)...), &auto)
		count(expected)
		permit := auto.Claim.AutoJoin
		if fromTask {
			if auto.Claim.DraftID != taskSaveView.DraftID || auto.Claim.DraftRevision != taskSaveView.Revision || auto.Claim.DraftDigest != taskCandidate.Candidate.Review.Digest || auto.Claim.IntentDigest != taskCandidate.Source.IntentDigest || auto.Claim.ScopeDigest != taskCandidate.Source.ScopeDigest || !reflect.DeepEqual(auto.Claim.Draft, taskCandidate.Candidate.Review.Draft) {
				t.Fatal("separate actual auto-Join grant not the exact saved Task-derived graph", auto)
			}
			checkOriginalTask()
			checkOriginalSave()
			invoke(false, false, "workflow", "builder-agent-parallel-join-status", launch)
			runs, e := svc.ListRuns(ctx, workspace, state, cfg)
			if e != nil || len(runs) != 0 {
				t.Fatal("preview created independent Runs", runs, e)
			}
			count(expected)
		}
		if permit == nil || permit.Mode != workflow.BuilderAgentParallelAutoJoinModeV1 || !permit.AllowOriginalRootAnswers || permit.TotalMaxModelRequests != 5 || permit.Join.Allowance != 1 || permit.Join.StepID != saved.Review.Draft.Nodes[2].ID || permit.Join.GoalDigest != workflow.BuilderAgentParallelGoalDigestV1(saved.Review.Draft.Nodes[2].Goal) || auto.Claim.DraftDigest != saved.Review.Digest || auto.Destination != server.URL {
			t.Fatal("wrong explicit grant", auto)
		}
		reviewedAt, e := time.Parse(time.RFC3339Nano, auto.Claim.ReviewedAt)
		if e != nil {
			t.Fatal(e)
		}
		deadline, e := workflow.BuilderAgentParallelAutoJoinDeadlineV1(auto.Claim)
		if e != nil || !deadline.Equal(reviewedAt.Add(time.Duration(auto.Claim.MaxWallSeconds)*time.Second)) {
			t.Fatal("wrong original deadline", deadline, e)
		}
		for _, root := range auto.Claim.Claims {
			if root.RunID == permit.Join.RunID || root.CreationEventID == permit.Join.CreationEventID || root.SessionID == permit.Join.SessionID {
				t.Fatal("same identity")
			}
		}
		autoFile := filepath.Join(tmp, "auto-review.json")
		raw, e := json.Marshal(auto)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(autoFile, raw, 0600); e != nil {
			t.Fatal(e)
		}
		autoStart := []string{"workflow", "builder-agent-parallel-auto-join-start", autoFile, "--confirm-digest", auto.Claim.ReviewDigest, "--allow-original-root-answers"}
		if autoMode != "deadline" {
			invoke(false, true, autoStart[:len(autoStart)-1]...)
			invoke(false, true, "workflow", "builder-agent-parallel-roots-start", autoFile, "--confirm-digest", auto.Claim.ReviewDigest)
			bad := auto
			cp := *permit
			cp.Deadline = deadline.Add(time.Second).Format(time.RFC3339Nano)
			bad.Claim.AutoJoin = &cp
			wh, we := app.WorkspaceHash(workspace, cfg)
			if we != nil {
				t.Fatal(we)
			}
			bad.Claim.ReviewDigest, _ = workflow.BuilderAgentParallelReviewDigestV1(wh, bad.Claim)
			// Even recomputing arbitrary malformed review material cannot authorize it.
			badFile := filepath.Join(tmp, "wrong-auto-review.json")
			badRaw, _ := json.Marshal(bad)
			if e = os.WriteFile(badFile, badRaw, 0600); e != nil {
				t.Fatal(e)
			}
			invoke(false, true, "workflow", "builder-agent-parallel-auto-join-start", badFile, "--confirm-digest", bad.Claim.ReviewDigest, "--allow-original-root-answers")
			if autoMode == "success" {
				// Shape-valid original-graph review with correctly recomputed current
				// workspace digest, but falsely names another physical scope identity.
				foreign := auto
				foreign.Claim.ScopeDigest = "sha256:" + strings.Repeat("f", 64)
				if foreign.Claim.ScopeDigest == auto.Claim.ScopeDigest {
					t.Fatal("foreign fixture identity collision")
				}
				foreign.Claim.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(wh, foreign.Claim)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = workflow.NewBuilderAgentParallelRootsEventV1(wh, foreign.Claim, time.Now().UTC()); e != nil {
					t.Fatal("foreign proof not independently shape valid", e)
				}
				foreignRaw, e := json.Marshal(foreign)
				if e != nil {
					t.Fatal(e)
				}
				foreignFile := filepath.Join(tmp, "foreign-auto-review.json")
				if e = os.WriteFile(foreignFile, foreignRaw, 0600); e != nil {
					t.Fatal(e)
				}
				if _, e = app.ReadBuilderAgentParallelRootsReviewFileV1(foreignFile, foreign.Claim.ReviewDigest); e != nil {
					t.Fatal("foreign review file not valid format", e)
				}
				invoke(false, true, "workflow", "builder-agent-parallel-auto-join-start", foreignFile, "--confirm-digest", foreign.Claim.ReviewDigest, "--allow-original-root-answers")
				invoke(false, false, "workflow", "builder-agent-parallel-join-status", launch)
			}
			count(expected)
		}
		var material [2]struct {
			StepID string       `json:"step_id"`
			RunID  domain.RunID `json:"run_id"`
			Answer string       `json:"answer"`
		}
		for i, answer := range []string{b87AAnswer, b87BAnswer} {
			material[i].StepID = auto.Claim.Claims[i].StepID
			material[i].RunID = auto.Claim.Claims[i].RunID
			material[i].Answer = answer
		}
		contextRaw, e := canonicaljson.Marshal(material)
		if e != nil {
			t.Fatal(e)
		}
		mu.Lock()
		expectedJoinContext = string(contextRaw)
		allowJoinRequests = true
		mu.Unlock()
		teamStatus := func() app.BuilderAgentParallelJoinViewV1 {
			var v app.BuilderAgentParallelJoinViewV1
			read(invoke(true, false, "workflow", "builder-agent-parallel-join-status", launch), &v)
			return v
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		cmd := newCommand(callCtx, true, autoStart...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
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
			t.Fatal("auto roots did not truly overlap", snapshot())
		}
		live := teamStatus()
		if live.AutoJoin == nil || live.AutoJoin.RunID != permit.Join.RunID || live.AutoJoin.Deadline != permit.Deadline || live.Sequence != 1 || live.Join != nil || live.Decision != nil || live.Status != "auto_join_unconfirmed" {
			t.Fatal("auto future identity not original reserved-only", live)
		}
		for i, r := range live.Roots {
			want := auto.Claim.Claims[i]
			v, e := svc.Inspect(ctx, workspace, state, cfg, want.RunID, true)
			if e != nil || r.RunID != want.RunID || r.Status != "run_unconfirmed" || r.ModelAttempts != 1 || len(v.Events) == 0 || v.Events[0].EventID != want.CreationEventID || v.Projection.SessionID != want.SessionID {
				t.Fatal("actual prior root creation not exact", r, e)
			}
		}
		runs, e := svc.ListRuns(ctx, workspace, state, cfg)
		if e != nil || len(runs) != 2 {
			t.Fatal("future Join falsely created", runs, e)
		}
		before := snapshot()
		if len(before) != len(expected)+2 || before[len(expected)] == before[len(expected)+1] {
			t.Fatal("actual physical overlap wrong", before)
		}
		if autoMode != "deadline" {
			invoke(false, true, autoStart...)
			invoke(false, true, "workflow", "builder-agent-parallel-join-preview", launch)
			if autoMode == "success" {
				// Old correctly formatted manual review referencing actual current
				// auto seq1 head and its original IDs. The roots are still held, so
				// the supplied illustrative answers are NOT evidence of terminal success.
				// The model must not receive even one extra dispatch on this path.
				now := time.Now().UTC()
				manual := app.BuilderAgentParallelJoinReviewV1{Workspace: workspace, Destination: auto.Destination, Model: auto.Model, DataScope: "仅原两根已核结果和原汇合目标，1次模型请求，不调用工具/读取新文件，不自动人工接受。", Goal: auto.Claim.Draft.Nodes[2].Goal, Context: string(contextRaw)}
				manual.Claim = workflow.BuilderAgentParallelJoinClaimV1{RootClaimHash: live.EventHash, ContextDigest: workflow.BuilderAgentParallelGoalDigestV1(string(contextRaw)), ContextBytes: int64(len(contextRaw)), ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano)}
				for i, r := range live.Roots {
					manual.Claim.Roots[i] = workflow.BuilderAgentParallelAnswerProofV1{StepID: r.StepID, RunID: r.RunID, Sequence: r.Sequence, EventHash: r.EventHash, AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(material[i].Answer), AnswerBytes: int64(len(material[i].Answer))}
				}
				manual.Claim.Claims[0] = permit.Join
				manual.Claim.ReviewDigest, e = workflow.BuilderAgentParallelJoinReviewDigestV1(live.WorkspaceHash, manual.Claim)
				if e != nil {
					t.Fatal(e)
				}
				manualRaw, e := json.Marshal(manual)
				if e != nil {
					t.Fatal(e)
				}
				manualFile := filepath.Join(tmp, "old-manual-auto-seq1-review.json")
				if e = os.WriteFile(manualFile, manualRaw, 0600); e != nil {
					t.Fatal(e)
				}
				if _, e = app.ReadBuilderAgentParallelJoinReviewFileV1(manualFile, manual.Claim.ReviewDigest); e != nil {
					t.Fatal("old manual format not valid", e)
				}
				invoke(false, true, "workflow", "builder-agent-parallel-join-start", launch, manualFile, "--confirm-digest", manual.Claim.ReviewDigest)
				if after := teamStatus(); !reflect.DeepEqual(after, live) {
					t.Fatal("foreign manual path changed original reserved claim", after)
				}
			}
			invoke(false, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", "Premature auto acceptance")
			if _, e = svc.Run(ctx, app.RunOptions{Task: "future reserved takeover", Workspace: workspace, StateDir: state, Config: cfg, PreassignedRunID: permit.Join.RunID}); e == nil {
				t.Fatal("ordinary future identity takeover")
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("denied paths dispatched")
			}
			close(releaseRoots)
		}
		switch autoMode {
		case "root-kill":
			stop := time.Now().Add(6 * time.Second)
			var partial app.BuilderAgentParallelJoinViewV1
			for {
				partial = teamStatus()
				if partial.Roots[0].Status == "succeeded" {
					break
				}
				if time.Now().After(stop) {
					t.Fatal("east never terminal", partial)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if partial.Sequence != 1 || partial.Roots[1].Status != "run_unconfirmed" || partial.Join != nil {
				t.Fatal("original West not unknown", partial)
			}
			if e = cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
			if e = cmd.Wait(); e == nil {
				t.Fatal("killed auto succeeded")
			}
			waited = true
			select {
			case <-westDisconnected:
			case <-time.After(5 * time.Second):
				t.Fatal("original West not disconnected")
			}
			if !reflect.DeepEqual(partial, teamStatus()) {
				t.Fatal("changed frozen unknown")
			}
			before = snapshot()
			invoke(false, true, autoStart...)
			invoke(false, true, "workflow", "builder-agent-parallel-join-preview", launch)
			invoke(false, true, append([]string{"workflow", "builder-agent-parallel-roots-preview"}, launchArgs...)...)
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("revived original auto")
			}
			rr := partial.Roots[1]
			invoke(true, true, "workflow", "builder-agent-parallel-roots-cancel", launch, "--run-id", string(rr.RunID), "--expected-seq", strconv.FormatUint(rr.Sequence, 10), "--expected-event-hash", rr.EventHash, "--reason", "Stop original unknown root")
			if after := teamStatus(); after.Sequence != 1 || after.Join != nil || after.Roots[1].Status != "failed" || after.Roots[0] != partial.Roots[0] {
				t.Fatal("wrong original cancellation", after)
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("root cancel sent")
			}
		case "deadline":
			// Both actual root HTTP calls entered before the reviewed absolute deadline.
			// Keep both blocked until production request context disconnects.
			for i := 0; i < 2; i++ {
				select {
				case <-deadlineDisconnected:
				case <-time.After(15 * time.Second):
					t.Fatal("deadline did not disconnect root")
				}
			}
			if e = cmd.Wait(); e == nil {
				t.Fatal("expired auto appeared successful")
			}
			waited = true
			if time.Now().Before(deadline) {
				t.Fatal("provider disconnected before original deadline")
			}
			cold := teamStatus()
			if cold.Sequence != 1 || cold.Join != nil || cold.Decision != nil || cold.AutoJoin.RunID != permit.Join.RunID {
				t.Fatal("expired Join claimed", cold)
			}
			before = snapshot()
			invoke(false, true, autoStart...)
			invoke(false, true, "workflow", "builder-agent-parallel-join-preview", launch)
			if !reflect.DeepEqual(before, snapshot()) || len(before) != len(expected)+2 {
				t.Fatal("expiry sent more requests", before)
			}
		case "join-kill":
			select {
			case <-joinReached:
			case <-time.After(8 * time.Second):
				t.Fatal("automatic Join physical request missing", snapshot())
			}
			cold := teamStatus()
			if cold.Sequence != 2 || cold.Status != "join_unconfirmed" || cold.Join == nil || cold.Join.RunID != permit.Join.RunID || cold.Join.ModelAttempts != 1 || cold.Roots[0].Status != "succeeded" || cold.Roots[1].Status != "succeeded" {
				t.Fatal("not exact original Join unknown", cold)
			}
			in, e := svc.Inspect(ctx, workspace, state, cfg, permit.Join.RunID, true)
			if e != nil || len(in.Events) == 0 || in.Events[0].EventID != permit.Join.CreationEventID || in.Projection.SessionID != permit.Join.SessionID {
				t.Fatal("missing original Join creation", e)
			}
			if e = cmd.Process.Kill(); e != nil {
				t.Fatal(e)
			}
			if e = cmd.Wait(); e == nil {
				t.Fatal("killed Join success")
			}
			waited = true
			select {
			case <-joinDisconnected:
			case <-time.After(5 * time.Second):
				t.Fatal("Join not disconnected")
			}
			if !reflect.DeepEqual(cold, teamStatus()) {
				t.Fatal("old unknown not frozen")
			}
			before = snapshot()
			invoke(false, true, autoStart...)
			invoke(false, true, "workflow", "builder-agent-parallel-join-preview", launch)
			invoke(false, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", "Original Join unknown")
			invoke(false, true, "resume", string(permit.Join.RunID))
			invoke(true, true, "workflow", "builder-agent-parallel-join-cancel", launch, "--run-id", string(cold.Join.RunID), "--expected-seq", strconv.FormatUint(cold.Join.Sequence, 10), "--expected-event-hash", cold.Join.EventHash, "--reason", "Stop original unknown auto Join")
			if after := teamStatus(); after.Sequence != 2 || after.Join == nil || after.Join.Status != "failed" || after.Roots != cold.Roots || after.Decision != nil {
				t.Fatal("wrong original cancellation", after)
			}
			if !reflect.DeepEqual(before, snapshot()) || len(before) != len(expected)+5 {
				t.Fatal("unknown replay sent more", before)
			}
		case "success":
			if e = cmd.Wait(); e != nil {
				waited = true
				t.Fatalf("auto failed: %v stdout=%s stderr=%s calls=%v", e, stdout.String(), stderr.String(), snapshot())
			}
			waited = true
			var joined app.BuilderAgentParallelJoinViewV1
			read(stdout.Bytes(), &joined)
			if joined.Sequence != 2 || joined.Status != "waiting_human" || joined.Join == nil || joined.Join.RunID != permit.Join.RunID || joined.Join.ModelAttempts != 1 || joined.Join.Reads != 0 || joined.Decision != nil || joined.AutoJoin == nil || !reflect.DeepEqual(joined, teamStatus()) {
				t.Fatal("auto exact Join/human gate", joined)
			}
			mu.Lock()
			reads := observedReads
			mu.Unlock()
			for i, root := range joined.Roots {
				if root.RunID != auto.Claim.Claims[i].RunID || root.Status != "succeeded" || root.ModelAttempts != 2 || root.Reads != 1 || reads[i] == "" {
					t.Fatal("actual root read/terminal", root)
				}
				if fromTask {
					inspected, e := svc.Inspect(ctx, workspace, state, cfg, root.RunID, true)
					if e != nil || inspected.Projection.Task != auto.Claim.Draft.Nodes[i].Goal || inspected.Projection.PrevRunID != "" || inspected.Projection.ParentRunID != "" || inspected.Projection.LastMutationSeq != 0 {
						t.Fatal("Task-derived graph root was not independent read-only goal", root, e)
					}
				}
			}
			in, e := svc.Inspect(ctx, workspace, state, cfg, permit.Join.RunID, true)
			if e != nil || len(in.Events) == 0 || in.Events[0].EventID != permit.Join.CreationEventID || in.Projection.SessionID != permit.Join.SessionID || in.Projection.LastMutationSeq != 0 {
				t.Fatal("original exact Join proof", e)
			}
			if fromTask && (in.Projection.Task != auto.Claim.Draft.Nodes[2].Goal || in.Projection.PrevRunID != "" || in.Projection.ParentRunID != "") {
				t.Fatal("Task-derived Join was not independent reviewed join goal")
			}
			var materialRefs struct {
				Project json.RawMessage `json:"project_instructions_ref"`
				Prior   *contract.Ref   `json:"prior_context_ref"`
			}
			if json.Unmarshal(in.Events[0].Payload, &materialRefs) != nil || len(materialRefs.Project) != 0 || materialRefs.Prior == nil || materialRefs.Prior.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(contextRaw)) {
				t.Fatal("wrong original Join context proof")
			}
			var a, b, gotA, gotB, diff int
			aa, _ := os.ReadFile(filepath.Join(workspace, b87APath))
			bb, _ := os.ReadFile(filepath.Join(workspace, b87BPath))
			na, _ := fmt.Sscanf(string(aa), "east boxes: %d", &a)
			nb, _ := fmt.Sscanf(string(bb), "west boxes: %d", &b)
			nj, _ := fmt.Sscanf(in.Projection.LastAssistantMessage, "east=%d; west=%d; difference=%d", &gotA, &gotB, &diff)
			if na != 1 || nb != 1 || nj != 3 || a != gotA || b != gotB || diff != a-b {
				t.Fatal("independent real Join oracle failed")
			}
			before = snapshot()
			if len(before) != len(expected)+5 || before[len(before)-1] != "join:1" {
				t.Fatal("physical 2+2+1 violated", before)
			}
			invoke(false, true, autoStart...)
			invoke(false, true, append([]string{"workflow", "builder-agent-parallel-roots-preview"}, launchArgs...)...)
			invoke(false, true, "workflow", "builder-agent-parallel-join-preview", launch)
			invoke(false, false, "workflow", "builder-agent-parallel-accepted-handoff", launch, "--decision-head", joined.EventHash)
			if !reflect.DeepEqual(before, snapshot()) || !reflect.DeepEqual(joined, teamStatus()) {
				t.Fatal("replay or implicit acceptance")
			}
			if deliverTask {
				wantFollow := 1
				if evidenceMode {
					wantFollow = 2
				}
				if len(follow) != wantFollow || follow[0] == nil || follow[wantFollow-1] == nil {
					t.Fatal("missing independent target fixture")
				}
				checkOriginalTask()
				checkOriginalSave()
				if evidenceMode {
					checkWaiting := func() {
						checkOriginalTask()
						checkOriginalSave()
						if !reflect.DeepEqual(joined, teamStatus()) || !reflect.DeepEqual(before, snapshot()) {
							t.Fatal("read-only waiting-human evidence changed original source or physical calls")
						}
					}
					follow[0](b90TeamDecisionFixture{Workspace: workspace, State: state, Launch: launch, View: joined, Invoke: invoke, Status: teamStatus, CheckSource: checkWaiting, PrivateSourceSentinels: privateSourceSentinels, OriginalTask: originalTask, OriginalSaveReviewFile: originalSaveReviewFile, OriginalSaveReviewDigest: originalSaveReviewDigest, NewCommand: newCommand})
					checkWaiting()
				}
				// A distinct explicit synthetic human decision; the Join itself
				// granted no acceptance or target execution.
				var human app.BuilderAgentParallelHumanReviewV1
				humanNote := "Explicit human reviewed the independently checked original comparison"
				if correctionNote {
					humanNote = b110ResearchCorrectionNote
				}
				read(invoke(true, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", humanNote), &human)
				answer := in.Projection.LastAssistantMessage
				if human.Answer != answer || human.Decision.JoinClaimHash != joined.EventHash || human.Decision.Join.RunID != joined.Join.RunID || human.Decision.Join.EventHash != joined.Join.EventHash || human.Decision.Join.Sequence != joined.Join.Sequence || human.Decision.Join.AnswerDigest != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(answer))) || human.Decision.Join.AnswerBytes != int64(len(answer)) || human.Decision.HumanStepID != joined.HumanStepID || human.Decision.Decision != "accepted" || human.Decision.Actor != "human" {
					t.Fatal("wrong original autoJoin human review", human)
				}
				writeHuman := func(name string, v app.BuilderAgentParallelHumanReviewV1) string {
					t.Helper()
					path := filepath.Join(tmp, name)
					data, e := json.Marshal(v)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, data, 0600); e != nil {
						t.Fatal(e)
					}
					return path
				}
				ha := []string{"workflow", "builder-agent-parallel-human-decide", launch, writeHuman("b99-original-human-review.json", human), "--confirm-digest", human.Decision.ReviewDigest}
				wrong := append([]string(nil), ha...)
				wrong[len(wrong)-1] = "sha256:" + strings.Repeat("f", 64)
				invoke(false, false, wrong...)
				badHuman := human
				badHuman.Answer += " tampered"
				wrong = append([]string(nil), ha...)
				wrong[3] = writeHuman("b99-wrong-human-review.json", badHuman)
				invoke(false, false, wrong...)
				if !reflect.DeepEqual(joined, teamStatus()) || !reflect.DeepEqual(before, snapshot()) {
					t.Fatal("wrong proof changed original waiting Join")
				}
				var accepted app.BuilderAgentParallelJoinViewV1
				read(invoke(true, false, ha...), &accepted)
				if accepted.Status != "accepted" || accepted.Sequence != 3 || accepted.Roots != joined.Roots || accepted.Join == nil || *accepted.Join != *joined.Join || accepted.Decision == nil || !reflect.DeepEqual(*accepted.Decision, human.Decision) || accepted.AutoJoin == nil || !reflect.DeepEqual(accepted, teamStatus()) {
					t.Fatal("explicit original autoJoin acceptance not exact", accepted)
				}
				invoke(false, false, ha...)
				if !reflect.DeepEqual(accepted, teamStatus()) || !reflect.DeepEqual(before, snapshot()) {
					t.Fatal("replay changed original accepted Join")
				}
				checkOriginalTask()
				checkOriginalSave()
				// Freeze the actual accepted source, not a similar new source
				// fixture. Only independent target state may now change.
				sourceJournal := func() map[domain.RunID][]domain.Event {
					t.Helper()
					rows, e := svc.ListRuns(ctx, workspace, state, cfg)
					if e != nil || len(rows) != 3 {
						t.Fatal("unexpected original source Runs", rows, e)
					}
					out := map[domain.RunID][]domain.Event{}
					for _, row := range rows {
						v, e := svc.Inspect(ctx, workspace, state, cfg, row.ID, true)
						if e != nil || v.Projection.ID != row.ID || len(v.Events) == 0 {
							t.Fatal("actual source Journal unavailable", row.ID, e)
						}
						out[row.ID] = v.Events
					}
					for _, rid := range []domain.RunID{accepted.Roots[0].RunID, accepted.Roots[1].RunID, accepted.Join.RunID} {
						if len(out[rid]) == 0 {
							t.Fatal("wrong original source Run identity", rid)
						}
					}
					return out
				}
				sourceEvents := sourceJournal()
				type sourcePin struct {
					path string
					data []byte
					info os.FileInfo
				}
				var sourcePins []sourcePin
				for _, name := range []string{"tasks.db", "runs.db", "workflow.db", "workflow-builder-drafts.db"} {
					path := filepath.Join(state, "workspaces", accepted.WorkspaceHash, name)
					data, e := os.ReadFile(path)
					info, ie := os.Lstat(path)
					if e != nil || ie != nil || !info.Mode().IsRegular() {
						t.Fatal("original source database absent", name, e, ie)
					}
					sourcePins = append(sourcePins, sourcePin{path, data, info})
				}
				checkSourceHistory := func() {
					t.Helper()
					checkOtherTask()
					checkOriginalSave()
					if !reflect.DeepEqual(accepted, teamStatus()) || !reflect.DeepEqual(sourceEvents, sourceJournal()) || !reflect.DeepEqual(before, snapshot()) {
						t.Fatal("independent target changed original accepted Team or its events")
					}
					for _, pin := range sourcePins {
						if adoptProgress && filepath.Base(pin.path) == "tasks.db" {
							continue
						}
						data, e := os.ReadFile(pin.path)
						info, ie := os.Lstat(pin.path)
						if e != nil || ie != nil || !os.SameFile(info, pin.info) || !bytes.Equal(data, pin.data) {
							t.Fatal("independent target changed original source database", filepath.Base(pin.path), e, ie)
						}
					}
				}
				checkSource := func() { checkOriginalTask(); checkSourceHistory() }
				checkSource()
				follow[len(follow)-1](b90TeamDecisionFixture{Workspace: workspace, State: state, Launch: launch, View: accepted, Invoke: invoke, Status: teamStatus, CheckSource: checkSource, PrivateSourceSentinels: privateSourceSentinels, OriginalTask: originalTask, OriginalSaveReviewFile: originalSaveReviewFile, OriginalSaveReviewDigest: originalSaveReviewDigest, NewCommand: newCommand, CheckSourceHistory: checkSourceHistory})
				if adoptProgress {
					checkSourceHistory()
					t.Log("B102 original accepted graph history/other Task unchanged; original Task progress explicitly reviewed separately")
				} else {
					checkSource()
					t.Log("B99 actual Task-derived graph original human accepted seq3, independent target callback complete; original source Task stays active, source three Journals/DBs/digest receipts same, no new source HTTP")
				}
			}
		default:
			t.Fatal("wrong auto case")
		}
		for path, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
			raw, e := os.ReadFile(filepath.Join(workspace, path))
			if e != nil || string(raw) != body {
				t.Fatal("auto modified source", e)
			}
		}
		entries, e := os.ReadDir(workspace)
		if e != nil || len(entries) != 2 {
			t.Fatal("auto wrote source", entries, e)
		}
		runs, e = svc.ListRuns(ctx, workspace, state, cfg)
		wantRuns := 2
		if autoMode == "success" || autoMode == "join-kill" {
			wantRuns = 3
		}
		if e != nil || len(runs) != wantRuns {
			t.Fatal("extra/unexpected original Runs", runs, e)
		}
		if fromTask {
			if adoptProgress {
				checkOtherTask()
			} else {
				checkOriginalTask()
			}
			checkOriginalSave()
			if !deliverTask {
				t.Logf("B98 actual Task-bound Coordinator/save → independently reviewed same graph %s rev1 → two overlapping physical read-only roots, distinct Join pending human; original Task DB/row/revision/assignments and unrelated Task unchanged; 2 admission probes +1 Coordinator +5 execution requests; no real model or claim of Task acceptance", draft)
			}
		}
		if adoptProgress {
			t.Logf("B102 actual accepted source deadline=%s calls=%v original source Runs=%d; no additional execution or Task acceptance", permit.Deadline, snapshot(), len(runs))
		} else if deliverTask {
			t.Logf("B99 actual accepted source deadline=%s calls=%v original source Runs=%d; separate target authority, no source Task acceptance or real model", permit.Deadline, snapshot(), len(runs))
		} else {
			t.Logf("B95 real finite auto mode=%s original deadline=%s calls=%v original Runs=%d, no downstream acceptance or real model", autoMode, permit.Deadline, snapshot(), len(runs))
		}
		return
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

		if joinMode != "" {
			// Added after the real roots finish: valid unrelated project guidance
			// is not part of the user's explicit two-answer Join material.
			if joinMode == "accept" {
				if e := os.WriteFile(filepath.Join(workspace, "AGENTS.md"), []byte("# Synthetic unrelated Join guidance\nDo not send this file to the Join model.\n"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			teamStatus := func() app.BuilderAgentParallelJoinViewV1 {
				var v app.BuilderAgentParallelJoinViewV1
				read(invoke(true, false, "workflow", "builder-agent-parallel-join-status", launch), &v)
				return v
			}
			base := teamStatus()
			invoke(false, false, "workflow", "builder-agent-parallel-accepted-handoff", launch, "--decision-head", base.EventHash)
			if base.Status != "roots_succeeded" || base.Sequence != 1 || base.Join != nil || base.Roots != completed.Roots {
				t.Fatal("roots were not same original team", base)
			}
			var jr app.BuilderAgentParallelJoinReviewV1
			read(invoke(true, true, "workflow", "builder-agent-parallel-join-preview", launch), &jr)
			if jr.Claim.RootClaimHash != base.EventHash || jr.Claim.Claims[0].Allowance != 1 || jr.Claim.ContextDigest != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(jr.Context))) || jr.Claim.ContextBytes != int64(len(jr.Context)) || jr.Goal != "Compare both original inventories without deciding acceptance." {
				t.Fatal("wrong fresh join review", jr)
			}
			var material [2]struct {
				StepID string       `json:"step_id"`
				RunID  domain.RunID `json:"run_id"`
				Answer string       `json:"answer"`
			}
			if json.Unmarshal([]byte(jr.Context), &material) != nil {
				t.Fatal("invalid context")
			}
			expectedAnswers := [2]string{b87AAnswer, b87BAnswer}
			for i, m := range material {
				r := completed.Roots[i]
				p := jr.Claim.Roots[i]
				if m.StepID != r.StepID || m.RunID != r.RunID || m.Answer != expectedAnswers[i] || p.StepID != r.StepID || p.RunID != r.RunID || p.Sequence != r.Sequence || p.EventHash != r.EventHash || p.AnswerDigest != r.ResponseDigest || p.AnswerBytes != int64(len(expectedAnswers[i])) || jr.Claim.Claims[0].RunID == r.RunID {
					t.Fatal("root answer not exact", i)
				}
			}
			writeReview := func(name string, v any) string {
				t.Helper()
				path := filepath.Join(tmp, name)
				raw, e := json.Marshal(v)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				return path
			}
			joinFile := writeReview("join-review.json", jr)
			joinArgs := []string{"workflow", "builder-agent-parallel-join-start", launch, joinFile, "--confirm-digest", jr.Claim.ReviewDigest}
			wrong := jr
			wrong.Context += "tampered"
			wrongArgs := append([]string{}, joinArgs...)
			wrongArgs[3] = writeReview("join-wrong.json", wrong)
			invoke(false, true, wrongArgs...)
			wrong = jr
			wrong.Claim.Roots[0].EventHash = strings.Repeat("a", 64)
			wrongArgs[3] = writeReview("join-wrong-head.json", wrong)
			invoke(false, true, wrongArgs...)
			wrongArgs = append([]string{}, joinArgs...)
			wrongArgs[5] = "sha256:" + strings.Repeat("a", 64)
			invoke(false, true, wrongArgs...)
			invoke(false, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", "Premature approval")
			if !reflect.DeepEqual(before, snapshot()) || !reflect.DeepEqual(base, teamStatus()) {
				t.Fatal("wrong proof touched original team")
			}
			mu.Lock()
			allowJoinRequests = true
			expectedJoinContext = jr.Context
			mu.Unlock()
			if joinMode == "interrupt" {
				jctx, jcancel := context.WithTimeout(ctx, 20*time.Second)
				defer jcancel()
				jc := newCommand(jctx, true, joinArgs...)
				var jout, jerr bytes.Buffer
				jc.Stdout, jc.Stderr = &jout, &jerr
				if e := jc.Start(); e != nil {
					t.Fatal(e)
				}
				joinedWaited := false
				defer func() {
					if !joinedWaited {
						_ = jc.Process.Kill()
						_ = jc.Wait()
					}
				}()
				select {
				case <-joinReached:
				case <-time.After(8 * time.Second):
					t.Fatal("original Join physical request not reached")
				}
				live := teamStatus()
				if live.Status != "join_unconfirmed" || live.Sequence != 2 || live.Join == nil || live.Join.RunID != jr.Claim.Claims[0].RunID || live.Join.ModelAttempts != 1 || live.Roots != completed.Roots {
					t.Fatal("missing durable actual Join", live)
				}
				if e := jc.Process.Kill(); e != nil {
					t.Fatal(e)
				}
				if e := jc.Wait(); e == nil {
					t.Fatal("killed Join appeared success")
				}
				joinedWaited = true
				select {
				case <-joinDisconnected:
				case <-time.After(5 * time.Second):
					t.Fatal("Join not disconnected")
				}
				if !reflect.DeepEqual(live, teamStatus()) {
					t.Fatal("cold changed unknown")
				}
				invoke(false, false, "workflow", "builder-agent-parallel-accepted-handoff", launch, "--decision-head", live.EventHash)
				invoke(false, true, joinArgs...)
				invoke(false, true, "resume", string(live.Join.RunID))
				invoke(false, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", "Unconfirmed never accepted")
				ca := []string{"workflow", "builder-agent-parallel-join-cancel", launch, "--run-id", string(live.Join.RunID), "--expected-seq", strconv.FormatUint(live.Join.Sequence, 10), "--expected-event-hash", live.Join.EventHash, "--reason", "Stop original interrupted Join"}
				var stopped app.BuilderAgentParallelJoinViewV1
				read(invoke(true, true, ca...), &stopped)
				if stopped.Status != "join_stopped" || stopped.Sequence != 2 || stopped.Join.RunID != live.Join.RunID || stopped.Join.Status != "failed" || stopped.Roots != completed.Roots || stopped.Decision != nil {
					t.Fatal("original Join stop wrong", stopped)
				}
				invoke(false, true, ca...)
				invoke(false, true, joinArgs...)
				if !reflect.DeepEqual(stopped, teamStatus()) {
					t.Fatal("stale cancel/retry changed team")
				}
			} else if joinMode == "tool" {
				invoke(false, true, joinArgs...)
				v := teamStatus()
				if v.Status != "join_stopped" || v.Join == nil || v.Join.ModelAttempts != 1 || v.Join.Reads != 0 || v.Decision != nil || v.Roots != completed.Roots {
					t.Fatal("unexpected Join tool handling", v)
				}
				invoke(false, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", "accepted", "--note", "Forbidden tool no acceptance")
				invoke(false, true, joinArgs...)
			} else {
				var joined app.BuilderAgentParallelJoinViewV1
				joinCtx, stopJoin := context.WithTimeout(ctx, 30*time.Second)
				defer stopJoin()
				joinCommand := newCommand(joinCtx, true, joinArgs...)
				var joinStderr bytes.Buffer
				joinCommand.Stderr = &joinStderr
				joinRaw, joinErr := joinCommand.Output()
				if joinErr != nil {
					cold := teamStatus()
					hasProjectRef := false
					if cold.Join != nil {
						in, e := svc.Inspect(ctx, workspace, state, cfg, cold.Join.RunID, true)
						if e == nil && len(in.Events) > 0 {
							var created struct {
								Project json.RawMessage `json:"project_instructions_ref"`
							}
							_ = json.Unmarshal(in.Events[0].Payload, &created)
							hasProjectRef = len(created.Project) != 0
						}
					}
					t.Fatalf("explicit Join failed: %v/status=%s/project_ref=%v/calls=%v/stderr=%s", joinErr, cold.Status, hasProjectRef, snapshot(), joinStderr.String())
				}
				read(joinRaw, &joined)
				if joined.Status != "waiting_human" || joined.Sequence != 2 || joined.Roots != completed.Roots || joined.Join == nil || joined.Join.RunID != jr.Claim.Claims[0].RunID || joined.Join.ModelAttempts != 1 || joined.Join.Reads != 0 || joined.Decision != nil || !reflect.DeepEqual(joined, teamStatus()) {
					t.Fatal("same original team Join mismatch", joined)
				}
				inv, e := svc.Inspect(ctx, workspace, state, cfg, joined.Join.RunID, true)
				if e != nil || inv.Projection.SessionID != jr.Claim.Claims[0].SessionID || len(inv.Events) == 0 || inv.Events[0].EventID != jr.Claim.Claims[0].CreationEventID {
					t.Fatal("new actual distinct Run", e)
				}
				var joinCreated struct {
					Project json.RawMessage `json:"project_instructions_ref"`
				}
				if json.Unmarshal(inv.Events[0].Payload, &joinCreated) != nil || len(joinCreated.Project) != 0 {
					t.Fatal("Join froze unrelated project instructions")
				}
				// Independently parse the actual original inputs and actual Join answer;
				// this fixture oracle is separate from production evidence validation.
				var a, b, gotA, gotB, gotDiff int
				rawA, e := os.ReadFile(filepath.Join(workspace, b87APath))
				if e != nil {
					t.Fatal(e)
				}
				rawB, e := os.ReadFile(filepath.Join(workspace, b87BPath))
				if e != nil {
					t.Fatal(e)
				}
				if n, _ := fmt.Sscanf(string(rawA), "east boxes: %d", &a); n != 1 {
					t.Fatal("bad east oracle")
				}
				if n, _ := fmt.Sscanf(string(rawB), "west boxes: %d", &b); n != 1 {
					t.Fatal("bad west oracle")
				}
				if n, _ := fmt.Sscanf(inv.Projection.LastAssistantMessage, "east=%d; west=%d; difference=%d", &gotA, &gotB, &gotDiff); n != 3 || gotA != a || gotB != b || gotDiff != a-b {
					t.Fatal("independent real Join oracle failed")
				}
				decision := "accepted"
				if joinMode == "reject" {
					decision = "rejected"
				}
				var human app.BuilderAgentParallelHumanReviewV1
				read(invoke(true, false, "workflow", "builder-agent-parallel-human-preview", launch, "--decision", decision, "--note", "Explicit independent fixture comparison reviewed"), &human)
				if human.Answer != inv.Projection.LastAssistantMessage || human.Decision.JoinClaimHash != joined.EventHash || human.Decision.Join.RunID != joined.Join.RunID || human.Decision.Join.EventHash != joined.Join.EventHash || human.Decision.HumanStepID != "human-gate" {
					t.Fatal("wrong human review", human)
				}
				humanFile := writeReview("human-review.json", human)
				ha := []string{"workflow", "builder-agent-parallel-human-decide", launch, humanFile, "--confirm-digest", human.Decision.ReviewDigest}
				wrongHuman := human
				wrongHuman.Answer += " tampered"
				badHA := append([]string{}, ha...)
				badHA[3] = writeReview("wrong-human.json", wrongHuman)
				invoke(false, false, badHA...)
				if !reflect.DeepEqual(joined, teamStatus()) {
					t.Fatal("wrong human proof changed state")
				}
				var final app.BuilderAgentParallelJoinViewV1
				read(invoke(true, false, ha...), &final)
				if final.Status != decision || final.Sequence != 3 || final.Roots != completed.Roots || final.Join == nil || *final.Join != *joined.Join || final.Decision == nil || final.Decision.Actor != "human" || !reflect.DeepEqual(final, teamStatus()) {
					t.Fatal("explicit decision not exact", final)
				}
				invoke(false, false, ha...)
				invoke(false, true, joinArgs...)
				if !reflect.DeepEqual(final, teamStatus()) {
					t.Fatal("replay changed final facts")
				}
			}
			// Rejected/stopped/unknown originals cannot export accepted material.
			if joinMode != "accept" {
				v := teamStatus()
				invoke(false, false, "workflow", "builder-agent-parallel-accepted-handoff", launch, "--decision-head", v.EventHash)
			}
			if len(follow) > 0 {
				if len(follow) != 1 || joinMode != "accept" {
					t.Fatal("invalid test-only continuation")
				}
				v := teamStatus()
				follow[0](b90TeamDecisionFixture{Workspace: workspace, State: state, Launch: launch, View: v, Invoke: invoke, Status: teamStatus})
				if !reflect.DeepEqual(v, teamStatus()) {
					t.Fatal("target activity changed source Team receipt")
				}
			}
			after := snapshot()
			if len(after) != len(before)+1 || after[len(after)-1] != "join:1" || !reflect.DeepEqual(after[:len(before)], before) || !reflect.DeepEqual(status(), completed) {
				t.Fatal("unexpected Join physical sends or changed original roots", after)
			}
			if _, e := svc.Run(ctx, app.RunOptions{Task: "forbidden generic Join identity takeover", Workspace: workspace, StateDir: state, Config: cfg, PreassignedRunID: jr.Claim.Claims[0].RunID}); e == nil {
				t.Fatal("generic joined ID takeover")
			}
			if !reflect.DeepEqual(after, snapshot()) {
				t.Fatal("generic Join takeover sent request")
			}
		}
	}
	for path, body := range map[string]string{b87APath: b87ABody, b87BPath: b87BBody} {
		raw, e := os.ReadFile(filepath.Join(workspace, path))
		if e != nil || string(raw) != body {
			t.Fatal("readonly root modified original file", e)
		}
	}
	rows, err := os.ReadDir(workspace)
	wantFiles := 2
	if joinMode == "accept" {
		wantFiles = 3
		raw, e := os.ReadFile(filepath.Join(workspace, "AGENTS.md"))
		if e != nil || string(raw) != "# Synthetic unrelated Join guidance\nDo not send this file to the Join model.\n" {
			t.Fatal("unrelated original guidance changed", e)
		}
	}
	if err != nil || len(rows) != wantFiles {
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
	wantRuns := 2
	if joinMode != "" {
		wantRuns = 3
	}
	if err != nil || len(runs) != wantRuns {
		t.Fatal("wrong exact original Runs; no extra downstream", runs, err)
	}
	t.Logf("physical overlap confirmed before release, interrupted=%v join=%s calls=%v; no unapproved downstream or real model", interrupted, joinMode, snapshot())
}
