//go:build darwin

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	hostctrl "github.com/fxbin/yifold/internal/app/internal/host"
)

type residentStatusFile struct {
	raw  []byte
	info os.FileInfo
}

// residentStatusReadFile reads only one exact known private receipt, with the original bounded physical checks.
func residentStatusReadFile(root *os.Root, name string, limit int64) (residentStatusFile, error) {
	before, err := root.Lstat(name)
	if errors.Is(err, os.ErrNotExist) {
		return residentStatusFile{}, nil
	}
	if err != nil || !residentPrivateFile(before) || before.Size() < 0 || before.Size() > limit {
		return residentStatusFile{}, ErrResidentHostOwnerUnknown
	}
	raw, err := hostctrl.ReadReceipt(root, name, limit)
	after, e := root.Lstat(name)
	if err != nil || e != nil || !residentPrivateFile(after) || !os.SameFile(before, after) || before.Mode() != after.Mode() || before.Size() != after.Size() ||
		!before.ModTime().Equal(after.ModTime()) || int64(len(raw)) != after.Size() {
		return residentStatusFile{}, ErrResidentHostOwnerUnknown
	}
	return residentStatusFile{raw, after}, nil
}

func (f residentStatusFile) same(other residentStatusFile) bool {
	if f.info == nil || other.info == nil {
		return f.info == nil && other.info == nil
	}
	return os.SameFile(f.info, other.info) && f.info.Mode() == other.info.Mode() && f.info.Size() == other.info.Size() &&
		f.info.ModTime().Equal(other.info.ModTime()) && bytes.Equal(f.raw, other.raw)
}

const (
	residentStatusSelection = iota
	residentStatusLaunch
	residentStatusOwner
	residentStatusLocal
	residentStatusResult
	residentStatusGlobal
	residentStatusLock
	residentStatusFileCount
)

type residentStatusSample struct {
	files     [residentStatusFileCount]residentStatusFile
	selection *RuntimeHostSelectedTask
}

func readResidentStatusSample(base, host *os.Root, id string) (residentStatusSample, error) {
	var s residentStatusSample
	for i, spec := range []struct {
		name  string
		limit int64
	}{
		{hostctrl.SelectionFile, 512}, {residentLaunchReceipt, residentReceiptMax}, {residentOwnerReceiptV1, residentOwnerReceiptMaxV1},
		{residentDispatchReceipt, residentReceiptMax}, {residentResultReceipt, residentReceiptMax},
	} {
		f, e := residentStatusReadFile(host, spec.name, spec.limit)
		if e != nil {
			return residentStatusSample{}, e
		}
		s.files[i] = f
	}
	if s.files[residentStatusSelection].info != nil {
		selection, e := hostctrl.ReadSelection(host, id)
		if e != nil || selection == nil {
			return residentStatusSample{}, ErrResidentHostOwnerUnknown
		}
		// Require the exact same canonical bytes as the bounded physical sample, not a newer selection.
		want, e := json.Marshal(struct {
			HostID string `json:"host_id"`
			RuntimeHostSelectedTask
		}{id, *selection})
		if e != nil || !bytes.Equal(want, s.files[residentStatusSelection].raw) {
			return residentStatusSample{}, ErrResidentHostOwnerUnknown
		}
		s.selection = selection
		global, e := residentStatusReadFile(base, residentSelectionClaimName(*selection), residentReceiptMax)
		if e != nil {
			return residentStatusSample{}, e
		}
		s.files[residentStatusGlobal] = global
	}
	if s.files[residentStatusOwner].info != nil {
		f, e := residentStatusReadFile(base, residentOwnerLockV1, 0)
		if e != nil {
			return residentStatusSample{}, e
		}
		s.files[residentStatusLock] = f
	}
	return s, nil
}

func (s residentStatusSample) same(other residentStatusSample) bool {
	for i, f := range s.files {
		if !f.same(other.files[i]) {
			return false
		}
	}
	return true
}

