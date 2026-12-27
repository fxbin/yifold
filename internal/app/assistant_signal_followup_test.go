package app

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestSignalFollowupOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		dr := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(40 * time.Minute)}
		p, err := svc.DecideSignal(ctx, dr, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, dr, p.Digest); err != nil {
			t.Fatal(err)
		}
		org, err := organizer()
		if err != nil {
			t.Fatal(err)
		}
		todos := PersonalScope{StateDir: q.StateDir, Agent: org, Category: "todo"}
		req := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "人工核实活动规则，不提交报名", Due: time.Now().Add(5 * time.Minute)}
		snap := func() map[string]string {
			t.Helper()
			dir, err := assistantRoot(q.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			files, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]string{}
			for _, f := range files {
				if f.IsDir() {
					continue
				}
				raw, err := os.ReadFile(filepath.Join(dir, f.Name()))
				if err != nil {
					t.Fatal(err)
				}
				out[f.Name()] = string(raw)
			}
			return out
		}
		before := snap()
		v, err := svc.PrepareSignalFollowup(ctx, req, "")
		if err != nil || v.State != "preview" || v.Digest == "" || v.TodoID != "" || v.Text != req.Text {
			t.Fatal(v, err)
		}
		if !reflect.DeepEqual(before, snap()) {
			t.Fatal("preview wrote data")
		}
		bad := req
		bad.Text = "错误替换"
		if _, err = svc.PrepareSignalFollowup(ctx, bad, v.Digest); err == nil {
			t.Fatal("changed text accepted")
		}
		bad = req
		bad.DecisionVersion++
		if _, err = svc.PrepareSignalFollowup(ctx, bad, ""); err == nil {
			t.Fatal("stale decision version accepted")
		}
		bad = req
		bad.Due = dr.Until.Add(time.Nanosecond)
		if _, err = svc.PrepareSignalFollowup(ctx, bad, ""); err == nil {
			t.Fatal("outside deadline accepted")
		}
		if !reflect.DeepEqual(before, snap()) {
			t.Fatal("rejected input wrote")
		}
		out, err := svc.PrepareSignalFollowup(ctx, req, v.Digest)
		if err != nil || out.State != "created" || out.TodoID == "" || out.ID != v.ID {
			t.Fatal(out, err)
		}
		rows, err := todos.All()
		if err != nil || len(rows) != 1 || rows[0].ID != out.TodoID || rows[0].Text != req.Text || !rows[0].At.Equal(req.Due) {
			t.Fatal(rows, err)
		}
		m, err := svc.RunMandate(ctx, MandateCommand{Action: "status", StateDir: q.StateDir, ID: q.ID})
		if err != nil || m.Revision != q.Revision || len(m.History) != 1 || m.Phase != "review_change" {
			t.Fatal(m, err)
		}
		cold, err := (Service{}).SignalFollowupStatus(ctx, q.StateDir, out.ID)
		if err != nil || cold.State != "created" || cold.TodoID != out.TodoID || cold.TodoStatus != "open" || cold.Text != "" {
			t.Fatal(cold, err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, v.Digest); err == nil {
			t.Fatal("replayed confirmation")
		}
		if _, err = todos.Close(out.TodoID, false); err != nil {
			t.Fatal(err)
		}
		cold, err = svc.SignalFollowupStatus(ctx, q.StateDir, out.ID)
		if err != nil || cold.TodoStatus != "closed" {
			t.Fatal(cold, err)
		}
		if _, err = todos.Close(out.TodoID, true); err != nil {
			t.Fatal(err)
		}
		cold, err = svc.SignalFollowupStatus(ctx, q.StateDir, out.ID)
		if err != nil || cold.TodoStatus != "missing" {
			t.Fatal(cold, err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, ""); err == nil {
			t.Fatal("deleted todo rearmed side effect")
		}
	})
}

func TestSignalFollowupDecisionRequired(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		req := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "核对", Due: time.Now().Add(time.Minute)}
		if _, err := svc.PrepareSignalFollowup(ctx, req, ""); err == nil {
			t.Fatal("unconfirmed decision")
		}
		dr := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(2 * time.Minute)}
		p, err := svc.DecideSignal(ctx, dr, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, dr, p.Digest); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, ""); err == nil {
			t.Fatal("defer authorized creation")
		}
		dr.Choice, dr.ExpectedVersion = "follow_up", 1
		p, err = svc.DecideSignal(ctx, dr, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, dr, p.Digest); err != nil {
			t.Fatal(err)
		}
		req.DecisionVersion = 2
		preview, err := svc.PrepareSignalFollowup(ctx, req, "")
		if err != nil {
			t.Fatal(err)
		}
		dr.Choice, dr.ExpectedVersion, dr.Until = "withdraw", 2, time.Time{}
		p, err = svc.DecideSignal(ctx, dr, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, dr, p.Digest); err != nil {
			t.Fatal(err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, preview.Digest); err == nil {
			t.Fatal("withdrawn decision authorized")
		}
	})
}

func TestSignalFollowupPendingReceiptNeverReplays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		dr := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
		p, err := svc.DecideSignal(ctx, dr, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, dr, p.Digest); err != nil {
			t.Fatal(err)
		}
		req := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "核对而不付款", Due: time.Now().Add(10 * time.Minute)}
		preview, err := svc.PrepareSignalFollowup(ctx, req, "")
		if err != nil {
			t.Fatal(err)
		}
		out, err := svc.PrepareSignalFollowup(ctx, req, preview.Digest)
		if err != nil {
			t.Fatal(err)
		}
		// 合成边界：在测试根中复现待办已落盘但回执仍 pending 的冷读形态。
		err = withAssistantState(q.StateDir, out.ID+".json", true, func(root *os.Root) error {
			r, err := loadCheckpoint[signalFollowupReceipt](root, out.ID+".json")
			if err != nil {
				return err
			}
			r.State = "pending"
			return saveCheckpoint(root, out.ID+".json", r)
		})
		if err != nil {
			t.Fatal(err)
		}
		status, err := (Service{}).SignalFollowupStatus(ctx, q.StateDir, out.ID)
		if err != nil || status.State != "pending" || status.TodoStatus != "open" {
			t.Fatal(status, err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, preview.Digest); err == nil {
			t.Fatal("unknown result replayed")
		}
		org, err := organizer()
		if err != nil {
			t.Fatal(err)
		}
		todos := PersonalScope{StateDir: q.StateDir, Agent: org, Category: "todo"}
		if _, err = todos.Close(out.TodoID, true); err != nil {
			t.Fatal(err)
		}
		status, err = svc.SignalFollowupStatus(ctx, q.StateDir, out.ID)
		if err != nil || status.State != "pending" || status.TodoStatus != "missing" {
			t.Fatal(status, err)
		}
		if _, err = svc.PrepareSignalFollowup(ctx, req, preview.Digest); err == nil {
			t.Fatal("missing pending replayed")
		}
		rows, err := todos.All()
		if err != nil || len(rows) != 0 {
			t.Fatal(rows, err)
		}
	})
}
