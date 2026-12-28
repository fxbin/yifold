package tools

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

// ReviewedManualReferenceGitSelection is derived from the original selected Worker,
// including its actually appended reference result, not a caller-chosen ignore path.
type ReviewedManualReferenceGitSelection struct {
	Main            ReviewedManualGitSelection
	PackageDigest   string
	ReferencePath   string
	ReferenceSHA256 string
	ReferenceBytes  int64
}

var deliveryReferencePath = regexp.MustCompile(`^references/[a-z0-9][a-z0-9-]{0,63}\.md$`)

func (s ReviewedManualReferenceGitSelection) valid() bool {
	return s.Main.valid() && contract.ValidEvidenceDigest(s.PackageDigest) &&
		deliveryReferencePath.MatchString(s.ReferencePath) && !sensitivePath(s.ReferencePath) &&
		string(contract.Redact([]byte(s.ReferencePath))) == s.ReferencePath &&
		contract.ValidEvidenceDigest(s.ReferenceSHA256) && s.ReferenceBytes > 0 && s.ReferenceBytes <= 64*1024
}

type ReviewedManualReferenceGitObservation struct {
	selection       ReviewedManualReferenceGitSelection
	main            ReviewedManualGitObservation
	refDir, refFile os.FileInfo
}

func (a ReviewedManualReferenceGitObservation) Same(b ReviewedManualReferenceGitObservation) bool {
	return a.selection.valid() && a.selection == b.selection && a.main.Same(b.main) &&
		reviewedManualGitSame(a.refDir, b.refDir) && reviewedManualGitSame(a.refFile, b.refFile)
}

func (a ReviewedManualReferenceGitObservation) MatchesWorkspacePackage(workspaceInfo, packageInfo os.FileInfo) bool {
	return a.Same(a) && a.main.MatchesWorkspacePackage(workspaceInfo, packageInfo)
}

type reviewedManualReferenceGitGuard struct {
	base     *reviewedManualGitGuard
	ref      *os.Root
	observed ReviewedManualReferenceGitObservation
	digest   string
}

func (g *reviewedManualReferenceGitGuard) deliveryProjection() (string, int, string) {
	return "reviewed_manual_reference_skill_v1", 1, g.digest
}

func (g *reviewedManualReferenceGitGuard) exactLayout() bool {
	b := g.base
	return reviewedManualGitEntries(b.roots[1], map[string]bool{"skills": true}) &&
		reviewedManualGitEntries(b.roots[2], map[string]bool{reviewedManualGitLockName: false, g.observed.selection.Main.Name: true}) &&
		reviewedManualGitEntries(b.roots[3], map[string]bool{"SKILL.md": false, "references": true}) &&
		reviewedManualGitEntries(g.ref, map[string]bool{filepath.Base(g.observed.selection.ReferencePath): false})
}

func (g *reviewedManualReferenceGitGuard) current() bool {
	b := g.base
	if !b.workspaceCurrent() || !b.childCurrent(1, ".agent") || !b.childCurrent(2, "skills") || !b.childCurrent(3, g.observed.selection.Main.Name) {
		return false
	}
	info, err := b.roots[3].Lstat("references")
	pinned, pe := g.ref.Stat(".")
	return err == nil && pe == nil && reviewedManualGitManagedDirSafe(info) && reviewedManualGitManagedDirSafe(pinned) &&
		reviewedManualGitSame(g.observed.refDir, info) && reviewedManualGitSame(g.observed.refDir, pinned) && g.exactLayout()
}

func (g *reviewedManualReferenceGitGuard) read() (os.FileInfo, os.FileInfo, error) {
	b, s := g.base, g.observed.selection
	if b.lease == nil || !g.current() {
		return nil, nil, errDeliveryLayout
	}
	_, li, err := reviewedManualGitRead(b.roots[2], reviewedManualGitLockName, 0)
	if err != nil || !reviewedManualGitSame(li, b.observed.entries[4]) {
		return nil, nil, errDeliveryLayout
	}
	main, mi, err := reviewedManualGitRead(b.roots[3], "SKILL.md", s.Main.Bytes)
	if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(main)) != s.Main.SkillSHA256 {
		return nil, nil, errDeliveryLayout
	}
	ref, ri, err := reviewedManualGitRead(g.ref, filepath.Base(s.ReferencePath), s.ReferenceBytes)
	if err != nil || fmt.Sprintf("sha256:%x", sha256.Sum256(ref)) != s.ReferenceSHA256 {
		return nil, nil, errDeliveryLayout
	}
	ml, me := b.roots[3].Lstat("SKILL.md")
	rl, re := g.ref.Lstat(filepath.Base(s.ReferencePath))
	ll, le := b.roots[2].Lstat(reviewedManualGitLockName)
	if me != nil || re != nil || le != nil || !reviewedManualGitFileSafe(ml) || !reviewedManualGitFileSafe(rl) ||
		!reviewedManualGitFileSafe(ll) || !reviewedManualGitSame(li, ll) ||
		!reviewedManualGitSame(mi, ml) || !reviewedManualGitSame(ri, rl) || !g.current() {
		return nil, nil, errDeliveryLayout
	}
	return mi, ri, nil
}

