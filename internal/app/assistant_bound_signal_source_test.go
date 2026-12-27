// [INPUT]: 当前真实本机委托及合成公开摘录。
// [OUTPUT]: 精确绑定取材、确认去重、失效时不读取或保存。
// [POS]: 仅注入离线 reader；不调用真实网络、模型或任务。
package app

import (
	"context"
	"os"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

func boundSignalFixture(t *testing.T) (PersonalScope, SignalRequest, MandateView, PersonalEntry) {
	t.Helper()
	scope, track, e := signalFixture(t)
	svc := Service{}
	m, err := svc.TrackSignal(t.Context(), track)
	if err != nil {
		t.Fatal(err)
	}
	e.Text = "报名周末课程"
	digest, err := signalDigest(m.AgentDigest, e)
	if err != nil {
		t.Fatal(err)
	}
	m, err = svc.RunMandate(t.Context(), MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "tick", readSignal: func(context.Context, DiscoverySource) (SourceExcerpt, error) {
		return SourceExcerpt{Entry: e, Digest: digest, ObservedAt: time.Now()}, nil
	}})
	if err != nil || m.Phase != personal.SignalReview {
		t.Fatal(m, err)
	}
	return scope, track, m, e
}

func TestBoundSignalSourceHintAndConfirmation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, track, m, entry := boundSignalFixture(t)
		ctx := t.Context()
		svc := Service{}
		before := followupStateSnapshot(t, scope.StateDir)
		hint, err := svc.SignalSourceHint(ctx, scope.StateDir, m.ID, m.Revision)
		if err != nil || hint.ID != m.ID || hint.Revision != m.Revision || hint.URL != track.URL || hint.Match != track.Match || hint.Digest != m.History[len(m.History)-1].Digest || !hint.CheckStartedAt.Equal(m.History[len(m.History)-1].At) || !hint.Until.Equal(m.Spec.Until) {
			t.Fatal(hint, err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("hint wrote state")
		}
		calls := 0
		read := func(_ context.Context, s DiscoverySource) (SourceExcerpt, error) {
			calls++
			if s.URL != track.URL || s.Match != track.Match || s.Kind != "signal" || s.Export != nil || s.Label != "" || s.MandateID != "" || s.MandateRevision != 0 {
				t.Fatal("read scope changed", s)
			}
			return SourceExcerpt{Entry: entry, Digest: hint.Digest, ObservedAt: time.Now()}, nil
		}
		for _, bad := range []struct {
			id      string
			rev     uint64
			confirm string
		}{
			{m.ID, m.Revision + 1, ""}, {m.ID, 0, ""}, {m.ID, m.Revision, "sha256:" + strings.Repeat("0", 64)}, {"../bad", m.Revision, ""},
		} {
			got, err := svc.readBoundSignalSource(ctx, scope.StateDir, bad.id, bad.rev, bad.confirm, read)
			if err == nil || !reflect.DeepEqual(got, SourceExcerpt{}) {
				t.Fatal(got, err)
			}
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if got, err := svc.readBoundSignalSource(cancelled, scope.StateDir, m.ID, m.Revision, "", read); err == nil || !reflect.DeepEqual(got, SourceExcerpt{}) {
			t.Fatal(got, err)
		}
		if calls != 0 {
			t.Fatal("invalid confirmation caused fetch", calls)
		}
		preview, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, "", read)
		if err != nil || preview.Entry != entry || preview.RecordID != "" || preview.Digest != hint.Digest || calls != 1 {
			t.Fatal(preview, err)
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("preview wrote state")
		}
		// A stored matching observation before this check does not count as a new confirmation.
		_, f, err := scope.locate()
		if err != nil {
			t.Fatal(err)
		}
		var older PersonalRecord
		if err = withAssistantState(scope.StateDir, f.name(), true, func(root *os.Root) error {
			if err := f.read(root); err != nil {
				return err
			}
			var err error
			rows, r, err := personal.Add(nil, f.Category, entry, time.Hour, hint.CheckStartedAt.Add(-time.Second))
			if err != nil {
				return err
			}
			older = r
			f.Records = append(f.Records, rows...)
			return f.write(root)
		}); err != nil {
			t.Fatal(err)
		}
		confirmed, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, preview.Digest, read)
		if err != nil || confirmed.RecordID == "" || confirmed.RecordID == older.ID || calls != 2 {
			t.Fatal(confirmed, err)
		}
		records, err := scope.All()
		if err != nil {
			t.Fatal(err)
		}
		var saved PersonalRecord
		for _, r := range records {
			if r.ID == confirmed.RecordID {
				saved = r
			}
		}
		if saved.ID == "" || saved.Created.Before(hint.CheckStartedAt) || saved.Expires == nil {
			t.Fatal(saved)
		}
		time.Sleep(time.Second)
		again, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, preview.Digest, read)
		if err != nil || again.RecordID != confirmed.RecordID || calls != 3 {
			t.Fatal(again, err)
		}
		current, err := scope.All()
		if err != nil || !reflect.DeepEqual(current, records) {
			t.Fatal("duplicate changed record or expiry", err)
		}
		cold, err := svc.RunMandate(ctx, MandateCommand{StateDir: scope.StateDir, ID: m.ID, Action: "status"})
		if err != nil || !reflect.DeepEqual(cold.Mandate, m.Mandate) || cold.Phase != personal.SignalReview {
			t.Fatal("source confirmation advanced mandate", cold, err)
		}
	})
}

