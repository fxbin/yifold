// [INPUT]: 普通和插桩构建的公开事实。
// [OUTPUT]: 构建身份与固定指纹回归。
// [POS]: 验证 YiFold 构建域及工具链约束。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package domain

import (
	"strings"
	"testing"
)

// TestValidateBuildIdentityFlavors 表驱动锁定构建身份校验合同：plain 与 otelc
// 是仅有的两种合法 flavor；工具链事实只在 otelc 下允许出现且必须成对完整；
// 指纹必须可复算，nil 旧事件继续兼容。
func TestValidateBuildIdentityFlavors(t *testing.T) {
	const validDigest = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	validPlain := BuildIdentity{Dirty: "unknown", Flavor: "plain"}
	validPlain.Fingerprint = validPlain.ComputeFingerprint()
	validOtelc := BuildIdentity{Dirty: "false", Flavor: "otelc", OtelcVersion: "v1.1.0", InstrumentationDigest: validDigest}
	validOtelc.Fingerprint = validOtelc.ComputeFingerprint()
	cases := []struct {
		name     string
		identity *BuildIdentity
		wantErr  string
	}{
		{"nil 身份兼容旧事件", nil, ""},
		{"plain 合法", &validPlain, ""},
		{"otelc 携带完整工具链事实合法", &validOtelc, ""},
		{"未知 flavor 拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "instrumented", Fingerprint: "sha256:f"}, "unsupported"},
		{"plain 携带工具链版本拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "plain", Fingerprint: "sha256:f", OtelcVersion: "v1.1.0"}, "must not carry"},
		{"plain 携带插桩摘要拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "plain", Fingerprint: "sha256:f", InstrumentationDigest: "sha256:i"}, "must not carry"},
		{"otelc 缺工具链版本拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "otelc", Fingerprint: "sha256:f", InstrumentationDigest: validDigest}, "requires toolchain"},
		{"otelc 缺插桩摘要拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "otelc", Fingerprint: "sha256:f", OtelcVersion: "v1.1.0"}, "requires toolchain"},
		{"otelc 非法插桩摘要拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "otelc", Fingerprint: "sha256:f", OtelcVersion: "v1.1.0", InstrumentationDigest: "sha256:i"}, "sha256 digest"},
		{"dirty 非法拒绝", &BuildIdentity{Dirty: "maybe", Flavor: "plain", Fingerprint: "sha256:f"}, "dirty"},
		{"指纹缺失拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "plain"}, "fingerprint"},
		{"指纹不匹配拒绝", &BuildIdentity{Dirty: "unknown", Flavor: "plain", Fingerprint: "sha256:tampered"}, "does not match"},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			err := testCase.identity.Validate()
			if testCase.wantErr == "" {
				if err != nil {
					t.Fatalf("validate = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), testCase.wantErr) {
				t.Fatalf("validate = %v, want containing %q", err, testCase.wantErr)
			}
		})
	}
}

// TestYiFoldPlainBuildFingerprint 固定无工具链字段的 YiFold 构建指纹。
// 引入插桩事实时必须生成不同指纹。
func TestYiFoldPlainBuildFingerprint(t *testing.T) {
	const golden = "sha256:c5f3fd56afffb64558d9d555c64523b5f71c98fbef2decfc33b1a84960e81e4d"
	plain := BuildIdentity{Dirty: "unknown", Flavor: "plain"}
	if got := plain.ComputeFingerprint(); got != golden {
		t.Fatalf("plain fingerprint = %s, want golden %s", got, golden)
	}
	otelc := BuildIdentity{Dirty: "unknown", Flavor: "otelc", OtelcVersion: "v1.1.0", InstrumentationDigest: "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}
	if otelc.ComputeFingerprint() == golden {
		t.Fatal("otelc facts must change the build fingerprint")
	}
}
