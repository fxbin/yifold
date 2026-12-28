package workflow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func builderParallelClaimFixture(t *testing.T, at time.Time) (string, BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	w := builderParallelDigestV1("isolated workspace")
	raw := []byte(`{"name":"Independent comparison","nodes":[{"id":"east","kind":"analyse","goal":"Read east"},{"id":"west","kind":"analyse","goal":"Read west"},{"id":"join","kind":"summarize","goal":"Compare","depends_on":["east","west"]},{"id":"human","kind":"human","goal":"Human review","depends_on":["join"]}]}`)
	review, err := ReviewBuilderDraft(w, "Check two actual sources", raw)
	if err != nil {
		t.Fatal(err)
	}
	c := BuilderAgentParallelRootsClaimV1{LaunchID: "parallel-fixture", DraftID: "fixture-draft", DraftRevision: 1, DraftDigest: review.Digest, IntentDigest: review.IntentDigest, Draft: review.Draft,
		ScopeDigest: builderParallelDigestV1("physical root"), ConfigFingerprint: builderParallelDigestV1("original config"), WorkerConfigFingerprint: builderParallelDigestV1("readonly config"),
		AdmissionDigest: builderParallelDigestV1("admission seals"), ProviderPreset: "named-local", ReviewedAt: at.UTC().Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).UTC().Format(time.RFC3339Nano), MaxWallSeconds: 180}
	for i := range c.Claims {
		n := review.Draft.Nodes[i]
		c.Claims[i] = BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: 2}
	}
	c.ReviewDigest, err = BuilderAgentParallelReviewDigestV1(w, c)
	if err != nil {
		t.Fatal(err)
	}
	return w, c
}

func TestBuilderAgentParallelRootsV1PureClaim(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelClaimFixture(t, at)
	event, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	out, err := ProjectBuilderAgentParallelRootsV1([]Event{event})
	if err != nil || !reflect.DeepEqual(out.Claim, c) || out.WorkflowID != BuilderAgentParallelRootsIDV1(w, c.LaunchID) {
		t.Fatal(out, err)
	}
	if _, err = Project([]Event{event}); err == nil {
		t.Fatal("ordinary projector accepted reserved pair")
	}
	if _, err = ProjectBuilderAgentParallelRootsV1([]Event{event, event}); err == nil {
		t.Fatal("duplicate or future claim")
	}
	for _, change := range []func(*BuilderAgentParallelRootsClaimV1){
		func(c *BuilderAgentParallelRootsClaimV1) { c.Claims[0].RunID = c.Claims[1].RunID },
		func(c *BuilderAgentParallelRootsClaimV1) { c.Claims[0].CreationEventID = c.Claims[1].CreationEventID },
		func(c *BuilderAgentParallelRootsClaimV1) { c.Claims[0].SessionID = c.Claims[1].SessionID },
		func(c *BuilderAgentParallelRootsClaimV1) { c.Claims[0], c.Claims[1] = c.Claims[1], c.Claims[0] },
		func(c *BuilderAgentParallelRootsClaimV1) { c.Claims[0].Allowance = 3 },
		func(c *BuilderAgentParallelRootsClaimV1) {
			c.Claims[0].GoalDigest = builderParallelDigestV1("different goal")
		},
		func(c *BuilderAgentParallelRootsClaimV1) { c.MaxWallSeconds = 181 },
		func(c *BuilderAgentParallelRootsClaimV1) {
			c.ValidUntil = at.Add(6 * time.Minute).Format(time.RFC3339Nano)
		},
		func(c *BuilderAgentParallelRootsClaimV1) { c.Draft.Nodes[1].DependsOn = []string{"east"} },
	} {
		_, mut := builderParallelClaimFixture(t, at)
		change(&mut)
		mut.ReviewDigest, _ = BuilderAgentParallelReviewDigestV1(w, mut)
		if _, e := NewBuilderAgentParallelRootsEventV1(w, mut, at); e == nil {
			t.Fatal("malformed exact digest pair accepted")
		}
	}
	if _, e := NewBuilderAgentParallelRootsEventV1(w, c, at.Add(5*time.Minute)); e == nil {
		t.Fatal("claim after review TTL")
	}
	for _, payload := range [][]byte{
		append([]byte(" "), event.Payload...),
		bytes.Replace(event.Payload, []byte(`"allowance":2`), []byte(`"allowance":2,"allowance":2`), 1),
		append(append([]byte{}, event.Payload[:len(event.Payload)-1]...), []byte(`,"unexpected":"x"}`)...),
	} {
		mut := event
		mut.Payload = payload
		mut.EventHash, _ = ComputeEventHash(mut)
		if _, e := ProjectBuilderAgentParallelRootsV1([]Event{mut}); e == nil {
			t.Fatal("noncanonical claim accepted")
		}
	}
	for _, version := range []uint32{1, 2, 8, 9, 11} {
		mut := event
		mut.SchemaVersion = version
		mut.EventHash, _ = ComputeEventHash(mut)
		if _, e := ProjectBuilderAgentParallelRootsV1([]Event{mut}); e == nil {
			t.Fatal("wrong schema accepted", version)
		}
	}
}

// Real existing ordinary projector intentionally keeps its single-running-step contract.
func TestBuilderAgentParallelRootsV1OldSerialGate(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelClaimFixture(t, at)
	id := BuilderAgentParallelRootsIDV1(w, c.LaunchID)
	created := RunCreatedPayload{Steps: []StepSpec{{ID: "east", Index: 0, Kind: StepKindExecute}, {ID: "west", Index: 1, Kind: StepKindExecute}}, PlanSHA256: "sha256:old-plan", ConfigFingerprint: "sha256:old-config", AuthorizationSource: "user:old"}
	var events []Event
	prev := GenesisHash
	for _, p := range []struct {
		kind EventType
		body any
	}{
		{EventRunCreated, created}, {EventStepStarted, StepStartedPayload{StepID: "east"}}, {EventStepStarted, StepStartedPayload{StepID: "west"}},
	} {
		raw, _ := json.Marshal(p.body)
		event, err := NewEvent(EventDraft{WorkflowID: id, WorkspaceHash: w, Type: p.kind, Payload: raw, OccurredAt: at}, uint64(len(events)+1), prev)
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
		prev = event.EventHash
	}
	if _, e := Project(events[:2]); e != nil {
		t.Fatal("ordinary first worker invalid", e)
	}
	if _, e := Project(events); e == nil {
		t.Fatal("ordinary second running worker allowed")
	}
}
