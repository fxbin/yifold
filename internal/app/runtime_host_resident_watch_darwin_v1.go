//go:build darwin

// One explicitly selected host, finite wait, and at most one original terminal
// recovery. Child-exited channel is only a notification, never authority.
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
)

// WatchResidentTerminalRecovery requires the complete actual original launch
// identity and an observed child-exit notification. Normal recorded returns are
// never recovered; unknowns stop. No process signaling or new credential read.
// Original B88 Boot retains its own exact scoped credential resolution and gate.
func (service Service) WatchResidentTerminalRecovery(ctx context.Context, scope TaskScope, expected ResidentHostLaunchAttempt, maxWait time.Duration, childExited <-chan struct{}) (ResidentTerminalWatchResult, error) {
	return service.watchResidentOriginalRecovery(ctx, scope, expected, maxWait, childExited, true)
}

// WatchResidentSafeTurnRecovery is separately selected; it resumes only the
// original actual safe nonterminal turn and does not start its Program or tail.
func (service Service) WatchResidentSafeTurnRecovery(ctx context.Context, scope TaskScope, expected ResidentHostLaunchAttempt, maxWait time.Duration, childExited <-chan struct{}) (ResidentSafeTurnWatchResult, error) {
	out, e := service.watchResidentOriginalRecovery(ctx, scope, expected, maxWait, childExited, false)
	return ResidentSafeTurnWatchResult(out), e
}

func (service Service) watchResidentOriginalRecovery(ctx context.Context, scope TaskScope, expected ResidentHostLaunchAttempt, maxWait time.Duration, childExited <-chan struct{}, throughProgram bool) (ResidentTerminalWatchResult, error) {
	supported := ResidentTerminalWatchConfigSupported(scope.Config)
	if !throughProgram {
		supported = ResidentSafeTurnWatchConfigSupported(scope.Config)
	}
	result := ResidentTerminalWatchResult{HostID: expected.HostID, Status: "unconfirmed"}
	block := func(e error) (ResidentTerminalWatchResult, error) {
		return result, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
	}
	digest, e := ResidentHostLaunchDigest(expected)
	if e != nil || expected.PilotDigest != "" || maxWait <= 0 || maxWait > 2*time.Hour || childExited == nil ||
		!filepath.IsAbs(scope.Workspace) || filepath.Clean(scope.Workspace) != scope.Workspace ||
		!filepath.IsAbs(scope.StateDir) || filepath.Clean(scope.StateDir) != scope.StateDir ||
		expected.ConfigFingerprint != scope.Config.Fingerprint() || !supported ||
		expected.ScopeDigest != residentDigest([]byte("yifold-resident-scope-v1\x00"+scope.Workspace+"\x00"+scope.StateDir)) {
		return block(e)
	}
	if e = ctx.Err(); e != nil {
		return block(e)
	}
	control, e := ResolveRuntimeHostControlScope(scope.Workspace, scope.StateDir)
	if e != nil || control.Workspace != scope.Workspace || control.StateDir != scope.StateDir {
		return block(e)
	}
	base, baseInfo, e := openResidentBase(control, false)
	if e != nil {
		return block(e)
	}
	defer base.Close()
	host, hostInfo, e := OpenRuntimeHostPrivateDirectory(base, expected.HostID)
	if e != nil {
		return block(e)
	}
	defer host.Close()
	if !residentPrivateDir(hostInfo) {
		return block(nil)
	}
	bound := func() bool {
		current, bi, e := openResidentBase(control, false)
		if e != nil {
			return false
		}
		defer current.Close()
		hi, e := current.Lstat(expected.HostID)
		return e == nil && residentPrivateDir(hi) && os.SameFile(baseInfo, bi) && os.SameFile(hostInfo, hi) && control.RuntimeHostWorkspaceUnchanged()
	}
	read := func(checkCtx context.Context) (ResidentHostDispatchStatus, error) {
		status, e := service.InspectResidentHostDispatchStatus(checkCtx, scope.Workspace, scope.StateDir, expected.HostID)
		if e != nil || !bound() || status.HostID != expected.HostID || status.Selection == nil || *status.Selection != expected.Selection ||
			status.AttemptDigest != digest || !status.OwnerRecorded || (status.Status != "dispatch_recorded" && status.Status != "result_recorded") {
			return ResidentHostDispatchStatus{}, errors.Join(ErrResidentWorkerRecoveryBlocked, e)
		}
		return status, nil
	}
	if _, e = read(ctx); e != nil {
		return block(e)
	}
	watchCtx, cancel := context.WithTimeout(ctx, maxWait)
	defer cancel()
	select {
	case <-watchCtx.Done():
		if ctx.Err() != nil {
			result.Status = "cancelled"
		} else {
			result.Status = "deadline_without_confirmation"
		}
		return result, watchCtx.Err()
	case <-childExited:
		// Wake-up after actual local parent wait. Never infer authority by exit code.
	}
	if e = watchCtx.Err(); e != nil {
		return block(e)
	}
	status, e := read(watchCtx)
	if e != nil {
		return block(e)
	}
	if status.Status == "result_recorded" {
		result.Status = "result_recorded"
		return result, nil
	}
	for _, marker := range []string{RuntimeHostCancelMarker, RuntimeHostClosedMarker} {
		f, e := residentStatusReadFile(host, marker, 0)
		if e != nil || f.info != nil {
			return block(e)
		}
	}
	if !bound() || watchCtx.Err() != nil {
		return block(watchCtx.Err())
	}
	// Preserve the actual earlier sample across the watcher -> recovery boundary.
	// Same HostID/receipt bytes alone do not pin the original physical objects.
	proof, e := captureResidentWorkerRecoveryProof(watchCtx, control, expected.HostID)
	if e != nil || proof.attempt != expected || proof.digest != digest || !os.SameFile(baseInfo, proof.baseInfo) || !os.SameFile(hostInfo, proof.hostInfo) || !bound() {
		return block(e)
	}
	owner, e := InspectResidentHostOwner(control, expected.HostID, expected.Selection, digest)
	if e != nil || !owner.RecoveryOnlyEligible || owner.DispatchAuthorized || !bound() || watchCtx.Err() != nil {
		return block(e)
	}
	// Recheck the explicit mode before entering its original recovery path.
	if !throughProgram && !ResidentSafeTurnWatchConfigSupported(scope.Config) {
		return block(nil)
	}
	// Existing B87/B88 independently reacquires its original lease and repeats
	// the selected mode's original immutable boundary. Exactly one invocation.
	// Never try the other mode if this mode rejects or returns unknown.
	recovered, e := service.recoverResidentWorker(watchCtx, scope, expected.HostID, nil, throughProgram, &proof)
	if recovered.Status != "" {
		result.Recovery = &recovered
	}
	if recovered.Status == "returned" {
		result.Status = "recovery_returned"
	} else {
		result.Status = "recovery_unconfirmed"
	}
	return result, e
}
