package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestDiscoveryReviewProjectionAndEligibility(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			check := func(r DiscoveryReport, state string, dismiss, reopen bool) DiscoveryReviewView {
				t.Helper()
				before := followupStateSnapshot(t, f.req.StateDir)
				v, err := (Service{}).ReviewDiscoveryReport(ctx, f.req.StateDir, r.ID)
				if err != nil || v.ID != r.ID || v.Phase != r.Phase || v.ReportDigest != r.Digest ||
					v.ChoiceRevision != r.ChoiceRevision || v.ChoiceReason != r.ChoiceReason || v.Eligibility != state || v.CanDismiss != dismiss || v.CanReopen != reopen ||
					!reflect.DeepEqual(v.Input, r.Input) || !reflect.DeepEqual(v.Options, r.Options) || !reflect.DeepEqual(v.Reviews, r.Reviews) {
					t.Fatal(v, err)
				}
				raw, err := json.Marshal(v)
				if err != nil {
					t.Fatal(err)
				}
				var fields map[string]json.RawMessage
				if err = json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"id", "phase", "choice_revision", "report_digest", "input", "options", "reviews", "eligibility", "can_dismiss", "can_reopen"} {
					if _, ok := fields[key]; !ok {
						t.Fatal("missing projection field", key)
					}
				}
				for key := range fields {
					switch key {
					case "id", "phase", "choice_revision", "choice_reason", "report_digest", "input", "options", "reviews", "eligibility", "can_dismiss", "can_reopen":
					default:
						t.Fatal("internal receipt leaked", key)
					}
				}
				if !reflect.DeepEqual(before, followupStateSnapshot(t, f.req.StateDir)) || len(f.model.requests) != 2 {
					t.Fatal("report read wrote state or called model")
				}
				return v
			}
			r := f.report
			check(r, "current", true, false)
			d, err := f.svc.ChooseDiscovery(ctx, f.choice(r, "dismiss", "not_now"))
			if err != nil {
				t.Fatal(err)
			}
			check(d, "current", false, true)
			reopened, err := f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", ""))
			if err != nil {
				t.Fatal(err)
			}
			check(reopened, "current", true, false)
			caseID := ""
			for _, e := range r.Input.Evidence {
				if e.Kind == "case" {
					caseID = e.ID
				}
			}
			if _, err = f.scope.Close(caseID, true); err != nil {
				t.Fatal(err)
			}
			check(reopened, "stale", true, false)
			d, err = f.svc.ChooseDiscovery(ctx, f.choice(reopened, "dismiss", "irrelevant"))
			if err != nil {
				t.Fatal(err)
			}
			check(d, "stale", false, false)
			if _, err = f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", "")); err == nil {
				t.Fatal("失效历史可重开")
			}
			cc, cancel := context.WithCancel(ctx)
			cancel()
			if v, err := f.svc.ReviewDiscoveryReport(cc, f.req.StateDir, r.ID); err == nil || v.ID != "" {
				t.Fatal(v, err)
			}
		})
	}
}

func TestDiscoveryReviewHistoricalAndIncomplete(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			if _, err := f.svc.AdoptDiscovery(ctx, f.adoption(f.report, t.TempDir())); err != nil {
				t.Fatal(err)
			}
			got, err := f.svc.ReviewDiscoveryReport(ctx, f.req.StateDir, f.report.ID)
			if err != nil || got.Phase != "adopted" || got.Eligibility != "historical" || got.CanDismiss || got.CanReopen || got.ReportDigest == "" || len(got.Options) != 2 {
				t.Fatal(got, err)
			}
		})
	}
	t.Run("incomplete", func(t *testing.T) {
		svc, req, model, _, _ := setupDiscovery(t)
		ctx := t.Context()
		p, err := svc.PreviewDiscovery(req.StateDir, req.Trial)
		if err != nil {
			t.Fatal(err)
		}
		model.responses[0] = "not a valid proposal"
		if _, err = svc.RunDiscovery(ctx, req); err == nil {
			t.Fatal("fixture complete unexpectedly")
		}
		before := followupStateSnapshot(t, req.StateDir)
		got, err := (Service{}).ReviewDiscoveryReport(ctx, req.StateDir, p.ID)
		if err != nil || got.ID != p.ID || got.Eligibility != "incomplete" || got.ReportDigest != "" || got.CanDismiss || got.CanReopen || got.ChoiceRevision != 0 || len(got.Options) != 0 || len(got.Reviews) != 0 || len(got.Input.Evidence) != 0 || got.Options == nil || got.Reviews == nil || got.Input.Evidence == nil {
			t.Fatal(got, err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, req.StateDir)) || len(model.requests) != 1 {
			t.Fatal("read changed partial state")
		}
	})
}

