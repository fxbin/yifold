package workflow

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

const b115TaskDefinitionID = "wfl_task_plan_task_1234567890_abcdefghijklmnopqrstuv"
const b115FileEditOnly = "file_edit_only"

func b115OrdinaryDefinition(t *testing.T) Definition {
	t.Helper()
	acceptance, err := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{{
		ID: "fixture", Statement: "Correct arithmetic", Required: true, Checks: []string{"delta-test"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewDefinition(definitionTestHash, DefinitionDraft{
		ID: b115TaskDefinitionID, Name: "Fixture", Verification: &acceptance,
		Nodes: []Node{
			{ID: "worker", Kind: StepKindExecute, Prompt: "Correct delta", MaxAttempts: 1},
			{ID: "program", Kind: StepKindVerify, Inputs: []string{"worker"}, MaxAttempts: 1},
			{ID: "review", Kind: StepKindReview, MaxAttempts: 1},
			{ID: "accept", Kind: StepKindAccept, MaxAttempts: 1},
		},
	}, 1)
	if err != nil {
		t.Fatal(err)
	}
	d.MaxModelRequests = 5
	if err := d.Validate(); err != nil {
		t.Fatal(err)
	}
	return d
}

// 直接从持久化 JSON 注入新字段，防止旧解码器静默丢弃限制却仍通过验证。
func b115InjectProfiles(t *testing.T, d Definition, profiles map[int]string) Definition {
	t.Helper()
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	var encoded map[string]json.RawMessage
	if err := json.Unmarshal(raw, &encoded); err != nil {
		t.Fatal(err)
	}
	var nodes []map[string]json.RawMessage
	if err := json.Unmarshal(encoded["nodes"], &nodes); err != nil {
		t.Fatal(err)
	}
	for i, profile := range profiles {
		nodes[i]["capability_profile"], err = json.Marshal(profile)
		if err != nil {
			t.Fatal(err)
		}
	}
	encoded["nodes"], err = json.Marshal(nodes)
	if err != nil {
		t.Fatal(err)
	}
	raw, err = json.Marshal(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var restored Definition
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	return restored
}

func TestB115FileEditOnlyFrozenCompatibility(t *testing.T) {
	old := b115OrdinaryDefinition(t)
	raw, err := json.Marshal(old)
	if err != nil {
		t.Fatal(err)
	}
	// 此 SHA-256 已在实现前以旧定义实测，新增可选字段不得改变任何旧字节。
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != "1a705518dc3af35ea808a6e9ccddd23adb6acfbdf3f39cb0429330c89a271b68" {
		t.Fatalf("old limited definition bytes changed: %s (%s)", got, raw)
	}
	restricted := b115InjectProfiles(t, old, map[int]string{0: b115FileEditOnly})
	if err := restricted.Validate(); err != nil {
		t.Fatal(err)
	}
	frozen, err := json.Marshal(restricted)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(raw, frozen) || bytes.Count(frozen, []byte(`"capability_profile":"file_edit_only"`)) != 1 {
		t.Fatalf("profile was dropped or not uniquely frozen: %s", frozen)
	}
	var restored Definition
	if err := json.Unmarshal(frozen, &restored); err != nil {
		t.Fatal(err)
	}
	if err := restored.Validate(); err != nil {
		t.Fatal(err)
	}
	roundtrip, err := json.Marshal(restored)
	if err != nil || !bytes.Equal(frozen, roundtrip) {
		t.Fatalf("cold definition round-trip changed profile: %s, %v", roundtrip, err)
	}
	if _, err := NewDefinition(definitionTestHash, DefinitionDraft{
		ID: restricted.ID, Name: restricted.Name, Nodes: restricted.Nodes, Verification: restricted.Verification,
	}, 1); err == nil {
		t.Fatal("ordinary unlimited constructor accepted a bounded Worker profile")
	}
}

func TestB115FileEditOnlyRejectsOutsideExactPlan(t *testing.T) {
	cases := []struct {
		name     string
		edit     func(*Definition)
		profiles map[int]string
	}{
		{"unknown", nil, map[int]string{0: "anything"}},
		{"wrong case", nil, map[int]string{0: "FILE_EDIT_ONLY"}},
		{"whitespace prefix", nil, map[int]string{0: " file_edit_only"}},
		{"whitespace suffix", nil, map[int]string{0: "file_edit_only "}},
		{"program profile", nil, map[int]string{1: b115FileEditOnly}},
		{"review profile", nil, map[int]string{2: b115FileEditOnly}},
		{"accept profile", nil, map[int]string{3: b115FileEditOnly}},
		{"multiple", nil, map[int]string{0: b115FileEditOnly, 2: b115FileEditOnly}},
		{"generic definition", func(d *Definition) { d.ID = "generic" }, nil},
		{"legacy definition", func(d *Definition) { d.ID = "plan-task_1234567890_abcdefghijklmnopqrstuv" }, nil},
		{"malformed task identity", func(d *Definition) { d.ID = "wfl_task_plan_task_fixture" }, nil},
		{"unlimited", func(d *Definition) { d.MaxModelRequests = 0 }, nil},
		{"without human gate", func(d *Definition) { d.Nodes = d.Nodes[:3] }, nil},
		{"missing contract", func(d *Definition) {
			d.Verification = nil
			d.MaxModelRequests = 0
			d.Nodes = d.Nodes[:1]
		}, nil},
		{"worker retry", func(d *Definition) { d.Nodes[0].MaxAttempts = 2 }, nil},
		{"program retry", func(d *Definition) { d.Nodes[1].RetryFrom = "worker"; d.Nodes[1].MaxAttempts = 2 }, nil},
		{"review retry", func(d *Definition) { d.Nodes[2].RetryFrom = "worker"; d.Nodes[2].MaxAttempts = 2 }, nil},
		{"accept retry", func(d *Definition) { d.Nodes[3].MaxAttempts = 2 }, nil},
		{"model override", func(d *Definition) { d.Nodes[0].Model = "other-model" }, nil},
		{"different identity", func(d *Definition) {
			d.Nodes[0].ID = "writer"
			d.Nodes[1].Inputs = []string{"writer"}
		}, nil},
		{"unbound program", func(d *Definition) { d.Nodes[1].Inputs = nil }, nil},
		{"extra program prompt", func(d *Definition) { d.Nodes[1].Prompt = "Extra instruction" }, nil},
		{"extra accept prompt", func(d *Definition) { d.Nodes[3].Prompt = "Extra instruction" }, nil},
		{"extra accept dependency", func(d *Definition) { d.Nodes[3].Inputs = []string{"worker"} }, nil},
		{"Issue source", func(d *Definition) { d.IssueSourceDigest = definitionTestHash }, nil},
		{"projected source", func(d *Definition) {
			d.IssueSourceDigest = definitionTestHash
			d.ProjectedBaseline = &ProjectedPlanBaseline{Base: strings.Repeat("a", 40), Tree: strings.Repeat("b", 40),
				Observation: definitionTestHash, Files: 1, Bytes: 1, Projection: "protected-absent-v1",
				ProtectedDigest: definitionTestHash, ConfigFingerprint: definitionTestHash}
		}, nil},
		{"parallel V2", func(d *Definition) {
			d.SchemaVersion = TaskParallelDefinitionSchemaVersion
			d.ID = DefinitionID(TaskParallelPlanDefinitionPrefix + "task_1234567890_abcdefghijklmnopqrstuv")
			d.PlanMode = TaskParallelPlanMode
			d.ParallelBudgets = &TaskParallelBudgetsV2{ResearchA: 1, ResearchB: 1, Worker: 2, Review: 1}
			d.Nodes[0].Inputs = []string{"research-a", "research-b"}
			d.Nodes = append([]Node{
				{ID: "research-a", Kind: StepKindExecute, Prompt: "Read A", ReadOnly: true, MaxAttempts: 1},
				{ID: "research-b", Kind: StepKindExecute, Prompt: "Read B", ReadOnly: true, MaxAttempts: 1},
			}, d.Nodes...)
		}, map[int]string{2: b115FileEditOnly}},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			d := b115OrdinaryDefinition(t)
			if tt.edit != nil {
				tt.edit(&d)
			}
			if err := d.Validate(); err != nil {
				t.Fatalf("negative fixture must be valid without profile: %v", err)
			}
			profiles := tt.profiles
			if profiles == nil {
				profiles = map[int]string{0: b115FileEditOnly}
			}
			if err := b115InjectProfiles(t, d, profiles).Validate(); err == nil {
				t.Fatal("unsupported capability profile accepted")
			}
		})
	}
}
