package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func buildDeferredSkillCatalog(t *testing.T) (string, *SkillCatalog) {
	t.Helper()
	root := t.TempDir()
	for i := 0; i < 64; i++ {
		name := fmt.Sprintf("fixture-method-%02d", i)
		dir := filepath.Join(root, name)
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		raw := fmt.Sprintf("---\nname: %s\ndescription: \"local fixture %s %s\"\ncompatibility: \"%s\"\n---\nPRIVATE_INSTRUCTIONS_%d\n", name, strings.Repeat("bounded ", 95), "sk-synthetic-only-abcdefghijklmnop", strings.Repeat("compat ", 52), i)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeTestSkill(t, root, "hidden-manual", "disable-model-invocation: true\n", "MANUAL_PRIVATE_BODY")
	disabled := writeTestSkill(t, root, "hidden-disabled", "", "DISABLED_PRIVATE_BODY")
	if err := os.WriteFile(filepath.Join(disabled, skillDisabledFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: root, Scope: "workspace"}})
	if err != nil {
		t.Fatal(err)
	}
	return root, catalog
}

// 真实已有目录造成的 eager 声明成本；反射只用于让同一 fixture 能在旧源码复现失败。
func TestDeferredSkillDiscoveryPopulatedSpecPressure(t *testing.T) {
	_, catalog := buildDeferredSkillCatalog(t)
	legacy := (&Skill{Catalog: catalog}).Spec()
	lazy := &Skill{Catalog: catalog}
	if flag := reflect.ValueOf(lazy).Elem().FieldByName("DeferredDiscovery"); flag.IsValid() {
		flag.SetBool(true)
	}
	current := lazy.Spec()
	t.Logf("actual populated skill tool description bytes legacy=%d requested-deferred=%d", len(legacy.Description), len(current.Description))
	if len(legacy.Description) < 50000 || len(current.Description) > 2048 || strings.Contains(current.Description, "fixture-method-00") ||
		string(current.Parameters) != string(legacy.Parameters) {
		t.Fatal("deferred metadata declaration is not bounded while preserving exact skill parameters")
	}
}

func testSearch(t *testing.T, skill *Skill, raw string) (skillSearchReport, contract.ToolResult) {
	t.Helper()
	result := NewSkillSearch(skill).Execute(t.Context(), json.RawMessage(raw))
	var report skillSearchReport
	if !result.OK || json.Unmarshal(result.Data, &report) != nil {
		t.Fatal(result)
	}
	return report, result
}

