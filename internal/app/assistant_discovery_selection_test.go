package app

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
)

func selectedDiscoveryFixture(t *testing.T) (PersonalScope, DiscoverySelection) {
	t.Helper()
	scope, q := decisionFixture(t)
	add := func(kind, text string, ttl time.Duration) string {
		t.Helper()
		entry := PersonalEntry{Kind: kind, Text: text}
		if kind == "case" || kind == "counterexample" {
			entry.Source = "user-fixture"
		}
		r, err := scope.Add(entry, ttl)
		if err != nil {
			t.Fatal(err)
		}
		return r.ID
	}
	q.ConstraintID = add("constraint", "本周不购买任何商品", time.Hour)
	d := SignalDecisionRequest{SignalReviewRequest: q, Choice: "follow_up", Until: time.Now().Add(30 * time.Minute)}
	svc := Service{}
	p, err := svc.DecideSignal(t.Context(), d, "")
	if err != nil {
		t.Fatal(err)
	}
	if p, err = svc.DecideSignal(t.Context(), d, p.Digest); err != nil || !p.Saved {
		t.Fatal(p, err)
	}
	return scope, DiscoverySelection{SignalReviewRequest: q, DecisionVersion: 1, CaseID: add("case", "曾访谈一位使用者", time.Hour), CounterexampleID: add("counterexample", "另一位不需要该课程", time.Hour)}
}

func TestSelectedDiscoveryExactReadOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		snapshot := func(state string) map[string]string {
			t.Helper()
			dir, err := assistantRoot(state)
			if err != nil {
				t.Fatal(err)
			}
			rows, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			out := map[string]string{}
			for _, r := range rows {
				raw, err := os.ReadFile(filepath.Join(dir, r.Name()))
				if err != nil {
					t.Fatal(err)
				}
				out[r.Name()] = string(raw)
			}
			return out
		}
		before := snapshot(scope.StateDir)
		p, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection1", q)
		if err != nil || len(p.Input.Evidence) != 5 || len(p.Missing) != 0 || p.Digest == "" || p.ConfirmDigest == "" || p.ConfirmDigest == p.Digest {
			t.Fatal(p, err)
		}
		if after := snapshot(scope.StateDir); !reflect.DeepEqual(before, after) {
			t.Fatal("preview wrote files")
		}
		for i, id := range []string{q.IntentID, q.ConstraintID, q.CaseID, q.SignalID, q.CounterexampleID} {
			r := p.Input.Evidence[i]
			if r.ID != id || r.Kind != assistant.DiscoveryKinds()[i] {
				t.Fatal("selection replaced", r)
			}
		}
		if _, err = scope.Add(PersonalEntry{Kind: "case", Source: "user-fixture", Text: "不应被去自动选中的新案例"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		fresh, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection1", q)
		if err != nil || !reflect.DeepEqual(fresh, p) {
			t.Fatal("unrelated addition changed explicit selection", fresh, err)
		}
		if _, err = scope.Add(PersonalEntry{Kind: "intent", Text: "新目标并没有被选中"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		fresh, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection1", q)
		if err != nil || !reflect.DeepEqual(fresh, p) {
			t.Fatal("new intent replaced selected intent", fresh, err)
		}
		// Copies of the same authenticated local records at a different state root
		// have the same input identity, but cannot reuse the approval digest.
		other := t.TempDir()
		dir, err := assistantRoot(other)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
		for name, raw := range snapshot(scope.StateDir) {
			if err = os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
		}
		copyQ := q
		copyQ.StateDir = ""
		otherPreview, err := svc.PreviewSelectedDiscovery(ctx, other, "selection1", copyQ)
		if err != nil || otherPreview.ID != p.ID || otherPreview.Digest != p.Digest || otherPreview.ConfirmDigest == p.ConfirmDigest {
			t.Fatal("cross-root confirmation", otherPreview, err)
		}
		// Explicitly changing the case changes the input and the separate consent digest.
		r, err := scope.Add(PersonalEntry{Kind: "case", Source: "user-fixture", Text: "另一项明确选择的案例"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		copyQ = q
		copyQ.CaseID = r.ID
		changed, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection1", copyQ)
		if err != nil || changed.Digest == p.Digest || changed.ConfirmDigest == p.ConfirmDigest {
			t.Fatal(changed, err)
		}
	})
}

func TestSelectedDiscoveryRejectsInvalidSelection(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		otherRoot := t.TempDir()
		other := scope
		other.StateDir = otherRoot
		foreign, err := other.Add(PersonalEntry{Kind: "case", Source: "user-fixture", Text: "另一状态根的资料"}, time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		for _, change := range []func(*DiscoverySelection){
			func(x *DiscoverySelection) { x.ConstraintID = "" },
			func(x *DiscoverySelection) { x.DecisionVersion++ },
			func(x *DiscoverySelection) { x.Revision++ },
			func(x *DiscoverySelection) { x.CaseID = x.IntentID },
			func(x *DiscoverySelection) { x.CaseID, x.CounterexampleID = x.CounterexampleID, x.CaseID },
			func(x *DiscoverySelection) { x.CaseID = foreign.ID },
			func(x *DiscoverySelection) { x.StateDir = otherRoot },
			func(x *DiscoverySelection) { x.IntentID = "../secrets" },
			func(x *DiscoverySelection) { x.CaseID = "" },
		} {
			bad := q
			change(&bad)
			if p, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection2", bad); err == nil || p.Digest != "" || p.ConfirmDigest != "" || len(p.Input.Evidence) != 0 {
				t.Fatal("invalid selection accepted", p, err)
			}
		}
		canceled, cancel := context.WithCancel(ctx)
		cancel()
		if p, err := svc.PreviewSelectedDiscovery(canceled, scope.StateDir, "selection2", q); err == nil || p.ConfirmDigest != "" {
			t.Fatal(p, err)
		}
		if _, err := scope.Close(q.CounterexampleID, true); err != nil {
			t.Fatal(err)
		}
		if p, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection2", q); err == nil || p.ConfirmDigest != "" {
			t.Fatal(p, err)
		}
	})
}

