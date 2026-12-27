package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestSelectedDiscoveryChoicesAndOfflinePreview(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		add := func(kind, text, source string, ttl time.Duration) PersonalRecord {
			t.Helper()
			r, err := scope.Add(PersonalEntry{Kind: kind, Text: text, Source: source}, ttl)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		time.Sleep(time.Second)
		newCase := add("case", strings.Repeat("新案例", 100), "https://example.org/private-case", time.Hour)
		newCounter := add("counterexample", "新的反例", "https://example.org/private-counter", time.Hour)
		add("background", "隐私背景", "", time.Hour)
		add("counterexample", "不可展示\u202e文本", "私有出处", time.Hour)
		add("case", "即将到期", "旧出处", time.Second)
		time.Sleep(time.Second)
		foreignRole, err := SelectAssistant("organizer", "")
		if err != nil {
			t.Fatal(err)
		}
		foreign, err := (PersonalScope{StateDir: scope.StateDir, Agent: foreignRole, Category: "memory"}).Add(PersonalEntry{Kind: "case", Text: "另角色案例", Source: "其他出处"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		choice := DiscoveryFollowupRequest{SignalReviewRequest: q.SignalReviewRequest, DecisionVersion: q.DecisionVersion}
		before := followupStateSnapshot(t, scope.StateDir)
		got, err := svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice)
		if err != nil || got.ID != q.ID || got.Revision != q.Revision || got.DecisionVersion != q.DecisionVersion || got.IntentID != q.IntentID || got.ConstraintID != q.ConstraintID || got.SignalID != q.SignalID ||
			len(got.Cases) != 2 || len(got.Counterexamples) != 2 || got.Cases[0].ID != newCase.ID || got.Cases[1].ID != q.CaseID || got.Counterexamples[0].ID != newCounter.ID || got.Counterexamples[1].ID != q.CounterexampleID || !got.Cases[0].Truncated || len(got.Cases[0].Text) > 512 {
			t.Fatal(got, err)
		}
		raw, err := json.Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		for _, private := range []string{newCase.Source, newCounter.Source, foreign.ID, "另角色案例", "隐私背景", "即将到期", "私有出处"} {
			if strings.Contains(string(raw), private) {
				t.Fatal("候选泄露额外资料", private)
			}
		}
		ordinary, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "offline", q)
		if err != nil {
			t.Fatal(err)
		}
		// Independently reproduce the original raw preview confirm formula; the
		// shared snapshot extraction must not alter valid old CLI digest bytes.
		key, dir, memory, err := decisionScope(q.SignalReviewRequest)
		if err != nil {
			t.Fatal(err)
		}
		review, err := svc.ReviewSignal(ctx, q.SignalReviewRequest)
		if err != nil {
			t.Fatal(err)
		}
		binding, err := decisionBinding(review)
		if err != nil {
			t.Fatal(err)
		}
		decision, err := svc.SignalDecisionStatus(ctx, q.SignalReviewRequest)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := scope.All()
		if err != nil {
			t.Fatal(err)
		}
		selected := []PersonalRecord{}
		for _, id := range []string{q.IntentID, q.ConstraintID, q.CaseID, q.SignalID, q.CounterexampleID} {
			for _, r := range rows {
				if r.ID == id {
					selected = append(selected, r)
					break
				}
			}
		}
		legacy, err := canonicaljson.Fingerprint("yifold-selected-discovery-confirm-v1", struct {
			Root, Role, DecisionKey, Binding, Input string
			Version                                 uint64
			DecisionUntil                           time.Time
			Records                                 []PersonalRecord
		}{dir, memory.Agent, key, binding, ordinary.Digest, q.DecisionVersion, decision.Until, selected})
		if err != nil || len(selected) != 5 || legacy != ordinary.ConfirmDigest {
			t.Fatal("old confirmation changed", err)
		}
		offline, err := svc.PreviewSelectedDiscoveryOffline(ctx, scope.StateDir, "offline", q)
		if err != nil || offline.ID != ordinary.ID || offline.MandateID != q.ID || offline.Revision != q.Revision || offline.DecisionVersion != q.DecisionVersion || offline.InputDigest != ordinary.Digest ||
			offline.ReviewDigest == "" || offline.ReviewDigest == ordinary.ConfirmDigest || offline.ReviewDigest == ordinary.Digest || !reflect.DeepEqual(offline.Input, ordinary.Input) {
			t.Fatal(offline, err)
		}
		raw, err = json.Marshal(offline)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), ordinary.ConfirmDigest) || strings.Contains(string(raw), "confirm_digest") || strings.Contains(string(raw), newCase.ID) || strings.Contains(string(raw), foreign.ID) {
			t.Fatal("离线预览混入未选内容或原发送摘要")
		}
		hits := 0
		model := Service{NewProvider: func(config.Config) (ports.Provider, error) { hits++; return nil, errors.New("must not dispatch") }}
		if _, err = model.RunDiscovery(ctx, DiscoveryRequest{StateDir: scope.StateDir, Trial: "offline", Confirm: offline.ReviewDigest, AllowMemory: true, Selection: &q}); err == nil || hits != 0 {
			t.Fatal("离线摘要冒充发送确认", err, hits)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("离线候选/预览修改了状态")
		}
	})
}

