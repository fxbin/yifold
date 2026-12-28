package workflow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

// These two declarations are the exact pre-B95 typed schema10 payload shapes.
// Their canonical marshal and digest reproduce old readers without executing
// a different binary. Actual old reader source can be built only on formal GO.
type builderParallelLegacyRootsB95 struct {
	LaunchID                string                             `json:"launch_id"`
	DraftID                 string                             `json:"draft_id"`
	DraftRevision           uint64                             `json:"draft_revision"`
	DraftDigest             string                             `json:"draft_digest"`
	IntentDigest            string                             `json:"intent_digest"`
	Draft                   BuilderDraft                       `json:"draft"`
	ScopeDigest             string                             `json:"scope_digest"`
	ConfigFingerprint       string                             `json:"config_fingerprint"`
	WorkerConfigFingerprint string                             `json:"worker_config_fingerprint"`
	AdmissionDigest         string                             `json:"admission_digest"`
	ProviderPreset          string                             `json:"provider_preset"`
	ReviewedAt              string                             `json:"reviewed_at"`
	ValidUntil              string                             `json:"valid_until"`
	MaxWallSeconds          int                                `json:"max_wall_seconds"`
	Claims                  [2]BuilderAgentParallelRootClaimV1 `json:"claims"`
	ReviewDigest            string                             `json:"review_digest"`
}
type builderParallelLegacyJoinB95 struct {
	RootClaimHash string                               `json:"root_claim_hash"`
	Roots         [2]BuilderAgentParallelAnswerProofV1 `json:"roots"`
	Claims        [1]BuilderAgentParallelRootClaimV1   `json:"claims"`
	ContextDigest string                               `json:"context_digest"`
	ContextBytes  int64                                `json:"context_bytes"`
	ReviewedAt    string                               `json:"reviewed_at"`
	ValidUntil    string                               `json:"valid_until"`
	ReviewDigest  string                               `json:"review_digest"`
}

func builderParallelAutoFixtureB95(t *testing.T, at time.Time) (string, BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	w, c := builderParallelClaimFixture(t, at)
	n := c.Draft.Nodes[2]
	c.AutoJoin = &BuilderAgentParallelAutoJoinPermitV1{
		Mode: BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true,
		Deadline:              at.Add(time.Duration(c.MaxWallSeconds) * time.Second).UTC().Format(time.RFC3339Nano),
		TotalMaxModelRequests: 5,
		Join:                  BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: 1},
	}
	var e error
	c.ReviewDigest, e = BuilderAgentParallelReviewDigestV1(w, c)
	if e != nil {
		t.Fatal(e)
	}
	return w, c
}
func builderParallelAutoDerivedJoinB95(t *testing.T, r BuilderAgentParallelRootsReservationV1, at time.Time) BuilderAgentParallelJoinClaimV1 {
	t.Helper()
	c := builderParallelJoinFixtureV1(t, r, at)
	c.Claims[0] = r.Claim.AutoJoin.Join
	c.ReviewedAt, c.ValidUntil = r.Claim.ReviewedAt, r.Claim.ValidUntil
	c.AutoJoinGrantDigest = r.Claim.ReviewDigest
	var e error
	c.ReviewDigest, e = BuilderAgentParallelJoinReviewDigestV1(r.WorkspaceHash, c)
	if e != nil {
		t.Fatal(e)
	}
	return c
}

