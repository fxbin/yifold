package workflow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

// B104 typed shape, independent of the new cue field.
type builderParallelBudgetOldB105 struct {
	RootMaxTurns          int    `json:"root_max_turns"`
	RootMaxToolCalls      int    `json:"root_max_tool_calls"`
	TotalMaxModelRequests uint64 `json:"total_max_model_requests"`
}
type builderParallelClaimOldB105 struct {
	builderParallelLegacyRootsB95
	AutoJoin *BuilderAgentParallelAutoJoinPermitV1 `json:"auto_join_v1,omitempty"`
	Budget   *builderParallelBudgetOldB105         `json:"budget,omitempty"`
}

func builderParallelCueFixtureB105(t *testing.T, at time.Time, cue int) (string, BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	w, c := builderParallelBudgetFixtureB104(t, at, 4, 6, 9)
	c.ReviewDigest = ""
	raw, err := canonicaljson.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err = json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	var budget map[string]json.RawMessage
	if err = json.Unmarshal(obj["budget"], &budget); err != nil {
		t.Fatal(err)
	}
	budget["cue_version"], err = json.Marshal(cue)
	if err != nil {
		t.Fatal(err)
	}
	obj["budget"], err = canonicaljson.Marshal(budget)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = canonicaljson.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	// 从显式原始字段独立计算摘要。旧 reader 不可静默忽略新许可。
	c.ReviewDigest, err = canonicaljson.Fingerprint("yifold.builder-agent.parallel-roots-review.v1", struct {
		WorkspaceHash string          `json:"workspace_hash"`
		Claim         json.RawMessage `json:"claim"`
	}{w, raw})
	if err != nil {
		t.Fatal(err)
	}
	return w, c
}

func TestBuilderAgentParallelBudgetCueB105OriginalReview(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelCueFixtureB105(t, at, 1)
	e, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(e.Payload, []byte(`"cue_version":1`)) {
		t.Fatal("explicit cue not frozen")
	}
	r, err := ProjectBuilderAgentParallelRootsV1([]Event{e})
	if err != nil || !reflect.DeepEqual(r.Claim, c) {
		t.Fatal("cold exact cue", err)
	}
	j := builderParallelAutoDerivedJoinB95(t, r, at.Add(time.Second))
	je, err := NewBuilderAgentParallelJoinEventV1(r, j, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	cold, err := ProjectBuilderAgentParallelRootsV1([]Event{e, je})
	if err != nil || !reflect.DeepEqual(cold.Claim, c) || cold.Join == nil || !reflect.DeepEqual(*cold.Join, j) {
		t.Fatal("derived join lost cue", err)
	}
	var old builderParallelClaimOldB105
	if err = json.Unmarshal(e.Payload, &old); err != nil {
		t.Fatal(err)
	}
	raw, err := canonicaljson.Marshal(old)
	if err != nil || bytes.Equal(raw, e.Payload) {
		t.Fatal("old exact typed reader silently accepted cue", err)
	}
}

func TestBuilderAgentParallelBudgetCueB105OldBytes(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelBudgetFixtureB104(t, at, 4, 6, 9)
	e, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	var old builderParallelClaimOldB105
	if err = json.Unmarshal(e.Payload, &old); err != nil {
		t.Fatal(err)
	}
	raw, err := canonicaljson.Marshal(old)
	if err != nil || !bytes.Equal(raw, e.Payload) {
		t.Fatal("B104 exact payload changed", err)
	}
	old.ReviewDigest = ""
	h, err := canonicaljson.Fingerprint("yifold.builder-agent.parallel-roots-review.v1", struct {
		WorkspaceHash string                      `json:"workspace_hash"`
		Claim         builderParallelClaimOldB105 `json:"claim"`
	}{w, old})
	if err != nil || h != c.ReviewDigest {
		t.Fatal("B104 review digest changed", err)
	}
}

func TestBuilderAgentParallelBudgetCueB105RejectTamper(t *testing.T) {
	at := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		mutate func(*BuilderAgentParallelRootsClaimV1)
	}{
		{"future_version", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.CueVersion = 2 }},
		{"negative_version", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.CueVersion = -1 }},
		{"manual", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin = nil }},
		{"under_reserved", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.TotalMaxModelRequests = 8 }},
		{"extra_allowance", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.TotalMaxModelRequests = 10 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, c := builderParallelCueFixtureB105(t, at, 1)
			tc.mutate(&c)
			var err error
			c.ReviewDigest, err = BuilderAgentParallelReviewDigestV1(w, c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = NewBuilderAgentParallelRootsEventV1(w, c, at); err == nil {
				t.Fatal("tampered claim accepted with recomputed digest")
			}
		})
	}
	w, c := builderParallelCueFixtureB105(t, at, 1)
	e, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	c.Budget.CueVersion = 0
	if _, err = NewBuilderAgentParallelRootsEventV1(w, c, at); err == nil {
		t.Fatal("cue stripped with original digest")
	}
	for _, encoded := range []string{`"cue_version":0`, `"cue_version":null`, `"cue_version":1,"cue_version":1`, `"cue_version":1.0`, `"cue_version":1,"unrecognized":true`} {
		bad := e
		bad.Payload = bytes.Replace(e.Payload, []byte(`"cue_version":1`), []byte(encoded), 1)
		if bytes.Equal(bad.Payload, e.Payload) {
			t.Fatal("fixture failed to mutate")
		}
		bad.EventHash, err = ComputeEventHash(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ProjectBuilderAgentParallelRootsV1([]Event{bad}); err == nil {
			t.Fatal("accepted noncanonical or unknown cue", encoded)
		}
	}
	// Even a changed typed version rehash cannot consume a previously frozen Join.
	r, err := ProjectBuilderAgentParallelRootsV1([]Event{e})
	if err != nil {
		t.Fatal(err)
	}
	j := builderParallelAutoDerivedJoinB95(t, r, at.Add(time.Second))
	j.AutoJoinGrantDigest = c.ReviewDigest
	// c.ReviewDigest is still the immutable original; replace it with actual no-cue fingerprint.
	j.AutoJoinGrantDigest, err = BuilderAgentParallelReviewDigestV1(w, c)
	if err != nil {
		t.Fatal(err)
	}
	j.ReviewDigest, err = BuilderAgentParallelJoinReviewDigestV1(w, j)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = NewBuilderAgentParallelJoinEventV1(r, j, at.Add(time.Second)); err == nil {
		t.Fatal("wrong no-cue grant consumed original join")
	}
}
