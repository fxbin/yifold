package desktop

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/domain"
)

func nativeWorkspaceCandidateSourceFixture() NativeWorkspaceSkillCandidateSourceReviewRequest {
	return NativeWorkspaceSkillCandidateSourceReviewRequest{Workspace: "/tmp/isolated", WorkspaceHash: "sha256:" + strings.Repeat("a", 64), Name: "fixture-manual",
		PackageDigest: "sha256:" + strings.Repeat("b", 64), PackageFiles: 1, PackageBytes: 350,
		SourceTaskID: "task_123_" + strings.Repeat("x", 22), SourceTaskRevision: 4, SourceCriterionID: "candidate-behavior"}
}

func TestNativeWorkspaceSkillCandidateSourceExactRequests(t *testing.T) {
	q := nativeWorkspaceCandidateSourceFixture()
	raw, err := json.Marshal(q)
	var got NativeWorkspaceSkillCandidateSourceReviewRequest
	if err != nil || json.Unmarshal(raw, &got) != nil || got != q {
		t.Fatal("valid exact request rejected", err)
	}
	for name, mutate := range map[string]func(*NativeWorkspaceSkillCandidateSourceReviewRequest){
		"workspace alias":     func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.Workspace = "/tmp/../isolated" },
		"wrong hash":          func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.WorkspaceHash = "bad" },
		"source alias":        func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.Name = "candidate-skill/fixture" },
		"package digest":      func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.PackageDigest = "bad" },
		"multi file":          func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.PackageFiles = 2 },
		"zero bytes":          func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.PackageBytes = 0 },
		"oversize":            func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.PackageBytes = 65537 },
		"fake task":           func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.SourceTaskID = "task_wrong" },
		"zero revision":       func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.SourceTaskRevision = 0 },
		"unsafe revision":     func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.SourceTaskRevision = 1 << 53 },
		"criterion traversal": func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) { q.SourceCriterionID = "../other" },
		"criterion credential": func(q *NativeWorkspaceSkillCandidateSourceReviewRequest) {
			q.SourceCriterionID = "sk-" + strings.Repeat("a", 32)
		},
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			mutate(&bad)
			b, err := json.Marshal(bad)
			if err != nil || json.Unmarshal(b, &got) == nil {
				t.Fatal("wrong exact selection admitted")
			}
		})
	}
	for _, extra := range []string{`"workspace":"/tmp/other"`, `"SourceTaskID":"other"`, `"source_task_id":"other"`, `"source_path":"/tmp/private"`, `"state_dir":"/tmp/state"`, `"allow_install_disabled":true`, `"source_run_id":"run_wrong"`} {
		if json.Unmarshal([]byte(string(raw[:len(raw)-1])+","+extra+"}"), &got) == nil {
			t.Fatal("extra or duplicate field admitted", extra)
		}
	}
	for _, bad := range []string{strings.Replace(string(raw), `,"source_criterion_id":"candidate-behavior"`, "", 1), strings.Replace(string(raw), `"source_task_revision":4`, `"source_task_revision":null`, 1), strings.Replace(string(raw), `"package_files":1`, `"package_files":"1"`, 1), string(raw) + "{}"} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatal("malformed request admitted")
		}
	}
}

