// loop_async_delegate_test.go 锁定异步委派在 Agent Loop 层的停靠、交付与
// 单写入者门禁：park 等待子完成或 steering、无活跃信号失败关闭、子终态摘要
// 一次性持久化交付（resume 回放不重复注入）、停靠期间父副作用工具拒绝且
// 开关关闭时行为不变。
package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	journalSQLite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

// asyncFixture 组装启用异步委派语义的最小 Loop 事实：已开启的运行、开放轮次
// 与可选的子事实，供停靠与交付路径直测。
type asyncFixture struct {
	journal *memory.Journal
	loop    *Loop
	runID   domain.RunID
}

// newAsyncFixture 建立运行事实并装配带制品库的 Loop。
func newAsyncFixture(t *testing.T) *asyncFixture {
	t.Helper()
	journal := memory.New()
	runID := domain.NewRunID()
	ctx := context.Background()
	seed := []domain.EventDraft{
		{RunID: runID, WorkspaceHash: "ws", Type: domain.EventRunCreated, Payload: json.RawMessage(`{"task":"parent","workspace":"/ws"}`)},
		{RunID: runID, WorkspaceHash: "ws", Type: domain.EventRunStarted},
	}
	for index, draft := range seed {
		if _, err := journal.Append(ctx, uint64(index), draft); err != nil {
			t.Fatal(err)
		}
	}
	store, err := artifact.New(filepath.Join(t.TempDir(), "artifacts"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	loop := &Loop{Journal: journal, Artifacts: store, Model: "fake", MaxTurns: 5}
	loop.steeringInbox = make(chan SteeringRequest, 8)
	loop.steeringConsumed = map[string]struct{}{}
	return &asyncFixture{journal: journal, loop: loop, runID: runID}
}

// appendEvent 追加一条父运行事件。
func (fixture *asyncFixture) appendEvent(t *testing.T, draft domain.EventDraft) {
	t.Helper()
	events, err := fixture.journal.Load(context.Background(), fixture.runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fixture.journal.Append(context.Background(), uint64(len(events)), draft); err != nil {
		t.Fatal(err)
	}
}

// openTurn 追加开放轮次并返回轮次标识。
func (fixture *asyncFixture) openTurn(t *testing.T) domain.TurnID {
	t.Helper()
	turnID := domain.NewTurnID()
	fixture.appendEvent(t, domain.EventDraft{RunID: fixture.runID, WorkspaceHash: "ws", Type: domain.EventTurnOpened, TurnID: &turnID, Payload: json.RawMessage(`{"turn":1}`)})
	return turnID
}

// appendChildFact 向父运行追加一个委派或完成事实（外部写入路径）。
func (fixture *asyncFixture) appendChildFact(t *testing.T, childRunID string, completed bool, outcome string) {
	t.Helper()
	if completed {
		fixture.appendEvent(t, domain.EventDraft{RunID: fixture.runID, WorkspaceHash: "ws", Type: domain.EventSubagentCompleted, Payload: mustJSON(map[string]any{"child_run_id": childRunID, "outcome": outcome})})
		return
	}
	fixture.appendEvent(t, domain.EventDraft{RunID: fixture.runID, WorkspaceHash: "ws", Type: domain.EventSubagentDelegated, Payload: mustJSON(map[string]any{"child_run_id": childRunID})})
}

// seedChildRun writes the same valid child ownership and closed verification
// facts expected from a normal terminal child Run.
func (fixture *asyncFixture) seedChildRun(t *testing.T, childRunID string, finalResponse string) {
	t.Helper()
	seedAsyncChildJournal(t, fixture.journal, fixture.runID, domain.RunID(childRunID), "ws", "ok", finalResponse, false)
}

func seedAsyncChildJournal(t *testing.T, journal ports.Journal, parent, child domain.RunID, workspace, outcome, detail string, telemetry bool) []domain.Event {
	t.Helper()
	turn := domain.NewTurnID()
	draft := func(kind domain.EventType, payload json.RawMessage, turnID *domain.TurnID) domain.EventDraft {
		return domain.EventDraft{RunID: child, WorkspaceHash: workspace, Type: kind, Payload: payload, TurnID: turnID}
	}
	seed := []domain.EventDraft{
		draft(domain.EventRunCreated, mustJSON(domain.RunCreatedPayload{Task: "child", Workspace: "/ws", ParentRunID: parent}), nil),
		draft(domain.EventRunStarted, nil, nil),
	}
	switch outcome {
	case "ok":
		seed = append(seed, draft(domain.EventTurnOpened, json.RawMessage(`{"turn":1}`), &turn), draft(domain.EventVerificationStarted, json.RawMessage(`{"verification_id":"verify-child"}`), &turn), draft(domain.EventVerificationFinished, mustJSON(domain.VerificationFinishedPayload{VerificationID: "verify-child", OK: true}), &turn), draft(domain.EventTurnClosed, mustJSON(domain.TurnClosedPayload{Outcome: "final"}), &turn), draft(domain.EventRunCompleted, mustJSON(map[string]any{"final_response": detail}), nil))
	case "failed":
		seed = append(seed, draft(domain.EventRunFailed, mustJSON(map[string]any{"error": detail, "error_class": "fixture_failure"}), nil))
	case "cancelled":
		seed = append(seed, draft(domain.EventRunCancelRequested, json.RawMessage(`{"cause":"user"}`), nil), draft(domain.EventRunCancelled, json.RawMessage(`{"cause":"user"}`), nil))
	case "running": // verified nonterminal history, never a terminal witness
	default:
		t.Fatalf("invalid fixture outcome %q", outcome)
	}
	if telemetry {
		seed = append(seed, draft(domain.EventModelRequestStarted, json.RawMessage(`{"provider":"fixture","model":"fixture"}`), nil))
	}
	for i, d := range seed {
		if _, err := journal.Append(context.Background(), uint64(i), d); err != nil {
			t.Fatal(err)
		}
	}
	events, err := journal.Load(context.Background(), child)
	if err != nil {
		t.Fatal(err)
	}
	childProjection, err := domain.Replay(events)
	if err != nil {
		t.Fatal(err)
	}
	if childProjection.ID != child || childProjection.ParentRunID != parent || childProjection.WorkspaceHash != workspace || childProjection.Terminal() != (outcome != "running") {
		t.Fatal("fixture child projection mismatch")
	}
	return events
}

// projection 重放父运行投影。
func (fixture *asyncFixture) projection(t *testing.T) domain.RunProjection {
	t.Helper()
	events, err := fixture.journal.Load(context.Background(), fixture.runID)
	if err != nil {
		t.Fatal(err)
	}
	projection, err := domain.Replay(events)
	if err != nil {
		t.Fatal(err)
	}
	return projection
}

// assertContinueTurnClose 断言父运行存在 outcome=continue 的轮次关闭事实。
func assertContinueTurnClose(t *testing.T, fixture *asyncFixture) {
	t.Helper()
	events, _ := fixture.journal.Load(context.Background(), fixture.runID)
	for _, event := range events {
		if event.Type != domain.EventTurnClosed {
			continue
		}
		var payload domain.TurnClosedPayload
		if json.Unmarshal(event.Payload, &payload) == nil && payload.Outcome == "continue" {
			return
		}
	}
	t.Fatal("expected a turn_closed fact with outcome continue")
}

// TestParkForPendingAsyncChildrenWakesOnChildSettle 锁定停靠唤醒：非终态子在
// 完成信号关闭后唤醒，停靠以 continue 关闭轮次并保留助手消息。等待停靠落盘
// 的 continue 轮次关闭事实后再收束子信号，保证时序确定。
func TestParkForPendingAsyncChildrenWakesOnChildSettle(t *testing.T) {
	fixture := newAsyncFixture(t)
	turnID := fixture.openTurn(t)
	childRunID := string(domain.NewRunID())
	fixture.appendChildFact(t, childRunID, false, "")
	fixture.loop.AsyncDelegateEnabled = true
	fixture.loop.AsyncChildren = NewAsyncChildSet()
	fixture.loop.AsyncChildren.Launch(childRunID)
	projection := fixture.projection(t)
	type parkOutcome struct {
		parked bool
		err    error
	}
	outcome := make(chan parkOutcome, 1)
	go func() {
		parked, err := fixture.loop.parkForPendingAsyncChildren(context.Background(), &projection, RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}, turnID, "等待子任务")
		outcome <- parkOutcome{parked: parked, err: err}
	}()
	waitForEvent(t, fixture, domain.EventTurnClosed)
	// 真实时序：子 goroutine 先完成回写（subagent_completed）再关闭完成信号。
	fixture.appendChildFact(t, childRunID, true, "ok")
	fixture.loop.AsyncChildren.Settle(childRunID)
	result := <-outcome
	if result.err != nil || !result.parked {
		t.Fatalf("park = parked:%v err:%v", result.parked, result.err)
	}
	assertContinueTurnClose(t, fixture)
}

// waitForEvent 轮询父 Journal 直至出现指定事件类型，超时失败。
func waitForEvent(t *testing.T, fixture *asyncFixture, eventType domain.EventType) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		events, err := fixture.journal.Load(context.Background(), fixture.runID)
		if err != nil {
			t.Fatal(err)
		}
		for _, event := range events {
			if event.Type == eventType {
				return
			}
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", eventType)
}

// TestParkForPendingAsyncChildrenWakesOnSteering 锁定停靠期间 steering 可投递：
// 收件箱到达即唤醒并回到安全点，父运行不被同步 Join 卡死。
func TestParkForPendingAsyncChildrenWakesOnSteering(t *testing.T) {
	fixture := newAsyncFixture(t)
	turnID := fixture.openTurn(t)
	childRunID := string(domain.NewRunID())
	fixture.appendChildFact(t, childRunID, false, "")
	fixture.loop.AsyncDelegateEnabled = true
	fixture.loop.AsyncChildren = NewAsyncChildSet()
	fixture.loop.AsyncChildren.Launch(childRunID)
	if err := fixture.loop.SubmitSteering(SteeringRequest{InputID: "steer-1", Content: "补充指导"}); err != nil {
		t.Fatal(err)
	}
	projection := fixture.projection(t)
	parked, err := fixture.loop.parkForPendingAsyncChildren(context.Background(), &projection, RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}, turnID, "等待子任务")
	if err != nil || !parked {
		t.Fatalf("park = parked:%v err:%v", parked, err)
	}
	fixture.loop.AsyncChildren.Settle(childRunID)
}

// TestParkForPendingAsyncChildrenFailsClosedWithoutLiveRunner 锁定失败关闭：
// 非终态子缺少本进程活跃信号（进程重启遗留或同步审批暂停子）时停靠失败关闭
// 并引导显式恢复，不轮询猜测子状态。
func TestParkForPendingAsyncChildrenFailsClosedWithoutLiveRunner(t *testing.T) {
	fixture := newAsyncFixture(t)
	turnID := fixture.openTurn(t)
	fixture.appendChildFact(t, string(domain.NewRunID()), false, "")
	fixture.loop.AsyncDelegateEnabled = true
	fixture.loop.AsyncChildren = NewAsyncChildSet()
	projection := fixture.projection(t)
	_, err := fixture.loop.parkForPendingAsyncChildren(context.Background(), &projection, RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}, turnID, "等待子任务")
	if err == nil || !strings.Contains(err.Error(), "no live runner") {
		t.Fatalf("park must fail closed with recovery guidance: %v", err)
	}
}

