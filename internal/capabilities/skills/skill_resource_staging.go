package skills

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"unicode"

	"github.com/fxbin/yifold/internal/contract"
)

// SkillResourceStageRef identifies one exact already activated external skill
// resource. It is a selector, never an approval or arbitrary source path.
type SkillResourceStageRef struct {
	Name         string
	SourceDigest string
	SkillSHA256  string
	Path         string
	SHA256       string
	Bytes        int64
}

const SkillStageMaxBytes = 64 * 1024

var (
	errSkillStageUnavailable = errors.New("activated external skill resource unavailable for staging")
	stageResourceComponent   = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
)

func validStageResourcePath(path string) bool {
	if len(path) > 512 || path == "." || !fs.ValidPath(path) ||
		strings.EqualFold(path, "SKILL.md") || !reviewedSkillPathOK(path) ||
		!bytes.Equal(contract.Redact([]byte(path)), []byte(path)) {
		return false
	}
	parts := strings.Split(path, "/")
	if len(parts) > 12 {
		return false
	}
	for _, part := range parts {
		if !stageResourceComponent.MatchString(part) {
			return false
		}
	}
	return true
}

func (ref SkillResourceStageRef) valid() bool {
	return ValidSkillName(ref.Name) && bytes.Equal(contract.Redact([]byte(ref.Name)), []byte(ref.Name)) &&
		contract.ValidEvidenceDigest(ref.SourceDigest) && contract.ValidEvidenceDigest(ref.SkillSHA256) &&
		contract.ValidEvidenceDigest(ref.SHA256) && ref.Bytes > 0 && ref.Bytes <= SkillStageMaxBytes &&
		validStageResourcePath(ref.Path)
}

// stageLiteralResource refuses intermediate links and alternate case spellings
// rather than letting an old manifest select a different literal location.
func stageLiteralResource(root *os.Root, path string) bool {
	parts := strings.Split(path, "/")
	for i, part := range parts {
		directory := "."
		if i > 0 {
			directory = filepath.FromSlash(strings.Join(parts[:i], "/"))
		}
		dir, err := root.Open(directory)
		if err != nil {
			return false
		}
		entries, readErr := dir.ReadDir(SkillMaxPackageEntries + 1)
		closeErr := dir.Close()
		if closeErr != nil || readErr != nil && !errors.Is(readErr, io.EOF) || len(entries) > SkillMaxPackageEntries {
			return false
		}
		found := false
		for _, entry := range entries {
			if entry.Name() == part && entry.Type()&os.ModeSymlink == 0 {
				found = true
				break
			}
		}
		if !found {
			return false
		}
		info, err := root.Lstat(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
		if err != nil || info.Mode()&os.ModeSymlink != 0 ||
			i < len(parts)-1 && !info.IsDir() || i == len(parts)-1 && !info.Mode().IsRegular() {
			return false
		}
	}
	return true
}

func stageSourceEnabled(root *os.Root) bool {
	_, err := root.Lstat(skillDisabledFile)
	return errors.Is(err, os.ErrNotExist)
}

// ResolveActiveResourceForStaging reads one exact named resource only. It is
// deliberately unregistered; callers must independently implement write
// permission and exact no-replacement publication. It cannot use a formal pin.
func (skill *Skill) ResolveActiveResourceForStaging(ref SkillResourceStageRef) ([]byte, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" || skill == nil ||
		skill.Catalog == nil || skill.reviewedManual != nil || !ref.valid() {
		return nil, errSkillStageUnavailable
	}
	entry, found := skill.Catalog.find(ref.Name)
	content, loaded := skill.active[ref.Name]
	if !found || !loaded || !skill.available(entry) || entry.ManualOnly ||
		(entry.Scope != "external" && entry.Scope != "skillshare") ||
		entry.Name != ref.Name || entry.SourceDigest != ref.SourceDigest || entry.SHA256 != ref.SkillSHA256 ||
		content.Version != contract.SkillContentVersion || content.Name != ref.Name || content.Scope != entry.Scope ||
		content.SourceDigest != ref.SourceDigest || content.SHA256 != ref.SkillSHA256 || len(content.Resources) > SkillMaxFiles {
		return nil, errSkillStageUnavailable
	}
	matches := 0
	for _, resource := range content.Resources {
		if resource.Path == ref.Path {
			if resource.SHA256 != ref.SHA256 || resource.Bytes != ref.Bytes {
				return nil, errSkillStageUnavailable
			}
			matches++
		}
	}
	if matches != 1 {
		return nil, errSkillStageUnavailable
	}

	// Catalog uses the original configured locator and package view. Pin it for
	// the additional strict current regular-file/no-link and marker checks.
	view, canonical, err := openPackageView(skill.Catalog.openPackage, entry.directory)
	if err != nil || canonical != entry.directory || skillDigest([]byte(canonical)) != ref.SourceDigest || view.Ignore(ref.Path) {
		return nil, errSkillStageUnavailable
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, errSkillStageUnavailable
	}
	defer root.Close()
	identity, err := root.Stat(".")
	if err != nil || !identity.IsDir() || !reviewedSkillRootCurrent(root, canonical, identity) ||
		!stageSourceEnabled(root) || !stageLiteralResource(root, "SKILL.md") || !stageLiteralResource(root, ref.Path) {
		return nil, errSkillStageUnavailable
	}
	raw, err := skill.Catalog.ReadResource(content, ref.Path)
	if err != nil {
		return nil, errSkillStageUnavailable
	}
	main, _, mainErr := readReviewedSkillFile(root, "SKILL.md", SkillMaxInstructionsBytes)
	pinned, _, pinErr := readReviewedSkillFile(root, ref.Path, SkillStageMaxBytes)
	if mainErr != nil || pinErr != nil || skillDigest(main) != ref.SkillSHA256 ||
		int64(len(pinned)) != ref.Bytes || skillDigest(pinned) != ref.SHA256 || !bytes.Equal(raw, pinned) ||
		!isSkillResourceText(pinned) || !bytes.Equal(contract.Redact(pinned), pinned) ||
		strings.IndexFunc(string(pinned), func(r rune) bool {
			return (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.In(r, unicode.Bidi_Control)
		}) >= 0 ||
		!stageSourceEnabled(root) || !stageLiteralResource(root, "SKILL.md") || !stageLiteralResource(root, ref.Path) || !reviewedSkillRootCurrent(root, canonical, identity) {
		return nil, errSkillStageUnavailable
	}
	return pinned, nil
}
