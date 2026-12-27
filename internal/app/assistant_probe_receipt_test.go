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

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

const fixtureAssistantProbeReceiptID = "probe_00112233445566778899aabbccddeeff"

func assistantProbeReceiptFixture(t *testing.T, state, id string) (AssistantProbePlan, contract.ResolvedProviderProfile) {
	t.Helper()
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "https://probe-fixture.test/v1"
	cfg.Provider.Model = "probe-receipt-fixture-model"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "SYNTHETIC_PROBE_RECEIPT_UNSET_KEY"
	cfg.Provider.Capability = &config.ProviderCapabilityConfig{ToolCalls: true, StreamingUsage: true, MaxOutputTokens: 10000, ContextWindowTokens: 100000}
	p, profile, err := assistantProbePlan(t.Context(), state, id, &cfg, "configured")
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	return p, profile.profile
}

func assistantProbeReceiptEvidence(t *testing.T, h *assistantProbeReservation, selection contract.ProviderSelection, when time.Time) string {
	t.Helper()
	store, err := provider.OpenEvidenceStore(h.Root(), h.claim.WorkspaceHash)
	if err != nil {
		t.Fatal(err)
	}
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: selection, ProbeContractVersion: provider.CurrentProbeContractVersion, Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved}, Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: when.UTC()}
	fp, err := store.Append(&ev)
	if err != nil {
		t.Fatal(err)
	}
	return fp
}
func assistantProbeReceiptPass(evidence string) AssistantProbeObservation {
	return AssistantProbeObservation{Result: "pass", RequestCount: 2, Legs: []AssistantProbeLeg{{Request: 1, InputTokens: 8, OutputTokens: 2, TotalTokens: 10, UsageKnown: true}, {Request: 2, InputTokens: 9, OutputTokens: 3, TotalTokens: 12, UsageKnown: true}}, EvidenceFingerprint: evidence}
}

func TestAssistantProbeReceiptLifecycle(t *testing.T) {
	state := filepath.Join(t.TempDir(), "nested", "state")
	p, profile := assistantProbeReceiptFixture(t, state, fixtureAssistantProbeReceiptID)
	before, e := readAssistantProbeReceipt(state, p.ProbeID)
	if e != nil || before.State != "not_started" || before.PreviewDigest != "" || before.ReservedLegs != 0 || before.Observation != nil {
		t.Fatal(before, e)
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("preview/status created absent state")
	}
	h, e := reserveAssistantProbe(state, p, profile)
	if e != nil {
		t.Fatal("reserve actual provider selection", e)
	}
	defer h.Close()
	claimRaw, e := os.ReadFile(filepath.Join(h.Root(), p.ProbeID, assistantProbeClaimName))
	if e != nil || strings.Contains(string(claimRaw), profile.CredentialRef) || strings.Contains(string(claimRaw), "https://probe-fixture.test") {
		t.Fatal("claim leaked raw config or key slot", e)
	}
	seen := func(s string, n int) AssistantProbeReceipt {
		t.Helper()
		v, e := readAssistantProbeReceipt(state, p.ProbeID)
		if e != nil || v.State != s || v.ReservedLegs != n || v.PreviewDigest != p.PreviewDigest || v.ProbeID != p.ProbeID || (v.Observation != nil) != (s == "completed" || s == "failed") {
			t.Fatal(v, e)
		}
		return v
	}
	seen("unconfirmed", 0)
	if other, e := reserveAssistantProbe(state, p, profile); e == nil {
		_ = other.Close()
		t.Fatal("same operation re-reserved")
	}
	id1, id2 := domain.NewAttemptID(), domain.NewAttemptID()
	if e = h.recordLeg(2, id2); e == nil {
		t.Fatal("second leg before first")
	}
	if e = h.recordLeg(1, "malformed"); e == nil {
		t.Fatal("invalid attempt")
	}
	if e = h.recordLeg(1, id1); e != nil {
		t.Fatal(e)
	}
	seen("unconfirmed", 1)
	if e = h.recordLeg(1, id1); e == nil {
		t.Fatal("first replay")
	}
	if e = h.recordLeg(2, id1); e == nil {
		t.Fatal("same attempt used twice")
	}
	if e = h.recordLeg(2, id2); e != nil {
		t.Fatal(e)
	}
	seen("unconfirmed", 2)
	if e = h.recordLeg(3, domain.NewAttemptID()); e == nil {
		t.Fatal("third physical intent")
	}
	evidence := assistantProbeReceiptEvidence(t, h, profile.Selection, time.Now())
	seen("unconfirmed", 2) // orphan evidence does not imply completion.
	want := assistantProbeReceiptPass(evidence)
	if e = h.finish(want, "completed"); e != nil {
		t.Fatal("finish actual linked evidence", e)
	}
	completed := seen("completed", 2)
	if !reflect.DeepEqual(*completed.Observation, want) {
		t.Fatal(completed)
	}
	if e = h.finish(want, "completed"); e == nil {
		t.Fatal("result overwritten")
	}
	if e = h.recordLeg(2, id2); e == nil {
		t.Fatal("leg after result")
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	if v := seen("completed", 2); !reflect.DeepEqual(v, completed) {
		t.Fatal("cold result mismatch", v)
	}
	// True evidence corruption/absence means unknown, never another claim or automatic replacement.
	evidencePath := filepath.Join(h.Root(), "workspaces", safeWorkspaceDir(h.claim.WorkspaceHash), "provider", "evidence", safeWorkspaceDir(evidence)+".json")
	if e = os.Remove(evidencePath); e != nil {
		t.Fatal(e)
	}
	seen("unconfirmed", 2)
	if other, e := reserveAssistantProbe(state, p, profile); e == nil {
		_ = other.Close()
		t.Fatal("missing evidence rearmed claim")
	}
}

func TestAssistantProbeReceiptCompetingClaim(t *testing.T) {
	state := filepath.Join(t.TempDir(), "state")
	p, profile := assistantProbeReceiptFixture(t, state, fixtureAssistantProbeReceiptID)
	const workers = 12
	start := make(chan struct{})
	won := make(chan *assistantProbeReservation, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if h, e := reserveAssistantProbe(state, p, profile); e == nil {
				won <- h
			}
		}()
	}
	close(start)
	wg.Wait()
	close(won)
	if len(won) != 1 {
		t.Fatal("claim contention winner count", len(won))
	}
	h := <-won
	defer h.Close()
	// Two concurrent transport callers targeting ordinal 1; exactly one durable intent wins.
	start = make(chan struct{})
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); <-start; results <- h.recordLeg(1, domain.NewAttemptID()) }()
	}
	close(start)
	wg.Wait()
	close(results)
	count := 0
	for e := range results {
		if e == nil {
			count++
		}
	}
	if count != 1 {
		t.Fatal("leg competition winner count", count)
	}
	v, e := readAssistantProbeReceipt(state, p.ProbeID)
	if e != nil || v.State != "unconfirmed" || v.ReservedLegs != 1 {
		t.Fatal(v, e)
	}
}

