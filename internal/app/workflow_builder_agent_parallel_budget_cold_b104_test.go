package app

import (
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// The synthetic journal is a genuine hash-chained, replayable history with
// original domain claim and frozen config/link artifacts. It models an
// impossible-under-the-current-guard historical over-budget prefix, not a
// physical tool execution or a trusted provider result.
func TestBuilderParallelBudgetColdReplayB104(t *testing.T) {
	ctx := t.Context()
	base := withTestProvider(config.Defaults())
	base.Provider.Admission = config.ProviderAdmissionRequired
	base.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	base.Budget.MaxTurns, base.Budget.MaxToolCalls = 4, 6
	budget := &workflow.BuilderAgentParallelBudgetV1{RootMaxTurns: 4, RootMaxToolCalls: 6, TotalMaxModelRequests: 9}
	cfg, err := builderParallelConfigWithBudgetV1(base, budget)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: workspace, StateDir: state, Config: base})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	raw := []byte(`{"name":"Cold budget","nodes":[{"id":"east","kind":"analyse","goal":"Read east"},{"id":"west","kind":"analyse","goal":"Read west"},{"id":"join","kind":"summarize","goal":"Combine verified observations","depends_on":["east","west"]},{"id":"human","kind":"human","goal":"Human checks","depends_on":["join"]}]}`)
	draft, err := workflow.ReviewBuilderDraft(s.hash, "Independent cold budget fixture", raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, arm := range []string{"tools", "turns"} {
		t.Run(arm, func(t *testing.T) {
			c := workflow.BuilderAgentParallelRootsClaimV1{LaunchID: "budget-cold-" + arm, DraftID: "budget-fixture", DraftRevision: 1, DraftDigest: draft.Digest, IntentDigest: draft.IntentDigest, Draft: draft.Draft, ScopeDigest: s.digest, ConfigFingerprint: base.Fingerprint(), WorkerConfigFingerprint: cfg.Fingerprint(), AdmissionDigest: workflow.BuilderAgentParallelGoalDigestV1("synthetic admission fixture"), ProviderPreset: "fixture", ReviewedAt: now.Format(time.RFC3339Nano), ValidUntil: now.Add(5 * time.Minute).Format(time.RFC3339Nano), MaxWallSeconds: 180, Budget: budget}
			rootClaim := func(i int, max uint64) workflow.BuilderAgentParallelRootClaimV1 {
				n := draft.Draft.Nodes[i]
				return workflow.BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: max}
			}
			c.Claims[0], c.Claims[1] = rootClaim(0, 4), rootClaim(1, 4)
			c.AutoJoin = &workflow.BuilderAgentParallelAutoJoinPermitV1{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: now.Add(180 * time.Second).Format(time.RFC3339Nano), TotalMaxModelRequests: 9, Join: rootClaim(2, 1)}
			c.ReviewDigest, err = workflow.BuilderAgentParallelReviewDigestV1(s.hash, c)
			if err != nil {
				t.Fatal(err)
			}
			wfEvent, err := workflow.NewBuilderAgentParallelRootsEventV1(s.hash, c, now)
			if err != nil {
				t.Fatal(err)
			}
			r, err := workflow.ProjectBuilderAgentParallelRootsV1([]workflow.Event{wfEvent})
			if err != nil {
				t.Fatal(err)
			}
			art, err := openArtifactStore(state, s.hash, cfg.Output)
			if err != nil {
				t.Fatal(err)
			}
			link, err := canonicaljson.Marshal(builderParallelLink(r, 0))
			if err != nil {
				t.Fatal(err)
			}
			taskRef, err := art.Put(link, builderParallelRootMediaV1)
			if err != nil {
				t.Fatal(err)
			}
			taskRef.TruncatedPreview = ""
			configRef := putTestFrozenRunConfig(t, state, s.hash, cfg)
			j, err := openJournal(state, s.hash)
			if err != nil {
				t.Fatal(err)
			}
			defer j.Close()
			root := c.Claims[0]
			seq := uint64(0)
			add := func(kind domain.EventType, turn *domain.TurnID, op *domain.OperationID, attempt *domain.AttemptID, payload any) {
				t.Helper()
				d := domain.EventDraft{RunID: root.RunID, WorkspaceHash: s.hash, Type: kind, TurnID: turn, OperationID: op, AttemptID: attempt}
				if kind == domain.EventRunCreated {
					d.EventID = root.CreationEventID
				}
				if payload != nil {
					d.Payload = contract.MustEncodeRedactedJSON(payload)
				}
				if _, e := j.Append(ctx, seq, d); e != nil {
					t.Fatalf("append %s: %v", kind, e)
				}
				seq++
			}
			add(domain.EventRunCreated, nil, nil, nil, map[string]any{"task": draft.Draft.Nodes[0].Goal, "workspace": workspace, "session_id": root.SessionID, "config_fingerprint": cfg.Fingerprint(), "config_ref": configRef, "task_ref": taskRef, "workflow_max_model_requests": root.Allowance})
			add(domain.EventRunStarted, nil, nil, nil, nil)
			check := func(wantValid bool, attempts, reads int) {
				t.Helper()
				events, e := j.Load(ctx, root.RunID)
				if e != nil || uint64(len(events)) != seq {
					t.Fatal("cold journal", e)
				}
				p, e := domain.Replay(events)
				if e != nil || p.State != domain.RunRunning || checkFrozenRunContract(events, state, s.hash) != nil || checkRunArtifactReferences(events, state, s.hash) != nil {
					t.Fatal("invalid test journal/artifacts", p.State, e)
				}
				v, _, e := validateBuilderParallelRootV1(s, r, 0, events)
				if wantValid {
					if e != nil || v.Status != "run_unconfirmed" || v.ModelAttempts != attempts || v.Reads != reads {
						t.Fatal("valid cold original", v, e)
					}
				} else if !errors.Is(e, ErrStateCorrupt) || v.Status != "reserved_unconfirmed" {
					t.Fatal("over-budget original passed cold proof", v, e)
				}
			}
			openTurn := func(n int) domain.TurnID {
				id := domain.NewTurnID()
				add(domain.EventTurnOpened, &id, nil, nil, map[string]int{"turn": n})
				return id
			}
			startModel := func(turn domain.TurnID) domain.AttemptID {
				a := domain.NewAttemptID()
				add(domain.EventModelRequestStarted, &turn, nil, &a, map[string]string{"provider": "fixture", "model": cfg.Provider.Model})
				return a
			}
			closeTurn := func(turn domain.TurnID) {
				add(domain.EventTurnClosed, &turn, nil, nil, domain.TurnClosedPayload{Outcome: "continue"})
			}
			if arm == "turns" {
				for n := 1; n <= 4; n++ {
					id := openTurn(n)
					a := startModel(id)
					callID := fmt.Sprintf("fixture-%d", n)
					args := map[string]string{"path": fmt.Sprintf("fixture-%d.txt", n)}
					call := map[string]any{"id": callID, "name": "read_file", "arguments": args}
					add(domain.EventModelResponseFinished, &id, nil, &a, map[string]any{"tool_calls": []map[string]any{call}, "stop_reason": "tool_calls"})
					op := domain.NewOperationID()
					add(domain.EventToolCallProposed, &id, &op, nil, map[string]any{"call_id": callID, "tool_name": "read_file", "arguments": args})
					add(domain.EventPolicyDecided, &id, &op, nil, map[string]string{"effect": "allow", "fingerprint": workflow.BuilderAgentParallelGoalDigestV1("synthetic read policy")})
					add(domain.EventOperationStarted, &id, &op, nil, map[string]string{"tool_name": "read_file", "side_effect_class": "none"})
					add(domain.EventOperationSucceeded, &id, &op, nil, map[string]any{"tool_name": "read_file", "result": map[string]bool{"ok": true}})
					add(domain.EventToolResultAppended, &id, &op, nil, map[string]bool{"ok": true})
					closeTurn(id)
				}
				check(true, 4, 4)
				id := openTurn(5)
				check(false, 4, 4)
				_ = startModel(id)
				check(false, 5, 4)
				return
			}
			turn := openTurn(1)
			a := startModel(turn)
			calls := []map[string]any{}
			for n := 1; n <= 7; n++ {
				calls = append(calls, map[string]any{"id": fmt.Sprintf("fixture-%d", n), "name": "read_file", "arguments": map[string]string{"path": fmt.Sprintf("fixture-%d.txt", n)}})
			}
			add(domain.EventModelResponseFinished, &turn, nil, &a, map[string]any{"tool_calls": calls, "stop_reason": "tool_calls"})
			for n, call := range calls {
				op := domain.NewOperationID()
				add(domain.EventToolCallProposed, &turn, &op, nil, map[string]any{"call_id": call["id"], "tool_name": "read_file", "arguments": call["arguments"]})
				add(domain.EventPolicyDecided, &turn, &op, nil, map[string]string{"effect": "allow", "fingerprint": workflow.BuilderAgentParallelGoalDigestV1("synthetic read policy")})
				add(domain.EventOperationStarted, &turn, &op, nil, map[string]string{"tool_name": "read_file", "side_effect_class": "none"})
				kind := domain.EventOperationSucceeded
				ok := n < 6
				if !ok {
					// At this prefix the seventh start is already an overrun,
					// even though only six previous reads succeeded.
					check(false, 1, 6)
					kind = domain.EventOperationFailed
				}
				add(kind, &turn, &op, nil, map[string]any{"tool_name": "read_file", "result": map[string]bool{"ok": ok}})
				add(domain.EventToolResultAppended, &turn, &op, nil, map[string]bool{"ok": ok})
				if n == 5 {
					check(true, 1, 6)
				}
			}
			check(false, 1, 6)
		})
	}
}
