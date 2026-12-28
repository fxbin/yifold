//go:build darwin || linux

package tools

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReviewedReferenceGitExactManagedLayout(t *testing.T) {
	for _, parentManaged := range []string{"", ".agent"} {
		t.Run("parent-"+parentManaged, func(t *testing.T) {
			f := newReviewedManualGitFixture(t, parentManaged)
			refdir := filepath.Join(filepath.Dir(f.skill()), "references")
			reviewedManualGitMust(t, os.Mkdir(refdir, 0700))
			ref := filepath.Join(refdir, "guide.md")
			const body = "Exact local read.\n"
			reviewedManualGitWrite(t, ref, body, 0600)
			s := ReviewedManualReferenceGitSelection{Main: f.selection, PackageDigest: "sha256:" + strings.Repeat("a", 64), ReferencePath: "references/guide.md", ReferenceSHA256: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))), ReferenceBytes: int64(len(body))}
			check := func() (LocalGitDelivery, ReviewedManualReferenceGitObservation, error) {
				return f.ws.CheckGitDeliveryWithReviewedManualReferenceSkill(t.Context(), f.head, s)
			}
			deny := func() {
				t.Helper()
				if got, obs, err := check(); err == nil || got.Head != "" || obs.Same(obs) {
					t.Fatal("invalid layout admitted", got, err)
				}
			}
			if parentManaged != "" {
				deny()
				return
			}
			first, obs, err := check()
			if err != nil || first.Projection != "reviewed_manual_reference_skill_v1" || first.Files != 1 || first.ManagedSkillCount != 1 || !obs.Same(obs) {
				t.Fatal(first, err)
			}
			if _, _, err := f.check(); err == nil {
				t.Fatal("single document guard accepted two")
			}
			if again, o, e := check(); e != nil || again != first || !o.Same(obs) {
				t.Fatal("unchanged two-doc candidate not exact", e)
			}
			extra := filepath.Join(refdir, "extra.md")
			reviewedManualGitWrite(t, extra, "extra", 0600)
			deny()
			reviewedManualGitMust(t, os.Remove(extra))
			reviewedManualGitMust(t, os.Chmod(ref, 0700))
			deny()
			reviewedManualGitMust(t, os.Chmod(ref, 0600))
			other := filepath.Join(t.TempDir(), "other")
			reviewedManualGitMust(t, os.Link(ref, other))
			deny()
			reviewedManualGitMust(t, os.Remove(other))
			reviewedManualGitMust(t, os.Remove(ref))
			reviewedManualGitMust(t, os.Symlink(f.skill(), ref))
			deny()
			reviewedManualGitMust(t, os.Remove(ref))
			reviewedManualGitWrite(t, ref, body, 0600)
			if _, o, e := check(); e != nil || o.Same(obs) {
				t.Fatal("new inode should not equal original observation", e)
			}
			git := func(args ...string) string { return reviewedManualGitFixtureRun(t, f.ws.Root, args...) }
			git("add", "-f", "--", ".agent")
			git("commit", "-qm", "tracked sidecar")
			f.head = git("rev-parse", "HEAD")
			deny()
		})
	}
}
