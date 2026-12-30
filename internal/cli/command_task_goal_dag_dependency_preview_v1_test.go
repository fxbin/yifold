//go:build darwin || linux

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// 本地线协议见证只引用旧公开 DTO，故在旧源码上也能编译并先核验原始图事实。
type goalDAGDependencyPreviewWireB419 struct {
	ReviewOnly         bool                 `json:"review_only"`
	Basis              string               `json:"basis"`
	ReadinessScope     string               `json:"readiness_scope"`
	Capacity           string               `json:"capacity"`
	DispatchAuthorized bool                 `json:"dispatch_authorized"`
	Preview            app.GoalDAGPreviewV1 `json:"preview"`
	Progress           struct {
		GraphDigest       string `json:"graph_digest"`
		MaxParallel       int    `json:"max_parallel"`
		ReviewOnly        bool   `json:"review_only"`
		AllListedAccepted bool   `json:"all_listed_accepted"`
		Items             []struct {
			TaskID          app.TaskID   `json:"task_id"`
			GoalCriterionID string       `json:"goal_criterion_id"`
			Status          string       `json:"status"`
			ObservedStatus  string       `json:"observed_status"`
			BlockedBy       []app.TaskID `json:"blocked_by"`
		} `json:"items"`
	} `json:"progress"`
}

