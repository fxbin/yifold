//go:build darwin || linux

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func TestSkillAuthorCreateOriginalReceiptCold(t *testing.T) {
	physical := func() string {
		t.Helper()
		s, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return s
	}
	workspace, source, state := physical(), physical(), physical()
	cfg := config.Defaults()
	cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
	cfg.Provider.Model = "fixture"
	target := TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
	run := domain.NewRunID()
	obs := "sha256:" + strings.Repeat("a", 64)
	d := SkillAuthorCreateDecision{ReviewDigest: "sha256:" + strings.Repeat("b", 64), AcceptedAt: time.Now().UTC(), Reason: "explicit original test review"}
	s, e := resolveAuthorCreateScope(source, target, run, obs)
	if e != nil {
		t.Fatal(e)
	}
	svc := Service{}
	if _, e = svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, obs, d); e == nil {
		t.Fatal("missing original receipt appeared confirmed")
	}
	current, e := svc.CreateTask(t.Context(), target, TaskDefinition{Goal: "Synthetic fixed candidate author", Acceptance: []string{"fixed accepted result"}})
	if e != nil {
		t.Fatal(e)
	}
	dg, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", current.Definition)
	if e != nil {
		t.Fatal(e)
	}
	root, _, e := s.open(true)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	rec := authorCreateReceipt{Version: 1, Key: s.key, Decision: d, DefinitionDigest: dg, ReviewConfigFingerprint: target.Config.Fingerprint(), ReviewedMaxModelRequests: 4, TaskID: current.ID, CreatedAt: current.CreatedAt}
	raw, e := canonicaljson.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(root, s.slot, raw); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(root, s.slot, raw); e == nil {
		t.Fatal("receipt overwrite accepted")
	}
	out, e := svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, obs, d)
	if e != nil || out.Status != "created" || out.TaskID != current.ID || out.Current == nil || out.Current.ID != current.ID {
		t.Fatalf("exact cold task not found: %+v %v", out, e)
	}
	wrong := d
	wrong.Reason = "different decision"
	if _, e = svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, obs, wrong); e == nil {
		t.Fatal("different decision attributed as original")
	}
	wrong = d
	wrong.AcceptedAt = wrong.AcceptedAt.Add(time.Nanosecond)
	if _, e = svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, obs, wrong); e == nil {
		t.Fatal("different acceptance time attributed as original")
	}
	if _, e = svc.ReadSkillAuthorTaskCreation(t.Context(), physical(), target, run, obs, d); e == nil {
		t.Fatal("different source state attributed as original")
	}
	// Deliberately inconsistent synthetic receipt binds an unrelated task definition.
	nextObs := "sha256:" + strings.Repeat("c", 64)
	x, e := resolveAuthorCreateScope(source, target, run, nextObs)
	if e != nil {
		t.Fatal(e)
	}
	rec.Key = x.key
	rec.DefinitionDigest = "sha256:" + strings.Repeat("d", 64)
	b, e := canonicaljson.Marshal(rec)
	if e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(root, x.slot, b); e != nil {
		t.Fatal(e)
	}
	out, e = svc.ReadSkillAuthorTaskCreation(t.Context(), source, target, run, nextObs, d)
	if e != nil || out.Status != "reserved" || out.Current != nil {
		t.Fatalf("wrong task definition wrongly confirmed: %+v %v", out, e)
	}
}

func TestSkillAuthorCreateSlotPhysicalAlias(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	p := physical()
	source := filepath.Join(p, "OriginalSource")
	targetState := filepath.Join(p, "TargetState")
	for _, d := range []string{source, targetState} {
		if e := os.Mkdir(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	scope := TaskScope{Workspace: physical(), StateDir: targetState, Config: config.Defaults()}
	run := domain.NewRunID()
	obs := "sha256:" + strings.Repeat("a", 64)
	first, e := resolveAuthorCreateScope(source, scope, run, obs)
	if e != nil {
		t.Fatal(e)
	}
	// Copy/alternate source names cannot create another claim for the same globally unique observation in one target.
	copied, e := resolveAuthorCreateScope(physical(), scope, run, obs)
	if e != nil {
		t.Fatal(e)
	}
	if copied.slot != first.slot || copied.dir != first.dir || copied.key == first.key {
		t.Error("same original Run+command can acquire a second slot via alternate source")
	}
	for _, tc := range []struct{ name, source, target string }{{"source", filepath.Join(p, "originalsource"), targetState}, {"target", source, filepath.Join(p, "targetstate")}} {
		t.Run(tc.name, func(t *testing.T) {
			changed := scope
			changed.StateDir = tc.target
			if _, e := os.Stat(tc.source); e != nil {
				t.Skip("filesystem is case-sensitive")
			}
			if _, e := os.Stat(tc.target); e != nil {
				t.Skip("filesystem is case-sensitive")
			}
			s, e := resolveAuthorCreateScope(tc.source, changed, run, obs)
			if e != nil {
				t.Fatal(e)
			}
			if !os.SameFile(first.sourceInfo, s.sourceInfo) || !os.SameFile(first.stateInfo, s.stateInfo) {
				t.Fatal("test alias not the same actual physical directory")
			}
			if s.slot != first.slot || s.dir != first.dir || s.key == first.key {
				t.Error("physical directory alias minted another slot or erased original receipt binding")
			}
		})
	}
}
