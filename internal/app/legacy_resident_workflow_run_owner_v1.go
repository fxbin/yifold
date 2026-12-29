//go:build darwin || linux

package app

import (
	"context"
	"errors"
	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/domain"
	"os"
)

func legacyResidentSameOriginalPinV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}

// The original SQLite shared-memory file carries volatile reader bookkeeping.
// It retains its original inode, full mode and exact size; only its mtime is
// allowed to change. The durable main/WAL and directory pins remain exact.
func legacyResidentSameOriginalSHMV1(a, b os.FileInfo) bool {
	return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == 32768 && b.Size() == 32768
}

func legacyResidentHotObserveV1(path string) (legacyResidentOpenV1, func() error, error) {
	pin, err := journalsqlite.ObserveLegacyWorkflowOriginalJournalPinV1(path)
	if err != nil {
		return nil, nil, err
	}
	compatible := func(fresh journalsqlite.LegacyWorkflowOriginalJournalPinV1) bool {
		// The observer itself requires exact canonical path, original regular
		// same-UID/single-link files and known WAL/SHM sizes/modes.
		return legacyResidentSameOriginalPinV1(pin.File, fresh.File) &&
			legacyResidentSameOriginalPinV1(pin.Directory, fresh.Directory) &&
			legacyResidentSameOriginalPinV1(pin.WAL, fresh.WAL) &&
			legacyResidentSameOriginalSHMV1(pin.SHM, fresh.SHM)
	}
	require := func() error {
		fresh, err := journalsqlite.ObserveLegacyWorkflowOriginalJournalPinV1(path)
		if err != nil || !compatible(fresh) {
			return errors.Join(ErrWorkflowRunControlled, err)
		}
		return nil
	}
	return func(ctx context.Context, workspace string, events []domain.Event, requireLease func() error) (legacyResidentPinnedJournalV1, error) {
		if requireLease == nil {
			return nil, ErrWorkflowRunControlled
		}
		if err := requireLease(); err != nil {
			return nil, err
		}
		fresh, err := journalsqlite.ObserveLegacyWorkflowOriginalJournalPinV1(path)
		if err != nil || !compatible(fresh) {
			return nil, errors.Join(ErrWorkflowRunControlled, err)
		}
		if err = requireLease(); err != nil {
			return nil, err
		}
		// The strict B395 pre-open check still compares all current metadata.
		// Refresh only the same physical SHM's operational mtime in this local
		// copy while both original leases are held. Never replace captured pins.
		openPin := pin
		openPin.SHM = fresh.SHM
		return journalsqlite.OpenLegacyWorkflowOriginalPinnedJournalV1(ctx, path, openPin, workspace, events, requireLease)
	}, require, nil
}
