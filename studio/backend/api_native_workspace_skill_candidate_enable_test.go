// [INPUT]: 另行明确原冷读停用包启用的精确JSON及回执形状。
// [OUTPUT]: 拒绝未经许可/非原生/错误字段及与安装混淆。
// [POS]: 纯合同测试，真实原包启用由App和独立原生实体链验证。
package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeWorkspaceCandidateEnableFixture() NativeWorkspaceSkillCandidateEnableRequest {
	return NativeWorkspaceSkillCandidateEnableRequest{Workspace: "/tmp/isolated", WorkspaceHash: "sha256:" + strings.Repeat("a", 64),
		Name: "fixture-manual", PackageDigest: "sha256:" + strings.Repeat("b", 64), PackageFiles: 2, PackageBytes: 350, AllowEnable: true}
}

func TestNativeWorkspaceSkillCandidateEnableExactRequests(t *testing.T) {
	q := nativeWorkspaceCandidateEnableFixture()
	raw, err := json.Marshal(q)
	var got NativeWorkspaceSkillCandidateEnableRequest
	if err != nil || json.Unmarshal(raw, &got) != nil || got != q {
		t.Fatal("valid enable request failed", err)
	}
	for name, change := range map[string]func(*NativeWorkspaceSkillCandidateEnableRequest){
		"missing consent":      func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.AllowEnable = false },
		"relative workspace":   func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.Workspace = "tmp" },
		"workspace alias text": func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.Workspace = "/tmp/../isolated" },
		"source path":          func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.Name = "candidate-skill/name" },
		"credential name":      func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.Name = "sk-" + strings.Repeat("a", 32) },
		"workspace digest":     func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.WorkspaceHash = "bad" },
		"package digest":       func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.PackageDigest = "bad" },
		"zero files":           func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.PackageFiles = 0 },
		"too many files":       func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.PackageFiles = 513 },
		"negative bytes":       func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.PackageBytes = -1 },
		"too many bytes":       func(v *NativeWorkspaceSkillCandidateEnableRequest) { v.PackageBytes = (8 << 20) + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			change(&bad)
			b, err := json.Marshal(bad)
			if err != nil || json.Unmarshal(b, &got) == nil {
				t.Fatal("invalid enable admitted", err)
			}
		})
	}
	for _, extra := range []string{`"name":"other"`, `"source":"/tmp/other"`, `"state_dir":"/tmp/hidden"`, `"allow_install_disabled":true`, `"allow_model_send":true`, `"enabled":true`, `"Scope":"user"`} {
		bad := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(","+extra+"}")...)
		if json.Unmarshal(bad, &got) == nil {
			t.Fatal("extra/duplicate field admitted", extra)
		}
	}
	for _, bad := range []string{
		strings.Replace(string(raw), `"allow_enable":true`, `"allow_enable":null`, 1),
		strings.Replace(string(raw), `,"allow_enable":true`, "", 1),
		strings.Replace(string(raw), `"allow_enable":true`, `"allow_enable":"true"`, 1),
		strings.Replace(string(raw), `"allow_enable":true`, `"allow_install_disabled":true`, 1),
		string(raw) + "{}",
	} {
		if json.Unmarshal([]byte(bad), &got) == nil {
			t.Fatal("invalid JSON admitted")
		}
	}
	install := nativeWorkspaceCandidateInstallFixture()
	installRaw, err := json.Marshal(install)
	var installDecoded NativeWorkspaceSkillCandidateInstallRequest
	if err != nil || json.Unmarshal(installRaw, &got) == nil || json.Unmarshal(raw, &installDecoded) == nil {
		t.Fatal("enable/installation consent silently interchanged", err)
	}
}

func TestNativeWorkspaceSkillCandidateEnableAck(t *testing.T) {
	q := nativeWorkspaceCandidateEnableFixture()
	for _, item := range []struct {
		status, code string
		count        int
	}{{"enabled", "", 6}, {"unconfirmed", CodeWorkspaceSkillCandidateEnableUnconfirmed, 7}} {
		ack := nativeWorkspaceSkillCandidateEnableAck(q, item.status, item.code)
		b, err := json.Marshal(ack)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != item.count ||
			ack.Status != item.status || ack.ErrorCode != item.code || ack.WorkspaceHash != q.WorkspaceHash || ack.Name != q.Name || ack.PackageDigest != q.PackageDigest || ack.PackageFiles != q.PackageFiles || ack.PackageBytes != q.PackageBytes ||
			strings.Contains(string(b), q.Workspace) || strings.Contains(string(b), "allow_enable") || strings.Contains(string(b), "installed_disabled") {
			t.Fatal("enable receipt lost original proof or leaked unrelated authority", string(b), err)
		}
	}
}
func TestNativeWorkspaceSkillCandidateEnableAvailability(t *testing.T) {
	q := nativeWorkspaceCandidateEnableFixture()
	ctx := t.Context()
	var absent *Service
	if absent.NativeWorkspaceSkillCandidateEnableAvailable(ctx) {
		t.Fatal("empty host available")
	}
	if got, err := absent.EnableWorkspaceSkillCandidateNative(ctx, q); err == nil || got != (NativeWorkspaceSkillCandidateEnableAck{}) {
		t.Fatal("empty host accepted enable")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeWorkspaceSkillCandidateEnableAvailable(cancelled) || svc.NativeWorkspaceSkillCandidateEnableAvailable(nil) {
		t.Fatal("cancelled/empty context available")
	}
	if _, err := svc.EnableWorkspaceSkillCandidateNative(cancelled, q); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if svc.NativeWorkspaceSkillCandidateEnableAvailable(ctx) {
			t.Fatal("server exposed native enable")
		}
		if _, err := svc.EnableWorkspaceSkillCandidateNative(ctx, q); err == nil {
			t.Fatal("server accepted enable")
		}
	}
	q.AllowEnable = false
	if _, err := svc.EnableWorkspaceSkillCandidateNative(ctx, q); err == nil {
		t.Fatal("missing separate enable permission accepted")
	}
}
