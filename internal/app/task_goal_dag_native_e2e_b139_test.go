//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/provider/openaicompat"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const b139ProgramArg = "b139-fixed-go-check"
const b139EmptyKeyEnv = "B139_SYNTHETIC_NO_CREDENTIAL"

var b139Roles = []string{"A", "B", "C", "D"}

func b139Marker(role string, passed bool) string {
	suffix := "OLD"
	if passed {
		suffix = "NEW"
	}
	return "B139-" + role + "-" + suffix + "\n"
}
func b139KnownRole(role string) bool { return slices.Contains(b139Roles, role) }
func b139Model(role string) string   { return "b139-synthetic-local-" + role }
func b139SHA(body string) string     { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) }

// This fixed Go fixture does no networking or writes. Its expectation is
// independently derived from the original synthetic node directory, not a
// model-supplied script or target-side expected file.
func b139FixedCheck(dir string) error {
	role := strings.TrimPrefix(filepath.Base(dir), "node-")
	if !b139KnownRole(role) {
		return errors.New("B139 unknown synthetic node")
	}
	path := filepath.Join(dir, "marker.txt")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64 {
		return errors.New("B139 missing synthetic marker")
	}
	body, err := os.ReadFile(path)
	if err != nil || string(body) != b139Marker(role, true) {
		return fmt.Errorf("B139_EXPECTED_MARKER_%s_NOT_MET", role)
	}
	return nil
}

// The child binary is the already-built test executable, with a single
// fixed -test.run target. Normal package/race runs independently exercise
// both marker states; no skips or arbitrary host shell commands.
func TestB139FixedProgramFixture(t *testing.T) {
	if slices.Equal(flag.Args(), []string{b139ProgramArg}) {
		cwd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}
		if err = b139FixedCheck(cwd); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := filepath.Join(t.TempDir(), "node-A")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "marker.txt")
	if err := os.WriteFile(file, []byte(b139Marker("A", false)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := b139FixedCheck(dir); err == nil {
		t.Fatal("known RED not reproduced")
	}
	if err := os.WriteFile(file, []byte(b139Marker("A", true)), 0600); err != nil {
		t.Fatal(err)
	}
	if err := b139FixedCheck(dir); err != nil {
		t.Fatal(err)
	}
}

func b139Program(t *testing.T) []string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	exe, err = filepath.EvalSymlinks(exe)
	if err != nil {
		t.Fatal(err)
	}
	return []string{exe, "-test.run=^TestB139FixedProgramFixture$", "-test.count=1", "--", b139ProgramArg}
}

type b139ExecutablePin struct {
	path, sha string
	info      os.FileInfo
}

func b139PinExecutable(t *testing.T, path string) b139ExecutablePin {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
		t.Fatal("fixed test executable missing", err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		f.Close()
		t.Fatal("fixed executable identity drift", err)
	}
	h := sha256.New()
	_, err = io.Copy(h, f)
	if err = errors.Join(err, f.Close()); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, after) || info.Size() != after.Size() || !info.ModTime().Equal(after.ModTime()) {
		t.Fatal("fixed executable changed while hashing", err)
	}
	return b139ExecutablePin{path: path, sha: fmt.Sprintf("sha256:%x", h.Sum(nil)), info: info}
}
func (b b139ExecutablePin) verify(t *testing.T) {
	t.Helper()
	now := b139PinExecutable(t, b.path)
	if now.sha != b.sha || !os.SameFile(now.info, b.info) || now.info.Mode() != b.info.Mode() {
		t.Fatal("fixed Program executable substituted")
	}
}

func b139Physical(t *testing.T) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

type b139Wire struct {
	Model    string          `json:"model"`
	Messages []ports.Message `json:"messages"`
	Stream   bool            `json:"stream"`
	Tools    []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}
