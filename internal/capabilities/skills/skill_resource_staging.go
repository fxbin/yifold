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

// stagedSourceFile holds the literal selected parent and the exact opened regular
// file. Both main and resource are opened and checked before any body read.
type stagedSourceFile struct {
	root       *os.Root
	parent     *os.Root
	path, base string
	chain      []stageSourceDir
	info       os.FileInfo
	file       *os.File
	maximum    int64
}
type stageSourceDir struct {
	path string
	info os.FileInfo
}

func openStagedSourceFile(root *os.Root, path string, maximum int64) (*stagedSourceFile, error) {
	if !stageLiteralResource(root, path) {
		return nil, errSkillStageUnavailable
	}
	s := &stagedSourceFile{root: root, parent: root, path: path, base: filepath.Base(path), maximum: maximum}
	fail := func() (*stagedSourceFile, error) { _ = s.close(); return nil, errSkillStageUnavailable }
	parts := strings.Split(path, "/")
	for i := 1; i < len(parts); i++ {
		part := strings.Join(parts[:i], "/")
		info, e := root.Lstat(filepath.FromSlash(part))
		if e != nil || !info.IsDir() {
			return fail()
		}
		s.chain = append(s.chain, stageSourceDir{part, info})
	}
	if len(s.chain) > 0 {
		p, e := root.OpenRoot(filepath.FromSlash(s.chain[len(s.chain)-1].path))
		if e != nil {
			return fail()
		}
		s.parent = p
	}
	info, e := s.parent.Lstat(s.base)
	if e != nil || !reviewedSkillModeOK(info) || info.Size() > maximum {
		return fail()
	}
	s.info = info
	f, e := openReviewedSkillRegular(s.parent, s.base)
	if e != nil {
		return fail()
	}
	s.file = f
	if !s.current() {
		return fail()
	}
	return s, nil
}
func (s *stagedSourceFile) close() error {
	var e error
	if s.file != nil {
		e = s.file.Close()
	}
	if s.parent != nil && s.parent != s.root {
		e = errors.Join(e, s.parent.Close())
	}
	return e
}
func (s *stagedSourceFile) current() bool {
	if s.info == nil || s.file == nil || !stageLiteralResource(s.root, s.path) {
		return false
	}
	finalDir := s.root
	for _, d := range s.chain {
		info, e := s.root.Lstat(filepath.FromSlash(d.path))
		if e != nil || !info.IsDir() || !os.SameFile(info, d.info) {
			return false
		}
	}
	if len(s.chain) > 0 {
		info, e := s.parent.Stat(".")
		if e != nil || !os.SameFile(info, s.chain[len(s.chain)-1].info) {
			return false
		}
		finalDir = s.parent
	}
	opened, e := s.file.Stat()
	current, cerr := finalDir.Lstat(s.base)
	original, rerr := s.root.Lstat(filepath.FromSlash(s.path))
	if e != nil || cerr != nil || rerr != nil || !reviewedSkillSingleLink(s.file, opened) {
		return false
	}
	for _, info := range []os.FileInfo{opened, current, original} {
		if !reviewedSkillModeOK(info) || !os.SameFile(s.info, info) || s.info.Mode() != info.Mode() ||
			s.info.Size() != info.Size() || !s.info.ModTime().Equal(info.ModTime()) {
			return false
		}
	}
	return true
}
func (s *stagedSourceFile) read() ([]byte, error) {
	if !s.current() {
		return nil, errSkillStageUnavailable
	}
	raw, e := io.ReadAll(io.LimitReader(s.file, s.maximum+1))
	if e != nil || int64(len(raw)) != s.info.Size() || int64(len(raw)) > s.maximum || !s.current() {
		return nil, errSkillStageUnavailable
	}
	return raw, nil
}

// ResolvedSkillStage is an internal host witness, never a model result or grant.
type ResolvedSkillStage struct {
	Raw            []byte
	IdentityDigest string
}

// ResolveActiveResourceForStaging reads one exact named resource only. It is
// a resolver only; the separate bound registry requires explicit write
// permission and exact no-replacement publication. It cannot use a formal pin.
func (skill *Skill) ResolveActiveResourceForStaging(ref SkillResourceStageRef) ([]byte, error) {
	resolved, err := skill.ResolveActiveStage(ref)
	return resolved.Raw, err
}

