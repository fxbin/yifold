package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func approvalWaitFixtureB117(t *testing.T, scripted bool) (*Loop, RunInput, *memory.Journal, *countingExecTool, ports.Approval, domain.Event) {
	t.Helper()
	workspace, err := tools.NewWorkspace(t.TempDir(), nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	executor := &countingExecTool{}
	registry, err := tools.NewRegistry(executor)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := policy.New("ask", "ask", nil, tools.ApplyPatch{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	journal := memory.New()
	input := RunInput{RunID: domain.NewRunID(), WorkspaceHash: "workspace", Task: "fixed synthetic"}
	appendInitialRunningEvents(t, journal, input.RunID, input.Task)
	provider := &scriptedProvider{scripts: [][]ports.ModelEvent{
		{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "one", Name: "exec_command", Arguments: json.RawMessage(`{"argv":["verify"]}`)}}, {Kind: ports.Done}},
		{{Kind: ports.TextDelta, Text: "done"}, {Kind: ports.Done}},
	}}
	loop := &Loop{Journal: journal, Provider: provider, Tools: registry, Gate: gate, Model: "fake", MaxTurns: 5}
	if scripted {
		loop.Verification = []VerificationCommand{{ID: "check", Arguments: json.RawMessage(`{"argv":["verify"]}`)}}
		_, err = loop.RunScriptedToolPlan(context.Background(), input, ports.Approval{}, nil)
	} else {
		_, err = loop.Run(context.Background(), input)
	}
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) {
		t.Fatalf("expected Ask: %v", err)
	}
	events, err := journal.Load(context.Background(), input.RunID)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if last.Type != domain.EventApprovalRequested {
		t.Fatalf("tail=%s", last.Type)
	}
	return loop, input, journal, executor, ports.Approval{Fingerprint: waiting.Fingerprint, Approve: true}, last
}

