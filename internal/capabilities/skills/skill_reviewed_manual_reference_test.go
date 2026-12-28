package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func TestReviewedManualReferenceExactCurrentAndHistoricalResource(t *testing.T) {
	if !reviewedSkillPublicationSupported() {
		t.Skip("reviewed publication unavailable")
	}
	const name = "manual-reference"
	source := writeTestSkill(t, t.TempDir(), name, reviewedManualFlags, "Read references/guide.md before the exercise.")
	if e := os.Mkdir(filepath.Join(source, "references"), 0700); e != nil {
		t.Fatal(e)
	}
	const text = "Exact checked local reference.\n"
	if e := os.WriteFile(filepath.Join(source, "references", "guide.md"), []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	pkg, e := ReviewSkillSource(source, testPackageView)
	if e != nil {
		t.Fatal(e)
	}
	store := reviewedTestStore(t, reviewedStoreRoot(t), testPackageView)
	if got, e := store.InstallReviewedDisabled(source, pkg.PackageDigest, reviewedCheckName); e != nil || got != pkg {
		t.Fatal(got, e)
	}
	if _, _, _, e := store.ReadReviewedManualReferenceInstalled(name); e == nil {
		t.Fatal("disabled reference package accepted")
	}
	if _, e := store.EnableReviewedInstalled(name, pkg.PackageDigest, reviewedCheckName); e != nil {
		t.Fatal(e)
	}
	report, content, reference, e := store.ReadReviewedManualReferenceInstalled(name)
	if e != nil || report != pkg || reference != text || len(content.Resources) != 2 {
		t.Fatal(report, e)
	}
	if _, _, e := store.ReadReviewedManualInstalled(name); e == nil {
		t.Fatal("legacy single reader accepted new package")
	}
	digest, e := ReviewedManualReferenceContentDigest(content)
	if e != nil {
		t.Fatal(e)
	}
	pin := ReviewedManualPin{Name: name, SHA256: content.SHA256, SourceDigest: content.SourceDigest, ContentDigest: digest, ReferencePath: content.Resources[1].Path, ReferenceSHA256: content.Resources[1].SHA256, ReferenceBytes: content.Resources[1].Bytes}
	n := 0
	load := func(context.Context) (contract.SkillContent, string, error) {
		n++
		_, c, s, e := store.ReadReviewedManualReferenceInstalled(name)
		return c, s, e
	}
	loader := func(ctx context.Context) (contract.SkillContent, error) { c, _, e := load(ctx); return c, e }
	if e := (&Skill{}).BindReviewedManual(pin, loader); e == nil {
		t.Fatal("legacy pin accepted reference fields")
	}
	sk := &Skill{}
	if e := sk.BindReviewedManualReference(pin, loader, load); e != nil {
		t.Fatal(e)
	}
	sk.PrepareSkills("ordinary input")
	args := func(file string) json.RawMessage {
		b, _ := json.Marshal(SkillArguments{Name: name, File: file})
		return b
	}
	if r := sk.Execute(t.Context(), args(pin.ReferencePath)); r.OK || n != 0 {
		t.Fatal("reference read before activation")
	}
	for _, bad := range []json.RawMessage{
		json.RawMessage(`{"name":"manual-reference","file":""}`),
		json.RawMessage(`{"Name":"manual-reference"}`),
		json.RawMessage(`{"name":"manual-reference","name":"manual-reference"}`),
	} {
		if r := sk.Execute(t.Context(), bad); r.OK || n != 0 {
			t.Fatal("noncanonical live proposal triggered file read", string(bad))
		}
	}
	loaded := sk.Execute(t.Context(), args(""))
	if !loaded.OK || n != 1 || sk.AcceptSkillResult("skill", loaded) != nil {
		t.Fatal("exact explicit load rejected")
	}
	actual := sk.Execute(t.Context(), args(pin.ReferencePath))
	if !actual.OK || n != 2 || sk.ValidateReviewedManualSkillResultArguments(args(pin.ReferencePath), actual) != nil || sk.AcceptSkillResult("skill", actual) != nil {
		t.Fatal("exact new reference result rejected", actual)
	}
	if sk.Execute(t.Context(), args("SKILL.md")).OK || n != 2 {
		t.Fatal("unselected file read")
	}
	path := filepath.Join(store.Root, name, pin.ReferencePath)
	if e := os.WriteFile(path, []byte(text+"drift"), 0600); e != nil {
		t.Fatal(e)
	}
	if r := sk.Execute(t.Context(), args(pin.ReferencePath)); r.OK || n != 3 {
		t.Fatal("fresh drift accepted")
	}
	if r := sk.Execute(t.Context(), args("")); !r.OK || !reflect.DeepEqual(r.Data, loaded.Data) || n != 3 {
		t.Fatal("historical loaded snapshot read current files")
	}
	replay := &Skill{}
	never := func(context.Context) (contract.SkillContent, error) {
		t.Fatal("history reread current body")
		return contract.SkillContent{}, nil
	}
	neverRef := func(context.Context) (contract.SkillContent, string, error) {
		t.Fatal("history reread current reference")
		return contract.SkillContent{}, "", nil
	}
	if e := replay.BindReviewedManualReference(pin, never, neverRef); e != nil {
		t.Fatal(e)
	}
	extraMain := loaded
	extraMain.Data = append(append([]byte{}, bytes.TrimSuffix(loaded.Data, []byte("}"))...), []byte(`,"unexpected":true}`)...)
	if replay.ValidateReviewedManualSkillResultArguments(args(""), extraMain) == nil || replay.AcceptSkillResult("skill", extraMain) == nil {
		t.Fatal("new main raw alias/unknown field accepted")
	}
	if replay.ValidateReviewedManualSkillResultArguments(args(pin.ReferencePath), actual) == nil {
		t.Fatal("historical resource prior to load accepted")
	}
	if replay.ValidateReviewedManualSkillResultArguments(args(""), loaded) != nil || replay.AcceptSkillResult("skill", loaded) != nil || replay.ValidateReviewedManualSkillResultArguments(args(pin.ReferencePath), actual) != nil || replay.AcceptSkillResult("skill", actual) != nil {
		t.Fatal("exact frozen history depended on current drift")
	}
	for _, bad := range []json.RawMessage{json.RawMessage(`{"name":"manual-reference","file":""}`), json.RawMessage(`{"Name":"manual-reference"}`), json.RawMessage(`{"name":"manual-reference","name":"manual-reference"}`)} {
		if replay.ValidateReviewedManualSkillResultArguments(bad, loaded) == nil {
			t.Fatal("noncanonical historical proposal accepted")
		}
	}
	if replay.ValidateReviewedManualSkillResultArguments(args("references/other.md"), actual) == nil {
		t.Fatal("wrong proposed resource accepted")
	}
	tampered := actual
	tampered.Data = json.RawMessage(`{"name":"manual-reference","file":"references/guide.md","content":"changed","sha256":"` + pin.ReferenceSHA256 + `"}`)
	if replay.ValidateReviewedManualSkillResultArguments(args(pin.ReferencePath), tampered) == nil {
		t.Fatal("tampered frozen reference accepted")
	}
	if e := os.WriteFile(path, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	extra := filepath.Join(store.Root, name, "references", "extra.md")
	if e := os.WriteFile(extra, []byte("extra"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, _, _, e := store.ReadReviewedManualReferenceInstalled(name); e == nil {
		t.Fatal("additional reference accepted")
	}
}
