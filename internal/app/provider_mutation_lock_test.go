package app

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func TestProviderMutationLockMaintainerCAS(t *testing.T) {
	state, workspace := t.TempDir(), t.TempDir()
	cfg := withTestProvider(config.Defaults())
	profile, fp, err := admissionProfile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := WorkspaceHash(workspace, cfg)
	if err != nil {
		t.Fatal(err)
	}
	store, err := provider.OpenEvidenceStore(state, hash)
	if err != nil {
		t.Fatal(err)
	}
	evidence := provider.ProviderProbeEvidence{
		SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved},
		Outcome:      provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC(),
	}
	ev, err := store.Append(&evidence)
	if err != nil {
		t.Fatal(err)
	}
	decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: ev, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic accepted"}
	// Maintainer can still revoke/admit while the existing run lock is held.
	run, err := acquireWorkspaceLock(state, hash)
	if err != nil {
		t.Fatal(err)
	}
	defer run.Release()
	first, err := RecordMaintainerProviderAdmission(t.Context(), state, hash, decision, profile.Selection)
	if err != nil {
		t.Fatal("maintainer blocked by run lock or append", err)
	}
	if _, err = RecordMaintainerProviderAdmission(t.Context(), state, hash, decision, profile.Selection); err == nil {
		t.Fatal("stale maintainer accepted")
	}
	part, err := readProviderAdmissionPartitionPinned(state, hash, fp)
	if err != nil || len(part) != 1 {
		t.Fatal(part, err)
	}
	var wins atomic.Int32
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			next := decision
			next.Decision = provider.DecisionRejected
			next.SupersedesDecisionFingerprint = first
			next.DecidedAt = time.Now().UTC()
			next.Reason = fmt.Sprintf("synthetic rejection %d", i)
			if _, e := RecordMaintainerProviderAdmission(context.Background(), state, hash, next, profile.Selection); e == nil {
				wins.Add(1)
			}
		}(i)
	}
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("expected one CAS winner", wins.Load())
	}
	part, err = readProviderAdmissionPartitionPinned(state, hash, fp)
	if err != nil || len(part) != 2 {
		t.Fatal(part, err)
	}
	head, err := provider.ResolveChainHead(part)
	if err != nil || head.Decision != provider.DecisionRejected || head.SupersedesDecisionFingerprint != first {
		t.Fatal(head, err)
	}
	if err = run.Release(); err != nil {
		t.Fatal(err)
	}
	opts := ConfirmProviderAdmissionOptions{Workspace: workspace, StateDir: state, Config: cfg, ConfigFingerprint: cfg.Fingerprint(), RequestProfileFingerprint: fp, EvidenceFingerprint: ev, Supersedes: first, Reason: "stale synthetic interactive"}
	if _, err = (Service{}).ConfirmProviderAdmission(t.Context(), opts); err == nil {
		t.Fatal("stale interactive accepted")
	}
	opts.Supersedes = head.DecisionFingerprint
	next := decision
	next.SupersedesDecisionFingerprint = head.DecisionFingerprint
	next.Reason = "new synthetic maintainer"
	next.DecidedAt = time.Now().UTC()
	wins.Store(0)
	start = make(chan struct{})
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		if _, e := (Service{}).ConfirmProviderAdmission(context.Background(), opts); e == nil {
			wins.Add(1)
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		if _, e := RecordMaintainerProviderAdmission(context.Background(), state, hash, next, profile.Selection); e == nil {
			wins.Add(1)
		}
	}()
	close(start)
	wg.Wait()
	if wins.Load() != 1 {
		t.Fatal("interactive/maintainer CAS did not serialize", wins.Load())
	}
	part, err = readProviderAdmissionPartitionPinned(state, hash, fp)
	if err != nil || len(part) != 3 {
		t.Fatal(part, err)
	}
	if _, err = provider.ResolveChainHead(part); err != nil {
		t.Fatal("mutators forked chain", err)
	}
}

func TestProviderMutationLockRefusesKnownSymlink(t *testing.T) {
	state, foreign := t.TempDir(), t.TempDir()
	cfg := config.Defaults()
	hash, err := WorkspaceHash(t.TempDir(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(foreign, filepath.Join(state, "workspaces")); err != nil {
		t.Skip("symlink unsupported")
	}
	lease, err := acquireProviderMutationLock(state, hash)
	if err == nil {
		_ = lease.Release()
		t.Fatal("foreign workspace root accepted")
	}
	entries, err := os.ReadDir(foreign)
	if err != nil || len(entries) != 0 {
		t.Fatal("wrote in foreign root", err)
	}
}
