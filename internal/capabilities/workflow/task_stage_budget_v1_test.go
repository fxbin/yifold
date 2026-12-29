package workflow

import (
	"bytes"
	"encoding/json"
	"testing"
)

func b164InjectPartition(t *testing.T, d Definition, raw string) Definition {
	t.Helper()
	bytes, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(bytes, &fields); err != nil {
		t.Fatal(err)
	}
	fields["stage_model_budgets"] = json.RawMessage(raw)
	bytes, err = json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	var restored Definition
	if err = json.Unmarshal(bytes, &restored); err != nil {
		t.Fatal(err)
	}
	return restored
}

func TestB164FrozenStageBudgetRoundTrip(t *testing.T) {
	old := b115InjectProfiles(t, b115OrdinaryDefinition(t), map[int]string{0: b115FileEditOnly})
	before, e := json.Marshal(old)
	if e != nil || bytes.Contains(before, []byte("stage_model_budgets")) {
		t.Fatal("omission changed original bytes", e)
	}
	d := b164InjectPartition(t, old, `{"worker":3,"review":2}`)
	if e = d.Validate(); e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(d)
	if e != nil || !bytes.Contains(raw, []byte(`"stage_model_budgets":{"worker":3,"review":2}`)) {
		t.Fatal("explicit budget silently dropped", e)
	}
	var cold Definition
	if e = json.Unmarshal(raw, &cold); e != nil || cold.Validate() != nil {
		t.Fatal("cold decode", e)
	}
	round, e := json.Marshal(cold)
	if e != nil || !bytes.Equal(raw, round) {
		t.Fatal("partition roundtrip drift", e)
	}
}

func TestB164InvalidStageBudgetFailsClosed(t *testing.T) {
	selected := b115InjectProfiles(t, b115OrdinaryDefinition(t), map[int]string{0: b115FileEditOnly})
	for _, tc := range []struct {
		name, raw string
		change    func(*Definition)
	}{
		{"zero worker", `{"worker":0,"review":5}`, nil},
		{"zero reviewer", `{"worker":5,"review":0}`, nil},
		{"sum smaller", `{"worker":2,"review":2}`, nil},
		{"sum larger", `{"worker":4,"review":2}`, nil},
		{"overflow", `{"worker":18446744073709551615,"review":1}`, nil},
		{"unsafe number", `{"worker":9007199254740991,"review":1}`, func(d *Definition) { d.MaxModelRequests = 9007199254740992 }},
		{"no profile", `{"worker":3,"review":2}`, func(d *Definition) { d.Nodes[0].CapabilityProfile = "" }},
		{"unlimited", `{"worker":3,"review":2}`, func(d *Definition) { d.MaxModelRequests = 0 }},
		{"issue", `{"worker":3,"review":2}`, func(d *Definition) { d.IssueSourceDigest = definitionTestHash }},
		{"rework", `{"worker":3,"review":2}`, func(d *Definition) { d.Nodes[0].MaxAttempts = 2 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := b164InjectPartition(t, selected, tc.raw)
			if tc.change != nil {
				tc.change(&d)
			}
			if e := d.Validate(); e == nil {
				t.Fatal("invalid partition accepted")
			}
		})
	}
}

func TestB164StageBudgetLookup(t *testing.T) {
	d := b164InjectPartition(t, b115InjectProfiles(t, b115OrdinaryDefinition(t), map[int]string{0: b115FileEditOnly}), `{"worker":3,"review":2}`)
	for stage, want := range map[string]uint64{"worker": 3, "review": 2, "program": 0, "accept": 0} {
		got, partitioned, e := d.StageModelRequestLimitV1(stage)
		if e != nil || !partitioned || got != want {
			t.Fatal(stage, got, partitioned, e)
		}
	}
	if _, _, e := d.StageModelRequestLimitV1("other"); e == nil {
		t.Fatal("unknown stage accepted")
	}
	d.StageModelBudgets = nil
	got, partitioned, e := d.StageModelRequestLimitV1("worker")
	if e != nil || partitioned || got != 5 {
		t.Fatal("legacy changed", got, partitioned, e)
	}
}
