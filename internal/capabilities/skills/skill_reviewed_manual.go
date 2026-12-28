// [INPUT]: 已存在的原生工作区技能、用户审阅的唯一手动技能身份及宿主重核端口。
// [OUTPUT]: 已启用单正文包的精确内容快照；只接纳同一审阅身份的加载与历史结果。
// [POS]: 不读取额外资源、不创建、不授予执行、网络或安装权限。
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

	"github.com/fxbin/yifold/internal/contract"
)

// ReviewedManualPin is a single explicitly reviewed local skill content identity.
// It is supplied by the host, never inferred from a task prompt or a model argument.
type ReviewedManualPin struct {
	Name            string `json:"name"`
	SHA256          string `json:"sha256"`
	SourceDigest    string `json:"source_digest"`
	ContentDigest   string `json:"content_digest"`
	ReferencePath   string `json:"reference_path,omitempty"`
	ReferenceSHA256 string `json:"reference_sha256,omitempty"`
	ReferenceBytes  int64  `json:"reference_bytes,omitempty"`
}

var errReviewedManualSkill = errors.New("reviewed manual skill identity or enabled single-file content cannot be confirmed")

// ReviewedManualContentDigest validates the single-file workspace snapshot and uses
// the existing canonical Journal content identity. SKILL.md itself is the only
// legacy resource-manifest entry; this path does not permit resource reads.
func ReviewedManualContentDigest(content contract.SkillContent) (string, error) {
	if content.Version != contract.SkillContentVersion || !ValidSkillName(content.Name) ||
		content.Scope != "workspace" || !contract.ValidEvidenceDigest(content.SourceDigest) ||
		!contract.ValidEvidenceDigest(content.SHA256) || strings.TrimSpace(content.Description) == "" ||
		utf8.RuneCountInString(content.Description) > SkillMaxDescriptionCharacters ||
		utf8.RuneCountInString(content.Compatibility) > SkillMaxCompatibilityCharacters ||
		strings.TrimSpace(content.Instructions) == "" || len(content.Instructions) > SkillMaxInstructionsBytes ||
		len(content.Resources) != 1 {
		return "", errReviewedManualSkill
	}
	resource := content.Resources[0]
	if resource.Path != "SKILL.md" || resource.SHA256 != content.SHA256 ||
		resource.Bytes < int64(len(content.Instructions)) || resource.Bytes > SkillMaxInstructionsBytes {
		return "", errReviewedManualSkill
	}
	// A successful receipt must survive the existing Journal redaction contract
	// without rewriting its approved instructions or metadata.
	for _, text := range []string{content.Name, content.Description, content.Compatibility, content.Instructions} {
		if !utf8.ValidString(text) || string(contract.Redact([]byte(text))) != text {
			return "", errReviewedManualSkill
		}
	}
	return skillContentIdentity(content)
}

func (pin ReviewedManualPin) valid() bool {
	return ValidSkillName(pin.Name) && string(contract.Redact([]byte(pin.Name))) == pin.Name &&
		contract.ValidEvidenceDigest(pin.SHA256) && contract.ValidEvidenceDigest(pin.SourceDigest) &&
		contract.ValidEvidenceDigest(pin.ContentDigest)
}

func (pin ReviewedManualPin) matches(content contract.SkillContent) bool {
	digest, err := ReviewedManualContentDigest(content)
	if pin.hasReference() {
		if !pin.referenceValid() || len(content.Resources) != 2 || content.Resources[1] != (contract.SkillResource{Path: pin.ReferencePath, SHA256: pin.ReferenceSHA256, Bytes: pin.ReferenceBytes}) {
			return false
		}
		digest, err = ReviewedManualReferenceContentDigest(content)
	}
	return err == nil && content.Name == pin.Name && content.SHA256 == pin.SHA256 &&
		content.SourceDigest == pin.SourceDigest && digest == pin.ContentDigest
}

// reviewedManualDirectory verifies that the package is literally a single
// ordinary SKILL.md entry (no marker, directories, links or extra resources).
// Directory listing does not read any other file contents.
func reviewedManualDirectory(root *os.Root) bool {
	dir, err := root.Open(".")
	if err != nil {
		return false
	}
	entries, readErr := dir.ReadDir(2)
	closeErr := dir.Close()
	return (readErr == nil || errors.Is(readErr, io.EOF)) && closeErr == nil &&
		len(entries) == 1 && entries[0].Name() == "SKILL.md" && entries[0].Type().IsRegular()
}

