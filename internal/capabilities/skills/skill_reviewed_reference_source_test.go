package skills

import (
	"strings"
	"testing"
)

func TestReviewedReferenceSkillPackageDigestStrict(t *testing.T) {
	const main = "---\nname: fixture\ndescription: fixture reference\ndisable-model-invocation: true\nuser-invocable: true\n---\nread reference\n"
	const ref = "ordinary reference\n"
	base, e := ReviewedReferenceSkillPackageDigest("fixture", main, "references/guide.md", ref)
	if e != nil || base == "" {
		t.Fatal(e)
	}
	for _, x := range []struct{ main, path, ref string }{
		{main, "references/../x.md", ref}, {main, "references/UPPER.md", ref}, {main, "references/nested/x.md", ref}, {main, "references/a.sh", ref}, {main, "references/a.md", ""}, {main, "references/a.md", strings.Repeat("x", SkillMaxInstructionsBytes+1)}, {main, "references/a.md", "bad\u202e"}, {main, "references/a.md", "bad\x00"}, {strings.Replace(main, "disable-model-invocation: true", "disable-model-invocation: false", 1), "references/a.md", ref}, {strings.Replace(main, "user-invocable: true", "user-invocable: false", 1), "references/a.md", ref},
	} {
		if d, e := ReviewedReferenceSkillPackageDigest("fixture", x.main, x.path, x.ref); e == nil || d != "" {
			t.Fatal("invalid reference accepted")
		}
	}
	if changed, e := ReviewedReferenceSkillPackageDigest("fixture", main, "references/guide.md", ref+"changed"); e != nil || changed == base {
		t.Fatal("content not bound", e)
	}
}