// settlingJournal 在父追加轮次关闭事实之后让子运行完成：完成事实写入父
// Journal，完成信号随即收束。用于确定性地复现父停靠再同步之后、查活跃信号
// 之前的那段竞态窗口——此时父的投影仍把子记作已委派未完成，子却已经收束。
type settlingJournal struct {
	*memory.Journal
	childRunID string
	children   *AsyncChildSet
	injected   bool
}

// Append 先按端口语义追加事件；父的轮次关闭事实落盘后立刻注入子完成。
func (journal *settlingJournal) Append(ctx context.Context, expectedSeq uint64, draft domain.EventDraft) (domain.Event, error) {
	event, err := journal.Journal.Append(ctx, expectedSeq, draft)
	if err != nil {
		return domain.Event{}, err
	}
	if journal.injected || draft.Type != domain.EventTurnClosed {
		return event, nil
	}
	journal.injected = true
	events, err := journal.Journal.Load(ctx, draft.RunID)
	if err != nil {
		return domain.Event{}, err
	}
	completed := domain.EventDraft{
		RunID:         draft.RunID,
		WorkspaceHash: draft.WorkspaceHash,
		Type:          domain.EventSubagentCompleted,
		Payload:       mustJSON(map[string]any{"child_run_id": journal.childRunID, "outcome": "ok"}),
	}
	if _, err := journal.Journal.Append(ctx, uint64(len(events)), completed); err != nil {
		return domain.Event{}, err
	}
	journal.children.Settle(journal.childRunID)
	return event, nil
}

