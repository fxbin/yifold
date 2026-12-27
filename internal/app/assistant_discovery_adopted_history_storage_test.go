//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func adoptedDiscoveryTestHash(n int) string { return fmt.Sprintf("sha256:%064x", n) }

func adoptedDiscoveryTestReceipt(n int, workspace string) DiscoveryReceipt {
	digest := adoptedDiscoveryTestHash(n)
	return DiscoveryReceipt{
		ID: "study_" + strings.TrimPrefix(digest, "sha256:"), InputDigest: digest,
		Phase: "adopted", Pick: 1, TaskID: TaskID(domain.NewID("task")), WorkspaceHash: workspace,
		Planner:  DiscoveryRun{Session: domain.NewID("chat"), ID: domain.NewRunID(), Config: adoptedDiscoveryTestHash(900)},
		Reviewer: DiscoveryRun{Session: domain.NewID("chat"), ID: domain.NewRunID(), Config: adoptedDiscoveryTestHash(901)},
	}
}

func adoptedDiscoveryTestNative(r DiscoveryReceipt) DiscoveryReceipt {
	r.Selection = &DiscoverySelection{SignalReviewRequest: SignalReviewRequest{
		ID: domain.NewID("mandate"), Revision: 1, IntentID: domain.NewID("item"), SignalID: domain.NewID("item"), ConstraintID: domain.NewID("item"),
	}, DecisionVersion: 1, CaseID: domain.NewID("item"), CounterexampleID: domain.NewID("item")}
	r.SelectionConfirm = adoptedDiscoveryTestHash(910)
	r.Native = &discoveryNativeReceipt{ReviewDigest: adoptedDiscoveryTestHash(911), PlanReviewDigest: adoptedDiscoveryTestHash(912),
		Planner:  discoveryNativeStageProof{ConfigFingerprint: r.Planner.Config, RoleID: assistant.DiscoveryRole(false).ID, Protocol: config.ProtocolOpenAIChatCompletions, Model: "fixture", InputCap: 100, OutputCap: 100, Synthetic: true},
		Reviewer: discoveryNativeStageProof{ConfigFingerprint: r.Reviewer.Config, RoleID: assistant.DiscoveryRole(true).ID, Protocol: config.ProtocolOpenAIChatCompletions, Model: "fixture", InputCap: 100, OutputCap: 100, Synthetic: true}}
	return r
}

func adoptedDiscoveryTestMust(t *testing.T, e error) {
	t.Helper()
	if e != nil {
		t.Fatal(e)
	}
}

func adoptedDiscoveryTestRoot(t *testing.T) (string, string) {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	adoptedDiscoveryTestMust(t, err)
	path, err := assistantRoot(state)
	adoptedDiscoveryTestMust(t, err)
	adoptedDiscoveryTestMust(t, os.Mkdir(path, 0700))
	return state, path
}

func adoptedDiscoveryTestWrite(t *testing.T, path string, r DiscoveryReceipt) {
	t.Helper()
	raw, err := checkpointBytes(r.ID+".json", r)
	adoptedDiscoveryTestMust(t, err)
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, r.ID+".json"), raw, 0600))
}

