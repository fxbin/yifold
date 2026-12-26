// [INPUT]: 解析计划和 YiFold 构建身份。
// [OUTPUT]: 计划敏感性和构建指纹断言。
// [POS]: 约束冻结器与运行事件的身份一致性。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package benchmark

import (
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// TestResolvedExecutionPlanDigestSensitivity 锁定解析计划摘要合同：空计划拒
// 绝产出，任意记录的值或来源漂移都改变摘要。
func TestResolvedExecutionPlanDigestSensitivity(t *testing.T) {
	base := []config.ResolutionEntry{
		{Field: "budget.max_turns", Value: "80", Source: "profile:complex"},
		{Field: "provider.model", Value: "test-model", Source: "yaml"},
	}
	first, err := ResolvedExecutionPlanDigest(base)
	if err != nil || !strings.HasPrefix(first, "sha256:") {
		t.Fatalf("digest fixture: %q err=%v", first, err)
	}
	same, err := ResolvedExecutionPlanDigest(append([]config.ResolutionEntry(nil), base...))
	if err != nil || same != first {
		t.Fatalf("identical plans must share the digest: %q vs %q (%v)", first, same, err)
	}
	valueDrift := append([]config.ResolutionEntry(nil), base...)
	valueDrift[0].Value = "40"
	drifted, err := ResolvedExecutionPlanDigest(valueDrift)
	if err != nil {
		t.Fatalf("value drift digest: %v", err)
	}
	if drifted == first {
		t.Fatal("value drift must change the digest")
	}
	sourceDrift := append([]config.ResolutionEntry(nil), base...)
	sourceDrift[1].Source = "cli"
	sourceChanged, err := ResolvedExecutionPlanDigest(sourceDrift)
	if err != nil {
		t.Fatalf("source drift digest: %v", err)
	}
	if sourceChanged == first {
		t.Fatal("source drift must change the digest")
	}
	if _, err := ResolvedExecutionPlanDigest(nil); err == nil {
		t.Fatal("an empty plan must fail closed")
	}
}

// TestYiFoldBuildIdentityFingerprint 验证冻结器使用 YiFold 构建身份域。
func TestYiFoldBuildIdentityFingerprint(t *testing.T) {
	identity := domain.BuildIdentity{Revision: "abc123", Dirty: "false", Flavor: "plain"}
	first := identity.ComputeFingerprint()
	// 固定修订、工作区状态与构建类型。字段顺序变化时必须失败。
	const expectedBuildFingerprint = "sha256:1f2c403f0cf4441bb016b0bc0e69098c6b0a28817826f428394d24855f5baa21"
	if first != expectedBuildFingerprint {
		t.Fatalf("fingerprint must stay pinned to the YiFold build identity: %q vs %q", first, expectedBuildFingerprint)
	}
	if !strings.HasPrefix(first, "sha256:") || len(first) != len("sha256:")+64 {
		t.Fatalf("fingerprint shape invalid: %q", first)
	}
	if first != identity.ComputeFingerprint() {
		t.Fatal("fingerprint must be deterministic")
	}
	dirty := identity
	dirty.Dirty = "unknown"
	if dirty.ComputeFingerprint() == first {
		t.Fatal("dirty status drift must change the fingerprint")
	}
	revision := identity
	revision.Revision = "def456"
	if revision.ComputeFingerprint() == first {
		t.Fatal("revision drift must change the fingerprint")
	}
}
