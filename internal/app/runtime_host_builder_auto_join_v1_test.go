package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func builderAutoJoinHostFixtureB111(t *testing.T) (Service, WorkflowScope, string, string, BuilderAgentParallelRootsReviewV1, BuilderAgentParallelRootsReviewV1, *atomic.Int32) {
	t.Helper()
	if !goalWatchPlatformV1() {
		t.Skip("detached builder currently requires Darwin")
	}
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace, state, home, files := physical(), physical(), physical(), physical()
	beforeState, e := os.Lstat(state)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(state, 0700); e != nil {
		t.Fatal(e)
	}
	afterState, e := os.Lstat(state)
	if e != nil || !os.SameFile(beforeState, afterState) || !detachedObservationDirectoryInfo(afterState) {
		t.Fatal("synthetic private state provisioning changed identity", e)
	}
	t.Setenv("HOME", home)
	t.Setenv("SYNTHETIC_BUILDER_B111_KEY", "")
	for _, key := range []string{"AGENT_BASE_URL", "AGENT_MODEL", "AGENT_API_KEY_ENV", "AGENT_PROVIDER", "AGENT_PROFILE"} {
		t.Setenv(key, "")
	}
	configPath := filepath.Join(files, "team.yaml")
	rawCfg := []byte(`version: 2
provider:
  use: fixture
  presets:
    fixture:
      id: custom
      base_url: https://fixture.invalid/v1
      model: synthetic-model
      api_key_env: SYNTHETIC_BUILDER_B111_KEY
      admission: required
      capability:
        tool_calls: true
        streaming_usage: true
budget:
  max_turns: 4
  max_tool_calls: 6
  max_wall_time: 120s
`)
	if e := os.WriteFile(configPath, rawCfg, 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(configPath, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	scope := WorkflowScope{Workspace: workspace, StateDir: state, Config: cfg}
	var trap atomic.Int32
	service := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		trap.Add(1)
		return nil, errors.New("no model construction in receipt fixture")
	}}
	_, hash, e := scope.resolve()
	if e != nil {
		t.Fatal(e)
	}
	profile, fp, e := admissionProfile(cfg)
	if e != nil {
		t.Fatal(e)
	}
	store, e := provider.OpenEvidenceStore(state, hash)
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic declared evidence, not an actual physical probe. The true
	// process test independently exercises the original TLS provider route.
	ev := provider.ProviderProbeEvidence{SchemaVersion: 1, Selection: profile.Selection, ProbeContractVersion: provider.CurrentProbeContractVersion,
		Observations: provider.EvidenceObservations{UsageStreamed: provider.ObservationObservedTrue, StopReasonsState: provider.StateObserved,
			StopReasons: []string{"stop"}, ToolRoundtrip: provider.RoundtripOK, ModelRevisionState: provider.StateNotObserved},
		Outcome: provider.EvidenceOutcomeCompleted, ProbedAt: time.Now().UTC()}
	evID, e := store.Append(&ev)
	if e != nil {
		t.Fatal(e)
	}
	decision := provider.ProviderAdmissionDecision{SchemaVersion: 1, EvidenceFingerprint: evID,
		Binding:  provider.AdmissionBinding{RequestProfileFingerprint: fp, ConfigFingerprint: cfg.Fingerprint()},
		Decision: provider.DecisionAdmitted, DecidedAt: time.Now().UTC(), Authority: provider.AuthorityMaintainer, Reason: "synthetic fixture only"}
	if _, e = RecordMaintainerProviderAdmission(t.Context(), state, hash, decision, profile.Selection); e != nil {
		t.Fatal(e)
	}
	intent := "Compare two independent fixture sources."
	raw := []byte(`{"name":"Fixture","nodes":[{"id":"a","kind":"analyse","goal":"Read source A"},{"id":"b","kind":"analyse","goal":"Read source B"},{"id":"join","kind":"summarize","goal":"Compare answers","depends_on":["a","b"]},{"id":"human","kind":"human","goal":"Await human review","depends_on":["join"]}]}`)
	view, e := service.PreviewWorkflowBuilder(t.Context(), scope, intent, raw)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = service.SaveWorkflowBuilderVersion(t.Context(), scope, "fixture-graph", 0, intent, raw, view.Digest); e != nil {
		t.Fatal(e)
	}
	selection := BuilderAgentSelection{DraftID: "fixture-graph", Revision: 1, Preset: "fixture", LaunchID: "fixture-launch"}
	manual, e := service.PreviewBuilderAgentParallelRootsV1(t.Context(), scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	selection.ParallelBudget = &workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 9, CueVersion: 1}
	review, e := service.PreviewBuilderAgentParallelAutoJoinV1(t.Context(), scope, selection)
	if e != nil {
		t.Fatal(e)
	}
	reviewPath := filepath.Join(files, "review.json")
	encoded, e := json.Marshal(review)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(reviewPath, encoded, 0600); e != nil {
		t.Fatal(e)
	}
	return service, scope, reviewPath, configPath, review, manual, &trap
}

