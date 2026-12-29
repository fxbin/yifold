// Cold upgrade guard: saved definitions are not execution history. Any event
// in the parent scope, including an orphan marker, blocks new DAG admission.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
)

const goalDAGParentMaxDefinitionsV1 = 256

// RequireColdGoalDAGParentWorkflowHistoryClearV1 accepts an exact absent DB
// (expected nil, no sidecars) or the original pinned strict schema2 DB with
// zero events. It never opens a mutable connection, initializes a schema,
// checkpoints WAL, or reads event payloads.
func RequireColdGoalDAGParentWorkflowHistoryClearV1(ctx context.Context, path string, expected os.FileInfo, workspace string) (err error) {
	if ctx == nil || ctx.Err() != nil || !filepath.IsAbs(path) || filepath.Clean(path) != path || !contract.ValidEvidenceDigest(workspace) {
		return workflow.ErrConflict
	}
	if expected == nil {
		dir := filepath.Dir(path)
		resolved, e := filepath.EvalSymlinks(dir)
		if e != nil || resolved != dir {
			return errors.Join(workflow.ErrConflict, e)
		}
		before, e := os.Lstat(dir)
		if e != nil || !before.IsDir() {
			return errors.Join(workflow.ErrConflict, e)
		}
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !errors.Is(e, os.ErrNotExist) {
				return errors.Join(workflow.ErrConflict, e)
			}
		}
		after, e := os.Lstat(dir)
		if e != nil || !sameColdWorkflowFileV1(before, after) || ctx.Err() != nil {
			return errors.Join(workflow.ErrConflict, e, ctx.Err())
		}
		return nil
	}
	before, e := observeColdWorkflowFilesV1(path)
	// Existing cold observation admits a stable regular empty WAL and its
	// regular SHM (if any); it rejects pending WAL contents and orphan SHM.
	if e != nil || !sameColdWorkflowFileV1(before.database, expected) {
		return errors.Join(workflow.ErrConflict, e)
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return e
	}
	db.SetMaxOpenConns(1)
	defer func() {
		ce := db.Close()
		after, ae := observeColdWorkflowFilesV1(path)
		if ce != nil || ae != nil || !before.same(after) || ctx.Err() != nil {
			err = errors.Join(err, workflow.ErrConflict, ce, ae, ctx.Err())
		}
	}()
	tx, e := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyGoalDAGWorkflowSchemaV1(ctx, tx); e != nil {
		return e
	}
	var migrations int
	if e = tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM (SELECT 1 FROM schema_migrations LIMIT 3)`).Scan(&migrations); e != nil || migrations != 2 {
		return errors.Join(workflow.ErrConflict, e)
	}
	var events bool
	if e = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM workflow_events LIMIT 1)`).Scan(&events); e != nil || events {
		return errors.Join(workflow.ErrConflict, e)
	}
	// Bounded metadata only, not definition bodies; no definition is treated as
	// execution authority. Unknown/malformed indexes are a conservative HOLD.
	rows, e := tx.QueryContext(ctx, `SELECT CASE WHEN length(workspace_hash)<=71 THEN workspace_hash ELSE NULL END,CASE WHEN length(definition_id)<=128 THEN definition_id ELSE NULL END,revision,CASE WHEN length(artifact_sha256)<=71 THEN artifact_sha256 ELSE NULL END,artifact_bytes FROM workflow_definitions ORDER BY workspace_hash,definition_id,revision LIMIT ?`, goalDAGParentMaxDefinitionsV1+1)
	if e != nil {
		return e
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		var scope string
		var ref workflow.DefinitionRef
		if e = rows.Scan(&scope, &ref.ID, &ref.Revision, &ref.Artifact.SHA256, &ref.Artifact.Bytes); e != nil {
			return e
		}
		count++
		ref.Artifact.MediaType = "application/json"
		if count > goalDAGParentMaxDefinitionsV1 || scope != workspace || ref.Validate() != nil {
			return workflow.ErrConflict
		}
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil {
		return e
	}
	if e = tx.Rollback(); e != nil {
		return e
	}
	return ctx.Err()
}
