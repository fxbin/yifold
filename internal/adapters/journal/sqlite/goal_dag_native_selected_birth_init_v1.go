//go:build darwin || linux

// Exclusive fresh physical Journal initialization for the original selected
// Worker birth. Caller holds the original child workspace lease. Cooperative
// local owner: not a hostile concurrent same-UID pathname ABA defense.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

var ErrGoalDAGNativeSelectedInitUnconfirmedV1 = errors.New("original selected Journal initialization unconfirmed; preserve slot, no retry")

const nativeSelectedBirthJournalNameV1 = "runs.db"

func nativeSelectedInitDirV1(dir string, expected os.FileInfo, root *os.Root) bool {
	if expected == nil || root == nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return false
	}
	resolved, e := filepath.EvalSymlinks(dir)
	if e != nil || resolved != dir {
		return false
	}
	current, e := os.Lstat(dir)
	if e != nil || current.Mode() != (os.ModeDir|0700) || !os.SameFile(expected, current) || expected.Mode() != current.Mode() {
		return false
	}
	fd, e := root.Stat(".")
	if e != nil || fd.Mode() != current.Mode() || !os.SameFile(current, fd) {
		return false
	}
	st, ok := current.Sys().(*syscall.Stat_t)
	return ok && uint64(st.Uid) == uint64(os.Geteuid())
}
func nativeSelectedInitNamesV1(root *os.Root, created bool) error {
	d, e := root.Open(".")
	if e != nil {
		return e
	}
	rows, re := d.ReadDir(4097)
	ce := d.Close()
	if ce != nil || re != nil && !errors.Is(re, io.EOF) || len(rows) > 4096 {
		return errors.Join(ErrConflict, re, ce)
	}
	found := false
	for _, row := range rows {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			want := nativeSelectedBirthJournalNameV1 + suffix
			if strings.EqualFold(row.Name(), want) {
				if !created || suffix != "" || row.Name() != want || found {
					return ErrConflict
				}
				found = true
			}
		}
	}
	if found != created {
		return ErrConflict
	}
	return nil
}
func nativeSelectedInitFileV1(dir string, expected os.FileInfo, root *os.Root, f *os.File, zero bool) bool {
	if f == nil || !nativeSelectedInitDirV1(dir, expected, root) {
		return false
	}
	path := filepath.Join(dir, nativeSelectedBirthJournalNameV1)
	resolved, e := filepath.EvalSymlinks(path)
	if e != nil || resolved != path {
		return false
	}
	fromFD, e := f.Stat()
	if e != nil || fromFD.Mode() != 0600 || zero && fromFD.Size() != 0 {
		return false
	}
	st, ok := fromFD.Sys().(*syscall.Stat_t)
	if !ok || st.Nlink != 1 || uint64(st.Uid) != uint64(os.Geteuid()) {
		return false
	}
	name, e := root.Lstat(nativeSelectedBirthJournalNameV1)
	if e != nil || name.Mode() != fromFD.Mode() || !os.SameFile(fromFD, name) {
		return false
	}
	actual, e := os.Lstat(path)
	return e == nil && actual.Mode() == fromFD.Mode() && os.SameFile(fromFD, actual) && actual.Size() == fromFD.Size()
}

