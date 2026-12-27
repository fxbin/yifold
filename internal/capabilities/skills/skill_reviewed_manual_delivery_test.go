package skills

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReviewedManualInstalledForDelivery(t *testing.T) {
	store, original, path := manualReviewedFixture(t, reviewedManualFlags, "Checked instructions.")
	payload := filepath.Join(path, "SKILL.md")
	raw, err := os.ReadFile(payload)
	if err != nil {
		t.Fatal(err)
	}
	check := func(enabled bool) {
		t.Helper()
		report, sha, err := store.ReadReviewedManualInstalledForDelivery(original.Name, enabled)
		if err != nil || report != original || sha != skillDigest(raw) {
			t.Fatal("original exact managed companion mismatch", err)
		}
		if got, sha, err := store.ReadReviewedManualInstalledForDelivery(original.Name, !enabled); err == nil || got != (ReviewedSkillPackage{}) || sha != "" {
			t.Fatal("wrong observed enabled state accepted")
		}
	}
	check(false)
	originalMarker, err := os.Lstat(filepath.Join(path, skillDisabledFile))
	if err != nil || originalMarker.Size() != 0 {
		t.Fatal("original marker", err)
	}
	if _, _, err := store.ReadReviewedManualInstalled(original.Name); err == nil {
		t.Fatal("disabled companion acquired ordinary enabled loader")
	}
	if _, err := store.EnableReviewedInstalled(original.Name, original.PackageDigest, reviewedCheckName); err != nil {
		t.Fatal(err)
	}
	check(true)
	if _, _, err := store.ReadReviewedManualInstalled(original.Name); err != nil {
		t.Fatal("old selected enabled loader changed", err)
	}
	if _, err := store.DisableReviewedInstalled(original.Name, original.PackageDigest, reviewedCheckName); err != nil {
		t.Fatal(err)
	}
	check(false)
	after, err := os.ReadFile(payload)
	if err != nil || string(after) != string(raw) {
		t.Fatal("companion read changed package", err)
	}
}

func TestReviewedManualInstalledForDeliveryRejectsUnsupported(t *testing.T) {
	for _, tc := range []struct {
		name, flags string
		change      func(path string) error
	}{
		{"not-manual", "user-invocable: true\n", nil},
		{"implicit-invocable", "disable-model-invocation: true\n", nil},
		{"extra-resource", reviewedManualFlags, func(p string) error { return os.WriteFile(filepath.Join(p, "extra.txt"), []byte("untouched"), 0600) }},
		{"extra-directory", reviewedManualFlags, func(p string) error { return os.Mkdir(filepath.Join(p, "extra"), 0700) }},
		{"executable", reviewedManualFlags, func(p string) error { return os.Chmod(filepath.Join(p, "SKILL.md"), 0700) }},
		{"marker-not-empty", reviewedManualFlags, func(p string) error { return os.WriteFile(filepath.Join(p, skillDisabledFile), []byte("bad"), 0600) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store, report, path := manualReviewedFixture(t, tc.flags, "Checked instructions.")
			if tc.change != nil {
				if err := tc.change(path); err != nil {
					t.Fatal(err)
				}
			}
			if got, sha, err := store.ReadReviewedManualInstalledForDelivery(report.Name, false); err == nil || got != (ReviewedSkillPackage{}) || sha != "" {
				t.Fatal("unsupported companion accepted")
			}
		})
	}
}