func TestGoalDAGDependencyPreviewCLIB419RealGraphAndReadOnlyMode(t *testing.T) {
	f := goalDAGCLIFixture(t)
	a, b, c := f.items[0]["task_id"].(string), f.items[1]["task_id"].(string), f.items[2]["task_id"].(string)
	f.items[2]["depends_on"] = []string{a}
	f.write(t, map[string]any{"version": 1, "max_parallel": 1, "items": f.items})
	before := f.readSnapshot(t)
	run := func(args []string) (int, []byte, string) {
		var stdout, stderr bytes.Buffer
		cmd := Command{Service: f.svc, Stdout: &stdout, Stderr: &stderr}
		code := cmd.Run(t.Context(), args)
		return code, stdout.Bytes(), stderr.String()
	}
	input := func() (os.FileInfo, []byte) {
		t.Helper()
		info, e := os.Lstat(f.manifest)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := os.ReadFile(f.manifest)
		if e != nil {
			t.Fatal(e)
		}
		return info, raw
	}
	info, manifest := input()
	unchanged := func() {
		t.Helper()
		after, body := input()
		if !os.SameFile(info, after) || info.Mode() != after.Mode() || !info.ModTime().Equal(after.ModTime()) ||
			!bytes.Equal(body, manifest) || !reflect.DeepEqual(before, f.readSnapshot(t)) {
			t.Fatal("dependency preview changed original input, project or state")
		}
	}
	code, old, stderr := run(f.args())
	if code != ExitOK || stderr != "" || bytes.Count(old, []byte{10}) != 1 {
		t.Fatalf("existing real graph preview failed: %d %q", code, stderr)
	}
	var preview app.GoalDAGPreviewV1
	var fields map[string]json.RawMessage
	if e := json.Unmarshal(old, &preview); e != nil || !preview.ReviewOnly || preview.Plan.GoalID != f.goal.ID || preview.Plan.GoalRevision != f.goal.Revision || preview.Plan.MaxParallel != 1 ||
		len(preview.Plan.Nodes) != 3 || preview.Plan.TotalMaxModelRequests != 15 || !contract.ValidEvidenceDigest(preview.Digest) {
		t.Fatalf("existing real preview shape mismatch: %v", e)
	}
	if digest, e := preview.Plan.Digest(); e != nil || digest != preview.Digest {
		t.Fatal("existing graph digest mismatch", e)
	}
	if e := json.Unmarshal(old, &fields); e != nil || len(fields) != 3 || fields["plan"] == nil || fields["digest"] == nil || fields["review_only"] == nil ||
		bytes.Contains(old, []byte("\"blocked_by\"")) || bytes.Contains(old, []byte("\"observed_status\"")) {
		t.Fatal("old compatible route unexpectedly has a new projection")
	}
	for _, original := range f.items {
		id := app.TaskID(original["task_id"].(string))
		i := slices.IndexFunc(preview.Plan.Nodes, func(n app.GoalDAGNodeV1) bool { return n.TaskID == id })
		if i < 0 {
			t.Fatal("actual original Task missing")
		}
		n := preview.Plan.Nodes[i]
		anchor, e := json.Marshal(original["plan"])
		if e != nil {
			t.Fatal(e)
		}
		var expected app.TaskPlanReviewAnchor
		if e = json.Unmarshal(anchor, &expected); e != nil || n.Plan != expected || n.GoalCriterionID != original["goal_criterion_id"].(string) ||
			!contract.ValidEvidenceDigest(n.ConfigFingerprint) || !contract.ValidEvidenceDigest(n.PhysicalScopeDigest) {
			t.Fatal("actual original plan/scope not verified", e)
		}
		deps := original["depends_on"].([]string)
		if len(n.DependsOn) != len(deps) || (len(deps) == 1 && n.DependsOn[0] != app.TaskID(deps[0])) {
			t.Fatal("actual original dependency missing")
		}
	}
	unchanged()
	code, out, stderr := run(f.args("--dependency-progress"))
	unchanged()
	if code == ExitUsage && len(out) == 0 && strings.Contains(stderr, "flag provided but not defined: -dependency-progress") {
		t.Fatal("OLD_INITIAL_DEPENDENCY_PROJECTION_UNAVAILABLE")
	}
	if code != ExitOK || stderr != "" || bytes.Count(out, []byte{10}) != 1 {
		t.Fatalf("explicit dependency preview failed: %d %q", code, stderr)
	}
	var got goalDAGDependencyPreviewWireB419
	decoder := json.NewDecoder(bytes.NewReader(out))
	decoder.DisallowUnknownFields()
	if e := decoder.Decode(&got); e != nil {
		t.Fatal(e)
	}
	exact, e := json.Marshal(got)
	if e != nil || !bytes.Equal(append(exact, '\n'), out) || !got.ReviewOnly || got.Basis != "initial_verified_unbound_graph" ||
		got.ReadinessScope != "dependency_only" || got.Capacity != "not_evaluated" || got.DispatchAuthorized ||
		!reflect.DeepEqual(preview, got.Preview) || !got.Progress.ReviewOnly || got.Progress.GraphDigest != preview.Digest ||
		got.Progress.MaxParallel != 1 || got.Progress.AllListedAccepted || len(got.Progress.Items) != 3 {
		t.Fatalf("invalid read-only projection framing: %+v %v", got, e)
	}
	seen := map[app.TaskID]bool{}
	for _, item := range got.Progress.Items {
		if seen[item.TaskID] || item.ObservedStatus != "admitted" {
			t.Fatal("duplicate or unverified observation")
		}
		seen[item.TaskID] = true
		switch string(item.TaskID) {
		case a, b:
			if item.Status != "ready" || len(item.BlockedBy) != 0 {
				t.Fatal("independent root not dependency-ready")
			}
		case c:
			if item.Status != "dependency_blocked" || !slices.Equal(item.BlockedBy, []app.TaskID{app.TaskID(a)}) {
				t.Fatal("dependent C not blocked solely by original A")
			}
		default:
			t.Fatal("unreviewed Task in projection")
		}
		i := slices.IndexFunc(preview.Plan.Nodes, func(n app.GoalDAGNodeV1) bool { return n.TaskID == item.TaskID })
		if i < 0 || preview.Plan.Nodes[i].GoalCriterionID != item.GoalCriterionID {
			t.Fatal("criterion identity changed")
		}
	}
	for _, scope := range f.scopes {
		if bytes.Contains(out, []byte(scope.Workspace)) || bytes.Contains(out, []byte(scope.StateDir)) {
			t.Fatal("raw path leaked")
		}
	}
	if bytes.Contains(out, []byte("fixture.example.invalid")) || bytes.Contains(out, []byte("offline-dag-preview")) {
		t.Fatal("configuration leaked")
	}
	code, again, stderr := run(f.args())
	if code != ExitOK || stderr != "" || !bytes.Equal(old, again) {
		t.Fatal("default preview JSON changed")
	}
	unchanged()
	if code, out, stderr = run(f.args("--dependency-progress", "--dependency-progress")); code != ExitUsage || len(out) != 0 || stderr == "" {
		t.Fatal("duplicate dependency mode accepted")
	}
	unchanged()
	for _, bad := range []struct {
		name string
		code int
		edit func([]map[string]any)
	}{
		{"cycle", ExitFailed, func(items []map[string]any) { items[0]["depends_on"] = []string{c} }},
		{"stale_anchor", ExitFailed, func(items []map[string]any) { items[0]["plan"].(map[string]any)["task_revision"] = float64(99) }},
		{"scope_alias", ExitFailed, func(items []map[string]any) { items[1]["workspace"] = items[0]["workspace"] }},
		{"missing_config", ExitUsage, func(items []map[string]any) {
			items[0]["config"] = filepath.Join(f.parent.Workspace, "absent-config.yaml")
		}},
	} {
		t.Run(bad.name, func(t *testing.T) {
			var original struct {
				Items []map[string]any `json:"items"`
			}
			if e := json.Unmarshal(manifest, &original); e != nil {
				t.Fatal(e)
			}
			bad.edit(original.Items)
			f.write(t, map[string]any{"version": 1, "max_parallel": 1, "items": original.Items})
			badInfo, badBody := input()
			badBefore := f.readSnapshot(t)
			code, out, stderr := run(f.args("--dependency-progress"))
			if code != bad.code || len(out) != 0 || stderr == "" {
				t.Fatalf("invalid review yielded result: %d %q", code, out)
			}
			after, body := input()
			if !os.SameFile(badInfo, after) || badInfo.Mode() != after.Mode() || !badInfo.ModTime().Equal(after.ModTime()) ||
				!bytes.Equal(body, badBody) || !reflect.DeepEqual(badBefore, f.readSnapshot(t)) {
				t.Fatal("rejected mode changed original fixture")
			}
		})
	}
	if !reflect.DeepEqual(before, f.readSnapshot(t)) {
		t.Fatal("dependency read modified original states")
	}
}
