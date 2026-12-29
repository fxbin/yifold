//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func scopedConsentFixtureB171(t *testing.T) (TaskScope, TaskID, uint64, domain.RunID, assembledToolRegistry) {
	t.Helper()
	canon := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Policy.Write = "ask"
	cfg.Policy.Exec = "deny"
	cfg.Policy.EnvAllow = nil
	cfg.Verification.Commands = nil
	cfg.Telemetry.Enabled = false
	cfg.Tools = config.ToolsConfig{FileEditOnly: true}
	cfg.Verification.AutoAfterPatch = false
	scope := TaskScope{Workspace: canon(), StateDir: canon(), Config: cfg}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &patchThenFinalProvider{}, nil }}
	row, e := svc.CreateTask(t.Context(), scope, TaskDefinition{Goal: "synthetic scoped review", Acceptance: []string{"no implicit effect"}})
	if e != nil {
		t.Fatal(e)
	}
	view, e := svc.RunTask(t.Context(), scope, row.ID, TaskRunOptions{Revision: row.Revision, AssignmentID: "b171_assignment", SessionID: "b171_session"})
	var waiting *ports.WaitingApprovalError
	if !errors.As(e, &waiting) || len(view.Assignments) != 1 {
		t.Fatalf("native Ask prerequisite: %v %+v", e, view)
	}
	w, hash, e := workspaceFor(scope.Workspace, cfg)
	if e != nil {
		t.Fatal(e)
	}
	j, e := openJournal(scope.StateDir, hash)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	registry, e := tools.NewRegistry(presetTools(w, tools.ExecCommand{Workspace: w}, cfg.Preset, cfg.Tools)...)
	if e != nil {
		t.Fatal(e)
	}
	return scope, row.ID, view.Revision, view.Assignments[0].RunID, registry
}

func TestScopedPermissionNativeConsentB171(t *testing.T) {
	scope, id, rev, run, registry := scopedConsentFixtureB171(t)
	calls := 0
	owner, e := newScopedPermissionConsentV1(scope, registry, func(_ context.Context, r scopedPermissionNativeReviewV1) error {
		calls++
		if r.ReviewDigest == "" || r.ChallengeID == "" {
			t.Fatal("missing exact native review")
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	review, e := owner.review(t.Context(), id, rev, run, contract.ScopedPermissionSmartV1, []string{"created.txt"}, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 100, MaxSinglePatchBytes: 100}, time.Minute)
	if e != nil {
		t.Fatal(e)
	}
	if calls != 0 {
		t.Fatal("preview authenticated")
	}
	if _, e = owner.issue(t.Context(), review.ChallengeID, "sha256:wrong"); e == nil || calls != 0 {
		t.Fatal("wrong digest reached authentication")
	}
	g, e := owner.issue(t.Context(), review.ChallengeID, review.ReviewDigest)
	if e != nil || calls != 1 || g.State != "issued" {
		t.Fatalf("issue %+v %v calls=%d", g, e, calls)
	}
	if _, e = owner.issue(t.Context(), review.ChallengeID, review.ReviewDigest); e == nil || calls != 1 {
		t.Fatal("duplicate issuance")
	}
	r, e := owner.revoke(t.Context(), review.ChallengeID, review.ReviewDigest)
	if e != nil || calls != 2 || r.State != "revoked" {
		t.Fatalf("revoke %+v %v calls=%d", r, e, calls)
	}
	cold, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), owner.path, owner.pin, owner.grant, owner.head)
	if e != nil || len(cold.Events) != 1 || !cold.Snapshot.Usage.Revoked || cold.Snapshot.Usage.ConsumedActions != 0 || cold.Snapshot.Head != r.Head {
		t.Fatal("exact cold revocation/zero consumption", e)
	}
	if _, e = os.Stat(filepath.Join(scope.Workspace, "created.txt")); !os.IsNotExist(e) {
		t.Fatal("consent performed patch", e)
	}
}