// TestParkForPendingAsyncChildrenAbsorbsChildSettledBeforeLookup 锁定停靠竞态：
// 子运行在父再同步之后、查活跃信号之前完成（完成事实已落盘父 Journal、完成
// 信号已收束）时，停靠不得误判「无存活 runner」让父运行失败，而应再同步投影
// 后回到安全点交付子结果。
func TestParkForPendingAsyncChildrenAbsorbsChildSettledBeforeLookup(t *testing.T) {
	fixture := newAsyncFixture(t)
	turnID := fixture.openTurn(t)
	childRunID := string(domain.NewRunID())
	fixture.appendChildFact(t, childRunID, false, "")
	fixture.loop.AsyncDelegateEnabled = true
	children := NewAsyncChildSet()
	fixture.loop.AsyncChildren = children
	children.Launch(childRunID)
	journal := &settlingJournal{Journal: fixture.journal, childRunID: childRunID, children: children}
	fixture.loop.Journal = journal
	projection := fixture.projection(t)
	parked, err := fixture.loop.parkForPendingAsyncChildren(context.Background(), &projection, RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}, turnID, "等待子任务")
	if err != nil {
		t.Fatalf("park must not fail closed on a child that just settled: %v", err)
	}
	if !parked {
		t.Fatal("park must return to the safe point to deliver the settled child result")
	}
	if !journal.injected {
		t.Fatal("test must exercise the settle-before-lookup window")
	}
}