func TestAdoptedDiscoveryHistoryScopedStructuralReadOnly(t *testing.T) {
	ctx := t.Context()
	state, path := adoptedDiscoveryTestRoot(t)
	workspace, other := adoptedDiscoveryTestHash(1000), adoptedDiscoveryTestHash(1001)
	r1 := adoptedDiscoveryTestReceipt(1, workspace)
	r2 := adoptedDiscoveryTestNative(adoptedDiscoveryTestReceipt(3, workspace))
	r2.ChoiceRevision = 2
	foreign := adoptedDiscoveryTestReceipt(2, other)
	awaiting := adoptedDiscoveryTestReceipt(4, workspace)
	awaiting.Phase, awaiting.Pick, awaiting.TaskID, awaiting.WorkspaceHash = "awaiting_choice", 0, "", ""
	dismissed := adoptedDiscoveryTestReceipt(5, workspace)
	dismissed.Phase, dismissed.Pick, dismissed.TaskID, dismissed.WorkspaceHash = "dismissed", 0, "", ""
	dismissed.ChoiceRevision = 1
	dismissed.ChoiceReason = "not_now"
	adopting := adoptedDiscoveryTestReceipt(6, workspace)
	adopting.Phase, adopting.TaskID = "adopting", ""
	// Valid stopped legacy may legitimately record incomplete Run refs.
	stopped := adoptedDiscoveryTestReceipt(7, workspace)
	stopped.Phase, stopped.Pick, stopped.TaskID, stopped.WorkspaceHash = "proposal_stopped", 0, "", ""
	stopped.Planner = DiscoveryRun{Config: adoptedDiscoveryTestHash(900)}
	stopped.Reviewer = DiscoveryRun{}
	for _, r := range []DiscoveryReceipt{r2, adopting, r1, foreign, dismissed, stopped, awaiting} {
		if !adoptedDiscoveryReceiptShape(r.ID+".json", r) {
			t.Fatal("fixture shape invalid", r.Phase)
		}
		adoptedDiscoveryTestWrite(t, path, r)
	}
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, "unrelated-private.json"), []byte("not a discovery receipt"), 0600))
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, r1.ID+".json.lock"), []byte("unused by read-only listing"), 0600))
	before := followupStateSnapshot(t, state)
	rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(ctx, state, workspace)
	if err != nil || coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(rows, []DiscoveryReceipt{r1, r2}) {
		t.Fatal("wrong current workspace lexical receipts", coverage, gaps, rows, err)
	}
	rows, coverage, gaps, err = listAdoptedDiscoveryReceipts(ctx, state, other)
	if err != nil || coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(rows, []DiscoveryReceipt{foreign}) {
		t.Fatal("other workspace exact structural receipt not isolated", coverage, gaps, rows, err)
	}
	rows, coverage, gaps, err = listAdoptedDiscoveryReceipts(ctx, state, adoptedDiscoveryTestHash(1002))
	if err != nil || coverage != "complete" || len(gaps) != 0 || len(rows) != 0 {
		t.Fatal("empty scope not separated from unavailable", coverage, gaps, rows, err)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("history mutated state or materialized missing Journals")
	}
	if _, err := os.Lstat(filepath.Join(state, "workspaces")); !os.IsNotExist(err) {
		t.Fatal("history created/opened workspace state", err)
	}
}

