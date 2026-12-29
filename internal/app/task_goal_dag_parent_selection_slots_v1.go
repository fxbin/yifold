//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
)

// Derive the one stable counterpart slot using the existing B169/B185 owner
// framing. A filename is not evidence of a grant or authority.
func goalDAGParentSelectionSlotV1(a *goalDAGParentActivationV1, scoped bool) (string, error) {
	if a == nil || a.self != a || !a.used.Load() || a.origin.ID == "" || a.origin.ID != a.review.Graph.GoalID || !contract.ValidEvidenceDigest(a.parent.physical) {
		return "", ErrTaskConflict
	}
	if !scoped {
		return workflowsqlite.SharedModelOutputLedgerFilenameV1(string(a.origin.ID), a.parent.physical)
	}
	owner, e := canonicaljson.Fingerprint("yifold-scoped-permission-local-owner-scope-v1", struct {
		Physical string
		UID      uint64
	}{a.parent.physical, uint64(os.Geteuid())})
	if e != nil {
		return "", e
	}
	key, e := canonicaljson.Fingerprint("yifold-scoped-permission-owner-scope-v1", struct{ Owner, Kind, ID string }{owner, "goal", string(a.origin.ID)})
	if e != nil || !contract.ValidEvidenceDigest(key) {
		return "", ErrTaskConflict
	}
	return "scoped-permission-v1-" + strings.TrimPrefix(key, "sha256:") + ".db", nil
}

// Scope-only and budget-only native selection reject any preexisting unselected
// counterpart slot, including empty sidecars. Observe through the original
// directory descriptor and independently repin path/parent before returning.
// No cleanup, adoption or authority is derived from an absent file.
func goalDAGParentUnselectedLedgerAbsentV1(ctx context.Context, a *goalDAGParentActivationV1, selection task.GoalDAGParentNativeSelectionV1) error {
	if ctx == nil || ctx.Err() != nil || a == nil || selection.ScopedPermission == selection.SharedOutput || selection.Roster.GraphDigest != a.review.GraphDigest || !contract.ValidEvidenceDigest(selection.Roster.ParentMandateDigest) || a.parent.recheck() != nil {
		return ErrTaskConflict
	}
	name, e := goalDAGParentSelectionSlotV1(a, selection.SharedOutput)
	if e != nil || filepath.Base(name) != name {
		return ErrTaskConflict
	}
	pins, e := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || !goalDAGScopedSamePinsV1(a.dirs, pins) {
		return ErrTaskConflict
	}
	dir := filepath.Dir(a.parent.scope.databasePath(a.parent.hash))
	root, e := os.OpenRoot(dir)
	if e != nil {
		return ErrTaskConflict
	}
	info, e := root.Stat(".")
	if e != nil || !sameExperienceFileV1(info, pins[2]) {
		_ = root.Close()
		return ErrTaskConflict
	}
	check := func() error {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if ctx.Err() != nil {
				return ErrTaskConflict
			}
			if _, e := root.Lstat(name + suffix); !errors.Is(e, os.ErrNotExist) {
				return ErrTaskConflict
			}
		}
		return nil
	}
	e = check()
	after, ae := root.Stat(".")
	repin, re := goalDAGScopedParentDirsV1(a.parent)
	if e != nil || ae != nil || re != nil || !sameExperienceFileV1(info, after) || !goalDAGScopedSamePinsV1(a.dirs, repin) || a.parent.recheck() != nil || check() != nil {
		_ = root.Close()
		return ErrTaskConflict
	}
	if root.Close() != nil || ctx.Err() != nil {
		return ErrTaskConflict
	}
	return nil
}
