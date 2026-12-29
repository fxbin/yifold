//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func b374TrialDigest(s string) string { return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s))) }
func b374RemoteOriginal(t *testing.T) (b219Fixture, *goalDAGParentScopedOwnerV1, goalDAGObservedScopeV1, config.Config, goalDAGNativeScopedRemoteTrialFactsV1) {
	t.Helper()
	base := withTestProvider(config.Defaults())
	base.Provider.ID = contract.ProviderIDCustom
	base.Provider.BaseURL = goalDAGNativeInitialRemoteBaseV1
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Provider.Model = "DeepSeek-Flash"
	base.Provider.APIKeyEnv = goalDAGNativeInitialRemoteCredentialRefV1
	base.Provider.Admission = config.ProviderAdmissionRequired
	base.Provider.Capability.StopReasons = []string{"tool_calls", "stop"}
	base.Provider.Capability.ContextWindowTokens = 1000000
	base.Provider.Capability.MaxOutputTokens = 131072
	base.Budget.MaxOutputTokens = 2048
	base.Context.AutoCompact = false
	base.Context.AdaptiveProtectedPrefix = false
	base.Policy.Write, base.Policy.Exec = "ask", "ask"
	base.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
	// No program/provider is invoked. Original fixture contains only
	// independently allocated synthetic Task/Workspace/State, never real data.
	f := b340PreviewFixtureConfig(t, 2, base)
	b := b340NewFrom(t, f)
	o, _ := b312Owner(t, b)
	c, n, _, _, e := goalDAGNativeScopedRemoteOriginalMemberV1(o)
	if e != nil {
		t.Fatal(e)
	}
	ref, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(c.scope.StateDir, c.hash), c.hash, workflow.DefinitionID(n.Definition.ID))
	if e != nil {
		t.Fatal(e)
	}
	def, e := readWorkflowDefinitionArtifact(c.scope.StateDir, c.hash, ref)
	if e != nil {
		t.Fatal(e)
	}
	cfg, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
	if e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	trial := goalDAGNativeScopedRemoteTrialFactsV1{TrialID: "trial_synthetic_prospective", SourceDigest: b374TrialDigest("source fixture"), BinaryDigest: b374TrialDigest("binary fixture"), FixtureDigest: b374TrialDigest("synthetic data"), HumanReviewDigest: b374TrialDigest("synthetic independent reviewer"), ReviewedAt: now, ExpiresAt: now.Add(time.Minute)}
	return b, o, c, cfg, trial
}
func b374SeedAdmission(t *testing.T, c goalDAGObservedScopeV1, cfg config.Config, mode string) provider.ProviderAdmissionDecision {
	t.Helper()
	profile, pf, e := admissionProfile(cfg)
	if e != nil {
		t.Fatal(e)
	}
	es, e := provider.OpenEvidenceStore(c.scope.StateDir, c.hash)
	if e != nil {
		t.Fatal(e)
	}
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"tool_calls", "stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved},
		Outcome:      provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	if mode == "weak" {
		ev.Observations.ToolRoundtrip = provider.RoundtripSkipped
	}
	if mode == "future_time" {
		ev.ProbedAt = time.Now().UTC().Add(time.Hour)
	}
	if mode == "out_of_order" {
		ev.ProbedAt = time.Now().UTC().Add(-10 * time.Second)
	}
	eid, e := es.Append(&ev)
	if e != nil {
		t.Fatal(e)
	}
	d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: eid, Binding: provider.AdmissionBinding{RequestProfileFingerprint: pf, ConfigFingerprint: cfg.Fingerprint()},
		Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic offline review fixture; never real admission"}
	if mode == "wrong_config" {
		d.Binding.ConfigFingerprint = b374TrialDigest("other cfg")
	}
	if mode == "rejected" {
		d.Decision = provider.DecisionRejected
	}
	if mode == "future_time" {
		d.DecidedAt = time.Now().UTC().Add(2 * time.Hour)
	}
	if mode == "out_of_order" {
		d.DecidedAt = time.Now().UTC().Add(-20 * time.Second)
	}

	d.DecisionFingerprint, e = RecordMaintainerProviderAdmission(t.Context(), c.scope.StateDir, c.hash, d, profile.Selection)
	if e != nil {
		t.Fatal(e)
	}
	return d
}
func b374Revoke(t *testing.T, c goalDAGObservedScopeV1, cfg config.Config, prior provider.ProviderAdmissionDecision) {
	t.Helper()
	profile, _, e := admissionProfile(cfg)
	if e != nil {
		t.Fatal(e)
	}
	d := prior
	d.DecisionFingerprint = ""
	d.Decision = provider.DecisionRejected
	d.SupersedesDecisionFingerprint = prior.DecisionFingerprint
	d.DecidedAt = time.Now().UTC()
	d.Reason = "synthetic offline superseding test fixture"
	if _, e = RecordMaintainerProviderAdmission(t.Context(), c.scope.StateDir, c.hash, d, profile.Selection); e != nil {
		t.Fatal(e)
	}
}
func TestNativeScopedRemoteProspectiveReviewB374(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("native private scope only")
	}
	for _, mode := range []string{"positive", "missing", "wrong_config", "weak", "rejected", "foreign", "unknown", "stale_callback", "copied", "expired", "mutated_intent", "future_time", "out_of_order"} {
		t.Run(mode, func(t *testing.T) {
			b, o, c, cfg, trial := b374RemoteOriginal(t)
			var prior provider.ProviderAdmissionDecision
			switch mode {
			case "missing":
			case "foreign":
				for _, foreign := range o.intent.activation.children {
					if foreign.hash != c.hash {
						b374SeedAdmission(t, foreign, cfg, "positive")
						break
					}
				}
			default:
				prior = b374SeedAdmission(t, c, cfg, mode)
			}
			if mode == "expired" {
				trial.ExpiresAt = trial.ReviewedAt
			}
			before := b198SnapshotV1(t, b.f.scopes()...)
			// Historical gate deliberately does not incorporate role ConfigFingerprint
			// or full strong evidence in its required profile-based admission.
			if mode == "wrong_config" || mode == "weak" || mode == "future_time" || mode == "out_of_order" {
				old, _, e := checkAdmissionGateSnapshot(c.scope.StateDir, c.hash, cfg)
				if e != nil || !old.Admitted {
					t.Fatal("prior weak/profile gate fixture did not admit", e)
				}
			}
			x, e := b.f.svc.newGoalDAGNativeScopedRemoteReviewObservationV1(t.Context(), o, trial)
			if mode == "missing" || mode == "wrong_config" || mode == "weak" || mode == "rejected" || mode == "foreign" || mode == "expired" || mode == "future_time" || mode == "out_of_order" {
				if e == nil || x != nil || o.claimUsed.Load() || o.held.Load() || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
					t.Fatal("denied prospective review mutated original scope", e)
				}
				return
			}
			if e != nil || x == nil || x.self != x || x.review.Facts.SelectionDigest != o.intent.review.SelectionReviewDigest || x.review.Facts.Subject != b.roster.Members[0].Subject ||
				x.review.Admission.DecisionFingerprint != prior.DecisionFingerprint || x.review.Facts.RequestCanonicalBodyBytes <= 0 || x.review.Facts.MaxRequests != 1 ||
				o.claimUsed.Load() || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("actual prospective read-only review", e)
			}
			calls := 0
			auth := func(_ context.Context, r goalDAGNativeInitialRemoteReviewV1) error {
				calls++
				if !reflect.DeepEqual(r, x.review) {
					t.Fatal("wrong independent reviewed facts")
				}
				if mode == "unknown" {
					return errors.New("synthetic observer unavailable")
				}
				if mode == "mutated_intent" {
					// Independent callback cannot reframe the already reviewed
					// challenge even with a coherent alternative factual candidate.
					other := x.trial
					other.FixtureDigest = b374TrialDigest("different fixture")
					next, e := b.f.svc.goalDAGNativeScopedRemoteChildReviewV1(t.Context(), o, other, x.childIndex, x.childLock, x.providerLock)
					if e != nil || next.Digest == r.Digest {
						t.Fatal("coherent alternate review unavailable", e)
					}
					x.trial, x.review = other, next
				}

				if mode == "stale_callback" {
					// This is an explicitly test-only mutation by the independent
					// reviewer, not by review itself. Callback must hold no lease.
					b374Revoke(t, c, cfg, prior)
					before = b198SnapshotV1(t, b.f.scopes()...)
				}
				return nil
			}
			if mode == "copied" {
				clone := &goalDAGNativeScopedRemoteReviewObservationV1{self: x, original: o, review: x.review}
				if _, e = b.f.svc.confirmGoalDAGNativeScopedRemoteReviewObservationV1(t.Context(), o, clone, x.review.Digest, auth); e == nil || calls != 0 {
					t.Fatal("copied review invoked callback")
				}
				if _, e = b.f.svc.confirmGoalDAGNativeScopedRemoteReviewObservationV1(t.Context(), &goalDAGParentScopedOwnerV1{}, x, x.review.Digest, auth); e == nil || calls != 0 {
					t.Fatal("foreign owner callback")
				}
				if !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
					t.Fatal("copy mutated source")
				}
				return
			}
			expected := x.review.Digest
			out, e := b.f.svc.confirmGoalDAGNativeScopedRemoteReviewObservationV1(t.Context(), o, x, expected, auth)
			if mode == "positive" {
				if e != nil || calls != 1 || !reflect.DeepEqual(out, x.review) {
					t.Fatal("prospective reobservation", e, calls)
				}
			} else if e == nil || calls != 1 || out.Digest != "" {
				t.Fatal("unknown/stale approved", e, calls)
			}
			if _, e = b.f.svc.confirmGoalDAGNativeScopedRemoteReviewObservationV1(t.Context(), o, x, expected, auth); e == nil || calls != 1 {
				t.Fatal("review replay")
			}
			if o.claimUsed.Load() || o.held.Load() || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
				t.Fatal("review mutated source or granted claim")
			}
		})
	}
}
