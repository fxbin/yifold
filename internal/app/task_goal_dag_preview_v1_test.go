//go:build darwin || linux

package app

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

type goalDAGPreviewFixtureV1 struct {
	svc    Service
	parent TaskScope
	goal   Task
	items  []GoalDAGPreviewItemV1
}

func goalDAGPreviewFixture(t *testing.T, n int) goalDAGPreviewFixtureV1 {
	t.Helper()
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://goal-dag-fixture.example.invalid/v1"
	cfg.Provider.Model = "offline-goal-dag-unused"
	cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
	cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	newScope := func() TaskScope {
		w, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		s, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return TaskScope{Workspace: w, StateDir: s, Config: cfg}
	}
	f := goalDAGPreviewFixtureV1{svc: Service{NewProvider: func(config.Config) (ports.Provider, error) {
		t.Error("preview must not construct Provider")
		return nil, errors.New("provider forbidden")
	}}, parent: newScope()}
	criteria := make([]contract.AcceptanceCriterion, n)
	for i := range criteria {
		criteria[i] = contract.AcceptanceCriterion{ID: fmt.Sprintf("criterion-%d", i), Statement: fmt.Sprintf("fixed synthetic verification %d", i), Required: true, Checks: []string{"check"}}
	}
	var err error
	f.goal, err = f.svc.CreateTask(t.Context(), f.parent, TaskDefinition{Goal: "Synthetic DAG parent", Criteria: criteria})
	if err != nil {
		t.Fatal(err)
	}
	for i, c := range criteria {
		scope := newScope()
		childCriterion := c
		childCriterion.ID = fmt.Sprintf("child-%d", i)
		child, err := f.svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: fmt.Sprintf("Synthetic child %d", i), Criteria: []contract.AcceptanceCriterion{childCriterion}})
		if err != nil {
			t.Fatal(err)
		}
		cap := uint64(i + 4)
		p, err := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, 0, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		saved, err := f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), scope, child.ID, child.Revision, 0, p.Digest, cap, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		f.items = append(f.items, GoalDAGPreviewItemV1{Scope: scope, TaskID: child.ID, GoalCriterionID: c.ID, Plan: TaskPlanReviewAnchor{TaskRevision: child.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}})
	}
	return f
}

