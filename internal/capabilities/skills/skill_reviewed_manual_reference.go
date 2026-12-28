package skills

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// ReviewedManualReferenceContentDigest validates the separate, explicitly
// selected two-document identity. The old single-document contract is unchanged.
func ReviewedManualReferenceContentDigest(content contract.SkillContent) (string, error) {
	if len(content.Resources) != 2 {
		return "", errReviewedManualSkill
	}
	ref := content.Resources[1]
	if !ValidReviewedReferenceSkillPath(ref.Path) || !contract.ValidEvidenceDigest(ref.SHA256) || ref.Bytes <= 0 || ref.Bytes > SkillMaxInstructionsBytes {
		return "", errReviewedManualSkill
	}
	main := content
	main.Resources = content.Resources[:1]
	if _, err := ReviewedManualContentDigest(main); err != nil {
		return "", err
	}
	return skillContentIdentity(content)
}

func exactReferenceNames(root *os.Root) (leaf string, ok bool) {
	d, e := root.Open(".")
	if e != nil {
		return "", false
	}
	entries, re := d.ReadDir(3)
	ce := d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || len(entries) != 2 {
		return "", false
	}
	sawMain, sawRef := false, false
	for _, ent := range entries {
		switch ent.Name() {
		case "SKILL.md":
			sawMain = ent.Type().IsRegular()
		case "references":
			sawRef = ent.IsDir() && ent.Type()&os.ModeSymlink == 0
		}
	}
	if !sawMain || !sawRef {
		return "", false
	}
	d, e = root.Open("references")
	if e != nil {
		return "", false
	}
	entries, re = d.ReadDir(2)
	ce = d.Close()
	if re != nil && !errors.Is(re, io.EOF) || ce != nil || len(entries) != 1 || !entries[0].Type().IsRegular() || !ValidReviewedReferenceSkillPath("references/"+entries[0].Name()) {
		return "", false
	}
	return entries[0].Name(), true
}

// ReadReviewedManualReferenceInstalled reads only the explicitly shaped native
// two-file enabled package under the existing noncreating management lock.
func (store SkillStore) ReadReviewedManualReferenceInstalled(name string) (report ReviewedSkillPackage, content contract.SkillContent, reference string, err error) {
	bad := func() (ReviewedSkillPackage, contract.SkillContent, string, error) {
		return ReviewedSkillPackage{}, contract.SkillContent{}, "", errReviewedManualSkill
	}
	if !ValidSkillName(name) {
		return bad()
	}
	root, verifyStore, closeStore, e := store.openReviewedWorkspaceExisting()
	if e != nil {
		return bad()
	}
	defer func() {
		if closeStore() != nil {
			report, content, reference, err = bad()
		}
	}()
	p, e := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if e != nil {
		return bad()
	}
	defer func() {
		if p.root.Close() != nil {
			report, content, reference, err = bad()
		}
	}()
	leaf, ok := exactReferenceNames(p.root)
	if !ok || !p.verify() {
		return bad()
	}
	refDir, e := p.root.Lstat("references")
	if e != nil || !refDir.IsDir() || refDir.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return bad()
	}
	refRoot, e := p.root.OpenRoot("references")
	if e != nil {
		return bad()
	}
	defer func() {
		if refRoot.Close() != nil {
			report, content, reference, err = bad()
		}
	}()
	current := func() bool {
		observed, ok := exactReferenceNames(p.root)
		return ok && observed == leaf && p.verify() && reviewedChildCurrent(p.root, "references", refRoot, refDir)
	}
	path := filepath.Join(store.Root, name)
	view, canonical, e := openPackageView(store.openPackage, path)
	if e != nil || canonical != path || !current() {
		return bad()
	}
	visible := func(rel string) bool {
		physical, resolved, e := view.Resolve(rel)
		return e == nil && resolved == rel && physical == filepath.Join(path, filepath.FromSlash(rel)) && !view.Ignore(rel) && !view.Ignore(strings.ToLower(rel))
	}
	refPath := "references/" + leaf
	if !visible("SKILL.md") || !visible("references") || !visible(refPath) {
		return bad()
	}
	main, mi, e := readReviewedSkillFile(p.root, "SKILL.md", SkillMaxInstructionsBytes)
	if e != nil || !reviewedSkillPublishedMode(mi, false) || !current() {
		return bad()
	}
	raw, ri, e := readReviewedSkillFile(refRoot, leaf, SkillMaxInstructionsBytes)
	if e != nil || !reviewedSkillPublishedMode(ri, false) || !current() || !isSkillResourceText(raw) || string(contract.Redact(raw)) != string(raw) {
		return bad()
	}
	digest, e := ReviewedReferenceSkillPackageDigest(name, string(main), refPath, string(raw))
	if e != nil {
		return bad()
	}
	meta, body, e := parseSkill(main, name)
	if e != nil {
		return bad()
	}
	content = contract.SkillContent{Version: contract.SkillContentVersion, Name: name, Description: meta.Description, Compatibility: meta.Compatibility, Scope: "workspace", SourceDigest: skillDigest([]byte(canonical)), SHA256: skillDigest(main), Instructions: body, Resources: []contract.SkillResource{{Path: "SKILL.md", Bytes: int64(len(main)), SHA256: skillDigest(main)}, {Path: refPath, Bytes: int64(len(raw)), SHA256: skillDigest(raw)}}}
	if _, e = ReviewedManualReferenceContentDigest(content); e != nil || !current() {
		return bad()
	}
	// Read both literal files again under the same pinned package/reference
	// roots. Cross-file edits during either read must not yield a mixed receipt.
	mainAgain, miAgain, mainErr := readReviewedSkillFile(p.root, "SKILL.md", SkillMaxInstructionsBytes)
	refAgain, riAgain, refErr := readReviewedSkillFile(refRoot, leaf, SkillMaxInstructionsBytes)
	same := func(a, b os.FileInfo) bool {
		return a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
	}
	lastMain, lme := p.root.Lstat("SKILL.md")
	lastRef, lre := refRoot.Lstat(leaf)
	if mainErr != nil || refErr != nil || lme != nil || lre != nil || !same(mi, miAgain) || !same(ri, riAgain) || !same(mi, lastMain) || !same(ri, lastRef) || !bytes.Equal(main, mainAgain) || !bytes.Equal(raw, refAgain) || !current() {
		return bad()
	}
	return ReviewedSkillPackage{Name: name, PackageDigest: digest, PackageFiles: 2, PackageBytes: int64(len(main) + len(raw))}, content, string(raw), nil
}