func projectResidentStatus(scope RuntimeHostControlScope, view ResidentHostDispatchStatus, s residentStatusSample) ResidentHostDispatchStatus {
	f := s.files
	view.Status = "unconfirmed"
	view.ReceiptDiagnostic = ""
	if f[residentStatusLaunch].info == nil {
		if f[residentStatusOwner].info == nil && f[residentStatusLocal].info == nil && f[residentStatusGlobal].info == nil && f[residentStatusResult].info == nil {
			view.Status = "not_observed"
		}
		return view
	}
	var attempt ResidentHostLaunchAttempt
	if json.Unmarshal(f[residentStatusLaunch].raw, &attempt) != nil || s.selection == nil || attempt.HostID != view.HostID || attempt.Selection != *s.selection ||
		attempt.ScopeDigest != residentDigest([]byte("yifold-resident-scope-v1\x00"+scope.Workspace+"\x00"+scope.StateDir)) {
		return view
	}
	canonical, e := residentAttemptBytes(attempt)
	if e != nil || !bytes.Equal(canonical, f[residentStatusLaunch].raw) {
		return view
	}
	view.Selection = s.selection
	view.AttemptDigest = residentDigest(canonical)
	if f[residentStatusOwner].info != nil {
		owner, e := decodeResidentOwner(f[residentStatusOwner].raw)
		if e != nil || f[residentStatusLock].info == nil || owner.HostID != view.HostID || owner.Selection != attempt.Selection ||
			owner.AttemptDigest != view.AttemptDigest || !ownerRecordScopeMatches(owner, scope, f[residentStatusLock].info) {
			return view
		}
		view.OwnerRecorded = true
	}
	global, local, result := f[residentStatusGlobal], f[residentStatusLocal], f[residentStatusResult]
	if global.info == nil {
		if local.info == nil && result.info == nil {
			view.Status = "launch_recorded"
		} else {
			view.ReceiptDiagnostic = "missing_global_claim"
		}
		return view
	}
	if string(global.raw) != view.AttemptDigest || !view.OwnerRecorded {
		if view.OwnerRecorded {
			view.ReceiptDiagnostic = "global_claim_mismatch"
		}
		return view
	}
	if local.info == nil {
		if result.info == nil {
			view.Status = "global_claim_recorded"
		} else {
			view.ReceiptDiagnostic = "missing_local_claim"
		}
		return view
	}
	if string(local.raw) != view.AttemptDigest {
		view.ReceiptDiagnostic = "local_claim_mismatch"
		return view
	}
	if result.info == nil {
		view.Status = "dispatch_recorded"
		return view
	}
	var r residentHostResult
	if json.Unmarshal(result.raw, &r) != nil || r.AttemptDigest != view.AttemptDigest || r.ExitCode < 0 || r.ExitCode > 8 {
		view.ReceiptDiagnostic = "invalid_result_receipt"
		return view
	}
	want, e := json.Marshal(r)
	if e != nil || !bytes.Equal(want, result.raw) {
		view.ReceiptDiagnostic = "invalid_result_receipt"
		return view
	}
	view.Status = "result_recorded"
	view.ResultExitCode = &r.ExitCode
	return view
}

// InspectResidentHostDispatchStatus reads only original durable facts on the exact
// physical scope. It never opens the Task/Workflow/Run database or observes the process.
func (Service) InspectResidentHostDispatchStatus(ctx context.Context, workspace, state, id string) (ResidentHostDispatchStatus, error) {
	if err := ctx.Err(); err != nil {
		return ResidentHostDispatchStatus{}, err
	}
	if !filepath.IsAbs(workspace) || filepath.Clean(workspace) != workspace || !filepath.IsAbs(state) || filepath.Clean(state) != state || !ValidRuntimeHostControlID(id) {
		return ResidentHostDispatchStatus{}, ErrResidentHostStatusScope
	}
	scope, err := ResolveRuntimeHostControlScope(workspace, state)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state {
		return ResidentHostDispatchStatus{}, ErrResidentHostStatusScope
	}
	view := ResidentHostDispatchStatus{HostID: id, WorkspaceHash: residentDigest([]byte(scope.Workspace)), Status: "unconfirmed"}
	base, baseInfo, err := openResidentBase(scope, false)
	if errors.Is(err, os.ErrNotExist) {
		// Double observe genuine absence and stable physical scope. No directory is created.
		check, _, e := openResidentBase(scope, false)
		if check != nil {
			_ = check.Close()
		}
		if errors.Is(e, os.ErrNotExist) && scope.RuntimeHostWorkspaceUnchanged() {
			view.Status = "not_observed"
		}
		return view, ctx.Err()
	}
	if err != nil {
		return view, ctx.Err()
	}
	defer base.Close()
	host, hostInfo, err := OpenRuntimeHostPrivateDirectory(base, id)
	if errors.Is(err, os.ErrNotExist) {
		check, info, e := openResidentBase(scope, false)
		if e == nil {
			defer check.Close()
			if os.SameFile(baseInfo, info) {
				_, e = check.Lstat(id)
				if errors.Is(e, os.ErrNotExist) {
					view.Status = "not_observed"
				}
			}
		}
		return view, ctx.Err()
	}
	if err != nil || !residentPrivateDir(hostInfo) {
		if host != nil {
			_ = host.Close()
		}
		return view, ctx.Err()
	}
	defer host.Close()
	first, e := readResidentStatusSample(base, host, id)
	if e != nil {
		return view, ctx.Err()
	}
	if e = ctx.Err(); e != nil {
		return ResidentHostDispatchStatus{}, e
	}
	second, e := readResidentStatusSample(base, host, id)
	if e != nil || !first.same(second) {
		return view, ctx.Err()
	}
	reopened, info, e := openResidentBase(scope, false)
	if e != nil {
		return view, ctx.Err()
	}
	defer reopened.Close()
	current, e := reopened.Lstat(id)
	if e != nil || !residentPrivateDir(current) || !os.SameFile(baseInfo, info) || !os.SameFile(hostInfo, current) || !scope.RuntimeHostWorkspaceUnchanged() {
		return view, ctx.Err()
	}
	return projectResidentStatus(scope, view, second), ctx.Err()
}