func TestApprovalWaitCreditB117PersistsExactHostReceipt(t *testing.T) {
	for _, scripted := range []bool{false, true} {
		name := "worker"
		if scripted {
			name = "program"
		}
		t.Run(name, func(t *testing.T) {
			loop, input, journal, executor, approval, ask := approvalWaitFixtureB117(t, scripted)
			cutoff := time.Now().UTC()
			raw, err := json.Marshal(map[string]any{"ask_sequence": ask.Seq, "ask_event_hash": ask.EventHash, "cutoff_at": cutoff})
			if err != nil {
				t.Fatal(err)
			}
			loop.ApprovalWaitCreditEnabledV1 = true
			input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: cutoff}
			if scripted {
				_, err = loop.RunScriptedToolPlan(context.Background(), input, approval, nil)
			} else {
				_, err = loop.Resume(context.Background(), input, approval)
			}
			if err != nil {
				t.Fatal(err)
			}
			if executor.calls != 1 {
				t.Fatalf("execution count %d", executor.calls)
			}
			events, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			count := 0
			for _, event := range events {
				if event.Type == domain.EventApprovalGranted {
					count++
					var payload struct {
						Receipt json.RawMessage `json:"approval_wait_credit_v1"`
						Actor   string          `json:"actor"`
					}
					if err = json.Unmarshal(event.Payload, &payload); err != nil {
						t.Fatal(err)
					}
					if len(payload.Receipt) == 0 {
						t.Fatal("host approval wait credit not persisted")
					}
					var got, want map[string]any
					_ = json.Unmarshal(payload.Receipt, &got)
					_ = json.Unmarshal(raw, &want)
					if !reflect.DeepEqual(got, want) {
						t.Fatalf("credit=%v want %v", got, want)
					}
					if (!scripted && payload.Actor != "user") || (scripted && payload.Actor != "") {
						t.Fatalf("legacy actor changed %q", payload.Actor)
					}
				}
			}
			if count != 1 {
				t.Fatalf("grant count=%d", count)
			}
			if _, err = domain.Replay(events); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// All forged or unsolicited credits must leave the original Ask byte-for-byte intact.
func TestApprovalWaitCreditB117RejectsWrongInputsBeforeJournalChange(t *testing.T) {
	for _, tc := range []string{"missing", "default", "deny", "bad_sequence", "bad_hash", "before_ask", "future", "wrong_fingerprint", "wrong_workspace", "resume_from_mismatch", "wrong_route", "bounded_route", "start_route", "scripted_calls", "program_via_model_resume"} {
		t.Run(tc, func(t *testing.T) {
			scripted := tc == "scripted_calls" || tc == "program_via_model_resume"
			loop, input, journal, executor, approval, ask := approvalWaitFixtureB117(t, scripted)
			loop.ApprovalWaitCreditEnabledV1 = true
			input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: time.Now().UTC()}
			before, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "missing":
				input.ApprovalWaitCreditV1 = nil
			case "default":
				loop.ApprovalWaitCreditEnabledV1 = false
			case "deny":
				approval.Approve = false
			case "bad_sequence":
				input.ApprovalWaitCreditV1.AskSequence++
			case "bad_hash":
				input.ApprovalWaitCreditV1.AskEventHash = strings.Repeat("a", 64)
			case "before_ask":
				input.ApprovalWaitCreditV1.CutoffAt = ask.OccurredAt.Add(-time.Nanosecond)
			case "future":
				input.ApprovalWaitCreditV1.CutoffAt = time.Now().UTC().Add(time.Hour)
			case "wrong_fingerprint":
				approval.Fingerprint = "wrong"
			case "wrong_workspace":
				input.WorkspaceHash = "other"
			case "resume_from_mismatch":
				input.ResumeFromSeq = ask.Seq + 1
			}
			switch tc {
			case "wrong_route":
				_, err = loop.RunScriptedToolPlan(context.Background(), input, approval, nil)
			case "bounded_route":
				_, err = loop.ResumeBoundedApprovalV1(context.Background(), input, nil)
			case "start_route":
				_, err = loop.Run(context.Background(), input)
			case "scripted_calls":
				_, err = loop.RunScriptedToolPlan(context.Background(), input, approval, []ports.ToolCall{{ID: "bad", Name: "exec_command", Arguments: json.RawMessage(`{"argv":["verify"]}`)}})
			default:
				_, err = loop.Resume(context.Background(), input, approval)
			}
			if !errors.Is(err, errApprovalWaitCreditV1) {
				t.Fatalf("wrong input accepted or unexpectedly handled: %v", err)
			}
			after, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(before, after) || executor.calls != 0 {
				t.Fatalf("unexpected journal/physical change: %v %d", reflect.DeepEqual(before, after), executor.calls)
			}
		})
	}
}

func TestApprovalWaitCreditB117ExpiredAtPhysicalBoundary(t *testing.T) {
	for _, scripted := range []bool{false, true} {
		name := "worker"
		if scripted {
			name = "program"
		}
		t.Run(name, func(t *testing.T) {
			loop, input, journal, executor, approval, ask := approvalWaitFixtureB117(t, scripted)
			loop.ApprovalWaitCreditEnabledV1 = true
			input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: time.Now().UTC()}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			loop.OnEvent = func(event domain.Event) {
				if event.Type == domain.EventOperationStarted {
					cancel()
				}
			}
			var err error
			if scripted {
				_, err = loop.RunScriptedToolPlan(ctx, input, approval, nil)
			} else {
				_, err = loop.Resume(ctx, input, approval)
			}
			if err == nil || executor.calls != 0 {
				t.Fatalf("expired context invoked physical tool: err=%v calls=%d", err, executor.calls)
			}
			events, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if countEvent(events, domain.EventApprovalGranted) != 1 {
				t.Fatal("expected originally approved operation")
			}
			if countEvent(events, domain.EventOperationStarted) != 1 {
				t.Fatal("test never reached physical boundary")
			}
			if countEvent(events, domain.EventOperationSucceeded) != 0 {
				t.Fatal("cancelled operation forged success")
			}
		})
	}
}

