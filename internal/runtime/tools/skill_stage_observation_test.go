//go:build darwin || linux

package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func TestSkillStageObservationLiteralNoFollow(t *testing.T) {
	ws, path, parent := skillStageFixture(t)
	body := []byte("same fixture")
	ref := contract.SkillResourceStageSelector{Name: "fixture", SourceDigest: sha256Reference([]byte("source")), SkillSHA256: sha256Reference([]byte("main")), Path: "scripts/normalize.awk", SHA256: sha256Reference(body), Bytes: int64(len(body))}
	raw, _ := json.Marshal(skillStagePatchArgs{Path: path, Mode: contract.SkillResourceStageMode, ExpectedSHA256: "absent", Resource: ref})
	target := filepath.Join(parent, "normalize.awk")
	observe := func(want string) {
		t.Helper()
		if got := ObserveSkillStageTarget(t.Context(), ws, raw); got != want {
			t.Fatalf("observation %s want %s", got, want)
		}
	}
	observe("absent")
	if e := os.WriteFile(target, body, 0600); e != nil {
		t.Fatal(e)
	}
	observe("matching_bytes")
	if e := os.Chmod(target, 0700); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(target); e != nil {
		t.Fatal(e)
	}
	alias := filepath.Join(parent, "NORMALIZE.AWK")
	if e := os.WriteFile(alias, body, 0600); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(alias); e != nil {
		t.Fatal(e)
	}
	other := filepath.Join(ws.Root, "other")
	if e := os.WriteFile(other, body, 0600); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(other, target); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(target); e != nil {
		t.Fatal(e)
	}
	if e := os.Link(other, target); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(target); e != nil {
		t.Fatal(e)
	}
	if e := syscall.Mkfifo(target, 0600); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
	if e := os.Remove(target); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(target, []byte(strings.Repeat("x", len(body))), 0600); e != nil {
		t.Fatal(e)
	}
	observe("different")
	if e := os.Remove(target); e != nil {
		t.Fatal(e)
	}
	moved := parent + "-moved"
	if e := os.Rename(parent, moved); e != nil {
		t.Fatal(e)
	}
	if e := os.Symlink(moved, parent); e != nil {
		t.Fatal(e)
	}
	observe("unconfirmed")
}