type b139RoleCalls struct {
	Harness, Probe, Worker, Review int
	Entered, Left                  time.Time
}
type b139TLSStats struct {
	Physical, Rejected, Constructed int
	Roles                           map[string]b139RoleCalls
}
type b139TLSFixture struct {
	server     *httptest.Server
	httpClient *http.Client
	mu         sync.Mutex
	stats      b139TLSStats
	entered    chan string
	release    chan struct{}
	once       sync.Once
	harness    bool
	enabled    atomic.Bool
}

func newB139TLSFixture(t *testing.T, harness bool) *b139TLSFixture {
	t.Helper()
	f := &b139TLSFixture{harness: harness, stats: b139TLSStats{Roles: map[string]b139RoleCalls{}}, entered: make(chan string, 2), release: make(chan struct{})}
	f.server = httptest.NewTLSServer(http.HandlerFunc(f.handle))
	client := f.server.Client()
	transport := client.Transport.(*http.Transport).Clone()
	transport.Proxy = nil
	exact := f.server.Listener.Addr().String()
	transport.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if addr != exact {
			return nil, errors.New("B139 non-fixture transport forbidden")
		}
		return (&net.Dialer{}).DialContext(ctx, network, addr)
	}
	f.httpClient = &http.Client{Transport: transport, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return errors.New("B139 redirect forbidden") }}
	t.Cleanup(func() { f.openBarrier(); transport.CloseIdleConnections(); f.server.Close() })
	return f
}
func (f *b139TLSFixture) openBarrier() { f.once.Do(func() { close(f.release) }) }
func (f *b139TLSFixture) snapshot() b139TLSStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.stats
	out.Roles = map[string]b139RoleCalls{}
	for k, v := range f.stats.Roles {
		out.Roles[k] = v
	}
	return out
}
func (f *b139TLSFixture) provider() ports.Provider {
	return openaicompat.Client{BaseURL: f.server.URL, HTTPClient: f.httpClient, DisableRetry: true, Requirements: openaicompat.Requirements{RequireUsage: true, AllowedStopReasons: []string{"stop", "tool_calls"}}}
}
func (f *b139TLSFixture) factory(cfg config.Config) (ports.Provider, error) {
	f.mu.Lock()
	f.stats.Constructed++
	f.mu.Unlock()
	if !f.enabled.Load() || cfg.Provider.BaseURL != f.server.URL || cfg.Provider.APIKeyEnv != b139EmptyKeyEnv || os.Getenv(b139EmptyKeyEnv) != "" || cfg.Provider.Protocol != config.ProtocolOpenAIChatCompletions {
		return nil, errors.New("B139 native dispatch not enabled for fixture")
	}
	role := strings.TrimPrefix(cfg.Provider.Model, "b139-synthetic-local-")
	if !b139KnownRole(role) {
		return nil, errors.New("B139 model not in fixture")
	}
	return f.provider(), nil
}
func (f *b139TLSFixture) reject(w http.ResponseWriter) {
	f.mu.Lock()
	f.stats.Rejected++
	f.mu.Unlock()
	http.Error(w, "B139 synthetic protocol refused", http.StatusBadRequest)
}
func b139Stream(w http.ResponseWriter, id, name string, args json.RawMessage, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	reason := "stop"
	var delta any = map[string]string{"content": text}
	if name != "" {
		reason = "tool_calls"
		delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]string{"name": name, "arguments": string(args)}}}}
	}
	payload, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"delta": delta}}})
	fmt.Fprintf(w, "data: %s\n\ndata: {\"choices\":[{\"delta\":{},\"finish_reason\":%q}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n", payload, reason)
	w.(http.Flusher).Flush()
}
func (f *b139TLSFixture) barrier(r *http.Request, role string) bool {
	if role != "A" && role != "B" {
		return true
	}
	f.mu.Lock()
	stats := f.stats.Roles[role]
	stats.Entered = time.Now()
	f.stats.Roles[role] = stats
	f.mu.Unlock()
	select {
	case f.entered <- role:
	case <-r.Context().Done():
		return false
	}
	select {
	case <-f.release:
	case <-r.Context().Done():
		return false
	}
	f.mu.Lock()
	stats = f.stats.Roles[role]
	stats.Left = time.Now()
	f.stats.Roles[role] = stats
	f.mu.Unlock()
	return true
}
func b139ReadReceipt(m ports.Message, id, expected string) bool {
	var result contract.ToolResult
	var body struct {
		Path, Content string
		Offset        int64
		TotalBytes    int64 `json:"total_bytes"`
	}
	return m.Role == "tool" && m.ToolCallID == id && json.Unmarshal([]byte(m.Content), &result) == nil && result.OK && result.Code == "ok" && !result.Truncated && result.Bytes == int64(len(expected)) && result.SHA256 == b139SHA(expected) && json.Unmarshal(result.Data, &body) == nil && body.Path == "marker.txt" && body.Content == expected && body.Offset == 0 && body.TotalBytes == int64(len(expected))
}
func b139PatchReceipt(m ports.Message, id, role string) bool {
	var result contract.ToolResult
	var body struct {
		Path   string
		Before string `json:"before_hash"`
		After  string `json:"after_hash"`
	}
	return m.Role == "tool" && m.ToolCallID == id && json.Unmarshal([]byte(m.Content), &result) == nil && result.OK && !result.Truncated && result.SHA256 == b139SHA(b139Marker(role, true)) && json.Unmarshal(result.Data, &body) == nil && body.Path == "marker.txt" && body.Before == b139SHA(b139Marker(role, false)) && body.After == b139SHA(b139Marker(role, true))
}
func (f *b139TLSFixture) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.stats.Physical++
	f.mu.Unlock()
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	var req b139Wire
	if err != nil || !net.ParseIP(host).IsLoopback() || r.TLS == nil || r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" || json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req) != nil || !req.Stream || len(req.Messages) == 0 {
		f.reject(w)
		return
	}
	role := strings.TrimPrefix(req.Model, "b139-synthetic-local-")
	if !b139KnownRole(role) {
		f.reject(w)
		return
	}
	names := []string{}
	for _, tool := range req.Tools {
		names = append(names, tool.Function.Name)
	}
	slices.Sort(names)
	last := req.Messages[len(req.Messages)-1]
	if f.harness {
		if role != "A" && role != "B" || len(names) != 0 || len(req.Messages) != 1 || last.Role != "user" || last.Content != "B139_HARNESS_"+role {
			f.reject(w)
			return
		}
		f.mu.Lock()
		stats := f.stats.Roles[role]
		stats.Harness++
		f.stats.Roles[role] = stats
		f.mu.Unlock()
		if stats.Harness != 1 || !f.barrier(r, role) {
			f.reject(w)
			return
		}
		b139Stream(w, "", "", nil, "synthetic barrier "+role)
		return
	}
	if !f.enabled.Load() {
		f.reject(w)
		return
	}
	// Real transport is armed only by a future dedicated test invocation, not
	// by fixture preparation or an arbitrary generic workflow route.
	stage := ""
	if slices.Equal(names, []string{"contract_probe"}) {
		stage = "probe"
	} else if slices.Equal(names, []string{"apply_patch", "list_files", "read_file", "search_text"}) {
		stage = "worker"
	} else if slices.Equal(names, []string{"list_files", "read_file", "search_text"}) {
		stage = "review"
	} else {
		f.reject(w)
		return
	}
	f.mu.Lock()
	stats := f.stats.Roles[role]
	ordinal := 0
	switch stage {
	case "probe":
		stats.Probe++
		ordinal = stats.Probe
	case "worker":
		stats.Worker++
		ordinal = stats.Worker
	case "review":
		stats.Review++
		ordinal = stats.Review
	}
	f.stats.Roles[role] = stats
	f.mu.Unlock()
	id := "b139-" + role + "-" + stage
	switch stage {
	case "probe":
		if ordinal == 1 && last.Role == "user" {
			b139Stream(w, id, "contract_probe", json.RawMessage(`{"value":7}`), "")
			return
		}
		if ordinal == 2 && last.Role == "tool" && last.ToolCallID == id && last.Content == providerProbeToolResult {
			b139Stream(w, "", "", nil, "ok")
			return
		}
	case "worker":
		hasGoal := false
		for _, m := range req.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "B139_NATIVE_DAG_"+role) {
				hasGoal = true
			}
		}
		if !hasGoal {
			break
		}
		switch ordinal {
		case 1:
			if last.Role != "user" || !f.barrier(r, role) {
				break
			}
			b139Stream(w, id+"-read", "read_file", json.RawMessage(`{"path":"marker.txt"}`), "")
			return
		case 2:
			if !b139ReadReceipt(last, id+"-read", b139Marker(role, false)) {
				break
			}
			args, _ := json.Marshal(map[string]any{"path": "marker.txt", "mode": "update", "expected_sha256": b139SHA(b139Marker(role, false)), "replacements": []map[string]string{{"old": strings.TrimSpace(b139Marker(role, false)), "new": strings.TrimSpace(b139Marker(role, true))}}})
			b139Stream(w, id+"-patch", "apply_patch", args, "")
			return
		case 3:
			if !b139PatchReceipt(last, id+"-patch", role) {
				break
			}
			b139Stream(w, "", "", nil, "synthetic marker updated")
			return
		}
	case "review":
		hasReview := false
		for _, m := range req.Messages {
			hasReview = hasReview || strings.Contains(m.Content, "冻结验证上下文")
		}
		if !hasReview {
			break
		}
		if ordinal == 1 && last.Role == "user" {
			b139Stream(w, id+"-read", "read_file", json.RawMessage(`{"path":"marker.txt"}`), "")
			return
		}
		if ordinal == 2 && b139ReadReceipt(last, id+"-read", b139Marker(role, true)) {
			b139Stream(w, "", "", nil, `{"findings":[]}`)
			return
		}
	}
	f.reject(w)
}

