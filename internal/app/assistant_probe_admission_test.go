package app

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func strictProbeForAdmission(t *testing.T, state string, base *config.Config) (AssistantProbePlan, AssistantProbeReceipt) {
	t.Helper()
	fake := &orchestrationProbeFake{}
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { return fake, nil }}
	p, err := s.ReviewAssistantProbe(t.Context(), state, "", base, "configured")
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	r, err := s.ConfirmAssistantProbe(t.Context(), state, p.ProbeID, p.PreviewDigest, base, "configured")
	if err != nil || r.State != "completed" || r.Observation == nil || r.Observation.EvidenceFingerprint == "" || fake.hit != 2 {
		t.Fatal(r, err)
	}
	return p, r
}

func admissionFixtureConfig() config.Config {
	c := withTestProvider(config.Defaults())
	c.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	c.Provider.APIKeyEnv = "ADMISSION_SYNTHETIC_REFERENCE"
	return c
}

func TestAssistantAdmissionStrictReviewIsReadOnlyAndNoModels(t *testing.T) {
	ctx := t.Context()
	base := admissionFixtureConfig()
	state := filepath.Join(t.TempDir(), "state")
	p, r := strictProbeForAdmission(t, state, &base)
	hits := 0
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		hits++
		return nil, errors.New("admission must never construct provider")
	}}
	before := followupStateSnapshot(t, state)
	preview, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || preview.Status != "reviewable" || preview.ProbeID != p.ProbeID || preview.ProbePreviewDigest != p.PreviewDigest || preview.EvidenceFingerprint != r.Observation.EvidenceFingerprint || preview.CurrentDecision != "none" || preview.Supersedes != "" || preview.ReviewDigest == "" || preview.ReviewDigest == p.PreviewDigest {
		t.Fatal(preview, err)
	}
	same, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || same != preview {
		t.Fatal(same, err)
	}
	js, err := json.Marshal(preview)
	if err != nil || strings.Contains(string(js), state) || strings.Contains(string(js), base.Provider.APIKeyEnv) || strings.Contains(string(js), "/v1") {
		t.Fatal("private details leaked")
	}
	cold, err := s.ReadAssistantAdmissionStatus(ctx, state, p.ProbeID)
	if err != nil || cold.State != "not_applied" || cold.DecisionFingerprint != "" {
		t.Fatal(cold, err)
	}
	for _, edit := range []func(*config.Config){
		func(c *config.Config) { c.Provider.APIKeyEnv = "OTHER_STRICT_REF" },
		func(c *config.Config) { c.Budget.MaxInputTokens-- },
		func(c *config.Config) { c.Budget.MaxWallTime = "101s" },
		func(c *config.Config) { c.Provider.RequestTimeout = "33s" },
		func(c *config.Config) { c.Provider.BaseURL = "https://provider.test/different" },
		func(c *config.Config) {
			temperature := 123
			c.Provider.Generation = &config.ProviderGenerationConfig{TemperatureMilli: &temperature}
		},
	} {
		changed := base
		edit(&changed)
		blocked, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &changed, "configured")
		if err != nil || blocked.Status != "blocked" || blocked.Reason != "probe_changed" || blocked.ReviewDigest != "" {
			t.Fatal(blocked, err)
		}
		if _, err = s.ConfirmAssistantAdmission(ctx, state, p.ProbeID, preview.ReviewDigest, &changed, "configured"); err == nil {
			t.Fatal("changed connector accepted old review")
		}
	}
	for _, reason := range []string{"missing_connector", "invalid_connector"} {
		q, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, nil, reason)
		if err != nil || q.Status != "blocked" || q.Reason != reason || q.ReviewDigest != "" {
			t.Fatal(q, err)
		}
	}
	for _, token := range []string{p.PreviewDigest, r.Observation.EvidenceFingerprint, "sha256:bad", ""} {
		if _, err = s.ConfirmAssistantAdmission(ctx, state, p.ProbeID, token, &base, "configured"); err == nil {
			t.Fatal("foreign or invalid token accepted", token)
		}
	}
	if _, err = s.ReviewAssistantAdmission(ctx, state, "../other", &base, "configured"); err == nil {
		t.Fatal("invalid id accepted")
	}
	if hits != 0 || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("read-only preview/status or denied confirmation wrote state or constructed provider")
	}
}