func TestApprovalWaitCreditB117LegacyGrantBytesAndNoReplay(t *testing.T) {
	for _, scripted := range []bool{false, true} {
		name := "worker"
		if scripted {
			name = "program"
		}
		t.Run(name, func(t *testing.T) {
			loop, input, journal, executor, approval, ask := approvalWaitFixtureB117(t, scripted)
			var err error
			if scripted {
				_, err = loop.RunScriptedToolPlan(context.Background(), input, approval, nil)
			} else {
				_, err = loop.Resume(context.Background(), input, approval)
			}
			if err != nil {
				t.Fatal(err)
			}
			events, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			var grant domain.Event
			for _, event := range events {
				if event.Type == domain.EventApprovalGranted {
					grant = event
				}
			}
			want := map[string]any{"fingerprint": approval.Fingerprint, "payload_version": float64(1)}
			if !scripted {
				want["actor"] = "user"
			}
			var got map[string]any
			if err = json.Unmarshal(grant.Payload, &got); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Fatalf("legacy grant bytes/shape changed: got=%v want=%v", got, want)
			}
			loop.ApprovalWaitCreditEnabledV1 = true
			input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: time.Now().UTC()}
			if scripted {
				_, err = loop.RunScriptedToolPlan(context.Background(), input, approval, nil)
			} else {
				_, err = loop.Resume(context.Background(), input, approval)
			}
			if !errors.Is(err, errApprovalWaitCreditV1) {
				t.Fatalf("replayed exact old Ask accepted: %v", err)
			}
			after, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(events, after) || executor.calls != 1 {
				t.Fatal("replayed receipt changed completed run")
			}
		})
	}
}

func TestApprovalWaitCreditB117GenericScriptCannotMasqueradeAsWorker(t *testing.T) {
	_, loop, journal, _ := snapshotFixture(t, map[string]string{"note.txt": "original"}, "ask")
	loop.Provider = &scriptedProvider{}
	input := RunInput{RunID: domain.NewRunID(), WorkspaceHash: "workspace"}
	appendInitialRunningEvents(t, journal, input.RunID, "generic script")
	calls := scriptedCalls(fileHash(t, "original"))
	_, err := loop.RunScriptedToolPlan(context.Background(), input, ports.Approval{}, calls)
	var waiting *ports.WaitingApprovalError
	if !errors.As(err, &waiting) {
		t.Fatalf("expected Ask: %v", err)
	}
	events, err := journal.Load(context.Background(), input.RunID)
	if err != nil {
		t.Fatal(err)
	}
	ask := events[len(events)-1]
	loop.ApprovalWaitCreditEnabledV1 = true
	input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: time.Now().UTC()}
	approval := ports.Approval{Approve: true, Fingerprint: waiting.Fingerprint}
	if _, err = loop.Resume(context.Background(), input, approval); !errors.Is(err, errApprovalWaitCreditV1) {
		t.Fatalf("generic scripted tool admitted as Worker: %v", err)
	}
	after, err := journal.Load(context.Background(), input.RunID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(events, after) {
		t.Fatal("invalid route changed journal")
	}
}

func TestApprovalWaitCreditB117DeadlineAtPhysicalBoundary(t *testing.T) {
	for _, scripted := range []bool{false, true} {
		name := "worker"
		if scripted {
			name = "program"
		}
		t.Run(name, func(t *testing.T) {
			loop, input, journal, executor, approval, ask := approvalWaitFixtureB117(t, scripted)
			loop.ApprovalWaitCreditEnabledV1 = true
			input.ApprovalWaitCreditV1 = &domain.ApprovalWaitGrantV1{AskSequence: ask.Seq, AskEventHash: ask.EventHash, CutoffAt: time.Now().UTC()}
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			loop.OnEvent = func(event domain.Event) {
				if event.Type == domain.EventOperationStarted {
					<-ctx.Done()
				}
			}
			var err error
			if scripted {
				_, err = loop.RunScriptedToolPlan(ctx, input, approval, nil)
			} else {
				_, err = loop.Resume(ctx, input, approval)
			}
			if err == nil || ctx.Err() != context.DeadlineExceeded || executor.calls != 0 {
				t.Fatalf("expired deadline invoked physical tool: err=%v context=%v calls=%d", err, ctx.Err(), executor.calls)
			}
			events, err := journal.Load(context.Background(), input.RunID)
			if err != nil {
				t.Fatal(err)
			}
			if countEvent(events, domain.EventApprovalGranted) != 1 || countEvent(events, domain.EventOperationStarted) != 1 {
				t.Fatal("test never reached exact authorized physical boundary")
			}
			if countEvent(events, domain.EventOperationSucceeded) != 0 {
				t.Fatal("deadline forged success")
			}
		})
	}
}
