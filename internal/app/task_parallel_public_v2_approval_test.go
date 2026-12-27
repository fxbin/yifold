//go:build darwin || linux

package app

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// An explicit operator callback returning the wrong operation cannot consume
// the genuine Writer Ask, even if its Run and fingerprint are exactly current.
// Use the same publicly supported credential-free loopback and actual stored
// admission as the positive journey, but stop only at the first ineligible Ask.
func TestPublicGoalTaskParallelV2WrongApprovalCannotDispatchOrReplay(t *testing.T) {
	f := newPublicParallelV2E2EFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	var request TaskParallelToolApprovalRequestV2
	var before InspectResult
	callbacks := 0
	_, err := f.start(ctx, func(ctx context.Context, r TaskParallelToolApprovalRequestV2) (TaskParallelToolApprovalDecisionV2, error) {
		callbacks++
		if callbacks != 1 || r.StepID != "worker" {
			t.Fatal("只有原Writer Ask可到达错误审批夹具", r)
		}
		f.checkApproval(t, ctx, r)
		var readErr error
		before, readErr = (Service{}).Inspect(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config, r.RunID, true)
		if readErr != nil {
			t.Fatal(readErr)
		}
		request = r
		// This is a new, unissued operation ID rather than a replay of a
		// genuine approval. It cannot grant the earlier pending operation.
		return TaskParallelToolApprovalDecisionV2{RunID: r.RunID, OperationID: domain.NewOperationID(), Fingerprint: r.Fingerprint, Approve: true, Reason: "合成夹具：刻意错误的原操作坐标"}, nil
	})
	if err == nil || !errors.Is(err, ErrTaskConflict) || callbacks != 1 || request.RunID == "" || ctx.Err() != nil {
		t.Fatalf("错误原操作的批准必须拒绝：callbacks=%d err=%v", callbacks, err)
	}
	// Mark the fixture host closed after the public call has actually returned.
	// This is not operation settlement or a grant to continue another Host.
	if err := WriteRuntimeHostMarker(f.host, RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	stats := f.http.stats()
	if stats.Probe != 2 || stats.ResearchA != 2 || stats.ResearchB != 2 || !stats.RootOverlap || stats.Writer != 1 || stats.Review != 0 || stats.Rejected != 0 || stats.WriterResultSHA != "" {
		t.Fatalf("错误批准不派发Writer后续请求、程序或独审: %+v", stats)
	}
	f.assertGit(t, false)
	f.assertPrefix(t, 0)
	cold, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	if err != nil || cold.State != task.Active || cold.Completion != nil || cold.Workflow == nil || cold.Workflow.Finished || cold.Workflow.ParallelV2 == nil || len(cold.Workflow.ParallelV2.Nodes) != 6 {
		t.Fatalf("原Task保留非验收状态: %+v %v", cold.Workflow, err)
	}
	nodes := cold.Workflow.ParallelV2.Nodes
	if nodes[2].StepID != "worker" || nodes[2].RunID != request.RunID || nodes[3].StepID != "program" || nodes[3].RunID != "" || nodes[4].StepID != "review" || nodes[4].RunID != "" {
		t.Fatal("错误审批后不允许认领后续程序/独审")
	}
	verifyOriginalAsk := func() {
		t.Helper()
		actual, readErr := (Service{}).Inspect(ctx, f.scope.Workspace, f.scope.StateDir, f.scope.Config, request.RunID, true)
		if readErr != nil || actual.Projection.State != domain.RunRunning || actual.Projection.PendingApproval == nil || actual.Projection.PendingOperation != nil || actual.Projection.PendingApproval.OperationID != request.OperationID || actual.Projection.PendingApproval.Fingerprint != request.Fingerprint || actual.Projection.LastMutationSeq != 0 || !reflect.DeepEqual(actual.Events, before.Events) {
			t.Fatalf("原待审批Journal不得变化或被冒充为机器/人工结果: %v", readErr)
		}
		for _, e := range actual.Events {
			if e.Type == domain.EventApprovalGranted || e.Type == domain.EventOperationStarted || e.Type == domain.EventOperationSucceeded || e.Type == domain.EventOperationReconciled {
				t.Fatalf("错误批准不得产生工具或授权事件: %s", e.Type)
			}
		}
	}
	verifyOriginalAsk()
	// A generic Resume with the now-correct fingerprint cannot promote an
	// operation bound to this specialized workflow. No new Host claim either.
	_, err = (Service{}).Resume(ctx, ResumeOptions{RunID: request.RunID, Workspace: f.scope.Workspace, StateDir: f.scope.StateDir, Config: f.scope.Config,
		ExpectedApprovalOperationID: request.OperationID, Approval: ports.Approval{Approve: true, Fingerprint: request.Fingerprint, Reason: "仍不能越过原Host授权"}})
	if err == nil {
		t.Fatal("通用Resume不允许接管原专属Workflow待审批Run")
	}
	if _, err := f.start(ctx, func(context.Context, TaskParallelToolApprovalRequestV2) (TaskParallelToolApprovalDecisionV2, error) {
		t.Fatal("旧首启不得再次派发或批准")
		return TaskParallelToolApprovalDecisionV2{}, ErrTaskConflict
	}); err == nil {
		t.Fatal("原已绑定的Host不得重新领取")
	}
	if _, err := f.service.ReviewGoalTaskParallelCompletionV2(ctx, f.scope, f.task.ID, f.handoff, f.sequenceDigest); err == nil {
		t.Fatal("错误审批不能生成Task验收审阅")
	}
	verifyOriginalAsk()
	final, err := (Service{}).GetTask(ctx, f.scope, f.task.ID)
	if err != nil || final.Revision != cold.Revision || final.Completion != nil || !reflect.DeepEqual(final.Workflow, cold.Workflow) {
		t.Fatal("冷读/通用Resume/旧领取改变原持久Workflow", err)
	}
	f.assertPrefix(t, 0)
	f.assertGit(t, false)
	if after := f.http.stats(); !reflect.DeepEqual(after, stats) {
		t.Fatalf("错误批准/冷读/重派检查产生额外本机HTTP: before=%+v after=%+v", stats, after)
	}
	t.Logf("真实公开V2错误审批拒绝：原Writer run=%s op=%s；物理本机HTTP7 (probe2/roots4/writer1), marker absent、program/review0，原Ask全Journal不变；通用Resume与原Host重复领取拒，Task active未验收/Goal prefix0，0真实模型。", request.RunID, request.OperationID)
}
