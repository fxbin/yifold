//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func experienceFixtureB121(t *testing.T, ttls ...time.Duration) (TaskScope, RunExperiencePreviewSelectionV1) {
	t.Helper()
	canonical := func(path string) string {
		r, e := filepath.EvalSymlinks(path)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: withTestProvider(config.Defaults())}
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	ctx := context.Background()
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
	current, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "B121 synthetic task private text sentinel", Acceptance: []string{"B121 synthetic standard"}})
	if e != nil {
		t.Fatal(e)
	}
	view, e := svc.RunTask(ctx, scope, current.ID, TaskRunOptions{Revision: current.Revision, AssignmentID: "b121-fixture", SessionID: "b121-session"})
	if e != nil || len(view.Assignments) != 1 {
		t.Fatalf("fixture run: %v", e)
	}
	id := view.Assignments[0].RunID
	ttl := time.Hour
	if len(ttls) > 0 {
		ttl = ttls[0]
	}
	_, e = svc.CaptureMemory(ctx, MemoryCaptureOptions{RunID: id, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config, TTL: ttl})
	if e != nil {
		t.Fatal(e)
	}
	s, e := ResolveRunExperienceProjectScopeV1(scope)
	if e != nil {
		t.Fatalf("resolve project scope: %v", e)
	}
	// 合成夹具写入已经完成；正常关闭可写日志检查点，不由预览处理热边车。
	j, e := openJournal(scope.StateDir, s.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if len(events) < 2 {
		t.Fatal("missing events")
	}
	return scope, RunExperiencePreviewSelectionV1{Scope: s, TaskID: view.ID, CurrentTaskRevision: view.Revision, RunID: id, Head: experienceAnchorV1(events[len(events)-1])}
}

