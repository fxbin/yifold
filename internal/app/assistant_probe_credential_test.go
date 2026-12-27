package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAssistantProbeCredentialPinnedFixture(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	key := "YIFOLD_PROBE_FIXTURE_REFERENCE"
	t.Setenv(key, "")
	dir := filepath.Join(home, ".yifold")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "keys.env")
	if v, e := assistantProbeCredential(key); e != nil || v != "" {
		t.Fatal("missing synthetic file", e)
	}
	if e := os.WriteFile(path, []byte(key+"=fixture-key\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if v, e := assistantProbeCredential(key); e != nil || v != "fixture-key" {
		t.Fatal("synthetic slot not resolved", e)
	}
	t.Setenv(key, "fixture-env")
	if v, e := assistantProbeCredential(key); e != nil || v != "fixture-env" {
		t.Fatal("env priority changed", e)
	}
	t.Setenv(key, "")
	root, e := os.OpenRoot(dir)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	expected, e := root.Lstat("keys.env")
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte(key+"=foreign-key\n"), 0600); e != nil {
		t.Fatal(e)
	}
	if v, e := readAssistantProbeCredential(root, "keys.env", expected); e == nil || v != nil {
		t.Fatal("replacement read")
	}
	if e = os.Remove(path); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(path+".old", path); e != nil {
		t.Skip("symlink unavailable")
	}
	if _, e = assistantProbeCredential(key); e == nil {
		t.Fatal("symlink accepted")
	}
}