func TestDiscoveryReviewWithdrawnProofAndCorruptReceipt(t *testing.T) {
	f := setupSelectedCourse(t)
	ctx := t.Context()
	r, err := f.svc.RunDiscovery(ctx, f.request())
	if err != nil {
		t.Fatal(err)
	}
	d := f.decision
	d.Choice, d.ExpectedVersion, d.Until = "withdraw", f.selection.DecisionVersion, time.Time{}
	p, err := f.svc.DecideSignal(ctx, d, "")
	if err != nil {
		t.Fatal(err)
	}
	if p, err = f.svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
		t.Fatal(p, err)
	}
	v, err := (Service{}).ReviewDiscoveryReport(ctx, f.scope.StateDir, r.ID)
	if err != nil || v.Eligibility != "stale" || !v.CanDismiss || v.CanReopen || v.ReportDigest != r.Digest || len(v.Options) != 2 {
		t.Fatal(v, err)
	}
	// A fully materialized, uncertain adoption is historical, but not successful adoption.
	receipt := r.DiscoveryReceipt
	receipt.Phase, receipt.Pick, receipt.WorkspaceHash = "adopting", 1, r.InputDigest
	if err = withAssistantState(f.scope.StateDir, r.ID+".json", true, func(root *os.Root) error {
		return saveCheckpoint(root, r.ID+".json", receipt)
	}); err != nil {
		t.Fatal(err)
	}
	v, err = (Service{}).ReviewDiscoveryReport(ctx, f.scope.StateDir, r.ID)
	if err != nil || v.Phase != "adopting" || v.Eligibility != "historical" || v.CanDismiss || v.CanReopen {
		t.Fatal(v, err)
	}
	dir, err := assistantRoot(f.scope.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, r.ID+".json")
	if err = os.WriteFile(file, []byte("corrupt isolated test receipt"), 0600); err != nil {
		t.Fatal(err)
	}
	if v, err = (Service{}).ReviewDiscoveryReport(ctx, f.scope.StateDir, r.ID); err == nil || !reflect.DeepEqual(v, DiscoveryReviewView{}) {
		t.Fatal(v, err)
	}
	if len(f.model.requests) != 2 {
		t.Fatal("historical review reissued request")
	}
}

// 实际写操作夹在首次读取和生产所用的最后二读之间，确定性验证
// 新旧版本不能混用；不依赖竞态调度或注入测试钩子。
func TestDiscoveryReviewFinalReadRejectsChangedRevision(t *testing.T) {
	f := setupDiscoveryChoice(t, true)
	ctx := t.Context()
	first, err := (Service{}).DiscoveryHistory(ctx, f.req.StateDir, f.report.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err = (Service{}).verifyDiscoveryReviewSnapshot(ctx, f.req.StateDir, first.ID, first); err != nil {
		t.Fatal(err)
	}
	d, err := f.svc.ChooseDiscovery(ctx, f.choice(first, "dismiss", "not_now"))
	if err != nil {
		t.Fatal(err)
	}
	if err = (Service{}).verifyDiscoveryReviewSnapshot(ctx, f.req.StateDir, first.ID, first); err == nil {
		t.Fatal("returned stale actionable revision")
	}
	if err = (Service{}).verifyDiscoveryReviewSnapshot(ctx, f.req.StateDir, d.ID, d); err != nil {
		t.Fatal(err)
	}
}