func TestNativeWorkspaceSkillCandidateSourceExactReceipt(t *testing.T) {
	q := nativeWorkspaceCandidateSourceFixture()
	run := func(r byte) domain.RunID { return domain.RunID("run_123_" + strings.Repeat(string(r), 22)) }
	sha := func(r byte) string { return "sha256:" + strings.Repeat(string(r), 64) }
	base := func() app.WorkspaceSkillCandidateSourceReview {
		return app.WorkspaceSkillCandidateSourceReview{
			WorkspaceSkillCandidateInstallSelection: q.appQuery().WorkspaceSkillCandidateInstallSelection, ReviewOnly: true,
			Source:      app.AcceptedTaskCriterion{WorkspaceHash: q.WorkspaceHash, TaskID: app.TaskID(q.SourceTaskID), TaskRevision: q.SourceTaskRevision, CriterionID: q.SourceCriterionID, ReviewRunID: string(run('r')), ReviewSequence: 20, ReviewEventHash: strings.Repeat("c", 64), AcceptanceDigest: sha('d'), EvidenceSHA256: sha('e')},
			WorkerRunID: run('w'), ProgramRunID: run('p'), ProgramEvidenceSHA256: sha('f'), CheckIDs: []string{"one", "two"}, SkillSHA256: sha('1'),
			WorkerPatchSequence: 7, WorkerPatchEventHash: strings.Repeat("2", 64), ReviewReadSequence: 8, ReviewReadEventHash: strings.Repeat("3", 64),
		}
	}
	v := base()
	raw, err := json.Marshal(v)
	var fields map[string]json.RawMessage
	var source map[string]json.RawMessage
	if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 16 || json.Unmarshal(fields["source"], &source) != nil || len(source) != 9 || !nativeWorkspaceSkillCandidateSourceResultOK(q, v) ||
		strings.Contains(string(raw), q.Workspace) || strings.Contains(string(raw), "allow_install") || strings.Contains(string(raw), "criterion_statement") {
		t.Fatal("receipt shape/identity leak or invalid", err)
	}
	for name, mutate := range map[string]func(*app.WorkspaceSkillCandidateSourceReview){
		"wrong package":              func(v *app.WorkspaceSkillCandidateSourceReview) { v.PackageDigest = sha('2') },
		"not read only":              func(v *app.WorkspaceSkillCandidateSourceReview) { v.ReviewOnly = false },
		"other source":               func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.TaskID = "other" },
		"stale revision":             func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.TaskRevision-- },
		"other criterion":            func(v *app.WorkspaceSkillCandidateSourceReview) { v.Source.CriterionID = "other" },
		"same run":                   func(v *app.WorkspaceSkillCandidateSourceReview) { v.WorkerRunID = v.ProgramRunID },
		"review read after terminal": func(v *app.WorkspaceSkillCandidateSourceReview) { v.ReviewReadSequence = v.Source.ReviewSequence },
		"event hash prefix":          func(v *app.WorkspaceSkillCandidateSourceReview) { v.ReviewReadEventHash = sha('3') },
		"duplicate checks":           func(v *app.WorkspaceSkillCandidateSourceReview) { v.CheckIDs = []string{"one", "one"} },
		"empty checks":               func(v *app.WorkspaceSkillCandidateSourceReview) { v.CheckIDs = nil },
	} {
		t.Run(name, func(t *testing.T) {
			bad := base()
			mutate(&bad)
			if nativeWorkspaceSkillCandidateSourceResultOK(q, bad) {
				t.Fatal("unexpected unrelated or malformed receipt")
			}
		})
	}
}

func TestNativeWorkspaceSkillCandidateSourceAvailability(t *testing.T) {
	ctx := t.Context()
	q := nativeWorkspaceCandidateSourceFixture()
	var absent *Service
	if absent.NativeWorkspaceSkillCandidateSourceReviewAvailable(ctx) {
		t.Fatal("empty host available")
	}
	if got, err := absent.ReviewWorkspaceSkillCandidateSourceNative(ctx, q); err == nil || !reflect.DeepEqual(got, app.WorkspaceSkillCandidateSourceReview{}) {
		t.Fatal("empty host accepted")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeWorkspaceSkillCandidateSourceReviewAvailable(cancelled) || svc.NativeWorkspaceSkillCandidateSourceReviewAvailable(nil) {
		t.Fatal("cancelled/empty available")
	}
	if _, err := svc.ReviewWorkspaceSkillCandidateSourceNative(cancelled, q); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if svc.NativeWorkspaceSkillCandidateSourceReviewAvailable(ctx) != nativeGoalWorkerMemoryReceiptEnabled {
		t.Fatal("unexpected native gate")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if _, err := svc.ReviewWorkspaceSkillCandidateSourceNative(ctx, q); err == nil {
			t.Fatal("server accepted candidate source")
		}
	}
	q.SourceTaskRevision = 0
	if got, err := svc.ReviewWorkspaceSkillCandidateSourceNative(ctx, q); err == nil || !reflect.DeepEqual(got, app.WorkspaceSkillCandidateSourceReview{}) {
		t.Fatal("invalid shape read or returned proof")
	}
}
