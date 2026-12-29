package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func scopedPreviewFixtureV1(t *testing.T) (*Gate, ScopedPermissionPreviewInputV1, string) {
	t.Helper()
	root := t.TempDir()
	if e := os.Mkdir(filepath.Join(root, "src"), 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "src", "file.txt"), []byte("old"), 0600); e != nil {
		t.Fatal(e)
	}
	w, e := tools.NewWorkspace(root, nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	g, e := New("ask", "ask", []string{"src/protected.txt"}, tools.ApplyPatch{Workspace: w})
	if e != nil {
		t.Fatal(e)
	}
	d := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	now := time.Unix(1700000000, 0).UTC()
	sub := contract.ScopedPermissionSubjectV1{WorkspaceHash: d("1"), TaskID: "task-a", TaskRevision: 1, SessionID: "session-a", RunID: "run-a", Role: "worker", ConfigFingerprint: d("2"), ToolManifestDigest: d("3")}
	p := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: "goal-a", ScopeRevision: 2, ScopeAnchorDigest: d("4"), IssuedAt: now, ExpiresAt: now.Add(time.Hour), Subjects: []contract.ScopedPermissionSubjectV1{sub}, PatchRoots: []contract.ScopedPermissionPatchRootV1{{SubjectRunID: sub.RunID, Path: "src"}}, Budget: contract.ScopedPermissionBudgetV1{MaxActions: 4, MaxPatchBytes: 100, MaxSinglePatchBytes: 50}}
	in := ScopedPermissionPreviewInputV1{Mode: p.Mode, Review: &p, Subject: sub, ScopeKind: p.ScopeKind, ScopeID: p.ScopeID, ScopeRevision: p.ScopeRevision, ScopeAnchorDigest: p.ScopeAnchorDigest, ObservedAt: now, ToolName: "apply_patch", Arguments: json.RawMessage(`{"path":"src/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)}
	return g, in, root
}
func TestScopedPermissionPreviewV1Patch(t *testing.T) {
	g, in, root := scopedPreviewFixtureV1(t)
	for _, mode := range []contract.ScopedPermissionModeV1{contract.ScopedPermissionSmartV1, contract.ScopedPermissionAutonomousV1} {
		in.Mode = mode
		in.Review.Mode = mode
		out, e := g.PreviewScopedPermissionV1(in)
		if e != nil || !out.Eligible || !out.ReviewOnly || out.BaseEffect != Ask || out.PatchBytes != 3 || out.Recommendation != "scoped_candidate" || out.ReviewDigest == "" || out.OperationFingerprint == "" {
			t.Fatalf("eligible patch preview %+v %v", out, e)
		}
	}
	if _, e := os.Lstat(filepath.Join(root, "src/new.txt")); !os.IsNotExist(e) {
		t.Fatal("preview wrote file")
	}
	base, e := g.Decide(in.ToolName, in.Arguments)
	if e != nil || base.Effect != Ask {
		t.Fatal("old Gate changed")
	}
	in.Arguments = json.RawMessage(`{"path":"src/file.txt","mode":"update","expected_sha256":"` + patchHash([]byte("old")) + `","replacements":[{"old":"old","new":"next"}]}`)
	out, e := g.PreviewScopedPermissionV1(in)
	if e != nil || !out.Eligible || out.PatchBytes != 7 {
		t.Fatal(out, e)
	}
	b, e := os.ReadFile(filepath.Join(root, "src/file.txt"))
	if e != nil || string(b) != "old" {
		t.Fatal("preview modified existing file")
	}
}
func TestScopedPermissionPreviewV1FailsClosed(t *testing.T) {
	for name, mut := range map[string]func(*Gate, *ScopedPermissionPreviewInputV1, string){
		"observe": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Mode = contract.ScopedPermissionObserveV1
		}, "review": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Mode = contract.ScopedPermissionReviewModeV1
		}, "legacy default": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.Mode = "" }, "scope missing": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.Review = nil }, "scope stale": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.ScopeRevision++ }, "scope changed": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.ScopeAnchorDigest = in.Subject.WorkspaceHash
		}, "other child": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.Subject.RunID = "run-other" }, "other workspace": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Subject.WorkspaceHash = in.Subject.ConfigFingerprint
		}, "config drift": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Subject.ConfigFingerprint = in.Subject.WorkspaceHash
		}, "manifest drift": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Subject.ToolManifestDigest = in.Subject.WorkspaceHash
		}, "revoked": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.Usage.Revoked = true }, "expired": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.ObservedAt = in.Review.ExpiresAt }, "budget": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Usage.ConsumedActions = in.Review.Budget.MaxActions
		}, "bytes": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { in.Usage.ConsumedPatchBytes = 99 }, "deny ceiling": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { g.WriteMode = Deny },
		"constraint deny": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			g.ToolConstraints = []ToolConstraint{&constraintProbe{proposed: contract.AuthorizationConstraint{Effect: Deny}}}
		},
		"constraint ask": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			g.ToolConstraints = []ToolConstraint{&constraintProbe{proposed: contract.AuthorizationConstraint{Effect: Ask}}}
		}, "old allow": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) { g.WriteMode = Allow }, "protected": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src/protected.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		}, "path prefix": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src2/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		}, "path alias": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src/./new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		}, "case alias": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"SRC/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		}, "no preimage": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src/new.txt","mode":"create","content":"new"}`)
		}, "duplicate key": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src/new.txt","path":"src/file.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		}, "delete": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.Arguments = json.RawMessage(`{"path":"src/file.txt","mode":"delete","expected_sha256":"` + patchHash([]byte("old")) + `"}`)
		}, "unknown tool": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.ToolName = "plugin_unknown"
			in.Arguments = json.RawMessage(`{}`)
		}, "arbitrary argv": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.ToolName = "exec_command"
			in.Arguments = json.RawMessage(`{"argv":["/usr/bin/true"]}`)
		}, "external": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.ToolName = "browser"
			in.Arguments = json.RawMessage(`{"action":"open","url":"https://example.test"}`)
		}, "internal messaging": func(g *Gate, in *ScopedPermissionPreviewInputV1, _ string) {
			in.ToolName = "send_message"
			in.Arguments = json.RawMessage(`{"to_run_id":"run-other","content":"hello"}`)
		},
	} {
		t.Run(name, func(t *testing.T) {
			g, in, root := scopedPreviewFixtureV1(t)
			mut(g, &in, root)
			out, e := g.PreviewScopedPermissionV1(in)
			if e != nil || out.Eligible || !out.ReviewOnly || out.Reason == "" {
				t.Fatalf("risk bypass %+v %v", out, e)
			}
			if _, e = os.Lstat(filepath.Join(root, "src/new.txt")); !os.IsNotExist(e) {
				t.Fatal("preview wrote file")
			}
		})
	}
	t.Run("inside symlink", func(t *testing.T) {
		g, in, root := scopedPreviewFixtureV1(t)
		if e := os.Symlink(filepath.Join(root, "src"), filepath.Join(root, "src/link")); e != nil {
			t.Fatal(e)
		}
		in.Arguments = json.RawMessage(`{"path":"src/link/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
		out, e := g.PreviewScopedPermissionV1(in)
		if e != nil || out.Eligible {
			t.Fatal(out, e)
		}
	})
}
func scopedProgramFixtureV1(t *testing.T) (*Gate, ScopedPermissionPreviewInputV1) {
	t.Helper()
	g, in, _ := scopedPreviewFixtureV1(t)
	in.ToolName = "exec_command"
	in.Arguments = json.RawMessage(`{"argv":["/usr/bin/true"],"cwd":".","timeout_ms":1000}`)
	in.Subject.Role = "program"
	in.Review.Subjects[0] = in.Subject
	in.Review.PatchRoots = nil
	in.Review.Budget = contract.ScopedPermissionBudgetV1{MaxActions: 1, MaxPrograms: 1}
	d := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	args, e := ScopedPermissionProgramArgumentsDigestV1(in.Arguments)
	if e != nil {
		t.Fatal(e)
	}
	ob, e := g.Patch.WorkspaceObservation()
	if e != nil {
		t.Fatal(e)
	}
	p := contract.ScopedPermissionProgramV1{SubjectRunID: in.Subject.RunID, PlanDigest: d("5"), ArgumentsDigest: args, CWD: ".", WorkspaceObservation: ob, ExecutableDigest: d("6"), RunnerDigest: d("7"), NoNetwork: true}
	in.Review.Programs = []contract.ScopedPermissionProgramV1{p}
	in.FixedProgram = &p
	return g, in
}
func TestScopedPermissionPreviewV1FixedProgram(t *testing.T) {
	g, in := scopedProgramFixtureV1(t)
	base, e := g.Decide(in.ToolName, in.Arguments)
	if e != nil {
		t.Fatal(e)
	}
	out, e := g.PreviewScopedPermissionV1(in)
	if e != nil || !out.Eligible || out.ProgramCount != 1 || out.OperationFingerprint == base.Fingerprint || out.BaseEffect != Ask || !out.ReviewOnly {
		t.Fatal(out, e)
	}
	for name, mut := range map[string]func(*ScopedPermissionPreviewInputV1){"model same argv": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram = nil }, "different exec": func(in *ScopedPermissionPreviewInputV1) {
		in.Arguments = json.RawMessage(`{"argv":["/bin/false"],"cwd":".","timeout_ms":1000}`)
	}, "env refs": func(in *ScopedPermissionPreviewInputV1) {
		in.Arguments = json.RawMessage(`{"argv":["/usr/bin/true"],"cwd":".","env_refs":{"TOKEN":"secret"}}`)
	}, "network": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram.NoNetwork = false }, "different plan": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram.PlanDigest = in.Subject.WorkspaceHash }, "different runner": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram.RunnerDigest = in.Subject.WorkspaceHash }, "different command": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram.CommandIndex++ }, "different subject": func(in *ScopedPermissionPreviewInputV1) { in.FixedProgram.SubjectRunID = "other" }, "budget exhausted": func(in *ScopedPermissionPreviewInputV1) { in.Usage.ConsumedPrograms = 1 }} {
		t.Run(name, func(t *testing.T) {
			g, in := scopedProgramFixtureV1(t)
			mut(&in)
			out, e := g.PreviewScopedPermissionV1(in)
			if e != nil || out.Eligible {
				t.Fatal(out, e)
			}
		})
	}
	again, e := g.Decide(in.ToolName, in.Arguments)
	if e != nil || !reflect.DeepEqual(base, again) {
		t.Fatal("preview mutated Gate", e)
	}
}

func TestScopedPermissionPreviewV1HardRiskBoundaries(t *testing.T) {
	g, in, root := scopedPreviewFixtureV1(t)
	for _, raw := range []json.RawMessage{json.RawMessage(`{"Path":"src/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`), json.RawMessage(`{"path":"src/file.txt","mode":"update","expected_sha256":"` + patchHash([]byte("old")) + `","replacements":[{"Old":"old","new":"next"}]}`), json.RawMessage(`{"path":"src","mode":"update","expected_sha256":"absent","content":"new"}`)} {
		in.Arguments = raw
		out, e := g.PreviewScopedPermissionV1(in)
		if e != nil || out.Eligible {
			t.Fatal(out, e)
		}
	}
	if e := os.Mkdir(filepath.Join(root, "src", "dir"), 0700); e != nil {
		t.Fatal(e)
	}
	in.Arguments = json.RawMessage(`{"path":"src/dir","mode":"create","expected_sha256":"absent","content":"new"}`)
	out, e := g.PreviewScopedPermissionV1(in)
	if e != nil || out.Eligible {
		t.Fatal(out, e)
	}
	in.Arguments = json.RawMessage(`{"path":"src/new.txt","mode":"create","expected_sha256":"absent","content":"new"}`)
	for _, effect := range []Effect{Ask, Deny} {
		g.ToolConstraints = []ToolConstraint{&constraintProbe{proposed: contract.AuthorizationConstraint{Effect: effect}}}
		out, e = g.PreviewScopedPermissionV1(in)
		if e != nil || out.Eligible || (effect == Deny && out.BaseEffect != Deny) {
			t.Fatal(out, e)
		}
	}
	for _, raw := range []json.RawMessage{json.RawMessage(`{"Argv":["/usr/bin/true"]}`), json.RawMessage(`{"argv":["/bin/sh","-c","true"]}`), json.RawMessage(`{"argv":["/usr/bin/env","true"]}`)} {
		if _, e = ScopedPermissionProgramArgumentsDigestV1(raw); e == nil {
			t.Fatal("unsafe fixed command material accepted")
		}
	}
}
