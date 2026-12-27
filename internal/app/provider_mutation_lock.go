// [INPUT]: 已解析的工作区及明确 supersedes 的 Provider 决定。
// [OUTPUT]: 所有正式写者共用的独占准入变更锁与 CAS-before-append。
// [POS]: 与 run.lock 独立；维护者撤销不因正在运行而被阻断。
package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func acquireProviderMutationLock(stateDir, workspaceHash string) (*lock.Lock, error) {
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	if !contract.ValidEvidenceDigest(workspaceHash) {
		return nil, ErrTaskConflict
	}
	base, err := filepath.Abs(stateDir)
	if err != nil {
		return nil, ErrTaskConflict
	}
	// Create only this known private state subtree; ensure regular directory
	// identities rather than using a caller-controlled path component.
	dir := filepath.Join(base, "workspaces", safeWorkspaceDir(workspaceHash))
	before := make([]os.FileInfo, 0, 3)
	paths := []string{base, filepath.Join(base, "workspaces"), dir}
	// Never mkdir through a known symlink/non-directory workspace component.
	for i, p := range paths {
		info, e := os.Lstat(p)
		if errors.Is(e, os.ErrNotExist) {
			if i == 0 {
				e = os.MkdirAll(p, 0700)
			} else {
				e = os.Mkdir(p, 0700)
			}
			if e != nil && !errors.Is(e, os.ErrExist) {
				return nil, ErrTaskConflict
			}
			info, e = os.Lstat(p)
		}
		if e != nil || !info.IsDir() {
			return nil, ErrTaskConflict
		}
		before = append(before, info)
	}
	lease, err := lock.AcquirePrivate(filepath.Join(dir, "provider-admission.lock"))
	if err != nil {
		return nil, err
	}
	for i, p := range paths {
		info, e := os.Lstat(p)
		if e != nil || !info.IsDir() || !os.SameFile(before[i], info) {
			_ = lease.Release()
			return nil, ErrTaskConflict
		}
	}
	return lease, nil
}

func recordProviderDecisionLocked(ctx context.Context, stateDir, workspaceHash string, decision provider.ProviderAdmissionDecision) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	partition, err := readProviderAdmissionPartitionPinned(stateDir, workspaceHash, decision.Binding.RequestProfileFingerprint)
	if err != nil {
		return "", err
	}
	head := ""
	if len(partition) > 0 {
		h, e := provider.ResolveChainHead(partition)
		if e != nil {
			return "", e
		}
		head = h.DecisionFingerprint
	}
	if decision.SupersedesDecisionFingerprint != head {
		return "", errors.New("admission decision changed; review it again")
	}
	fp, err := decision.ComputeFingerprint()
	if err != nil {
		return "", err
	}
	decision.DecisionFingerprint = fp
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if err = appendProviderAdmissionDecisionPinned(stateDir, workspaceHash, decision); err != nil {
		return "", err
	}
	partition, err = readProviderAdmissionPartitionPinned(stateDir, workspaceHash, decision.Binding.RequestProfileFingerprint)
	if err != nil {
		return "", err
	}
	h, err := provider.ResolveChainHead(partition)
	if err != nil || h == nil || h.DecisionFingerprint != fp {
		return "", errors.New("admission decision outcome unconfirmed")
	}
	return fp, nil
}

// RecordMaintainerProviderAdmission receives the exact previously built
// maintainer decision from the CLI; no model or tool call, no run lock.
func RecordMaintainerProviderAdmission(ctx context.Context, stateDir, workspaceHash string, decision provider.ProviderAdmissionDecision, selection contract.ProviderSelection) (fingerprint string, err error) {
	if decision.Authority != provider.AuthorityMaintainer {
		return "", ErrTaskConflict
	}
	if err = ctx.Err(); err != nil {
		return "", err
	}
	if stateDir == "" {
		stateDir = DefaultStateDir()
	}
	lease, err := acquireProviderMutationLock(stateDir, workspaceHash)
	if err != nil {
		return "", err
	}
	defer func() { err = errors.Join(err, lease.Release()) }()
	evidence, err := readProviderAdmissionEvidencePinned(stateDir, workspaceHash, decision.EvidenceFingerprint)
	if err != nil {
		return "", err
	}
	if evidence.Selection != selection {
		return "", provider.ErrAdmissionSelectionMismatch
	}
	return recordProviderDecisionLocked(ctx, stateDir, workspaceHash, decision)
}
