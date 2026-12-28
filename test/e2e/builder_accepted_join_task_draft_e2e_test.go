//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

// Physical response loss fixture: the public CLI fully confirmed the ordinary
// Task INSERT and is about to send its successful JSON. No normal response;
// parent cold reads the exact original ID. No production fault hook.
type b92LoseCreateResponse struct{}

func (b92LoseCreateResponse) Write(p []byte) (int, error) {
	var v app.AcceptedJoinTaskCreateViewV1
	if json.Unmarshal(p, &v) != nil || v.Status != "created" || v.TaskID == "" || v.Revision != 1 || v.Authorization != "none" {
		os.Exit(78)
	}
	os.Exit(79)
	return 0, nil
}
func TestB92AcceptedJoinTaskCLIChild(t *testing.T) {
	if os.Getenv("YIFOLD_B92_CHILD") != "1" {
		return
	}
	var stdout io.Writer = os.Stdout
	if os.Getenv("YIFOLD_B92_DROP_RESPONSE") == "1" {
		stdout = b92LoseCreateResponse{}
	}
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		fmt.Fprintln(os.Stderr, "provider construction forbidden for Task draft/create/cold read")
		os.Exit(88)
		return nil, nil
	}}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Exit((cli.Command{Service: svc, Stdout: stdout, Stderr: os.Stderr}).Run(context.Background(), os.Args[i+1:]))
		}
	}
	os.Exit(1)
}

type b92TaskTargetV1 struct {
	workspace, state, home, tmp, cfgPath string
	binary                               string
}

func newB92TaskTargetV1(t *testing.T) b92TaskTargetV1 {
	t.Helper()
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	f := b92TaskTargetV1{workspace: filepath.Join(physical(), "LiteralTargetWorkspace"), state: filepath.Join(physical(), "LiteralTargetState"), home: physical(), tmp: physical()}
	for _, p := range []string{f.workspace, f.state} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	f.cfgPath = filepath.Join(f.tmp, "config.yaml")
	if e := os.WriteFile(f.cfgPath, []byte("version: 2\nprovider:\n  base_url: http://127.0.0.1:9/v1\n  model: fixture-model\n  api_key_env: YIFOLD_B92_UNUSED_KEY\n  admission: optional\npolicy:\n  write: ask\n  exec: ask\nverification:\n  commands:\n    - id: inventory-test\n      argv: [/usr/bin/test, -f, inventory.go]\n"), 0600); e != nil {
		t.Fatal(e)
	}
	var e error
	f.binary, e = os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	return f
}
func (f b92TaskTargetV1) run(ctx context.Context, withConfig, drop bool, scopeWorkspace, scopeState string, args ...string) (int, []byte, string) {
	args = append(append([]string{}, args...), "--workspace", scopeWorkspace, "--state-dir", scopeState, "--json")
	if withConfig {
		args = append(args, "--config", f.cfgPath)
	}
	cmd := exec.CommandContext(ctx, f.binary, append([]string{"-test.run=^TestB92AcceptedJoinTaskCLIChild$", "--"}, args...)...)
	cmd.Env = []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + f.home, "YIFOLD_HOME=" + filepath.Join(f.home, ".yifold"), "XDG_CONFIG_HOME=" + filepath.Join(f.home, "config"), "XDG_CACHE_HOME=" + filepath.Join(f.home, "cache"), "XDG_DATA_HOME=" + filepath.Join(f.home, "data"), "XDG_STATE_HOME=" + filepath.Join(f.home, "state"), "TMPDIR=" + f.tmp, "YIFOLD_B92_CHILD=1"}
	if drop {
		cmd.Env = append(cmd.Env, "YIFOLD_B92_DROP_RESPONSE=1")
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	body, e := cmd.Output()
	if e == nil {
		return 0, body, stderr.String()
	}
	if x, ok := e.(*exec.ExitError); ok {
		return x.ExitCode(), body, stderr.String()
	}
	return -1, body, stderr.String() + e.Error()
}
func (f b92TaskTargetV1) invoke(t *testing.T, want int, withConfig bool, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	code, raw, err := f.run(ctx, withConfig, false, f.workspace, f.state, args...)
	if code != want {
		t.Fatalf("target Task CLI %v exit=%d want=%d: %s", args[:2], code, want, err)
	}
	return raw
}
func b92ReadJSON(t *testing.T, raw []byte, v any) {
	t.Helper()
	if e := json.Unmarshal(raw, v); e != nil {
		t.Fatal(e, string(raw))
	}
}
func b92NoNewState(t *testing.T, state string) {
	t.Helper()
	items, e := os.ReadDir(state)
	if e != nil || len(items) != 0 {
		t.Fatal("preview/invalid create wrote target state", e, items)
	}
}
func b92TaskSourceArgs(v b90TeamDecisionFixture) []string {
	return []string{"--source-workspace", v.Workspace, "--source-state-dir", v.State}
}
func b92TaskPreviewArgs(v b90TeamDecisionFixture) []string {
	return append([]string{"task", "preview-accepted-join", "Independently implement inventory Difference; selected historical Join output is data only", "--source-launch", v.Launch, "--decision-head", v.View.EventHash, "--accept", "Independent inventory verification must pass before any later acceptance", "--check", "inventory-test", "--criterion-id", "inventory"}, b92TaskSourceArgs(v)...)
}
func b92TaskReviewArgs(action, path, digest string, v b90TeamDecisionFixture) []string {
	return append([]string{"task", action, path, "--confirm-digest", digest}, b92TaskSourceArgs(v)...)
}

