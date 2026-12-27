package skills

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const (
	reviewedDigestFixtureName     = "portable-example"
	reviewedDigestFixtureRaw      = "---\nname: portable-example\ndescription: Synthetic fixture\ndisable-model-invocation: true\nuser-invocable: true\n---\ncanonical sample\n"
	reviewedDigestFixtureExpected = "sha256:ce8d7c645ddc3bde9e13fe411b109ac609e727ff3a588363c29f5037f595d1ab"
)

// 完整扫描的既有 v1 摘要必须保持原值，包括非首资源及执行位。
func TestReviewedSkillFingerprintLegacyGolden(t *testing.T) {
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(workspace, "candidate-skill", reviewedDigestFixtureName)
	path := filepath.Join(source, "SKILL.md")
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.MkdirAll(source, 0700))
	must(os.WriteFile(path, []byte(reviewedDigestFixtureRaw), 0600))
	info, err := os.Lstat(workspace)
	must(err)
	want := func(digest string, files int, size int64) {
		t.Helper()
		report, err := ReviewWorkspaceSkillCandidate(workspace, info, reviewedDigestFixtureName, testPackageView)
		legacy, oldErr := ReviewSkillSource(source, testPackageView)
		if err != nil || oldErr != nil || report != legacy || report.Name != reviewedDigestFixtureName ||
			report.PackageDigest != digest || report.PackageFiles != files || report.PackageBytes != size {
			t.Fatalf("v1 digest changed: got=%+v want=%s/%d/%d old=%+v err=%v oldErr=%v", report, digest, files, size, legacy, err, oldErr)
		}
		t.Logf("actual v1 package %s files=%d bytes=%d", digest, files, size)
	}
	want(reviewedDigestFixtureExpected, 1, 131)
	raw, err := os.ReadFile(path)
	must(err)
	rawSHA := fmt.Sprintf("sha256:%x", sha256.Sum256(raw))
	reconstructed, err := ReviewedSingleFileSkillPackageDigest(reviewedDigestFixtureName, rawSHA, int64(len(raw)))
	must(err)
	if reconstructed != reviewedDigestFixtureExpected {
		t.Fatal("pure reconstruction changed the old single-file digest", reconstructed)
	}
	must(os.WriteFile(filepath.Join(source, "resource.txt"), []byte("alpha\n"), 0600))
	want("sha256:9c7bdfd32371a9bad6b0e5a8a895113f005e1857aa7da73ea9eb27f503011794", 2, 137)
	must(os.Remove(filepath.Join(source, "resource.txt")))
	if runtime.GOOS != "windows" {
		must(os.Chmod(path, 0700))
		want("sha256:c86f31760ad4efddc93cd4b34f737e1b4566e7377cd3f3b3104444efa069b408", 1, 131)
		must(os.Chmod(path, 0600))
	}
	changed := []byte(strings.Replace(string(raw), "canonical sample", "canonical sAmple", 1))
	if len(changed) != len(raw) || string(changed) == string(raw) {
		t.Fatal("invalid same-size fixture")
	}
	must(os.WriteFile(path, changed, 0600))
	changedDigest, err := ReviewedSingleFileSkillPackageDigest(reviewedDigestFixtureName,
		fmt.Sprintf("sha256:%x", sha256.Sum256(changed)), int64(len(changed)))
	must(err)
	if changedDigest == reconstructed {
		t.Fatal("same-size byte change retained old digest")
	}
	want(changedDigest, 1, 131)
}

func TestReviewedSingleFileSkillPackageDigestRejectsUntrustedShape(t *testing.T) {
	rawSHA := fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(reviewedDigestFixtureRaw)))
	for _, tc := range []struct {
		name, hash string
		size       int64
	}{
		{"", rawSHA, 131},
		{"../portable-example", rawSHA, 131},
		{"uppercase-Name", rawSHA, 131},
		{"portable--example", rawSHA, 131},
		{"portable-example\n", rawSHA, 131},
		{strings.Repeat("a", 65), rawSHA, 131},
		{"con", rawSHA, 131},
		{"lpt1", rawSHA, 131},
		{"sk-" + strings.Repeat("a", 32), rawSHA, 131},
		{reviewedDigestFixtureName, "", 131},
		{reviewedDigestFixtureName, strings.TrimPrefix(rawSHA, "sha256:"), 131},
		{reviewedDigestFixtureName, strings.ToUpper(rawSHA), 131},
		{reviewedDigestFixtureName, rawSHA + "\n", 131},
		{reviewedDigestFixtureName, "sha256:" + strings.Repeat("a", 63), 131},
		{reviewedDigestFixtureName, "sha256:" + strings.Repeat("0", 64), 131},
		{reviewedDigestFixtureName, rawSHA, -1},
		{reviewedDigestFixtureName, rawSHA, 0},
		{reviewedDigestFixtureName, rawSHA, SkillMaxInstructionsBytes + 1},
	} {
		if got, err := ReviewedSingleFileSkillPackageDigest(tc.name, tc.hash, tc.size); err == nil || got != "" {
			t.Fatal("invalid reconstruction shape returned a digest")
		}
	}
	// 纯函数不声称这些输入实际对应可解析的技能；只负责身份编码。
	for _, size := range []int64{1, SkillMaxInstructionsBytes} {
		if got, err := ReviewedSingleFileSkillPackageDigest(reviewedDigestFixtureName, rawSHA, size); err != nil || got == "" {
			t.Fatal("valid bounded shape rejected", err)
		}
	}
	other, err := ReviewedSingleFileSkillPackageDigest("other-example", rawSHA, 131)
	if err != nil || other == reviewedDigestFixtureExpected {
		t.Fatal("package name was not bound", err)
	}
}
