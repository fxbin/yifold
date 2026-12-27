package app

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
)

func TestNativeExperimentOutcomeReviewAndCorrection(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			ws := t.TempDir()
			adopted, err := f.svc.AdoptDiscovery(ctx, f.adoption(f.report, ws))
			if err != nil {
				t.Fatal(err)
			}
			scope := TaskScope{Workspace: ws, StateDir: f.req.StateDir, Config: config.Defaults()}
			beforeTask, err := f.svc.GetTask(ctx, scope, adopted.Task.ID)
			if err != nil {
				t.Fatal(err)
			}
			q := ExperimentOutcomeReviewRequest{ExperimentOutcome: ExperimentOutcome{ID: f.report.ID, Workspace: ws, StateDir: f.req.StateDir, Decision: "hold", Text: "纸面样品反馈还不充分", Source: "隔离笔记", Minutes: 20}, ReportDigest: f.report.Digest, TaskID: adopted.Task.ID, ExpectedTaskRevision: adopted.Task.Revision, ExpectedReportID: ""}
			before := followupStateSnapshot(t, q.StateDir)
			status, err := f.svc.NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID)
			if err != nil || status.ReportState != "no_current_report" || status.Report != nil || status.SavedRecordID != "" || status.ReportDigest != q.ReportDigest {
				t.Fatal(status, err)
			}
			p, err := f.svc.PreviewExperimentOutcomeReview(ctx, q)
			if err != nil || p.ExpectedReportID != "" || p.ConfirmDigest == "" || p.ConfirmDigest == q.ReportDigest || p.EntryKind != "signal" || p.EntryText == "" || p.Decision != "hold" || p.Minutes != 20 {
				t.Fatal(p, err)
			}
			var fields map[string]json.RawMessage
			b, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if err = json.Unmarshal(b, &fields); err != nil {
				t.Fatal(err)
			}
			for _, k := range []string{"expected_report_id", "confirm_digest", "entry_kind", "entry_text", "study_id", "task_revision", "workspace_hash"} {
				if _, ok := fields[k]; !ok {
					t.Fatal("missing", k)
				}
			}
			for k := range fields {
				switch k {
				case "study_id", "pick", "report_digest", "workspace", "workspace_hash", "task_id", "task_revision", "task_state", "report_state", "report_authority", "report", "saved_record_id", "expected_report_id", "decision", "minutes", "entry_kind", "entry_text", "confirm_digest":
				default:
					t.Fatal("internal field leaked", k)
				}
			}

			for _, change := range []func(*ExperimentOutcomeReviewRequest){
				func(x *ExperimentOutcomeReviewRequest) { x.ExpectedTaskRevision++ }, func(x *ExperimentOutcomeReviewRequest) { x.TaskID = "wrong" }, func(x *ExperimentOutcomeReviewRequest) { x.ExpectedReportID = "wrong" },
				func(x *ExperimentOutcomeReviewRequest) { x.Text += "变化" }, func(x *ExperimentOutcomeReviewRequest) { x.Decision = "stop" }, func(x *ExperimentOutcomeReviewRequest) { x.Minutes++ }, func(x *ExperimentOutcomeReviewRequest) { x.Source += "变化" },
				func(x *ExperimentOutcomeReviewRequest) { x.Workspace = t.TempDir() }, func(x *ExperimentOutcomeReviewRequest) { x.Workspace = "" },
			} {
				bad := q
				change(&bad)
				if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, bad, p.ConfirmDigest); err == nil {
					t.Fatal("different consent accepted")
				}
			}
			if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, q.ReportDigest); err == nil {
				t.Fatal("report consent accepted")
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, q.StateDir)) {
				t.Fatal("preview/rejection mutated state")
			}
			saved, err := f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest)
			if err != nil || saved.Report == nil || saved.Report.ID != saved.SavedRecordID || saved.ReportAuthority != "user_reported_unverified" || saved.Report.Kind != "signal" {
				t.Fatal(saved, err)
			}
			cold, err := (Service{}).NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID)
			if err != nil || cold.Report.ID != saved.SavedRecordID || cold.SavedRecordID != "" {
				t.Fatal(cold, err)
			}
			if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest); err == nil {
				t.Fatal("replayed first review")
			}
			old := saved.Report
			q.ExpectedReportID = old.ID
			q.Decision, q.Text, q.Minutes = "stop", "纸面样品未得到明确试用意愿", 25
			correction, err := f.svc.PreviewExperimentOutcomeReview(ctx, q)
			if err != nil || correction.Report == nil || correction.Report.ID != old.ID || correction.EntryKind != "counterexample" {
				t.Fatal(correction, err)
			}
			newer, err := f.svc.ConfirmExperimentOutcomeReview(ctx, q, correction.ConfirmDigest)
			if err != nil || newer.Report.ID == old.ID || newer.Report.ID != newer.SavedRecordID || newer.Report.Kind != "counterexample" || !newer.Report.ExpiresAt.Equal(old.ExpiresAt) {
				t.Fatal(newer, err)
			}
			afterTask, err := f.svc.GetTask(ctx, scope, adopted.Task.ID)
			if err != nil || !reflect.DeepEqual(beforeTask, afterTask) || len(f.model.requests) != 2 {
				t.Fatal("user recap changed task/run", err)
			}
		})
	}
}

