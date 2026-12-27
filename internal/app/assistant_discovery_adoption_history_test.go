package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func discoveryAdoptionHistoryTestWorkspace(t *testing.T) string {
	t.Helper()
	p, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestDiscoveryAdoptionHistoryOriginalTaskOnly(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("strict local index metadata unavailable on this platform")
	}
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			workspace, foreign := discoveryAdoptionHistoryTestWorkspace(t), discoveryAdoptionHistoryTestWorkspace(t)
			state := f.req.StateDir
			builds := 0
			reader := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				builds++
				return nil, errors.New("history cannot assemble a provider")
			}}
			read := func(ws string) DiscoveryAdoptionHistory {
				t.Helper()
				v, err := reader.ListDiscoveryAdoptionHistory(ctx, state, ws)
				if err != nil || v.Workspace != ws || v.WorkspaceHash == "" || v.Entries == nil || v.Gaps == nil {
					t.Fatal(v, err)
				}
				return v
			}
			before := followupStateSnapshot(t, state)
			initial := read(workspace)
			if initial.Coverage != "complete" || len(initial.Entries) != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("未立项不能索引", initial)
			}
			// 原正式立项路径，真实任务库和原两份隔离报告 Journal。
			q := DiscoveryAdoptionRequest{StateDir: state, Workspace: workspace, ID: f.report.ID, Pick: 1,
				ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
			p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
			if err != nil {
				t.Fatal(err)
			}
			adopted, err := f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest)
			if err != nil || adopted.State != "created" || adopted.TaskID == "" {
				t.Fatal(adopted, err)
			}
			expect := DiscoveryAdoptionHistoryEntry{StudyID: adopted.ID, TaskID: adopted.TaskID, Pick: adopted.Pick,
				ChoiceRevision: adopted.ChoiceRevision, ReportDigest: adopted.ReportDigest, Title: f.report.Options[0].Title,
				TaskRevision: adopted.TaskRevision, TaskState: adopted.TaskState}
			assert := func(v DiscoveryAdoptionHistory) {
				t.Helper()
				if v.Coverage != "complete" || len(v.Gaps) != 0 || v.WorkspaceHash != adopted.WorkspaceHash ||
					!reflect.DeepEqual(v.Entries, []DiscoveryAdoptionHistoryEntry{expect}) {
					t.Fatal("exact original receipt mismatch", v, expect)
				}
			}
			before = followupStateSnapshot(t, state)
			v := read(workspace)
			assert(v)
			assert(read(workspace))
			other := read(foreign)
			if other.Coverage != "complete" || len(other.Entries) != 0 || other.WorkspaceHash == v.WorkspaceHash {
				t.Fatal("foreign report projected", other)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || builds != 0 || len(f.model.requests) != 2 {
				t.Fatal("index changed state or called model", builds, len(f.model.requests))
			}
			var encoded map[string]json.RawMessage
			raw, err := json.Marshal(v)
			if err != nil || json.Unmarshal(raw, &encoded) != nil || len(encoded) != 5 {
				t.Fatal("index wire", string(raw), err)
			}
			var rows []map[string]json.RawMessage
			if json.Unmarshal(encoded["entries"], &rows) != nil || len(rows) != 1 || len(rows[0]) != 8 {
				t.Fatal("unexpected history output fields", rows)
			}
			for _, name := range []string{"study_id", "task_id", "pick", "choice_revision", "report_digest", "title", "task_revision", "task_state"} {
				if _, ok := rows[0][name]; !ok {
					t.Fatal("missing field", name)
				}
			}
			// 用户真实手动暂停后历史仍可找回，但索引不是运行许可。
			taskScope := TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
			paused, err := f.svc.PauseTask(ctx, taskScope, expect.TaskID, expect.TaskRevision)
			if err != nil {
				t.Fatal(err)
			}
			expect.TaskRevision, expect.TaskState = paused.Revision, "paused"
			before = followupStateSnapshot(t, state)
			assert(read(workspace))
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("paused history wrote state")
			}
			// 本测试专有原回执损坏只降低覆盖，不猜测原任务/报告元数据。
			root, err := assistantRoot(state)
			if err != nil {
				t.Fatal(err)
			}
			receiptPath := filepath.Join(root, expect.StudyID+".json")
			original, err := os.ReadFile(receiptPath)
			if err != nil || os.WriteFile(receiptPath, []byte("SYNTHETIC_BAD_RECEIPT"), 0600) != nil {
				t.Fatal("fixture receipt damage", err)
			}
			before = followupStateSnapshot(t, state)
			bad := read(workspace)
			if bad.Coverage != "partial" || len(bad.Entries) != 0 || !reflect.DeepEqual(bad.Gaps, []string{"invalid_receipt"}) ||
				!reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("corrupt receipt guessed", bad)
			}
			if err = os.WriteFile(receiptPath, original, 0600); err != nil {
				t.Fatal(err)
			}
			assert(read(workspace))
			if builds != 0 || len(f.model.requests) != 2 {
				t.Fatal("history called provider")
			}
		})
	}
}