func TestBuilderAgentParallelAutoJoinB95OldCanonical(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelClaimFixture(t, at)
	root, e := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if e != nil {
		t.Fatal(e)
	}
	// Explicit null is not equivalent to the omitted old field even when
	// the complete event hash and canonical JSON members are recomputed.
	nullRoot := root
	var ne error
	nullRoot.Payload, ne = canonicaljson.NormalizeObjectMembers(append(append([]byte{}, root.Payload[:len(root.Payload)-1]...), []byte(`,"auto_join_v1":null}`)...))
	if ne != nil {
		t.Fatal(ne)
	}
	nullRoot.EventHash, ne = ComputeEventHash(nullRoot)
	if ne != nil {
		t.Fatal(ne)
	}
	if _, ne = ProjectBuilderAgentParallelRootsV1([]Event{nullRoot}); ne == nil {
		t.Fatal("raw null marker accepted as legacy root")
	}
	var oldRoot builderParallelLegacyRootsB95
	if e = json.Unmarshal(root.Payload, &oldRoot); e != nil {
		t.Fatal(e)
	}
	raw, e := canonicaljson.Marshal(oldRoot)
	if e != nil || !bytes.Equal(raw, root.Payload) {
		t.Fatal("old typed root bytes changed", e)
	}
	oldRoot.ReviewDigest = ""
	h, e := canonicaljson.Fingerprint("yifold.builder-agent.parallel-roots-review.v1", struct {
		WorkspaceHash string                        `json:"workspace_hash"`
		Claim         builderParallelLegacyRootsB95 `json:"claim"`
	}{w, oldRoot})
	if e != nil || h != c.ReviewDigest {
		t.Fatal("old root review digest changed", e)
	}
	r, e := ProjectBuilderAgentParallelRootsV1([]Event{root})
	if e != nil {
		t.Fatal(e)
	}
	jc := builderParallelJoinFixtureV1(t, r, at.Add(time.Second))
	je, e := NewBuilderAgentParallelJoinEventV1(r, jc, at.Add(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	mixed := jc
	mixed.AutoJoinGrantDigest = c.ReviewDigest
	mixed.ReviewDigest, _ = BuilderAgentParallelJoinReviewDigestV1(w, mixed)
	if _, e = NewBuilderAgentParallelJoinEventV1(r, mixed, at.Add(time.Second)); e == nil {
		t.Fatal("manual roots accepted auto marker")
	}
	var oldJoin builderParallelLegacyJoinB95
	if e = json.Unmarshal(je.Payload, &oldJoin); e != nil {
		t.Fatal(e)
	}
	raw, e = canonicaljson.Marshal(oldJoin)
	if e != nil || !bytes.Equal(raw, je.Payload) {
		t.Fatal("old typed Join bytes changed", e)
	}
	oldJoin.ReviewDigest = ""
	h, e = canonicaljson.Fingerprint("yifold.builder-agent.parallel-join-review.v1", struct {
		WorkspaceHash string                       `json:"workspace_hash"`
		Claim         builderParallelLegacyJoinB95 `json:"claim"`
	}{w, oldJoin})
	if e != nil || h != jc.ReviewDigest {
		t.Fatal("old Join review digest changed", e)
	}
	w, auto := builderParallelAutoFixtureB95(t, at)
	ae, e := NewBuilderAgentParallelRootsEventV1(w, auto, at)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(ae.Payload, &oldRoot); e != nil {
		t.Fatal(e)
	}
	raw, e = canonicaljson.Marshal(oldRoot)
	if e != nil || bytes.Equal(raw, ae.Payload) {
		t.Fatal("legacy typed exact re-encoding would accept unknown marker", e)
	}
	ar, e := ProjectBuilderAgentParallelRootsV1([]Event{ae})
	if e != nil {
		t.Fatal(e)
	}
	aj := builderParallelAutoDerivedJoinB95(t, ar, at.Add(time.Second))
	aje, e := NewBuilderAgentParallelJoinEventV1(ar, aj, at.Add(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(aje.Payload, &oldJoin); e != nil {
		t.Fatal(e)
	}
	raw, e = canonicaljson.Marshal(oldJoin)
	if e != nil || bytes.Equal(raw, aje.Payload) {
		t.Fatal("legacy typed exact Join re-encoding would accept unknown marker", e)
	}
}

func TestBuilderAgentParallelAutoJoinB95OriginalPermit(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelAutoFixtureB95(t, at)
	// Reserve at an elapsed nonzero original time, prove deadline not renewed.
	root, e := NewBuilderAgentParallelRootsEventV1(w, c, at.Add(time.Second))
	if e != nil {
		t.Fatal(e)
	}
	r, e := ProjectBuilderAgentParallelRootsV1([]Event{root})
	if e != nil {
		t.Fatal(e)
	}
	deadline, e := BuilderAgentParallelAutoJoinDeadlineV1(c)
	if e != nil || !deadline.Equal(at.Add(180*time.Second)) {
		t.Fatal(deadline, e)
	}
	for _, mutate := range []func(*BuilderAgentParallelRootsClaimV1){
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Mode = "manual" },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.AllowOriginalRootAnswers = false },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.TotalMaxModelRequests = 6 },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.TotalMaxModelRequests = 4 },
		func(c *BuilderAgentParallelRootsClaimV1) {
			c.AutoJoin.Deadline = at.Add(181 * time.Second).Format(time.RFC3339Nano)
		},
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.RunID = c.Claims[0].RunID },
		func(c *BuilderAgentParallelRootsClaimV1) {
			c.AutoJoin.Join.CreationEventID = c.Claims[1].CreationEventID
		},
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.SessionID = c.Claims[0].SessionID },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.StepID = c.Claims[0].StepID },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.Allowance = 2 },
		func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.GoalDigest = c.Claims[0].GoalDigest },
	} {
		bad := c
		permit := *c.AutoJoin
		bad.AutoJoin = &permit
		mutate(&bad)
		bad.ReviewDigest, _ = BuilderAgentParallelReviewDigestV1(w, bad)
		if _, e = NewBuilderAgentParallelRootsEventV1(w, bad, at); e == nil {
			t.Fatal("wrong original permit accepted")
		}
	}
	if _, e = NewBuilderAgentParallelRootsEventV1(w, c, deadline); e == nil {
		t.Fatal("root claimed after original deadline")
	}
	j := builderParallelAutoDerivedJoinB95(t, r, at.Add(2*time.Second))
	je, e := NewBuilderAgentParallelJoinEventV1(r, j, deadline.Add(-time.Nanosecond))
	if e != nil {
		t.Fatal(e)
	}
	cold, e := ProjectBuilderAgentParallelRootsV1([]Event{root, je})
	if e != nil || cold.Join == nil || !reflect.DeepEqual(*cold.Join, j) || !reflect.DeepEqual(cold.Claim, c) {
		t.Fatal(e)
	}
	if _, e = NewBuilderAgentParallelJoinEventV1(r, j, deadline); e == nil {
		t.Fatal("Join deadline renewed")
	}
	for _, mutate := range []func(*BuilderAgentParallelJoinClaimV1){
		func(j *BuilderAgentParallelJoinClaimV1) { j.AutoJoinGrantDigest = "" },
		func(j *BuilderAgentParallelJoinClaimV1) {
			j.AutoJoinGrantDigest = builderParallelDigestV1("other grant")
		},
		func(j *BuilderAgentParallelJoinClaimV1) { j.Claims[0].RunID = domain.NewRunID() },
		func(j *BuilderAgentParallelJoinClaimV1) { j.Claims[0].CreationEventID = domain.NewID("evt") },
		func(j *BuilderAgentParallelJoinClaimV1) { j.Claims[0].SessionID = domain.NewID("session") },
		func(j *BuilderAgentParallelJoinClaimV1) {
			j.ReviewedAt = at.Add(time.Second).Format(time.RFC3339Nano)
			j.ValidUntil = at.Add(time.Second + 5*time.Minute).Format(time.RFC3339Nano)
		},
	} {
		bad := j
		mutate(&bad)
		bad.ReviewDigest, _ = BuilderAgentParallelJoinReviewDigestV1(w, bad)
		if _, e = NewBuilderAgentParallelJoinEventV1(r, bad, at.Add(2*time.Second)); e == nil {
			t.Fatal("wrong derived exact permit accepted")
		}
	}
	manual := builderParallelJoinFixtureV1(t, r, at.Add(2*time.Second))
	if _, e = NewBuilderAgentParallelJoinEventV1(r, manual, at.Add(2*time.Second)); e == nil {
		t.Fatal("ordinary separate manual Join over auto")
	}
	// The old exact typed parser rejects null/duplicate/unknown marker encoding.
	for _, body := range [][]byte{
		bytes.Replace(root.Payload, []byte(`"allow_original_root_answers":true`), []byte(`"allow_original_root_answers":true,"allow_original_root_answers":true`), 1),
		bytes.Replace(root.Payload, []byte(`"auto_join_v1":`), []byte(`"unknown_auto_join_v1":`), 1),
	} {
		if bytes.Equal(body, root.Payload) {
			t.Fatal("broken test mutation")
		}
		ev := root
		ev.Payload = body
		ev.EventHash, _ = ComputeEventHash(ev)
		if _, e = ProjectBuilderAgentParallelRootsV1([]Event{ev}); e == nil {
			t.Fatal("noncanonical marker accepted")
		}
	}
}
