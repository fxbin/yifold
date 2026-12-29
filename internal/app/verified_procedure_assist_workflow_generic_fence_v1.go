package app

import (
	"context"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"os"
	"path/filepath"
	"strings"
)

// The selected procedure shares the ordinary reviewed ID namespace. Only
// a physically observed, strictly replayed schema13 marker triggers early
// denial; ordinary, missing and hot legacy chains keep their existing reader.
// This immutable observation does not open a writable Store, create a lock,
// or confer authority. Unknown chains still pass through the central replay
// fence and storage-level special-mode rejection.
func rejectGenericVerifiedProcedureAssistWorkflowV1(ctx context.Context, scope WorkflowScope, hash string, id workflow.ID) error {
	if !strings.HasPrefix(string(id), limitedReviewedPrefix) {
		return nil
	}
	path := workflowDBPath(scope.StateDir, hash)
	original, err := os.Lstat(path)
	if err != nil || !original.Mode().IsRegular() {
		return nil
	}
	// Existing state root may use the standard macOS /var alias. Resolve the
	// already observed file, never follow a different final file object.
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	pin, err := os.Lstat(resolved)
	if err != nil || !os.SameFile(original, pin) {
		return nil
	}
	chain, err := workflowsqlite.ReadColdWorkflowChainV1(ctx, resolved, pin, hash, id, nil)
	if err == nil && chain.Snapshot != nil && chain.Snapshot.VerifiedProcedureAssistIntent != nil {
		return ErrWorkflowRunControlled
	}
	return nil
}
