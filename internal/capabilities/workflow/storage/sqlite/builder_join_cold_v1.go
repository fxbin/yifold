package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
)

// OpenBuilderJoinColdV1 opens only a checkpointed existing workflow database
// with the caller's original physical pin. No WAL/SHM creation or migration;
// the caller also rechecks the physical database/sidecars after replay.
func OpenBuilderJoinColdV1(ctx context.Context, path string, expected os.FileInfo) (*BuilderJoinColdV1, error) {
	if ctx == nil || ctx.Err() != nil || expected == nil {
		return nil, workflow.ErrConflict
	}
	before, e := coldDefinitionFile(path)
	if e != nil || !os.SameFile(before, expected) || before.Mode() != expected.Mode() || before.Size() != expected.Size() || !before.ModTime().Equal(expected.ModTime()) {
		return nil, workflow.ErrConflict
	}
	db, e := sql.Open("sqlite", sqliteDSN(path, "mode=ro&immutable=1"))
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	fail := func(e error) (*BuilderJoinColdV1, error) { return nil, errors.Join(e, db.Close()) }
	if e = db.PingContext(ctx); e != nil {
		return fail(e)
	}
	after, e := coldDefinitionFile(path)
	if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return fail(workflow.ErrConflict)
	}
	return &BuilderJoinColdV1{db: db}, nil
}

// BuilderJoinColdV1 has only exact reservation read and close methods. There
// is no generic Store capable of reopening the old mode=ro WAL path.
type BuilderJoinColdV1 struct{ db *sql.DB }

func (c *BuilderJoinColdV1) Close() error { return c.db.Close() }
func (c *BuilderJoinColdV1) ReadBuilderAgentParallelRootsV1(ctx context.Context, workspace, launch string) (workflow.BuilderAgentParallelRootsReservationV1, error) {
	var zero workflow.BuilderAgentParallelRootsReservationV1
	if ctx == nil || ctx.Err() != nil || c == nil || c.db == nil {
		return zero, workflow.ErrConflict
	}
	tx, e := c.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return zero, e
	}
	defer tx.Rollback()
	r, e := readBuilderAgentParallelRootsInTxV1(ctx, tx, workspace, launch)
	if e != nil {
		return zero, e
	}
	if e = tx.Rollback(); e != nil {
		return zero, e
	}
	return r, nil
}
