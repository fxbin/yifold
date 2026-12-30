//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const goalDAGCLIConfigV1 = `version: 2
provider:
  base_url: https://fixture.example.invalid/v1
  model: offline-dag-preview
policy:
  write: ask
  exec: ask
verification:
  commands:
    - id: check
      argv: ["/bin/true"]
      cwd: "."
      timeout: "5s"
      max_output_bytes: 1024
`

type goalDAGCLIFixtureV1 struct {
	svc      app.Service
	parent   app.TaskScope
	goal     app.Task
	items    []map[string]any
	scopes   []app.TaskScope
	manifest string
}

func goalDAGCLIFixture(t *testing.T) goalDAGCLIFixtureV1 {
	t.Helper()
	for _, name := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_MAX_TURNS", "AGENT_MAX_TOOL_CALLS", "AGENT_MAX_INPUT_TOKENS", "AGENT_MAX_OUTPUT_TOKENS", "AGENT_MAX_WALL_TIME", "AGENT_MAX_COST_USD"} {
		t.Setenv(name, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_STATE_HOME", "")
	makeScope := func() (app.TaskScope, string) {
		t.Helper()
		w, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		s, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		path := config.DefaultPath(w)
		if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path, []byte(goalDAGCLIConfigV1), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(path, config.Overrides{})
		if e != nil {
			t.Fatal(e)
		}
		return app.TaskScope{Workspace: w, StateDir: s, Config: cfg}, path
	}
	parent, _ := makeScope()
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Fatal("read-only preview constructed Provider")
		return nil, nil
	}}
	f := goalDAGCLIFixtureV1{svc: svc, parent: parent, scopes: []app.TaskScope{parent}}
	criteria := []contract.AcceptanceCriterion{
		{ID: "a", Statement: "synthetic first", Required: true, Checks: []string{"check"}},
		{ID: "b", Statement: "synthetic second", Required: true, Checks: []string{"check"}},
		{ID: "c", Statement: "synthetic third", Required: true, Checks: []string{"check"}},
	}
	var err error
	f.goal, err = svc.CreateTask(t.Context(), parent, app.TaskDefinition{Goal: "synthetic parent", Criteria: criteria})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range criteria {
		scope, path := makeScope()
		childC := c
		childC.ID = "child-" + c.ID
		child, e := svc.CreateTask(t.Context(), scope, app.TaskDefinition{Goal: "synthetic child " + c.ID, Criteria: []contract.AcceptanceCriterion{childC}})
		if e != nil {
			t.Fatal(e)
		}
		cap := uint64(i + 4)
		preview, e := svc.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, 0, cap, app.WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, child.Revision, 0, preview.Digest, cap, app.WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		deps := []string{}
		if i == 2 {
			deps = []string{f.items[0]["task_id"].(string), f.items[1]["task_id"].(string)}
		}
		f.items = append(f.items, map[string]any{"workspace": scope.Workspace, "state_dir": scope.StateDir, "config": path, "task_id": string(child.ID), "goal_criterion_id": c.ID, "plan": map[string]any{"task_revision": child.Revision, "definition_revision": saved.Revision, "digest": preview.Digest}, "depends_on": deps})
		f.scopes = append(f.scopes, scope)
	}
	f.manifest = filepath.Join(t.TempDir(), "manifest.json")
	f.write(t, map[string]any{"version": 1, "max_parallel": 2, "items": f.items})
	return f
}

func (f goalDAGCLIFixtureV1) write(t *testing.T, v any) {
	t.Helper()
	raw, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(f.manifest, raw, 0600); e != nil {
		t.Fatal(e)
	}
}

func (f goalDAGCLIFixtureV1) args(extra ...string) []string {
	a := []string{"task", "goal-dag-preview", string(f.goal.ID), f.manifest, "--task-revision", strconv.FormatUint(f.goal.Revision, 10), "--workspace", f.parent.Workspace, "--state-dir", f.parent.StateDir, "--json"}
	return append(a, extra...)
}

func (f goalDAGCLIFixtureV1) readSnapshot(t *testing.T) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, scope := range f.scopes {
		for _, root := range []string{scope.Workspace, scope.StateDir} {
			e := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				result[path] = fmt.Sprintf("%s|%s", info.Mode(), info.ModTime())
				if !d.IsDir() {
					raw, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					result[path] += fmt.Sprintf("|%x", sha256.Sum256(raw))
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
		}
	}
	return result
}

func TestGoalDAGPreviewCLIB118ExactReadOnlyRoute(t *testing.T) {
	f := goalDAGCLIFixture(t)
	before := f.readSnapshot(t)
	var stdout, stderr bytes.Buffer
	c := Command{Service: f.svc, Stdout: &stdout, Stderr: &stderr}
	code := c.Run(context.Background(), f.args())
	if code != ExitOK {
		t.Fatalf("goal DAG preview route exit %d: %s", code, stderr.String())
	}
	if stderr.Len() != 0 || bytes.Count(stdout.Bytes(), []byte{10}) != 1 {
		t.Fatalf("expected single quiet NDJSON: %q %q", stdout.String(), stderr.String())
	}
	var got app.GoalDAGPreviewV1
	if e := json.Unmarshal(stdout.Bytes(), &got); e != nil {
		t.Fatal(e)
	}
	if !got.ReviewOnly || !contract.ValidEvidenceDigest(got.Digest) || got.Plan.GoalID != f.goal.ID || got.Plan.GoalRevision != f.goal.Revision || got.Plan.MaxParallel != 2 || len(got.Plan.Nodes) != 3 || got.Plan.TotalMaxModelRequests != 15 {
		t.Fatalf("review shape mismatch: %+v", got)
	}
	for _, node := range got.Plan.Nodes {
		if !contract.ValidEvidenceDigest(node.ConfigFingerprint) || !contract.ValidEvidenceDigest(node.PhysicalScopeDigest) {
			t.Fatal("scope/config not pinned")
		}
	}
	for _, scope := range f.scopes {
		if strings.Contains(stdout.String(), scope.Workspace) || strings.Contains(stdout.String(), scope.StateDir) {
			t.Fatal("raw path leaked")
		}
	}
	if strings.Contains(stdout.String(), "offline-dag-preview") || strings.Contains(stdout.String(), "fixture.example.invalid") {
		t.Fatal("raw config leaked")
	}
	if !reflect.DeepEqual(before, f.readSnapshot(t)) {
		t.Fatal("preview changed state or project")
	}
	expected := append([]byte(nil), stdout.Bytes()...)
	stdout.Reset()
	stderr.Reset()
	code = c.Run(context.Background(), f.args("--config", config.DefaultPath(f.parent.Workspace)))
	if code != ExitOK || !bytes.Equal(expected, stdout.Bytes()) || stderr.Len() != 0 {
		t.Fatalf("explicit parent config differs: %d %q", code, stderr.String())
	}
}

func TestGoalDAGPreviewCLIB118StrictManifestAndNoMutation(t *testing.T) {
	f := goalDAGCLIFixture(t)
	original, e := os.ReadFile(f.manifest)
	if e != nil {
		t.Fatal(e)
	}
	base := string(original)
	pathRaw, e := json.Marshal(f.scopes[1].Workspace)
	if e != nil {
		t.Fatal(e)
	}
	malformed := map[string][]byte{
		"duplicate":            []byte(strings.Replace(base, `"version":1`, `"version":1,"version":1`, 1)),
		"nested-duplicate":     []byte(strings.Replace(base, `"task_revision":1`, `"task_revision":1,"task_revision":1`, 1)),
		"unknown-root":         []byte(strings.Replace(base, `"version":1`, `"version":1,"execute":true`, 1)),
		"unknown-child":        []byte(strings.Replace(base, `"goal_criterion_id":"a"`, `"goal_criterion_id":"a","grant":true`, 1)),
		"unknown-plan":         []byte(strings.Replace(base, `"definition_revision":1`, `"definition_revision":1,"run":true`, 1)),
		"alias":                []byte(strings.Replace(base, `"version":1`, `"Version":1`, 1)),
		"null-dependencies":    []byte(strings.Replace(base, `"depends_on":[]`, `"depends_on":null`, 1)),
		"omitted-dependencies": []byte(strings.Replace(base, `"depends_on":[],`, ``, 1)),
		"float":                []byte(strings.Replace(base, `"max_parallel":2`, `"max_parallel":2.0`, 1)),
		"wrong-version":        []byte(strings.Replace(base, `"version":1`, `"version":2`, 1)),
		"capacity":             []byte(strings.Replace(base, `"max_parallel":2`, `"max_parallel":17`, 1)),
		"zero-capacity":        []byte(strings.Replace(base, `"max_parallel":2`, `"max_parallel":0`, 1)),
		"too-many-parallel":    []byte(strings.Replace(base, `"max_parallel":2`, `"max_parallel":4`, 1)),
		"bad-revision":         []byte(strings.Replace(base, `"task_revision":1`, `"task_revision":0`, 1)),
		"overbound-revision":   []byte(strings.Replace(base, `"task_revision":1`, `"task_revision":9007199254740992`, 1)),
		"relative-workspace":   []byte(strings.Replace(base, string(pathRaw), `"relative"`, 1)),
		"relative-config":      []byte(strings.Replace(base, `"config":"`+f.items[0]["config"].(string)+`"`, `"config":"relative"`, 1)),
		"trailing":             append(append([]byte(nil), original...), []byte("{}")...),
		"invalid-utf8":         append(append([]byte(nil), original...), 0xff),
		"oversized":            bytes.Repeat([]byte(" "), goalDAGManifestMaxBytesV1+1),
	}
	before := f.readSnapshot(t)
	for name, raw := range malformed {
		t.Run(name, func(t *testing.T) {
			if bytes.Equal(raw, original) {
				t.Fatal("bad fixture not actually mutated")
			}
			if e = os.WriteFile(f.manifest, raw, 0600); e != nil {
				t.Fatal(e)
			}
			var out, stderr bytes.Buffer
			c := Command{Service: f.svc, Stdout: &out, Stderr: &stderr}
			if code := c.Run(context.Background(), f.args()); code != ExitUsage || out.Len() != 0 || stderr.Len() == 0 {
				t.Fatalf("bad manifest accepted: code=%d out=%q err=%q", code, out.String(), stderr.String())
			}
			if !reflect.DeepEqual(before, f.readSnapshot(t)) {
				t.Fatal("malformed manifest modified original state")
			}
		})
	}
	if e = os.WriteFile(f.manifest, original, 0600); e != nil {
		t.Fatal(e)
	}
	var out, stderr bytes.Buffer
	c := Command{Service: f.svc, Stdout: &out, Stderr: &stderr}
	for _, extra := range [][]string{{"--workspace", f.parent.Workspace}, {"--config", "relative"}, {"--state-dir", "relative"}, {"--task-revision", "1"}, {"--json=false"}, {"--unknown"}} {
		out.Reset()
		stderr.Reset()
		if code := c.Run(context.Background(), f.args(extra...)); code != ExitUsage || out.Len() != 0 {
			t.Fatalf("ambiguous scope accepted: %v %d", extra, code)
		}
	}
	out.Reset()
	stderr.Reset()
	noJSON := f.args()
	noJSON = noJSON[:len(noJSON)-1]
	if code := c.Run(context.Background(), noJSON); code != ExitUsage || out.Len() != 0 {
		t.Fatal("preview without explicit JSON unexpectedly accepted")
	}
	if !reflect.DeepEqual(before, f.readSnapshot(t)) {
		t.Fatal("invalid scope changed state")
	}
}

func TestGoalDAGPreviewCLIB118ExplicitConfigurationOnly(t *testing.T) {
	f := goalDAGCLIFixture(t)
	var out, stderr bytes.Buffer
	c := Command{Service: f.svc, Stdout: &out, Stderr: &stderr}
	run := func(args []string, want int) {
		t.Helper()
		out.Reset()
		stderr.Reset()
		code := c.Run(context.Background(), args)
		if code != want || out.Len() != 0 || stderr.Len() == 0 {
			t.Fatalf("unexpected config outcome: %d want %d out=%q err=%q", code, want, out.String(), stderr.String())
		}
		if strings.Contains(stderr.String(), "test-secret-environment-value") {
			t.Fatal("configuration value exposed")
		}
	}
	before := f.readSnapshot(t)
	t.Setenv("AGENT_MODEL", "test-secret-environment-value")
	run(f.args(), ExitUsage)
	t.Setenv("AGENT_MODEL", "")
	run(f.args("--config", filepath.Join(t.TempDir(), "missing.yaml")), ExitUsage)
	if !reflect.DeepEqual(before, f.readSnapshot(t)) {
		t.Fatal("invalid config changed state")
	}
	path, e := config.UserConfigPath()
	if e != nil {
		t.Fatal(e)
	}
	if e = os.MkdirAll(filepath.Dir(path), 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte(goalDAGCLIConfigV1), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(config.DefaultPath(f.parent.Workspace)); e != nil {
		t.Fatal(e)
	}
	afterRemoval := f.readSnapshot(t)
	run(f.args(), ExitUsage) // user default must not rescue absent parent config.
	if !reflect.DeepEqual(afterRemoval, f.readSnapshot(t)) {
		t.Fatal("missing config changed domain state")
	}
}

func TestGoalDAGPreviewCLIB118DependencyAndAnchorFailures(t *testing.T) {
	f := goalDAGCLIFixture(t)
	before := f.readSnapshot(t)
	var out, stderr bytes.Buffer
	c := Command{Service: f.svc, Stdout: &out, Stderr: &stderr}
	const generic = "task goal-dag-preview failed: pinned goal DAG review is unavailable or inconsistent\n"
	run := func(want string) {
		t.Helper()
		out.Reset()
		stderr.Reset()
		f.write(t, map[string]any{"version": 1, "max_parallel": 2, "items": f.items})
		if code := c.Run(context.Background(), f.args()); code != ExitFailed || out.Len() != 0 || stderr.String() != want {
			t.Fatalf("invalid dependency/anchor diagnosis mismatch: %d %q %q", code, out.String(), stderr.String())
		}
		if !reflect.DeepEqual(before, f.readSnapshot(t)) {
			t.Fatal("rejected DAG changed state")
		}
	}
	deps := f.items[0]["depends_on"]
	f.items[0]["depends_on"] = []string{f.items[2]["task_id"].(string)} // cycle A→C→A
	run(generic)
	f.items[0]["depends_on"] = []string{"task_missing"}
	run(generic)
	f.items[0]["depends_on"] = deps
	anchor := f.items[1]["plan"].(map[string]any)
	digest := anchor["digest"]
	anchor["digest"] = "sha256:" + strings.Repeat("a", 64)
	run(generic)
	anchor["digest"] = digest
	original := f.items[1]["workspace"]
	f.items[1]["workspace"] = f.items[0]["workspace"]
	run("task goal-dag-preview failed: child 2 resource scope unavailable or inconsistent\n")
	f.items[1]["workspace"] = original
}

func TestGoalDAGPreviewCLIB118ManifestCapacity(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "manifest.json")
	plan := app.TaskPlanReviewAnchor{TaskRevision: 1, DefinitionRevision: 1, Digest: "sha256:" + strings.Repeat("b", 64)}
	m := goalDAGManifestV1{Version: 1, MaxParallel: 16}
	for i := 0; i < contract.MaxAcceptanceCriteria; i++ {
		path := filepath.Join(root, strconv.Itoa(i))
		m.Items = append(m.Items, goalDAGManifestItemV1{Workspace: filepath.Join(path, "workspace"), StateDir: filepath.Join(path, "state"), Config: filepath.Join(path, "config.yaml"), TaskID: app.TaskID(fmt.Sprintf("task_synthetic_%d", i)), GoalCriterionID: fmt.Sprintf("criterion-%d", i), Plan: plan, DependsOn: []app.TaskID{}})
	}
	write := func(v goalDAGManifestV1) {
		t.Helper()
		raw, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(target, raw, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(m)
	read, e := readGoalDAGManifestV1(target)
	if e != nil || len(read.Items) != 32 || read.MaxParallel != 16 {
		t.Fatalf("maximum valid declaration rejected: %v", e)
	}
	tooMany := m
	tooMany.Items = append(append([]goalDAGManifestItemV1{}, m.Items...), m.Items[0])
	write(tooMany)
	if _, e = readGoalDAGManifestV1(target); e == nil {
		t.Fatal("33 items accepted")
	}
	m.MaxParallel = 17
	write(m)
	if _, e = readGoalDAGManifestV1(target); e == nil {
		t.Fatal("17 parallel accepted")
	}
}