// InitializeGoalDAGNativeSelectedBirthJournalV1 creates exactly one private
// original runs.db in an existing pinned directory. It never adopts existing
// content or permits a Run. Unknown outcomes do not authorize any retry.
func InitializeGoalDAGNativeSelectedBirthJournalV1(ctx context.Context, dir string, expectedDir os.FileInfo) (GoalDAGNativeSelectedBirthPinV1, error) {
	return initializeGoalDAGNativeSelectedBirthJournalObservedV1(ctx, dir, expectedDir, nil)
}
func initializeGoalDAGNativeSelectedBirthJournalObservedV1(ctx context.Context, dir string, expectedDir os.FileInfo, observe func(string) error) (out GoalDAGNativeSelectedBirthPinV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || expectedDir == nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return out, ErrConflict
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return out, e
	}
	created := false
	finish := func(e error) {
		if e != nil {
			if created {
				out = GoalDAGNativeSelectedBirthPinV1{}
				retErr = errors.Join(retErr, ErrGoalDAGNativeSelectedInitUnconfirmedV1, e)
			} else {
				retErr = errors.Join(retErr, e)
			}
		}
	}
	defer func() { finish(root.Close()) }()
	if !nativeSelectedInitDirV1(dir, expectedDir, root) {
		return out, ErrConflict
	}
	if e = nativeSelectedInitNamesV1(root, false); e != nil {
		return out, e
	}
	df, e := root.Open(".")
	if e != nil {
		return out, e
	}
	defer func() { finish(df.Close()) }()
	info, e := df.Stat()
	if e != nil || !os.SameFile(info, expectedDir) || info.Mode() != expectedDir.Mode() || ctx.Err() != nil || !nativeSelectedInitDirV1(dir, expectedDir, root) {
		return out, ErrConflict
	}
	f, e := root.OpenFile(nativeSelectedBirthJournalNameV1, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return out, errors.Join(ErrConflict, e)
	}
	created = true
	defer func() { finish(f.Close()) }()
	fail := func(e error) (GoalDAGNativeSelectedBirthPinV1, error) {
		return GoalDAGNativeSelectedBirthPinV1{}, errors.Join(ErrGoalDAGNativeSelectedInitUnconfirmedV1, e)
	}
	if !nativeSelectedInitFileV1(dir, expectedDir, root, f, true) {
		return fail(ErrConflict)
	}
	// Persist the exclusive name before attempting the initialized schema.
	if e = f.Sync(); e != nil {
		return fail(e)
	}
	if e = df.Sync(); e != nil {
		return fail(e)
	}
	if observe != nil {
		if e = observe("after_exclusive"); e != nil {
			return fail(e)
		}
	}
	if ctx.Err() != nil || !nativeSelectedInitFileV1(dir, expectedDir, root, f, true) || nativeSelectedInitNamesV1(root, true) != nil {
		return fail(ErrConflict)
	}
	path := filepath.Join(dir, nativeSelectedBirthJournalNameV1)
	ro := readOnlyDSN(path)
	if !strings.HasSuffix(ro, "?mode=ro") {
		return fail(ErrConflict)
	}
	// The already exclusively-created retained FD/pin must still be exact.
	// SQLite mode=rw never silently creates a missing replacement path.
	db, e := sql.Open("sqlite", strings.TrimSuffix(ro, "?mode=ro")+"?mode=rw&_txlock=immediate")
	if e != nil {
		return fail(e)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	j := &Journal{db: db}
	closed := false
	defer func() {
		if !closed {
			finish(j.Close())
		}
	}()
	rows, e := db.QueryContext(ctx, "PRAGMA database_list")
	if e != nil {
		return fail(e)
	}
	var main int
	for rows.Next() {
		var n int
		var name, actual string
		if e = rows.Scan(&n, &name, &actual); e != nil || name != "main" || actual != path || n != 0 {
			_ = rows.Close()
			return fail(errors.Join(ErrConflict, e))
		}
		main++
	}
	if e = errors.Join(rows.Err(), rows.Close()); e != nil || main != 1 || !nativeSelectedInitFileV1(dir, expectedDir, root, f, true) || ctx.Err() != nil {
		return fail(errors.Join(ErrConflict, e))
	}
	// Only the known existing schema initializer on this fresh zero inode.
	// No public generic Journal Open/Boot or provider is involved.
	if e = j.migrate(ctx); e != nil {
		return fail(e)
	}
	if !nativeSelectedInitFileV1(dir, expectedDir, root, f, false) || ctx.Err() != nil {
		return fail(ErrConflict)
	}
	if observe != nil {
		if e = observe("after_schema"); e != nil {
			return fail(e)
		}
	}
	e = j.Close()
	closed = true
	if e != nil {
		return fail(e)
	}
	if !nativeSelectedInitFileV1(dir, expectedDir, root, f, false) || nativeSelectedInitNamesV1(root, true) != nil || ctx.Err() != nil {
		return fail(ErrConflict)
	}
	if e = f.Sync(); e != nil {
		return fail(e)
	}
	if e = df.Sync(); e != nil {
		return fail(e)
	}
	final, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !os.SameFile(final.Directory, expectedDir) {
		return fail(errors.Join(ErrConflict, e))
	}
	fi, e := f.Stat()
	if e != nil || !os.SameFile(fi, final.File) || fi.Mode() != final.File.Mode() || fi.Size() != final.File.Size() {
		return fail(errors.Join(ErrConflict, e))
	}
	// Independent immutable strict native base schema, original table empty.
	cold, e := OpenBuilderJoinColdV1(ctx, path, final.File)
	if e != nil {
		return fail(e)
	}
	tx, e := cold.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if e != nil {
		return fail(errors.Join(e, cold.Close()))
	}
	e = nativeSelectedBirthSchemaV1(ctx, tx, false)
	if e == nil {
		e = nativeSelectedBirthCountV1(ctx, tx, 0)
	}
	e = errors.Join(e, tx.Rollback(), cold.Close())
	if e != nil {
		return fail(e)
	}
	after, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !nativeSelectedBirthSameV1(final, after, true) || !nativeSelectedInitFileV1(dir, expectedDir, root, f, false) || ctx.Err() != nil {
		return fail(errors.Join(ErrConflict, e))
	}
	if observe != nil {
		if e = observe("after_cold"); e != nil {
			return fail(e)
		}
	}
	last, e := nativeSelectedBirthObserveV1(path, true)
	if e != nil || !nativeSelectedBirthSameV1(after, last, true) || ctx.Err() != nil || !nativeSelectedInitFileV1(dir, expectedDir, root, f, false) || nativeSelectedInitNamesV1(root, true) != nil {
		return fail(errors.Join(ErrConflict, e))
	}
	out = last
	return out, nil
}
