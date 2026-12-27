package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/fxbin/yifold/internal/config"
)

func TestDiscoveryAdoptionExplicitPreviewAndConfirmation(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			ws, other := t.TempDir(), t.TempDir()
			q := DiscoveryAdoptionRequest{StateDir: f.req.StateDir, Workspace: ws, ID: f.report.ID, Pick: 1, ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
			before := followupStateSnapshot(t, f.req.StateDir)
			p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
			if err != nil || p.ID != q.ID || p.Pick != 1 || p.ConfirmDigest == "" || p.ConfirmDigest == p.ReportDigest || p.Goal == "" || len(p.Acceptance) != 4 || p.WorkspaceHash == "" {
				t.Fatal(p, err)
			}
			for _, amend := range []func(*DiscoveryAdoptionRequest){
				func(x *DiscoveryAdoptionRequest) { x.Pick = 2 },
				func(x *DiscoveryAdoptionRequest) { x.ExpectedRevision++ },
				func(x *DiscoveryAdoptionRequest) { x.Workspace = other },
				func(x *DiscoveryAdoptionRequest) { x.Workspace = "" },
				func(x *DiscoveryAdoptionRequest) { x.Workspace = "." },
				func(x *DiscoveryAdoptionRequest) { x.Workspace = string(filepath.Separator) },
			} {
				bad := q
				amend(&bad)
				if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, bad, p.ConfirmDigest); err == nil {
					t.Fatal("changed scope accepted")
				}
			}
			if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, q.ReportDigest); err == nil {
				t.Fatal("report digest accepted as adoption consent")
			}
			s, err := f.svc.DiscoveryAdoptionStatus(ctx, q.StateDir, ws, q.ID)
			if err != nil || s.State != "not_applied" || s.TaskID != "" || s.Pick != 0 {
				t.Fatal(s, err)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, f.req.StateDir)) {
				t.Fatal("preview/status/rejections wrote state")
			}
			got, err := f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest)
			if err != nil || got.State != "created" || got.TaskID == "" || got.Pick != 1 || got.TaskRevision == 0 || got.PlanDigest == "" || got.WorkspaceHash != p.WorkspaceHash {
				t.Fatal(got, err)
			}
			cold, err := (Service{}).DiscoveryAdoptionStatus(ctx, q.StateDir, ws, q.ID)
			if err != nil || !reflect.DeepEqual(cold, got) {
				t.Fatal(cold, err)
			}
			foreign, err := (Service{}).DiscoveryAdoptionStatus(ctx, q.StateDir, other, q.ID)
			if err != nil || foreign.State != "changed" || foreign.TaskID != "" || foreign.TaskRevision != 0 || foreign.PlanDigest != "" {
				t.Fatal(foreign, err)
			}
			if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
				t.Fatal("replayed adoption")
			}
			if n := f.tasks(t, ws); n != 1 || len(f.model.requests) != 2 {
				t.Fatal(n, len(f.model.requests))
			}
			// A later explicit task status change prevents a plan preview, not proof of creation.
			if _, err = f.svc.CancelTask(ctx, TaskScope{Workspace: ws, StateDir: q.StateDir, Config: config.Defaults()}, got.TaskID, got.TaskRevision); err != nil {
				t.Fatal(err)
			}
			cold, err = (Service{}).DiscoveryAdoptionStatus(ctx, q.StateDir, ws, q.ID)
			if err != nil || cold.State != "created" || cold.TaskID != got.TaskID || cold.PlanDigest != "" || cold.TaskRevision <= got.TaskRevision {
				t.Fatal(cold, err)
			}

		})
	}
}

func TestDiscoveryAdoptionAliasAndUnknownReceipt(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	ctx := t.Context()
	a, b, parent := t.TempDir(), t.TempDir(), t.TempDir()
	alias := filepath.Join(parent, "alias")
	if err := os.Symlink(a, alias); err != nil {
		t.Skip("symlink unavailable", err)
	}
	q := DiscoveryAdoptionRequest{StateDir: f.req.StateDir, Workspace: alias, ID: f.report.ID, Pick: 1, ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
	p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(b, alias); err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("alias drift accepted")
	}
	r := f.report.DiscoveryReceipt
	r.Phase, r.Pick, r.WorkspaceHash = "adopting", 1, p.WorkspaceHash
	if err = withAssistantState(q.StateDir, q.ID+".json", true, func(root *os.Root) error { return saveCheckpoint(root, q.ID+".json", r) }); err != nil {
		t.Fatal(err)
	}
	got, err := (Service{}).DiscoveryAdoptionStatus(ctx, q.StateDir, a, q.ID)
	if err != nil || got.State != "pending" || got.TaskID != "" || got.PlanDigest != "" {
		t.Fatal(got, err)
	}
	if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("pending adopted again")
	}
	if f.tasks(t, a) != 0 || f.tasks(t, b) != 0 {
		t.Fatal("unknown receipt created task")
	}
}

