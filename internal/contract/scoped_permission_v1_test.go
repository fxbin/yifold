package contract

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func scopedReviewFixtureV1() ScopedPermissionReviewV1 {
	d := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	now := time.Unix(1700000000, 0).UTC()
	s := ScopedPermissionSubjectV1{WorkspaceHash: d("1"), TaskID: "task-a", TaskRevision: 1, SessionID: "session-a", RunID: "run-a", Role: "worker", ConfigFingerprint: d("2"), ToolManifestDigest: d("3")}
	program := s
	program.RunID = "run-program"
	program.Role = "program"
	program.ConfigFingerprint = d("4")
	return ScopedPermissionReviewV1{Version: 1, Mode: ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: "goal-a", ScopeRevision: 2, ScopeAnchorDigest: d("5"), IssuedAt: now, ExpiresAt: now.Add(time.Hour), Subjects: []ScopedPermissionSubjectV1{s, program}, PatchRoots: []ScopedPermissionPatchRootV1{{SubjectRunID: s.RunID, Path: "src"}}, Programs: []ScopedPermissionProgramV1{{SubjectRunID: program.RunID, PlanDigest: d("6"), ArgumentsDigest: d("7"), CWD: ".", WorkspaceObservation: d("8"), ExecutableDigest: d("9"), RunnerDigest: d("a"), NoNetwork: true}}, Budget: ScopedPermissionBudgetV1{MaxActions: 4, MaxPatchBytes: 100, MaxSinglePatchBytes: 50, MaxPrograms: 1}}
}
func TestScopedPermissionReviewV1Contract(t *testing.T) {
	p := scopedReviewFixtureV1()
	raw, e := EncodeScopedPermissionReviewV1(p)
	if e != nil {
		t.Fatal(e)
	}
	v, e := DecodeScopedPermissionReviewV1(raw)
	if e != nil {
		t.Fatal(e)
	}
	again, e := EncodeScopedPermissionReviewV1(v)
	if e != nil || !bytes.Equal(raw, again) {
		t.Fatal("canonical round trip", e)
	}
	d, e := p.ReviewDigest()
	if e != nil || !ValidEvidenceDigest(d) {
		t.Fatal(d, e)
	}
	p.Mode = ScopedPermissionAutonomousV1
	other, e := p.ReviewDigest()
	if e != nil || other == d {
		t.Fatal("mode not bound", e)
	}
	if !p.ContainsSubject(p.Subjects[0]) || !p.ContainsPatchPath("run-a", "src/foo.go") || p.ContainsPatchPath("run-a", "src2/foo.go") || p.ContainsPatchPath("run-program", "src/foo.go") || !p.ContainsProgram(p.Programs[0]) {
		t.Fatal("cross-scope selector")
	}
	changed := p.Subjects[0]
	changed.ConfigFingerprint = p.Subjects[1].ConfigFingerprint
	if p.ContainsSubject(changed) {
		t.Fatal("changed config matched")
	}
	if p.ActiveAt(p.IssuedAt.Add(-time.Second)) || !p.ActiveAt(p.IssuedAt) || p.ActiveAt(p.ExpiresAt) {
		t.Fatal("invalid time boundary")
	}
	for _, m := range []ScopedPermissionModeV1{ScopedPermissionObserveV1, ScopedPermissionReviewModeV1, ScopedPermissionSmartV1, ScopedPermissionAutonomousV1} {
		if !m.Valid() {
			t.Fatal("mode rejected", m)
		}
	}
	if ScopedPermissionModeV1("full").Valid() {
		t.Fatal("legacy mode implicitly accepted")
	}
}
func TestScopedPermissionReviewV1Invalid(t *testing.T) {
	for name, mut := range map[string]func(*ScopedPermissionReviewV1){
		"unknown version": func(p *ScopedPermissionReviewV1) { p.Version = 2 }, "missing scope anchor": func(p *ScopedPermissionReviewV1) { p.ScopeAnchorDigest = "" }, "legacy mode": func(p *ScopedPermissionReviewV1) { p.Mode = "full" }, "review mode grant": func(p *ScopedPermissionReviewV1) { p.Mode = ScopedPermissionReviewModeV1 }, "observe mode grant": func(p *ScopedPermissionReviewV1) { p.Mode = ScopedPermissionObserveV1 }, "scope revision": func(p *ScopedPermissionReviewV1) { p.ScopeRevision = 0 }, "session mismatch": func(p *ScopedPermissionReviewV1) { p.ScopeKind = "session" }, "duplicate run": func(p *ScopedPermissionReviewV1) { p.Subjects[1].RunID = p.Subjects[0].RunID }, "role": func(p *ScopedPermissionReviewV1) { p.Subjects[0].Role = "root" }, "wrong patch subject": func(p *ScopedPermissionReviewV1) { p.PatchRoots[0].SubjectRunID = "run-program" }, "unknown patch subject": func(p *ScopedPermissionReviewV1) { p.PatchRoots[0].SubjectRunID = "run-other" }, "traversal": func(p *ScopedPermissionReviewV1) { p.PatchRoots[0].Path = "src/../secrets" }, "mount alias": func(p *ScopedPermissionReviewV1) { p.PatchRoots[0].Path = "/workspace/src" }, "hidden path": func(p *ScopedPermissionReviewV1) { p.PatchRoots[0].Path = "src/.env" }, "duplicate path": func(p *ScopedPermissionReviewV1) { p.PatchRoots = append(p.PatchRoots, p.PatchRoots[0]) }, "wrong program role": func(p *ScopedPermissionReviewV1) { p.Programs[0].SubjectRunID = "run-a" }, "network": func(p *ScopedPermissionReviewV1) { p.Programs[0].NoNetwork = false }, "program digest": func(p *ScopedPermissionReviewV1) { p.Programs[0].ExecutableDigest = "" }, "duplicate command": func(p *ScopedPermissionReviewV1) { p.Programs = append(p.Programs, p.Programs[0]) }, "expired shape": func(p *ScopedPermissionReviewV1) { p.ExpiresAt = p.IssuedAt }, "lifetime": func(p *ScopedPermissionReviewV1) { p.ExpiresAt = p.IssuedAt.Add(25 * time.Hour) }, "wrong timezone": func(p *ScopedPermissionReviewV1) { p.ExpiresAt = p.ExpiresAt.In(time.FixedZone("other", 0)) }, "unbounded": func(p *ScopedPermissionReviewV1) { p.Budget.MaxActions = ScopedPermissionMaxActionsV1 + 1 }, "zero limit": func(p *ScopedPermissionReviewV1) { p.Budget.MaxPatchBytes = 0 }, "oversize single": func(p *ScopedPermissionReviewV1) { p.Budget.MaxSinglePatchBytes = 101 }, "missing program limit": func(p *ScopedPermissionReviewV1) { p.Budget.MaxPrograms = 0 },
	} {
		t.Run(name, func(t *testing.T) {
			p := scopedReviewFixtureV1()
			mut(&p)
			if _, e := EncodeScopedPermissionReviewV1(p); e == nil {
				t.Fatal("invalid declaration accepted")
			}
		})
	}
	raw, e := EncodeScopedPermissionReviewV1(scopedReviewFixtureV1())
	if e != nil {
		t.Fatal(e)
	}
	for _, suffix := range []string{`,"unknown":true}`, `,"version":1}`, `,"Version":1}`} {
		b := append(append([]byte{}, raw[:len(raw)-1]...), []byte(suffix)...)
		if _, e = DecodeScopedPermissionReviewV1(b); e == nil {
			t.Fatal("unexpected/duplicate member accepted")
		}
	}
}
func TestScopedPermissionBudgetV1Shared(t *testing.T) {
	b := scopedReviewFixtureV1().Budget
	if !b.CanPreview(ScopedPermissionUsageV1{ConsumedActions: 3, ConsumedPatchBytes: 50}, 50, 0) {
		t.Fatal("exact boundary")
	}
	for _, u := range []ScopedPermissionUsageV1{{ConsumedActions: 4}, {ConsumedPatchBytes: 101}, {ConsumedPatchBytes: 51}, {Revoked: true}, {ConsumedPrograms: 2}} {
		if b.CanPreview(u, 50, 0) {
			t.Fatal("budget drift allowed", u)
		}
	}
	if b.CanPreview(ScopedPermissionUsageV1{}, 51, 0) || b.CanPreview(ScopedPermissionUsageV1{ConsumedPrograms: 1}, 0, 1) {
		t.Fatal("individual limit")
	}
}
