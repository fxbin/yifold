package skills

import (
	"github.com/fxbin/yifold/internal/contract"
	"os"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

var reviewedReferenceSkillPathPattern = regexp.MustCompile(`^references/[a-z0-9][a-z0-9-]{0,63}\.md$`)

// ValidReviewedReferenceSkillPath limits the original proof to one literal portable Markdown reference.
func ValidReviewedReferenceSkillPath(path string) bool {
	return reviewedReferenceSkillPathPattern.MatchString(path) && reviewedSkillPathOK(path) && string(contract.Redact([]byte(path))) == path
}

// ReviewedReferenceSkillPackageDigest reconstructs the exact non-executable two-file package identity
// from original text. It neither reads nor verifies current files or execution.
func ReviewedReferenceSkillPackageDigest(name, main, path, reference string) (string, error) {
	if !ValidReviewedReferenceSkillPath(path) || len(reference) == 0 || len(reference) > SkillMaxInstructionsBytes || !utf8.ValidString(reference) || strings.TrimSpace(reference) == "" ||
		strings.IndexFunc(reference, func(r rune) bool {
			return unicode.Is(unicode.Bidi_Control, r) || unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t'
		}) >= 0 {
		return "", errReviewedSkillSource
	}
	meta, _, err := parseSkill([]byte(main), name)
	if err != nil || !meta.ManualOnly || meta.declaredUserInvocable == nil || !*meta.declaredUserInvocable {
		return "", errReviewedSkillSource
	}
	return reviewedSkillPackageFingerprint(name, []reviewedSkillResource{{Path: "SKILL.md", Bytes: int64(len(main)), SHA256: skillDigest([]byte(main))}, {Path: path, Bytes: int64(len(reference)), SHA256: skillDigest([]byte(reference))}})
}

// ReviewWorkspaceReferenceSkillCandidate uses the existing pinned candidate reader, adding
// a strict two-file manual-only shape. It does not alter the generic package reader.
func ReviewWorkspaceReferenceSkillCandidate(workspace string, identity os.FileInfo, name string, factory PackageViewFactory) (report ReviewedSkillPackage, err error) {
	c, err := openReviewedWorkspaceCandidate(workspace, identity, name, factory)
	if err != nil {
		return ReviewedSkillPackage{}, err
	}
	defer func() {
		if c.close() != nil {
			report, err = ReviewedSkillPackage{}, errReviewedSkillSource
		}
	}()
	s, err := c.read(name)
	if err != nil || s.marker || len(s.files) != 2 || s.files[0].Path != "SKILL.md" || s.files[0].Executable || s.files[1].Executable {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	digest, err := ReviewedReferenceSkillPackageDigest(name, string(s.files[0].data), s.files[1].Path, string(s.files[1].data))
	if err != nil || digest != s.report.PackageDigest || !c.exact() {
		return ReviewedSkillPackage{}, errReviewedSkillSource
	}
	return s.report, nil
}