// TestDeliverCompletedAsyncChildrenPersistsSingleDelivery 锁定安全点交付：
// 已完成子以 steering submitted/consumed 对持久化一次，重复调用不重复注入；
// 消费去重表从事件重建（resume 口径）后仍不重复，消息重建按 kind 注入子
// 结果前缀。
func TestDeliverCompletedAsyncChildrenPersistsSingleDelivery(t *testing.T) {
	fixture := newAsyncFixture(t)
	childRunID := string(domain.NewRunID())
	fixture.appendChildFact(t, childRunID, false, "")
	fixture.appendChildFact(t, childRunID, true, "ok")
	fixture.seedChildRun(t, childRunID, "子任务已完成全部工作")
	fixture.loop.AsyncDelegateEnabled = true
	input := RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}
	projection := fixture.projection(t)
	messages, err := fixture.loop.deliverCompletedAsyncChildren(context.Background(), &projection, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || !strings.Contains(messages[0].Content, asyncChildResultMessagePrefix) || !strings.Contains(messages[0].Content, "子任务已完成全部工作") {
		t.Fatalf("delivered messages = %#v", messages)
	}
	second, err := fixture.loop.deliverCompletedAsyncChildren(context.Background(), &projection, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Fatalf("delivery must be idempotent, second = %#v", second)
	}
	events, _ := fixture.journal.Load(context.Background(), fixture.runID)
	submitted, consumed := 0, 0
	for _, event := range events {
		var payload struct {
			Kind string `json:"kind"`
		}
		if json.Unmarshal(event.Payload, &payload) != nil || payload.Kind != steeringKindSubagentResult {
			continue
		}
		switch event.Type {
		case domain.EventSteeringInputSubmitted:
			submitted++
		case domain.EventSteeringInputConsumed:
			consumed++
		}
	}
	if submitted != 1 || consumed != 1 {
		t.Fatalf("delivery facts submitted=%d consumed=%d, want 1/1", submitted, consumed)
	}
	fixture.loop.steeringConsumed = steeringConsumedFromEvents(events)
	replayed, err := fixture.loop.deliverCompletedAsyncChildren(context.Background(), &projection, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 0 {
		t.Fatalf("replayed delivery must stay empty, got %#v", replayed)
	}
	rebuilt, err := fixture.loop.rebuildMessagesFromEvents(events, "parent", false)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, message := range rebuilt {
		if strings.Contains(message.Content, asyncChildResultMessagePrefix) {
			found = true
		}
	}
	if !found {
		t.Fatalf("rebuilt messages must carry the subagent result summary: %#v", rebuilt)
	}
}

// sideEffectStubTool 是带副作用的可执行测试工具。
type sideEffectStubTool struct {
	calls int
}

func (tool *sideEffectStubTool) Spec() ports.ToolSpec {
	return ports.ToolSpec{Name: "exec_command", Parameters: json.RawMessage(`{"type":"object"}`)}
}

func (tool *sideEffectStubTool) SideEffect() contract.SideEffectClass {
	return contract.SideEffectProcess
}

func (tool *sideEffectStubTool) Execute(_ context.Context, _ json.RawMessage) contract.ToolResult {
	tool.calls++
	return contract.ToolSuccess(struct{}{}, "executed", 0, "", false)
}

// TestExecuteToolRefusesSideEffectWhileAsyncChildActive 锁定单写入者门禁：
// 异步子活跃期间父副作用类工具在操作启动前失败关闭（专用失败码、完整审计
// 链、不执行副作用），开关关闭时既有行为完全不变。
func TestExecuteToolRefusesSideEffectWhileAsyncChildActive(t *testing.T) {
	root := t.TempDir()
	workspace, err := tools.NewWorkspace(root, nil, 1024, 100, 4096)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := policy.New("allow", "allow", nil, tools.ApplyPatch{Workspace: workspace})
	if err != nil {
		t.Fatal(err)
	}
	for _, enabled := range []bool{true, false} {
		fixture := newAsyncFixture(t)
		tool := &sideEffectStubTool{}
		registry, err := tools.NewRegistry(tool)
		if err != nil {
			t.Fatal(err)
		}
		fixture.loop.Tools = registry
		fixture.loop.Gate = gate
		fixture.loop.AsyncDelegateEnabled = enabled
		turnID := fixture.openTurn(t)
		fixture.appendChildFact(t, string(domain.NewRunID()), false, "")
		call := ports.ToolCall{ID: "exec-1", Name: "exec_command", Arguments: json.RawMessage(`{"argv":["true"]}`)}
		projection := fixture.projection(t)
		result, err := fixture.loop.executeTool(context.Background(), &projection, RunInput{RunID: fixture.runID, WorkspaceHash: "ws"}, turnID, call)
		if err != nil {
			t.Fatal(err)
		}
		if enabled {
			if result.OK || result.Code != asyncChildWriterBlockedCode {
				t.Fatalf("side-effect call must fail closed while async child active: %+v", result)
			}
			if tool.calls != 0 {
				t.Fatal("refused side-effect tool must not execute")
			}
			continue
		}
		if !result.OK || tool.calls != 1 {
			t.Fatalf("disabled gate must keep existing behavior: %+v calls=%d", result, tool.calls)
		}
	}
}

// asyncSQLiteDeliveryJournal can inject just a delivery append interruption or
// a mismatched port response, without altering the production journal adapter.
type asyncSQLiteDeliveryJournal struct {
	ports.Journal
	child, foreign domain.RunID
	failConsume    bool
	childLoads     int
}

func (j *asyncSQLiteDeliveryJournal) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if id == j.child {
		j.childLoads++
		if j.foreign != "" {
			id = j.foreign
		}
	}
	return j.Journal.Load(ctx, id)
}
func (j *asyncSQLiteDeliveryJournal) Append(ctx context.Context, seq uint64, d domain.EventDraft) (domain.Event, error) {
	if j.failConsume && d.Type == domain.EventSteeringInputConsumed {
		j.failConsume = false
		return domain.Event{}, errAsyncDeliveryInterrupted
	}
	return j.Journal.Append(ctx, seq, d)
}

