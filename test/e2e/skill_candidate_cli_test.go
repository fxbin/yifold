//go:build e2e && (darwin || linux)

// 复用独立真实已验收作者Task；只有原既有替身在此前生成数据。
// 本文件调用实际 headless CLI 核对历史证明，不启动任何模型或任务。
package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func reviewFormalLearningCandidateCLI(t *testing.T, binary, workspace, state, home string, cfg config.Config, accepted app.TaskView, approvedRaw string, variant ...*formalLearningVariant) (app.WorkspaceSkillCandidateReview, app.WorkspaceSkillCandidateSourceReview) {
	t.Helper()
	spec := chooseFormalLearningVariant(variant)
	cli := func(want int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"skills"}, args...)...)
		cmd.Dir = workspace
		// 明确独立HOME；模型密钥、代理和用户环境不进入这次只读证明核对。
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		got := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("candidate CLI did not exit", err)
			}
			got = exit.ExitCode()
		}
		if got != want || want != 0 && len(out) != 0 || want == 0 && stderr.Len() != 0 {
			t.Fatalf("candidate CLI %s exit=%d want=%d stderr=%q", args[0], got, want, stderr.String())
		}
		for _, private := range []string{workspace, home, state, approvedRaw, "e2e-task-fixture"} {
			if strings.Contains(string(out), private) || strings.Contains(stderr.String(), private) {
				t.Fatal("candidate CLI leaked local path/body or credential")
			}
		}
		return out
	}
	// 独立读出原文件与链事实，不能从 CLI 返回反向创造验收。
	original := filepath.Join(workspace, spec.Relative())
	raw, err := os.ReadFile(original)
	if err != nil || string(raw) != approvedRaw {
		t.Fatal("original author artifact unavailable", err)
	}
	svc := app.Service{}
	expected, err := svc.ReviewWorkspaceSkillCandidate(t.Context(), workspace, cfg, spec.Name)
	if err != nil || !expected.ReviewOnly || expected.PackageFiles != 1 || expected.PackageBytes != int64(len(raw)) {
		t.Fatal("actual author candidate unavailable", err)
	}
	var observed app.WorkspaceSkillCandidateReview
	var fields map[string]json.RawMessage
	read := cli(0, "review-candidate", spec.Name, "--workspace", workspace, "--json")
	if json.Unmarshal(read, &observed) != nil || json.Unmarshal(read, &fields) != nil || len(fields) != 6 || !reflect.DeepEqual(observed, expected) || bytes.Count(read, []byte("\n")) != 1 {
		t.Fatal("headless exact candidate identity did not match actual accepted package")
	}
	q := app.WorkspaceSkillCandidateSourceQuery{WorkspaceSkillCandidateInstallSelection: app.WorkspaceSkillCandidateInstallSelection{
		WorkspaceHash: expected.WorkspaceHash, Name: expected.Name, PackageDigest: expected.PackageDigest, PackageFiles: expected.PackageFiles, PackageBytes: expected.PackageBytes},
		SourceTaskID: accepted.ID, SourceTaskRevision: accepted.Revision, SourceCriterionID: formalLearningCriterionID}
	authoritative, err := svc.ReviewWorkspaceSkillCandidateSource(t.Context(), app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}, q)
	if err != nil || !authoritative.ReviewOnly || authoritative.SkillSHA256 != goalMemoryRefSHA(raw) || authoritative.Source.TaskID != accepted.ID ||
		authoritative.Source.TaskRevision != accepted.Revision || authoritative.Source.CriterionID != formalLearningCriterionID ||
		authoritative.WorkerRunID != accepted.Workflow.Verification.WorkerRunID || authoritative.ProgramRunID != accepted.Workflow.Verification.ProgramRunID ||
		authoritative.Source.ReviewRunID != string(accepted.Workflow.Verification.ReviewRunID) || !reflect.DeepEqual(authoritative.CheckIDs, []string{formalLearningCriterionID}) {
		t.Fatal("actual independently accepted source proof unavailable", err)
	}
	args := []string{"review-candidate-source", q.Name, "--workspace", workspace, "--state-dir", state,
		"--expect-workspace-hash", q.WorkspaceHash, "--expect-package-digest", q.PackageDigest, "--package-files", strconv.Itoa(q.PackageFiles),
		"--package-bytes", strconv.FormatInt(q.PackageBytes, 10), "--source-task-id", string(q.SourceTaskID),
		"--source-task-revision", strconv.FormatUint(q.SourceTaskRevision, 10), "--source-criterion-id", q.SourceCriterionID, "--json"}
	var proof app.WorkspaceSkillCandidateSourceReview
	fields = nil
	read = cli(0, args...)
	if json.Unmarshal(read, &proof) != nil || json.Unmarshal(read, &fields) != nil || len(fields) != 16 || !reflect.DeepEqual(authoritative, proof) || bytes.Count(read, []byte("\n")) != 1 {
		t.Fatal("actual CLI source proof differs authoritative original facts")
	}
	var sourceFields map[string]json.RawMessage
	if json.Unmarshal(fields["source"], &sourceFields) != nil || len(sourceFields) != 9 {
		t.Fatal("source coordinates not exact")
	}
	for _, change := range [][2]string{
		{"--source-task-id", string(domain.NewID("task"))},
		{"--source-task-revision", strconv.FormatUint(q.SourceTaskRevision+1, 10)},
		{"--source-criterion-id", "not-accepted-criterion"},
		{"--expect-workspace-hash", "sha256:" + strings.Repeat("a", 64)},
		{"--expect-package-digest", "sha256:" + strings.Repeat("b", 64)},
		{"--package-bytes", strconv.FormatInt(q.PackageBytes+1, 10)},
	} {
		bad := append([]string{}, args...)
		for i := range bad {
			if bad[i] == change[0] {
				bad[i+1] = change[1]
				break
			}
		}
		cli(4, bad...)
	}
	if got, err := os.ReadFile(original); err != nil || !bytes.Equal(got, raw) {
		t.Fatal("proof read altered original skill")
	}
	if _, err := os.Lstat(filepath.Join(workspace, ".agent", "skills")); !os.IsNotExist(err) {
		t.Fatal("read-only source proof adopted candidate")
	}
	t.Logf("headless original accepted candidate: workspace/tool facts and exact 16+9 key evidence, 6 wrong-selection denials; package=%s files=%d bytes=%d", proof.PackageDigest, proof.PackageFiles, proof.PackageBytes)
	return observed, proof
}