func (g *reviewedManualReferenceGitGuard) verify() error {
	mi, ri, err := g.read()
	if err != nil || !reviewedManualGitSame(mi, g.observed.main.entries[5]) || !reviewedManualGitSame(ri, g.observed.refFile) {
		return errDeliveryLayout
	}
	return nil
}

func (g *reviewedManualReferenceGitGuard) close() error {
	if g.ref != nil {
		if err := g.ref.Close(); err != nil {
			_ = g.base.close()
			return err
		}
	}
	return g.base.close()
}

func openReviewedManualReferenceGitGuard(path string, root *os.Root, s ReviewedManualReferenceGitSelection) (*reviewedManualReferenceGitGuard, error) {
	if !s.valid() {
		return nil, errDeliveryLayout
	}
	digest, err := canonicaljson.Fingerprint("yifold.git.reviewed-manual-reference-skill.v1", s)
	if err != nil {
		return nil, errDeliveryLayout
	}
	b := &reviewedManualGitGuard{path: path, observed: ReviewedManualGitObservation{selection: s.Main}}
	b.roots[0] = root
	g := &reviewedManualReferenceGitGuard{base: b, observed: ReviewedManualReferenceGitObservation{selection: s}, digest: digest}
	success := false
	defer func() {
		if !success {
			_ = g.close()
		}
	}()
	info, err := root.Stat(".")
	if err != nil || !reviewedManualGitDir(info, false) {
		return nil, errDeliveryLayout
	}
	b.observed.entries[0] = info
	if !b.workspaceCurrent() {
		return nil, errDeliveryLayout
	}
	for i, name := range []string{".agent", "skills", s.Main.Name} {
		p := b.roots[i]
		info, err := p.Lstat(name)
		if err != nil || !reviewedManualGitDir(info, i == 2) || !reviewedManualGitManagedDirSafe(info) {
			return nil, errDeliveryLayout
		}
		child, err := p.OpenRoot(name)
		if err != nil {
			return nil, errDeliveryLayout
		}
		b.roots[i+1], b.observed.entries[i+1] = child, info
		if !b.childCurrent(i+1, name) {
			return nil, errDeliveryLayout
		}
	}
	info, err = b.roots[3].Lstat("references")
	if err != nil || !reviewedManualGitDir(info, false) || !reviewedManualGitManagedDirSafe(info) {
		return nil, errDeliveryLayout
	}
	g.ref, err = b.roots[3].OpenRoot("references")
	if err != nil {
		return nil, errDeliveryLayout
	}
	g.observed.refDir = info
	if !g.current() {
		return nil, errDeliveryLayout
	}
	_, li, err := reviewedManualGitRead(b.roots[2], reviewedManualGitLockName, 0)
	if err != nil {
		return nil, errDeliveryLayout
	}
	b.observed.entries[4] = li
	b.lease, err = lock.AcquireExistingPinned(filepath.Join(path, ".agent", "skills", reviewedManualGitLockName), li)
	if err != nil {
		return nil, errDeliveryLayout
	}
	mi, ri, err := g.read()
	if err != nil {
		return nil, err
	}
	b.observed.entries[5] = mi
	g.observed.main = b.observed
	g.observed.refFile = ri
	if g.verify() != nil {
		return nil, errDeliveryLayout
	}
	success = true
	return g, nil
}

// CheckGitDeliveryWithReviewedManualReferenceSkill has its own explicit two-file
// layout. The original single-file and companion guards remain unchanged.
func (workspace Workspace) CheckGitDeliveryWithReviewedManualReferenceSkill(ctx context.Context, head string, s ReviewedManualReferenceGitSelection) (result LocalGitDelivery, observation ReviewedManualReferenceGitObservation, err error) {
	if ctx == nil || !reviewedManualGitPlatformAvailable() || !workspace.observation || !s.valid() {
		return result, observation, errDeliveryLayout
	}
	if err = ctx.Err(); err != nil {
		return
	}
	root, e := os.OpenRoot(workspace.Root)
	if e != nil {
		return result, observation, errDeliveryLayout
	}
	defer func() {
		if root.Close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualReferenceGitObservation{}, errDeliveryLayout
		}
	}()
	g, e := openReviewedManualReferenceGitGuard(workspace.Root, root, s)
	if e != nil {
		return result, observation, e
	}
	defer func() {
		if g.close() != nil {
			result, observation, err = LocalGitDelivery{}, ReviewedManualReferenceGitObservation{}, errDeliveryLayout
		}
	}()
	result, err = workspace.checkGitDelivery(ctx, root, head, g)
	if err != nil {
		return LocalGitDelivery{}, ReviewedManualReferenceGitObservation{}, err
	}
	if err = ctx.Err(); err != nil {
		return LocalGitDelivery{}, ReviewedManualReferenceGitObservation{}, err
	}
	return result, g.observed, nil
}
