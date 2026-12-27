package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeGoalMemoryStartFixture() NativeGoalWorkerMemoryStartConfirmRequest {
	sha := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	return NativeGoalWorkerMemoryStartConfirmRequest{
		NativeGoalWorkerMemoryStartRequest: NativeGoalWorkerMemoryStartRequest{Workspace: "/tmp/isolated-goal", Handoff: `{"current":1}`, PredecessorHandoff: `{"previous":1}`, CriterionID: "shared-regression"},
		WorkspaceHash:                      sha("1"), TaskID: "task_1_" + strings.Repeat("a", 22), PreparedRevision: 2,
		WorkflowID: "wf_reviewed_limit_" + strings.Repeat("b", 64), DefinitionRevision: 1,
		SequenceDigest: sha("2"), ReferenceDigest: sha("3"), MaterialSHA256: sha("4"), ReviewDigest: sha("5"),
		AllowMemorySend: true, AllowModelSend: true,
	}
}

func TestNativeGoalMemoryStartExactRequests(t *testing.T) {
	q := nativeGoalMemoryStartFixture()
	raw, err := json.Marshal(q)
	var decoded NativeGoalWorkerMemoryStartConfirmRequest
	if err != nil || json.Unmarshal(raw, &decoded) != nil || decoded != q || !nativeGoalMemoryStartConfirmOK(q) {
		t.Fatal("精确有效确认无法解码", err, decoded)
	}
	base, err := json.Marshal(q.NativeGoalWorkerMemoryStartRequest)
	var preview NativeGoalWorkerMemoryStartRequest
	if err != nil || json.Unmarshal(base, &preview) != nil || preview != q.NativeGoalWorkerMemoryStartRequest {
		t.Fatal("精确预览无法解码", err)
	}
	for _, change := range []func(*NativeGoalWorkerMemoryStartConfirmRequest){
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.AllowMemorySend = false },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.AllowModelSend = false },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.Workspace = "/tmp/../work" },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) {
			v.Handoff = strings.Repeat(" ", app.GoalHandoffMaxBytes+1)
		},
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.PredecessorHandoff = v.Handoff },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.PreparedRevision = 1 },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.PreparedRevision = 1 << 53 },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.DefinitionRevision = 0 },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.ReviewDigest = "bad" },
		func(v *NativeGoalWorkerMemoryStartConfirmRequest) { v.CriterionID = "bad criterion" },
	} {
		bad := q
		change(&bad)
		data, err := json.Marshal(bad)
		if err != nil || nativeGoalMemoryStartConfirmOK(bad) || json.Unmarshal(data, &decoded) == nil {
			t.Fatal("非法确认未拒绝")
		}
	}
	for _, extra := range []string{`"workspace":"/tmp/other"`, `"state_dir":"/tmp/hidden"`, `"provider":"other"`, `"path":"/tmp/source"`, `"Workspace":"/tmp/other"`, `"material":"raw"`} {
		data := append([]byte(nil), raw[:len(raw)-1]...)
		data = append(data, []byte(","+extra+"}")...)
		if json.Unmarshal(data, &decoded) == nil {
			t.Fatal("额外字段或重复键被接受", extra)
		}
	}
	p := append(append([]byte(nil), base[:len(base)-1]...), []byte(`,"review_digest":"bad"}`)...)
	if json.Unmarshal(p, &preview) == nil {
		t.Fatal("只读预览接受确认字段")
	}
}

func TestNativeGoalMemoryStartAvailabilityBeforeInput(t *testing.T) {
	var absent *Service
	q := nativeGoalMemoryStartFixture()
	if absent.NativeGoalWorkerMemoryStartAvailable(t.Context()) {
		t.Fatal("空宿主可用")
	}
	if _, err := absent.PreviewGoalWorkerMemoryStartNative(t.Context(), q.NativeGoalWorkerMemoryStartRequest); err == nil {
		t.Fatal("空宿主读取了审阅")
	}
	if _, err := absent.ConfirmGoalWorkerMemoryStartNative(t.Context(), q); err == nil {
		t.Fatal("空宿主接受首启")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { api.controller.Shutdown(time.Second) })
	service := NewService(api)
	cancelled, stop := context.WithCancel(t.Context())
	stop()
	if service.NativeGoalWorkerMemoryStartAvailable(cancelled) {
		t.Fatal("已取消绑定可用")
	}
	if _, err := service.ConfirmGoalWorkerMemoryStartNative(cancelled, q); err == nil {
		t.Fatal("已取消绑定接受首启")
	}
	if nativeGoalWorkerMemoryReceiptEnabled {
		if !service.NativeGoalWorkerMemoryStartAvailable(t.Context()) {
			t.Fatal("当前原生能力门错误")
		}
	} else {
		if service.NativeGoalWorkerMemoryStartAvailable(t.Context()) {
			t.Fatal("服务端错误暴露本机能力")
		}
		if _, err := service.PreviewGoalWorkerMemoryStartNative(t.Context(), q.NativeGoalWorkerMemoryStartRequest); err == nil {
			t.Fatal("服务端触及审阅")
		}
		if _, err := service.ConfirmGoalWorkerMemoryStartNative(t.Context(), q); err == nil {
			t.Fatal("服务端接受首启")
		}
	}
	if len(api.goalMemoryStart.consumed) != 0 {
		t.Fatal("拒绝请求建立领取")
	}
}

func TestNativeGoalMemoryStartClaimsSharedAndBounded(t *testing.T) {
	var c nativeGoalMemoryStartClaims
	owner := nativeGoalMemoryStartOwner{"/tmp/work", "/tmp/state", "task", "wf", 2, 1}
	if err := c.beginOrdinary(owner); err != nil || !errors.Is(c.consume(owner), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("普通原首启在途不能抢占历史首启", err)
	}
	c.endOrdinary(owner)
	var wg sync.WaitGroup
	var mu sync.Mutex
	successes := 0
	for i := 0; i < 12; i++ {
		wg.Go(func() {
			if c.consume(owner) == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	if successes != 1 || !errors.Is(c.beginOrdinary(owner), app.ErrGoalWorkerMemoryFirstDispatchUnconfirmed) {
		t.Fatal("同一原身份可以多次领取或回退普通启动", successes)
	}
	// 其他原任务仍可按已有流程明确启动。
	other := owner
	other.task = "independent"
	if err := c.beginOrdinary(other); err != nil {
		t.Fatal(err)
	}
	c.endOrdinary(other)
	for i := 1; i < 1024; i++ {
		other.revision = uint64(i)
		if err := c.consume(other); err != nil {
			t.Fatal("容量以内意外拒绝", err)
		}
	}
	other.revision = 1024
	if c.consume(other) == nil || c.consume(owner) == nil {
		t.Fatal("耗尽后不得驱逐原未知领取")
	}
}