// Actual TLS barrier self-check. This is explicitly transport harness only,
// not a native DAG launch, Workflow, Run, or acceptance observation.
func TestB139TLSBarrierHarness(t *testing.T) {
	f := newB139TLSFixture(t, true)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	results := make(chan error, 2)
	for _, role := range []string{"A", "B"} {
		go func(role string) {
			seenText, seenDone, seenUsage := false, false, false
			err := f.provider().Stream(ctx, ports.ModelRequest{Model: b139Model(role), Messages: []ports.Message{{Role: "user", Content: "B139_HARNESS_" + role}}}, func(e ports.ModelEvent) error {
				switch e.Kind {
				case ports.TextDelta:
					seenText = seenText || e.Text == "synthetic barrier "+role
				case ports.Done:
					seenDone = true
				case ports.UsageEvent:
					seenUsage = e.Usage != nil
				}
				return nil
			})
			if err == nil && (!seenText || !seenDone || !seenUsage) {
				err = errors.New("B139 incomplete harness response")
			}
			results <- err
		}(role)
	}
	entered := map[string]bool{}
	for i := 0; i < 2; i++ {
		select {
		case role := <-f.entered:
			entered[role] = true
		case <-ctx.Done():
			t.Fatal("TLS harness overlap not established")
		}
	}
	during := f.snapshot()
	if !entered["A"] || !entered["B"] || during.Physical != 2 || !during.Roles["A"].Left.IsZero() || !during.Roles["B"].Left.IsZero() {
		t.Fatal("both original harness requests did not physically enter before release")
	}
	f.openBarrier()
	for i := 0; i < 2; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Fatal(err)
			}
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	after := f.snapshot()
	a, b := after.Roles["A"], after.Roles["B"]
	if after.Physical != 2 || after.Rejected != 0 || after.Constructed != 0 || a.Harness != 1 || b.Harness != 1 || a.Worker+b.Worker+a.Review+b.Review+a.Probe+b.Probe != 0 || !a.Entered.Before(b.Left) || !b.Entered.Before(a.Left) {
		t.Fatal("harness overlap or role accounting invalid")
	}
	t.Log("synthetic TLS transport harness: two overlapping physical requests; zero native DAG/model stage calls")
}

