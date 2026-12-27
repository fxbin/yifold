package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// 实际创建待办后，模拟回执未结算的恢复边界；读取关注清单不能重建待办。
func TestFollowupAttentionReceiptLifecycle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
		p, err := svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = svc.DecideSignal(ctx, d, p.Digest); err != nil {
			t.Fatal(err)
		}
		req := SignalFollowupRequest{SignalReviewRequest: q, DecisionVersion: 1, Text: "专门选择的私人待办内容", Due: time.Now().Add(10 * time.Minute)}
		preview, err := svc.PrepareSignalFollowup(ctx, req, "")
		if err != nil {
			t.Fatal(err)
		}
		created, err := svc.PrepareSignalFollowup(ctx, req, preview.Digest)
		if err != nil || created.State != "created" {
			t.Fatal(created, err)
		}
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		snapshot := func() map[string]string {
			t.Helper()
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			out := make(map[string]string)
			for _, entry := range entries {
				raw, err := os.ReadFile(filepath.Join(dir, entry.Name()))
				if err != nil {
					t.Fatal(err)
				}
				out[entry.Name()] = string(raw)
			}
			return out
		}
		assert := func(status, detail string) {
			t.Helper()
			before := snapshot()
			v, err := svc.Attention(ctx, q.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			var found []AttentionItem
			for _, issue := range v.Issues {
				if issue.ID == created.ID {
					found = append(found, issue)
				}
			}
			if status == "" {
				if len(found) != 0 {
					t.Fatal("成功回执不应重复提醒", found)
				}
			} else if len(found) != 1 || found[0].Status != status || !strings.Contains(found[0].Detail, detail) || !strings.Contains(found[0].Detail, "不要重派") {
				t.Fatalf("want %s/%s, got %+v", status, detail, found)
			}
			raw, err := json.Marshal(found)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{created.TodoID, req.Text, preview.Digest, q.ID, q.IntentID, q.SignalID, "https://example.org/course", "broken private receipt"} {
				if strings.Contains(string(raw), private) {
					t.Fatal("跟进回执投影披露私有资料")
				}
			}
			inbox, err := svc.MandateInbox(ctx, q.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range inbox {
				if row.ID == created.ID {
					t.Fatal("委托-only inbox 意外扩充")
				}
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("关注投影修改了本机状态")
			}
		}
		// 测试专用边界注入：只修改隔离测试回执的结算状态。
		set := func(state string) {
			t.Helper()
			if err := withAssistantState(q.StateDir, created.ID+".json", true, func(root *os.Root) error {
				r, err := loadCheckpoint[signalFollowupReceipt](root, created.ID+".json")
				if err != nil {
					return err
				}
				r.State = state
				return saveCheckpoint(root, created.ID+".json", r)
			}); err != nil {
				t.Fatal(err)
			}
		}
		assert("", "")
		set("pending")
		assert("reconcile", "已找到原待办")
		m, err := svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "status"})
		if err != nil {
			t.Fatal(err)
		}
		m, err = svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "ack", Revision: m.Revision, Confirm: m.History[len(m.History)-1].Digest})
		if err != nil {
			t.Fatal(err)
		}
		assert("reconcile", "已找到原待办")
		if _, err = svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: q.ID, Action: "revoke", Revision: m.Revision}); err != nil {
			t.Fatal(err)
		}
		assert("reconcile", "已找到原待办")
		org, err := organizer()
		if err != nil {
			t.Fatal(err)
		}
		todos := PersonalScope{StateDir: q.StateDir, Agent: org, Category: "todo"}
		if _, err = todos.Close(created.TodoID, false); err != nil {
			t.Fatal(err)
		}
		assert("reconcile", "原待办已完成")
		set("created")
		assert("", "")
		set("pending")
		if _, err = todos.Close(created.TodoID, true); err != nil {
			t.Fatal(err)
		}
		assert("unknown", "结果尚不确定")
		set("created")
		assert("", "")
		if err = os.WriteFile(filepath.Join(dir, created.ID+".json"), []byte("broken private receipt"), 0600); err != nil {
			t.Fatal(err)
		}
		assert("unavailable", "回执无法核对")
	})
}

// 回执过多时明确告知覆盖范围，不能用未读取记录宣称没有待处理异常。
func TestFollowupAttentionBoundedNewest(t *testing.T) {
	state := t.TempDir()
	dir, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	at := time.Unix(1_700_000_000, 0)
	for i := 0; i < 25; i++ {
		name := filepath.Join(dir, fmt.Sprintf("followup_%064x.json", i))
		if err = os.WriteFile(name, []byte("bad receipt"), 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(name, at.Add(time.Duration(i)*time.Second), at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	v, err := (Service{}).Attention(t.Context(), state)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, issue := range v.Issues {
		if strings.HasPrefix(issue.ID, "followup_") {
			if issue.Status != "unavailable" {
				t.Fatal(issue)
			}
			ids = append(ids, issue.ID)
		}
	}
	if len(ids) != 24 || ids[0] != fmt.Sprintf("followup_%064x", 24) || ids[len(ids)-1] != fmt.Sprintf("followup_%064x", 1) || !strings.Contains(strings.Join(v.Gaps, "·"), "只核对最近更新的 24 份跟进回执") {
		t.Fatal(ids, v.Gaps)
	}
}