func TestSelectedDiscoveryDecisionAndEvidenceExpiry(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, q := selectedDiscoveryFixture(t)
		ctx := t.Context()
		svc := Service{}
		p, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q)
		if err != nil {
			t.Fatal(err)
		}
		d := SignalDecisionRequest{SignalReviewRequest: q.SignalReviewRequest, ExpectedVersion: 1, Choice: "follow_up", Until: time.Now().Add(time.Minute)}
		save := func() {
			t.Helper()
			v, err := svc.DecideSignal(ctx, d, "")
			if err != nil {
				t.Fatal(err)
			}
			if v, err = svc.DecideSignal(ctx, d, v.Digest); err != nil || !v.Saved {
				t.Fatal(v, err)
			}
		}
		save()
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err == nil {
			t.Fatal("old decision version accepted")
		}
		q.DecisionVersion = 2
		current, err := svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q)
		if err != nil || current.Digest != p.Digest || current.ConfirmDigest == p.ConfirmDigest {
			t.Fatal(current, err)
		}
		time.Sleep(time.Minute)
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err == nil {
			t.Fatal("expired decision accepted")
		}
		d.ExpectedVersion = 2
		d.Choice = "irrelevant"
		d.Until = time.Now().Add(time.Minute)
		save()
		q.DecisionVersion = 3
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err == nil {
			t.Fatal("non-follow-up decision accepted")
		}
		d.ExpectedVersion = 3
		d.Choice = "follow_up"
		d.Until = time.Now().Add(20 * time.Minute)
		save()
		q.DecisionVersion = 4
		// Independently expiring case/counterexample must not be rescued by unselected evidence.
		r, err := scope.Add(PersonalEntry{Kind: "case", Source: "user-fixture", Text: "限时案例"}, time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		q.CaseID = r.ID
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Minute)
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err == nil {
			t.Fatal("expired case accepted")
		}
		d.ExpectedVersion = 4
		d.Choice = "withdraw"
		d.Until = time.Time{}
		save()
		q.DecisionVersion = 5
		if _, err = svc.PreviewSelectedDiscovery(ctx, scope.StateDir, "selection3", q); err == nil {
			t.Fatal("withdrawn decision accepted")
		}
	})
}
