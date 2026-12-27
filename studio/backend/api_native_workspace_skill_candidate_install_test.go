// [INPUT]: 明确的原候选停用安装请求与独立原身份冷读合同。
// [OUTPUT]: 精确字段/许可/计数、非原生宿主和回执区别。
// [POS]: 纯请求及回执合同测试；实际本机发布由独立 App/实体链核验。
package desktop

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func nativeWorkspaceCandidateInstallFixture() NativeWorkspaceSkillCandidateInstallRequest {
	return NativeWorkspaceSkillCandidateInstallRequest{Workspace: "/tmp/isolated", WorkspaceHash: "sha256:" + strings.Repeat("a", 64),
		Name: "fixture-manual", PackageDigest: "sha256:" + strings.Repeat("b", 64), PackageFiles: 2, PackageBytes: 350, AllowInstallDisabled: true}
}

func TestNativeWorkspaceSkillCandidateInstallRequests(t *testing.T) {
	q := nativeWorkspaceCandidateInstallFixture()
	raw, err := json.Marshal(q)
	var got NativeWorkspaceSkillCandidateInstallRequest
	if err != nil || json.Unmarshal(raw, &got) != nil || got != q {
		t.Fatal("exact confirm failed", err)
	}
	read := NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: q.Workspace, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest}
	readRaw, err := json.Marshal(read)
	var r NativeWorkspaceSkillCandidateInstallReadRequest
	if err != nil || json.Unmarshal(readRaw, &r) != nil || r != read {
		t.Fatal("exact cold req failed", err)
	}
	for name, change := range map[string]func(*NativeWorkspaceSkillCandidateInstallRequest){
		"no consent":           func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.AllowInstallDisabled = false },
		"relative workspace":   func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.Workspace = "tmp" },
		"traversing workspace": func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.Workspace = "/tmp/../isolated" },
		"name source path":     func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.Name = "candidate-skill/name" },
		"credential name":      func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.Name = "sk-" + strings.Repeat("a", 32) },
		"workspace digest":     func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.WorkspaceHash = "bad" },
		"package digest":       func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.PackageDigest = "bad" },
		"zero files":           func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.PackageFiles = 0 },
		"too many files":       func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.PackageFiles = 513 },
		"negative bytes":       func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.PackageBytes = -1 },
		"too many bytes":       func(v *NativeWorkspaceSkillCandidateInstallRequest) { v.PackageBytes = (8 << 20) + 1 },
	} {
		t.Run(name, func(t *testing.T) {
			bad := q
			change(&bad)
			b, err := json.Marshal(bad)
			if err != nil || json.Unmarshal(b, &got) == nil {
				t.Fatal("invalid installation admitted", err)
			}
		})
	}
	for _, extra := range []string{`"name":"other"`, `"source":"/tmp/other"`, `"state_dir":"/tmp/other"`, `"allow_enable":true`, `"Scope":"user"`, `"review_digest":"wrong"`} {
		bad := append(append([]byte(nil), raw[:len(raw)-1]...), []byte(","+extra+"}")...)
		if json.Unmarshal(bad, &got) == nil {
			t.Fatal("unknown/duplicate request admitted", extra)
		}
	}
	if json.Unmarshal(readRaw, &got) == nil || json.Unmarshal(raw, &r) == nil {
		t.Fatal("cold and install requests silently interchanged")
	}
	for _, bad := range []string{strings.Replace(string(readRaw), `"package_digest":"`+q.PackageDigest+`"`, `"package_digest":null`, 1),
		strings.Replace(string(readRaw), `,"name":"fixture-manual"`, "", 1),
		strings.Replace(string(raw), `"allow_install_disabled":true`, `"allow_install_disabled":"true"`, 1)} {
		// readRaw lacks exact install fields; raw includes only valid install field names.
		if json.Unmarshal([]byte(bad), &got) == nil || json.Unmarshal([]byte(bad), &r) == nil {
			t.Fatal("invalid JSON accepted")
		}
	}
}

