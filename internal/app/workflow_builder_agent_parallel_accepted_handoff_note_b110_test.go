package app

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func b110HandoffNoteFixture(t *testing.T, answer, note string) (BuilderAgentParallelAcceptedHandoffSourceV1, workflow.BuilderAgentParallelHumanDecisionV1) {
	t.Helper()
	source := BuilderAgentParallelAcceptedHandoffSourceV1{
		WorkspaceHash: workflow.BuilderAgentParallelGoalDigestV1("synthetic-source"),
		WorkflowID:    workflow.ID("fixture-id"), LaunchID: "fixture-launch",
		RootClaimHash: strings.Repeat("a", 64), JoinClaimHash: strings.Repeat("b", 64), DecisionHeadHash: strings.Repeat("c", 64),
		Join: workflow.BuilderAgentParallelAnswerProofV1{StepID: "join", RunID: domain.NewRunID(), Sequence: 10, EventHash: strings.Repeat("d", 64), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer), AnswerBytes: int64(len(answer))},
	}
	at := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	decision := workflow.BuilderAgentParallelHumanDecisionV1{JoinClaimHash: source.JoinClaimHash, Join: source.Join, HumanStepID: "human", Decision: "accepted", Actor: "human", Note: note, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	var e error
	decision.ReviewDigest, e = workflow.BuilderAgentParallelHumanReviewDigestV1(source.WorkspaceHash, decision)
	if e != nil {
		t.Fatal(e)
	}
	source.DecisionReviewDigest = decision.ReviewDigest
	return source, decision
}

func TestBuilderAcceptedHandoffHumanNoteB110Exact(t *testing.T) {
	answer := "Model reported two findings. The second remains uncertain."
	note := "Correction: the first finding remains a hypothesis; do not treat the second as verified."
	source, decision := b110HandoffNoteFixture(t, answer, note)
	old, e := buildBuilderParallelAcceptedHandoffV1(source, answer)
	if e != nil {
		t.Fatal(e)
	}
	legacy, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(source, answer, &decision, BuilderAgentParallelAcceptedHandoffOptionsV1{})
	if e != nil {
		t.Fatal(e)
	}
	before, _ := json.Marshal(old)
	after, _ := json.Marshal(legacy)
	if !bytes.Equal(before, after) || bytes.Contains(after, []byte("include_human_review_note")) || strings.Contains(legacy.TaskProgressSummary, note) {
		t.Fatal("legacy handoff bytes or scope changed")
	}
	opt := BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: true}
	v, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(source, answer, &decision, opt)
	if e != nil || !v.ReviewOnly || v.Status != "reviewed_input_only" || v.Authorization != "none" || !v.IncludeHumanReviewNote ||
		v.Source != source || v.SummaryDigest == old.SummaryDigest || v.SummaryDigest != workflow.BuilderAgentParallelGoalDigestV1(v.TaskProgressSummary) ||
		v.SummaryBytes != int64(len(v.TaskProgressSummary)) {
		t.Fatal("wrong new historical summary", e)
	}
	prefix := builderAcceptedHandoffPrefixForV1(true)
	if prefix != builderAcceptedHandoffWithHumanNotePrefixV1 || !strings.HasPrefix(v.TaskProgressSummary, prefix) || builderAcceptedHandoffPrefixForV1(false) != builderAcceptedHandoffPrefixV1 ||
		!strings.Contains(prefix, "以原人工审阅备注的更正为优先") || !strings.Contains(prefix, "不是独立验证结果") || !strings.Contains(prefix, "执行授权") {
		t.Fatal("wrong versioned source label")
	}
	raw := strings.TrimPrefix(v.TaskProgressSummary, prefix)
	var fields map[string]json.RawMessage
	if json.Unmarshal([]byte(raw), &fields) != nil || len(fields) != 4 {
		t.Fatal("unexpected summary members")
	}
	var got struct {
		Kind            string                                      `json:"kind"`
		Source          BuilderAgentParallelAcceptedHandoffSourceV1 `json:"source"`
		Answer          string                                      `json:"answer"`
		HumanReviewNote string                                      `json:"human_review_note"`
	}
	if json.Unmarshal([]byte(raw), &got) != nil || got.Kind != "accepted_builder_join_data_with_human_note_v1" || got.Source != source || got.Answer != answer || got.HumanReviewNote != note {
		t.Fatal("model answer or original note altered")
	}
	canonical, e := canonicaljson.Marshal(got)
	if e != nil || string(canonical) != raw {
		t.Fatal("summary not canonical")
	}
	if repeat, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(source, answer, &decision, opt); e != nil || repeat != v {
		t.Fatal("same original evidence not deterministic")
	}
}