func TestAsyncChildFreshDeliveryVerifiesPersistedTerminal(t *testing.T) {
	for _, mode := range []string{"ok", "failed", "cancelled", "telemetry", "deleted_child", "corrupt_child", "wrong_parent", "wrong_workspace", "wrong_terminal", "nonterminal", "wrong_run"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			path := filepath.Join(t.TempDir(), "journal.db")
			journal, err := journalSQLite.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			parent, child := domain.NewRunID(), domain.NewRunID()
			childParent, childSpace, childOutcome, recordedOutcome := parent, "ws", "ok", "ok"
			switch mode {
			case "failed", "cancelled":
				childOutcome, recordedOutcome = mode, mode
			case "wrong_parent":
				childParent = domain.NewRunID()
			case "wrong_workspace":
				childSpace = "foreign-workspace"
			case "wrong_terminal":
				childOutcome = "failed"
			case "nonterminal":
				childOutcome = "running"
			}
			seed := []domain.EventDraft{
				{RunID: parent, WorkspaceHash: "ws", Type: domain.EventRunCreated, Payload: mustJSON(domain.RunCreatedPayload{Task: "parent", Workspace: "/ws"})},
				{RunID: parent, WorkspaceHash: "ws", Type: domain.EventRunStarted},
				{RunID: parent, WorkspaceHash: "ws", Type: domain.EventSubagentDelegated, Payload: mustJSON(map[string]any{"child_run_id": child})},
			}
			for i, d := range seed {
				if _, err := journal.Append(ctx, uint64(i), d); err != nil {
					t.Fatal(err)
				}
			}
			childEvents := seedAsyncChildJournal(t, journal, childParent, child, childSpace, childOutcome, "original terminal detail", mode == "telemetry")
			var foreign domain.RunID
			if mode == "wrong_run" {
				foreign = domain.NewRunID()
				seedAsyncChildJournal(t, journal, parent, foreign, "ws", "ok", "foreign terminal detail", false)
			}
			// The valid physical fixtures have a fully replayable child before the
			// independent parent completion fact. Identity/terminal mismatch cases
			// deliberately exercise inconsistent persisted history, not normal Notify.
			if _, err := journal.Append(ctx, uint64(len(seed)), domain.EventDraft{RunID: parent, WorkspaceHash: "ws", Type: domain.EventSubagentCompleted, Payload: mustJSON(map[string]any{"child_run_id": child, "outcome": recordedOutcome})}); err != nil {
				t.Fatal(err)
			}
			if err := journal.Close(); err != nil {
				t.Fatal(err)
			}
			if mode == "deleted_child" || mode == "corrupt_child" {
				db, err := sql.Open("sqlite", path)
				if err != nil {
					t.Fatal(err)
				}
				var result sql.Result
				if mode == "deleted_child" {
					result, err = db.ExecContext(ctx, "DELETE FROM events WHERE run_id = ?", child)
				} else {
					result, err = db.ExecContext(ctx, "UPDATE events SET payload_json = ? WHERE run_id = ? AND seq = ?", []byte(`{"payload_version":1,"final_response":"corrupted detail"}`), child, childEvents[len(childEvents)-1].Seq)
				}
				if err != nil {
					db.Close()
					t.Fatal(err)
				}
				rows, err := result.RowsAffected()
				if err != nil || rows == 0 {
					db.Close()
					t.Fatal("fault not physically applied", err)
				}
				if err := db.Close(); err != nil {
					t.Fatal(err)
				}
			}
			cold, err := journalSQLite.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer cold.Close()
			before, err := cold.Load(ctx, parent)
			if err != nil {
				t.Fatal(err)
			}
			p, err := domain.Replay(before)
			if err != nil {
				t.Fatal(err)
			}
			actualChild, err := cold.Load(ctx, child)
			if err != nil {
				t.Fatal(err)
			}
			if mode == "deleted_child" && len(actualChild) != 0 {
				t.Fatal("deleted child still present")
			}
			if mode == "corrupt_child" {
				if _, err := domain.Replay(actualChild); err == nil {
					t.Fatal("corrupt physical child still replays")
				}
			}
			artifacts, err := artifact.New(filepath.Join(t.TempDir(), "artifacts"), 1024)
			if err != nil {
				t.Fatal(err)
			}
			store := &asyncDeliveryCountStore{ArtifactStore: artifacts}
			wrapped := &asyncSQLiteDeliveryJournal{Journal: cold, child: child, foreign: foreign}
			loop := &Loop{Journal: wrapped, Artifacts: store, steeringConsumed: steeringConsumedFromEvents(before)}
			input := RunInput{RunID: parent, WorkspaceHash: "ws"}
			messages, err := loop.deliverCompletedAsyncChildren(ctx, &p, input, nil)
			after, loadErr := cold.Load(ctx, parent)
			if loadErr != nil {
				t.Fatal(loadErr)
			}
			valid := mode == "ok" || mode == "failed" || mode == "cancelled" || mode == "telemetry"
			if !valid {
				if err == nil || len(messages) != 0 || store.puts != 0 || wrapped.childLoads != 1 || !reflect.DeepEqual(before, after) {
					t.Fatalf("unverified child %s: messages=%d puts=%d loads=%d parent unchanged=%v error=%v", mode, len(messages), store.puts, wrapped.childLoads, reflect.DeepEqual(before, after), err)
				}
				t.Logf("physical/cold child %s blocked; original parent journal unchanged; zero submitted/consumed, artifact puts or messages", mode)
				return
			}
			want := asyncChildResultMessagePrefix + "child_run_id: " + string(child) + "\noutcome: " + recordedOutcome
			if mode != "cancelled" {
				want += "\nsummary: original terminal detail"
			}
			if mode == "failed" {
				want += " (fixture_failure)"
			}
			if err != nil || len(messages) != 1 || messages[0].Content != want || store.puts != 1 || wrapped.childLoads != 1 || len(after) != len(before)+2 || after[len(before)].Type != domain.EventSteeringInputSubmitted || after[len(before)+1].Type != domain.EventSteeringInputConsumed {
				t.Fatalf("valid terminal %s: messages=%#v puts=%d loads=%d events=%d error=%v", mode, messages, store.puts, wrapped.childLoads, len(after), err)
			}
			if _, err := domain.Replay(after); err != nil {
				t.Fatal(err)
			}
			second, err := loop.deliverCompletedAsyncChildren(ctx, &p, input, nil)
			if err != nil || len(second) != 0 || store.puts != 1 || wrapped.childLoads != 1 {
				t.Fatal("valid child terminal duplicated", err)
			}
		})
	}
}

