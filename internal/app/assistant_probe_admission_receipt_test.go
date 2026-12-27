package app

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func seedAssistantProbeAdmissionSeal(t *testing.T, state, id string) assistantProbeSeal {
	t.Helper()
	p, profile := assistantProbeReceiptFixture(t, state, id)
	h, e := reserveAssistantProbe(state, p, profile)
	if e != nil {
		t.Fatal(e)
	}
	for i := 1; i <= 2; i++ {
		if e = h.recordLeg(i, domain.NewAttemptID()); e != nil {
			t.Fatal(e)
		}
	}
	evidence := assistantProbeReceiptEvidence(t, h, profile.Selection, time.Now())
	if e = h.finish(assistantProbeReceiptPass(evidence), "completed"); e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	r, seal, e := readAssistantProbeAdmissionSeal(state, id)
	if e != nil || r.State != "completed" || seal.ProbeID != id || seal.EvidenceFingerprint != evidence || seal.PreviewDigest != p.PreviewDigest || len(seal.LegDigests) != 2 {
		t.Fatal(r, seal, e)
	}
	return seal
}
func admissionFixtureDecision(t *testing.T, seal assistantProbeSeal, evidence, supersedes, decision, reason string) provider.ProviderAdmissionDecision {
	t.Helper()
	d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidence, Binding: provider.AdmissionBinding{RequestProfileFingerprint: seal.ProfileFingerprint, ConfigFingerprint: "sha256:" + strings.Repeat("a", 64)}, Decision: decision, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityInteractiveConfirm, Reason: reason, SupersedesDecisionFingerprint: supersedes}
	var e error
	d.DecisionFingerprint, e = d.ComputeFingerprint()
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func assistantAdmissionClaimFixture(t *testing.T, seal assistantProbeSeal, head string) assistantProbeAdmissionClaim {
	t.Helper()
	return assistantProbeAdmissionClaim{ProbeID: seal.ProbeID, ReviewDigest: "sha256:" + strings.Repeat("b", 64), ProbeClaimDigest: seal.ClaimDigest, ProbeResultDigest: seal.ResultDigest, ProbeLegDigests: append([]string{}, seal.LegDigests...), Candidate: admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, head, provider.DecisionAdmitted, assistantStrictProbeAdmissionReason)}
}
func TestAssistantProbeAdmissionReceiptLifecycle(t *testing.T) {
	state := t.TempDir()
	seal := seedAssistantProbeAdmissionSeal(t, state, fixtureAssistantProbeReceiptID)
	root, _ := assistantRoot(state)
	before := followupStateSnapshot(t, state)
	r, e := readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
	if e != nil || r.State != "not_started" || r.HeadDecision != "none" || r.ReviewDigest != "" || r.DecisionFingerprint != "" {
		t.Fatal(r, e)
	}
	rows, e := readAssistantProbeAdmissionPartition(state, seal)
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if _, e = readAssistantProbeAdmissionClaim(state, seal); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("initial claim must be truly missing", e)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("preview/cold created state")
	}
	lease, e := acquireProviderMutationLock(root, seal.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	c := assistantAdmissionClaimFixture(t, seal, "")
	h, e := reserveAssistantProbeAdmission(state, seal, c)
	if e != nil {
		t.Fatal(e)
	}
	defer h.Close()
	r, e = readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
	if e != nil || r.State != "unconfirmed" || r.CandidateFingerprint != c.Candidate.DecisionFingerprint || r.DecisionFingerprint != "" || r.ReviewDigest != c.ReviewDigest {
		t.Fatal(r, e)
	}
	if duplicate, e := reserveAssistantProbeAdmission(state, seal, c); e == nil {
		_ = duplicate.Close()
		t.Fatal("same claim rearmed")
	}
	if e = h.Append(); e != nil {
		t.Fatal("atomic candidate publish", e)
	}
	if e = h.Append(); e == nil {
		t.Fatal("fresh handle appended twice")
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	r, e = readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
	if e != nil || r.State != "admitted" || r.DecisionFingerprint != c.Candidate.DecisionFingerprint || r.HeadFingerprint != c.Candidate.DecisionFingerprint || r.HeadDecision != "admitted" || r.EvidenceFingerprint != seal.EvidenceFingerprint {
		t.Fatal(r, e)
	}
	// Existing generic reader still recognizes exactly the same persisted canonical record.
	old, e := provider.OpenDecisionStoreReadOnly(root, seal.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	rows, e = old.ListPartition(seal.ProfileFingerprint)
	if e != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], c.Candidate) {
		t.Fatal("legacy contract broken", rows, e)
	}
	rejected := admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, c.Candidate.DecisionFingerprint, provider.DecisionRejected, "synthetic manual revocation")
	if e = appendProviderAdmissionDecisionPinned(root, seal.WorkspaceHash, rejected); e != nil {
		t.Fatal(e)
	}
	r, e = readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
	if e != nil || r.State != "historical" || r.DecisionFingerprint != c.Candidate.DecisionFingerprint || r.HeadFingerprint != rejected.DecisionFingerprint || r.HeadDecision != "rejected" {
		t.Fatal(r, e)
	}
	if duplicate, e := reserveAssistantProbeAdmission(state, seal, assistantAdmissionClaimFixture(t, seal, rejected.DecisionFingerprint)); e == nil {
		_ = duplicate.Close()
		t.Fatal("revoked same receipt rearmed")
	}
	// A legitimate older-style maintainer head can carry weaker evidence; history still reports the recorded current choice.
	store, e := provider.OpenEvidenceStore(root, seal.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	weak := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: seal.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion, Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationNotObserved, StopReasonsState: provider.StateNotObserved, ToolRoundtrip: provider.RoundtripSkipped, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	weakFP, e := store.Append(&weak)
	if e != nil {
		t.Fatal(e)
	}
	weakHead := admissionFixtureDecision(t, seal, weakFP, rejected.DecisionFingerprint, provider.DecisionAdmitted, "synthetic legacy weak recorded choice")
	weakHead.Authority = provider.AuthorityMaintainer
	weakHead.DecisionFingerprint, e = weakHead.ComputeFingerprint()
	if e != nil {
		t.Fatal(e)
	}
	if e = appendProviderAdmissionDecisionPinned(root, seal.WorkspaceHash, weakHead); e != nil {
		t.Fatal(e)
	}
	r, e = readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
	if e != nil || r.State != "historical" || r.DecisionFingerprint != c.Candidate.DecisionFingerprint || r.HeadFingerprint != weakHead.DecisionFingerprint || r.HeadDecision != "admitted" {
		t.Fatal("legacy head must remain visible as recorded choice", r, e)
	}
}

