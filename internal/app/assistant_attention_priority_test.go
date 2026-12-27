package app

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"
	"testing/synctest"
	"time"
)

func TestSignalAttentionPriorityOnlyVerifiedChoice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		_, q := decisionFixture(t)
		svc := Service{}
		ctx := t.Context()
		assert := func(want string) {
			t.Helper()
			before := followupStateSnapshot(t, q.StateDir)
			rows, err := svc.MandateInbox(ctx, q.StateDir)
			if err != nil || len(rows) != 1 || rows[0].Status != "review" || rows[0].ID != q.ID {
				t.Fatal(rows, err)
			}
			v, err := svc.Attention(ctx, q.StateDir)
			if err != nil || !reflect.DeepEqual(rows, v.Issues) || len(v.Mandates) != 0 {
				t.Fatal(v, err)
			}
			raw, err := json.Marshal(rows[0])
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]any
			if err := json.Unmarshal(raw, &fields); err != nil {
				t.Fatal(err)
			}
			got, present := fields["priority"]
			if want == "" && present || want != "" && got != want {
				t.Fatalf("want priority %q: %s", want, raw)
			}
			if !reflect.DeepEqual(before, followupStateSnapshot(t, q.StateDir)) {
				t.Fatal("priority projection modified files")
			}
		}
		d := SignalDecisionRequest{SignalReviewRequest: q, Until: time.Now().Add(20 * time.Minute)}
		save := func(choice string, until time.Time) {
			t.Helper()
			d.Choice, d.Until = choice, until
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if v, err := svc.DecideSignal(ctx, d, p.Digest); err != nil || !v.Saved {
				t.Fatal(v, err)
			}
			d.ExpectedVersion++
		}
		assert("")
		for _, choice := range []string{"defer", "irrelevant", "mistaken"} {
			save(choice, time.Now().Add(20*time.Minute))
			assert("later")
		}
		setHost := func(state string) {
			t.Helper()
			name := "host-" + q.ID + ".json"
			err := withAssistantState(q.StateDir, name, true, func(root *os.Root) error {
				return saveCheckpoint(root, name, MandateHost{ID: q.ID, Session: "host-fixture", State: state, Revision: q.Revision, Started: time.Now()})
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		for _, state := range []string{"failed", "leased", "unknown_future_state"} {
			setHost(state)
			assert("")
		}
		name := "host-" + q.ID + ".json"
		if err := withAssistantState(q.StateDir, name, true, func(root *os.Root) error {
			return writeAssistantData(root, name, []byte("broken host fixture"))
		}); err != nil {
			t.Fatal(err)
		}
		assert("")
		setHost("finished")
		assert("later")
		setHost("control_changed")
		assert("later")
		save("follow_up", time.Now().Add(20*time.Minute))
		assert("")
		save("defer", time.Now().Add(time.Minute))
		assert("later")
		time.Sleep(time.Minute)
		assert("")
		save("withdraw", time.Time{})
		assert("")
	})
}

func TestDiscoveryAttentionDismissedThenReopened(t *testing.T) {
	for _, selected := range []bool{false, true} {
		name := "legacy"
		if selected {
			name = "selected"
		}
		t.Run(name, func(t *testing.T) {
			f := setupDiscoveryChoice(t, selected)
			ctx := t.Context()
			id := f.report.ID
			assert := func(options int, issue string) {
				t.Helper()
				before := followupStateSnapshot(t, f.req.StateDir)
				v, err := f.svc.Attention(ctx, f.req.StateDir)
				if err != nil {
					t.Fatal(err)
				}
				count := 0
				for _, row := range v.Opportunities {
					if row.ID == id {
						count++
					}
				}
				found := []string{}
				for _, row := range v.Issues {
					if row.ID == id {
						found = append(found, row.Status)
					}
				}
				if count != options || issue == "" && len(found) != 0 || issue != "" && (len(found) != 1 || found[0] != issue) {
					t.Fatal(count, found, v)
				}
				if !reflect.DeepEqual(before, followupStateSnapshot(t, f.req.StateDir)) || len(f.model.requests) != 2 {
					t.Fatal("关注读取修改报告或重复调用模型")
				}
			}
			assert(2, "")
			d, err := f.svc.ChooseDiscovery(ctx, f.choice(f.report, "dismiss", "not_now"))
			if err != nil || d.Phase != "dismissed" {
				t.Fatal(d, err)
			}
			assert(0, "")
			r, err := f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", ""))
			if err != nil || r.Phase != "awaiting_choice" {
				t.Fatal(r, err)
			}
			assert(2, "")
			var caseID string
			for _, e := range r.Input.Evidence {
				if e.Kind == "case" {
					caseID = e.ID
				}
			}
			if _, err = f.scope.Close(caseID, true); err != nil {
				t.Fatal(err)
			}
			assert(0, "stale")
			d, err = f.svc.ChooseDiscovery(ctx, f.choice(r, "dismiss", "mistaken"))
			if err != nil {
				t.Fatal(err)
			}
			assert(0, "")
			if _, err = f.svc.ChooseDiscovery(ctx, f.choice(d, "reopen", "")); err == nil {
				t.Fatal("失效资料仍重开")
			}
			assert(0, "")
			// 损坏的搁置报告不能借 dismissed 标记隐去读取故障。
			if err = withAssistantState(f.req.StateDir, id+".json", true, func(root *os.Root) error {
				return writeAssistantData(root, id+".json", []byte("corrupt fixture"))
			}); err != nil {
				t.Fatal(err)
			}
			assert(0, "unavailable")
		})
	}
}
