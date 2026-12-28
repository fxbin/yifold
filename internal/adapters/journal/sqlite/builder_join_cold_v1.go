// Checkpointed original Join Journal only; no WAL recovery or SHM creation.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
)

func coldBuilderJoinJournalFileV1(path string) (os.FileInfo, error) {
	invalid := errors.New("checkpointed original Join journal required")
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, invalid
	}
	if _, e := os.Lstat(path + "-journal"); !os.IsNotExist(e) {
		return nil, invalid
	}
	if wal, e := os.Lstat(path + "-wal"); !os.IsNotExist(e) && (e != nil || !wal.Mode().IsRegular() || wal.Size() != 0) {
		return nil, invalid
	}
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, invalid
	}
	return info, nil
}

// OpenBuilderJoinColdV1 opens the caller-pinned existing checkpointed Journal
// without sidecar writes. The caller also pins all physical paths and checks
// no data changed after replay; an uncheckpointed WAL is never ignored.
func OpenBuilderJoinColdV1(ctx context.Context, path string, expected os.FileInfo) (*Journal, error) {
	if ctx == nil || ctx.Err() != nil || expected == nil {
		return nil, ErrConflict
	}
	before, e := coldBuilderJoinJournalFileV1(path)
	if e != nil || !os.SameFile(before, expected) || before.Mode() != expected.Mode() || before.Size() != expected.Size() || !before.ModTime().Equal(expected.ModTime()) {
		return nil, ErrConflict
	}
	db, e := sql.Open("sqlite", readOnlyDSN(path)+"&immutable=1")
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1)
	fail := func(e error) (*Journal, error) { return nil, errors.Join(e, db.Close()) }
	if e = db.PingContext(ctx); e != nil {
		return fail(e)
	}
	after, e := coldBuilderJoinJournalFileV1(path)
	if e != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) || ctx.Err() != nil {
		return fail(ErrConflict)
	}
	return &Journal{db: db}, nil
}