func TestScopedPermissionNativeConsentB171Denials(t *testing.T) {
	for _, name := range []string{"no_registry", "wrong_revision", "auth_denial", "cancelled", "source_drift_after_auth", "registry_drift_after_auth", "review_alias", "replaced_ledger", "duplicate_scope"} {
		t.Run(name, func(t *testing.T) {
			scope, id, rev, run, registry := scopedConsentFixtureB171(t)
			calls := 0
			var owner *scopedPermissionConsentV1
			auth := func(_ context.Context, r scopedPermissionNativeReviewV1) error {
				calls++
				switch name {
				case "auth_denial":
					return errors.New("native user denied")
				case "cancelled":
					owner.cancelReview()
				case "source_drift_after_auth":
					path := goalDAGWorkerJournalPathV1(owner.source.scope)
					raw, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, path+".old"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, raw, 0600); e != nil {
						t.Fatal(e)
					}
				case "registry_drift_after_auth":
					owner.registry = scopedConsentRegistryDriftB171{registry}
				case "review_alias":
					if r.Review.PatchRoots[0].Path != "created.txt" {
						t.Fatal("caller alias changed native review")
					}
					r.Review.PatchRoots[0].Path = "foreign.txt"
				}
				return nil
			}
			if name == "no_registry" {
				if _, e := newScopedPermissionConsentV1(scope, nil, auth); e == nil {
					t.Fatal("nil registry accepted")
				}
				return
			}
			var e error
			owner, e = newScopedPermissionConsentV1(scope, registry, auth)
			if e != nil {
				t.Fatal(e)
			}
			if name == "wrong_revision" {
				rev++
			}
			r, e := owner.review(t.Context(), id, rev, run, contract.ScopedPermissionSmartV1, []string{"created.txt"}, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 100, MaxSinglePatchBytes: 100}, time.Minute)
			if name == "wrong_revision" {
				if e == nil || calls != 0 {
					t.Fatal("wrong revision accepted")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			r.Review.PatchRoots[0].Path = "caller_alias.txt"
			g, e := owner.issue(t.Context(), r.ChallengeID, r.ReviewDigest)
			switch name {
			case "auth_denial", "cancelled", "source_drift_after_auth", "registry_drift_after_auth":
				if e == nil || g.State != "burned" || calls != 1 {
					t.Fatalf("failed closed: %+v %v calls=%d", g, e, calls)
				}
				if _, e = owner.issue(t.Context(), r.ChallengeID, r.ReviewDigest); e == nil || calls != 1 {
					t.Fatal("replayed failed challenge")
				}
			case "review_alias":
				if e != nil || g.State != "issued" || owner.grant.Review.PatchRoots[0].Path != "created.txt" {
					t.Fatal("mutated review leaked", e)
				}
			case "replaced_ledger":
				if e != nil {
					t.Fatal(e)
				}
				raw, e := os.ReadFile(owner.path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(owner.path, owner.path+".old"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(owner.path, raw, 0600); e != nil {
					t.Fatal(e)
				}
				if v, e := owner.revoke(t.Context(), r.ChallengeID, r.ReviewDigest); e == nil || v.State == "revoked" {
					t.Fatal("substituted ledger revoked")
				}
			case "duplicate_scope":
				if e != nil {
					t.Fatal(e)
				}
				o, e := newScopedPermissionConsentV1(scope, registry, auth)
				if e != nil {
					t.Fatal(e)
				}
				r2, e := o.review(t.Context(), id, rev, run, contract.ScopedPermissionAutonomousV1, []string{"new.txt"}, contract.ScopedPermissionBudgetV1{MaxActions: 3, MaxPatchBytes: 100, MaxSinglePatchBytes: 100}, time.Minute)
				if e != nil {
					t.Fatal(e)
				}
				if _, e = o.issue(t.Context(), r2.ChallengeID, r2.ReviewDigest); e == nil {
					t.Fatal("duplicate scope refills")
				}
			}
			if _, e = os.Stat(filepath.Join(scope.Workspace, "created.txt")); !os.IsNotExist(e) {
				t.Fatal("consent executed patch", e)
			}
		})
	}
}

type scopedConsentRegistryDriftB171 struct{ assembledToolRegistry }

func (scopedConsentRegistryDriftB171) Fingerprint() (string, error) {
	return "sha256:" + "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", nil
}