func TestNativeExperimentOutcomeTaskDriftAndLocks(t *testing.T) {
	f := setupDiscoveryChoice(t, true)
	ctx := t.Context()
	ws, parent := t.TempDir(), t.TempDir()
	alias := filepath.Join(parent, "choice")
	if err := os.Symlink(ws, alias); err != nil {
		t.Skip(err)
	}
	adopted, err := f.svc.AdoptDiscovery(ctx, f.adoption(f.report, ws))
	if err != nil {
		t.Fatal(err)
	}
	q := ExperimentOutcomeReviewRequest{ExperimentOutcome: ExperimentOutcome{ID: f.report.ID, Workspace: alias, StateDir: f.req.StateDir, Decision: "stop", Text: "纸面示例", Source: "隔离笔记", Minutes: 20}, ReportDigest: f.report.Digest, TaskID: adopted.Task.ID, ExpectedTaskRevision: adopted.Task.Revision}
	p, err := f.svc.PreviewExperimentOutcomeReview(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Remove(alias); err != nil {
		t.Fatal(err)
	}
	if err = os.Symlink(t.TempDir(), alias); err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("alias drift accepted")
	}
	q.Workspace = ws
	p, err = f.svc.PreviewExperimentOutcomeReview(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	g, err := resolveDiscoveryAdoptionScope(q.StateDir, ws)
	if err != nil {
		t.Fatal(err)
	}
	held, err := acquireWorkspaceLock(g.scope.StateDir, g.hash)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest)
	if release := held.Release(); release != nil {
		t.Fatal(release)
	}
	if err == nil {
		t.Fatal("workspace lock conflict written")
	}
	v, err := f.svc.NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID)
	if err != nil || v.ReportState != "no_current_report" {
		t.Fatal(v, err)
	}
	taskScope := TaskScope{Workspace: ws, StateDir: q.StateDir, Config: config.Defaults()}
	if _, err = f.svc.CancelTask(ctx, taskScope, q.TaskID, q.ExpectedTaskRevision); err != nil {
		t.Fatal(err)
	}
	if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("task revision drift accepted")
	}
}

func TestNativeExperimentOutcomeMemoryVersionAndConcurrency(t *testing.T) {
	f := setupDiscoveryChoice(t, false)
	ctx := t.Context()
	ws := t.TempDir()
	adopted, err := f.svc.AdoptDiscovery(ctx, f.adoption(f.report, ws))
	if err != nil {
		t.Fatal(err)
	}
	q := ExperimentOutcomeReviewRequest{ExperimentOutcome: ExperimentOutcome{ID: f.report.ID, Workspace: ws, StateDir: f.req.StateDir, Decision: "stop", Text: "合成观察", Source: "合成出处", Minutes: 5}, ReportDigest: f.report.Digest, TaskID: adopted.Task.ID, ExpectedTaskRevision: adopted.Task.Revision}
	p, err := f.svc.PreviewExperimentOutcomeReview(ctx, q)
	if err != nil {
		t.Fatal(err)
	}

	// Actual memory lock contention must not write; no lock inversion with workspace.
	_, file, err := f.scope.locate()
	if err != nil {
		t.Fatal(err)
	}
	if err = withAssistantState(q.StateDir, file.name(), true, func(_ *os.Root) error {
		got, err := f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest)
		if err == nil || !reflect.DeepEqual(got, ExperimentOutcomeNativeView{}) {
			t.Fatal(got, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Another explicit CLI review, then intentional removal, cannot make the
	// original empty-review confirmation valid again.
	legacy, err := f.svc.ReviewOutcome(ctx, q.ExperimentOutcome, "")
	if err != nil {
		t.Fatal(err)
	}
	written, err := f.svc.ReviewOutcome(ctx, q.ExperimentOutcome, legacy.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.scope.Close(written.RecordID, true); err != nil {
		t.Fatal(err)
	}
	cold, err := f.svc.NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID)
	if err != nil || cold.ReportState != "no_current_report" {
		t.Fatal(cold, err)
	}
	if _, err = f.svc.ConfirmExperimentOutcomeReview(ctx, q, p.ConfirmDigest); err == nil {
		t.Fatal("empty report replay after deletion")
	}
	fresh, err := f.svc.PreviewExperimentOutcomeReview(ctx, q)
	if err != nil || fresh.ConfirmDigest == p.ConfirmDigest {
		t.Fatal(fresh, err)
	}
	ready := make(chan struct{})
	type result struct {
		view ExperimentOutcomeNativeView
		err  error
	}
	res := make(chan result, 2)
	for range 2 {
		go func() {
			<-ready
			v, e := f.svc.ConfirmExperimentOutcomeReview(ctx, q, fresh.ConfirmDigest)
			res <- result{v, e}
		}()
	}
	close(ready)
	a, b := <-res, <-res
	if (a.err == nil) == (b.err == nil) {
		t.Fatal("exactly one confirmation must win", a, b)
	}
	cold, err = f.svc.NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID)
	if err != nil || cold.Report == nil || cold.Report.Kind != "counterexample" {
		t.Fatal(cold, err)
	}
	for _, winner := range []result{a, b} {
		if winner.err == nil && winner.view.SavedRecordID != cold.Report.ID {
			t.Fatal("confirmation not cold record")
		}
	}
	// A manually created second source record makes the native status/preview
	// unavailable, not an invitation to overwrite any record.
	r, err := f.svc.DiscoveryHistory(ctx, q.StateDir, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.scope.Add(PersonalEntry{Kind: "signal", Text: "重复来源冲突", Source: experimentOutcomeSource(r)}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if got, err := f.svc.NativeExperimentOutcomeStatus(ctx, q.StateDir, ws, q.ID); err == nil || got.Report != nil {
		t.Fatal(got, err)
	}
	q.ExpectedReportID = cold.Report.ID
	if _, err = f.svc.PreviewExperimentOutcomeReview(ctx, q); err == nil {
		t.Fatal("ambiguous outcome write preview")
	}
	if len(f.model.requests) != 2 {
		t.Fatal("recap dispatched model")
	}
}