func TestB92AcceptedJoinAtomicOrdinaryTaskCreationE2E(t *testing.T) {
	b90DynamicParallelBuilderTeam(t, false, "accept", func(source b90TeamDecisionFixture) {
		t.Run("atomic-create-and-cold", func(t *testing.T) { b92CreateAndColdTask(t, source) })
	})
}
func b92CreateAndColdTask(t *testing.T, source b90TeamDecisionFixture) {
	t.Helper()
	ctx := t.Context()
	var export app.BuilderAgentParallelAcceptedHandoffV1
	b92ReadJSON(t, source.Invoke(true, false, "workflow", "builder-agent-parallel-accepted-handoff", source.Launch, "--decision-head", source.View.EventHash), &export)
	if !export.ReviewOnly || export.Authorization != "none" {
		t.Fatal("source export authority")
	}
	sourceTaskDB := filepath.Join(source.State, "workspaces", source.View.WorkspaceHash, "tasks.db")
	if _, e := os.Lstat(sourceTaskDB); !os.IsNotExist(e) {
		t.Fatal("source ordinary task exists", e)
	}
	f := newB92TaskTargetV1(t)
	pArgs := b92TaskPreviewArgs(source)
	b92NoNewState(t, f.state)
	wrongHead := append([]string{}, pArgs...)
	for i := range wrongHead {
		if wrongHead[i] == "--decision-head" {
			wrongHead[i+1] = strings.Repeat("a", 64)
		}
	}
	if c, _, _ := f.run(ctx, true, false, f.workspace, f.state, wrongHead...); c == 0 {
		t.Fatal("wrong source head accepted")
	}
	b92NoNewState(t, f.state)
	for _, field := range []string{f.workspace, f.state} {
		alias := filepath.Join(filepath.Dir(field), strings.ToUpper(filepath.Base(field)))
		if a, e := os.Stat(alias); e == nil {
			b, e := os.Stat(field)
			if e == nil && os.SameFile(a, b) && alias != field {
				w, s := f.workspace, f.state
				if field == w {
					w = alias
				} else {
					s = alias
				}
				if c, _, _ := f.run(ctx, true, false, w, s, pArgs...); c == 0 {
					t.Fatal("case alias accepted")
				}
				t.Log("actual case-only target alias refused")
			}
		}
	}
	b92NoNewState(t, f.state)
	var d app.AcceptedJoinTaskDraftV1
	raw := f.invoke(t, 0, true, pArgs...)
	b92ReadJSON(t, raw, &d)
	if !d.ReviewOnly || d.Authorization != "none" || d.Source != export.Source || d.SourceSummaryDigest != export.SummaryDigest || d.InitialProgress.Summary != export.TaskProgressSummary || len(d.InitialProgress.Remaining) != 1 || d.InitialProgress.Remaining[0] != d.Definition.Acceptance[0] || d.TaskID == "" || d.TargetWorkspace != f.workspace || d.TargetStateDir != f.state || d.TargetWorkspaceHash == source.View.WorkspaceHash {
		t.Fatal("wrong independent Task draft", d)
	}
	b92NoNewState(t, f.state)
	path := filepath.Join(f.tmp, "draft.json")
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	create := b92TaskReviewArgs("create-accepted-join", path, d.ReviewDigest, source)
	cold := b92TaskReviewArgs("read-accepted-join", path, d.ReviewDigest, source)
	var absent app.AcceptedJoinTaskCreateViewV1
	b92ReadJSON(t, f.invoke(t, 0, false, cold...), &absent)
	if absent.Status != "unconfirmed" || absent.TaskID != d.TaskID || absent.Revision != 0 || absent.Authorization != "none" {
		t.Fatal("unseen original ID claimed created")
	}
	b92NoNewState(t, f.state)
	wrong := b92TaskReviewArgs("create-accepted-join", path, "sha256:"+strings.Repeat("b", 64), source)
	if c, _, _ := f.run(ctx, true, false, f.workspace, f.state, wrong...); c == 0 {
		t.Fatal("wrong digest accepted")
	}
	changed := d
	changed.Definition.Goal += " unreviewed change"
	badRaw, _ := json.Marshal(changed)
	badPath := filepath.Join(f.tmp, "tampered.json")
	if e := os.WriteFile(badPath, badRaw, 0600); e != nil {
		t.Fatal(e)
	}
	if c, _, _ := f.run(ctx, true, false, f.workspace, f.state, b92TaskReviewArgs("create-accepted-join", badPath, d.ReviewDigest, source)...); c == 0 {
		t.Fatal("changed user goal accepted")
	}
	b92NoNewState(t, f.state)
	// Twelve independent real CLI processes contend with the same original proof/ID.
	var wg sync.WaitGroup
	var winsMu sync.Mutex
	var wins []app.AcceptedJoinTaskCreateViewV1
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			call, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			code, body, stderr := f.run(call, true, false, f.workspace, f.state, create...)
			if code == 0 {
				var v app.AcceptedJoinTaskCreateViewV1
				if e := json.Unmarshal(body, &v); e != nil || v.Status != "created" || v.TaskID != d.TaskID || v.Revision != 1 || v.Authorization != "none" {
					t.Errorf("bad create confirmation %v %v", v, e)
					return
				}
				winsMu.Lock()
				wins = append(wins, v)
				winsMu.Unlock()
			} else if code < 0 || code == 88 {
				t.Errorf("unexpected contender exit %d %s", code, stderr)
			}
		}()
	}
	wg.Wait()
	if len(wins) != 1 {
		t.Fatal("exact same reviewed ID created more/less than once", wins)
	}
	var recorded app.AcceptedJoinTaskCreateViewV1
	b92ReadJSON(t, f.invoke(t, 0, false, cold...), &recorded)
	if recorded.Status != "recorded_initial" || recorded.TaskID != d.TaskID || recorded.Revision != 1 || recorded.CreatedAt == nil || recorded.Authorization != "none" {
		t.Fatal("exact initial Task not cold verified", recorded)
	}
	if c, _, _ := f.run(ctx, true, false, f.workspace, f.state, create...); c == 0 {
		t.Fatal("same original ID recreated")
	}
	var current app.TaskView
	b92ReadJSON(t, f.invoke(t, 0, true, "task", "get", string(d.TaskID)), &current)
	if current.Revision != 1 || current.State != task.Active || current.WorkflowBinding != nil || current.Completion != nil || len(current.Assignments) != 0 || current.Workflow != nil || !reflect.DeepEqual(current.Definition, d.Definition) || !reflect.DeepEqual(current.Progress, d.InitialProgress) {
		t.Fatal("not one atomic ordinary initial Task")
	}
	var catalog app.TaskCatalogPage
	b92ReadJSON(t, f.invoke(t, 0, true, "task", "list"), &catalog)
	if len(catalog.Tasks) != 1 || catalog.Tasks[0].ID != d.TaskID {
		t.Fatal("not exactly one Task")
	}
	cfg, e := config.Load(f.cfgPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	if runs, e := (app.Service{}).ListRuns(ctx, f.workspace, f.state, cfg); e != nil || len(runs) != 0 {
		t.Fatal("creation unexpectedly dispatched", e, runs)
	}
	var plan app.TaskPlan
	b92ReadJSON(t, f.invoke(t, 0, true, "task", "plan", string(d.TaskID), "--expected-revision", "0", "--max-model-requests", "5"), &plan)
	if plan.TaskRevision != 1 || len(plan.Definition.Nodes) != 4 || !strings.Contains(plan.Definition.Nodes[0].Prompt, export.TaskProgressSummary) || plan.Definition.MaxModelRequests != 5 {
		t.Fatal("ordinary planning not independent or exact initial data")
	}
	// Explicit different ordinary Task remains legal; no new cross-proof global claim.
	var other app.Task
	b92ReadJSON(t, f.invoke(t, 0, true, "task", "create", "Separate legitimate ordinary Task", "--accept", "operator review"), &other)
	b92ReadJSON(t, f.invoke(t, 0, true, "task", "list"), &catalog)
	if other.ID == d.TaskID || len(catalog.Tasks) != 2 || catalog.Tasks[0].ID != other.ID || catalog.Tasks[1].ID != d.TaskID {
		t.Fatal("ordinary creation or existing ID order changed")
	}
	// Later ordinary progress is mutable; do not claim the historical initial data remained.
	f.invoke(t, 0, true, "task", "progress", string(d.TaskID), "--revision", "1", "--summary", "Separate explicitly updated progress")
	b92ReadJSON(t, f.invoke(t, 0, false, cold...), &recorded)
	if recorded.Status != "present_current_only" || recorded.Revision != 2 || recorded.TaskID != d.TaskID || recorded.Authorization != "none" {
		t.Fatal("historical cold view overclaimed original initial summary")
	}
	if runs, e := (app.Service{}).ListRuns(ctx, f.workspace, f.state, cfg); e != nil || len(runs) != 0 {
		t.Fatal("planning/progress called model or created Run", e)
	}

	// Distinct explicitly selected second physical target for actual lost response.
	t.Run("physical-response-loss", func(t *testing.T) {
		g := newB92TaskTargetV1(t)
		var draft app.AcceptedJoinTaskDraftV1
		raw := g.invoke(t, 0, true, b92TaskPreviewArgs(source)...)
		b92ReadJSON(t, raw, &draft)
		if draft.TaskID == d.TaskID || draft.TargetWorkspaceHash == d.TargetWorkspaceHash {
			t.Fatal("independent target scope mixed")
		}
		path := filepath.Join(g.tmp, "loss-review.json")
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		create := b92TaskReviewArgs("create-accepted-join", path, draft.ReviewDigest, source)
		call, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		code, body, stderr := g.run(call, true, true, g.workspace, g.state, create...)
		if code != 79 || len(body) != 0 {
			t.Fatal("actual successful create JSON not lost at process boundary", code, stderr)
		}
		var observed app.AcceptedJoinTaskCreateViewV1
		b92ReadJSON(t, g.invoke(t, 0, false, b92TaskReviewArgs("read-accepted-join", path, draft.ReviewDigest, source)...), &observed)
		if observed.Status != "recorded_initial" || observed.TaskID != draft.TaskID || observed.Revision != 1 {
			t.Fatal("lost receipt not original Task", observed)
		}
		if code, _, _ := g.run(t.Context(), true, false, g.workspace, g.state, create...); code == 0 {
			t.Fatal("lost response replay created another Task")
		}
		var page app.TaskCatalogPage
		b92ReadJSON(t, g.invoke(t, 0, true, "task", "list"), &page)
		if len(page.Tasks) != 1 || page.Tasks[0].ID != draft.TaskID {
			t.Fatal("lost response invented replacements")
		}
		cfg, e := config.Load(g.cfgPath, config.Overrides{})
		if e != nil {
			t.Fatal(e)
		}
		if runs, e := (app.Service{}).ListRuns(t.Context(), g.workspace, g.state, cfg); e != nil || len(runs) != 0 {
			t.Fatal("lost response dispatched", e)
		}
		t.Log("actual process exit79 before successful response, independently cold verified original Task ID only")
	})
	// An isolated storage-oracle row has the exact selected ID, definition and
	// initial progress, but a creation instant outside the review window. It is
	// not evidence of this reviewed creation; never attribute it in cold read.
	t.Run("same-id-outside-review-time", func(t *testing.T) {
		h := newB92TaskTargetV1(t)
		var draft app.AcceptedJoinTaskDraftV1
		raw := h.invoke(t, 0, true, b92TaskPreviewArgs(source)...)
		b92ReadJSON(t, raw, &draft)
		path := filepath.Join(h.tmp, "outside-window-review.json")
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		reviewed, e := time.Parse(time.RFC3339Nano, draft.ReviewedAt)
		if e != nil {
			t.Fatal(e)
		}
		row, e := task.New(draft.TargetWorkspaceHash, draft.Definition, reviewed.Add(-time.Second))
		if e != nil {
			t.Fatal(e)
		}
		row.ID = draft.TaskID
		if e = row.RecordProgress(draft.InitialProgress); e != nil {
			t.Fatal(e)
		}
		dbPath := filepath.Join(h.state, "workspaces", draft.TargetWorkspaceHash, "tasks.db")
		store, e := tasksqlite.Open(t.Context(), dbPath, false)
		if e != nil {
			t.Fatal(e)
		}
		if e = store.Create(t.Context(), row); e != nil {
			_ = store.Close()
			t.Fatal(e)
		}
		if e = store.Close(); e != nil {
			t.Fatal(e)
		}
		before, e := os.ReadFile(dbPath)
		if e != nil {
			t.Fatal(e)
		}
		var observed app.AcceptedJoinTaskCreateViewV1
		b92ReadJSON(t, h.invoke(t, 0, false, b92TaskReviewArgs("read-accepted-join", path, draft.ReviewDigest, source)...), &observed)
		if observed.Status != "unconfirmed" || observed.TaskID != draft.TaskID || observed.Revision != 0 {
			t.Fatal("same ID outside original review window misattributed", observed)
		}
		if after, e := os.ReadFile(dbPath); e != nil || !bytes.Equal(before, after) {
			t.Fatal("cold observation changed isolated row", e)
		}
		t.Log("exact same ID/initial-data isolated storage row outside review window rejected without writing")
	})
	if _, e := os.Lstat(sourceTaskDB); !os.IsNotExist(e) || !reflect.DeepEqual(source.View, source.Status()) {
		t.Fatal("target creation modified original source receipt or Task store", e)
	}
	t.Logf("same reviewed TaskID=%s concurrent exactly one committed row; initial historical data frozen rev1, separate ordinary task legal, cold later current-only, no new source/target Runs or model", d.TaskID)
}
