package skills

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func manualReviewedFixture(t *testing.T, flags, body string) (SkillStore, ReviewedSkillPackage, string) {
	t.Helper()
	if !reviewedSkillPublicationSupported() {
		t.Skip("reviewed publication unavailable")
	}
	name := "manual-fixture"
	source := writeTestSkill(t, t.TempDir(), name, flags, body)
	reviewed, err := ReviewSkillSource(source, testPackageView)
	if err != nil {
		t.Fatal(err)
	}
	root := reviewedStoreRoot(t)
	store := reviewedTestStore(t, root, testPackageView)
	if got, err := store.InstallReviewedDisabled(source, reviewed.PackageDigest, reviewedCheckName); err != nil || got != reviewed {
		t.Fatal(got, err)
	}
	return store, reviewed, filepath.Join(root, name)
}

const reviewedManualFlags = "disable-model-invocation: true\nuser-invocable: true\n"

func TestReviewedManualInstalledExactSnapshot(t *testing.T) {
	store, reviewed, path := manualReviewedFixture(t, reviewedManualFlags, "Checked instructions.")
	if _, _, err := store.ReadReviewedManualInstalled(reviewed.Name); err == nil {
		t.Fatal("disabled package accepted")
	}
	if _, err := store.EnableReviewedInstalled(reviewed.Name, reviewed.PackageDigest, reviewedCheckName); err != nil {
		t.Fatal(err)
	}
	actual, content, err := store.ReadReviewedManualInstalled(reviewed.Name)
	if err != nil || actual != reviewed {
		t.Fatal(actual, err)
	}
	catalog, err := discoverTestSkills([]SkillRoot{{Path: store.Root, Scope: "workspace"}})
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := catalog.Load(reviewed.Name)
	if err != nil || !reflect.DeepEqual(legacy, content) {
		t.Fatal("existing content ABI changed", legacy, content, err)
	}
	if digest, err := ReviewedManualContentDigest(content); err != nil || !contract.ValidEvidenceDigest(digest) {
		t.Fatal(digest, err)
	}
	// Status read neither creates a missing management root nor modifies either original file.
	info, err := os.Stat(filepath.Join(path, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.ReadReviewedManualInstalled(reviewed.Name); err != nil {
		t.Fatal(err)
	}
	next, err := os.Stat(filepath.Join(path, "SKILL.md"))
	if err != nil || !os.SameFile(info, next) || !info.ModTime().Equal(next.ModTime()) {
		t.Fatal("cold read changed file")
	}
	empty := reviewedStoreRoot(t)
	missing := reviewedTestStore(t, empty, testPackageView)
	if _, _, err := missing.ReadReviewedManualInstalled(reviewed.Name); err == nil {
		t.Fatal("absent package accepted")
	}
	if _, err := os.Lstat(filepath.Dir(empty)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cold read created management directory", err)
	}
}

func TestReviewedManualInstalledRejectsNonExplicitOrExtraPackages(t *testing.T) {
	for _, flags := range []string{"", "disable-model-invocation: true\n", "disable-model-invocation: true\nuser-invocable: false\n", "user-invocable: true\n"} {
		t.Run(flags, func(t *testing.T) {
			store, reviewed, _ := manualReviewedFixture(t, flags, "Checked instructions.")
			if _, err := store.EnableReviewedInstalled(reviewed.Name, reviewed.PackageDigest, reviewedCheckName); err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.ReadReviewedManualInstalled(reviewed.Name); err == nil {
				t.Fatal("unselected manual metadata accepted")
			}
		})
	}
	for _, kind := range []string{"extra", "empty-dir", "exec", "marker", "link", "credential-like"} {
		t.Run(kind, func(t *testing.T) {
			store, reviewed, path := manualReviewedFixture(t, reviewedManualFlags, "Checked instructions.")
			if _, err := store.EnableReviewedInstalled(reviewed.Name, reviewed.PackageDigest, reviewedCheckName); err != nil {
				t.Fatal(err)
			}
			var err error
			switch kind {
			case "extra":
				err = os.WriteFile(filepath.Join(path, "extra.txt"), []byte("extra"), 0600)
			case "empty-dir":
				err = os.Mkdir(filepath.Join(path, "extra"), 0700)
			case "exec":
				err = os.Chmod(filepath.Join(path, "SKILL.md"), 0700)
			case "marker":
				err = os.WriteFile(filepath.Join(path, skillDisabledFile), nil, 0600)
			case "link":
				err = os.Symlink("SKILL.md", filepath.Join(path, "extra"))
			case "credential-like":
				b, e := os.ReadFile(filepath.Join(path, "SKILL.md"))
				if e != nil {
					t.Fatal(e)
				}
				err = os.WriteFile(filepath.Join(path, "SKILL.md"), append(b, []byte("\npassword=synthetic-test-only-value")...), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err := store.ReadReviewedManualInstalled(reviewed.Name); err == nil {
				t.Fatal("invalid reviewed package accepted", kind)
			}
		})
	}
}

func reviewedManualReplay(t *testing.T, skill *Skill, result contract.ToolResult) error {
	t.Helper()
	args, _ := json.Marshal(SkillArguments{Name: skill.reviewedManual.Name})
	return reviewedManualReplayArgs(t, skill, args, result)
}

func reviewedManualReplayArgs(t *testing.T, skill *Skill, args json.RawMessage, result contract.ToolResult) error {
	t.Helper()
	history := NewHistory(skill)
	const op domain.OperationID = "review-skill"
	events := []domain.Event{
		historyEvent(t, domain.EventRunCreated, "", domain.RunCreatedPayload{Task: "$other-manual not explicitly reviewed"}),
		historyEvent(t, domain.EventToolCallProposed, op, toolProposal{ToolName: "skill", Arguments: args}), historyReceipt(t, op, "skill", result), historyEvent(t, domain.EventToolResultAppended, op, result),
	}
	if err := history.BeginReplay(events); err != nil {
		return err
	}
	for _, event := range events {
		if err := history.ReplayEvent(event); err != nil {
			return err
		}
	}
	return nil
}

func TestReviewedManualPinnedLoadReplayAndDrift(t *testing.T) {
	store, reviewed, path := manualReviewedFixture(t, reviewedManualFlags, "Checked instructions.")
	if _, err := store.EnableReviewedInstalled(reviewed.Name, reviewed.PackageDigest, reviewedCheckName); err != nil {
		t.Fatal(err)
	}
	_, original, err := store.ReadReviewedManualInstalled(reviewed.Name)
	if err != nil {
		t.Fatal(err)
	}
	digest, err := ReviewedManualContentDigest(original)
	if err != nil {
		t.Fatal(err)
	}
	pin := ReviewedManualPin{Name: original.Name, SHA256: original.SHA256, SourceDigest: original.SourceDigest, ContentDigest: digest}
	other := t.TempDir()
	writeTestSkill(t, other, reviewed.Name, reviewedManualFlags, "Do not advertise shadowed metadata.")
	writeTestSkill(t, other, "other-manual", reviewedManualFlags, "Other instructions.")
	writeTestSkill(t, other, "normal-auto", "", "Normal instructions.")
	catalog, err := discoverTestSkills([]SkillRoot{{Path: other, Scope: "user"}})
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	loader := func(context.Context) (contract.SkillContent, error) {
		calls++
		_, content, err := store.ReadReviewedManualInstalled(reviewed.Name)
		return content, err
	}
	newSkill := func() *Skill {
		sk := &Skill{Catalog: catalog}
		if err := sk.BindReviewedManual(pin, loader); err != nil {
			t.Fatal(err)
		}
		sk.PrepareSkills("$other-manual ordinary task")
		return sk
	}
	sk := newSkill()
	spec := sk.Spec().Description
	if strings.Contains(spec, "shadowed metadata") || strings.Contains(spec, "other-manual") || !strings.Contains(spec, reviewed.Name) || !strings.Contains(spec, "normal-auto") || calls != 0 {
		t.Fatal("pin spec revealed old metadata or loaded body", spec, calls)
	}
	if got := sk.Execute(t.Context(), json.RawMessage(`{"name":"other-manual"}`)); got.OK || calls != 0 {
		t.Fatal("other manual selected from task prompt")
	}
	if got := sk.Execute(t.Context(), json.RawMessage(`{"name":"normal-auto"}`)); !got.OK || calls != 0 {
		t.Fatal("normal automatic skill changed", got)
	}
	args, _ := json.Marshal(SkillArguments{Name: reviewed.Name})
	fileArgs, _ := json.Marshal(SkillArguments{Name: reviewed.Name, File: "SKILL.md"})
	if sk.Execute(t.Context(), fileArgs).OK || calls != 0 {
		t.Fatal("new raw resource request opened a file")
	}
	rawPath := filepath.Join(path, "SKILL.md")
	raw, err := os.ReadFile(rawPath)
	if err != nil {
		t.Fatal(err)
	}
	drift := []byte(strings.Replace(string(raw), "Checked", "Changed", 1))
	if err := os.WriteFile(rawPath, drift, 0600); err != nil {
		t.Fatal(err)
	}
	if got := sk.Execute(t.Context(), args); got.OK || got.Code != CodeSkillLoadFailed || len(sk.ActiveSkills()) != 0 || calls != 1 {
		t.Fatal("drift or shadow accepted", got, calls)
	}
	if err := os.WriteFile(rawPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	// Deliberate second fresh attempt in this isolated test; product does not auto-retry.
	got := sk.Execute(t.Context(), args)
	if !got.OK || calls != 2 || len(sk.ActiveSkills()) != 0 {
		t.Fatal("did not return exact unactivated receipt", got, calls)
	}
	if err := sk.AcceptSkillResult("skill", got); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(path, skillDisabledFile), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if historical := sk.Execute(t.Context(), args); !historical.OK || !reflect.DeepEqual(historical.Data, got.Data) || calls != 2 {
		t.Fatal("loaded history attempted a fresh read", historical, calls)
	}
	cold := newSkill()
	if err := reviewedManualReplay(t, cold, got); err != nil || len(cold.ActiveSkills()) != 1 || calls != 2 {
		t.Fatal("pinned cold journal did not restore same snapshot", err, calls)
	}
	if historical := cold.Execute(t.Context(), args); !historical.OK || !reflect.DeepEqual(historical.Data, got.Data) || calls != 2 {
		t.Fatal("cold replay loaded filesystem")
	}
	for _, mutate := range []func(*contract.SkillContent){
		func(c *contract.SkillContent) { c.Instructions = "Forged instructions." },
		func(c *contract.SkillContent) { c.Scope = "user" },
		func(c *contract.SkillContent) { c.Name = "wrong-name" },
		func(c *contract.SkillContent) {
			c.Resources = append(c.Resources, contract.SkillResource{Path: "extra.txt"})
		},
	} {
		forged := original
		mutate(&forged)
		bad := contract.ToolSuccess(forged, "forged", int64(len(forged.Instructions)), forged.SHA256, false)
		fresh := newSkill()
		if err := reviewedManualReplay(t, fresh, bad); err == nil || len(fresh.ActiveSkills()) != 0 {
			t.Fatal("forged paired history accepted", forged)
		}
	}

	// A well-formed receipt for another real automatic skill may not masquerade
	// as the result of the selected-name proposal, even if BOTH name and source
	// differ and the two persisted result events agree.
	auto, err := catalog.Load("normal-auto")
	if err != nil {
		t.Fatal(err)
	}
	autoResult := contract.ToolSuccess(auto, "loaded", int64(len(auto.Instructions)), auto.SHA256, false)
	if fresh := newSkill(); reviewedManualReplay(t, fresh, autoResult) == nil || len(fresh.ActiveSkills()) != 0 {
		t.Fatal("matched pair for wrong name and source became active under selected proposal")
	}
	// Other genuine automatic skill history remains accepted under its own name.
	autoArgs, _ := json.Marshal(SkillArguments{Name: "normal-auto"})
	if fresh := newSkill(); reviewedManualReplayArgs(t, fresh, autoArgs, autoResult) != nil || len(fresh.ActiveSkills()) != 1 {
		t.Fatal("ordinary automatic skill history no longer survives within pinned run")
	}
	for _, badArgs := range []json.RawMessage{nil, json.RawMessage(`{"name":"manual-fixture","unknown":true}`), json.RawMessage(`[]`), autoArgs, fileArgs} {
		if fresh := newSkill(); reviewedManualReplayArgs(t, fresh, badArgs, got) == nil || len(fresh.ActiveSkills()) != 0 {
			t.Fatal("missing/wrong/name/file proposal admitted selected body")
		}
	}
	resource := contract.ToolSuccess(SkillResourceContent{Name: reviewed.Name, File: "SKILL.md", Content: "fake", SHA256: original.SHA256}, "resource", 4, original.SHA256, false)
	if fresh := newSkill(); reviewedManualReplayArgs(t, fresh, fileArgs, resource) == nil || len(fresh.ActiveSkills()) != 0 {
		t.Fatal("selected historical resource allowed")
	}
	// Old nonpinned histories preserve previous no-argument decoding behavior.
	legacy := &Skill{Catalog: catalog}
	if err := reviewedManualReplayArgs(t, legacy, nil, got); err != nil || len(legacy.ActiveSkills()) != 1 {
		t.Fatal("ordinary history compatibility changed", err)
	}
	// Bound selection does not substitute when the source becomes disabled prior to any successful load.
	fresh := newSkill()
	if result := fresh.Execute(t.Context(), args); result.OK || calls != 3 {
		t.Fatal("cold disabled package silently used catalogue fallback", result, calls)
	}
	if err := fresh.BindReviewedManual(pin, loader); err == nil {
		t.Fatal("rebinding pin allowed")
	}
	if err := (&Skill{}).BindReviewedManual(ReviewedManualPin{}, loader); err == nil {
		t.Fatal("invalid pin accepted")
	}
}