func TestAssistantProbeAdmissionReceiptRejectsWrongProofAndCAS(t *testing.T) {
	for _, mode := range []string{"wrong-seal", "wrong-candidate", "wrong-reason", "wrong-review", "tampered-claim", "stale-head", "head-after-claim", "ordinary-consumed", "missing-evidence"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			seal := seedAssistantProbeAdmissionSeal(t, state, fixtureAssistantProbeReceiptID)
			root, _ := assistantRoot(state)
			lease, e := acquireProviderMutationLock(root, seal.WorkspaceHash)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Release()
			c := assistantAdmissionClaimFixture(t, seal, "")
			switch mode {
			case "wrong-seal":
				seal.ProfileFingerprint = "sha256:" + strings.Repeat("c", 64)
			case "wrong-candidate":
				c.Candidate = admissionFixtureDecision(t, seal, "sha256:"+strings.Repeat("c", 64), "", provider.DecisionAdmitted, assistantStrictProbeAdmissionReason)
			case "wrong-reason":
				c.Candidate = admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, "", provider.DecisionAdmitted, "unrelated legacy reason")
			case "wrong-review":
				c.ReviewDigest = seal.PreviewDigest
			case "tampered-claim":
				if e = os.WriteFile(filepath.Join(root, seal.ProbeID, assistantProbeAdmissionClaimName), []byte("{}"), 0600); e != nil {
					t.Fatal(e)
				}
			case "stale-head":
				c.Candidate = admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, "sha256:"+strings.Repeat("c", 64), provider.DecisionAdmitted, assistantStrictProbeAdmissionReason)
			case "ordinary-consumed":
				d := admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, "", provider.DecisionAdmitted, "ordinary user admission")
				if e = appendProviderAdmissionDecisionPinned(root, seal.WorkspaceHash, d); e != nil {
					t.Fatal(e)
				}
				c = assistantAdmissionClaimFixture(t, seal, d.DecisionFingerprint)
			case "missing-evidence":
				if e = os.Remove(filepath.Join(root, "workspaces", safeWorkspaceDir(seal.WorkspaceHash), "provider", "evidence", safeWorkspaceDir(seal.EvidenceFingerprint)+".json")); e != nil {
					t.Fatal(e)
				}
			case "head-after-claim":
				h, e := reserveAssistantProbeAdmission(state, seal, c)
				if e != nil {
					t.Fatal(e)
				}
				defer h.Close()
				// Simulate another legitimate write while the fixture itself holds the shared lock;
				// the fresh handle must still compare exact predecessor at publication time.
				d := admissionFixtureDecision(t, seal, seal.EvidenceFingerprint, "", provider.DecisionAdmitted, "another formal decision in fixture")
				if e = appendProviderAdmissionDecisionPinned(root, seal.WorkspaceHash, d); e != nil {
					t.Fatal(e)
				}
				if e = h.Append(); e == nil {
					t.Fatal("head changed after exclusive claim")
				}
				r, e := readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
				if e != nil || r.State != "unconfirmed" || r.DecisionFingerprint != "" || r.CandidateFingerprint != c.Candidate.DecisionFingerprint {
					t.Fatal(r, e)
				}
				rows, e := readProviderAdmissionPartitionPinned(root, seal.WorkspaceHash, seal.ProfileFingerprint)
				if e != nil || len(rows) != 1 || rows[0].DecisionFingerprint != d.DecisionFingerprint {
					t.Fatal(rows, e)
				}
				return
			}
			before := followupStateSnapshot(t, state)
			if h, e := reserveAssistantProbeAdmission(state, seal, c); e == nil {
				_ = h.Close()
				t.Fatal("invalid claim admitted")
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
				t.Fatal("invalid request mutated state")
			}
		})
	}
}