func (pin ReviewedManualPin) referenceValid() bool {
	return ValidReviewedReferenceSkillPath(pin.ReferencePath) && contract.ValidEvidenceDigest(pin.ReferenceSHA256) && pin.ReferenceBytes > 0 && pin.ReferenceBytes <= SkillMaxInstructionsBytes
}

func (pin ReviewedManualPin) hasReference() bool {
	return pin.ReferencePath != "" || pin.ReferenceSHA256 != "" || pin.ReferenceBytes != 0
}

// BindReviewedManualReference requires a separately selected reference. Both
// loaders return current exact snapshots, never implicit package discovery.
func (skill *Skill) BindReviewedManualReference(pin ReviewedManualPin, loader func(context.Context) (contract.SkillContent, error), resource func(context.Context) (contract.SkillContent, string, error)) error {
	if skill == nil || skill.reviewedManual != nil || len(skill.active) != 0 || !pin.valid() || !pin.referenceValid() || loader == nil || resource == nil {
		return errReviewedManualSkill
	}
	skill.reviewedManual = &pin
	skill.reviewedManualLoader = loader
	skill.reviewedManualReferenceLoader = resource
	skill.explicit = map[string]bool{pin.Name: true}
	return nil
}

func (pin ReviewedManualPin) matchesReference(raw string) bool {
	return pin.referenceValid() && int64(len(raw)) == pin.ReferenceBytes && utf8.ValidString(raw) && isSkillResourceText([]byte(raw)) && string(contract.Redact([]byte(raw))) == raw && skillDigest([]byte(raw)) == pin.ReferenceSHA256
}

func (skill *Skill) executeReviewedManualReference(ctx context.Context, args SkillArguments) contract.ToolResult {
	pin := skill.reviewedManual
	if pin == nil || !pin.referenceValid() || args.File != pin.ReferencePath {
		return contract.ToolFailure(CodeSkillResourceUnavailable, "reviewed manual reference unavailable")
	}
	active, ok := skill.active[args.Name]
	if !ok {
		return contract.ToolFailure(CodeSkillNotLoaded, "load the skill before reading its resources")
	}
	if !pin.matches(active) || skill.reviewedManualReferenceLoader == nil {
		return contract.ToolFailure(CodeSkillResourceUnavailable, "reviewed manual reference unavailable")
	}
	content, raw, e := skill.reviewedManualReferenceLoader(ctx)
	if ctx.Err() != nil {
		return contract.ToolFailure("cancelled", "skill read cancelled")
	}
	if e != nil || !pin.matches(content) || !pin.matchesReference(raw) {
		return contract.ToolFailure(CodeSkillResourceUnavailable, "reviewed manual reference unavailable")
	}
	return contract.ToolSuccess(SkillResourceContent{Name: args.Name, File: args.File, Content: raw, SHA256: pin.ReferenceSHA256}, "skill resource loaded", pin.ReferenceBytes, pin.ReferenceSHA256, false)
}

func exactReviewedManualReferenceArguments(raw json.RawMessage, args SkillArguments) bool {
	return exactReviewedReferenceJSON(raw, args)
}

func exactReviewedReferenceJSON(raw json.RawMessage, value any) bool {
	normalized, e := canonicaljson.NormalizeObjectMembers(raw)
	typed, e2 := canonicaljson.Marshal(value)
	return e == nil && e2 == nil && bytes.Equal(normalized, typed)
}

func (skill *Skill) validateReviewedManualReferenceResult(resource SkillResourceContent, result contract.ToolResult) error {
	pin := skill.reviewedManual
	if !exactReviewedReferenceJSON(result.Data, resource) {
		return errReviewedManualSkill
	}
	active, ok := skill.active[resource.Name]
	if pin == nil || !pin.referenceValid() || !ok || !pin.matches(active) || resource.Name != pin.Name || resource.File != pin.ReferencePath || resource.SHA256 != pin.ReferenceSHA256 || result.Truncated || result.SHA256 != pin.ReferenceSHA256 || result.Bytes != pin.ReferenceBytes || !pin.matchesReference(resource.Content) {
		return errReviewedManualSkill
	}
	return nil
}
