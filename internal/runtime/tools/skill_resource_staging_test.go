package tools

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func skillStageFixture(t *testing.T) (Workspace, string, string) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("literal root publication supported only on Darwin/Linux")
	}
	ws, err := NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	parent := filepath.Join(ws.Root, "skill-material", "fixture", "scripts")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	return ws, "skill-material/fixture/scripts/normalize.awk", parent
}

func TestSkillResourceStageNoReplacement(t *testing.T) {
	for _, arm := range []string{"already-arrived", "arrived-after-plan", "arrived-at-publication"} {
		t.Run(arm, func(t *testing.T) {
			ws, path, parent := skillStageFixture(t)
			dst := filepath.Join(parent, "normalize.awk")
			original := []byte("operator original")
			raw := []byte("reviewed resource")
			arrive := func() {
				if err := os.WriteFile(dst, original, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if arm == "already-arrived" {
				arrive()
			}
			target, err := openSkillStageTarget(ws, path)
			if arm == "already-arrived" {
				if target != nil || !errors.Is(err, errSkillStageTarget) {
					t.Fatal("existing destination accepted")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				defer target.close()
				if arm == "arrived-after-plan" {
					arrive()
				}
				// At actual publication, insert a different regular file then
				// call the real rooted link. Its exclusivity is the test oracle.
				if arm == "arrived-at-publication" {
					err = target.publish(context.Background(), raw, sha256Reference(raw), skillStagePublishOps{
						link: func(root *os.Root, from, to string) error {
							arrive()
							return root.Link(from, to)
						},
						sync: syncSkillStageDir,
					})
				} else {
					err = target.publishSkillResource(context.Background(), raw, sha256Reference(raw))
				}
				if !errors.Is(err, errSkillStageTarget) {
					t.Fatalf("wrong known no-write classification: %v", err)
				}
			}
			final, readErr := os.ReadFile(dst)
			entries, dirErr := os.ReadDir(parent)
			if readErr != nil || string(final) != string(original) || dirErr != nil || len(entries) != 1 {
				t.Fatal("original destination replaced or temporary residue")
			}
		})
	}
}

func TestSkillResourceStagePhysicalPublication(t *testing.T) {
	ws, path, parent := skillStageFixture(t)
	dst := filepath.Join(parent, "normalize.awk")
	raw := []byte("{ print $0 }\r\n# exact trailing space \n")
	target, err := openSkillStageTarget(ws, path)
	if err != nil {
		t.Fatal(err)
	}
	defer target.close()
	if err := target.publishSkillResource(context.Background(), raw, sha256Reference([]byte("wrong"))); !errors.Is(err, errSkillStageTarget) {
		t.Fatal("wrong digest accepted", err)
	}
	for _, invalid := range [][]byte{[]byte("DB_PASSWORD=fixture-value"), {0, 1, 2}, []byte("private\u202e")} {
		if err := target.publishSkillResource(context.Background(), invalid, sha256Reference(invalid)); !errors.Is(err, errSkillStageTarget) {
			t.Fatal("unsafe text passed physical publication", err)
		}
	}

	if _, err := os.Lstat(dst); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("wrong digest left destination")
	}
	if err := target.publishSkillResource(context.Background(), raw, sha256Reference(raw)); err != nil {
		t.Fatal(err)
	}
	actual, err := os.ReadFile(dst)
	info, statErr := os.Lstat(dst)
	entries, dirErr := os.ReadDir(parent)
	if err != nil || string(actual) != string(raw) || statErr != nil || info.Mode().Perm() != 0600 || !info.Mode().IsRegular() ||
		dirErr != nil || len(entries) != 1 {
		t.Fatal("literal bytes, nonexec or cleanup failed")
	}
	if err := target.publishSkillResource(context.Background(), raw, sha256Reference(raw)); !errors.Is(err, errSkillStageTarget) {
		t.Fatal("same bytes permitted retry")
	}
}

func TestSkillResourceStagePhysicalParentReplacement(t *testing.T) {
	ws, path, parent := skillStageFixture(t)
	target, err := openSkillStageTarget(ws, path)
	if err != nil {
		t.Fatal(err)
	}
	defer target.close()
	moved := parent + "-original"
	if err := os.Rename(parent, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(parent, 0700); err != nil {
		t.Fatal(err)
	}
	raw := []byte("exact")
	if err := target.publishSkillResource(context.Background(), raw, sha256Reference(raw)); !errors.Is(err, errSkillStageTarget) {
		t.Fatal("replacement parent accepted", err)
	}
	for _, p := range []string{parent, moved} {
		if entries, err := os.ReadDir(p); err != nil || len(entries) != 0 {
			t.Fatal("either parent mutated")
		}
	}
	if err := os.Remove(parent); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, parent); err != nil {
		t.Fatal(err)
	}
	if target, err := openSkillStageTarget(ws, path); target != nil || !errors.Is(err, errSkillStageTarget) {
		t.Fatal("symlink accepted")
	}
}

func TestSkillResourceStageUncertainPublication(t *testing.T) {
	for _, arm := range []string{"post-link-error", "post-publication-sync-error"} {
		t.Run(arm, func(t *testing.T) {
			ws, path, parent := skillStageFixture(t)
			target, err := openSkillStageTarget(ws, path)
			if err != nil {
				t.Fatal(err)
			}
			defer target.close()
			raw := []byte("one exact resource")
			err = target.publish(context.Background(), raw, sha256Reference(raw), skillStagePublishOps{
				link: func(root *os.Root, from, to string) error {
					if err := root.Link(from, to); err != nil {
						t.Fatal(err)
					}
					if arm == "post-link-error" {
						return errors.New("synthetic lost link acknowledgement")
					}
					return nil
				},
				sync: func(root *os.Root) error {
					if err := syncSkillStageDir(root); err != nil {
						t.Fatal(err)
					}
					if arm == "post-publication-sync-error" {
						return errors.New("synthetic lost directory sync acknowledgement")
					}
					return nil
				},
			})
			if !errors.Is(err, errSkillStageUnconfirmed) || errors.Is(err, errSkillStageTarget) {
				t.Fatal("actual publication misclassified as known no-effect failure", err)
			}
			final, readErr := os.ReadFile(filepath.Join(parent, "normalize.awk"))
			entries, dirErr := os.ReadDir(parent)
			if readErr != nil || string(final) != string(raw) || dirErr != nil || len(entries) != 1 {
				t.Fatal("actual published fixture lost")
			}
			if err := target.publishSkillResource(context.Background(), raw, sha256Reference(raw)); !errors.Is(err, errSkillStageTarget) {
				t.Fatal("same resource retried")
			}
		})
	}
}

func TestSkillResourceStageRejectsOutOfScopePath(t *testing.T) {
	ws, path, parent := skillStageFixture(t)
	for _, p := range []string{"outside.awk", "../../outside", "/tmp/outside", "skill-material/fixture/missing/normalize.awk", "skill-material/fixture/scripts/../normalize.awk", "skill-material/fixture/scripts/.env", "Skill-material/fixture/scripts/normalize.awk", "skill-material/fixture/SCRIPTS/normalize.awk"} {
		if target, err := openSkillStageTarget(ws, p); target != nil || !errors.Is(err, errSkillStageTarget) {
			if target != nil {
				target.close()
			}
			t.Fatal("invalid literal target accepted", p)
		}
	}
	blocked, err := NewWorkspace(ws.Root, []string{"skill-material/fixture"}, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if target, err := openSkillStageTarget(blocked, path); target != nil || !errors.Is(err, errSkillStageTarget) {
		t.Fatal("ignored target accepted")
	}
	if entries, err := os.ReadDir(parent); err != nil || len(entries) != 0 {
		t.Fatal("read-only plan changed staging target")
	}
}