func TestDiscoveryAdoptionPathAndPendingLock(t *testing.T) {
	f := setupDiscoveryChoice(t, true)
	ctx := t.Context()
	ws := t.TempDir()
	q := DiscoveryAdoptionRequest{StateDir: f.req.StateDir, Workspace: ws, ID: f.report.ID, Pick: 1, ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
	for _, path := range []string{"", ".", "..", "file:///tmp/abc", "//server/share", `\\server\share`, `\\?\C:\device`, `\\.\pipe`, "/dev", "/dev/fd", ws + "/../other", ws + "/./hidden", ws + "/bad\u202ename", ws + "/bad\nname", f.req.StateDir} {
		bad := q
		bad.Workspace = path
		if _, err := f.svc.PreviewDiscoveryAdoption(ctx, bad); err == nil {
			t.Fatal("unsafe workspace accepted", path)
		}
	}
	// Canonical alias targets still require outside-state & non-root scope.
	parent := t.TempDir()
	for i, target := range []string{string(filepath.Separator), f.req.StateDir} {
		link := filepath.Join(parent, []string{"root", "state"}[i])
		if err := os.Symlink(target, link); err != nil {
			continue
		}
		bad := q
		bad.Workspace = link
		if _, err := f.svc.PreviewDiscoveryAdoption(ctx, bad); err == nil {
			t.Fatal("unsafe canonical alias accepted")
		}
	}
	p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	identity, err := resolveDiscoveryAdoptionScope(q.StateDir, q.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	held, err := acquireWorkspaceLock(identity.scope.StateDir, p.WorkspaceHash)
	if err != nil {
		t.Fatal(err)
	}
	got, err := f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest)
	if release := held.Release(); release != nil {
		t.Fatal(release)
	}
	if err != nil || got.State != "pending" || got.TaskID != "" || got.PlanDigest != "" {
		t.Fatal(got, err)
	}
	cold, err := (Service{}).DiscoveryAdoptionStatus(ctx, q.StateDir, ws, q.ID)
	if err != nil || !reflect.DeepEqual(cold, got) || f.tasks(t, ws) != 0 {
		t.Fatal(cold, err)
	}
	if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("pending workspace lock reattempt")
	}
}

func TestDiscoveryAdoptionScopeIdentityReplacement(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	parent := t.TempDir()
	path := filepath.Join(parent, "工作区 with spaces")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	g, err := resolveDiscoveryAdoptionScope(f.req.StateDir, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(path, filepath.Join(parent, "old")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = g.verify(g.scope, g.hash); err == nil {
		t.Fatal("replaced workspace object accepted inside single attempt")
	}
}

func TestDiscoveryAdoptionRejectsActualReportDrift(t *testing.T) {
	f := setupDiscoveryChoice(t, true)
	ctx := t.Context()
	ws := t.TempDir()
	q := DiscoveryAdoptionRequest{StateDir: f.req.StateDir, Workspace: ws, ID: f.report.ID, Pick: 1, ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
	p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.ChooseDiscovery(ctx, f.choice(f.report, "dismiss", "not_now"))
	if err != nil {
		t.Fatal(err)
	}
	r, err := f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", ""))
	if err != nil {
		t.Fatal(err)
	}
	before := followupStateSnapshot(t, q.StateDir)
	if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("old real report revision accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, q.StateDir)) {
		t.Fatal("stale receipt wrote state")
	}
	q.ExpectedRevision, q.ReportDigest = r.ChoiceRevision, r.Digest
	p, err = f.svc.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	caseID := ""
	for _, e := range r.Input.Evidence {
		if e.Kind == "case" {
			caseID = e.ID
		}
	}
	if _, err = f.scope.Close(caseID, true); err != nil {
		t.Fatal(err)
	}
	before = followupStateSnapshot(t, q.StateDir)
	if _, err = f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("expired proof accepted")
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, q.StateDir)) || f.tasks(t, ws) != 0 {
		t.Fatal("stale proof created task")
	}
}

// 路径仍然稳定为 A 时，实际已打开的 B 目录也必须失败；模拟
// 路径检查之间曾短暂替换恢复的固定观察，不依赖并发调度或生产钩子。
func TestDiscoveryAdoptionPinnedRootMismatch(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	g, err := resolveDiscoveryAdoptionScope(f.req.StateDir, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := os.OpenRoot(g.stateRoot)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	b, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	if err = g.verify(g.scope, g.hash); err != nil {
		t.Fatal(err)
	}
	if err = g.verifyRoot(a); err != nil {
		t.Fatal(err)
	}
	if err = g.verifyRoot(b); err == nil {
		t.Fatal("unapproved pinned root accepted while path stayed approved")
	}
}

func TestDiscoveryAdoptionAttemptWithoutVisibleReceipt(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	ctx := t.Context()
	q := DiscoveryAdoptionRequest{StateDir: f.req.StateDir, Workspace: t.TempDir(), ID: f.report.ID, Pick: 1, ExpectedRevision: f.report.ChoiceRevision, ReportDigest: f.report.Digest}
	p, err := f.svc.PreviewDiscoveryAdoption(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	// Existing study lock rejects the core attempt before reservation. A missing
	// adoption receipt after any core error remains conservative, not a retry invitation.
	if err = withAssistantState(q.StateDir, q.ID+".json", true, func(_ *os.Root) error {
		got, err := f.svc.ConfirmDiscoveryAdoption(ctx, q, p.ConfirmDigest)
		if err == nil || !reflect.DeepEqual(got, DiscoveryAdoptionView{}) {
			t.Fatal("core error treated as reusable receipt", got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if f.tasks(t, q.Workspace) != 0 {
		t.Fatal("contested attempt created task")
	}
}
