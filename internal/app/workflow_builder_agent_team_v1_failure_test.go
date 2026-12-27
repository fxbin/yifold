//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// The failure oracle independently cold-reads every real worker Journal in the
// fixture's exclusive state root. View cleanup may remove the view directories,
// never the original run history, claim or proof of the actual prior read.
func syntheticTeamFailureJournals(t *testing.T, ctx context.Context, state string, review SyntheticAgentTeamReviewV1) map[domain.RunID][]string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(state, "workspaces"))
	if err != nil {
		t.Fatal(err)
	}
	nodes := review.Draft.Draft.Nodes
	expected := map[string]domain.RunState{
		syntheticTeamSessionV1(review.Digest, nodes[0].ID): domain.RunCompleted,
		syntheticTeamSessionV1(review.Digest, nodes[1].ID): domain.RunFailed,
	}
	seen := map[domain.RunID][]string{}
	seenSessions := map[string]bool{}
	seenRoots := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			t.Fatalf("unexpected fixture workspace entry: %s", entry.Name())
		}
		// The original source-only workspace lock may have a directory but
		// cannot be taken as a worker Journal or a successful run.
		if _, err := os.Lstat(filepath.Join(state, "workspaces", entry.Name(), "runs.db")); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			t.Fatal(err)
		}
		j, err := openReadOnlyJournalContext(ctx, state, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		ids, err := j.RunIDs(ctx)
		if err != nil || len(ids) != 1 {
			_ = j.Close()
			t.Fatalf("expected one original run per real view, got %v: %v", ids, err)
		}
		events, err := j.Load(ctx, ids[0])
		if err := errors.Join(err, j.Close()); err != nil {
			t.Fatal(err)
		}
		p, err := domain.Replay(events)
		if err != nil || len(events) == 0 {
			t.Fatalf("actual journal replay: %v", err)
		}
		want, ok := expected[p.SessionID]
		if !ok || p.State != want || p.ID != ids[0] || p.WorkspaceHash != entry.Name() || p.ConfigFingerprint != review.ConfigFingerprint || p.LastMutationSeq != 0 || p.PendingOperation != nil || p.PendingApproval != nil || seenSessions[p.SessionID] || seenRoots[p.WorkspaceHash] {
			t.Fatalf("unexpected actual worker identity/state: run=%s state=%s session=%s", p.ID, p.State, p.SessionID)
		}
		seenSessions[p.SessionID], seenRoots[p.WorkspaceHash] = true, true
		start, succeeded := 0, 0
		var operation domain.OperationID
		head := make([]string, 0, len(events))
		for _, e := range events {
			head = append(head, e.EventHash)
			switch e.Type {
			case domain.EventOperationStarted, domain.EventOperationSucceeded:
				var payload struct {
					ToolName        string `json:"tool_name"`
					SideEffectClass string `json:"side_effect_class"`
				}
				if json.Unmarshal(e.Payload, &payload) != nil || payload.ToolName != "read_file" || e.OperationID == nil {
					t.Fatal("original operation is not a real read")
				}
				if e.Type == domain.EventOperationStarted {
					if payload.SideEffectClass != "none" {
						t.Fatal("unexpected side effect")
					}
					start++
					operation = *e.OperationID
				} else {
					if start != 1 || operation != *e.OperationID {
						t.Fatal("read settlement identity mismatch")
					}
					succeeded++
				}
			case domain.EventOperationReconciled, domain.EventApprovalGranted, domain.EventApprovalGrantedBoundedV1, domain.EventApprovalRequested:
				t.Fatalf("failed team must not introduce new authority or manual results: %s", e.Type)
			}
		}
		if start != 1 || succeeded != 1 || p.LastSeq != events[len(events)-1].Seq || (want == domain.RunCompleted && events[len(events)-1].Type != domain.EventRunCompleted) || (want == domain.RunFailed && events[len(events)-1].Type != domain.EventRunFailed) {
			t.Fatalf("worker %s did not preserve one real read and exact terminal: read=%d/%d state=%s", p.ID, start, succeeded, p.State)
		}
		seen[p.ID] = head
	}
	if len(seen) != 2 || len(seenSessions) != 2 || len(seenRoots) != 2 {
		t.Fatalf("expected isolated two original roots only, no reviewer: runs=%d sessions=%d roots=%d", len(seen), len(seenSessions), len(seenRoots))
	}
	return seen
}