func TestAssistantProbeAdmissionCompetingClaims(t *testing.T) {
	state := t.TempDir()
	seal := seedAssistantProbeAdmissionSeal(t, state, fixtureAssistantProbeReceiptID)
	root, _ := assistantRoot(state)
	claim := assistantAdmissionClaimFixture(t, seal, "")
	var wg sync.WaitGroup
	start := make(chan struct{})
	win := make(chan bool, 12)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			lock, e := acquireProviderMutationLock(root, seal.WorkspaceHash)
			if e != nil {
				return
			}
			defer lock.Release()
			h, e := reserveAssistantProbeAdmission(state, seal, claim)
			if e != nil {
				return
			}
			defer h.Close()
			if h.Append() == nil {
				win <- true
			}
		}()
	}
	close(start)
	wg.Wait()
	close(win)
	if len(win) != 1 {
		t.Fatal("actual mutation+claim winner count", len(win))
	}
	rows, e := readProviderAdmissionPartitionPinned(root, seal.WorkspaceHash, seal.ProfileFingerprint)
	if e != nil || len(rows) != 1 || rows[0].DecisionFingerprint != claim.Candidate.DecisionFingerprint {
		t.Fatal(rows, e)
	}
}

func TestAssistantProbeAdmissionCrashChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_ADMISSION_RECEIPT_CHILD_MODE")
	if mode == "" {
		return
	}
	state := os.Getenv("YIFOLD_ADMISSION_RECEIPT_CHILD_STATE")
	if state == "" {
		t.Fatal("missing synthetic state")
	}
	_, seal, e := readAssistantProbeAdmissionSeal(state, fixtureAssistantProbeReceiptID)
	if e != nil {
		t.Fatal(e)
	}
	root, _ := assistantRoot(state)
	lease, e := acquireProviderMutationLock(root, seal.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	claim := assistantAdmissionClaimFixture(t, seal, "")
	h, e := reserveAssistantProbeAdmission(state, seal, claim)
	if e != nil {
		t.Fatal(e)
	}
	if mode == "published" {
		if e = h.Append(); e != nil {
			t.Fatal(e)
		}
	}
	// Actual exit without defer/response, not a simulated error.
	os.Exit(75)
}
func TestAssistantProbeAdmissionColdAfterProcessExit(t *testing.T) {
	for _, tc := range []struct{ mode, state string }{{"claimed", "unconfirmed"}, {"published", "admitted"}} {
		t.Run(tc.mode, func(t *testing.T) {
			state := t.TempDir()
			seal := seedAssistantProbeAdmissionSeal(t, state, fixtureAssistantProbeReceiptID)
			root, _ := assistantRoot(state)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAssistantProbeAdmissionCrashChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_ADMISSION_RECEIPT_CHILD_MODE="+tc.mode, "YIFOLD_ADMISSION_RECEIPT_CHILD_STATE="+state)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 75 {
				t.Fatalf("actual child did not exit: %v %s", err, out)
			}
			r, e := readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
			if e != nil || r.State != tc.state || r.CandidateFingerprint == "" || (tc.state == "admitted") != (r.DecisionFingerprint != "") {
				t.Fatal(r, e)
			}
			lease, e := acquireProviderMutationLock(root, seal.WorkspaceHash)
			if e != nil {
				t.Fatal(e)
			}
			defer lease.Release()
			if h, e := reserveAssistantProbeAdmission(state, seal, assistantAdmissionClaimFixture(t, seal, r.HeadFingerprint)); e == nil {
				_ = h.Close()
				t.Fatal("actual process exit made claim reusable")
			}
			cold, e := readAssistantProbeAdmissionReceipt(state, seal.ProbeID)
			if e != nil || !reflect.DeepEqual(r, cold) {
				t.Fatal(r, cold, e)
			}
		})
	}
}