func TestAdoptedDiscoveryHistoryInvalidAndPhysicalAliases(t *testing.T) {
	state, path := adoptedDiscoveryTestRoot(t)
	workspace := adoptedDiscoveryTestHash(1000)
	known := adoptedDiscoveryTestReceipt(1, workspace)
	adoptedDiscoveryTestWrite(t, path, known)
	for i, mutate := range []func(*DiscoveryReceipt){
		func(r *DiscoveryReceipt) { r.InputDigest = adoptedDiscoveryTestHash(903) },
		func(r *DiscoveryReceipt) { r.TaskID = "foreign-body-or-invalid-id" },
		func(r *DiscoveryReceipt) { r.Pick = 0 },
		func(r *DiscoveryReceipt) { r.WorkspaceHash = "not-a-workspace-digest" },
		func(r *DiscoveryReceipt) { r.ChoiceRevision = 1 },
		func(r *DiscoveryReceipt) { r.ChoiceRevision = taskDeliverySelectionMaxJSInteger + 1 },
		func(r *DiscoveryReceipt) { r.Reviewer.ID = r.Planner.ID },
		func(r *DiscoveryReceipt) { r.Reviewer.Config = r.Planner.Config },
		func(r *DiscoveryReceipt) { r.SelectionConfirm = adoptedDiscoveryTestHash(900) },
		func(r *DiscoveryReceipt) {
			*r = adoptedDiscoveryTestNative(*r)
			r.Native.ReviewDigest = r.Native.PlanReviewDigest
		},
	} {
		r := adoptedDiscoveryTestReceipt(i+2, workspace)
		mutate(&r)
		adoptedDiscoveryTestWrite(t, path, r)
	}
	// Canonical bytes copied under a different study identity cannot be accepted.
	saved, err := os.ReadFile(filepath.Join(path, known.ID+".json"))
	adoptedDiscoveryTestMust(t, err)
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, adoptedDiscoveryTestReceipt(20, workspace).ID+".json"), saved, 0600))
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, adoptedDiscoveryTestReceipt(21, workspace).ID+".json"), []byte("{partial"), 0600))
	r := adoptedDiscoveryTestReceipt(22, workspace)
	adoptedDiscoveryTestWrite(t, path, r)
	literal := filepath.Join(path, r.ID+".json")
	rename := filepath.Join(path, "rename-tmp")
	adoptedDiscoveryTestMust(t, os.Rename(literal, rename))
	adoptedDiscoveryTestMust(t, os.Rename(rename, filepath.Join(path, strings.ToUpper(r.ID+".json"))))
	hard := adoptedDiscoveryTestReceipt(23, workspace)
	adoptedDiscoveryTestWrite(t, path, hard)
	outside := filepath.Join(t.TempDir(), "outside")
	adoptedDiscoveryTestMust(t, os.Link(filepath.Join(path, hard.ID+".json"), outside))
	adoptedDiscoveryTestMust(t, os.Symlink(outside, filepath.Join(path, adoptedDiscoveryTestReceipt(24, workspace).ID+".json")))
	adoptedDiscoveryTestMust(t, syscall.Mkfifo(filepath.Join(path, adoptedDiscoveryTestReceipt(25, workspace).ID+".json"), 0600))
	adoptedDiscoveryTestMust(t, os.Mkdir(filepath.Join(path, adoptedDiscoveryTestReceipt(26, workspace).ID+".json"), 0700))
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, adoptedDiscoveryTestReceipt(27, workspace).ID+".json"), []byte("public"), 0644))
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, "study_invalid.json"), nil, 0600))
	rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(t.Context(), state, workspace)
	if err != nil || coverage != "partial" || !slices.Equal(gaps, []string{adoptedDiscoveryGapInvalid}) || !reflect.DeepEqual(rows, []DiscoveryReceipt{known}) {
		t.Fatal("invalid or aliased receipt leaked, or coverage hidden", coverage, gaps, rows, err)
	}
	after, err := os.ReadFile(filepath.Join(path, known.ID+".json"))
	adoptedDiscoveryTestMust(t, err)
	if string(after) != string(saved) {
		t.Fatal("read repaired original receipt")
	}
}

func TestAdoptedDiscoveryHistoryMissingRootAndPinnedReplacement(t *testing.T) {
	ctx := context.Background()
	state, err := filepath.EvalSymlinks(t.TempDir())
	adoptedDiscoveryTestMust(t, err)
	path, err := assistantRoot(state)
	adoptedDiscoveryTestMust(t, err)
	workspace := adoptedDiscoveryTestHash(1000)
	rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(ctx, state, workspace)
	if err != nil || coverage != "complete" || len(rows) != 0 || len(gaps) != 0 {
		t.Fatal("confirmed absent root not clean empty", coverage, gaps, rows, err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("read created root", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(cancelled, state, workspace); !errors.Is(err, context.Canceled) || rows != nil || coverage != "" || gaps != nil {
		t.Fatal("cancelled read did not stop", coverage, gaps, err)
	}
	if rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(ctx, state, "bad"); err == nil || rows != nil || coverage != "" || gaps != nil {
		t.Fatal("bad scope did not stop before read", coverage, gaps, err)
	}
	adoptedDiscoveryTestMust(t, os.Mkdir(path, 0700))
	r := adoptedDiscoveryTestReceipt(1, workspace)
	adoptedDiscoveryTestWrite(t, path, r)
	root, info, err := openAssistantProbeRoot(path)
	adoptedDiscoveryTestMust(t, err)
	defer root.Close()
	canonical, err := canonicalNativePersonalRoot(path)
	adoptedDiscoveryTestMust(t, err)
	if !adoptedDiscoveryRootCurrent(root, path, canonical, info) {
		t.Fatal("original root not pinned")
	}
	name := r.ID + ".json"
	fileInfo, err := root.Lstat(name)
	adoptedDiscoveryTestMust(t, err)
	actual, raw, err := readAdoptedDiscoveryReceiptPinned(root, name, fileInfo)
	if err != nil || !reflect.DeepEqual(r, actual) {
		t.Fatal("initial actual pinned observation failed", err)
	}
	adoptedDiscoveryTestMust(t, os.Rename(filepath.Join(path, name), filepath.Join(t.TempDir(), "held-file")))
	adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, name), raw, 0600))
	if _, _, err := readAdoptedDiscoveryReceiptPinned(root, name, fileInfo); err == nil {
		t.Fatal("same bytes new receipt inode accepted by pinned re-read")
	}
	held := filepath.Join(state, "held-root")
	adoptedDiscoveryTestMust(t, os.Rename(path, held))
	foreign := filepath.Join(t.TempDir(), "foreign-root")
	adoptedDiscoveryTestMust(t, os.Mkdir(foreign, 0700))
	adoptedDiscoveryTestMust(t, os.Symlink(foreign, path))
	if adoptedDiscoveryRootCurrent(root, path, canonical, info) {
		t.Fatal("replaced assistant root identified as original")
	}
	rows, coverage, gaps, err = listAdoptedDiscoveryReceipts(ctx, state, workspace)
	if err != nil || coverage != "unavailable" || !slices.Equal(gaps, []string{adoptedDiscoveryGapRoot}) || len(rows) != 0 {
		t.Fatal("root symlink inferred empty or adopted rows", coverage, gaps, rows, err)
	}
	if entries, err := os.ReadDir(foreign); err != nil || len(entries) != 0 {
		t.Fatal("alias destination was modified", entries, err)
	}
}

