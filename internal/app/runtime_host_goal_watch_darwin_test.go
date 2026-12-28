//go:build darwin

package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGoalWatchCredentialMetadataV1(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if !goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("genuine missing original path rejected")
	}
	dir := filepath.Join(root, ".agent")
	if e = os.Mkdir(dir, 0700); e != nil {
		t.Fatal(e)
	}
	if !goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("genuine missing key rejected")
	}
	file := filepath.Join(dir, "keys.env")
	// Intentionally invalid credential syntax: metadata-only guard must never
	// parse or read the contents of this artificial file.
	if e = os.WriteFile(file, []byte("synthetic invalid syntax"), 0600); e != nil {
		t.Fatal(e)
	}
	if !goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("private existing metadata refused")
	}
	if e = os.Chmod(file, 0644); e != nil {
		t.Fatal(e)
	}
	if goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("loose permission")
	}
	if e = os.Chmod(file, 0600); e != nil {
		t.Fatal(e)
	}
	other := filepath.Join(root, "decoy")
	if e = os.Link(file, other); e != nil {
		t.Fatal(e)
	}
	if goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("hardlink alias")
	}
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(other, file); e != nil {
		t.Fatal(e)
	}
	if goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("file alias")
	}
	if e = os.Remove(file); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(dir, dir+"-original"); e != nil {
		t.Fatal(e)
	}
	if e = os.Symlink(dir+"-original", dir); e != nil {
		t.Fatal(e)
	}
	if goalWatchCredentialPathV1(root, ".agent") {
		t.Fatal("directory alias")
	}
}