// ResolveActiveStage binds current physical identity as well as exact approved bytes.
func (skill *Skill) ResolveActiveStage(ref SkillResourceStageRef) (out ResolvedSkillStage, err error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" || skill == nil ||
		skill.Catalog == nil || skill.reviewedManual != nil || !ref.valid() {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	entry, found := skill.Catalog.find(ref.Name)
	content, loaded := skill.active[ref.Name]
	if !found || !loaded || !skill.available(entry) || entry.ManualOnly ||
		(entry.Scope != "external" && entry.Scope != "skillshare") ||
		entry.Name != ref.Name || entry.SourceDigest != ref.SourceDigest || entry.SHA256 != ref.SkillSHA256 ||
		content.Version != contract.SkillContentVersion || content.Name != ref.Name || content.Scope != entry.Scope ||
		content.SourceDigest != ref.SourceDigest || content.SHA256 != ref.SkillSHA256 || len(content.Resources) > SkillMaxFiles {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	matches := 0
	for _, resource := range content.Resources {
		if resource.Path == ref.Path {
			if resource.SHA256 != ref.SHA256 || resource.Bytes != ref.Bytes {
				return ResolvedSkillStage{}, errSkillStageUnavailable
			}
			matches++
		}
	}
	if matches != 1 {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}

	// Reuse the configured locator and ignore policy, never the weak body reader.
	// Both exact file handles must be pinned and single-link before any bytes.
	// Pin the package's canonical physical directory before invoking the
	// locator. A stable intervening ancestor symlink must not cause either
	// body to be opened outside the selected source, even with equal bytes.
	sourceIdentity, statErr := os.Lstat(entry.directory)
	physicalSourceCurrent := func() bool {
		canonical, e := filepath.EvalSymlinks(entry.directory)
		current, ce := os.Lstat(entry.directory)
		return statErr == nil && e == nil && ce == nil && canonical == entry.directory &&
			sourceIdentity.IsDir() && current.IsDir() && os.SameFile(sourceIdentity, current)
	}
	if !physicalSourceCurrent() {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	view, canonical, err := openPackageView(skill.Catalog.openPackage, entry.directory)
	if err != nil || canonical != entry.directory || skillDigest([]byte(canonical)) != ref.SourceDigest || view.Ignore(ref.Path) || !physicalSourceCurrent() {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	defer func() {
		if root.Close() != nil {
			out = ResolvedSkillStage{}
			err = errSkillStageUnavailable
		}
	}()
	identity, err := root.Stat(".")
	if err != nil || !identity.IsDir() || !os.SameFile(sourceIdentity, identity) || !physicalSourceCurrent() || !reviewedSkillRootCurrent(root, canonical, identity) ||
		!stageSourceEnabled(root) || !stageLiteralResource(root, "SKILL.md") || !stageLiteralResource(root, ref.Path) {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	mainFile, e := openStagedSourceFile(root, "SKILL.md", SkillMaxInstructionsBytes)
	if e != nil {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	defer func() {
		if mainFile.close() != nil {
			out = ResolvedSkillStage{}
			err = errSkillStageUnavailable
		}
	}()
	resourceFile, e := openStagedSourceFile(root, ref.Path, SkillStageMaxBytes)
	if e != nil {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	defer func() {
		if resourceFile.close() != nil {
			out = ResolvedSkillStage{}
			err = errSkillStageUnavailable
		}
	}()
	if !mainFile.current() || !resourceFile.current() || !stageSourceEnabled(root) || !physicalSourceCurrent() || !reviewedSkillRootCurrent(root, canonical, identity) {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	main, mainErr := mainFile.read()
	if mainErr != nil || skillDigest(main) != ref.SkillSHA256 || !resourceFile.current() || !physicalSourceCurrent() || !reviewedSkillRootCurrent(root, canonical, identity) {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	pinned, pinErr := resourceFile.read()
	if pinErr != nil ||
		int64(len(pinned)) != ref.Bytes || skillDigest(pinned) != ref.SHA256 ||
		!isSkillResourceText(pinned) || !bytes.Equal(contract.Redact(pinned), pinned) ||
		strings.IndexFunc(string(pinned), func(r rune) bool {
			return (unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t') || unicode.In(r, unicode.Bidi_Control)
		}) >= 0 ||
		!stageSourceEnabled(root) || !mainFile.current() || !resourceFile.current() || !physicalSourceCurrent() || !reviewedSkillRootCurrent(root, canonical, identity) {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	infos := []os.FileInfo{identity, mainFile.info}
	for _, d := range resourceFile.chain {
		infos = append(infos, d.info)
	}
	infos = append(infos, resourceFile.info)
	binding := stageSourceIdentityDigest(infos)
	if !contract.ValidEvidenceDigest(binding) {
		return ResolvedSkillStage{}, errSkillStageUnavailable
	}
	return ResolvedSkillStage{Raw: pinned, IdentityDigest: binding}, nil
}

// ResourceStageScopeAllows narrows the already configured catalog to the one
// explicit external root and excludes package directories overlapping staging.
func (skill *Skill) ResourceStageScopeAllows(name, external, workspace, staging string) bool {
	if skill == nil || skill.Catalog == nil || skill.reviewedManual != nil {
		return false
	}
	contains := func(root, path string) bool {
		a, b := strings.Split(filepath.Clean(root), string(filepath.Separator)), strings.Split(filepath.Clean(path), string(filepath.Separator))
		if len(a) > len(b) {
			return false
		}
		for i := range a {
			if !strings.EqualFold(a[i], b[i]) {
				return false
			}
		}
		return true
	}
	physicalContains := func(root, path string) bool {
		ri, e := os.Stat(root)
		if e != nil || !ri.IsDir() {
			return false
		}
		for cur := path; ; cur = filepath.Dir(cur) {
			i, e := os.Stat(cur)
			if e != nil || !i.IsDir() {
				return false
			}
			if os.SameFile(ri, i) {
				return true
			}
			if filepath.Dir(cur) == cur {
				break
			}
		}
		return false
	}
	overlap := func(a, b string) bool {
		return contains(a, b) || contains(b, a) || physicalContains(a, b) || physicalContains(b, a)
	}
	selected, found := skill.Catalog.find(name)
	if !found || selected.Scope != "external" || !contains(external, selected.directory) || !physicalContains(external, selected.directory) || overlap(workspace, selected.directory) {
		return false
	}
	for _, entry := range skill.Catalog.entries {
		if overlap(staging, entry.directory) {
			return false
		}
	}
	return true
}
