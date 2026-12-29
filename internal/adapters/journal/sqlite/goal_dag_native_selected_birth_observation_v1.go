//go:build darwin || linux

// Strict original native selected Journal namespace observations. No file
// creation, schema migration, append, recovery or authorization. Caller owns
// original physical scope and rechecks its live mandate independently.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/domain"
)

// Keep the original private directory FD pinned throughout the observation.
// Reuse B274's exact literal bounded, case-fold alias-sensitive namespace
// check rather than interpreting one pathname or omitted sidecars as absence.
func withNativeSelectedBirthNamespaceV1(ctx context.Context, dir string, expectedDir os.FileInfo, present bool, observe func() error) (retErr error) {
	if ctx == nil || ctx.Err() != nil || expectedDir == nil || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return ErrConflict
	}
	root, e := os.OpenRoot(dir)
	if e != nil {
		return e
	}
	defer func() { retErr = errors.Join(retErr, root.Close()) }()
	before, e := root.Stat(".")
	if e != nil || !nativeSelectedInitDirV1(dir, expectedDir, root) {
		return ErrConflict
	}
	check := func() error {
		if ctx.Err() != nil || !nativeSelectedInitDirV1(dir, expectedDir, root) {
			return ErrConflict
		}
		if e := nativeSelectedInitNamesV1(root, present); e != nil {
			return e
		}
		held, e := root.Stat(".")
		if e != nil || !os.SameFile(before, held) || before.Mode() != held.Mode() || before.Size() != held.Size() || !before.ModTime().Equal(held.ModTime()) {
			return ErrConflict
		}
		return nil
	}
	if e = check(); e != nil {
		return e
	}
	if observe != nil {
		if e = observe(); e != nil {
			return e
		}
	}
	return check()
}

// RequireAbsentGoalDAGNativeSelectedBirthJournalV1 observes exact absence of
// the literal Journal and all case variants/sidecars. No initializer is
// invoked; a valid absence proof is not a reservation or a permission.
func RequireAbsentGoalDAGNativeSelectedBirthJournalV1(ctx context.Context, dir string, expectedDir os.FileInfo) error {
	return withNativeSelectedBirthNamespaceV1(ctx, dir, expectedDir, false, nil)
}

func validNativeSelectedBirthObservationPathV1(path string) bool {
	return filepath.IsAbs(path) && filepath.Clean(path) == path && filepath.Base(path) == nativeSelectedBirthJournalNameV1
}

// RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1 re-observes the exact
// original B274 initialized pin, strict native schema and zero events. It
// never creates a database, accepts a generic hot store or grants a birth.
func RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1) error {
	if !validNativeSelectedBirthObservationPathV1(path) || pin.File == nil || pin.Directory == nil {
		return ErrConflict
	}
	return withNativeSelectedBirthNamespaceV1(ctx, filepath.Dir(path), pin.Directory, true, func() error {
		before, e := nativeSelectedBirthObserveV1(path, true)
		if e != nil || !nativeSelectedBirthSameV1(before, pin, true) {
			return errors.Join(ErrConflict, e)
		}
		j, e := OpenBuilderJoinColdV1(ctx, path, before.File)
		if e != nil {
			return e
		}
		tx, e := j.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if e != nil {
			return errors.Join(e, j.Close())
		}
		e = nativeSelectedBirthSchemaV1(ctx, tx, false)
		if e == nil {
			e = nativeSelectedBirthCountV1(ctx, tx, 0)
		}
		e = errors.Join(e, tx.Rollback(), j.Close())
		after, oe := nativeSelectedBirthObserveV1(path, true)
		if !nativeSelectedBirthSameV1(before, after, true) || !nativeSelectedBirthSameV1(after, pin, true) || ctx.Err() != nil {
			return errors.Join(ErrConflict, e, oe, ctx.Err())
		}
		return errors.Join(e, oe)
	})
}

// ReadColdGoalDAGNativeSelectedBirthPairOwnedV1 strengthens the existing B263
// exact pair facts with the literal bounded original namespace observation.
// Caller must independently prove current live owner; this remains cold proof.
func ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(ctx context.Context, path string, pin GoalDAGNativeSelectedBirthPinV1, expected [2]domain.Event, route domain.GoalDAGPermissionRouteV1) (out [2]domain.Event, err error) {
	if !validNativeSelectedBirthObservationPathV1(path) || pin.File == nil || pin.Directory == nil {
		return out, ErrConflict
	}
	err = withNativeSelectedBirthNamespaceV1(ctx, filepath.Dir(path), pin.Directory, true, func() error {
		var e error
		out, e = ReadColdGoalDAGNativeSelectedBirthPairV1(ctx, path, pin, expected, route)
		return e
	})
	if err != nil {
		return [2]domain.Event{}, err
	}
	return out, nil
}
