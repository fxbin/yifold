package skills

import (
	"github.com/fxbin/yifold/internal/contract"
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

func TestReviewedReferenceSkillDescriptorDigestMatchesOriginal(t *testing.T) {
	const main = "---\nname: fixture\ndescription: fixture reference\ndisable-model-invocation: true\nuser-invocable: true\n---\nread reference\n"
	const ref = "ordinary reference\n"
	a := contract.SkillResource{Path: "SKILL.md", SHA256: skillDigest([]byte(main)), Bytes: int64(len(main))}
	b := contract.SkillResource{Path: "references/guide.md", SHA256: skillDigest([]byte(ref)), Bytes: int64(len(ref))}
	orig, e := ReviewedReferenceSkillPackageDigest("fixture", main, b.Path, ref)
	got, e2 := ReviewedReferenceSkillDescriptorDigest("fixture", a, b)
	if e != nil || e2 != nil || got != orig {
		t.Fatal("identity drift", e, e2)
	}
	for _, bad := range []contract.SkillResource{{Path: "references/../guide.md", SHA256: b.SHA256, Bytes: b.Bytes}, {Path: b.Path, SHA256: "invalid", Bytes: b.Bytes}, {Path: b.Path, SHA256: b.SHA256, Bytes: 0}, {Path: b.Path, SHA256: b.SHA256, Bytes: SkillMaxInstructionsBytes + 1}} {
		if d, e := ReviewedReferenceSkillDescriptorDigest("fixture", a, bad); e == nil || d != "" {
			t.Fatal("unsafe descriptor")
		}
	}
	if d, e := ReviewedReferenceSkillDescriptorDigest("fixture", b, a); e == nil || d != "" {
		t.Fatal("reversed shape")
	}
}