func TestAsyncChildFrozenDeliverySurvivesPhysicalChildLoss(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "journal.db")
	j, err := journalSQLite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	parent, child := domain.NewRunID(), domain.NewRunID()
	seed := []domain.EventDraft{{RunID: parent, WorkspaceHash: "ws", Type: domain.EventRunCreated, Payload: mustJSON(domain.RunCreatedPayload{Task: "parent", Workspace: "/ws"})}, {RunID: parent, WorkspaceHash: "ws", Type: domain.EventRunStarted}, {RunID: parent, WorkspaceHash: "ws", Type: domain.EventSubagentDelegated, Payload: mustJSON(map[string]any{"child_run_id": child})}}
	for i, d := range seed {
		if _, err := j.Append(ctx, uint64(i), d); err != nil {
			t.Fatal(err)
		}
	}
	seedAsyncChildJournal(t, j, parent, child, "ws", "ok", "frozen legitimate result", false)
	if _, err := j.Append(ctx, 3, domain.EventDraft{RunID: parent, WorkspaceHash: "ws", Type: domain.EventSubagentCompleted, Payload: mustJSON(map[string]any{"child_run_id": child, "outcome": "ok"})}); err != nil {
		t.Fatal(err)
	}
	a, err := artifact.New(filepath.Join(t.TempDir(), "artifacts"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	store := &asyncDeliveryCountStore{ArtifactStore: a}
	wrapped := &asyncSQLiteDeliveryJournal{Journal: j, child: child, failConsume: true}
	loop := &Loop{Journal: wrapped, Artifacts: store}
	events, err := j.Load(ctx, parent)
	if err != nil {
		t.Fatal(err)
	}
	p, err := domain.Replay(events)
	if err != nil {
		t.Fatal(err)
	}
	input := RunInput{RunID: parent, WorkspaceHash: "ws"}
	if messages, err := loop.deliverCompletedAsyncChildren(ctx, &p, input, nil); !errors.Is(err, errAsyncDeliveryInterrupted) || len(messages) != 0 || store.puts != 1 || wrapped.childLoads != 1 {
		t.Fatal("first submission not interrupted", err)
	}
	pending, err := j.Load(ctx, parent)
	if err != nil || len(pending) != len(events)+1 || pending[len(events)].Type != domain.EventSteeringInputSubmitted {
		t.Fatal("original submission not durable", err)
	}
	var submitted steeringInputPayload
	if err := json.Unmarshal(pending[len(events)].Payload, &submitted); err != nil || submitted.ContentRef == nil {
		t.Fatal("missing frozen reference", err)
	}
	if err := j.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	result, err := db.ExecContext(ctx, "DELETE FROM events WHERE run_id = ?", child)
	if err != nil {
		db.Close()
		t.Fatal(err)
	}
	n, err := result.RowsAffected()
	if err != nil || n == 0 {
		db.Close()
		t.Fatal("no physical deletion", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cold, err := journalSQLite.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.Close()
	absent, err := cold.Load(ctx, child)
	if err != nil || len(absent) != 0 {
		t.Fatal("lost child still visible", err)
	}
	p, err = domain.Replay(pending)
	if err != nil {
		t.Fatal(err)
	}
	wrapped = &asyncSQLiteDeliveryJournal{Journal: cold, child: child}
	loop = &Loop{Journal: wrapped, Artifacts: store, steeringConsumed: steeringConsumedFromEvents(pending)}
	messages, err := loop.deliverCompletedAsyncChildren(ctx, &p, input, nil)
	if err != nil || len(messages) != 1 || !strings.Contains(messages[0].Content, "frozen legitimate result") || wrapped.childLoads != 0 || store.puts != 1 {
		t.Fatal("frozen authorized result must recover without child journal", err)
	}
	after, err := cold.Load(ctx, parent)
	if err != nil || len(after) != len(pending)+1 || !reflect.DeepEqual(pending, after[:len(pending)]) {
		t.Fatal("original submission changed", err)
	}
	var consumed steeringConsumedPayload
	if err := json.Unmarshal(after[len(pending)].Payload, &consumed); err != nil || after[len(pending)].Type != domain.EventSteeringInputConsumed || !reflect.DeepEqual(consumed.ContentRef, submitted.ContentRef) || consumed.InputID != submitted.InputID {
		t.Fatal("wrong frozen settlement", err)
	}
}