func goalDAGSnapshotV1(t *testing.T, scopes ...TaskScope) map[string]string {
	t.Helper()
	result := make(map[string]string)
	for _, scope := range scopes {
		for _, root := range []string{scope.Workspace, scope.StateDir} {
			if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				info, err := d.Info()
				if err != nil {
					return err
				}
				result[path] = fmt.Sprintf("%s|%s", info.Mode(), info.ModTime())
				if !d.IsDir() {
					body, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					result[path] += fmt.Sprintf("|%x", sha256.Sum256(body))
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return result
}

func (f goalDAGPreviewFixtureV1) scopes() []TaskScope {
	r := []TaskScope{f.parent}
	for _, item := range f.items {
		r = append(r, item.Scope)
	}
	return r
}

func TestGoalDAGPreviewV1ReadOnlyDiamond(t *testing.T) {
	f := goalDAGPreviewFixture(t, 4)
	f.items[2].DependsOn = []TaskID{f.items[0].TaskID, f.items[1].TaskID}
	before := goalDAGSnapshotV1(t, f.scopes()...)
	p, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 3)
	if err != nil || !p.ReviewOnly || p.Plan.GoalID != f.goal.ID || p.Plan.TotalMaxModelRequests != 22 || len(p.Plan.Nodes) != 4 {
		t.Fatal(p, err)
	}
	for _, item := range f.items {
		i := slices.IndexFunc(p.Plan.Nodes, func(n GoalDAGNodeV1) bool { return n.TaskID == item.TaskID })
		if i < 0 {
			t.Fatal("original Task lost")
		}
		n := p.Plan.Nodes[i]
		if n.Plan != item.Plan || n.GoalCriterionID != item.GoalCriterionID || n.ChildCriterionID != strings.Replace(item.GoalCriterionID, "criterion", "child", 1) || n.Definition.Revision != item.Plan.DefinitionRevision || n.PhysicalScopeDigest == "" || n.StateScopeHash == "" || n.ConfigFingerprint != item.Scope.Config.Fingerprint() {
			t.Fatal(n)
		}
	}
	body, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range f.scopes() {
		if strings.Contains(string(body), s.Workspace) || strings.Contains(string(body), s.StateDir) {
			t.Fatal("absolute root leaked")
		}
	}
	reordered := slices.Clone(f.items)
	slices.Reverse(reordered)
	second, err := (Service{NewProvider: f.svc.NewProvider}).PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, reordered, 3)
	if err != nil || !reflect.DeepEqual(p, second) {
		t.Fatal("cold/reordered preview differs", err)
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("preview wrote local state")
	}
}

func TestGoalDAGPreviewV1RejectsGraphAndAliasing(t *testing.T) {
	f := goalDAGPreviewFixture(t, 3)
	before := goalDAGSnapshotV1(t, f.scopes()...)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(f.items[0].Scope.Workspace, alias); err != nil {
		t.Fatal(err)
	}
	for _, row := range []struct {
		name   string
		change func([]GoalDAGPreviewItemV1)
	}{
		{"cycle", func(v []GoalDAGPreviewItemV1) {
			v[0].DependsOn = []TaskID{v[1].TaskID}
			v[1].DependsOn = []TaskID{v[0].TaskID}
		}},
		{"missing dependency", func(v []GoalDAGPreviewItemV1) { v[0].DependsOn = []TaskID{f.goal.ID} }},
		{"same child", func(v []GoalDAGPreviewItemV1) { v[1].TaskID = v[0].TaskID }},
		{"same criterion", func(v []GoalDAGPreviewItemV1) { v[1].GoalCriterionID = v[0].GoalCriterionID }},
		{"wrong anchor", func(v []GoalDAGPreviewItemV1) { v[1].Plan.Digest = v[0].Plan.Digest }},
		{"state shared", func(v []GoalDAGPreviewItemV1) { v[1].Scope.StateDir = v[0].Scope.StateDir }},
		{"workspace shared", func(v []GoalDAGPreviewItemV1) { v[1].Scope.Workspace = v[0].Scope.Workspace }},
		{"parent root shared", func(v []GoalDAGPreviewItemV1) { v[1].Scope.StateDir = f.parent.Workspace }},
		{"symlink alias", func(v []GoalDAGPreviewItemV1) { v[1].Scope.Workspace = alias }},
		{"unmapped criterion", func(v []GoalDAGPreviewItemV1) { v[1].GoalCriterionID = "missing" }},
	} {
		t.Run(row.name, func(t *testing.T) {
			items := slices.Clone(f.items)
			row.change(items)
			got, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, items, 2)
			if err == nil || !reflect.DeepEqual(got, GoalDAGPreviewV1{}) {
				t.Fatal("invalid graph accepted", got, err)
			}
		})
	}
	if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items[:2], 2); err == nil {
		t.Fatal("uncovered required criterion accepted")
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("rejected preview wrote local state")
	}
}

func TestGoalDAGPreviewV1RejectsDriftAndBoundChild(t *testing.T) {
	t.Run("child task drift", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		i := f.items[0]
		if _, err := f.svc.PauseTask(t.Context(), i.Scope, i.TaskID, i.Plan.TaskRevision); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2); err == nil {
			t.Fatal("old revision accepted")
		}
	})
	t.Run("parent drift", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		if _, err := f.svc.PauseTask(t.Context(), f.parent, f.goal.ID, f.goal.Revision); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2); err == nil {
			t.Fatal("old parent accepted")
		}
	})
	t.Run("saved plan drift", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		i := f.items[0]
		p, err := f.svc.PreviewTaskPlanWithWorkerProfile(t.Context(), i.Scope, i.TaskID, i.Plan.DefinitionRevision, 9, WorkerCapabilityProfileFileEditOnly)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SaveTaskPlanWithWorkerProfile(t.Context(), i.Scope, i.TaskID, i.Plan.TaskRevision, i.Plan.DefinitionRevision, p.Digest, 9, WorkerCapabilityProfileFileEditOnly); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2); err == nil {
			t.Fatal("old saved plan accepted")
		}
	})
	t.Run("bound child", func(t *testing.T) {
		f := goalDAGPreviewFixture(t, 2)
		i := f.items[0]
		if _, err := f.svc.PrepareReviewedTaskWorkflow(t.Context(), i.Scope, i.TaskID, i.Plan, i.Scope.Config.Fingerprint()); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2); err == nil {
			t.Fatal("existing binding adopted")
		}
	})
}