func experienceFilesB121(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	e := filepath.WalkDir(root, func(path string, d os.DirEntry, e error) error {
		if e != nil {
			return e
		}
		if d.IsDir() {
			return nil
		}
		b, e := os.ReadFile(path)
		if e != nil {
			return e
		}
		info, e := d.Info()
		if e != nil {
			return e
		}
		h := sha256.Sum256(b)
		rel, e := filepath.Rel(root, path)
		if e != nil {
			return e
		}
		out[rel] = string(h[:]) + info.ModTime().UTC().String() + info.Mode().String()
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}

func TestRunExperiencePreviewB121(t *testing.T) {
	ctx := context.Background()
	scope, q := experienceFixtureB121(t)
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("preview assembled provider"); return nil, nil }}
	before := experienceFilesB121(t, scope.StateDir)
	first, e := trap.PreviewRunExperienceV1(ctx, scope, q)
	if e != nil {
		t.Fatal(e)
	}
	if !first.ReviewOnly || first.Experience.Kind != memory.RunExperienceObservationV1 || first.Experience.Source.Task == nil ||
		first.Experience.Source.Task.TaskID != string(q.TaskID) || first.Experience.Source.Head != q.Head || first.Counts.LogicalStarted == 0 ||
		first.Counts.LogicalStarted != first.Counts.LogicalFinished || first.Counts.TransportUnconfirmed != first.Counts.LogicalStarted ||
		first.UsageEvidence != "unavailable" || first.Counts.ReportedUsage != 0 || first.TransportEvidence != "unavailable" || first.AcceptanceEvidence != "unavailable" || first.Experience.Accepted != nil {
		t.Fatalf("wrong preview: %+v", first)
	}
	raw, e := json.Marshal(first)
	if e != nil {
		t.Fatal(e)
	}
	for _, private := range []string{"private text sentinel", "synthetic standard", scope.Workspace, scope.StateDir, "task_prompt_digest", "final_response", "provider_url"} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("private field leaked: %q", private)
		}
	}
	cold, e := (Service{}).PreviewRunExperienceV1(ctx, scope, q)
	if e != nil || !reflect.DeepEqual(first, cold) {
		t.Fatal("cold original preview changed", e)
	}
	for _, tc := range []struct {
		name   string
		mutate func(*RunExperiencePreviewSelectionV1)
	}{
		{"head sequence", func(q *RunExperiencePreviewSelectionV1) { q.Head.EventSeq-- }},
		{"head hash", func(q *RunExperiencePreviewSelectionV1) { q.Head.EventHash = "sha256:" + strings.Repeat("1", 64) }},
		{"wrong owner", func(q *RunExperiencePreviewSelectionV1) { q.Scope.OwnerDigest = "sha256:" + strings.Repeat("2", 64) }},
		{"wrong project", func(q *RunExperiencePreviewSelectionV1) { q.Scope.ProjectDigest = "sha256:" + strings.Repeat("3", 64) }},
		{"team", func(q *RunExperiencePreviewSelectionV1) { q.Scope.Kind = memory.RunExperienceTeamScopeV1 }},
		{"wrong physical", func(q *RunExperiencePreviewSelectionV1) { q.Scope.StateScopeHash = "sha256:" + strings.Repeat("4", 64) }},
		{"stale task", func(q *RunExperiencePreviewSelectionV1) { q.CurrentTaskRevision++ }},
		{"other run", func(q *RunExperiencePreviewSelectionV1) { q.RunID = domain.NewRunID() }},
		{"other task", func(q *RunExperiencePreviewSelectionV1) { q.TaskID = TaskID(domain.NewID("task")) }},
		{"unproved criterion", func(q *RunExperiencePreviewSelectionV1) { q.CriterionID = "synthetic" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := q
			tc.mutate(&bad)
			got, e := trap.PreviewRunExperienceV1(ctx, scope, bad)
			if e == nil || !reflect.DeepEqual(got, RunExperiencePreviewV1{}) {
				t.Fatal("bad selection allowed", e)
			}
		})
	}
	if after := experienceFilesB121(t, scope.StateDir); !reflect.DeepEqual(before, after) {
		t.Fatal("preview mutated state files or sidecars")
	}
	t.Run("hot journal sidecar", func(t *testing.T) {
		sidecar := filepath.Join(filepath.Dir(scope.databasePath(q.Scope.WorkspaceHash)), "runs.db-wal")
		if err := os.WriteFile(sidecar, []byte("synthetic uncheckpointed evidence"), 0600); err != nil {
			t.Fatal(err)
		}
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("hot journal accepted")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("hot rejection mutated state")
		}
		if err := os.Remove(sidecar); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("linked artifact", func(t *testing.T) {
		var original string
		for rel := range before {
			if strings.Contains(rel, "/artifacts/sha256/") {
				original = filepath.Join(scope.StateDir, rel)
				break
			}
		}
		if original == "" {
			t.Fatal("fixture artifact absent")
		}
		backup := filepath.Join(t.TempDir(), "synthetic-cas")
		if err := os.Rename(original, backup); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(backup, original); err != nil {
			t.Fatal(err)
		}
		if _, err := trap.PreviewRunExperienceV1(ctx, scope, q); err == nil {
			t.Fatal("aliased exact artifact allowed")
		}
		if err := os.Remove(original); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(backup, original); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("hardlinked artifact", func(t *testing.T) {
		var original string
		for rel := range before {
			if strings.Contains(rel, "/artifacts/sha256/") {
				original = filepath.Join(scope.StateDir, rel)
				break
			}
		}
		if original == "" {
			t.Fatal("fixture artifact absent")
		}
		link := filepath.Join(t.TempDir(), "synthetic-hardlink")
		if err := os.Link(original, link); err != nil {
			t.Fatal(err)
		}
		if _, err := trap.PreviewRunExperienceV1(ctx, scope, q); err == nil {
			t.Fatal("hardlinked exact artifact allowed")
		}
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("tampered artifact", func(t *testing.T) {
		var original string
		for rel := range before {
			if strings.Contains(rel, "/artifacts/sha256/") {
				original = filepath.Join(scope.StateDir, rel)
				break
			}
		}
		if original == "" {
			t.Fatal("fixture artifact absent")
		}
		content, err := os.ReadFile(original)
		if err != nil || len(content) == 0 {
			t.Fatal(err)
		}
		bad := append([]byte(nil), content...)
		bad[0] ^= 1
		if err := os.WriteFile(original, bad, 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := trap.PreviewRunExperienceV1(ctx, scope, q); err == nil {
			t.Fatal("tampered artifact allowed")
		}
		if err := os.WriteFile(original, content, 0600); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("revoked candidate", func(t *testing.T) {
		_, e := (Service{}).RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: first.Experience.CandidateID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config})
		if e != nil {
			t.Fatal(e)
		}
		j, e := openJournal(scope.StateDir, q.Scope.WorkspaceHash)
		if e != nil {
			t.Fatal(e)
		}
		if e = j.Close(); e != nil {
			t.Fatal(e)
		}
		before := experienceFilesB121(t, scope.StateDir)
		if _, e := trap.PreviewRunExperienceV1(ctx, scope, q); e == nil {
			t.Fatal("revoked candidate allowed")
		}
		if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
			t.Fatal("rejected preview mutated state")
		}
	})
}

func TestRunExperienceAttemptProjectionB121(t *testing.T) {
	a := domain.AttemptID(domain.NewID("attempt"))
	b := domain.AttemptID(domain.NewID("attempt"))
	c := domain.AttemptID(domain.NewID("attempt"))
	d := domain.AttemptID(domain.NewID("attempt"))
	e := func(typ domain.EventType, id *domain.AttemptID, payload string) domain.Event {
		return domain.Event{Type: typ, AttemptID: id, Payload: json.RawMessage(payload)}
	}
	events := []domain.Event{
		e(domain.EventModelRequestStarted, &a, `{}`),
		e(domain.EventModelRequestFailed, &a, `{"error":"synthetic failed"}`),
		e(domain.EventModelRequestStarted, &b, `{}`),
		e(domain.EventModelResponseFinished, &b, `{"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`),
		e(domain.EventModelRequestStarted, &c, `{}`),
		e(domain.EventModelResponseFinished, &c, `{"usage":{"prompt_tokens":20,"total_tokens":40},"usage_estimated":true}`),
		e(domain.EventModelRequestStarted, &d, `{}`),
	}
	aout, err := experienceAttemptsV1(events)
	if err != nil || len(aout) != 4 {
		t.Fatal(err)
	}
	if aout[0].Finished == nil || aout[0].Usage != nil || aout[1].Usage != nil || aout[2].Usage != nil || aout[3].Finished != nil || aout[3].Transport != nil {
		t.Fatalf("attempt distinction lost: %+v", aout)
	}
	for _, bad := range [][]domain.Event{{events[1]}, {events[0], events[0]}, {events[0], events[1], events[1]}, {e(domain.EventModelRequestStarted, nil, `{}`)}} {
		if _, err := experienceAttemptsV1(bad); err == nil {
			t.Fatal("malformed attempt chain allowed")
		}
	}
}

func TestRunExperienceUnknownB121(t *testing.T) {
	ctx := context.Background()
	canonical := func(path string) string {
		r, e := filepath.EvalSymlinks(path)
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	cfg := withTestProvider(config.Defaults())
	cfg.Policy.Write = "ask"
	scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
	if e := os.Chmod(scope.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) { return &patchThenFinalProvider{}, nil }}
	current, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic blocked write", Acceptance: []string{"known fixture"}})
	if e != nil {
		t.Fatal(e)
	}
	view, e := svc.RunTask(ctx, scope, current.ID, TaskRunOptions{Revision: current.Revision, AssignmentID: "b121-unknown", SessionID: "b121-unknown-session"})
	var ask *ports.WaitingApprovalError
	if !errors.As(e, &ask) || len(view.Assignments) != 1 || ask.RunID != view.Assignments[0].RunID {
		t.Fatal("unknown fixture", e)
	}
	id := view.Assignments[0].RunID
	s, e := ResolveRunExperienceProjectScopeV1(scope)
	if e != nil {
		t.Fatal(e)
	}
	j, e := openJournal(scope.StateDir, s.WorkspaceHash)
	if e != nil {
		t.Fatal(e)
	}
	events, e := j.Load(ctx, id)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	head := experienceAnchorV1(events[len(events)-1])
	if head.EventType != string(domain.EventApprovalRequested) {
		t.Fatalf("fixture did not await approval: %q", head.EventType)
	}
	before := experienceFilesB121(t, scope.StateDir)
	q := RunExperiencePreviewSelectionV1{Scope: s, TaskID: view.ID, CurrentTaskRevision: view.Revision, RunID: id, Head: head}
	v, e := (Service{}).PreviewRunExperienceV1(ctx, scope, q)
	if e != nil || v.Experience.Kind != memory.RunExperienceUnknownV1 || v.Experience.CandidateID != "" || v.Experience.Accepted != nil || v.Counts.LogicalStarted == 0 || v.Experience.Outcome != "" {
		t.Fatal("unknown misrepresented", e)
	}
	if _, e := os.Stat(filepath.Join(scope.Workspace, "created.txt")); !os.IsNotExist(e) {
		t.Fatal("preview executed write")
	}
	if _, e := os.Stat(memoryDBPath(scope.StateDir, s.WorkspaceHash)); !os.IsNotExist(e) {
		t.Fatal("unknown preview created memory")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("unknown preview changed state")
	}
}

func TestRunExperienceExpiredB121(t *testing.T) {
	scope, q := experienceFixtureB121(t, time.Second)
	time.Sleep(1100 * time.Millisecond)
	before := experienceFilesB121(t, scope.StateDir)
	if _, e := (Service{}).PreviewRunExperienceV1(context.Background(), scope, q); e == nil {
		t.Fatal("expired candidate allowed")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("expired candidate was modified")
	}
}

func TestRunExperienceUnknownRefHashB121(t *testing.T) {
	root := t.TempDir()
	body := []byte("synthetic request metadata")
	digest := sha256.Sum256(body)
	h := hex.EncodeToString(digest[:])
	dir := filepath.Join(root, "sha256", h[:2])
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "sha256", h[:2], h)
	if err := os.WriteFile(path, body, 0600); err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{"provider": "fixture", "model": "offline", "request_ref": map[string]any{"sha256": "sha256:" + h, "bytes": len(body), "media_type": "application/json"}})
	if err != nil {
		t.Fatal(err)
	}
	events := []domain.Event{{Type: domain.EventModelRequestStarted, Payload: payload}}
	pins, err := experienceArtifactsV1(events, root)
	if err != nil || len(pins) != 1 || !experienceArtifactsUnchangedV1(pins) {
		t.Fatal("original request ref not verified", err)
	}
	changed := append([]byte(nil), body...)
	changed[0] ^= 1
	if err := os.WriteFile(path, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := experienceArtifactsV1(events, root); err == nil {
		t.Fatal("same-length unknown request ref tamper passed")
	}
	if experienceArtifactsUnchangedV1(pins) {
		t.Fatal("changed artifact passed post-read recheck")
	}
}

func TestRunExperienceCaptureAuditB121(t *testing.T) {
	for _, tc := range []struct{ name, query, value string }{
		{"reason", "UPDATE audit_log SET reason=? WHERE candidate_id=?", "human_request"},
		{"time", "UPDATE audit_log SET occurred_at=? WHERE candidate_id=?", time.Now().UTC().Add(time.Hour).Format(time.RFC3339Nano)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, q := experienceFixtureB121(t)
			db, e := sql.Open("sqlite", memoryDBPath(scope.StateDir, q.Scope.WorkspaceHash))
			if e != nil {
				t.Fatal(e)
			}
			res, e := db.Exec(tc.query, tc.value, memory.CandidateID(q.Scope.WorkspaceHash, string(q.RunID)))
			if e != nil {
				t.Fatal(e)
			}
			n, e := res.RowsAffected()
			if e != nil || n != 1 {
				t.Fatal("synthetic tamper not applied", e)
			}
			if e = db.Close(); e != nil {
				t.Fatal(e)
			}
			before := experienceFilesB121(t, scope.StateDir)
			if _, e := (Service{}).PreviewRunExperienceV1(context.Background(), scope, q); e == nil {
				t.Fatal("contradictory capture audit accepted")
			}
			if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
				t.Fatal("audit preview changed state")
			}
		})
	}
}

func TestRunExperienceMissingCandidateB121(t *testing.T) {
	scope, q := experienceFixtureB121(t)
	if e := os.Remove(memoryDBPath(scope.StateDir, q.Scope.WorkspaceHash)); e != nil {
		t.Fatal(e)
	}
	before := experienceFilesB121(t, scope.StateDir)
	if _, e := (Service{}).PreviewRunExperienceV1(context.Background(), scope, q); e == nil {
		t.Fatal("terminal source without captured candidate allowed")
	}
	if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
		t.Fatal("preview created absent memory")
	}
}
