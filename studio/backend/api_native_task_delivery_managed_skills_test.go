package desktop

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeTaskDeliveryManagedSkillsFixture() NativeTaskDeliveryManagedSkillsRequest {
	sha := func(v string) string { return "sha256:" + strings.Repeat(v, 64) }
	return NativeTaskDeliveryManagedSkillsRequest{
		NativeTaskDeliveryCheckRequest: NativeTaskDeliveryCheckRequest{Workspace: "/tmp/isolated", WorkspaceHash: sha("a"), TaskID: "task_123_" + strings.Repeat("a", 22), TaskRevision: 3, WorkflowID: "wf_reviewed_limit_" + strings.Repeat("b", 64), Sequence: 7, Head: strings.Repeat("c", 40)},
		Companions:                     []app.TaskDeliveryManagedSkillCompanion{{Name: "other-skill", PackageDigest: sha("d"), PackageFiles: 1, PackageBytes: 350, Enabled: false}},
	}
}
func TestNativeTaskDeliveryManagedSkillsExactRequests(t *testing.T) {
	q := nativeTaskDeliveryManagedSkillsFixture()
	raw, err := json.Marshal(q)
	var got NativeTaskDeliveryManagedSkillsRequest
	if err != nil || json.Unmarshal(raw, &got) != nil || !reflect.DeepEqual(got, q) {
		t.Fatal("valid exact q8 rejected", err)
	}
	var old NativeTaskDeliveryCheckRequest
	if json.Unmarshal(raw, &old) == nil {
		t.Fatal("old q7 accepted companions")
	}
	oldRaw, err := json.Marshal(q.NativeTaskDeliveryCheckRequest)
	if err != nil || json.Unmarshal(oldRaw, &got) == nil {
		t.Fatal("missing explicit companion selection accepted")
	}
	for name, alter := range map[string]func(*NativeTaskDeliveryManagedSkillsRequest){
		"empty":     func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions = nil },
		"duplicate": func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions = append(q.Companions, q.Companions[0]) },
		"unsorted": func(q *NativeTaskDeliveryManagedSkillsRequest) {
			next := q.Companions[0]
			next.Name = "aaa"
			q.Companions = append(q.Companions, next)
		},
		"too many": func(q *NativeTaskDeliveryManagedSkillsRequest) {
			for i := 0; i < 7; i++ {
				q.Companions = append(q.Companions, q.Companions[0])
			}
		},
		"other path":         func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions[0].Name = "../other" },
		"bad digest":         func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions[0].PackageDigest = "bad" },
		"multi file":         func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions[0].PackageFiles = 2 },
		"too large":          func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Companions[0].PackageBytes = 65537 },
		"bad workspace":      func(q *NativeTaskDeliveryManagedSkillsRequest) { q.Workspace = "/tmp/../other" },
		"nonfinite workflow": func(q *NativeTaskDeliveryManagedSkillsRequest) { q.WorkflowID = "wf_123_" + strings.Repeat("a", 22) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := nativeTaskDeliveryManagedSkillsFixture()
			alter(&bad)
			body, err := json.Marshal(bad)
			if err != nil || json.Unmarshal(body, &got) == nil {
				t.Fatal("invalid managed request accepted", err)
			}
		})
	}
	for _, extra := range []string{`"companions":[]`, `"state_dir":"/tmp/state"`, `"selected_name":"fake"`, `"ignore":[".agent"]`, `"issue":true`} {
		if json.Unmarshal([]byte(string(raw[:len(raw)-1])+","+extra+"}"), &got) == nil {
			t.Fatal("extra or duplicate shape accepted", extra)
		}
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `,"enabled":false`, "", 1),
		strings.Replace(string(raw), `"enabled":false`, `"enabled":null`, 1),
		strings.Replace(string(raw), `"enabled":false`, `"enabled":"false"`, 1),
		strings.Replace(string(raw), `"enabled":false`, `"enabled":false,"path":"/tmp/private"`, 1),
		strings.Replace(string(raw), `"enabled":false`, `"enabled":false,"enabled":true`, 1),
	} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatal("invalid companion metadata accepted")
		}
	}
}
func TestNativeTaskDeliveryManagedSkillsExactResult(t *testing.T) {
	q := nativeTaskDeliveryManagedSkillsFixture()
	v := app.TaskDeliveryCheck{WorkspaceHash: q.WorkspaceHash, TaskID: app.TaskID(q.TaskID), TaskRevision: q.TaskRevision, WorkflowID: q.WorkflowID, Sequence: q.Sequence, Phase: "waiting_human"}
	v.Head = q.Head
	v.Projection = "reviewed_manual_skills_v2"
	v.ManagedSkillCount = 2
	v.ManagedSkillSetDigest = "sha256:" + strings.Repeat("e", 64)
	if !nativeTaskDeliveryManagedSkillsResultOK(q, v) {
		t.Fatal("valid managed result rejected")
	}
	for _, alter := range []func(*app.TaskDeliveryCheck){func(v *app.TaskDeliveryCheck) { v.Projection = "reviewed_manual_skill_v1" }, func(v *app.TaskDeliveryCheck) { v.ManagedSkillCount = 1 }, func(v *app.TaskDeliveryCheck) { v.ManagedSkillSetDigest = "" }, func(v *app.TaskDeliveryCheck) { v.Omitted = 1 }, func(v *app.TaskDeliveryCheck) { v.Sequence++ }, func(v *app.TaskDeliveryCheck) { v.Phase = "completed" }, func(v *app.TaskDeliveryCheck) { v.IssueSourceDigest = "fake" }} {
		bad := v
		alter(&bad)
		if nativeTaskDeliveryManagedSkillsResultOK(q, bad) {
			t.Fatal("wrong result accepted")
		}
	}
}
func TestNativeTaskDeliveryManagedSkillsAvailability(t *testing.T) {
	ctx := t.Context()
	q := nativeTaskDeliveryManagedSkillsFixture()
	var absent *Service
	if absent.NativeTaskDeliveryManagedSkillsAvailable(ctx) {
		t.Fatal("empty host available")
	}
	if got, err := absent.CheckTaskDeliveryManagedSkillsNative(ctx, q); err == nil || got != (app.TaskDeliveryCheck{}) {
		t.Fatal("empty host accepted")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeTaskDeliveryManagedSkillsAvailable(cancelled) || svc.NativeTaskDeliveryManagedSkillsAvailable(nil) {
		t.Fatal("cancelled context available")
	}
	if _, err := svc.CheckTaskDeliveryManagedSkillsNative(cancelled, q); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if svc.NativeTaskDeliveryManagedSkillsAvailable(ctx) != nativeTaskDeliveryEnabled {
		t.Fatal("unexpected native gate")
	}
	if !nativeTaskDeliveryEnabled {
		if _, err := svc.CheckTaskDeliveryManagedSkillsNative(ctx, q); err == nil {
			t.Fatal("server accepted managed delivery")
		}
	}
	q.Companions = nil
	if got, err := svc.CheckTaskDeliveryManagedSkillsNative(ctx, q); err == nil || got != (app.TaskDeliveryCheck{}) {
		t.Fatal("empty companion silently fell back")
	}
}