func TestDeferredSkillDiscoveryBoundsAndExistingLoad(t *testing.T) {
	root, catalog := buildDeferredSkillCatalog(t)
	old := &Skill{Catalog: catalog}
	before := old.Spec()
	if len(before.Description) < 50000 || !strings.Contains(before.Description, "fixture-method-00") || strings.Contains(before.Description, "hidden-manual") || strings.Contains(before.Description, "hidden-disabled") {
		t.Fatal("actual large legacy spec/visibility changed")
	}
	if result := NewSkillSearch(old).Execute(t.Context(), json.RawMessage(`{"query":"fixture"}`)); result.OK {
		t.Fatal("default enabled deferred search")
	}
	lazy := &Skill{Catalog: catalog, DeferredDiscovery: true}
	spec := lazy.Spec()
	if spec.Name != "skill" || !bytes.Equal(spec.Parameters, before.Parameters) || len(spec.Description) > 2048 || strings.Contains(spec.Description, "fixture-method-00") || !strings.Contains(spec.Description, "skill_search") {
		t.Fatal("lazy spec contract")
	}
	report, result := testSearch(t, lazy, `{"query":"fixture","limit":8}`)
	t.Logf("actual skill spec description bytes old=%d lazy=%d search-spec=%d bounded-result=%d", len(before.Description), len(spec.Description), len(NewSkillSearch(lazy).Spec().Description), len(result.Data))
	if report.MatchedCount != 64 || report.Coverage != "partial" || len(report.Items) != 8 || len(result.Data) > 4096 {
		t.Fatal(report)
	}
	for i, item := range report.Items {
		if item.Name != fmt.Sprintf("fixture-method-%02d", i) || len(item.Description) > 256 || item.Scope != "workspace" {
			t.Fatal(item)
		}
	}
	for _, private := range []string{root, "sk-synthetic-only-abcdefghijklmnop", "PRIVATE_INSTRUCTIONS", "MANUAL_PRIVATE_BODY", "DISABLED_PRIVATE_BODY", "source_digest", "sha256"} {
		if strings.Contains(string(result.Data), private) {
			t.Fatal("private discovery data exposed")
		}
	}
	if len(lazy.ActiveSkills()) != 0 || NewHistory(lazy).ObserveToolResult("skill_search", result) != nil || len(lazy.ActiveSkills()) != 0 {
		t.Fatal("metadata result activated a skill")
	}
	exact, _ := testSearch(t, lazy, `{"query":"fixture-method-53","limit":1}`)
	if exact.Coverage != "complete" || exact.MatchedCount != 1 || len(exact.Items) != 1 || exact.Items[0].Name != "fixture-method-53" {
		t.Fatal(exact)
	}
	load := json.RawMessage(`{"name":"fixture-method-53"}`)
	// No prior search is necessary; direct known-name load remains the same exact operation.
	unsought := &Skill{Catalog: catalog, DeferredDiscovery: true}
	got := unsought.Execute(t.Context(), load)
	legacy := old.Execute(t.Context(), load)
	if !got.OK || !reflect.DeepEqual(got, legacy) || len(unsought.ActiveSkills()) != 0 {
		t.Fatal("legacy load/receipt changed")
	}
	if err := unsought.AcceptSkillResult("skill", got); err != nil || len(unsought.ActiveSkills()) != 1 {
		t.Fatal(err)
	}
	manual, _ := testSearch(t, lazy, `{"query":"hidden"}`)
	if len(manual.Items) != 0 || manual.MatchedCount != 0 {
		t.Fatal("unselected or disabled metadata exposed")
	}
	lazy.PrepareSkills("$hidden-manual explicit request")
	selected, _ := testSearch(t, lazy, `{"query":"hidden"}`)
	if len(selected.Items) != 1 || selected.Items[0].Name != "hidden-manual" || !selected.Items[0].ManualOnly || !lazy.Execute(t.Context(), json.RawMessage(`{"name":"hidden-manual"}`)).OK {
		t.Fatal("explicit manual selection changed")
	}
	if lazy.Execute(t.Context(), json.RawMessage(`{"name":"hidden-disabled"}`)).OK {
		t.Fatal("disabled load allowed")
	}
	// Search never reopens source. A changed source does not make catalog metadata an execution grant.
	if err := os.WriteFile(filepath.Join(root, "fixture-method-53", "SKILL.md"), []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	again, _ := testSearch(t, lazy, `{"query":"fixture-method-53"}`)
	if len(again.Items) != 1 || lazy.Execute(t.Context(), load).OK {
		t.Fatal("catalog hint bypassed source revalidation", again)
	}
	if !reflect.DeepEqual(before, old.Spec()) {
		t.Fatal("optional search altered prior default spec")
	}
}

func TestDeferredSkillDiscoveryReviewedPinIsolation(t *testing.T) {
	content := contract.SkillContent{Version: contract.SkillContentVersion, Name: "selected-pin", Scope: "workspace", Description: "Original reviewed method", Instructions: "ORIGINAL_PIN_INSTRUCTIONS", SHA256: skillDigest([]byte("fixture content")), SourceDigest: skillDigest([]byte("fixture source"))}
	content.Resources = []contract.SkillResource{{Path: "SKILL.md", SHA256: content.SHA256, Bytes: 100}}
	digest, err := ReviewedManualContentDigest(content)
	if err != nil {
		t.Fatal(err)
	}
	pin := ReviewedManualPin{Name: content.Name, SHA256: content.SHA256, SourceDigest: content.SourceDigest, ContentDigest: digest}
	catalog := &SkillCatalog{entries: []SkillEntry{
		{Name: "selected-pin", Scope: "user", Description: "shadowed private metadata", ManualOnly: true, UserInvocable: true},
		{Name: "other-manual", Scope: "user", Description: "selected other manual", ManualOnly: true, UserInvocable: true},
		{Name: "normal-auto", Scope: "user", Description: "selected automatic", UserInvocable: true},
	}}
	lazy := &Skill{Catalog: catalog, DeferredDiscovery: true}
	calls := 0
	if err := lazy.BindReviewedManual(pin, func(context.Context) (contract.SkillContent, error) { calls++; return content, nil }); err != nil {
		t.Fatal(err)
	}
	lazy.PrepareSkills("$other-manual ignored incidental selection")
	spec := lazy.Spec().Description
	if !strings.Contains(spec, pin.Name) || !strings.Contains(spec, pin.SHA256) || !strings.Contains(spec, pin.SourceDigest) || strings.Contains(spec, "shadowed") || strings.Contains(spec, "other-manual") || strings.Contains(spec, content.Instructions) || calls != 0 {
		t.Fatal("selected pin metadata changed")
	}
	report, result := testSearch(t, lazy, `{"query":"selected"}`)
	if report.MatchedCount != 2 || calls != 0 || len(lazy.ActiveSkills()) != 0 || strings.Contains(string(result.Data), "shadowed") || strings.Contains(string(result.Data), "other-manual") {
		t.Fatal("pin shadow or unapproved manual metadata", report)
	}
	pinFound := false
	for _, item := range report.Items {
		if item.Name == pin.Name {
			pinFound = item.SelectedReviewed && item.Scope == "workspace" && item.ManualOnly && item.UserInvocable
		}
	}
	if !pinFound || !lazy.Execute(t.Context(), json.RawMessage(`{"name":"selected-pin"}`)).OK || calls != 1 {
		t.Fatal("selected exact pin not retained")
	}
	if lazy.Execute(t.Context(), json.RawMessage(`{"name":"other-manual"}`)).OK {
		t.Fatal("searched metadata changed explicit manual selection")
	}
}

func TestSkillSearchStrictShape(t *testing.T) {
	for _, raw := range []string{
		`{}`, `{"Query":"fixture"}`, `{"query":null}`, `{"query":" "}`, `{"query":"fixture","query":"other"}`, `{"query":"fixture","limit":null}`, `{"query":"fixture","limit":0}`, `{"query":"fixture","limit":9}`, `{"query":"fixture","limit":1e0}`, `{"query":"fixture","limit":1.0}`, `{"query":"fixture","path":"/private"}`, `{"query":"../private"}`, `{"query":"sk-synthetic-only-abcdefghijklmnop"}`, `{"query":"unsafe\u202eexample"}`, `{"query":"unsafe\nexample"}`, `{"query":"fixture"}{}`, `{"query":"` + strings.Repeat("x", 129) + `"}`,
	} {
		if _, _, ok := decodeSkillSearch([]byte(raw)); ok {
			t.Fatal("invalid query accepted")
		}
	}
	if query, limit, ok := decodeSkillSearch([]byte(`{"query":"Local Fixture","limit":2}`)); !ok || query != "local fixture" || limit != 2 {
		t.Fatal("valid query rejected")
	}
}

// Escaped characters and multibyte text cannot exceed the actual model result cap.
func TestSkillSearchEncodedMetadataBound(t *testing.T) {
	entries := []SkillEntry{}
	for i := 0; i < 8; i++ {
		entries = append(entries, SkillEntry{Name: fmt.Sprintf("fixture-%d", i), Scope: "workspace", Description: strings.Repeat("<>&\"汉", 100), UserInvocable: true})
	}
	sk := &Skill{Catalog: &SkillCatalog{entries: entries}, DeferredDiscovery: true}
	report, result := testSearch(t, sk, `{"query":"fixture"}`)
	if len(report.Items) != 8 || report.MatchedCount != 8 || len(result.Data) > 4096 {
		t.Fatal("encoded metadata exceeds budget", len(result.Data))
	}
}

func TestSkillSearchNoQueryEchoOrActivation(t *testing.T) {
	sk := &Skill{Catalog: &SkillCatalog{entries: []SkillEntry{
		{Name: "automatic", Description: "method", Scope: "workspace", UserInvocable: false},
		{Name: "locked", Description: "method", Scope: "workspace", ManualOnly: true, UserInvocable: false},
	}}, DeferredDiscovery: true}
	report, raw := testSearch(t, sk, `{"query":"UNMATCHED_PRIVATE_QUERY"}`)
	if report.MatchedCount != 0 || len(report.Items) != 0 || strings.Contains(string(raw.Data), "UNMATCHED_PRIVATE_QUERY") {
		t.Fatal("result echoed query or hidden metadata")
	}
	report, _ = testSearch(t, sk, `{"query":"method"}`)
	if len(report.Items) != 1 || report.Items[0].Name != "automatic" || report.Items[0].UserInvocable {
		t.Fatal("changed original available policy")
	}
	sk.PrepareSkills("$automatic explicitly selected")
	report, _ = testSearch(t, sk, `{"query":"automatic"}`)
	if len(report.Items) != 0 {
		t.Fatal("user-invocable restriction bypassed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result := NewSkillSearch(sk).Execute(ctx, json.RawMessage(`{"query":"method"}`)); result.OK || result.Code != "cancelled" {
		t.Fatal("cancelled search accepted")
	}
}
