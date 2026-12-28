package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
)

// existingTaskSchemaQueryerV1 accepts a connection or one authoritative transaction.
type existingTaskSchemaQueryerV1 interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

// SQLite retains these exact SQL definitions from the original schema. No new
// statement is executed here; the optional existing issue guard is recognized.
const existingTaskTableSQLV1 = `CREATE TABLE tasks (
			id TEXT PRIMARY KEY,
			revision INTEGER NOT NULL CHECK (revision > 0),
			body BLOB NOT NULL
		)`
const existingTaskAssignmentsSQLV1 = `CREATE TABLE assignments (
			task_id TEXT NOT NULL REFERENCES tasks(id),
			id TEXT NOT NULL,
			run_id TEXT NOT NULL UNIQUE,
			task_revision INTEGER NOT NULL CHECK (task_revision > 0),
			body BLOB NOT NULL,
			PRIMARY KEY (task_id, id),
			UNIQUE (task_id, task_revision)
		)`

func verifyExistingTaskSchema(ctx context.Context, q existingTaskSchemaQueryerV1) error {
	if ctx == nil || ctx.Err() != nil || q == nil {
		return task.ErrConflict
	}
	var version int
	if e := q.QueryRowContext(ctx, "PRAGMA main.user_version").Scan(&version); e != nil || version != schemaVersion {
		return errors.Join(task.ErrConflict, e)
	}
	type object struct {
		kind, table string
		sql         sql.NullString
	}
	plain := func(v string) sql.NullString { return sql.NullString{String: v, Valid: true} }
	objects := map[string]object{
		"tasks":                          {"table", "tasks", plain(existingTaskTableSQLV1)},
		"assignments":                    {"table", "assignments", plain(existingTaskAssignmentsSQLV1)},
		"sqlite_autoindex_tasks_1":       {"index", "tasks", sql.NullString{}},
		"sqlite_autoindex_assignments_1": {"index", "assignments", sql.NullString{}},
		"sqlite_autoindex_assignments_2": {"index", "assignments", sql.NullString{}},
		"sqlite_autoindex_assignments_3": {"index", "assignments", sql.NullString{}},
		"tasks_guard_issue_source_v2":    {"trigger", "tasks", plain(strings.Replace(strings.TrimSuffix(strings.TrimSpace(guardIssueSource), ";"), "CREATE TRIGGER IF NOT EXISTS ", "CREATE TRIGGER ", 1))},
	}
	// Extra triggers, indexes, views, tables and unrecognizable schema text
	// must not obtain authority in these dedicated existing-only transactions.
	rows, e := q.QueryContext(ctx, "SELECT type,name,tbl_name,sql FROM main.sqlite_schema ORDER BY name LIMIT 8")
	if e != nil {
		return e
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var kind, name, table string
		var def sql.NullString
		if e = rows.Scan(&kind, &name, &table, &def); e != nil {
			return e
		}
		want, ok := objects[name]
		if !ok || seen[name] || kind != want.kind || table != want.table || def != want.sql {
			return task.ErrConflict
		}
		seen[name] = true
	}
	if e = rows.Err(); e != nil {
		return e
	}
	for name := range objects {
		if name != "tasks_guard_issue_source_v2" && !seen[name] {
			return task.ErrConflict
		}
	}
	return ctx.Err()
}

// OpenExistingPinned opens only an already existing exact SQLite file in rw
// mode. The caller holds the original pinned workspace lease/private geometry.
// Unlike generic Open, it never creates a directory, database or schema.
func OpenExistingPinned(ctx context.Context, path string, expected os.FileInfo) (*Store, error) {
	if ctx == nil || ctx.Err() != nil || expected == nil || !expected.Mode().IsRegular() || !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, task.ErrConflict
	}
	before, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, expected) || before.Mode() != expected.Mode() {
		return nil, errors.Join(task.ErrConflict, e)
	}
	query := url.Values{"mode": {"rw"}, "_pragma": {"busy_timeout(5000)", "foreign_keys(ON)"}}
	db, e := sql.Open("sqlite", sqliteDSN(path, query.Encode()))
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	store := &Store{db: db}
	failure := func(e error) (*Store, error) { return nil, errors.Join(task.ErrConflict, e, store.Close()) }
	if e = verifyExistingTaskSchema(ctx, db); e != nil {
		return failure(e)
	}
	after, e := coldTaskFile(path)
	if e != nil || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return failure(errors.Join(e, ctx.Err()))
	}
	return store, nil
}

// CreateExistingGoalFollowupV1 performs one ordinary INSERT after rechecking
// the exact historic aggregate parent/children and schema in that transaction.
// The prior independent creation receipt is deliberately not this transaction.
func (store *Store) CreateExistingGoalFollowupV1(ctx context.Context, current, expectedParent task.Task, acceptedAt, deadline time.Time) error {
	if ctx == nil || ctx.Err() != nil || acceptedAt.IsZero() || acceptedAt.Location() != time.UTC || deadline.Location() != time.UTC || !deadline.After(acceptedAt) || current.CreatedAt.Before(acceptedAt) || !current.CreatedAt.Before(deadline) || task.ValidateGoalAggregateParentV1(current) != nil || expectedParent.SchemaVersion != task.GoalAggregateAcceptedSchemaVersionV1 ||
		current.ID == expectedParent.ID || current.WorkspaceHash != expectedParent.WorkspaceHash {
		return task.ErrConflict
	}
	tx, e := store.db.BeginTx(ctx, nil)
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = verifyExistingTaskSchema(ctx, tx); e != nil {
		return e
	}
	parent, _, e := readGoalAggregateRowV1(ctx, tx, expectedParent.ID)
	if e != nil || !reflect.DeepEqual(parent, expectedParent) {
		return errors.Join(task.ErrConflict, e)
	}
	if e = verifyGoalAggregateChildPinsV1(ctx, tx, parent); e != nil {
		return e
	}
	for _, p := range parent.GoalAggregateAcceptance.Children {
		if p.TaskID == current.ID {
			return task.ErrConflict
		}
	}
	raw, e := json.Marshal(current)
	if e != nil {
		return e
	}
	// The exact original decision cannot expire while checking schema/source
	// inside this transaction, before the only INSERT is attempted.
	now := time.Now().UTC()
	if ctx.Err() != nil || now.Before(current.CreatedAt) || !now.Before(deadline) {
		return task.ErrConflict
	}
	result, e := tx.ExecContext(ctx, "INSERT INTO tasks (id, revision, body) VALUES (?, ?, ?)", current.ID, current.Revision, raw)
	if e != nil {
		return e
	}
	n, e := result.RowsAffected()
	if e != nil || n != 1 {
		return errors.Join(task.ErrConflict, e)
	}
	return tx.Commit()
}
