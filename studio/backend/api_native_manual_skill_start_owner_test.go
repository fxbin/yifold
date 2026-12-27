package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/ports"
)

func TestNativeManualSkillSharedFirstStartOwner(t *testing.T) {
	owner := nativeGoalMemoryStartOwner{"/tmp/work", "/tmp/state", "task", "wf", 2, 1}
	var c nativeGoalMemoryStartClaims
	if err := c.consumeManualSkill(owner); err != nil {
		t.Fatal(err)
	}
	if c.consumed[owner] != nativeManualSkillStart || !errors.Is(c.beginOrdinary(owner), app.ErrManualSkillFirstDispatchUnconfirmed) ||
		!errors.Is(c.consume(owner), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) ||
		!errors.Is(c.consumeManualSkill(owner), app.ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("manual claim must exclude both other first-start routes")
	}
	c.endOrdinary(owner)
	if !errors.Is(c.beginOrdinary(owner), app.ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("ordinary lifecycle must not release consumed manual proof")
	}
	other := owner
	other.revision++
	if err := c.consume(other); err != nil {
		t.Fatal(err)
	}
	if c.consumed[other] != nativeHistoryStart ||
		!errors.Is(c.beginOrdinary(other), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) ||
		!errors.Is(c.consumeManualSkill(other), app.ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("history claim retains its original ordinary denial; manual conflict remains manual unknown")
	}
	third := owner
	third.workflow = "another"
	if err := c.beginOrdinary(third); err != nil {
		t.Fatal(err)
	}
	if !errors.Is(c.consumeManualSkill(third), app.ErrManualSkillFirstDispatchUnconfirmed) ||
		!errors.Is(c.consume(third), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("in-flight ordinary blocks both special starts")
	}
	c.endOrdinary(third)
	if err := c.consumeManualSkill(third); err != nil {
		t.Fatal("after ordinary lifecycle actual new special owner may be checked by App", err)
	}
}

func TestNativeManualSkillSharedOwnerConcurrentAndBounded(t *testing.T) {
	for i := 0; i < 12; i++ {
		var c nativeGoalMemoryStartClaims
		owner := nativeGoalMemoryStartOwner{"/tmp/work", "/tmp/state", "task", "wf", 2, 1}
		start := make(chan struct{})
		type result struct {
			kind int
			err  error
		}
		results := make(chan result, 24)
		var wg sync.WaitGroup
		for j := 0; j < 24; j++ {
			wg.Add(1)
			go func(kind int) {
				defer wg.Done()
				<-start
				var err error
				switch kind {
				case 0:
					err = c.beginOrdinary(owner)
				case 1:
					err = c.consume(owner)
				case 2:
					err = c.consumeManualSkill(owner)
				}
				results <- result{kind, err}
			}(j % 3)
		}
		close(start)
		wg.Wait()
		close(results)
		successes, winner := 0, -1
		for r := range results {
			if r.err == nil {
				successes++
				winner = r.kind
				continue
			}
			switch r.kind {
			case 0:
				if !errors.Is(r.err, app.ErrTaskConflict) && !errors.Is(r.err, app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) && !errors.Is(r.err, app.ErrManualSkillFirstDispatchUnconfirmed) {
					t.Fatal(r.err)
				}
			case 1:
				if !errors.Is(r.err, app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
					t.Fatal(r.err)
				}
			case 2:
				if !errors.Is(r.err, app.ErrManualSkillFirstDispatchUnconfirmed) {
					t.Fatal(r.err)
				}
			}
		}
		if successes != 1 {
			t.Fatalf("same owner has %d successful first-start registry claims", successes)
		}
		switch winner {
		case 0:
			if len(c.consumed) != 0 || !c.ordinary[owner] {
				t.Fatal("ordinary claim improperly persisted as special")
			}
			c.endOrdinary(owner)
		case 1, 2:
			want := nativeHistoryStart
			if winner == 2 {
				want = nativeManualSkillStart
			}
			if len(c.consumed) != 1 || c.consumed[owner] != want || len(c.ordinary) != 0 {
				t.Fatal("special claim identity lost")
			}
			c.endOrdinary(owner)
			if !errors.Is(c.beginOrdinary(owner), nativeSpecialStartUnconfirmed(want)) {
				t.Fatal("unknown must not allow ordinary retry")
			}
		}
	}
	var c nativeGoalMemoryStartClaims
	owner := nativeGoalMemoryStartOwner{"/tmp/work", "/tmp/state", "task", "wf", 2, 1}
	for i := 0; i < 1024; i++ {
		k := owner
		k.task = fmt.Sprintf("task-%d", i)
		var err error
		if i%2 == 0 {
			err = c.consumeManualSkill(k)
		} else {
			err = c.consume(k)
		}
		if err != nil {
			t.Fatalf("shared capacity early denial: %v", err)
		}
	}
	if len(c.consumed) != 1024 ||
		!errors.Is(c.consumeManualSkill(owner), app.ErrManualSkillFirstDispatchUnconfirmed) ||
		!errors.Is(c.consume(owner), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("shared special registry must fail closed at original bound")
	}
	owner.task = "task-0"
	if !errors.Is(c.beginOrdinary(owner), app.ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("old manual claim evicted")
	}
	owner.task = "task-1"
	if !errors.Is(c.beginOrdinary(owner), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("old history claim evicted")
	}
}

func TestMapManualSkillFirstDispatchUnconfirmed(t *testing.T) {
	want := ErrorBody{Code: "manual_skill_first_dispatch_unconfirmed", Message: "原已选本机手动技能的首个 Worker 创建尚未核实，已停止普通继续。请核对原任务和技能选择；不要重试、重新准备或验收，如需结束请明确取消原工作流。"}
	for _, err := range []error{
		app.ErrManualSkillFirstDispatchUnconfirmed,
		fmt.Errorf("synthetic private path and original skill body: %w", app.ErrManualSkillFirstDispatchUnconfirmed),
		errors.Join(app.ErrTaskConflict, app.ErrManualSkillFirstDispatchUnconfirmed),
	} {
		got := MapError(err)
		raw, marshalErr := json.Marshal(got)
		var fields map[string]string
		if got != want || marshalErr != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != 2 ||
			fields["code"] != want.Code || fields["message"] != want.Message {
			t.Fatalf("manual unknown must not degrade to ordinary conflict or leak original body: %s %v", raw, marshalErr)
		}
	}
	if got := MapError(app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed); got.Code != CodeGoalWorkerMemoryFirstDispatchUnconfirmed {
		t.Fatal("history mapping changed", got)
	}
	if got := MapError(app.ErrTaskConflict); got.Code != CodeConflict {
		t.Fatal("ordinary conflict changed", got)
	}
	if got := MapError(&ports.WaitingApprovalError{RunID: "run-original", OperationID: "op-original"}); got.Code != CodeWaitingApproval || got.RunID != "run-original" || got.OperationID != "op-original" {
		t.Fatal("original approval changed", got)
	}
	if got := MapError(&ports.WaitingReconcileError{RunID: "run-original", OperationID: "op-original"}); got.Code != CodeWaitingReconcile || got.RunID != "run-original" || got.OperationID != "op-original" {
		t.Fatal("original human reconciliation changed", got)
	}
}