type b139NativeFixture struct {
	tls        *b139TLSFixture
	service    Service
	parent     TaskScope
	goal       Task
	items      [4]GoalDAGPreviewItemV1
	program    []string
	executable b139ExecutablePin
	preview    GoalDAGPreviewV1
	grant      goalDAGGrantRecordV1
}

func newB139NativeFixture(t *testing.T) b139NativeFixture {
	t.Helper()
	t.Setenv(b139EmptyKeyEnv, "")
	f := b139NativeFixture{tls: newB139TLSFixture(t, false), program: b139Program(t)}
	f.executable = b139PinExecutable(t, f.program[0])
	f.service = Service{NewProvider: f.tls.factory}
	makeScope := func(role string) TaskScope {
		dir := filepath.Join(b139Physical(t), "node-"+role)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		state := filepath.Join(b139Physical(t), "state-"+role)
		if err := os.Mkdir(state, 0700); err != nil {
			t.Fatal(err)
		}
		cfg := withTestProvider(config.Defaults())
		modelRole := role
		if !b139KnownRole(modelRole) {
			modelRole = "A"
		}
		cfg.Provider.BaseURL = f.tls.server.URL
		cfg.Provider.Model = b139Model(modelRole)
		cfg.Provider.APIKeyEnv = b139EmptyKeyEnv
		cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
		cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
		cfg.Budget.MaxWallTime = "2m"
		cfg.Verification.Commands = []config.VerificationCommand{{ID: "check-marker", Argv: append([]string(nil), f.program...), CWD: ".", Timeout: "5s", MaxOutputBytes: 4096}}
		if b139KnownRole(role) {
			if err := os.WriteFile(filepath.Join(dir, "marker.txt"), []byte(b139Marker(role, false)), 0600); err != nil {
				t.Fatal(err)
			}
			// Known RED executes only this fixed synthetic Go test binary with a
			// minimal environment and a fresh temporary HOME. No arbitrary shell.
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			cmd := exec.CommandContext(ctx, f.program[0], f.program[1:]...)
			cmd.Dir = dir
			cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=" + b139Physical(t), "TMPDIR=" + b139Physical(t)}
			result, err := cmd.CombinedOutput()
			cancel()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 1 || !bytes.Contains(result, []byte("B139_EXPECTED_MARKER_"+role+"_NOT_MET")) {
				t.Fatalf("fixed native synthetic RED not reproduced for %s: %v", role, err)
			}
			if body, err := os.ReadFile(filepath.Join(dir, "marker.txt")); err != nil || string(body) != b139Marker(role, false) {
				t.Fatal("known RED mutated fixture")
			}
		}
		return TaskScope{Workspace: dir, StateDir: state, Config: cfg}
	}
	f.parent = makeScope("parent")
	criteria := []contract.AcceptanceCriterion{}
	for _, role := range b139Roles {
		criteria = append(criteria, contract.AcceptanceCriterion{ID: "parent-" + role, Statement: "synthetic marker " + role + " independently verified", Required: true, Checks: []string{"check-marker"}})
	}
	var err error
	f.goal, err = f.service.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "B139 synthetic original DAG parent", Criteria: criteria})
	if err != nil {
		t.Fatal(err)
	}
	for i, role := range b139Roles {
		scope := makeScope(role)
		c := criteria[i]
		c.ID = "child-" + role
		row, err := f.service.CreateTask(t.Context(), scope, TaskDefinition{Goal: "B139_NATIVE_DAG_" + role, Criteria: []contract.AcceptanceCriterion{c}})
		if err != nil {
			t.Fatal(err)
		}
		plan, err := f.service.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, row.ID, 0, 5, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := f.service.SaveTaskPlanWithWorkerProfile(t.Context(), scope, row.ID, row.Revision, 0, plan.Digest, 5, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		f.items[i] = GoalDAGPreviewItemV1{Scope: scope, TaskID: row.ID, GoalCriterionID: criteria[i].ID, Plan: TaskPlanReviewAnchor{TaskRevision: row.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}}
	}
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID}
	f.items[3].DependsOn = []TaskID{f.items[1].TaskID}
	f.preview, err = f.service.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items[:], 2)
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	f.grant, err = f.service.recordGoalDAGGrantV1(t.Context(), f.parent, f.preview, f.items[:], goalDAGGrantDecisionV1{GraphDigest: f.preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("b", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	f.executable.verify(t)
	return f
}

type b139PreparedRoot struct {
	witness *goalDAGLiveWitnessV1
	row     Task
	coords  goalDAGFirstWorkerCoordinatesV1
	payload workflow.RunCreatedPayload
}

func (f b139NativeFixture) prepareRoot(t *testing.T, index int) b139PreparedRoot {
	t.Helper()
	item := f.items[index]
	claim, err := f.service.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, f.preview.Plan, f.grant.GrantDigest, item)
	if err != nil || claim.Witness == nil {
		t.Fatal("one-use root claim", err)
	}
	state, err := f.service.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, f.preview.Plan, item, claim.Witness)
	if err != nil || !state.Prepared || state.Task.ID != item.TaskID || state.Task.Revision != item.Plan.TaskRevision+1 || state.Task.SchemaVersion != task.GoalDAGClaimSchemaVersionV1 || state.Task.WorkflowBinding.Attached {
		t.Fatal("original prepared root", err)
	}
	ref := state.Task.WorkflowBinding.DefinitionArtifact
	raw, err := readArtifactContent(manifestArtifactRoot(item.Scope.StateDir, state.Task.WorkspaceHash), ref)
	if err != nil {
		t.Fatal(err)
	}
	coords := goalDAGFirstWorkerCoordinatesV1{RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session")}
	payload, err := goalDAGPreparedWorkflowPayloadV1(state.Task, raw, item.Scope.Config, claim.Witness, coords)
	if err != nil || payload.GoalDAGClaimIntent == nil || payload.GoalDAGClaimIntent.WorkerRunID != string(coords.RunID) || payload.GoalDAGClaimIntent.WorkerCreationEventID != coords.CreationEventID || payload.SessionID != coords.SessionID || payload.GoalDAGClaimIntent.ChildTaskID != string(item.TaskID) {
		t.Fatal("exact native first Worker coordinate matcher", err)
	}
	return b139PreparedRoot{witness: claim.Witness, row: state.Task, coords: coords, payload: payload}
}
func b139NoOriginalWorkflowOrRun(t *testing.T, item GoalDAGPreviewItemV1, hash, wfID string) {
	t.Helper()
	path := workflowDBPath(item.Scope.StateDir, hash)
	pin, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = workflowsqlite.ReadColdWorkflowChainV1(t.Context(), path, pin, hash, workflow.ID(wfID), nil); err != sql.ErrNoRows {
		t.Fatal("expected no original Workflow chain", err)
	}
	runPath := filepath.Join(item.Scope.StateDir, "workspaces", safeWorkspaceDir(hash), "runs.db")
	if _, err = os.Lstat(runPath); !os.IsNotExist(err) {
		t.Fatal("unexpected Run database at preparation boundary")
	}
}

// Current native integration boundary, not a simulated successful launch.
// Keeps original Task/claim/plan IDs for later dedicated attach and first-run tests.
func TestB139NativeDAGPreparedBoundary(t *testing.T) {
	f := newB139NativeFixture(t)
	a, b := f.prepareRoot(t, 0), f.prepareRoot(t, 1)
	if a.row.ID == b.row.ID || a.row.WorkspaceHash == b.row.WorkspaceHash || a.coords == b.coords || a.row.WorkflowBinding.WorkflowID == b.row.WorkflowBinding.WorkflowID || a.row.WorkflowBinding.GoalDAGClaim.GraphDigest != f.preview.Digest || b.row.WorkflowBinding.GoalDAGClaim.GrantDigest != f.grant.GrantDigest {
		t.Fatal("original root identities collapsed")
	}
	scopes := []TaskScope{f.parent}
	for _, item := range f.items {
		scopes = append(scopes, item.Scope)
	}
	for i, root := range []b139PreparedRoot{a, b} {
		b139NoOriginalWorkflowOrRun(t, f.items[i], root.row.WorkspaceHash, root.row.WorkflowBinding.WorkflowID)
		// Native public generic start must not create or dispatch the private claim.
		if _, err := f.service.StartTaskWorkflow(t.Context(), f.items[i].Scope, root.row.ID, TaskWorkflowOptions{Revision: root.row.Revision}); err == nil {
			t.Fatal("generic route bypassed prepared DAG")
		}
		// Generic start may have opened its existing task store; the original facts,
		// exact prepared binding and no Workflow/Run remain the required oracle.
		status, err := f.service.readGoalDAGRootPreparationV1(t.Context(), f.parent, f.preview.Plan, f.grant.GrantDigest, root.row.WorkflowBinding.GoalDAGClaim.ClaimDigest, f.items[i])
		if err != nil || !status.Prepared || !reflect.DeepEqual(status.Task, root.row) || root.witness.phase.Load() != goalDAGLivePreparedV1 {
			t.Fatal("original prepared state changed", err)
		}
		b139NoOriginalWorkflowOrRun(t, f.items[i], root.row.WorkspaceHash, root.row.WorkflowBinding.WorkflowID)
	}
	before := goalDAGSnapshotV1(t, scopes...)
	for i, root := range []b139PreparedRoot{a, b} {
		target := f.items[i+2]
		out, err := f.service.readGoalDAGDependencyGateV1(t.Context(), f.parent, f.preview.Plan, f.grant.GrantDigest, target, []goalDAGDependencySelectionV1{{Item: f.items[i], ClaimDigest: root.row.WorkflowBinding.GoalDAGClaim.ClaimDigest}})
		if err != nil || out.Ready || len(out.Blocked) != 1 || out.Blocked[0].Status != "prepared_without_human_acceptance" || out.Blocked[0].TaskID != root.row.ID {
			t.Fatal("unaccepted root unlocked dependent", err)
		}
		sc, hash, err := target.Scope.resolve()
		if err != nil {
			t.Fatal(err)
		}
		row, assignments, err := tasksqlite.ReadColdTask(t.Context(), sc.databasePath(hash), target.TaskID)
		if err != nil || len(assignments) != 0 || row.Revision != target.Plan.TaskRevision || row.WorkflowBinding != nil || row.Completion != nil {
			t.Fatal("dependent changed before acceptance", err)
		}
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, scopes...)) {
		t.Fatal("cold dependency observation wrote state")
	}
	for i, role := range b139Roles {
		body, err := os.ReadFile(filepath.Join(f.items[i].Scope.Workspace, "marker.txt"))
		if err != nil || string(body) != b139Marker(role, false) {
			t.Fatal("unexpected file effect", err)
		}
	}
	f.executable.verify(t)
	stats := f.tls.snapshot()
	if stats.Physical != 0 || stats.Constructed != 0 || stats.Rejected != 0 || len(stats.Roles) != 0 {
		t.Fatal("native provider used before dedicated launch", stats)
	}
	t.Log("four fixed Go fixture REDs; original A/B prepared claims and C/D blocked; zero native HTTP, Workflow or Run, no acceptance or dispatch")
}
