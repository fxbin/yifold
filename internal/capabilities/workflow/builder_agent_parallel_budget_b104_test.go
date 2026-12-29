package workflow

import (
	"bytes"
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

// 使用旧版也能读的输入构造方式，检验显式预算的实际事件边界。
func builderParallelBudgetFixtureB104(t *testing.T, at time.Time, turns, tools int, total uint64) (string, BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	w, c := builderParallelAutoFixtureB95(t, at)
	c.Claims[0].Allowance, c.Claims[1].Allowance = uint64(turns), uint64(turns)
	c.AutoJoin.TotalMaxModelRequests = uint64(2*turns + 1)
	raw, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	var obj map[string]json.RawMessage
	if err = json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	obj["budget"], err = json.Marshal(map[string]any{"root_max_turns": turns, "root_max_tool_calls": tools, "total_max_model_requests": total})
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	c.ReviewDigest, err = BuilderAgentParallelReviewDigestV1(w, c)
	if err != nil {
		t.Fatal(err)
	}
	return w, c
}

func TestBuilderAgentParallelBudgetB104ExpandedOriginalGrant(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelBudgetFixtureB104(t, at, 4, 6, 9)
	e, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(e.Payload, []byte(`"budget":`)) {
		t.Fatal("没有记录显式预算")
	}
	r, err := ProjectBuilderAgentParallelRootsV1([]Event{e})
	if err != nil || !reflect.DeepEqual(r.Claim, c) {
		t.Fatal(err)
	}
	j := builderParallelAutoDerivedJoinB95(t, r, at.Add(time.Second))
	je, err := NewBuilderAgentParallelJoinEventV1(r, j, at.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	cold, err := ProjectBuilderAgentParallelRootsV1([]Event{e, je})
	if err != nil || !reflect.DeepEqual(cold.Claim, c) || !reflect.DeepEqual(*cold.Join, j) {
		t.Fatal(err)
	}
	if _, err = canonicaljson.NormalizeObjectMembers(e.Payload); err != nil {
		t.Fatal(err)
	}
}

func TestBuilderAgentParallelBudgetB104LegacyAutoCanonical(t *testing.T) {
	at := time.Now().UTC()
	w, c := builderParallelAutoFixtureB95(t, at)
	event, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	// 即 B104 前的 typed auto-Join payload；旧版允许两根各两轮。
	type oldAutoClaim struct {
		builderParallelLegacyRootsB95
		AutoJoin *BuilderAgentParallelAutoJoinPermitV1 `json:"auto_join_v1,omitempty"`
	}
	var old oldAutoClaim
	if err = json.Unmarshal(event.Payload, &old); err != nil {
		t.Fatal(err)
	}
	raw, err := canonicaljson.Marshal(old)
	if err != nil || !bytes.Equal(raw, event.Payload) {
		t.Fatal("旧 payload 变化", err)
	}
	old.ReviewDigest = ""
	oldDigest, err := canonicaljson.Fingerprint("yifold.builder-agent.parallel-roots-review.v1", struct {
		WorkspaceHash string       `json:"workspace_hash"`
		Claim         oldAutoClaim `json:"claim"`
	}{w, old})
	if err != nil || oldDigest != c.ReviewDigest {
		t.Fatal("旧 review digest 变化", err)
	}
	r, err := ProjectBuilderAgentParallelRootsV1([]Event{event})
	if err != nil || r.Claim.Budget != nil {
		t.Fatal("旧事件错误解释", err)
	}
	for _, tc := range []struct {
		turns, tools int
		cap          uint64
	}{{1, 1, 3}, {2, 3, 6}, {3, 4, 9}, {4, 6, 9}} {
		w, c := builderParallelBudgetFixtureB104(t, at, tc.turns, tc.tools, tc.cap)
		if _, err := NewBuilderAgentParallelRootsEventV1(w, c, at); err != nil {
			t.Fatal(tc, err)
		}
	}
}

func TestBuilderAgentParallelBudgetB104RejectTamperedAggregate(t *testing.T) {
	at := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		change func(*BuilderAgentParallelRootsClaimV1)
	}{
		{"manual marker", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin = nil }},
		{"zero turns", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxTurns = 0 }},
		{"five turns", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxTurns = 5 }},
		{"negative turns", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxTurns = -1 }},
		{"zero tools", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxToolCalls = 0 }},
		{"seven tools", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxToolCalls = 7 }},
		{"negative tools", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.RootMaxToolCalls = -1 }},
		{"under reserve", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.TotalMaxModelRequests = 6 }},
		{"above total cap", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget.TotalMaxModelRequests = 10 }},
		{"mismatched root", func(c *BuilderAgentParallelRootsClaimV1) {
			c.Claims[1].Allowance = 2
			c.AutoJoin.TotalMaxModelRequests = 6
		}},
		{"overreserved", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.TotalMaxModelRequests = 9 }},
		{"underreserved", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.TotalMaxModelRequests = 6 }},
		{"extra join", func(c *BuilderAgentParallelRootsClaimV1) { c.AutoJoin.Join.Allowance = 2 }},
		{"missing explicit", func(c *BuilderAgentParallelRootsClaimV1) { c.Budget = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, c := builderParallelBudgetFixtureB104(t, at, 3, 4, 9)
			tc.change(&c)
			var err error
			c.ReviewDigest, err = BuilderAgentParallelReviewDigestV1(w, c)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = NewBuilderAgentParallelRootsEventV1(w, c, at); err == nil {
				t.Fatal("invalid budget accepted after digest recomputed")
			}
		})
	}
	w, c := builderParallelBudgetFixtureB104(t, at, 3, 4, 9)
	e, err := NewBuilderAgentParallelRootsEventV1(w, c, at)
	if err != nil {
		t.Fatal(err)
	}
	c.Budget.RootMaxToolCalls = 5
	if _, err = NewBuilderAgentParallelRootsEventV1(w, c, at); err == nil {
		t.Fatal("valid changed budget accepted with old digest")
	}
	for _, body := range [][]byte{
		bytes.Replace(e.Payload, []byte(`"root_max_tool_calls":4`), []byte(`"root_max_tool_calls":4,"root_max_tool_calls":4`), 1),
		bytes.Replace(e.Payload, []byte(`"root_max_tool_calls":4`), []byte(`"unexpected_budget_key":4`), 1),
		bytes.Replace(e.Payload, []byte(`"budget":{"root_max_tool_calls":4,"root_max_turns":3,"total_max_model_requests":9}`), []byte(`"budget":null`), 1),
	} {
		if bytes.Equal(e.Payload, body) {
			t.Fatal("test did not change payload")
		}
		bad := e
		bad.Payload = body
		bad.EventHash, err = ComputeEventHash(bad)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = ProjectBuilderAgentParallelRootsV1([]Event{bad}); err == nil {
			t.Fatal("invalid budget payload accepted with rehashed event")
		}
	}
}
