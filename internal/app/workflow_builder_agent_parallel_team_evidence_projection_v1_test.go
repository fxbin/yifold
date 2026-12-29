package app

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

// Synthetic, genuine hash-chained replay fixture, not provider or filesystem evidence.
func builderParallelTeamEvidenceFixtureV1(t *testing.T, arm string) (BuilderAgentParallelRootViewV1, []domain.Event) {
	t.Helper()
	run := domain.NewRunID()
	var events []domain.Event
	add := func(kind domain.EventType, turn *domain.TurnID, op *domain.OperationID, attempt *domain.AttemptID, payload any) {
		t.Helper()
		raw, err := json.Marshal(payload)
		if payload == nil {
			raw = nil
		}
		if err != nil {
			t.Fatal(err)
		}
		previous := domain.GenesisHash
		if len(events) > 0 {
			previous = events[len(events)-1].EventHash
		}
		ev, err := domain.NewEvent(domain.EventDraft{RunID: run, WorkspaceHash: "synthetic-workspace", OccurredAt: time.Unix(int64(len(events)+1), 0), Type: kind, TurnID: turn, OperationID: op, AttemptID: attempt, Payload: raw}, uint64(len(events)+1), previous)
		if err != nil {
			t.Fatalf("create %s: %v", kind, err)
		}
		events = append(events, ev)
	}
	add(domain.EventRunCreated, nil, nil, nil, map[string]string{"task": "private-task-sentinel", "workspace": "."})
	add(domain.EventRunStarted, nil, nil, nil, nil)
	turn := domain.NewTurnID()
	add(domain.EventTurnOpened, &turn, nil, nil, nil)
	a := domain.NewAttemptID()
	add(domain.EventModelRequestStarted, &turn, nil, &a, map[string]string{"provider": "synthetic", "model": "fixture"})
	add(domain.EventModelRequestFailed, &turn, nil, &a, map[string]string{"error": "private-error-sentinel"})
	b := domain.NewAttemptID()
	add(domain.EventModelRequestStarted, &turn, nil, &b, map[string]string{"provider": "synthetic", "model": "fixture"})
	r := map[string]any{"text": "private-answer-sentinel", "usage": map[string]int{"prompt_tokens": 7, "completion_tokens": 3, "total_tokens": 10}}
	if arm == "missing" {
		r["usage"] = map[string]int{"prompt_tokens": 7, "completion_tokens": 3}
	}
	if arm == "inconsistent" {
		r["usage"] = map[string]int{"prompt_tokens": 7, "completion_tokens": 3, "total_tokens": 0}
	}
	endAttempt := b
	if arm == "wrong-attempt" {
		endAttempt = domain.NewAttemptID()
	}
	if arm == "duplicate" {
		endAttempt = a
	}
	type call struct{ tool, proposed, observed, status string }
	calls := []call{
		{"read_file", "src/main.go", "src/main.go", "succeeded"},
		{"read_file", "src/alias.go", "src/other.go", "succeeded"},
		{"read_file", "secret-token.txt", "secret-token.txt", "succeeded"},
		{"read_file", "missing.txt", "", "failed"},
		{"search_text", "private-query-sentinel", "", "succeeded"},
	}
	modelCalls := make([]map[string]any, 0, len(calls))
	for i, c := range calls {
		args := map[string]string{"path": c.proposed}
		if c.tool == "search_text" {
			args = map[string]string{"path": ".", "query": c.proposed}
		}
		modelCalls = append(modelCalls, map[string]any{"id": fmt.Sprintf("call-%d", i), "name": c.tool, "arguments": args})
	}
	modelCalls = append(modelCalls, map[string]any{"id": "denied", "name": "read_file", "arguments": map[string]string{"path": "never-started.txt"}})
	r["tool_calls"] = modelCalls
	add(domain.EventModelResponseFinished, &turn, nil, &endAttempt, r)
	reads := 0
	for i, c := range calls {
		op := domain.NewOperationID()
		args := modelCalls[i]["arguments"]
		add(domain.EventToolCallProposed, &turn, &op, nil, map[string]any{"call_id": fmt.Sprintf("call-%d", i), "tool_name": c.tool, "arguments": args})
		add(domain.EventPolicyDecided, &turn, &op, nil, map[string]string{"effect": "allow", "fingerprint": "sha256:synthetic"})
		tool := c.tool
		if arm == "wrong-tool" && i == 0 {
			tool = "list_files"
		}
		add(domain.EventOperationStarted, &turn, &op, nil, map[string]string{"tool_name": tool, "side_effect_class": "none"})
		eventKind := domain.EventOperationSucceeded
		ok := c.status == "succeeded"
		if !ok {
			eventKind = domain.EventOperationFailed
		} else {
			reads++
		}
		result := map[string]any{"ok": ok, "data": map[string]any{"path": c.observed, "content": "private-file-sentinel"}}
		if i == 0 {
			result = map[string]any{"ok": true, "code": "ok", "sha256": "sha256:" + strings.Repeat("a", 64), "bytes": 20, "truncated": true,
				"data": map[string]any{"path": c.observed, "content": "private-file-sentinel", "total_bytes": 20, "offset": 2, "limit": 4}}
		}
		add(eventKind, &turn, &op, nil, map[string]any{"tool_name": c.tool, "result": result})
		add(domain.EventToolResultAppended, &turn, &op, nil, map[string]bool{"ok": ok})
	}
	// A proposed, denied operation with terminal failure is not an actual started read.
	op := domain.NewOperationID()
	add(domain.EventToolCallProposed, &turn, &op, nil, map[string]any{"call_id": "denied", "tool_name": "read_file", "arguments": map[string]string{"path": "never-started.txt"}})
	add(domain.EventPolicyDecided, &turn, &op, nil, map[string]string{"effect": "deny", "fingerprint": "sha256:synthetic"})
	add(domain.EventOperationFailed, &turn, &op, nil, map[string]any{"tool_name": "read_file", "result": map[string]bool{"ok": false}})
	add(domain.EventToolResultAppended, &turn, &op, nil, map[string]bool{"ok": false})
	add(domain.EventTurnClosed, &turn, nil, nil, map[string]string{"outcome": "continue"})
	turn2 := domain.NewTurnID()
	c := domain.NewAttemptID()
	add(domain.EventTurnOpened, &turn2, nil, nil, nil)
	add(domain.EventModelRequestStarted, &turn2, nil, &c, map[string]string{"provider": "synthetic", "model": "fixture"})
	add(domain.EventModelResponseFinished, &turn2, nil, &c, map[string]any{"text": "private-final-sentinel", "usage_estimated": true, "usage": map[string]int{"prompt_tokens": 99, "completion_tokens": 11, "total_tokens": 110}})
	add(domain.EventAssistantMessageAppended, &turn2, nil, nil, map[string]string{"text": "private-final-sentinel"})
	add(domain.EventVerificationStarted, &turn2, nil, nil, map[string]string{"verification_id": "fixture-verification"})
	add(domain.EventVerificationFinished, &turn2, nil, nil, map[string]any{"verification_id": "fixture-verification", "ok": false})
	add(domain.EventTurnClosed, &turn2, nil, nil, map[string]string{"outcome": "final"})
	add(domain.EventRunCompleted, nil, nil, nil, map[string]string{"final_response": "private-final-sentinel"})
	if _, err := domain.Replay(events); err != nil {
		t.Fatalf("synthetic fixture replay: %v", err)
	}
	last := events[len(events)-1]
	return BuilderAgentParallelRootViewV1{StepID: "analyse-a", RunID: run, Status: "succeeded", Sequence: last.Seq, EventHash: last.EventHash, ModelAttempts: 3, Reads: reads, ResponseDigest: workflow.BuilderAgentParallelGoalDigestV1("private-final-sentinel")}, events
}