func TestNativeWorkspaceSkillCandidateInstallReceiptShapes(t *testing.T) {
	q := nativeWorkspaceCandidateInstallFixture()
	for _, item := range []struct {
		status, code string
		count        int
	}{{"installed_disabled", "", 6}, {"unconfirmed", CodeWorkspaceSkillCandidateInstallUnconfirmed, 7}} {
		ack := nativeWorkspaceSkillCandidateInstallAck(q, item.status, item.code)
		b, err := json.Marshal(ack)
		var fields map[string]json.RawMessage
		if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != item.count ||
			ack.Status != item.status || ack.ErrorCode != item.code || ack.PackageDigest != q.PackageDigest || ack.PackageFiles != q.PackageFiles || ack.PackageBytes != q.PackageBytes ||
			strings.Contains(string(b), q.Workspace) || strings.Contains(string(b), "allow_install_disabled") {
			t.Fatal("receipt leaked authority or lost original identity", string(b), err)
		}
	}
	unknown := app.WorkspaceSkillCandidateInstallObservation{Status: "unconfirmed", WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest}
	var fields map[string]json.RawMessage
	b, err := json.Marshal(unknown)
	if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != 4 {
		t.Fatal("unknown cold state inferred actual facts", string(b), err)
	}
	enabled := false
	present := app.WorkspaceSkillCandidateInstallObservation{Status: "present", WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest, PackageFiles: q.PackageFiles, PackageBytes: q.PackageBytes, Enabled: &enabled}
	b, err = json.Marshal(present)
	fields = nil
	if err != nil || json.Unmarshal(b, &fields) != nil || len(fields) != 7 || string(fields["enabled"]) != "false" || strings.Contains(string(b), "installed_disabled") {
		t.Fatal("present cold state omitted disabled observation or attributed installation", string(b), err)
	}
}

func TestNativeWorkspaceSkillCandidateInstallAvailability(t *testing.T) {
	q := nativeWorkspaceCandidateInstallFixture()
	read := NativeWorkspaceSkillCandidateInstallReadRequest{Workspace: q.Workspace, WorkspaceHash: q.WorkspaceHash, Name: q.Name, PackageDigest: q.PackageDigest}
	ctx := t.Context()
	var absent *Service
	if absent.NativeWorkspaceSkillCandidateInstallAvailable(ctx) {
		t.Fatal("empty host available")
	}
	if got, err := absent.InstallWorkspaceSkillCandidateDisabledNative(ctx, q); err == nil || got != (NativeWorkspaceSkillCandidateInstallAck{}) {
		t.Fatal("empty host accepted install")
	}
	if got, err := absent.ReadWorkspaceSkillCandidateInstallNative(ctx, read); err == nil || got != (app.WorkspaceSkillCandidateInstallObservation{}) {
		t.Fatal("empty host accepted read")
	}
	api := NewAPI(app.Service{}, nil, nil)
	t.Cleanup(func() { _ = api.controller.Shutdown(time.Second) })
	svc := NewService(api)
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if svc.NativeWorkspaceSkillCandidateInstallAvailable(cancelled) || svc.NativeWorkspaceSkillCandidateInstallAvailable(nil) {
		t.Fatal("cancelled/empty context available")
	}
	if _, err := svc.InstallWorkspaceSkillCandidateDisabledNative(cancelled, q); err == nil {
		t.Fatal("cancelled request accepted")
	}
	if !nativeGoalWorkerMemoryReceiptEnabled {
		if svc.NativeWorkspaceSkillCandidateInstallAvailable(ctx) {
			t.Fatal("server exposed native install")
		}
		if _, err := svc.InstallWorkspaceSkillCandidateDisabledNative(ctx, q); err == nil {
			t.Fatal("server accepted install")
		}
		if _, err := svc.ReadWorkspaceSkillCandidateInstallNative(ctx, read); err == nil {
			t.Fatal("server accepted cold read")
		}
	}
	q.AllowInstallDisabled = false
	if _, err := svc.InstallWorkspaceSkillCandidateDisabledNative(ctx, q); err == nil {
		t.Fatal("missing consent not rejected")
	}
}
