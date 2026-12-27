// [INPUT]: 明确本机候选只读接口的合成精确请求。
// [OUTPUT]: 验证原字段、未知/重复/非法字段和非原生宿主拒绝。
// [POS]: 实际候选 App/原生实体链另行核对，不触及真实用户资料。
package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func TestNativeWorkspaceSkillCandidateReviewExactRequests(t *testing.T) {
	q := NativeWorkspaceSkillCandidateReviewRequest{Workspace: "/tmp/isolated", Name: "fixture-manual"}
	raw, err := json.Marshal(q)
	var decoded NativeWorkspaceSkillCandidateReviewRequest
	if err != nil || json.Unmarshal(raw, &decoded) != nil || decoded != q {
		t.Fatal("exact candidate request did not round trip", err)
	}
	for name, alter := range map[string]func(*NativeWorkspaceSkillCandidateReviewRequest){
		"empty workspace":  func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Workspace = "" },
		"parent traversal": func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Workspace = "/tmp/../isolated" },
		"relative":         func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Workspace = "isolated" },
		"control":          func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Workspace += "\u202e" },
		"untrimmed":        func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Workspace += " " },
		"empty name":       func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Name = "" },
		"nested path":      func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Name = "candidate-skill/one" },
		"traversal name":   func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Name = "../one" },
		"absolute source":  func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Name = "/tmp/one" },
		"credential shape": func(x *NativeWorkspaceSkillCandidateReviewRequest) { x.Name = "sk-" + strings.Repeat("a", 32) },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			alter(&bad)
			body, err := json.Marshal(bad)
			if err != nil || nativeWorkspaceSkillCandidateReviewRequestOK(bad) || json.Unmarshal(body, &decoded) == nil {
				t.Fatal("invalid candidate request admitted", err)
			}
		})
	}
	for _, extra := range []string{`"workspace":"/tmp/other"`, `"name":"other"`, `"Workspace":"/tmp/other"`, `"source":"/tmp/candidate"`, `"state_dir":"/tmp/state"`,
		`"allow_install_disabled":true`, `"package_digest":"sha256:fake"`} {
		bad := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(","+extra+"}")...)
		if json.Unmarshal(bad, &decoded) == nil {
			t.Fatal("extra/duplicate field admitted", extra)
		}
	}
	for _, bad := range []string{`{"workspace":"/tmp/isolated"}`, `{"workspace":"/tmp/isolated","name":null}`, `{"workspace":null,"name":"fixture-manual"}`, string(raw) + "{}"} {
		if json.Unmarshal([]byte(bad), &decoded) == nil {
			t.Fatal("malformed request admitted")
		}
	}
}

func TestNativeWorkspaceSkillCandidateReviewAvailability(t *testing.T) {
	ctx := t.Context()
	q := NativeWorkspaceSkillCandidateReviewRequest{Workspace: "/tmp/nonexistent-isolated", Name: "fixture-manual"}
	var absent *Service
	if absent.NativeWorkspaceSkillCandidateReviewAvailable(ctx) {
		t.Fatal("absent host available")
	}
	if got, err := absent.ReviewWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (app.WorkspaceSkillCandidateReview{}) {
		t.Fatal("absent host did not reject")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeWorkspaceSkillCandidateReviewAvailable(nil) || svc.NativeWorkspaceSkillCandidateReviewAvailable(cancelled) {
		t.Fatal("absent/cancelled context available")
	}
	if got, err := svc.ReviewWorkspaceSkillCandidateNative(cancelled, q); err == nil || got != (app.WorkspaceSkillCandidateReview{}) {
		t.Fatal("cancelled read did not reject")
	}
	if svc.NativeWorkspaceSkillCandidateReviewAvailable(ctx) != nativeGoalWorkerMemoryReceiptEnabled {
		t.Fatal("unexpected capability gate")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if got, err := svc.ReviewWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (app.WorkspaceSkillCandidateReview{}) {
			t.Fatal("non-native got candidate result")
		}
	}
	q.Name = "../unsafe"
	if got, err := svc.ReviewWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (app.WorkspaceSkillCandidateReview{}) {
		t.Fatal("invalid shape not rejected before actual scope")
	}
}