func TestBuilderParallelTeamEvidenceProjectionB112(t *testing.T) {
	for _, arm := range []string{"positive", "missing", "inconsistent", "wrong-attempt", "duplicate", "wrong-tool", "wrong-head", "wrong-view-count", "wrong-response-digest", "oversized"} {
		t.Run(arm, func(t *testing.T) {
			view, events := builderParallelTeamEvidenceFixtureV1(t, arm)
			switch arm {
			case "wrong-head":
				view.EventHash = "different"
			case "wrong-view-count":
				view.Reads++
			case "wrong-response-digest":
				view.ResponseDigest = "different"
			case "oversized":
				events = append(events, make([]domain.Event, builderParallelTeamEvidenceMaxEventsV1)...)
				view.Sequence = events[len(events)-1].Seq
				view.EventHash = events[len(events)-1].EventHash
			}
			got, err := projectBuilderParallelTeamRunEvidenceV1(view, events)
			if arm != "positive" && arm != "missing" && arm != "inconsistent" {
				if err != ErrStateCorrupt {
					t.Fatalf("expected safe rejection, got %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantReported, wantMissing, wantTokens := 1, 1, BuilderParallelTeamTokenUsageV1{7, 3, 10}
			if arm != "positive" {
				wantReported, wantMissing, wantTokens = 0, 2, BuilderParallelTeamTokenUsageV1{}
			}
			if got.ModelAttempts != 3 || got.StartedReads != 5 || got.SucceededReads != 4 || got.Usage.ReportedAttempts != wantReported ||
				got.Usage.MissingAttempts != wantMissing || got.Usage.EstimatedAttempts != 1 || got.Usage.ProviderReported != wantTokens ||
				got.PathsComplete || len(got.ReadPaths) != 2 || got.ReadPaths[0].Path != "src/main.go" || got.ReadPaths[0].Status != "succeeded" ||
				got.ReadPaths[1].Path != "missing.txt" || got.ReadPaths[1].Status != "failed" {
				t.Fatalf("unexpected safe projection %+v", got)
			}
			if r := got.ReadPaths[0].RecordedRead; r == nil || r.FullFileSHA256 != "sha256:"+strings.Repeat("a", 64) || r.TotalBytes != 20 || r.Offset != 2 || r.Limit != 4 || !r.Truncated || got.ReadPaths[1].RecordedRead != nil {
				t.Fatal("recorded whole file evidence missing/mislabelled")
			}
			for _, row := range got.ReadPaths {
				start, end := events[row.StartedSequence-1], events[row.TerminalSequence-1]
				if start.Type != domain.EventOperationStarted || *start.OperationID != row.OperationID || *end.OperationID != row.OperationID {
					t.Fatal("unmatched row")
				}
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range []string{"private-", "secret-token", "alias.go", "other.go", "never-started", "query", "arguments", "content"} {
				if strings.Contains(string(raw), s) {
					t.Fatalf("unexpected disclosed field %s", s)
				}
			}
		})
	}
}

func TestBuilderParallelTeamEvidenceSafePathB112(t *testing.T) {
	for _, p := range []string{"src/read.go", "README.md", "nested/under_score-1.txt"} {
		raw, _ := json.Marshal(map[string]string{"path": p})
		if got := builderParallelTeamReadPathV1(raw); got != p {
			t.Fatalf("safe path lost: %s", p)
		}
	}
	for _, p := range []string{"", ".", "../file", "a/../file", "./a", "/tmp/file", "a//b", "a/", "a\\b", "a?x", "a*b", "a[xx]", "a=b", "a:b", "a%2fb", "a\nsecret", ".env", "a/.git/config", "a/[REDACTED]", "a/sk-abcdefghijklmnop", "a/api_key", "a/CON.txt", "a/LPT1.txt", "a/a.", "a/\u202e.txt", strings.Repeat("a", 513)} {
		raw, _ := json.Marshal(map[string]string{"path": p})
		if got := builderParallelTeamReadPathV1(raw); got != "" {
			t.Fatalf("unsafe path exposed: %q", p)
		}
	}
	for _, raw := range []string{`{"path":"x","path":"y"}`, `{"path":"x","query":"secret"}`, `{"path":null}`} {
		if got := builderParallelTeamReadPathV1([]byte(raw)); got != "" {
			t.Fatal("ambiguous arguments exposed")
		}
	}
}

func TestBuilderParallelTeamEvidenceRecordedReadB112(t *testing.T) {
	for _, arm := range []string{"tail", "offset-to-end", "empty", "absent", "invalid-digest", "wrong-size", "wrong-truncated", "wrong-path", "offset-overrun", "null-byte", "missing-limit", "path-alias", "duplicate-case-path"} {
		t.Run(arm, func(t *testing.T) {
			data := map[string]any{"path": "file.go", "total_bytes": 20, "offset": 2, "limit": 4}
			body := map[string]any{"ok": true, "code": "ok", "sha256": "sha256:" + strings.Repeat("b", 64), "bytes": 20, "truncated": true, "data": data}
			switch arm {
			case "offset-to-end":
				data["limit"] = 18
				body["truncated"] = false
			case "empty":
				data["total_bytes"], data["offset"], data["limit"], body["bytes"], body["truncated"] = 0, 0, 0, 0, false
			case "absent":
				delete(body, "sha256")
			case "invalid-digest":
				body["sha256"] = "private-key-sentinel"
			case "wrong-size":
				body["bytes"] = 21
			case "wrong-truncated":
				body["truncated"] = false
			case "wrong-path":
				data["path"] = "alias.go"
			case "offset-overrun":
				data["offset"] = 21
			case "null-byte":
				body["bytes"] = nil
			case "missing-limit":
				delete(data, "limit")
			case "path-alias":
				delete(data, "path")
				data["Path"] = "file.go"
			case "duplicate-case-path":
				data["Path"] = "other.go"
			}
			raw, _ := json.Marshal(body)
			op := builderParallelTeamOperationV1{path: "file.go"}
			got := builderParallelTeamObservedPathV1(raw, &op)
			want := arm == "tail" || arm == "offset-to-end" || arm == "empty"
			if got != (arm != "wrong-path" && arm != "path-alias" && arm != "duplicate-case-path") || (op.recorded != nil) != want {
				t.Fatalf("invalid path/metadata projection: got=%t metadata=%+v", got, op.recorded)
			}
			if arm == "offset-to-end" && (op.recorded.Offset != 2 || op.recorded.Truncated) {
				t.Fatal("tail truncation incorrectly treated as offset")
			}
		})
	}
}
