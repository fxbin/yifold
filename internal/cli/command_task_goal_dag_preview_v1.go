package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const (
	goalDAGPreviewActionV1       = "goal-dag-preview"
	goalDAGManifestVersionV1     = 1
	goalDAGManifestMaxBytesV1    = 128 << 10
	goalDAGManifestMaxParallelV1 = 16
	goalDAGManifestMaxRevisionV1 = uint64(1<<53 - 1)
)

type goalDAGManifestV1 struct {
	Version     int                     `json:"version"`
	MaxParallel int                     `json:"max_parallel"`
	Items       []goalDAGManifestItemV1 `json:"items"`
}

type goalDAGManifestItemV1 struct {
	Workspace       string                   `json:"workspace"`
	StateDir        string                   `json:"state_dir"`
	Config          string                   `json:"config"`
	TaskID          app.TaskID               `json:"task_id"`
	GoalCriterionID string                   `json:"goal_criterion_id"`
	Plan            app.TaskPlanReviewAnchor `json:"plan"`
	DependsOn       []app.TaskID             `json:"depends_on"`
}

func goalDAGAbsoluteV1(path string) bool {
	return filepath.IsAbs(path) && len(path) <= 4096 && utf8.ValidString(path) && strings.TrimSpace(path) == path && !strings.ContainsRune(path, 0)
}

func goalDAGManifestAnchorValidV1(a app.TaskPlanReviewAnchor) bool {
	return a.TaskRevision > 0 && a.TaskRevision <= goalDAGManifestMaxRevisionV1 && a.DefinitionRevision > 0 && a.DefinitionRevision <= goalDAGManifestMaxRevisionV1 && contract.ValidEvidenceDigest(a.Digest)
}

// 清单不采用未声明的配置、范围或依赖；规范化后一并核对精确 JSON 字段拼写。
func readGoalDAGManifestV1(path string) (goalDAGManifestV1, error) {
	invalid := errors.New("expected bounded version-1 goal DAG manifest with exact fields and explicit absolute scopes")
	raw, err := readBoundedCandidate(path, goalDAGManifestMaxBytesV1)
	if err != nil || !utf8.Valid(raw) {
		return goalDAGManifestV1{}, invalid
	}
	normalized, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return goalDAGManifestV1{}, invalid
	}
	decoder := json.NewDecoder(bytes.NewReader(normalized))
	decoder.DisallowUnknownFields()
	var m goalDAGManifestV1
	if err = decoder.Decode(&m); err != nil {
		return goalDAGManifestV1{}, invalid
	}
	exact, err := canonicaljson.Marshal(m)
	if err != nil || !bytes.Equal(exact, normalized) || m.Version != goalDAGManifestVersionV1 ||
		len(m.Items) < 2 || len(m.Items) > contract.MaxAcceptanceCriteria ||
		m.MaxParallel < 1 || m.MaxParallel > goalDAGManifestMaxParallelV1 || m.MaxParallel > len(m.Items) {
		return goalDAGManifestV1{}, invalid
	}
	for _, item := range m.Items {
		if !goalDAGAbsoluteV1(item.Workspace) || !goalDAGAbsoluteV1(item.StateDir) || !goalDAGAbsoluteV1(item.Config) ||
			!contract.ValidAcceptanceIdentifier(string(item.TaskID)) || !contract.ValidAcceptanceIdentifier(item.GoalCriterionID) || !goalDAGManifestAnchorValidV1(item.Plan) ||
			item.DependsOn == nil || len(item.DependsOn) >= len(m.Items) {
			return goalDAGManifestV1{}, invalid
		}
		for _, dep := range item.DependsOn {
			if !contract.ValidAcceptanceIdentifier(string(dep)) {
				return goalDAGManifestV1{}, invalid
			}
		}
	}
	return m, nil
}

// config.Load 复用用户已有配置格式，绝不搜索其它目录或预加载凭据。
// 环境覆盖会偏离清单的明确配置，因此拒绝含 env 来源的有效配置。
func loadGoalDAGScopeV1(workspace, state, configPath string) (app.TaskScope, error) {
	invalid := errors.New("explicit goal DAG configuration must be an existing regular file without ambient overrides")
	if !goalDAGAbsoluteV1(workspace) || !goalDAGAbsoluteV1(state) || !goalDAGAbsoluteV1(configPath) {
		return app.TaskScope{}, invalid
	}
	before, err := os.Lstat(configPath)
	if err != nil || !before.Mode().IsRegular() || before.Size() > 1<<20 {
		return app.TaskScope{}, invalid
	}
	cfg, err := config.Load(configPath, config.Overrides{})
	after, statErr := os.Lstat(configPath)
	if err != nil || statErr != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
		return app.TaskScope{}, invalid
	}
	for _, r := range cfg.Resolution {
		if r.Source == "env" {
			return app.TaskScope{}, invalid
		}
	}
	return app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, nil
}