func TestAdoptedDiscoveryHistoryRealBounds(t *testing.T) {
	workspace := adoptedDiscoveryTestHash(1000)
	t.Run("root-limit", func(t *testing.T) {
		state, path := adoptedDiscoveryTestRoot(t)
		for i := 0; i <= adoptedDiscoveryRootLimit; i++ {
			adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, fmt.Sprintf("irrelevant-%05d", i)), nil, 0600))
		}
		rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(t.Context(), state, workspace)
		if err != nil || coverage != "unavailable" || len(rows) != 0 || !slices.Equal(gaps, []string{adoptedDiscoveryGapRootLimit}) {
			t.Fatal("root bound reported complete", coverage, gaps, rows, err)
		}
	})
	t.Run("study-limit", func(t *testing.T) {
		state, path := adoptedDiscoveryTestRoot(t)
		for i := adoptedDiscoveryStudyLimit + 1; i >= 1; i-- {
			adoptedDiscoveryTestWrite(t, path, adoptedDiscoveryTestReceipt(i, workspace))
		}
		rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(t.Context(), state, workspace)
		if err != nil || coverage != "partial" || len(rows) != adoptedDiscoveryStudyLimit || !slices.Equal(gaps, []string{adoptedDiscoveryGapStudyLimit}) ||
			rows[0].InputDigest != adoptedDiscoveryTestHash(1) || rows[len(rows)-1].InputDigest != adoptedDiscoveryTestHash(adoptedDiscoveryStudyLimit) {
			t.Fatal("study bound/lex order not respected", coverage, gaps, len(rows), err)
		}
	})
	t.Run("byte-limit", func(t *testing.T) {
		state, path := adoptedDiscoveryTestRoot(t)
		for i := 1; i <= adoptedDiscoverySampleBytesLimit/personalFileLimit; i++ {
			oversized := adoptedDiscoveryTestReceipt(i, workspace)
			adoptedDiscoveryTestMust(t, os.WriteFile(filepath.Join(path, oversized.ID+".json"), make([]byte, personalFileLimit), 0600))
		}
		adoptedDiscoveryTestWrite(t, path, adoptedDiscoveryTestReceipt(20, workspace))
		rows, coverage, gaps, err := listAdoptedDiscoveryReceipts(t.Context(), state, workspace)
		if err != nil || coverage != "partial" || len(rows) != 0 || !slices.Contains(gaps, adoptedDiscoveryGapInvalid) || !slices.Contains(gaps, adoptedDiscoveryGapStudyLimit) {
			t.Fatal("byte limit incorrectly claimed empty or scanned beyond cap", coverage, gaps, len(rows), err)
		}
	})
}