func TestProviderAdmissionPinnedOrdinaryStore(t *testing.T) {
	state := filepath.Join(t.TempDir(), "absent", "state")
	hash := "sha256:" + strings.Repeat("a", 64)
	profile := "sha256:" + strings.Repeat("b", 64)
	rows, e := readProviderAdmissionPartitionPinned(state, hash, profile)
	if e != nil || len(rows) != 0 {
		t.Fatal(rows, e)
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("empty cold read created state")
	}
	lease, e := acquireProviderMutationLock(state, hash)
	if e != nil {
		t.Fatal(e)
	}
	defer lease.Release()
	// Existing generic ancestors need not all be 0700. Only the final store and private files do.
	if e = os.Chmod(filepath.Join(state, "workspaces"), 0755); e != nil {
		t.Fatal(e)
	}
	d := admissionFixtureDecision(t, assistantProbeSeal{ProfileFingerprint: profile}, "sha256:"+strings.Repeat("c", 64), "", provider.DecisionAdmitted, "generic fixture")
	if e = appendProviderAdmissionDecisionPinned(state, hash, d); e != nil {
		t.Fatal(e)
	}
	// A different profile uses the same physical store, but it is not part of the original CAS chain.
	other := admissionFixtureDecision(t, assistantProbeSeal{ProfileFingerprint: "sha256:" + strings.Repeat("d", 64)}, "sha256:"+strings.Repeat("e", 64), "", provider.DecisionAdmitted, "other fixture")
	if e = appendProviderAdmissionDecisionPinned(state, hash, other); e != nil {
		t.Fatal(e)
	}
	rows, e = readProviderAdmissionPartitionPinned(state, hash, profile)
	if e != nil || len(rows) != 1 || !reflect.DeepEqual(rows[0], d) {
		t.Fatal(rows, e)
	}
	if e = appendProviderAdmissionDecisionPinned(state, hash, d); e == nil {
		t.Fatal("existing content target republished")
	}
	// A corrupt regular decision in the shared store is never hidden as an empty partition.
	path := filepath.Join(state, "workspaces", safeWorkspaceDir(hash), "provider", "admission", safeWorkspaceDir(other.DecisionFingerprint)+".json")
	if e = os.WriteFile(path, []byte("{}"), 0600); e != nil {
		t.Fatal(e)
	}
	if rows, e = readProviderAdmissionPartitionPinned(state, hash, profile); e == nil {
		t.Fatal("corrupt unrelated file silently accepted", rows)
	}
}