func TestSelectedDiscoveryChoicesExactDecisionAndExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		choice := DiscoveryFollowupRequest{SignalReviewRequest: q.SignalReviewRequest, DecisionVersion: q.DecisionVersion}
		for _, edit := range []func(*DiscoveryFollowupRequest){
			func(x *DiscoveryFollowupRequest) { x.DecisionVersion++ },
			func(x *DiscoveryFollowupRequest) { x.Revision++ },
			func(x *DiscoveryFollowupRequest) { x.ConstraintID = "" },
			func(x *DiscoveryFollowupRequest) { x.IntentID = x.ConstraintID },
			func(x *DiscoveryFollowupRequest) { x.SignalID = q.CaseID },
			func(x *DiscoveryFollowupRequest) { x.StateDir = t.TempDir() },
		} {
			bad := choice
			edit(&bad)
			if v, err := svc.SelectedDiscoveryChoices(ctx, scope.StateDir, bad); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
				t.Fatal(v, err)
			}
		}
		if _, err := scope.Close(q.CaseID, true); err != nil {
			t.Fatal(err)
		}
		if _, err := scope.Close(q.CounterexampleID, true); err != nil {
			t.Fatal(err)
		}
		v, err := svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice)
		if err != nil || v.Cases == nil || v.Counterexamples == nil || len(v.Cases) != 0 || len(v.Counterexamples) != 0 {
			t.Fatal(v, err)
		}
		d := SignalDecisionRequest{SignalReviewRequest: q.SignalReviewRequest, ExpectedVersion: 1, Choice: "irrelevant", Until: time.Now().Add(time.Minute)}
		save := func() {
			t.Helper()
			p, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
				t.Fatal(p, err)
			}
		}
		save()
		choice.DecisionVersion = 2
		if v, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
			t.Fatal(v, err)
		}
		d.ExpectedVersion, d.Choice = 2, "follow_up"
		save()
		choice.DecisionVersion = 3
		if _, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if v, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
			t.Fatal(v, err)
		}
		cc, cancel := context.WithCancel(ctx)
		cancel()
		if v, err = svc.SelectedDiscoveryChoices(cc, scope.StateDir, choice); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
			t.Fatal(v, err)
		}
	})
}

func TestSelectedDiscoveryChoicesBoundAndInvalidation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		choice := DiscoveryFollowupRequest{SignalReviewRequest: q.SignalReviewRequest, DecisionVersion: q.DecisionVersion}
		_, file, err := scope.locate()
		if err != nil {
			t.Fatal(err)
		}
		// Explicit future and maximum-capacity records, all validly encoded.
		if err = withAssistantState(scope.StateDir, file.name(), true, func(root *os.Root) error {
			if err := file.read(root); err != nil {
				return err
			}
			future, _, err := personal.Add(nil, file.Category, PersonalEntry{Kind: "case", Text: "未来案例", Source: "未到期来源"}, time.Hour, time.Now().Add(time.Hour))
			if err != nil {
				return err
			}
			file.Records = append(file.Records, future...)
			for len(file.Records) < personal.MaxRecords {
				var err error
				file.Records, _, err = personal.Add(file.Records, file.Category, PersonalEntry{Kind: "case", Text: fmt.Sprintf("案例 %d", len(file.Records)), Source: "测试出处"}, time.Hour, time.Now())
				if err != nil {
					return err
				}
			}
			return file.write(root)
		}); err != nil {
			t.Fatal(err)
		}
		v, err := svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice)
		// 256 minus original+intent+constraint+changed+future.
		if err != nil || len(v.Cases)+len(v.Counterexamples) != personal.MaxRecords-5 {
			t.Fatal(len(v.Cases), len(v.Counterexamples), err)
		}
		for _, r := range v.Cases {
			if r.Text == "未来案例" {
				t.Fatal("future record exposed")
			}
		}
		d := SignalDecisionRequest{SignalReviewRequest: q.SignalReviewRequest, ExpectedVersion: 1, Choice: "withdraw"}
		p, err := svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
			t.Fatal(p, err)
		}
		choice.DecisionVersion = 2
		if v, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
			t.Fatal(v, err)
		}
		d.ExpectedVersion, d.Choice, d.Until = 2, "follow_up", time.Now().Add(time.Minute)
		p, err = svc.DecideSignal(ctx, d, "")
		if err != nil {
			t.Fatal(err)
		}
		if p, err = svc.DecideSignal(ctx, d, p.Digest); err != nil || !p.Saved {
			t.Fatal(p, err)
		}
		choice.DecisionVersion = 3
		if _, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err != nil {
			t.Fatal(err)
		}
		dir, err := assistantRoot(scope.StateDir)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(dir, file.name()), []byte("broken isolated record partition"), 0600); err != nil {
			t.Fatal(err)
		}
		if v, err = svc.SelectedDiscoveryChoices(ctx, scope.StateDir, choice); err == nil || !reflect.DeepEqual(v, DiscoveryEvidenceChoices{}) {
			t.Fatal(v, err)
		}
	})
}
