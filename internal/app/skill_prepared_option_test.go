package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
)

func TestPreparedSkillOptionExactSelection(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	q := PreparedTaskSkillOptionQuery{WorkspaceHash: d, SourceStateDir: "/original/state", SourceTaskID: "task_1_ABCDEFGHIJKLMNOPQRSTUV", SourceTaskRevision: 4, SourceCriterionID: "check", TaskID: "task_2_ABCDEFGHIJKLMNOPQRSTUV", Options: PreparedTaskFirstStartOptions{Revision: 2, DefinitionRevision: 1, WorkflowID: workflow.ID("wf_reviewed_limit_" + strings.Repeat("b", 64))}}
	if !q.Valid() {
		t.Fatal("valid exact two tasks")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*PreparedTaskSkillOptionQuery)
	}{
		{"same task", func(q *PreparedTaskSkillOptionQuery) { q.TaskID = q.SourceTaskID }},
		{"wrong workspace digest", func(q *PreparedTaskSkillOptionQuery) { q.WorkspaceHash = "bad" }},
		{"noncanonical state", func(q *PreparedTaskSkillOptionQuery) { q.SourceStateDir = "/original/../state" }},
		{"source task malformed", func(q *PreparedTaskSkillOptionQuery) { q.SourceTaskID = "one" }},
		{"source rev zero", func(q *PreparedTaskSkillOptionQuery) { q.SourceTaskRevision = 0 }},
		{"source rev unsafe", func(q *PreparedTaskSkillOptionQuery) { q.SourceTaskRevision = 1 << 53 }},
		{"unsafe criterion", func(q *PreparedTaskSkillOptionQuery) { q.SourceCriterionID = "../other" }},
		{"current rev zero", func(q *PreparedTaskSkillOptionQuery) { q.Options.Revision = 0 }},
		{"current definition zero", func(q *PreparedTaskSkillOptionQuery) { q.Options.DefinitionRevision = 0 }},
		{"nonlimited workflow", func(q *PreparedTaskSkillOptionQuery) { q.Options.WorkflowID = "wf_1_ABCDEFGHIJKLMNOPQRSTUV" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			x := q
			tc.mutate(&x)
			if x.Valid() {
				t.Fatal("invalid exact selection accepted")
			}
		})
	}
	source := AcceptedManualSkillReuseReceipt{HistoricalOnly: true, EffectNotMeasured: true, Source: AcceptedTaskCriterion{WorkspaceHash: d, TaskID: q.SourceTaskID, TaskRevision: 4, CriterionID: "check"}, Name: "fixture", PackageDigest: d, SkillSHA256: d, PackageBytes: 14}
	target := PreparedTaskSkillStartReview{ReviewOnly: true, ReviewDigest: d, WorkspaceHash: d, TaskID: q.TaskID, PreparedRevision: 2, WorkflowID: q.Options.WorkflowID, DefinitionRevision: 1, Name: "fixture", PackageDigest: d, SkillSHA256: d, PackageFiles: 1, PackageBytes: 14}
	if !preparedSkillOptionMatches(q, source, target) {
		t.Fatal("exact pair rejected")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*AcceptedManualSkillReuseReceipt, *PreparedTaskSkillStartReview)
	}{
		{"not historical", func(s *AcceptedManualSkillReuseReceipt, _ *PreparedTaskSkillStartReview) { s.HistoricalOnly = false }},
		{"wrong original", func(s *AcceptedManualSkillReuseReceipt, _ *PreparedTaskSkillStartReview) { s.Source.TaskID = q.TaskID }},
		{"wrong name", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.Name = "other" }},
		{"wrong package", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) {
			v.PackageDigest = "sha256:" + strings.Repeat("b", 64)
		}},
		{"wrong raw", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) {
			v.SkillSHA256 = "sha256:" + strings.Repeat("c", 64)
		}},
		{"wrong bytes", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.PackageBytes++ }},
		{"wrong files", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.PackageFiles++ }},
		{"current scope", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.WorkspaceHash = "other" }},
		{"current task", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.TaskID = q.SourceTaskID }},
		{"current rev", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.PreparedRevision++ }},
		{"current workflow", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.WorkflowID = "other" }},
		{"current definition", func(_ *AcceptedManualSkillReuseReceipt, v *PreparedTaskSkillStartReview) { v.DefinitionRevision++ }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, v := source, target
			tc.mutate(&s, &v)
			if preparedSkillOptionMatches(q, s, v) {
				t.Fatal("wrong scope/package accepted")
			}
		})
	}
	raw, e := json.Marshal(PreparedTaskSkillOption{Source: source, Target: PreparedTaskSkillOptionTarget{Name: target.Name, PackageDigest: target.PackageDigest}})
	if e != nil || strings.Contains(string(raw), "review_digest") || strings.Contains(string(raw), "/original/state") {
		t.Fatal("option exposes start digest or path")
	}
}

func TestPreparedSkillOptionMissingScopeNoWrites(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, state, old := physical(), physical(), physical()
	cfg := config.Defaults()
	h, e := WorkspaceHash(ws, cfg)
	if e != nil {
		t.Fatal(e)
	}
	q := PreparedTaskSkillOptionQuery{WorkspaceHash: h, SourceStateDir: old, SourceTaskID: "task_1_ABCDEFGHIJKLMNOPQRSTUV", SourceTaskRevision: 4, SourceCriterionID: "check", TaskID: "task_2_ABCDEFGHIJKLMNOPQRSTUV", Options: PreparedTaskFirstStartOptions{Revision: 2, DefinitionRevision: 1, WorkflowID: workflow.ID("wf_reviewed_limit_" + strings.Repeat("b", 64))}}
	if !q.Valid() {
		t.Fatal("bad fixture")
	}
	if v, e := (Service{}).ReviewPreparedTaskSkillOptionFromAccepted(context.Background(), TaskScope{Workspace: ws, StateDir: state, Config: cfg}, q); e == nil || v.Version != 0 {
		t.Fatal("missing original gave option")
	}
	for _, p := range []string{ws, state, old} {
		if files, e := os.ReadDir(p); e != nil || len(files) != 0 {
			t.Fatal("option lookup created files", e)
		}
	}
}
