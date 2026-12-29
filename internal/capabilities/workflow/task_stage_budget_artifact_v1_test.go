package workflow

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func TestB173StageBudgetArtifactCanonicalContract(t *testing.T) {
	old := b115InjectProfiles(t, b115OrdinaryDefinition(t), map[int]string{0: b115FileEditOnly})
	current := b164InjectPartition(t, old, `{"worker":3,"review":2}`)
	if err := current.Validate(); err != nil {
		t.Fatal(err)
	}
	oldRaw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	if err = ValidateStageModelBudgetArtifactV1(append(oldRaw, ' '), old); err != nil {
		t.Fatal("legacy absence changed", err)
	}
	raw := contract.MustEncodeRedactedJSON(current)
	if err = ValidateStageModelBudgetArtifactV1(raw, current); err != nil {
		t.Fatal("canonical positive", err)
	}
	needle := `"stage_model_budgets":` + string(contract.MustEncodeRedactedJSON(current.StageModelBudgets))
	if !strings.Contains(string(raw), needle) {
		t.Fatal("missing member")
	}
	for _, v := range []struct {
		name string
		raw  []byte
	}{
		{"null", []byte(strings.Replace(string(raw), needle, `"stage_model_budgets":null`, 1))},
		{"alias", []byte(strings.Replace(string(raw), needle, strings.Replace(needle, "stage_model_budgets", "Stage_Model_Budgets", 1), 1))},
		{"same duplicate", []byte(strings.Replace(string(raw), needle, needle+","+needle, 1))},
		{"positive then null", []byte(strings.Replace(string(raw), needle, needle+`,"stage_model_budgets":null`, 1))},
		{"nested duplicate", []byte(strings.Replace(string(raw), needle, `"stage_model_budgets":{"review":2,"worker":3,"worker":3}`, 1))},
		{"positive whitespace", append(append([]byte{}, raw...), ' ')},
		{"top-level null", []byte("null")},
	} {
		t.Run(v.name, func(t *testing.T) {
			var d Definition
			if err := json.Unmarshal(v.raw, &d); err != nil {
				t.Fatal("fixture must be valid JSON", err)
			}
			if err := ValidateStageModelBudgetArtifactV1(v.raw, d); err == nil {
				t.Fatal("noncanonical member accepted")
			}
		})
	}
	if err = ValidateStageModelBudgetArtifactV1(oldRaw, current); err == nil {
		t.Fatal("typed partition absent from raw accepted")
	}
	if err = ValidateStageModelBudgetArtifactV1(raw, old); err == nil {
		t.Fatal("raw partition absent from typed accepted")
	}
}