func TestBuilderAutoJoinHostReserveConsumeColdB111(t *testing.T) {
	service, scope, reviewPath, configPath, review, manual, trap := builderAutoJoinHostFixtureB111(t)
	ctx := t.Context()
	c := review.Claim
	nonce := strings.Repeat("a", 64)
	wrong := strings.Repeat("b", 64)
	s, e := resolveBuilderParallelScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	if e = builderAutoJoinHostAllowedV1(ctx, s, c, nil); e != nil {
		t.Fatal("old foreground absent slot", e)
	}
	if _, e = service.builderAutoJoinHostReviewV1(ctx, scope, review, c.ReviewDigest); e != nil {
		t.Fatal("fixture original current review", e)
	}
	if e = builderAutoJoinHostUnclaimedV1(ctx, s, c); e != nil {
		t.Fatal("fixture original unclaimed", e)
	}
	if _, _, _, _, e = builderAutoJoinHostInputPinsV1(s, c, reviewPath, configPath); e != nil {
		home, _ := os.UserHomeDir()
		hi, _ := os.Stat(home)
		rp, r, re := builderAutoJoinHostReviewedFileV1(reviewPath, c.ReviewDigest)
		cp, _, ce := builderAutoJoinHostFileV1(configPath, builderAutoJoinHostConfigLimitV1)
		cfg, cge := config.Load(configPath, config.Overrides{})
		_ = rp
		_ = cp
		t.Fatalf("fixture pins fail e=%v workspacePrivate=%t stateMode=%o statePrivate=%t homePrivate=%t reviewErr=%v sameClaim=%t configErr=%v loadErr=%v configEqual=%t keyEnvSet=%t workspaceKeyMeta=%t homeKeyMeta=%t", e, goalWatchOwnDirV1(s.workspaceInfo), s.stateInfo.Mode().Perm(), detachedObservationDirectoryInfo(s.stateInfo), goalWatchOwnDirV1(hi), re, reflect.DeepEqual(r.Claim, c), ce, cge, reflect.DeepEqual(cfg, scope.Config), os.Getenv(scope.Config.Provider.APIKeyEnv) != "", goalWatchCredentialPathV1(scope.Workspace, ".agent"), goalWatchCredentialPathV1(home, ".yifold"))
	}
	launch, e := service.ReserveBuilderAutoJoinHostV1(ctx, scope, review, c.ReviewDigest, reviewPath, configPath, nonce)
	if e != nil || launch.Status != "launch_reserved" || launch.Team != nil || launch.RootRunIDs[0] != c.Claims[0].RunID ||
		launch.RootRunIDs[1] != c.Claims[1].RunID || launch.JoinRunID != c.AutoJoin.Join.RunID ||
		launch.TotalMaxModelRequests != c.AutoJoin.TotalMaxModelRequests || launch.ExpiresAt.Format(time.RFC3339Nano) != c.AutoJoin.Deadline {
		t.Fatal("exact reserve failed", e)
	}
	base, e := builderAutoJoinHostBaseV1(s, false)
	if e != nil {
		t.Fatal(e)
	}
	defer base.Close()
	ln, cn := builderAutoJoinHostNamesV1(c.LaunchID)
	record, pin, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostLaunchV1](base, ln)
	expectedNonce, _ := builderAutoJoinHostNonceV1(nonce)
	if e != nil || record.NonceDigest != expectedNonce || strings.Contains(string(pin.Raw), nonce) {
		t.Fatal("nonce not pinned privately", e)
	}
	empty := func() {
		t.Helper()
		if x, e := builderAutoJoinHostLiteralStateV1(base, cn); e != nil || x || !builderAutoJoinHostPinCurrentV1(base, pin) {
			t.Fatal("unexpected consumption or changed launch", e)
		}
	}
	empty()
	if _, e = service.ReserveBuilderAutoJoinHostV1(ctx, scope, review, c.ReviewDigest, reviewPath, configPath, wrong); e == nil {
		t.Fatal("duplicate launch slot")
	}
	if _, e = service.StartBuilderAgentParallelAutoJoinV1(ctx, scope, review, c.ReviewDigest, nil); e == nil {
		t.Fatal("foreground auto claimed reserved slot")
	}
	if _, e = service.StartBuilderAgentParallelRootsV1(ctx, scope, manual, manual.Claim.ReviewDigest, nil); e == nil {
		t.Fatal("foreground manual claimed reserved slot")
	}
	different := c
	different.LaunchID = "another-independent-launch"
	if e = builderAutoJoinHostAllowedV1(ctx, s, different, nil); e != nil {
		t.Fatal("unrelated old launch denied", e)
	}
	var ackCount atomic.Int32
	ackStop := errors.New("synthetic parent ACK lost after consume")
	ack := func(v BuilderAutoJoinHostReceiptV1) error {
		ackCount.Add(1)
		if v.Status != "child_consumed" || v.LaunchDigest != launch.LaunchDigest || v.Team != nil {
			t.Error("bad consume receipt")
		}
		return ackStop
	}
	if _, e = service.ServeBuilderAutoJoinHostV1(ctx, scope, review, c.ReviewDigest, launch.LaunchDigest, reviewPath, configPath, wrong, ack, nil); e == nil || ackCount.Load() != 0 {
		t.Fatal("wrong nonce consumed")
	}
	empty()
	if _, e = service.ServeBuilderAutoJoinHostV1(ctx, scope, review, c.ReviewDigest, launch.LaunchDigest, reviewPath, configPath, nonce, ack, nil); !errors.Is(e, ackStop) || ackCount.Load() != 1 {
		t.Fatal("original consume not observed", e)
	}
	_, m, e := builderAutoJoinHostReadPinV1[builderAutoJoinHostConsumeV1](base, cn)
	if e != nil || !builderAutoJoinHostPinCurrentV1(base, m) {
		t.Fatal("missing durable consume", e)
	}
	if _, e = service.ServeBuilderAutoJoinHostV1(ctx, scope, review, c.ReviewDigest, launch.LaunchDigest, reviewPath, configPath, nonce, ack, nil); e == nil || ackCount.Load() != 1 {
		t.Fatal("original resumed after lost ACK")
	}
	if !builderAutoJoinHostPinCurrentV1(base, pin) || !builderAutoJoinHostPinCurrentV1(base, m) || trap.Load() != 0 {
		t.Fatal("receipt rewritten or model constructed")
	}
	if e = builderAutoJoinHostUnclaimedV1(ctx, s, c); e != nil {
		t.Fatal("workflow or run unexpectedly claimed", e)
	}
	cold, e := service.ReadBuilderAutoJoinHostV1(ctx, scope, c.LaunchID, c.ReviewDigest, "")
	if e != nil || cold.Status != "child_consumed" || cold.LaunchDigest != launch.LaunchDigest || cold.Team != nil {
		t.Fatal("cold original failed", e)
	}
	encoded, _ := canonicaljson.Marshal(cold)
	if strings.Contains(string(encoded), nonce) || strings.Contains(string(encoded), expectedNonce) {
		t.Fatal("nonce leaked into public receipt")
	}
	if e = os.Remove(configPath); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(reviewPath); e != nil {
		t.Fatal(e)
	}
	second, e := service.ReadBuilderAutoJoinHostV1(ctx, scope, c.LaunchID, c.ReviewDigest, launch.LaunchDigest)
	if e != nil || !reflect.DeepEqual(second, cold) {
		t.Fatal("historical read depends on current inputs", e)
	}
	if _, e = service.ReadBuilderAutoJoinHostV1(ctx, scope, c.LaunchID, c.ReviewDigest, residentDigest([]byte("other digest"))); e == nil {
		t.Fatal("foreign launch digest accepted")
	}
	// A malformed or replaced exact receipt is not reusable authority.
	if e = os.Remove(filepath.Join(s.scope.StateDir, "runtime-host-"+strings.TrimPrefix(s.hash, "sha256:"), cn)); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(base, cn, []byte("{}")); e != nil {
		t.Fatal(e)
	}
	if _, e = service.ReadBuilderAutoJoinHostV1(ctx, scope, c.LaunchID, c.ReviewDigest, ""); e == nil {
		t.Fatal("invalid consume observed")
	}
	if e = builderAutoJoinHostAllowedV1(ctx, s, c, nil); e == nil {
		t.Fatal("invalid consumed marker converted into foreground authority")
	}
	if trap.Load() != 0 {
		t.Fatal("unexpected model construction")
	}
}