// flag 默认接受重复旗标；只读审阅的显式选择必须无歧义。
func goalDAGUniqueScopeFlagsV1(args []string) bool {
	seen := map[string]bool{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			break
		}
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "workspace", "state-dir", "config", "task-revision", "json", "dependency-progress":
			if seen[name] {
				return false
			}
			seen[name] = true
			if name != "json" && name != "dependency-progress" && !inline {
				i++
			}
		}
	}
	return true
}

func (command Command) taskGoalDAGPreviewV1(ctx context.Context, args []string) int {
	const label = "task " + goalDAGPreviewActionV1
	flags := command.appFlags(label, "<goal-id> <manifest.json> --task-revision <n> --workspace <abs> --state-dir <abs> [--config <abs>] [--dependency-progress] --json")
	defaultUsage := flags.Usage
	flags.Usage = func() {
		defaultUsage()
		fmt.Fprintln(command.Stderr, "Manifest: version 1, max_parallel (1..16), items (2..32). Each item: workspace, state_dir, config (absolute paths), task_id, goal_criterion_id, plan {task_revision, definition_revision, digest}, depends_on (explicit array).")
		fmt.Fprintln(command.Stderr, "Review only: no Task creation, Provider, dispatch or acceptance.")
	}
	dependencyProgress := flags.Bool("dependency-progress", false, "show initial review-only dependency readiness; capacity and dispatch are not evaluated")
	var revision uint64
	flags.Func("task-revision", "exact current goal revision", func(v string) error {
		n, e := strconv.ParseUint(v, 10, 64)
		if e != nil || n == 0 || n > goalDAGManifestMaxRevisionV1 || strconv.FormatUint(n, 10) != v {
			return errors.New("expected canonical positive goal revision")
		}
		revision = n
		return nil
	})
	if !goalDAGUniqueScopeFlagsV1(args) || !flags.parse(args, 2) || revision == 0 || !flags.jsonOutput ||
		!goalDAGAbsoluteV1(flags.workspace) || !goalDAGAbsoluteV1(flags.stateDir) || !contract.ValidAcceptanceIdentifier(flags.Arg(0)) {
		fmt.Fprintln(command.Stderr, label+" requires exact revision and absolute parent scopes with --json")
		return ExitUsage
	}
	parentConfig := flags.configPath
	configSpecified := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "config" {
			configSpecified = true
		}
	})
	if !configSpecified {
		parentConfig = config.DefaultPath(flags.workspace)
	}
	if !goalDAGAbsoluteV1(parentConfig) {
		fmt.Fprintln(command.Stderr, label+" requires absolute configuration path")
		return ExitUsage
	}
	m, err := readGoalDAGManifestV1(flags.Arg(1))
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed:", err)
		return ExitUsage
	}
	if err = ctx.Err(); err != nil {
		return exitFor(err)
	}
	parent, err := loadGoalDAGScopeV1(flags.workspace, flags.stateDir, parentConfig)
	if err != nil {
		fmt.Fprintln(command.Stderr, label+" failed: invalid parent configuration")
		return ExitUsage
	}
	items := make([]app.GoalDAGPreviewItemV1, 0, len(m.Items))
	for i, item := range m.Items {
		if err = ctx.Err(); err != nil {
			return exitFor(err)
		}
		scope, err := loadGoalDAGScopeV1(item.Workspace, item.StateDir, item.Config)
		if err != nil {
			fmt.Fprintf(command.Stderr, "%s failed: child %d invalid configuration\n", label, i+1)
			return ExitUsage
		}
		items = append(items, app.GoalDAGPreviewItemV1{Scope: scope, TaskID: item.TaskID, GoalCriterionID: item.GoalCriterionID, Plan: item.Plan, DependsOn: item.DependsOn})
	}
	var review app.GoalDAGPreviewV1
	var output any
	if *dependencyProgress {
		var projected app.GoalDAGDependencyPreviewV1
		projected, err = command.Service.PreviewGoalDAGDependencyProgressV1(ctx, parent, app.TaskID(flags.Arg(0)), revision, items, m.MaxParallel)
		review, output = projected.Preview, projected
	} else {
		review, err = command.Service.PreviewGoalDAGV1(ctx, parent, app.TaskID(flags.Arg(0)), revision, items, m.MaxParallel)
		output = review
	}
	if err != nil {
		var resource *app.GoalDAGPreviewResourceErrorV1
		if errors.As(err, &resource) {
			fmt.Fprintln(command.Stderr, label+" failed:", resource.Error())
		} else {
			fmt.Fprintln(command.Stderr, label+" failed: pinned goal DAG review is unavailable or inconsistent")
		}
		return exitFor(err)
	}
	if !review.ReviewOnly || !contract.ValidEvidenceDigest(review.Digest) {
		fmt.Fprintln(command.Stderr, label+" failed: invalid review receipt")
		return ExitFailed
	}
	return command.writeJSONOutput(label, output)
}
