package sqlite

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

func TestBuilderTeamEvidenceSelectedClaimB112(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "workflow.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	w, selected := builderRootsSQLiteFixture(t)
	receipt, err := s.ClaimBuilderAgentParallelRootsV1(ctx, w, selected, selected.ReviewDigest)
	if err != nil || !receipt.Confirmed {
		t.Fatal(receipt, err)
	}
	original, err := s.ReadBuilderAgentParallelRootsV1(ctx, w, selected.LaunchID)
	if err != nil {
		t.Fatal(err)
	}
	_, other := builderRootsSQLiteFixture(t)
	other.LaunchID = "unrelated-team"
	other.ReviewDigest, err = workflow.BuilderAgentParallelReviewDigestV1(w, other)
	if err != nil {
		t.Fatal(err)
	}
	otherReceipt, err := s.ClaimBuilderAgentParallelRootsV1(ctx, w, other, other.ReviewDigest)
	if err != nil || !otherReceipt.Confirmed {
		t.Fatal(otherReceipt, err)
	}
	if _, err = s.db.ExecContext(ctx, "UPDATE workflow_events SET payload_json=? WHERE workflow_id=?", []byte("{}"), otherReceipt.Attempted.WorkflowID); err != nil {
		t.Fatal(err)
	}
	// Existing authority reader must still reject the damaged unrelated reservation.
	if _, err = s.ReadBuilderAgentParallelRootsV1(ctx, w, selected.LaunchID); err == nil {
		t.Fatal("global reservation guard weakened")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := OpenBuilderJoinColdV1(ctx, path, info)
	if err != nil {
		t.Fatal(err)
	}
	got, err := cold.ReadBuilderParallelTeamClaimV1(ctx, w, selected.LaunchID)
	if err != nil || !reflect.DeepEqual(got, original) {
		t.Fatal("selected chain differs", err)
	}
	for _, launch := range []string{other.LaunchID, "missing-team", "../foreign"} {
		if got, err := cold.ReadBuilderParallelTeamClaimV1(ctx, w, launch); err == nil || got.WorkflowID != "" {
			t.Fatal("invalid selected chain accepted", launch)
		}
	}
	if got, err := cold.ReadBuilderParallelTeamClaimV1(ctx, builderRootsSQLiteSHA("foreign"), selected.LaunchID); err == nil || got.WorkflowID != "" {
		t.Fatal("foreign workspace accepted")
	}
	if err = cold.Close(); err != nil {
		t.Fatal(err)
	}
	after, err := os.Lstat(path)
	if err != nil || !os.SameFile(info, after) || !info.ModTime().Equal(after.ModTime()) {
		t.Fatal("database changed", err)
	}
	actual, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(body, actual) {
		t.Fatal("database bytes changed", err)
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Lstat(path + suffix); !os.IsNotExist(err) {
			t.Fatal("unexpected cold sidecar", suffix, err)
		}
	}
}
