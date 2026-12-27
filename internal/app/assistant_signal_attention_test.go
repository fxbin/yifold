package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// 同一检查点经过收件箱和原生关注投影，均不可暴露摘录、目标或比较摘要。
func TestSignalAttentionProjection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, q, excerpt := signalFixture(t)
		svc := Service{}
		ctx := t.Context()
		const privateIntent = "不应展示的用户意愿"
		if _, err := s.Add(PersonalEntry{Kind: "intent", Text: privateIntent}, 0); err != nil {
			t.Fatal(err)
		}
		m, err := svc.TrackSignal(ctx, q)
		if err != nil {
			t.Fatal(err)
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
			for _, e := range entries {
				if !e.Type().IsRegular() {
					t.Fatalf("unexpected state %s", e.Name())
				}
				b, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					t.Fatal(err)
				}
				out[e.Name()] = string(b)
			}
			return out
		}
		assert := func(status string, detail string) {
			t.Helper()
			before := snapshot()
			inbox, err := svc.MandateInbox(ctx, q.StateDir)
			if err != nil || len(inbox) != 1 || inbox[0].ID != m.ID {
				t.Fatalf("inbox: %+v %v", inbox, err)
			}
			v, err := svc.Attention(ctx, q.StateDir)
			if err != nil || !reflect.DeepEqual(inbox, v.Issues) || len(v.Mandates) != 0 {
				t.Fatalf("attention mismatch: %+v %v", v, err)
			}
			if inbox[0].Status != status || inbox[0].Priority != "" || !strings.Contains(inbox[0].Detail, detail) {
				t.Fatalf("want %s/%s: %+v", status, detail, inbox[0])
			}
			var row struct {
				ReviewRevision uint64 `json:"review_revision"`
			}
			raw, err := json.Marshal(inbox[0])
			if err != nil || json.Unmarshal(raw, &row) != nil {
				t.Fatal(err)
			}
			if status == "review" {
				current, err := svc.RunMandate(ctx, MandateCommand{StateDir: q.StateDir, ID: m.ID, Action: "status"})
				if err != nil || row.ReviewRevision != current.Revision || row.ReviewRevision == 0 {
					t.Fatal("missing exact review revision", row, err)
				}
			} else if row.ReviewRevision != 0 {
				t.Fatal("invalid review entry", row)
			}
			b, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{q.URL, q.Match, excerpt.Text, privateIntent, m.Spec.Signal.Baseline, q.RecordID} {
				if strings.Contains(string(b), s) {
					t.Fatalf("projection disclosed private material: %s", s)
				}
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("projection modified state")
			}
		}
		cmd := MandateCommand{ID: m.ID, StateDir: q.StateDir, Action: "tick"}
		calls := 0
		cmd.readSignal = func(context.Context, DiscoverySource) (SourceExcerpt, error) {
			calls++
			assert("unknown", "结果尚不确定")
			if calls == 1 {
				return SourceExcerpt{}, errors.New("offline unavailable")
			}
			excerpt.Text = q.Match + "现已开放：不应展示的摘录"
			digest, e := signalDigest(m.AgentDigest, excerpt)
			return SourceExcerpt{Entry: excerpt, Digest: digest, ObservedAt: time.Now()}, e
		}
		if _, err = svc.RunMandate(ctx, cmd); err != nil {
			t.Fatal(err)
		}
		assert("unavailable", "不代表没有变化")
		time.Sleep(q.Every)
		if _, err = svc.RunMandate(ctx, cmd); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Until(m.Spec.Until) - time.Nanosecond)
		assert("review", "mandate review")
		time.Sleep(time.Nanosecond)
		assert("expired", "不能继续核对")
		if calls != 2 {
			t.Fatalf("unexpected reads %d", calls)
		}
	})
}