// The B failure is delivered after the two roots have entered concurrently and
// each obtained an actual read. A may finish truthfully, but the public team
// runner cannot invent a review or publish a successful result from one root.
func TestSyntheticAgentTeamFailureKeepsOriginalClaimAndNoReview(t *testing.T) {
	fixture := newSyntheticTeamAcceptanceFixture(t)
	fixture.failRoot = true
	review := fixture.draft(t)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	service := Service{}
	result, err := service.RunSyntheticAgentTeamV1(ctx, review, review.Digest, fixture.providers)
	if err == nil || result != (SyntheticAgentTeamResultV1{}) || ctx.Err() != nil {
		t.Fatalf("actual injected root failure should stop without a result, result=%+v error=%v context=%v", result, err, ctx.Err())
	}
	stats := fixture.stats()
	if stats.Coordinator != 1 || stats.Calls != [3]int{2, 2, 0} || !stats.RootOverlap || !stats.DistinctViews || stats.ReadSHAs[0] == "" || stats.ReadSHAs[1] == "" || stats.ReadSHAs[2] != "" {
		t.Fatalf("actual overlapping failure boundary or reads not observed: %+v", stats)
	}
	fixture.assertSourceUnchanged(t)
	fixture.assertCleanup(t)
	name := "synthetic-team-v1-" + review.Request.LaunchID
	claimPath := filepath.Join(review.Request.StateDir, name+".claim.json")
	resultPath := filepath.Join(review.Request.StateDir, name+".result.json")
	claimInfo, err := os.Lstat(claimPath)
	if err != nil || !claimInfo.Mode().IsRegular() || claimInfo.Mode().Perm() != 0o600 {
		t.Fatalf("original private claim not retained: %v", err)
	}
	claim, err := os.ReadFile(claimPath)
	if err != nil {
		t.Fatal(err)
	}
	wantClaim, err := json.Marshal(review)
	if err != nil || !bytes.Equal(claim, wantClaim) {
		t.Fatalf("claim does not equal original reviewed identity: %v", err)
	}
	if _, err := os.Lstat(resultPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed root produced a result: %v", err)
	}
	original := syntheticTeamFailureJournals(t, ctx, review.Request.StateDir, review)
	if cold, err := (Service{}).ReadSyntheticAgentTeamV1(ctx, review, review.Digest); !errors.Is(err, workflow.ErrConflict) || cold != (SyntheticAgentTeamResultV1{}) {
		t.Fatalf("incomplete cold result should fail closed: %+v, %v", cold, err)
	}
	if replay, err := (Service{}).RunSyntheticAgentTeamV1(ctx, review, review.Digest, fixture.providers); err == nil || replay != (SyntheticAgentTeamResultV1{}) {
		t.Fatalf("same durable claim must refuse replay: %+v, %v", replay, err)
	}
	if after := fixture.stats(); !reflect.DeepEqual(after, stats) {
		t.Fatalf("cold/replay caused provider or reviewer activity: before=%+v after=%+v", stats, after)
	}
	if cold, err := (Service{}).ReadSyntheticAgentTeamV1(ctx, review, review.Digest); err == nil || cold != (SyntheticAgentTeamResultV1{}) {
		t.Fatal("replay created a new successful cold result")
	}
	currentInfo, err := os.Lstat(claimPath)
	if err != nil || !os.SameFile(claimInfo, currentInfo) {
		t.Fatalf("claim identity changed after cold/replay: %v", err)
	}
	if current, err := os.ReadFile(claimPath); err != nil || !bytes.Equal(claim, current) {
		t.Fatalf("claim bytes changed after cold/replay: %v", err)
	}
	if _, err := os.Lstat(resultPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("cold/replay materialized a result: %v", err)
	}
	if after := syntheticTeamFailureJournals(t, ctx, review.Request.StateDir, review); !reflect.DeepEqual(after, original) {
		t.Fatal("cold/replay changed original worker Journal event hashes")
	}
	fixture.assertCleanup(t)
	fixture.assertSourceUnchanged(t)
	t.Logf("真实隔离双根重叠、各读一次、A completed/B failed；独立Journal=2，review=0，claim inode/bytes及所有event hash不变，cold/replay额外调用=0，视图清理；合成provider，非真实模型或验收")
}