func disableFormalLearningCandidateCLI(t *testing.T, binary, workspace, home string, r app.WorkspaceSkillCandidateReview, approvedRaw string) {
	t.Helper()
	cli := func(want int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, binary, append([]string{"skills"}, args...)...)
		cmd.Dir = workspace
		cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "XDG_CONFIG_HOME=" + filepath.Join(home, "config"), "XDG_DATA_HOME=" + filepath.Join(home, "data"),
			"XDG_STATE_HOME=" + filepath.Join(home, "state"), "XDG_CACHE_HOME=" + filepath.Join(home, "cache"), "PATH=/usr/bin:/bin", "LC_ALL=C"}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		code := 0
		if err != nil {
			var exit *exec.ExitError
			if !errors.As(err, &exit) {
				t.Fatal("disable CLI failed", err)
			}
			code = exit.ExitCode()
		}
		if code != want || want != 0 && len(out) != 0 || want == 0 && stderr.Len() != 0 {
			t.Fatalf("disable CLI %s exit=%d want=%d stderr=%q", args[0], code, want, stderr.String())
		}
		return out
	}
	target := filepath.Join(workspace, ".agent", "skills", r.Name)
	file := filepath.Join(target, "SKILL.md")
	lock := filepath.Join(filepath.Dir(target), ".yifold-skills.lock")
	stat := func(p string) os.FileInfo {
		t.Helper()
		v, e := os.Lstat(p)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	originalFile, originalLock := stat(file), stat(lock)
	status := func(disabled bool) {
		t.Helper()
		var got struct {
			Disabled      *bool  `json:"disabled"`
			PackageDigest string `json:"package_digest"`
		}
		if e := json.Unmarshal(cli(0, "status-reviewed", r.Name, "--workspace", workspace, "--json"), &got); e != nil || got.Disabled == nil || *got.Disabled != disabled || got.PackageDigest != r.PackageDigest {
			t.Fatal("original cold package state differs", got, e)
		}
	}
	status(false)
	args := []string{"disable-reviewed", r.Name, "--workspace", workspace, "--expect-workspace-hash", r.WorkspaceHash, "--expect-package-digest", r.PackageDigest,
		"--package-files", strconv.Itoa(r.PackageFiles), "--package-bytes", strconv.FormatInt(r.PackageBytes, 10), "--json"}
	var receipt map[string]any
	out := cli(0, args...)
	want := map[string]any{"action": "disable-reviewed", "scope": "workspace", "workspace_hash": r.WorkspaceHash, "name": r.Name,
		"package_digest": r.PackageDigest, "package_files": float64(r.PackageFiles), "package_bytes": float64(r.PackageBytes), "disabled": true, "success": true}
	if json.Unmarshal(out, &receipt) != nil || !reflect.DeepEqual(receipt, want) || strings.Contains(string(out), workspace) || strings.Contains(string(out), approvedRaw) {
		t.Fatal("wrong exact disable receipt")
	}
	status(true)
	cli(4, args...)
	raw, e := os.ReadFile(file)
	if e != nil || string(raw) != approvedRaw || !os.SameFile(originalFile, stat(file)) || !os.SameFile(originalLock, stat(lock)) || stat(filepath.Join(target, ".yifold-disabled")).Size() != 0 {
		t.Fatal("explicit withdrawal changed package or original lock", e)
	}
	t.Log("headless exact disable after independent successful reuse; marker-only, original package unchanged, repeated disable rejects")
}