func TestBoundSignalSourceRejectsChangedOrForgedExcerpt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		scope, _, m, entry := boundSignalFixture(t)
		ctx := t.Context()
		svc := Service{}
		hint, err := svc.SignalSourceHint(ctx, scope.StateDir, m.ID, m.Revision)
		if err != nil {
			t.Fatal(err)
		}
		before := followupStateSnapshot(t, scope.StateDir)
		for _, change := range []func(*SourceExcerpt){
			func(s *SourceExcerpt) { s.Entry.Source = "https://another.example.org/drift" },
			func(s *SourceExcerpt) { s.Entry.Text = "报名条件已更改" },
			func(s *SourceExcerpt) { s.Entry.Kind = "case" },
			func(s *SourceExcerpt) { s.Digest = "sha256:" + strings.Repeat("0", 64) },
			func(s *SourceExcerpt) { s.RecordID = "unexpected-record" },
			func(s *SourceExcerpt) { s.ObservedAt = time.Now().Add(-time.Hour) },
			func(s *SourceExcerpt) { s.Entry.Text = "报名" + strings.Repeat("文", 200) },
			func(s *SourceExcerpt) { s.Entry.Text = "报名\u202e控制" },
		} {
			read := func(context.Context, DiscoverySource) (SourceExcerpt, error) {
				r := SourceExcerpt{Entry: entry, Digest: hint.Digest, ObservedAt: time.Now()}
				change(&r)
				return r, nil
			}
			got, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, hint.Digest, read)
			if err == nil || !reflect.DeepEqual(got, SourceExcerpt{}) {
				t.Fatal("unsafe response accepted", got, err)
			}
		}
		if !reflect.DeepEqual(before, followupStateSnapshot(t, scope.StateDir)) {
			t.Fatal("rejected read changed state")
		}
	})
}

func TestBoundSignalSourceDiscardsDuringReadDrift(t *testing.T) {
	for _, point := range []string{"ack", "remove", "expire", "cancel"} {
		t.Run(point, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				scope, track, m, entry := boundSignalFixture(t)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				svc := Service{}
				hint, err := svc.SignalSourceHint(ctx, scope.StateDir, m.ID, m.Revision)
				if err != nil {
					t.Fatal(err)
				}
				var after map[string][32]byte
				calls := 0
				read := func(_ context.Context, _ DiscoverySource) (SourceExcerpt, error) {
					calls++
					switch point {
					case "ack":
						if _, err := svc.RunMandate(ctx, MandateCommand{StateDir: scope.StateDir, ID: m.ID, Revision: m.Revision, Action: "ack", Confirm: hint.Digest}); err != nil {
							t.Fatal(err)
						}
					case "remove":
						if _, err := scope.Close(track.RecordID, true); err != nil {
							t.Fatal(err)
						}
					case "expire":
						time.Sleep(time.Until(hint.Until))
					case "cancel":
						cancel()
					}
					after = followupStateSnapshot(t, scope.StateDir)
					return SourceExcerpt{Entry: entry, Digest: hint.Digest, ObservedAt: time.Now()}, nil
				}
				got, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, hint.Digest, read)
				if err == nil || !reflect.DeepEqual(got, SourceExcerpt{}) || calls != 1 {
					t.Fatal(got, err, calls)
				}
				if !reflect.DeepEqual(after, followupStateSnapshot(t, scope.StateDir)) {
					t.Fatal("post-drift source wrote state")
				}
				again, err := svc.readBoundSignalSource(ctx, scope.StateDir, m.ID, m.Revision, "", read)
				if err == nil || !reflect.DeepEqual(again, SourceExcerpt{}) || calls != 1 {
					t.Fatal(again, err, calls)
				}
			})
		})
	}
}