func TestGoalDAGPreviewV1ColdResources(t *testing.T) {
	for _, name := range []string{"nonempty-wal", "internal-directory-symlink", "shared-db-hardlink", "nested-child-root", "missing-root"} {
		t.Run(name, func(t *testing.T) {
			f := goalDAGPreviewFixture(t, 2)
			a, b := f.items[0].Scope, f.items[1].Scope
			_, aHash, err := a.resolve()
			if err != nil {
				t.Fatal(err)
			}
			_, bHash, err := b.resolve()
			if err != nil {
				t.Fatal(err)
			}
			switch name {
			case "nonempty-wal":
				if err := os.WriteFile(workflowDBPath(a.StateDir, aHash)+"-wal", []byte("synthetic unsettled state"), 0600); err != nil {
					t.Fatal(err)
				}
			case "internal-directory-symlink":
				old := filepath.Dir(a.databasePath(aHash))
				moved := filepath.Join(t.TempDir(), "outside")
				if err := os.Rename(old, moved); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(moved, old); err != nil {
					t.Fatal(err)
				}
			case "shared-db-hardlink":
				// 测试目录中的原文件替换为另一个选定库的硬链接，不能借重复实体获得另一范围身份。
				if err := os.Remove(b.databasePath(bHash)); err != nil {
					t.Fatal(err)
				}
				if err := os.Link(a.databasePath(aHash), b.databasePath(bHash)); err != nil {
					t.Fatal(err)
				}
			case "nested-child-root":
				nested := filepath.Join(a.Workspace, "child")
				if err := os.Mkdir(nested, 0700); err != nil {
					t.Fatal(err)
				}
				f.items[1].Scope.Workspace = nested
			case "missing-root":
				missing := filepath.Join(t.TempDir(), "missing")
				f.items[1].Scope.StateDir = missing
				defer func() {
					if _, err := os.Stat(missing); !os.IsNotExist(err) {
						t.Fatal("preview initialized missing root")
					}
				}()
			}
			got, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
			if err == nil || !reflect.DeepEqual(got, GoalDAGPreviewV1{}) {
				t.Fatal("unsafe resources admitted", got, err)
			}
			if name == "shared-db-hardlink" {
				const want = "child 1 and child 2 resource scopes cannot be confirmed disjoint"
				if !errors.Is(err, ErrTaskConflict) || err.Error() != want {
					t.Fatalf("resource pair diagnosis lost: %v", err)
				}
			}
		})
	}
}

func TestGoalDAGPreviewV1ConfiguredCapacity(t *testing.T) {
	// 可配置并发上限独立于图节点数，而不是沿用旧顺序清单的 8 项限制。
	f := goalDAGPreviewFixture(t, 32)
	before := goalDAGSnapshotV1(t, f.scopes()...)
	p, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 16)
	if err != nil || !p.ReviewOnly || len(p.Plan.Nodes) != 32 || p.Plan.MaxParallel != 16 || p.Plan.TotalMaxModelRequests != 624 {
		t.Fatal("configured graph capacity", err)
	}
	if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 17); err == nil {
		t.Fatal("parallel cap ignored")
	}
	if _, err := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, append(slices.Clone(f.items), f.items[0]), 16); err == nil {
		t.Fatal("node cap ignored")
	}
	if !reflect.DeepEqual(before, goalDAGSnapshotV1(t, f.scopes()...)) {
		t.Fatal("large DAG wrote local state")
	}
}
