package app

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestBuilderParallelTeamEvidenceB112ShapeAndBounds(t *testing.T) {
	for _, v := range []struct {
		ctx          context.Context
		launch, head string
	}{{nil, "fixture-launch", strings.Repeat("a", 64)}, {t.Context(), "../bad", strings.Repeat("a", 64)}, {t.Context(), "fixture-launch", "bad"}, {t.Context(), "fixture-launch", strings.Repeat("0", 64)}} {
		got, e := (Service{}).ReadBuilderParallelTeamEvidenceV1(v.ctx, WorkflowScope{}, v.launch, v.head)
		if e == nil || !reflect.DeepEqual(got, BuilderParallelTeamEvidenceV1{}) {
			t.Fatal("invalid original selection exported partial evidence", e)
		}
	}
	// A physically large checkpointed database must be refused before legacy
	// replay reads it. This size boundary must not silently truncate records.
	dir := t.TempDir()
	w, j := filepath.Join(dir, "workflow.db"), filepath.Join(dir, "runs.db")
	for _, path := range []string{w, j} {
		if e := os.WriteFile(path, []byte("fixture"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	sample := func() *builderAcceptedHandoffColdV1 {
		t.Helper()
		wi, e := os.Stat(w)
		if e != nil {
			t.Fatal(e)
		}
		ji, e := os.Stat(j)
		if e != nil {
			t.Fatal(e)
		}
		return &builderAcceptedHandoffColdV1{files: map[string]os.FileInfo{"workflow.db": wi, "runs.db": ji}}
	}
	if !boundedBuilderTeamEvidenceColdV1(sample()) {
		t.Fatal("in-bound fixture refused")
	}
	if e := os.Truncate(j, builderTeamEvidenceJournalMaxBytesV1+1); e != nil {
		t.Fatal(e)
	}
	if boundedBuilderTeamEvidenceColdV1(sample()) {
		t.Fatal("over-bound journal allowed")
	}
	if e := os.Truncate(j, builderTeamEvidenceJournalMaxBytesV1); e != nil {
		t.Fatal(e)
	}
	if e := os.Truncate(w, builderTeamEvidenceWorkflowMaxBytesV1); e != nil {
		t.Fatal(e)
	}
	if !boundedBuilderTeamEvidenceColdV1(sample()) {
		t.Fatal("exact maximum rejected")
	}
	if e := os.Truncate(w, builderTeamEvidenceWorkflowMaxBytesV1+1); e != nil {
		t.Fatal(e)
	}
	if boundedBuilderTeamEvidenceColdV1(sample()) {
		t.Fatal("over-bound workflow allowed")
	}
}

func TestBuilderParallelTeamEvidenceB112RecordedRefExact(t *testing.T) {
	expected := []byte("original canonical link")
	digest := workflow.BuilderAgentParallelGoalDigestV1(string(expected))
	good := fmt.Sprintf(`{"sha256":%q,"bytes":%d,"media_type":"text/plain","truncated_preview":""}`, digest, len(expected))
	if !builderTeamEvidenceRecordedRefV1(json.RawMessage(good), "text/plain", expected) ||
		!builderTeamEvidencePriorRefV1(0, nil, nil) || builderTeamEvidencePriorRefV1(0, json.RawMessage("null"), nil) ||
		builderTeamEvidencePriorRefV1(0, json.RawMessage(good), expected) || !builderTeamEvidencePriorRefV1(2, json.RawMessage(good), expected) ||
		builderTeamEvidencePriorRefV1(2, nil, expected) {
		t.Fatal("exact recorded ref refused")
	}
	for _, bad := range []string{
		strings.Replace(good, `"sha256"`, `"SHA256"`, 1),
		strings.Replace(good, `"sha256"`, fmt.Sprintf(`"SHA256":%q,"sha256"`, digest), 1),
		strings.Replace(good, `"sha256"`, fmt.Sprintf(`"sha256":%q,"sha256"`, digest), 1),
		strings.Replace(good, `"truncated_preview":""`, `"truncated_preview":null`, 1),
		strings.Replace(good, `,"truncated_preview":""`, "", 1),
		strings.Replace(good, `"text/plain"`, `"text/html"`, 1),
		strings.Replace(good, digest, strings.Repeat("a", 64), 1),
		strings.Replace(good, fmt.Sprintf(`"bytes":%d`, len(expected)), `"bytes":0`, 1),
		"null",
	} {
		if builderTeamEvidenceRecordedRefV1(json.RawMessage(bad), "text/plain", expected) {
			t.Fatal("ambiguous or mismatched recorded ref accepted")
		}
	}
}

func TestBuilderParallelTeamEvidenceB112OriginalWorkflow(t *testing.T) {
	service, scope, reviewFile, configFile, review, _, oldTrap := builderAutoJoinHostFixtureB111(t)
	const source = "fixture-private-body-not-report"
	const answer = "fixture-visible-answer-not-report"
	const note = "fixture-human-correction-not-report"
	if e := os.WriteFile(filepath.Join(scope.Workspace, "source.txt"), []byte(source), 0600); e != nil {
		t.Fatal(e)
	}
	var sends atomic.Int32
	service.NewProvider = func(config.Config) (ports.Provider, error) {
		return nativeChatTestProvider(func(_ context.Context, request ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			sends.Add(1)
			usage := ports.Usage{PromptTokens: 11, CompletionTokens: 2, TotalTokens: 13}
			hasToolResult := false
			for _, m := range request.Messages {
				if m.Role == "tool" {
					hasToolResult = true
				}
			}
			// Join has the same advertised readonly descriptors, but its original
			// permit forbids executing any tool. Distinguish its exact user goal.
			isJoin := len(request.Messages) > 0 && request.Messages[len(request.Messages)-1].Role == "user" && request.Messages[len(request.Messages)-1].Content == review.Claim.Draft.Nodes[2].Goal
			if !isJoin && len(request.Tools) > 0 && !hasToolResult {
				args, e := json.Marshal(map[string]any{"path": "source.txt", "offset": 0, "limit": len(source)})
				if e != nil {
					return e
				}
				if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "call_fixture", Name: "read_file", Arguments: args}}); e != nil {
					return e
				}
				if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &usage}); e != nil {
					return e
				}
				return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "tool_calls"})
			}
			if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: answer}); e != nil {
				return e
			}
			if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &usage}); e != nil {
				return e
			}
			return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
		}), nil
	}
	ctx := t.Context()
	launch := review.Claim.LaunchID
	waiting, e := service.StartBuilderAgentParallelAutoJoinV1(ctx, scope, review, review.Claim.ReviewDigest, nil)
	if e != nil || waiting.Status != "waiting_human" || waiting.Sequence != 2 || waiting.Join == nil || sends.Load() != 5 {
		t.Fatal("test-only synthetic actual workflow did not reach original human gate", waiting.Status, waiting.Sequence, sends.Load(), e)
	}
	check := func(v BuilderParallelTeamEvidenceV1, head string, seq uint64) {
		t.Helper()
		if !v.ReviewOnly || v.Authorization != "none" || v.LaunchID != launch || v.EventHash != head || v.Sequence != seq ||
			v.WorkflowID != waiting.WorkflowID || v.WorkspaceHash != waiting.WorkspaceHash || v.RootsReviewDigest != review.Claim.ReviewDigest ||
			!v.UsageComplete || v.Usage.ReportedAttempts != 5 || v.Usage.EstimatedAttempts != 0 || v.Usage.MissingAttempts != 0 ||
			v.Usage.ProviderReported.Input != 55 || v.Usage.ProviderReported.Output != 10 || v.Usage.ProviderReported.Total != 65 ||
			v.EvidenceKind != "recorded_event_chain_v1" || v.ArtifactEvidence != "not_checked" || v.TransportEvidence != "unavailable" || v.AutoJoin == nil || v.AutoJoin.TotalMaxModelRequests != review.Claim.AutoJoin.TotalMaxModelRequests {
			t.Fatal("incorrect cold report coordinates/usage", v.Status, v.Sequence, v.Usage)
		}
		for i, original := range [3]BuilderAgentParallelRootViewV1{waiting.Roots[0], waiting.Roots[1], *waiting.Join} {
			r := v.Runs[i]
			if r.RunID != original.RunID || r.EventHash != original.EventHash || r.Sequence != original.Sequence ||
				r.AnswerDigest != original.ResponseDigest || r.ModelAttempts != original.ModelAttempts || !r.PathsComplete {
				t.Fatal("changed original run coordinates", i, r.RunID)
			}
			if i < 2 && (r.StartedReads != 1 || r.SucceededReads != 1 || len(r.ReadPaths) != 1 || r.ReadPaths[0].Path != "source.txt" || r.ReadPaths[0].Status != "succeeded") {
				t.Fatal("root read path/count not verified", i, r.ReadPaths)
			}
			if i < 2 {
				meta := r.ReadPaths[0].RecordedRead
				if meta == nil || meta.FullFileSHA256 != workflow.BuilderAgentParallelGoalDigestV1(source) ||
					meta.TotalBytes != int64(len(source)) || meta.Offset != 0 || meta.Limit != int64(len(source)) || meta.Truncated {
					t.Fatal("original read metadata mismatch")
				}
			}
			if i == 2 && (r.StartedReads != 0 || r.SucceededReads != 0 || len(r.ReadPaths) != 0) {
				t.Fatal("join incorrectly reported reads")
			}
		}
		b, e := json.Marshal(v)
		if e != nil {
			t.Fatal(e)
		}
		for _, secret := range []string{source, answer, note, scope.Workspace, scope.StateDir, "Read source A", "synthetic-model", "SYNTHETIC_BUILDER_B111_KEY", "call_fixture"} {
			if strings.Contains(string(b), secret) {
				t.Fatal("raw source or prompt metadata leaked")
			}
		}
	}
	// No current config/provider is necessary for a cold historical read.
	coldScope := scope
	coldScope.Config = config.Defaults()
	report, e := service.ReadBuilderParallelTeamEvidenceV1(ctx, coldScope, launch, waiting.EventHash)
	if e != nil || report.Status != "waiting_human" || report.Decision != nil {
		t.Fatal("original waiting report failed", e)
	}
	check(report, waiting.EventHash, 2)
	decision, e := service.PreviewBuilderAgentParallelHumanV1(ctx, scope, launch, "accepted", note)
	if e != nil {
		t.Fatal(e)
	}
	accepted, e := service.DecideBuilderAgentParallelHumanV1(ctx, scope, launch, decision, decision.Decision.ReviewDigest)
	if e != nil || accepted.Status != "accepted" || accepted.Sequence != 3 {
		t.Fatal("explicit original human decision failed", e)
	}
	// Remove only the two synthetic caller files: the report must use original
	// frozen historical scope/Run evidence, not current review/config.
	if e = os.Remove(reviewFile); e != nil {
		t.Fatal(e)
	}
	if e = os.Remove(configFile); e != nil {
		t.Fatal(e)
	}
	s, e := resolveBuilderParallelScopeV1(coldScope)
	if e != nil {
		t.Fatal(e)
	}
	// The new endpoint intentionally checks only recorded hashes, NOT
	// referenced artifact bodies. Hide the original synthetic artifact root;
	// old execution/handoff proof is not claimed by this report.
	artifactPath := manifestArtifactRoot(scope.StateDir, s.hash)
	hidden := artifactPath + "-synthetic-hidden"
	if e := os.Rename(artifactPath, hidden); e != nil {
		t.Fatal("synthetic hide of artifact root", e)
	}
	defer func() {
		if e := os.Rename(hidden, artifactPath); e != nil {
			t.Error("restore synthetic fixture", e)
		}
	}()
	wfPath := workflowDBPath(scope.StateDir, s.hash)
	runPath := filepath.Join(filepath.Dir(wfPath), "runs.db")
	paths := []string{wfPath, runPath}
	before := map[string][]byte{}
	for _, p := range paths {
		b, e := os.ReadFile(p)
		if e != nil {
			t.Fatal(e)
		}
		before[p] = b
	}
	got, e := service.ReadBuilderParallelTeamEvidenceV1(ctx, coldScope, launch, accepted.EventHash)
	if e != nil || got.Status != "accepted" || got.Decision == nil || got.Decision.Actor != "human" || got.Decision.Decision != "accepted" || got.Decision.ReviewDigest != decision.Decision.ReviewDigest {
		t.Fatal("accepted report failed", e)
	}
	check(got, accepted.EventHash, 3)
	for _, q := range [][2]string{{launch, waiting.EventHash}, {launch, waiting.Roots[0].EventHash}, {"other-launch", accepted.EventHash}} {
		v, e := service.ReadBuilderParallelTeamEvidenceV1(ctx, coldScope, q[0], q[1])
		if e == nil || !reflect.DeepEqual(v, BuilderParallelTeamEvidenceV1{}) {
			t.Fatal("stale/wrong head exported data")
		}
	}
	for _, p := range paths {
		b, e := os.ReadFile(p)
		if e != nil || !reflect.DeepEqual(before[p], b) {
			t.Fatal("historical report modified original db", e)
		}
	}
	if sends.Load() != 5 || oldTrap.Load() != 0 {
		t.Fatal("unexpected additional model invocation")
	}
}