func TestSignalInboxEmptyAndUnreadable(t *testing.T) {
	s, q, _ := signalFixture(t)
	svc := Service{}
	ctx := t.Context()
	inbox, err := svc.MandateInbox(ctx, s.StateDir)
	if err != nil || inbox == nil || len(inbox) != 0 {
		t.Fatal(inbox, err)
	}
	m, err := svc.TrackSignal(ctx, q)
	if err != nil {
		t.Fatal(err)
	}
	dir, err := assistantRoot(s.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, m.ID+".json"), []byte("broken local fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	inbox, err = svc.MandateInbox(ctx, s.StateDir)
	if err != nil || len(inbox) != 1 || inbox[0].Status != "unavailable" {
		t.Fatal(inbox, err)
	}
}

// A pending observation cannot schedule its next tick, so a withdrawn original
// must be noticed by the read-only projection rather than waiting for source_lost.
func TestSignalAttentionReviewOriginalValidity(t *testing.T) {
	for _, mode := range []string{"removed", "changed", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, q, e := signalFixture(t)
				svc := Service{}
				m, err := svc.TrackSignal(t.Context(), q)
				if err != nil {
					t.Fatal(err)
				}
				e.Text = q.Match + "开放注册，私有摘录"
				digest, err := signalDigest(m.AgentDigest, e)
				if err != nil {
					t.Fatal(err)
				}
				m, err = svc.RunMandate(t.Context(), MandateCommand{ID: m.ID, StateDir: q.StateDir, Action: "tick", readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
					return SourceExcerpt{Entry: e, Digest: digest}, nil
				}})
				if err != nil {
					t.Fatal(err)
				}
				dir, f, err := s.locate()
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
					inbox, err := svc.MandateInbox(t.Context(), q.StateDir)
					if err != nil || len(inbox) != 1 || inbox[0].ID != m.ID || inbox[0].Status != status || inbox[0].Priority != "" || !strings.Contains(inbox[0].Detail, detail) {
						t.Fatalf("want %s/%s: %+v %v", status, detail, inbox, err)
					}
					attention, err := svc.Attention(t.Context(), q.StateDir)
					if err != nil || len(attention.Mandates) != 0 {
						t.Fatal(attention, err)
					}
					matched := 0
					for _, issue := range attention.Issues {
						if issue.ID == m.ID && issue == inbox[0] {
							matched++
						}
					}
					if matched != 1 {
						t.Fatal(attention.Issues, inbox)
					}
					raw, err := json.Marshal(attention)
					if err != nil {
						t.Fatal(err)
					}
					for _, secret := range []string{q.URL, q.Match, e.Text, q.RecordID, digest, m.Spec.Signal.Baseline, "changed-private-fixture"} {
						if strings.Contains(string(raw), secret) {
							t.Fatal("projection disclosed original material")
						}
					}
					if !reflect.DeepEqual(before, snapshot()) {
						t.Fatal("projection modified files")
					}
				}
				assert("review", "mandate review")
				switch mode {
				case "removed":
					_, err = s.Close(q.RecordID, true)
				case "changed":
					// A validly encoded but changed record with the same ID is
					// a drifted binding, even if the record still exists.
					_, err = s.update(func(rows []PersonalRecord) ([]PersonalRecord, PersonalRecord, error) {
						rows[0].Text = "changed-private-fixture"
						return rows, rows[0], nil
					})
				case "corrupt":
					err = os.WriteFile(filepath.Join(dir, f.name()), []byte("broken fixture"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
				if mode == "corrupt" {
					assert("unavailable", "原绑定信号无法核对")
				} else {
					assert("stale", "原绑定信号已失效")
				}
				current, err := svc.RunMandate(t.Context(), MandateCommand{ID: m.ID, StateDir: q.StateDir, Action: "status"})
				if err != nil || !reflect.DeepEqual(current.Mandate, m.Mandate) {
					t.Fatal("original checkpoint changed", err)
				}
			})
		})
	}
}

