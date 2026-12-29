package cli

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestBuilderFiniteAutoJoinCLIExactConsentV1(t *testing.T) {
	preview := []string{"draft", "--revision", "1", "--preset", "local", "--launch-id", "launch", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	start := []string{"/tmp/fixture-review.json", "--confirm-digest", "sha256:fake-test", "--allow-original-root-answers", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	for _, tc := range []struct {
		action string
		args   []string
	}{{builderAutoJoinPreviewV1, preview}, {builderAutoJoinStartV1, start}} {
		if _, ok := parseBuilderAutoJoinArgsV1(tc.action, tc.args); !ok {
			t.Fatal("exact shape rejected", tc.action)
		}
	}
	noConsent := append(append([]string{}, start[:3]...), start[4:]...)
	for _, tc := range []struct {
		action string
		args   []string
	}{{builderAutoJoinStartV1, noConsent}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--allow-original-root-answers")}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--confirm-digest", "other")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--allow-original-root-answers")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--json")}, {builderAutoJoinStartV1, append(append([]string{}, start...), "--renew")}, {builderAutoJoinPreviewV1, append(append([]string{}, preview...), "--revision", "2")}} {
		if _, ok := parseBuilderAutoJoinArgsV1(tc.action, tc.args); ok {
			t.Fatal("wrong input accepted", tc.action, tc.args)
		}
	}
}

func TestBuilderFiniteAutoJoinCLIBudgetV1(t *testing.T) {
	preview := []string{"draft", "--revision", "1", "--preset", "local", "--launch-id", "launch", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	start := []string{"/tmp/fixture-review.json", "--confirm-digest", "sha256:fake-test", "--allow-original-root-answers", "--workspace", "/tmp/fixture-work", "--state-dir", "/tmp/fixture-state", "--config", "/tmp/fixture-config", "--json"}
	budget := func(turns, tools, total string) []string {
		return []string{"--root-max-turns", turns, "--root-max-tool-calls", tools, "--total-max-model-requests", total}
	}
	for _, tc := range []struct {
		name  string
		extra []string
		ok    bool
	}{
		{"legacy", nil, true},
		{"smallest", budget("1", "1", "3"), true},
		{"maximum", budget("4", "6", "9"), true},
		{"spare", budget("2", "3", "9"), true},
		{"underreserved", budget("4", "6", "8"), false},
		{"too-many-turns", budget("5", "6", "9"), false},
		{"too-many-tools", budget("4", "7", "9"), false},
		{"too-many-requests", budget("4", "6", "10"), false},
		{"zero", budget("0", "1", "3"), false},
		{"zero-tools", budget("1", "0", "3"), false},
		{"zero-requests", budget("1", "1", "0"), false},
		{"leading-zero", budget("01", "1", "3"), false},
		{"plus", budget("+1", "1", "3"), false},
		{"negative", budget("-1", "1", "3"), false},
		{"overflow", budget("1", "1", "18446744073709551616"), false},
		{"decimal", budget("1", "1.0", "3"), false},
		{"partial", budget("1", "1", "3")[:4], false},
		{"missing-turns", budget("1", "1", "3")[2:], false},
		{"duplicate", append(budget("1", "1", "3"), "--root-max-turns", "1"), false},
		{"equals", []string{"--root-max-turns=1", "--root-max-tool-calls", "1", "--total-max-model-requests", "3"}, false},
		{"missing-value", []string{"--root-max-turns"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, preview...), tc.extra...)
			parsed, ok := parseBuilderAutoJoinArgsV1(builderAutoJoinPreviewV1, args)
			if ok != tc.ok {
				t.Fatalf("preview accepted=%t want %t", ok, tc.ok)
			}
			if !ok {
				var out, errOut bytes.Buffer
				code := Run(context.Background(), append([]string{"workflow", builderAutoJoinPreviewV1}, args...), &out, &errOut)
				if code != ExitUsage || out.Len() != 0 || errOut.String() != builderAutoJoinPreviewUsageV1+"\n" {
					t.Fatalf("malformed budget reached dispatch: exit=%d out=%q err=%q", code, out.String(), errOut.String())
				}
				return
			}
			if tc.extra == nil {
				if parsed.parallelBudget != nil {
					t.Fatal("legacy preview must not get an explicit budget")
				}
				return
			}
			var turns, tools int
			var total uint64
			fmt.Sscan(tc.extra[1], &turns)
			fmt.Sscan(tc.extra[3], &tools)
			fmt.Sscan(tc.extra[5], &total)
			b := parsed.parallelBudget
			if b == nil || b.RootMaxTurns != turns || b.RootMaxToolCalls != tools || b.TotalMaxModelRequests != total {
				t.Fatalf("preview lost exact explicit limits: %+v", b)
			}
		})
	}
	if p, ok := parseBuilderAutoJoinArgsV1(builderAutoJoinStartV1, start); !ok || p.parallelBudget != nil {
		t.Fatal("legacy start must consume original review only")
	}
	if _, ok := parseBuilderAutoJoinArgsV1(builderAutoJoinStartV1, append(start, budget("1", "1", "3")...)); ok {
		t.Fatal("start accepted budget override")
	}
	var out, errOut bytes.Buffer
	code := Run(context.Background(), append([]string{"workflow", builderAutoJoinStartV1}, append(start, budget("1", "1", "3")...)...), &out, &errOut)
	if code != ExitUsage || out.Len() != 0 || errOut.String() != builderAutoJoinStartUsageV1+"\n" {
		t.Fatalf("start budget override reached dispatch: exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestBuilderFiniteAutoJoinCLIBudgetOtherSubcommandsV1(t *testing.T) {
	for _, arg := range []string{"--root-max-turns", "--root-max-tool-calls=1", "-total-max-model-requests=3"} {
		t.Run(arg, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Run(context.Background(), []string{"workflow", "builder-agent-parallel-roots-preview", "draft", arg}, &out, &errOut)
			if code != ExitUsage || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "flag provided but not defined:") {
				t.Fatalf("foreign budget flag not rejected before app: exit=%d out=%q err=%q", code, out.String(), errOut.String())
			}
		})
	}
}

func TestBuilderFiniteAutoJoinCLIBudgetLegacyLiteralsV1(t *testing.T) {
	// 旧命令的字符串值和 -- 后的位置参数可以恰为新旗标的拼写。
	// 明确指定目录作为配置文件，确保只到达既有配置拒绝，绝不调用应用层。
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	code := Run(context.Background(), []string{"workflow", "pause", "--seq", "1", "--reason", "--root-max-turns", "--workspace", dir, "--state-dir", dir, "--config", dir, "--", "--root-max-tool-calls"}, &out, &errOut)
	if code != ExitUsage || out.Len() != 0 || !strings.HasPrefix(errOut.String(), "configuration error:") {
		t.Fatalf("legacy literal did not reach original config validation: exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}