func TestBuilderAcceptedHandoffHumanNoteB110TamperAndBounds(t *testing.T) {
	answer := "Recorded model output"
	note := "Original human correction"
	source, decision := b110HandoffNoteFixture(t, answer, note)
	opt := BuilderAgentParallelAcceptedHandoffOptionsV1{IncludeHumanReviewNote: true}
	reject := func(s BuilderAgentParallelAcceptedHandoffSourceV1, a string, d *workflow.BuilderAgentParallelHumanDecisionV1) {
		t.Helper()
		if v, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(s, a, d, opt); e == nil || v != (BuilderAgentParallelAcceptedHandoffV1{}) {
			t.Fatal("wrong original note or scope accepted")
		}
	}
	reject(source, answer, nil)
	reject(source, answer+" altered", &decision)
	changed := decision
	changed.Note += " changed"
	reject(source, answer, &changed)
	changed.ReviewDigest, _ = workflow.BuilderAgentParallelHumanReviewDigestV1(source.WorkspaceHash, changed)
	reject(source, answer, &changed) // independently rehashed note is not the source decision.
	for _, mutate := range []func(*workflow.BuilderAgentParallelHumanDecisionV1){
		func(d *workflow.BuilderAgentParallelHumanDecisionV1) { d.Actor = "machine" },
		func(d *workflow.BuilderAgentParallelHumanDecisionV1) { d.Decision = "rejected" },
		func(d *workflow.BuilderAgentParallelHumanDecisionV1) { d.JoinClaimHash = strings.Repeat("e", 64) },
		func(d *workflow.BuilderAgentParallelHumanDecisionV1) { d.Join.RunID = domain.NewRunID() },
	} {
		x := decision
		mutate(&x)
		x.ReviewDigest, _ = workflow.BuilderAgentParallelHumanReviewDigestV1(source.WorkspaceHash, x)
		s := source
		s.DecisionReviewDigest = x.ReviewDigest
		reject(s, answer, &x)
	}
	for _, bad := range []string{"", " padded", "bad\nline", "bad\u200eline", "\xff", strings.Repeat("中", 171), "API_KEY=abcdefghijklmnop"} {
		s, d := b110HandoffNoteFixture(t, answer, bad)
		reject(s, answer, &d)
	}
	good := strings.Repeat("x", 512)
	s, d := b110HandoffNoteFixture(t, answer, good)
	if _, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(s, answer, &d, opt); e != nil {
		t.Fatal("exact 512-byte note rejected", e)
	}
	// The complete canonical summary, including both fields, must fit intact.
	makeSummary := func(n int) (BuilderAgentParallelAcceptedHandoffSourceV1, workflow.BuilderAgentParallelHumanDecisionV1, string) {
		a := strings.Repeat("x", n)
		src, dec := b110HandoffNoteFixture(t, a, note)
		return src, dec, a
	}
	s, d, a := makeSummary(6000)
	v, e := buildBuilderParallelAcceptedHandoffWithOptionsV1(s, a, &d, opt)
	if e != nil {
		t.Fatal("cap fixture", e)
	}
	exact := 6000 + BuilderAgentParallelAcceptedHandoffMaxBytesV1 - int(v.SummaryBytes)
	s, d, a = makeSummary(exact)
	v, e = buildBuilderParallelAcceptedHandoffWithOptionsV1(s, a, &d, opt)
	if e != nil || v.SummaryBytes != BuilderAgentParallelAcceptedHandoffMaxBytesV1 {
		t.Fatal("exact summary cap rejected", e)
	}
	s, d, a = makeSummary(exact + 1)
	reject(s, a, &d)
}

