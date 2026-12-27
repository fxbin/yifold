package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeWorkspaceCandidateDisableFixture() NativeWorkspaceSkillCandidateDisableRequest {
	return NativeWorkspaceSkillCandidateDisableRequest{Workspace: "/tmp/isolated", WorkspaceHash: "sha256:" + strings.Repeat("a", 64), Name: "fixture-manual",
		PackageDigest: "sha256:" + strings.Repeat("b", 64), PackageFiles: 2, PackageBytes: 350, AllowDisable: true}
}

func TestNativeWorkspaceSkillCandidateDisableExactRequests(t *testing.T) {
	q := nativeWorkspaceCandidateDisableFixture()
	raw, err := json.Marshal(q)
	var got NativeWorkspaceSkillCandidateDisableRequest
	if err != nil || json.Unmarshal(raw, &got) != nil || got != q {
		t.Fatal("exact local disable request rejected", err)
	}
	for name, mutate := range map[string]func(*NativeWorkspaceSkillCandidateDisableRequest){
		"missing consent":  func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.AllowDisable = false },
		"workspace alias":  func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.Workspace = "/tmp/../other" },
		"source path":      func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.Name = "candidate-skill/fixture" },
		"credential name":  func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.Name = "sk-" + strings.Repeat("a", 32) },
		"workspace digest": func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.WorkspaceHash = "bad" },
		"package digest":   func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.PackageDigest = "bad" },
		"zero files":       func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.PackageFiles = 0 },
		"too many files":   func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.PackageFiles = 513 },
		"negative bytes":   func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.PackageBytes = -1 },
		"too many bytes":   func(v *NativeWorkspaceSkillCandidateDisableRequest) { v.PackageBytes = (8 << 20) + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			mutate(&bad)
			b, err := json.Marshal(bad)
			if err != nil || json.Unmarshal(b, &got) == nil {
				t.Fatal("invalid local disable admitted", err)
			}
		})
	}
	for _, extra := range []string{`"name":"other"`, `"source":"/tmp/other"`, `"state_dir":"/tmp/state"`, `"allow_install_disabled":true`, `"allow_enable":true`, `"stop_run":true`, `"config":"/tmp/config"`, `"Scope":"user"`} {
		if json.Unmarshal([]byte(string(raw[:len(raw)-1])+","+extra+"}"), &got) == nil {
			t.Fatal("extra or duplicate field admitted", extra)
		}
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"allow_disable":true`, `"allow_disable":null`, 1),
		strings.Replace(string(raw), `,"allow_disable":true`, "", 1),
		strings.Replace(string(raw), `"allow_disable":true`, `"allow_disable":"true"`, 1),
		strings.Replace(string(raw), `"allow_disable":true`, `"allow_enable":true`, 1),
		string(raw) + "{}",
	} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatal("malformed or wrong consent admitted")
		}
	}
	enableRaw, err := json.Marshal(nativeWorkspaceCandidateEnableFixture())
	var enable NativeWorkspaceSkillCandidateEnableRequest
	if err != nil || json.Unmarshal(enableRaw, &got) == nil || json.Unmarshal(raw, &enable) == nil {
		t.Fatal("enable/disable consent silently interchanged")
	}
}

func TestNativeWorkspaceSkillCandidateDisableAck(t *testing.T) {
	q := nativeWorkspaceCandidateDisableFixture()
	for _, item := range []struct {
		status, code string
		count        int
	}{{"disabled", "", 6}, {"unconfirmed", CodeWorkspaceSkillCandidateDisableUnconfirmed, 7}} {
		ack := nativeWorkspaceSkillCandidateDisableAck(q, item.status, item.code)
		raw, err := json.Marshal(ack)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(raw, &fields) != nil || len(fields) != item.count || ack.Status != item.status || ack.ErrorCode != item.code ||
			ack.WorkspaceHash != q.WorkspaceHash || ack.Name != q.Name || ack.PackageDigest != q.PackageDigest || ack.PackageFiles != q.PackageFiles || ack.PackageBytes != q.PackageBytes ||
			strings.Contains(string(raw), q.Workspace) || strings.Contains(string(raw), "allow_disable") || strings.Contains(string(raw), "run_id") {
			t.Fatal("local disable receipt leaked authority or drifted from original", err)
		}
	}
}

func TestNativeWorkspaceSkillCandidateDisableAvailability(t *testing.T) {
	ctx := t.Context()
	q := nativeWorkspaceCandidateDisableFixture()
	var absent *Service
	if absent.NativeWorkspaceSkillCandidateDisableAvailable(ctx) {
		t.Fatal("empty host available")
	}
	if got, err := absent.DisableWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (NativeWorkspaceSkillCandidateDisableAck{}) {
		t.Fatal("empty host accepted")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeWorkspaceSkillCandidateDisableAvailable(cancelled) || svc.NativeWorkspaceSkillCandidateDisableAvailable(nil) {
		t.Fatal("cancelled or absent context available")
	}
	if _, err := svc.DisableWorkspaceSkillCandidateNative(cancelled, q); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if svc.NativeWorkspaceSkillCandidateDisableAvailable(ctx) != nativeGoalWorkerMemoryReceiptEnabled {
		t.Fatal("unexpected native host gate")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if _, err := svc.DisableWorkspaceSkillCandidateNative(ctx, q); err == nil {
			t.Fatal("server accepted local disable")
		}
	}
	q.AllowDisable = false
	if got, err := svc.DisableWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (NativeWorkspaceSkillCandidateDisableAck{}) {
		t.Fatal("missing separate consent admitted")
	}
}