func TestAssistantProbeReceiptRejectsMismatchedAndPartial(t *testing.T) {
	for _, mode := range []string{"partial-dir", "bad-claim", "orphan-leg", "wrong-evidence", "stale-evidence", "bad-usage", "wrong-root", "failed-zero"} {
		t.Run(mode, func(t *testing.T) {
			state := t.TempDir()
			p, profile := assistantProbeReceiptFixture(t, state, fixtureAssistantProbeReceiptID)
			dir, _ := assistantRoot(state)
			if mode == "partial-dir" || mode == "bad-claim" || mode == "orphan-leg" {
				path := filepath.Join(dir, p.ProbeID)
				if e := os.MkdirAll(path, 0700); e != nil {
					t.Fatal(e)
				}
				if mode == "bad-claim" {
					if e := os.WriteFile(filepath.Join(path, assistantProbeClaimName), []byte("{"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				if mode == "orphan-leg" {
					if e := os.WriteFile(filepath.Join(path, assistantProbeLegName(2)), []byte("{}"), 0600); e != nil {
						t.Fatal(e)
					}
				}
				v, e := readAssistantProbeReceipt(state, p.ProbeID)
				if e != nil || v.State != "unconfirmed" || v.Observation != nil {
					t.Fatal(v, e)
				}
				if h, e := reserveAssistantProbe(state, p, profile); e == nil {
					_ = h.Close()
					t.Fatal("partial state rearmed")
				}
				return
			}
			if _, e := reserveAssistantProbe(state, p, contract.ResolvedProviderProfile{}); e == nil {
				t.Fatal("unbound profile accepted")
			}
			h, e := reserveAssistantProbe(state, p, profile)
			if e != nil {
				t.Fatal(e)
			}
			defer h.Close()
			if mode == "failed-zero" {
				if e = h.finish(AssistantProbeObservation{Result: "fail", RequestCount: 0}, "failed"); e != nil {
					t.Fatal(e)
				}
				v, e := readAssistantProbeReceipt(state, p.ProbeID)
				if e != nil || v.State != "failed" || v.Observation == nil || v.Observation.RequestCount != 0 || v.ReservedLegs != 0 {
					t.Fatal(v, e)
				}
				return
			}
			if mode == "wrong-root" {
				// A valid original descriptor does not authorize writes after the visible root was replaced.
				backup := dir + "-old"
				if e = os.Rename(dir, backup); e != nil {
					t.Fatal(e)
				}
				if e = os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
				if e = h.recordLeg(1, domain.NewAttemptID()); e == nil {
					t.Fatal("root replaced but leg recorded")
				}
				if _, e = os.Lstat(filepath.Join(backup, p.ProbeID, assistantProbeLegName(1))); !errors.Is(e, os.ErrNotExist) {
					t.Fatal("old pinned root got unauthorized leg", e)
				}
				if e = os.Remove(dir); e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(backup, dir); e != nil {
					t.Fatal(e)
				}
				v, e := readAssistantProbeReceipt(state, p.ProbeID)
				if e != nil || v.State != "unconfirmed" || v.ReservedLegs != 0 {
					t.Fatal(v, e)
				}
				return
			}
			if e = h.recordLeg(1, domain.NewAttemptID()); e != nil {
				t.Fatal(e)
			}
			if e = h.recordLeg(2, domain.NewAttemptID()); e != nil {
				t.Fatal(e)
			}
			selection := profile.Selection
			at := time.Now()
			if mode == "wrong-evidence" {
				selection.ModelRef += "-wrong"
			}
			if mode == "stale-evidence" {
				at = time.Now().Add(-time.Hour)
			}
			fp := assistantProbeReceiptEvidence(t, h, selection, at)
			obs := assistantProbeReceiptPass(fp)
			if mode == "bad-usage" {
				obs.Legs[0].OutputTokens = h.claim.PerOutput + 1
				obs.Legs[0].TotalTokens = obs.Legs[0].OutputTokens + obs.Legs[0].InputTokens
			}
			if e = h.finish(obs, "completed"); e == nil {
				t.Fatal("invalid completion accepted")
			}
			v, e := readAssistantProbeReceipt(state, p.ProbeID)
			if e != nil || v.State != "unconfirmed" || v.Observation != nil || v.ReservedLegs != 2 {
				t.Fatal(v, e)
			}
		})
	}
}

// Only tests consult these variables; production has no injection hook or environmental bypass.
func TestAssistantProbeReceiptCrashChild(t *testing.T) {
	mode := os.Getenv("YIFOLD_PROBE_RECEIPT_TEST_CHILD_MODE")
	if mode == "" {
		return
	}
	state := os.Getenv("YIFOLD_PROBE_RECEIPT_TEST_STATE")
	if state == "" {
		t.Fatal("missing isolated child state")
	}
	p, profile := assistantProbeReceiptFixture(t, state, fixtureAssistantProbeReceiptID)
	h, e := reserveAssistantProbe(state, p, profile)
	if e != nil {
		t.Fatal(e)
	}
	if mode != "claim" {
		if e = h.recordLeg(1, domain.NewAttemptID()); e != nil {
			t.Fatal(e)
		}
	}
	if mode == "evidence" {
		if e = h.recordLeg(2, domain.NewAttemptID()); e != nil {
			t.Fatal(e)
		}
		_ = assistantProbeReceiptEvidence(t, h, profile.Selection, time.Now())
	}
	// Real abrupt process exit, not simulated control flow or machine restart.
	os.Exit(73)
}

func TestAssistantProbeReceiptColdAfterProcessExit(t *testing.T) {
	for _, tc := range []struct {
		mode string
		legs int
	}{{"claim", 0}, {"leg", 1}, {"evidence", 2}} {
		t.Run(tc.mode, func(t *testing.T) {
			state := filepath.Join(t.TempDir(), "isolated", "state")
			p, profile := assistantProbeReceiptFixture(t, state, fixtureAssistantProbeReceiptID)
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestAssistantProbeReceiptCrashChild$")
			cmd.Env = append(os.Environ(), "YIFOLD_PROBE_RECEIPT_TEST_CHILD_MODE="+tc.mode, "YIFOLD_PROBE_RECEIPT_TEST_STATE="+state)
			out, err := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() != 73 {
				t.Fatalf("child did not actually exit at persisted boundary: %v %s", err, out)
			}
			v, e := readAssistantProbeReceipt(state, p.ProbeID)
			if e != nil || v.State != "unconfirmed" || v.PreviewDigest != p.PreviewDigest || v.Observation != nil || v.ReservedLegs != tc.legs {
				t.Fatal(v, e)
			}
			if h, e := reserveAssistantProbe(state, p, profile); e == nil {
				_ = h.Close()
				t.Fatal("process exit rearmed existing claim")
			}
			cold, e := readAssistantProbeReceipt(state, p.ProbeID)
			if e != nil || !reflect.DeepEqual(v, cold) {
				t.Fatal("cold read modified state", cold, e)
			}
		})
	}
}