func TestDiscoveryAdoptionHistoryScopeAndCoverage(t *testing.T) {
	ctx := t.Context()
	svc := Service{}
	state, workspace := t.TempDir(), discoveryAdoptionHistoryTestWorkspace(t)
	before := followupStateSnapshot(t, state)
	v, err := svc.ListDiscoveryAdoptionHistory(ctx, state, workspace)
	expected := "complete"
	if !detachedTaskParallelObservationPlatform() {
		expected = "unavailable"
	}
	if err != nil || v.Coverage != expected || v.Entries == nil || len(v.Entries) != 0 || v.Gaps == nil || (len(v.Gaps) == 0) != (expected == "complete") ||
		!reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("absent root not complete/empty read-only", v, err)
	}
	for _, bad := range []string{"", ".", "/", workspace + "/.", workspace + "/x/..", workspace + "\n", workspace + "/bad\u202ename"} {
		got, err := svc.ListDiscoveryAdoptionHistory(ctx, state, bad)
		if err == nil || !reflect.DeepEqual(got, DiscoveryAdoptionHistory{}) {
			t.Fatal("invalid scope accepted", bad, got, err)
		}
	}
	alias := filepath.Join(t.TempDir(), "workspace-alias")
	if os.Symlink(workspace, alias) == nil {
		if got, err := svc.ListDiscoveryAdoptionHistory(ctx, state, alias); err == nil || !reflect.DeepEqual(got, DiscoveryAdoptionHistory{}) {
			t.Fatal("alias authorized", got, err)
		}
	}
	if err := os.WriteFile(filepath.Join(state, "assistant-v1"), []byte("SYNTHETIC_NOT_DIRECTORY"), 0600); err != nil {
		t.Fatal(err)
	}
	before = followupStateSnapshot(t, state)
	v, err = svc.ListDiscoveryAdoptionHistory(ctx, state, workspace)
	if err != nil || v.Coverage != "unavailable" || len(v.Entries) != 0 || !reflect.DeepEqual(v.Gaps, []string{"root_unavailable"}) ||
		!reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("invalid root treated as empty", v, err)
	}
}

func TestDiscoveryAdoptionHistoryCoverageContract(t *testing.T) {
	for _, c := range []struct {
		coverage string
		gaps     []string
		n        int
		valid    bool
	}{
		{"complete", nil, 0, true},
		{"partial", []string{"invalid_receipt"}, 0, true},
		{"partial", []string{"results_limit"}, 12, true},
		{"unavailable", []string{"root_changed"}, 0, true},
		{"unavailable", []string{"root_limit"}, 1, false},
		{"partial", []string{"root_changed"}, 0, false},
		{"partial", nil, 0, false},
		{"complete", []string{"verification_failed"}, 0, false},
		{"partial", []string{"study_limit", "study_limit"}, 1, false},
		{"partial", []string{"fake-gap"}, 1, false},
	} {
		if discoveryAdoptionHistoryCoverageOK(c.coverage, c.gaps, c.n) != c.valid {
			t.Fatal(c)
		}
	}
}

func TestDiscoveryAdoptionHistoryRootObservedDirectoryChange(t *testing.T) {
	// Real isolated directory metadata, not a fabricated successfully adopted
	// report. A new child after the original scan must invalidate that snapshot.
	state, workspace := t.TempDir(), discoveryAdoptionHistoryTestWorkspace(t)
	root := filepath.Join(state, "assistant-v1")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	// Make the original directory timestamp distinct even on coarse filesystems.
	oldTime := time.Now().Add(-time.Hour)
	if err := os.Chtimes(root, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}
	g, err := resolveDiscoveryAdoptionScope(state, workspace)
	if err != nil {
		t.Fatal(err)
	}
	initial, err := os.Lstat(root)
	if err != nil || !discoveryAdoptionHistoryScopeCurrent(g, root, initial) {
		t.Fatal("unchanged observed root rejected", err)
	}
	if err = os.WriteFile(filepath.Join(root, "SYNTHETIC_NEW_CHILD"), []byte("metadata-only fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(root)
	if err != nil || !os.SameFile(initial, after) || g.verify(g.scope, g.hash) != nil {
		t.Fatal("fixture must retain original root inode", err)
	}
	if discoveryAdoptionHistoryScopeCurrent(g, root, initial) {
		t.Fatal("directory changed after scan but was still considered stable")
	}
}
