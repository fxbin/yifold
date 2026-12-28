package workflow

import (
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func referenceIntentFixture() RunCreatedPayload {
	p := manualSkillIntentFixture()
	p.ManualSkillReferenceStartIntent = p.ManualSkillStartIntent
	p.ManualSkillStartIntent = nil
	p.ManualSkillReferenceStartIntent.ReferencePath = "references/guide.md"
	p.ManualSkillReferenceStartIntent.ReferenceSHA256 = goalMemoryIntentDigest("f")
	p.ManualSkillReferenceStartIntent.ReferenceBytes = 31
	return p
}

func TestManualReferenceSkillCreationStrictSeparateSchema(t *testing.T) {
	p := referenceIntentFixture()
	d := manualSkillIntentDraft(t, p)
	first, e := NewEvent(d, 1, "")
	if e != nil || first.SchemaVersion != ManualSkillReferenceStartIntentEventSchemaV1 || strings.Contains(string(first.Payload), `"manual_skill_start_intent_v1"`) {
		t.Fatal("new distinct creation", e)
	}
	snap, e := Project([]Event{first})
	if e != nil || !reflect.DeepEqual(snap.ManualSkillStartIntent, p.ManualSkillReferenceStartIntent) {
		t.Fatal("common projection lost original reference identity", e)
	}
	for _, v := range []uint32{1, 8, 9, 10, 12} {
		bad := first
		bad.SchemaVersion = v
		if VerifyChain([]Event{goalMemoryIntentRehash(t, bad)}) == nil {
			t.Fatal("wrong schema accepted", v)
		}
	}
	for _, tc := range []struct {
		name   string
		change func(*RunCreatedPayload)
	}{
		{"legacy-field", func(p *RunCreatedPayload) {
			p.ManualSkillStartIntent = p.ManualSkillReferenceStartIntent
			p.ManualSkillReferenceStartIntent = nil
		}},
		{"both", func(p *RunCreatedPayload) {
			p.ManualSkillStartIntent = manualSkillIntentFixture().ManualSkillStartIntent
		}},
		{"goal", func(p *RunCreatedPayload) {
			p.GoalWorkerMemoryIntent = goalMemoryIntentFixture().GoalWorkerMemoryIntent
		}},
		{"host", func(p *RunCreatedPayload) {
			p.HostLaunch = &HostLaunchRecordV1{PreparedRevision: 2, LaunchSHA256: goalMemoryIntentDigest("a")}
		}},
		{"path", func(p *RunCreatedPayload) { p.ManualSkillReferenceStartIntent.ReferencePath = "references/../guide.md" }},
		{"digest", func(p *RunCreatedPayload) { p.ManualSkillReferenceStartIntent.ReferenceSHA256 = "" }},
		{"bytes", func(p *RunCreatedPayload) { p.ManualSkillReferenceStartIntent.ReferenceBytes = 65537 }},
		{"missing", func(p *RunCreatedPayload) {
			p.ManualSkillReferenceStartIntent = manualSkillIntentFixture().ManualSkillStartIntent
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := referenceIntentFixture()
			tc.change(&p)
			if _, e := NewEvent(manualSkillIntentDraft(t, p), 1, ""); e == nil {
				t.Fatal("invalid marked creation accepted")
			}
		})
	}
	bad := d
	bad.Payload = []byte(strings.Replace(string(d.Payload), `"reference_bytes":31`, `"reference_bytes":31,"reference_bytes":31`, 1))
	if _, e := NewEvent(bad, 1, ""); e == nil {
		t.Fatal("duplicate exact reference field accepted")
	}
	old := manualSkillIntentFixture()
	raw := contract.MustEncodeRedactedJSON(old)
	if strings.Contains(string(raw), "reference_") {
		t.Fatal("old schema9 JSON changed")
	}
	legacy, e := NewEvent(manualSkillIntentDraft(t, old), 1, "")
	if e != nil || legacy.SchemaVersion != 9 {
		t.Fatal("old created schema changed", e)
	}
}