func TestBuilderAutoJoinHostLegacyAncestorV1(t *testing.T) {
	if !goalWatchPlatformV1() {
		t.Skip("Darwin-only host marker")
	}
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	workspace := filepath.Join(state, "project")
	if e = os.Mkdir(workspace, 0700); e != nil {
		t.Fatal(e)
	}
	s, e := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: workspace, StateDir: state, Config: config.Defaults()})
	if e != nil {
		t.Fatal("old foreground scope ceased to resolve", e)
	}
	c := workflow.BuilderAgentParallelRootsClaimV1{LaunchID: "legacy-launch"}
	if e = builderAutoJoinHostAllowedV1(t.Context(), s, c, nil); e != nil {
		t.Fatal("old foreground ancestor scope denied", e)
	}
	if b, e := builderAutoJoinHostBaseV1(s, true); e == nil {
		b.Close()
		t.Fatal("detached host allowed ancestor scope")
	}
}

func TestBuilderAutoJoinHostNonceAndExpiryShapeV1(t *testing.T) {
	for _, raw := range []string{"", strings.Repeat("A", 64), strings.Repeat("z", 64), strings.Repeat("a", 62)} {
		if _, e := builderAutoJoinHostNonceV1(raw); e == nil {
			t.Fatal("noncanonical nonce accepted")
		}
	}
	accepted := time.Now().UTC().Add(-2 * time.Minute)
	l := builderAutoJoinHostLaunchV1{Mode: builderAutoJoinHostModeV1, LaunchDigest: residentDigest([]byte("exact fixture")), CreatedAt: accepted, ExpiresAt: accepted.Add(time.Minute)}
	m := builderAutoJoinHostConsumeV1{Mode: l.Mode, LaunchDigest: l.LaunchDigest, At: l.ExpiresAt}
	if builderAutoJoinHostConsumeMatchesV1(m, l) {
		t.Fatal("deadline equality consumed")
	}
	m.At = l.ExpiresAt.Add(-time.Nanosecond)
	if !builderAutoJoinHostConsumeMatchesV1(m, l) {
		t.Fatal("historical timely consume lost")
	}
}