func TestAssistantAdmissionOneProbeOneDecisionAndCAS(t *testing.T) {
	ctx := t.Context()
	base := admissionFixtureConfig()
	state := filepath.Join(t.TempDir(), "state")
	p1, r1 := strictProbeForAdmission(t, state, &base)
	p2, _ := strictProbeForAdmission(t, state, &base)
	var hits atomic.Int32
	s := Service{NewProvider: func(config.Config) (ports.Provider, error) { hits.Add(1); return nil, errors.New("must not construct") }}
	a1, err := s.ReviewAssistantAdmission(ctx, state, p1.ProbeID, &base, "configured")
	if err != nil || a1.Status != "reviewable" {
		t.Fatal(a1, err)
	}
	a2, err := s.ReviewAssistantAdmission(ctx, state, p2.ProbeID, &base, "configured")
	if err != nil || a2.Status != "reviewable" || a2.Supersedes != "" {
		t.Fatal(a2, err)
	}
	preservedBefore := followupStateSnapshot(t, state)
	type result struct {
		view AssistantAdmissionView
		err  error
	}
	ready := make(chan struct{})
	out := make(chan result, 2)
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-ready
			r, e := s.ConfirmAssistantAdmission(ctx, state, p1.ProbeID, a1.ReviewDigest, &base, "configured")
			out <- result{r, e}
		}()
	}
	close(ready)
	wg.Wait()
	close(out)
	var adopted AssistantAdmissionView
	passed := 0
	for r := range out {
		if r.err == nil {
			passed++
			adopted = r.view
		}
	}
	if passed != 1 || adopted.State != "admitted" || adopted.DecisionFingerprint == "" || adopted.ReviewDigest != a1.ReviewDigest || adopted.HeadFingerprint != adopted.DecisionFingerprint || adopted.HeadDecision != "admitted" {
		t.Fatal(passed, adopted)
	}
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := AssistantConfig(base, PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	_, fp, err := admissionProfile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := WorkspaceHash(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	ds, err := provider.OpenDecisionStoreReadOnly(root, hash)
	if err != nil {
		t.Fatal(err)
	}
	partition, err := ds.ListPartition(fp)
	if err != nil || len(partition) != 1 || partition[0].EvidenceFingerprint != r1.Observation.EvidenceFingerprint || partition[0].Authority != provider.AuthorityInteractiveConfirm || partition[0].Decision != provider.DecisionAdmitted {
		t.Fatal(partition, err)
	}
	preservedAfter := followupStateSnapshot(t, state)
	for path, hash := range preservedBefore {
		if preservedAfter[path] != hash {
			t.Fatal("admission mutated prior probe or unrelated state", filepath.Base(path))
		}
	}
	for path := range preservedAfter {
		if _, was := preservedBefore[path]; was {
			continue
		}
		name := filepath.Base(path)
		if name == assistantProbeAdmissionClaimName || name == "provider-admission.lock" || name == "admission" || filepath.Base(filepath.Dir(path)) == "admission" {
			continue
		}
		t.Fatal("admission created unexpected state", name)
	}
	same, err := s.ReadAssistantAdmissionStatus(ctx, state, p1.ProbeID)
	if err != nil || !reflect.DeepEqual(same, adopted) {
		t.Fatal(same, err)
	}
	already, err := s.ReviewAssistantAdmission(ctx, state, p1.ProbeID, &base, "configured")
	if err != nil || already.Status != "already_admitted" || already.ReviewDigest != "" {
		t.Fatal(already, err)
	}
	if _, err = s.ConfirmAssistantAdmission(ctx, state, p1.ProbeID, a1.ReviewDigest, &base, "configured"); err == nil {
		t.Fatal("duplicate accepted")
	}
	// A different already-reviewed strict probe cannot silently supersede the
	// concurrent first decision. The new head needs its own human preview.
	if _, err = s.ConfirmAssistantAdmission(ctx, state, p2.ProbeID, a2.ReviewDigest, &base, "configured"); err == nil {
		t.Fatal("stale empty head accepted")
	}
	next, err := s.ReviewAssistantAdmission(ctx, state, p2.ProbeID, &base, "configured")
	if err != nil || next.Status != "reviewable" || next.CurrentDecision != "admitted" || next.Supersedes != adopted.DecisionFingerprint || next.ReviewDigest == a2.ReviewDigest {
		t.Fatal(next, err)
	}
	second, err := s.ConfirmAssistantAdmission(ctx, state, p2.ProbeID, next.ReviewDigest, &base, "configured")
	if err != nil || second.State != "admitted" || second.DecisionFingerprint == adopted.DecisionFingerprint {
		t.Fatal(second, err)
	}
	historical, err := s.ReadAssistantAdmissionStatus(ctx, state, p1.ProbeID)
	if err != nil || historical.State != "superseded" || historical.DecisionFingerprint != adopted.DecisionFingerprint || historical.HeadFingerprint != second.DecisionFingerprint {
		t.Fatal(historical, err)
	}
	old, err := s.ReviewAssistantAdmission(ctx, state, p1.ProbeID, &base, "configured")
	if err != nil || old.Status != "blocked" || old.Reason != "admission_consumed" {
		t.Fatal(old, err)
	}
	partition, err = ds.ListPartition(fp)
	if err != nil || len(partition) != 2 || hits.Load() != 0 {
		t.Fatal(partition, err, hits.Load())
	}
	observed, err := s.ReadAssistantProbeStatus(ctx, state, p1.ProbeID)
	if err != nil || !reflect.DeepEqual(observed, r1) {
		t.Fatal("strict probe receipt altered", observed, err)
	}
}

func TestAssistantAdmissionOrdinaryLegacyDecisionIsNotNativeClaim(t *testing.T) {
	ctx := t.Context()
	base := admissionFixtureConfig()
	state := filepath.Join(t.TempDir(), "state")
	p, r := strictProbeForAdmission(t, state, &base)
	cfg, err := AssistantConfig(base, PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	s := Service{}
	fp, err := s.AdmitAssistant(ctx, AssistantScope{StateDir: state, Config: cfg}, r.Observation.EvidenceFingerprint, "")
	if err != nil || fp == "" {
		t.Fatal(fp, err)
	}
	before := followupStateSnapshot(t, state)
	preview, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || preview.Status != "already_admitted" || preview.Supersedes != fp || preview.ReviewDigest != "" {
		t.Fatal(preview, err)
	}
	cold, err := s.ReadAssistantAdmissionStatus(ctx, state, p.ProbeID)
	if err != nil || cold.State != "not_applied" || cold.DecisionFingerprint != "" {
		t.Fatal("old CLI decision invented native claim", cold, err)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("legacy report wrote state")
	}
}

func TestAssistantAdmissionIncompleteProbeAndInterruptedClaimNeverResume(t *testing.T) {
	ctx := t.Context()
	base := admissionFixtureConfig()
	state := filepath.Join(t.TempDir(), "state")
	fake := &orchestrationProbeFake{noUsage: true}
	probeService := Service{NewProvider: func(config.Config) (ports.Provider, error) { return fake, nil }}
	p, err := probeService.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil || p.Status != "reviewable" {
		t.Fatal(p, err)
	}
	r, err := probeService.ConfirmAssistantProbe(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured")
	if err != nil || r.State != "unconfirmed" || fake.hit != 1 {
		t.Fatal(r, err)
	}
	s := Service{}
	blocked, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || blocked.Status != "blocked" || blocked.Reason != "probe_not_completed" || blocked.ReviewDigest != "" {
		t.Fatal(blocked, err)
	}
	if _, err = s.ConfirmAssistantAdmission(ctx, state, p.ProbeID, p.PreviewDigest, &base, "configured"); err == nil {
		t.Fatal("incomplete probe admitted")
	}
	old, err := s.ReadAssistantAdmissionStatus(ctx, state, p.ProbeID)
	if err != nil || old.State != "unconfirmed" || old.DecisionFingerprint != "" {
		t.Fatal(old, err)
	}
	good, _ := strictProbeForAdmission(t, state, &base)
	review, err := s.ReviewAssistantAdmission(ctx, state, good.ProbeID, &base, "configured")
	if err != nil || review.Status != "reviewable" {
		t.Fatal(review, err)
	}
	_, seal, err := readAssistantProbeAdmissionSeal(state, good.ProbeID)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := AssistantConfig(base, PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := acquireProviderMutationLock(root, seal.WorkspaceHash)
	if err != nil {
		t.Fatal(err)
	}
	d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: seal.EvidenceFingerprint,
		Binding:  provider.AdmissionBinding{RequestProfileFingerprint: seal.ProfileFingerprint, ConfigFingerprint: cfg.Fingerprint()},
		Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityInteractiveConfirm, Reason: assistantStrictProbeAdmissionReason}
	d.DecisionFingerprint, err = d.ComputeFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	claim := assistantProbeAdmissionClaim{ProbeID: good.ProbeID, ReviewDigest: review.ReviewDigest, ProbeClaimDigest: seal.ClaimDigest, ProbeResultDigest: seal.ResultDigest, ProbeLegDigests: seal.LegDigests, Candidate: d}
	reserved, err := reserveAssistantProbeAdmission(state, seal, claim)
	if err != nil {
		t.Fatal(err)
	}
	// Model the documented crash boundary: the durable exclusive claim
	// exists, but no authoritative decision was appended.
	if err = errors.Join(reserved.Close(), lease.Release()); err != nil {
		t.Fatal(err)
	}
	before := followupStateSnapshot(t, state)
	cold, err := s.ReadAssistantAdmissionStatus(ctx, state, good.ProbeID)
	if err != nil || cold.State != "unconfirmed" || cold.ReviewDigest != review.ReviewDigest || cold.DecisionFingerprint != "" {
		t.Fatal(cold, err)
	}
	unavailable, err := s.ReviewAssistantAdmission(ctx, state, good.ProbeID, &base, "configured")
	if err != nil || unavailable.Status != "blocked" || unavailable.Reason != "admission_consumed" {
		t.Fatal(unavailable, err)
	}
	if _, err = s.ConfirmAssistantAdmission(ctx, state, good.ProbeID, review.ReviewDigest, &base, "configured"); err == nil {
		t.Fatal("interrupted claim re-issued")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("unknown claim was rewritten")
	}
}

func TestAssistantAdmissionWeakLegacyHeadMayBeExplicitlySuperseded(t *testing.T) {
	ctx := t.Context()
	base := admissionFixtureConfig()
	state := filepath.Join(t.TempDir(), "state")
	p, _ := strictProbeForAdmission(t, state, &base)
	cfg, err := AssistantConfig(base, PersonalAssistant())
	if err != nil {
		t.Fatal(err)
	}
	profile, fp, err := admissionProfile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	hash, err := WorkspaceHash(root, config.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	es, err := provider.OpenEvidenceStore(root, hash)
	if err != nil {
		t.Fatal(err)
	}
	weak := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved, StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripSkipped, ModelRevisionState: provider.StateNotObserved},
		Outcome:      provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	evidence, err := es.Append(&weak)
	if err != nil {
		t.Fatal(err)
	}
	appendMaintainer := func(supersedes string) string {
		t.Helper()
		d := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evidence, Binding: provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()}, Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic weak legacy evidence", SupersedesDecisionFingerprint: supersedes}
		head, e := RecordMaintainerProviderAdmission(ctx, root, hash, d, profile.Selection)
		if e != nil {
			t.Fatal(e)
		}
		return head
	}
	legacy := appendMaintainer("")
	s := Service{}
	// A legacy ordinary probe entry cannot be used as a strict native
	// receipt, even when an old maintainer has admitted that evidence.
	absent, err := s.ReviewAssistantProbe(ctx, state, "", &base, "configured")
	if err != nil {
		t.Fatal(err)
	}
	blocked, err := s.ReviewAssistantAdmission(ctx, state, absent.ProbeID, &base, "configured")
	if err != nil || blocked.Status != "blocked" || blocked.Reason != "probe_not_completed" {
		t.Fatal(blocked, err)
	}
	initial, err := s.ReadAssistantAdmissionStatus(ctx, state, p.ProbeID)
	if err != nil || initial.State != "not_applied" || initial.HeadFingerprint != legacy || initial.HeadDecision != "admitted" {
		t.Fatal(initial, err)
	}
	preview, err := s.ReviewAssistantAdmission(ctx, state, p.ProbeID, &base, "configured")
	if err != nil || preview.Status != "reviewable" || preview.Supersedes != legacy || preview.EvidenceFingerprint == evidence {
		t.Fatal(preview, err)
	}
	view, err := s.ConfirmAssistantAdmission(ctx, state, p.ProbeID, preview.ReviewDigest, &base, "configured")
	if err != nil || view.State != "admitted" || view.DecisionFingerprint == legacy {
		t.Fatal(view, err)
	}
	newer := appendMaintainer(view.DecisionFingerprint)
	old, err := s.ReadAssistantAdmissionStatus(ctx, state, p.ProbeID)
	if err != nil || old.State != "superseded" || old.DecisionFingerprint != view.DecisionFingerprint || old.HeadFingerprint != newer {
		t.Fatal(old, err)
	}
}