// ReadReviewedManualInstalled obtains the exact enabled native workspace
// package and content from one bounded pinned file read under the existing
// management lock. It never creates a lock, reads extra files, or falls back
// to a different catalog root or to legacy Load.
func (store SkillStore) ReadReviewedManualInstalled(name string) (report ReviewedSkillPackage, content contract.SkillContent, err error) {
	if !ValidSkillName(name) {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	root, verifyStore, closeStore, err := store.openReviewedWorkspaceExisting()
	if err != nil {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	defer func() {
		if closeStore() != nil {
			report, content, err = ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
		}
	}()
	p, err := openReviewedInstalledPackage(root, name, verifyStore, store.openPackage)
	if err != nil {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	defer func() {
		if p.root.Close() != nil {
			report, content, err = ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
		}
	}()
	path := filepath.Join(store.Root, name)
	view, canonical, err := openPackageView(store.openPackage, path)
	if err != nil || canonical != path || !p.verify() || !reviewedManualDirectory(p.root) {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	physical, rel, err := view.Resolve("SKILL.md")
	if err != nil || rel != "SKILL.md" || physical != filepath.Join(path, "SKILL.md") ||
		view.Ignore("SKILL.md") || view.Ignore("skill.md") {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	raw, info, err := readReviewedSkillFile(p.root, "SKILL.md", SkillMaxInstructionsBytes)
	if err != nil || !reviewedSkillPublishedMode(info, false) || !p.verify() || !reviewedManualDirectory(p.root) {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	meta, body, err := parseSkill(raw, name)
	if err != nil || !meta.ManualOnly || meta.declaredUserInvocable == nil || !*meta.declaredUserInvocable {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	fileSHA := skillDigest(raw)
	resource := reviewedSkillResource{Path: "SKILL.md", Bytes: int64(len(raw)), SHA256: fileSHA, Executable: false}
	digest, err := reviewedSkillPackageFingerprint(name, []reviewedSkillResource{resource})
	if err != nil {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	content = contract.SkillContent{Version: contract.SkillContentVersion, Name: name, Description: meta.Description,
		Compatibility: meta.Compatibility, Scope: "workspace", SourceDigest: skillDigest([]byte(canonical)), SHA256: fileSHA,
		Instructions: body, Resources: []contract.SkillResource{{Path: resource.Path, Bytes: resource.Bytes, SHA256: resource.SHA256}}}
	if _, err = ReviewedManualContentDigest(content); err != nil || !p.verify() {
		return ReviewedSkillPackage{}, contract.SkillContent{}, errReviewedManualSkill
	}
	return ReviewedSkillPackage{Name: name, PackageDigest: digest, PackageFiles: 1, PackageBytes: int64(len(raw))}, content, nil
}

// BindReviewedManual configures one host-owned reviewed content identity. The
// loader rechecks the originally selected package at first real use; later
// successful reads/replay use only the already settled historical snapshot.
func (skill *Skill) BindReviewedManual(pin ReviewedManualPin, loader func(context.Context) (contract.SkillContent, error)) error {
	if skill == nil || skill.reviewedManual != nil || len(skill.active) != 0 || !pin.valid() || pin.hasReference() || loader == nil {
		return errReviewedManualSkill
	}
	skill.reviewedManual = &pin
	skill.reviewedManualLoader = loader
	skill.explicit = map[string]bool{pin.Name: true}
	return nil
}

func (skill *Skill) executeReviewedManual(ctx context.Context, arguments SkillArguments) contract.ToolResult {
	pin := skill.reviewedManual
	if pin == nil || arguments.Name != pin.Name {
		return contract.ToolFailure(CodeSkillUnavailable, "reviewed manual skill unavailable")
	}
	if arguments.File != "" {
		if pin.hasReference() {
			return skill.executeReviewedManualReference(ctx, arguments)
		}
		return contract.ToolFailure(CodeSkillResourceUnavailable, "reviewed single-file skill does not permit resource reads")
	}
	if content, loaded := skill.active[arguments.Name]; loaded {
		if !pin.matches(content) {
			return contract.ToolFailure(CodeSkillLoadFailed, "reviewed manual skill snapshot does not match")
		}
		return contract.ToolSuccess(content, "previously loaded skill snapshot", int64(len(content.Instructions)), content.SHA256, false)
	}
	if skill.reviewedManualLoader == nil {
		return contract.ToolFailure(CodeSkillLoadFailed, "reviewed manual skill unavailable")
	}
	content, err := skill.reviewedManualLoader(ctx)
	if ctx.Err() != nil {
		return contract.ToolFailure("cancelled", "skill read cancelled")
	}
	if err != nil || !pin.matches(content) {
		return contract.ToolFailure(CodeSkillLoadFailed, "reviewed manual skill identity or current content does not match")
	}
	return contract.ToolSuccess(content, "skill instructions loaded", int64(len(content.Instructions)), content.SHA256, false)
}

// ValidateReviewedManualSkillResultArguments ties a successful persisted
// operation to its original exact name/file proposal in a pinned run. Old
// ordinary histories deliberately keep their original replay semantics.
func (skill *Skill) ValidateReviewedManualSkillResultArguments(raw json.RawMessage, result contract.ToolResult) error {
	if skill == nil || skill.reviewedManual == nil || !result.OK || result.Code != "ok" {
		return nil
	}
	var args SkillArguments
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&args) != nil || !ValidSkillName(args.Name) {
		return errReviewedManualSkill
	}
	var trailing json.RawMessage
	if decoder.Decode(&trailing) != io.EOF {
		return errReviewedManualSkill
	}
	var resource SkillResourceContent
	if json.Unmarshal(result.Data, &resource) != nil || resource.Name != args.Name || resource.File != args.File {
		return errReviewedManualSkill
	}
	pin := skill.reviewedManual
	if args.Name != pin.Name {
		return nil // another ordinary skill keeps the original historical acceptance rules
	}
	if pin.hasReference() && !exactReviewedManualReferenceArguments(raw, args) {
		return errReviewedManualSkill
	}
	if args.File != "" {
		if !pin.hasReference() {
			return errReviewedManualSkill
		}
		return skill.validateReviewedManualReferenceResult(resource, result)
	}
	var content contract.SkillContent
	if json.Unmarshal(result.Data, &content) != nil || !pin.matches(content) || pin.hasReference() && !exactReviewedReferenceJSON(result.Data, content) {
		return errReviewedManualSkill
	}
	return nil
}
