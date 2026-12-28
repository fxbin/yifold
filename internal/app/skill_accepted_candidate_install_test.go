//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestAcceptedCandidateReviewFileExact(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "review.json")
	digest := "sha256:" + strings.Repeat("a", 64)
	// Syntax/typed-reader fixture only; real source authority is re-proved by the install API.
	proof := WorkspaceSkillCandidateSourceReview{WorkspaceSkillCandidateInstallSelection: WorkspaceSkillCandidateInstallSelection{WorkspaceHash: digest, Name: "fixture-skill", PackageDigest: digest, PackageFiles: 1, PackageBytes: 32}, ReviewOnly: true, CheckIDs: []string{"\uFFFD"}}
	raw, e := json.Marshal(proof)
	if e != nil {
		t.Fatal(e)
	}
	write := func(b []byte) {
		t.Helper()
		if e := os.WriteFile(path, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	write(raw)
	observed, e := ReadAcceptedCandidateReviewFile(path)
	if e != nil || observed.PackageDigest != proof.PackageDigest || !observed.ReviewOnly {
		t.Fatal("exact typed syntax failed", e)
	}
	for _, mut := range [][]byte{
		bytes.Replace(raw, []byte("\"review_only\""), []byte("\"ReviewOnly\""), 1),
		bytes.Replace(raw, []byte("\"review_only\":true"), []byte("\"review_only\":true,\"review_only\":true"), 1),
		bytes.Replace(raw, []byte("�"), []byte{0xff}, 1),
		append(append([]byte{}, raw...), []byte(" {}")...),
	} {
		if bytes.Equal(mut, raw) {
			t.Fatal("test mutation did not alter raw")
		}
		write(mut)
		if _, e = ReadAcceptedCandidateReviewFile(path); e == nil {
			t.Fatal("invalid exact review syntax accepted")
		}
	}
	write(append(append([]byte{}, raw...), bytes.Repeat([]byte(" "), acceptedCandidateReviewMaxBytes)...))
	if _, e = ReadAcceptedCandidateReviewFile(path); e == nil {
		t.Fatal("oversized review accepted")
	}
	write(raw)
	pipe := filepath.Join(dir, "review.fifo")
	if e = syscall.Mkfifo(pipe, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadAcceptedCandidateReviewFile(pipe); e == nil {
		t.Fatal("FIFO review accepted")
	}
	alias := filepath.Join(dir, "alias.json")
	if e = os.Symlink(path, alias); e != nil {
		t.Fatal(e)
	}
	if _, e = ReadAcceptedCandidateReviewFile(alias); e == nil {
		t.Fatal("symlink review accepted")
	}
}

// A source witness can become stale after staging; both callback samples must
// hold the same actual publication lock and refusal must leave no adopted package.
func TestAcceptedCandidateSourceGuardAtPublication(t *testing.T) {
	f := newReviewedSkillAppFixture(t)
	ctx := context.Background()
	source := filepath.Join(f.workspace, "candidate-skill", f.review.Name)
	if err := os.MkdirAll(source, 0700); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(f.source, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(source, "SKILL.md"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	r, err := f.svc.ReviewWorkspaceSkillCandidate(ctx, f.workspace, f.cfg, f.review.Name)
	if err != nil {
		t.Fatal(err)
	}
	want := WorkspaceSkillCandidateInstallSelection{WorkspaceHash: r.WorkspaceHash, Name: r.Name, PackageDigest: r.PackageDigest, PackageFiles: r.PackageFiles, PackageBytes: r.PackageBytes}
	lockPath := filepath.Join(f.workspace, ".agent", "skills", ".yifold-skills.lock")
	target := filepath.Join(f.workspace, ".agent", "skills", r.Name)
	stale := errors.New("synthetic original proof changed before publication")
	calls := 0
	got, err := f.svc.installWorkspaceSkillCandidateDisabledChecked(ctx, f.workspace, f.cfg, want, func() error {
		calls++
		info, e := os.Lstat(lockPath)
		if e != nil {
			t.Fatal(e)
		}
		if again, e := lock.AcquireExistingPinned(lockPath, info); e == nil {
			_ = again.Release()
			t.Fatal("source guard ran without original publication lock")
		}
		if calls == 2 {
			return stale
		}
		return nil
	})
	if calls != 2 || !errors.Is(err, stale) || got != (WorkspaceSkillCandidateInstallSelection{}) {
		t.Fatal("final source witness refusal missed", calls, err)
	}
	if _, err = os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("refused source witness published", err)
	}
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil || len(entries) != 1 || entries[0].Name() != ".yifold-skills.lock" {
		t.Fatal("unexpected partial stage", entries, err)
	}
	info, err := os.Lstat(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	lease, err := lock.AcquireExistingPinned(lockPath, info)
	if err != nil {
		t.Fatal("publication lock did not release", err)
	}
	if err = lease.Release(); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(filepath.Join(source, "SKILL.md"))
	if err != nil || !bytes.Equal(raw, original) || f.calls != 0 {
		t.Fatal("source guard mutated fixture or invoked provider", err)
	}
}