// 一次手工记录的事件决定只能补充待核对行，不能隐藏它或推进委托。
func TestSignalAttentionDecisionSummary(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		dir, err := assistantRoot(q.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		m, err := svc.RunMandate(ctx, MandateCommand{ID: q.ID, StateDir: q.StateDir, Action: "status"})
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
		assert := func(want string, excluded ...string) {
			t.Helper()
			before := snapshot()
			inbox, err := svc.MandateInbox(ctx, q.StateDir)
			if err != nil || len(inbox) != 1 || inbox[0].ID != q.ID || inbox[0].Status != "review" || !strings.Contains(inbox[0].Detail, want) || !strings.Contains(inbox[0].Detail, "不是行动授权") {
				t.Fatalf("want review/%s: %+v %v", want, inbox, err)
			}
			a, err := svc.Attention(ctx, q.StateDir)
			if err != nil || len(a.Mandates) != 0 || !reflect.DeepEqual(inbox, a.Issues) {
				t.Fatal(a, err)
			}
			b, err := json.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			for _, secret := range append([]string{q.IntentID, q.SignalID, m.Spec.Signal.RecordID, m.AgentDigest, m.Spec.Signal.Baseline, m.History[0].Digest, "寻找短期课程", "报名开始于周三", "https://example.org/course"}, excluded...) {
				if strings.Contains(string(b), secret) {
					t.Fatalf("non-display data leaked: %s", secret)
				}
			}
			if !reflect.DeepEqual(before, snapshot()) {
				t.Fatal("projection modified state")
			}
		}
		save := func(d SignalDecisionRequest) {
			t.Helper()
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if v, err := svc.DecideSignal(ctx, d, p.Digest); err != nil || !v.Saved {
				t.Fatal(v, err)
			}
		}
		assert("尚未记录事件选择", "已记录事件选择：")
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "defer", Until: time.Now().Add(time.Minute)}
		save(d)
		assert("已记录事件选择：延后核对")
		d.Choice = "irrelevant"
		d.ExpectedVersion = 1
		save(d)
		assert("已记录事件选择：与所选意愿无关", "延后核对")
		time.Sleep(time.Minute)
		assert("事件选择已到期", "与所选意愿无关")
		d.Choice, d.Until, d.ExpectedVersion = "withdraw", time.Time{}, 2
		save(d)
		assert("事件选择已撤回", "与所选意愿无关")
		d.Choice, d.Until, d.ExpectedVersion = "follow_up", time.Now().Add(3*time.Minute), 3
		save(d)
		assert("已记录事件选择：继续核对")
		if _, err = scope.Close(q.SignalID, true); err != nil {
			t.Fatal(err)
		}
		assert("事件选择已失效", "已记录事件选择：继续核对")
		if err = os.WriteFile(filepath.Join(dir, signalDecisionFilename(q.ID)), []byte("broken private fixture"), 0600); err != nil {
			t.Fatal(err)
		}
		assert("事件选择状态无法核对", "broken private fixture", "已记录事件选择：继续核对")
	})
}

// 同一修订存在多份独立选择时，不猜测哪一份代表整条委托。
func TestSignalAttentionDecisionAmbiguity(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "irrelevant", Until: time.Now().Add(time.Minute)}
		save := func(d SignalDecisionRequest) {
			t.Helper()
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if v, err := svc.DecideSignal(ctx, d, p.Digest); err != nil || !v.Saved {
				t.Fatal(v, err)
			}
		}
		save(d)
		other, err := scope.Add(PersonalEntry{Kind: "intent", Text: "独立的私人意愿"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		d.IntentID, d.Choice = other.ID, "mistaken"
		save(d)
		assert := func() {
			t.Helper()
			inbox, err := svc.MandateInbox(ctx, q.StateDir)
			if err != nil || len(inbox) != 1 || inbox[0].Status != "review" || inbox[0].Priority != "" || !strings.Contains(inbox[0].Detail, "存在多个事件选择范围") {
				t.Fatal(inbox, err)
			}
			if strings.Contains(inbox[0].Detail, "已记录事件选择：") || strings.Contains(inbox[0].Detail, other.ID) || strings.Contains(inbox[0].Detail, other.Text) {
				t.Fatal("投影猜测唯一决定或披露私人意愿")
			}
		}
		assert()
		d.ExpectedVersion, d.Choice, d.Until = 1, "withdraw", time.Time{}
		save(d)
		assert()
	})
}