// This fixture exercises only the original physical metadata pin gate; actual
// checkpointed SQLite replay and exact SHM/WAL bytes are covered by the
// independent B110 physical CLI integration.
func TestBuilderAcceptedHandoffHumanNoteB110ColdPins(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("strict historical private inode metadata unsupported")
	}
	for _, tt := range []struct {
		name   string
		change func(*testing.T, string)
	}{
		{"nonempty-wal", func(t *testing.T, leaf string) {
			if e := os.WriteFile(filepath.Join(leaf, "runs.db-wal"), []byte("pending"), 0600); e != nil {
				t.Fatal(e)
			}
		}},
		{"rollback-journal", func(t *testing.T, leaf string) {
			if e := os.WriteFile(filepath.Join(leaf, "workflow.db-journal"), nil, 0600); e != nil {
				t.Fatal(e)
			}
		}},
		{"same-size-db-replacement", func(t *testing.T, leaf string) {
			tmp := filepath.Join(leaf, "replacement")
			if e := os.WriteFile(tmp, []byte("fixture db"), 0644); e != nil {
				t.Fatal(e)
			}
			if e := os.Rename(tmp, filepath.Join(leaf, "runs.db")); e != nil {
				t.Fatal(e)
			}
		}},
		{"shm-changed", func(t *testing.T, leaf string) {
			if e := os.WriteFile(filepath.Join(leaf, "runs.db-shm"), []byte("changed shm"), 0600); e != nil {
				t.Fatal(e)
			}
		}},
		{"sidecar-hardlink", func(t *testing.T, leaf string) {
			p := filepath.Join(leaf, "runs.db-shm")
			if e := os.Link(p, filepath.Join(leaf, "duplicate-shm")); e != nil {
				t.Fatal(e)
			}
		}},
		{"missing-db", func(t *testing.T, leaf string) {
			if e := os.Remove(filepath.Join(leaf, "workflow.db")); e != nil {
				t.Fatal(e)
			}
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dir := func() string {
				p, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Chmod(p, 0700); e != nil {
					t.Fatal(e)
				}
				return p
			}
			input := WorkflowScope{Workspace: dir(), StateDir: dir(), Config: config.Defaults()}
			scope, e := resolveBuilderParallelScopeV1(input)
			if e != nil {
				t.Fatal(e)
			}
			leaf := filepath.Dir(workflowDBPath(scope.scope.StateDir, scope.hash))
			if e = os.MkdirAll(leaf, 0700); e != nil {
				t.Fatal(e)
			}
			for _, name := range []string{"runs.db", "workflow.db"} {
				if e = os.WriteFile(filepath.Join(leaf, name), []byte("fixture db"), 0644); e != nil {
					t.Fatal(e)
				}
			}
			if e = os.WriteFile(filepath.Join(leaf, "runs.db-wal"), nil, 0600); e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(filepath.Join(leaf, "runs.db-shm"), []byte("fixture shm"), 0600); e != nil {
				t.Fatal(e)
			}
			c, e := openBuilderAcceptedHandoffColdV1(t.Context(), scope)
			if e != nil {
				t.Fatal("metadata fixture", e)
			}
			defer c.anchor.close()
			if !c.stable(t.Context()) || len(c.files) != 8 {
				t.Fatal("original checkpointed fixture not pinned")
			}
			tt.change(t, leaf)
			if c.stable(t.Context()) {
				t.Fatal("changed original cold file accepted")
			}
			if tt.name == "nonempty-wal" || tt.name == "rollback-journal" || tt.name == "sidecar-hardlink" || tt.name == "missing-db" {
				if fresh, e := openBuilderAcceptedHandoffColdV1(t.Context(), scope); e == nil {
					fresh.anchor.close()
					t.Fatal("new cold snapshot accepted unsafe or incomplete sidecar/database")
				}
			}
		})
	}
}
