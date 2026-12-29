package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestTaskBuilderCoordinatorV1ExactArgs(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "original-review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, v := range []struct {
		action string
		args   []string
	}{
		{taskCoordinatorPreviewV1, preview}, {taskCoordinatorGenerateV1, generate},
	} {
		if _, ok := parseTaskCoordinatorArgsV1(v.action, v.args); !ok {
			t.Fatal("valid exact flags refused", v.action)
		}
		for _, extra := range [][]string{{"--workspace", root}, {"--config", filepath.Join(root, "other.yaml")}, {"--json"}, {"--intent", "unbound free intent"}, {"--allow-task-goal-criteria-send"}} {
			bad := append(append([]string(nil), v.args...), extra...)
			if _, ok := parseTaskCoordinatorArgsV1(v.action, bad); ok {
				t.Fatal("duplicate/unknown/foreign mode accepted", extra)
			}
		}
	}
	missing := append([]string(nil), generate[:3]...)
	missing = append(missing, generate[4:]...)
	if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, missing); ok {
		t.Fatal("missing explicit consent")
	}
	for _, badRev := range []string{"0", "01", "9007199254740992"} {
		bad := append([]string(nil), preview...)
		bad[2] = badRev
		if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, bad); ok {
			t.Fatal("inexact revision accepted", badRev)
		}
	}
}

func TestTaskBuilderCoordinatorV1ExplicitPreviewOptions(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "original-review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, tc := range []struct {
		name  string
		extra []string
		ok    bool
	}{
		{"legacy", nil, true},
		{"twenty", []string{"--max-wall-seconds", "20"}, true},
		{"one-hundred-twenty", []string{"--max-wall-seconds", "120"}, true},
		{"paths-only", []string{"--preserve-reviewed-paths"}, true},
		{"both", []string{"--preserve-reviewed-paths", "--max-wall-seconds", "45"}, true},
		{"below", []string{"--max-wall-seconds", "19"}, false},
		{"above", []string{"--max-wall-seconds", "121"}, false},
		{"zero", []string{"--max-wall-seconds", "0"}, false},
		{"negative", []string{"--max-wall-seconds", "-20"}, false},
		{"sign", []string{"--max-wall-seconds", "+20"}, false},
		{"leading-zero", []string{"--max-wall-seconds", "020"}, false},
		{"space", []string{"--max-wall-seconds", "20 "}, false},
		{"decimal", []string{"--max-wall-seconds", "20.0"}, false},
		{"overflow", []string{"--max-wall-seconds", "18446744073709551616"}, false},
		{"missing", []string{"--max-wall-seconds"}, false},
		{"duplicate-wall", []string{"--max-wall-seconds", "20", "--max-wall-seconds", "45"}, false},
		{"duplicate-paths", []string{"--preserve-reviewed-paths", "--preserve-reviewed-paths"}, false},
		{"wall-equals", []string{"--max-wall-seconds=20"}, false},
		{"paths-equals", []string{"--preserve-reviewed-paths=true"}, false},
		{"paths-value", []string{"--preserve-reviewed-paths", "false"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, preview...), tc.extra...)
			parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, args)
			if ok != tc.ok {
				t.Fatalf("preview accepted=%t want %t", ok, tc.ok)
			}
			if ok {
				wall := map[string]int{"twenty": 20, "one-hundred-twenty": 120, "both": 45}[tc.name]
				preserve := tc.name == "paths-only" || tc.name == "both"
				if parsed.options.MaxWallSeconds != wall || parsed.options.PreserveReviewedPaths != preserve {
					t.Fatalf("preview lost exact optional values: %+v", parsed.options)
				}
			}
			if !tc.ok {
				var out, errOut bytes.Buffer
				code := Run(context.Background(), append([]string{"task", taskCoordinatorPreviewV1}, args...), &out, &errOut)
				if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorPreviewUsageV1+"\n" {
					t.Fatalf("wrong preview options reached config or service: exit=%d out=%q err=%q", code, out.String(), errOut.String())
				}
			}
		})
	}
	// 可选值不能代替任一旧必选项。
	missingPreset := append(append([]string{}, preview[:3]...), preview[5:]...)
	missingPreset = append(missingPreset, "--max-wall-seconds", "45", "--preserve-reviewed-paths")
	if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, missingPreset); ok {
		t.Fatal("optional flags replaced missing required preset")
	}
	if parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, generate); !ok || parsed.options.MaxWallSeconds != 0 || parsed.options.PreserveReviewedPaths {
		t.Fatal("legacy generate must use only original reviewed options")
	}
	for _, extra := range [][]string{{"--max-wall-seconds", "45"}, {"--preserve-reviewed-paths"}, {"--preserve-reviewed-paths", "--max-wall-seconds", "45"}} {
		args := append(append([]string{}, generate...), extra...)
		if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, args); ok {
			t.Fatal("generate accepted options outside original review", extra)
		}
		var out, errOut bytes.Buffer
		code := Run(context.Background(), append([]string{"task", taskCoordinatorGenerateV1}, args...), &out, &errOut)
		if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorGenerateUsageV1+"\n" {
			t.Fatalf("generate options reached config/review/service: exit=%d out=%q err=%q", code, out.String(), errOut.String())
		}
	}
}

func TestTaskBuilderCoordinatorV1DeadlineDiagnostic(t *testing.T) {
	unknown := "original coordinator attempt not confirmed; do not retry this review"
	deadline := "original coordinator deadline reached; attempt consumed or unconfirmed; do not retry this review"
	for _, tc := range []struct {
		err  error
		want string
	}{
		{app.ErrTaskBuilderCoordinatorUnconfirmedV1, unknown},
		{context.DeadlineExceeded, unknown},
		{errors.New("deadline reached; private fixture detail"), unknown},
		{errors.Join(app.ErrTaskBuilderCoordinatorUnconfirmedV1, fmt.Errorf("private fixture detail: %w", app.ErrTaskBuilderCoordinatorDeadlineV1)), deadline},
	} {
		if got := taskCoordinatorGenerateFailureV1(tc.err); got != tc.want || exitFor(tc.err) != ExitFailed {
			t.Fatalf("inexact failure classification: %q, exit=%d", got, exitFor(tc.err))
		}
	}
}

func TestTaskBuilderCoordinatorV1StrictFourNodeSchema(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, tc := range []struct {
		name  string
		extra []string
		ok    bool
	}{
		{"legacy", nil, true},
		{"strict-only", []string{"--strict-four-node-schema"}, true},
		{"strict-with-wall", []string{"--strict-four-node-schema", "--max-wall-seconds", "60"}, true},
		{"all-options", []string{"--preserve-reviewed-paths", "--max-wall-seconds", "45", "--strict-four-node-schema"}, true},
		{"duplicate", []string{"--strict-four-node-schema", "--strict-four-node-schema"}, false},
		{"equals", []string{"--strict-four-node-schema=true"}, false},
		{"value", []string{"--strict-four-node-schema", "false"}, false},
		{"single-dash", []string{"-strict-four-node-schema"}, false},
		{"unknown-alias", []string{"--strict-graph"}, false},
		{"bad-wall", []string{"--strict-four-node-schema", "--max-wall-seconds", "121"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, preview...), tc.extra...)
			parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, args)
			if ok != tc.ok {
				t.Fatalf("preview accepted=%t want %t", ok, tc.ok)
			}
			if ok {
				wall := map[string]int{"strict-with-wall": 60, "all-options": 45}[tc.name]
				if parsed.options.StrictFourNodeSchema != (tc.name != "legacy") || parsed.options.MaxWallSeconds != wall || parsed.options.PreserveReviewedPaths != (tc.name == "all-options") {
					t.Fatalf("preview lost exact options: %+v", parsed.options)
				}
			}
			if !tc.ok {
				var out, errOut bytes.Buffer
				code := Run(context.Background(), append([]string{"task", taskCoordinatorPreviewV1}, args...), &out, &errOut)
				if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorPreviewUsageV1+"\n" {
					t.Fatalf("malformed strict choice reached config/service: exit=%d out=%q err=%q", code, out.String(), errOut.String())
				}
			}
		})
	}
	var helpOut, helpErr bytes.Buffer
	if code := Run(context.Background(), []string{"task", taskCoordinatorPreviewV1, "--help"}, &helpOut, &helpErr); code != ExitOK || helpErr.Len() != 0 || !strings.Contains(helpOut.String(), "[--strict-four-node-schema]") {
		t.Fatal("strict preview help missing")
	}
	helpOut.Reset()
	helpErr.Reset()
	if code := Run(context.Background(), []string{"help"}, &helpOut, &helpErr); code != ExitOK || helpOut.Len() != 0 || !strings.Contains(helpErr.String(), "Strict schema selects a reviewed fixed four-node graph contract") {
		t.Fatal("global help missing strict reviewed contract")
	}
	for _, tc := range []struct {
		action string
		args   []string
		usage  string
	}{
		{taskCoordinatorGenerateV1, generate, taskCoordinatorGenerateUsageV1},
		{taskCoordinatorStatusV1, []string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--json"}, taskCoordinatorStatusUsageV1},
	} {
		var out, errOut bytes.Buffer
		args := append(append([]string{"task", tc.action}, tc.args...), "--strict-four-node-schema")
		code := Run(context.Background(), args, &out, &errOut)
		if code != ExitUsage || out.Len() != 0 || errOut.String() != tc.usage+"\n" {
			t.Fatalf("strict choice overrode original review: action=%s exit=%d out=%q err=%q", tc.action, code, out.String(), errOut.String())
		}
	}
}

func TestTaskBuilderCoordinatorV1OutputTokenOptionB108(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, tc := range []struct {
		name             string
		extra            []string
		output, wall     int
		preserve, strict bool
		ok               bool
	}{
		{"legacy", nil, 0, 0, false, false, true},
		{"minimum", []string{"--max-output-tokens", "4000"}, 4000, 0, false, false, true},
		{"middle", []string{"--max-output-tokens", "8192"}, 8192, 0, false, false, true},
		{"maximum", []string{"--max-output-tokens", "16384"}, 16384, 0, false, false, true},
		{"combined", []string{"--strict-four-node-schema", "--max-output-tokens", "10000", "--preserve-reviewed-paths", "--max-wall-seconds", "60"}, 10000, 60, true, true, true},
		{"below", []string{"--max-output-tokens", "3999"}, 0, 0, false, false, false},
		{"above", []string{"--max-output-tokens", "16385"}, 0, 0, false, false, false},
		{"zero", []string{"--max-output-tokens", "0"}, 0, 0, false, false, false},
		{"negative", []string{"--max-output-tokens", "-4000"}, 0, 0, false, false, false},
		{"sign", []string{"--max-output-tokens", "+4000"}, 0, 0, false, false, false},
		{"leading-zero", []string{"--max-output-tokens", "04000"}, 0, 0, false, false, false},
		{"space", []string{"--max-output-tokens", "4000 "}, 0, 0, false, false, false},
		{"decimal", []string{"--max-output-tokens", "4000.0"}, 0, 0, false, false, false},
		{"overflow", []string{"--max-output-tokens", "18446744073709551616"}, 0, 0, false, false, false},
		{"empty", []string{"--max-output-tokens", ""}, 0, 0, false, false, false},
		{"missing", []string{"--max-output-tokens"}, 0, 0, false, false, false},
		{"duplicate", []string{"--max-output-tokens", "4000", "--max-output-tokens", "8192"}, 0, 0, false, false, false},
		{"equals", []string{"--max-output-tokens=8192"}, 0, 0, false, false, false},
		{"single-dash", []string{"-max-output-tokens", "8192"}, 0, 0, false, false, false},
		{"alias", []string{"--max-output", "8192"}, 0, 0, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, preview...), tc.extra...)
			parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, args)
			if ok != tc.ok {
				t.Fatalf("preview accepted=%t want %t", ok, tc.ok)
			}
			if ok {
				o := parsed.options
				if o.MaxOutputTokens != tc.output || o.MaxWallSeconds != tc.wall || o.PreserveReviewedPaths != tc.preserve || o.StrictFourNodeSchema != tc.strict {
					t.Fatalf("preview lost the exact options: %+v", o)
				}
				return
			}
			var out, errOut bytes.Buffer
			code := Run(context.Background(), append([]string{"task", taskCoordinatorPreviewV1}, args...), &out, &errOut)
			if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorPreviewUsageV1+"\n" {
				t.Fatalf("malformed output choice reached config/service: exit=%d out=%q err=%q", code, out.String(), errOut.String())
			}
		})
	}
	missingPreset := append(append([]string{}, preview[:3]...), preview[5:]...)
	missingPreset = append(missingPreset, "--max-output-tokens", "8192")
	if _, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, missingPreset); ok {
		t.Fatal("output option replaced missing required preset")
	}
	if parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, generate); !ok || parsed.options.MaxOutputTokens != 0 {
		t.Fatal("legacy generate must use the original reviewed output cap")
	}
	for _, tc := range []struct {
		action string
		args   []string
		usage  string
	}{
		{taskCoordinatorGenerateV1, generate, taskCoordinatorGenerateUsageV1},
		{taskCoordinatorStatusV1, []string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--json"}, taskCoordinatorStatusUsageV1},
	} {
		var out, errOut bytes.Buffer
		args := append(append([]string{"task", tc.action}, tc.args...), "--max-output-tokens", "8192")
		code := Run(context.Background(), args, &out, &errOut)
		if code != ExitUsage || out.Len() != 0 || errOut.String() != tc.usage+"\n" {
			t.Fatalf("original review output cap overridden: action=%s exit=%d out=%q err=%q", tc.action, code, out.String(), errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"task", taskCoordinatorPreviewV1, "--help"}, &out, &errOut); code != ExitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "[--max-output-tokens <4000..16384>]") {
		t.Fatal("reviewed output option missing from preview help")
	}
	out.Reset()
	errOut.Reset()
	if code := Run(context.Background(), []string{"help"}, &out, &errOut); code != ExitOK || out.Len() != 0 || !strings.Contains(errOut.String(), "declared provider context/output, generation and cost limits") || !strings.Contains(errOut.String(), "does not guarantee a candidate or authorize another request") {
		t.Fatal("global help missing explicit cap and no-retry boundary")
	}
}

func TestTaskBuilderCoordinatorV1FixedTopologyTextB109(t *testing.T) {
	root := t.TempDir()
	base := []string{"--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--config", filepath.Join(root, "config.yaml"), "--json"}
	preview := append([]string{"task_123_abcdefghijklmnopqrstuv", "--expected-revision", "1", "--preset", "named"}, base...)
	generate := append([]string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--allow-task-goal-criteria-send"}, base...)
	for _, tc := range []struct {
		name                    string
		extra                   []string
		fixed, strict, preserve bool
		wall, output            int
		ok                      bool
	}{
		{"legacy", nil, false, false, false, 0, 0, true},
		{"strict-only", []string{"--strict-four-node-schema"}, false, true, false, 0, 0, true},
		{"fixed-only", []string{"--fixed-topology-text"}, true, false, false, 0, 0, true},
		{"fixed-combined", []string{"--preserve-reviewed-paths", "--fixed-topology-text", "--max-wall-seconds", "60", "--max-output-tokens", "8192"}, true, false, true, 60, 8192, true},
		{"strict-then-fixed", []string{"--strict-four-node-schema", "--fixed-topology-text"}, false, false, false, 0, 0, false},
		{"fixed-then-strict", []string{"--fixed-topology-text", "--strict-four-node-schema"}, false, false, false, 0, 0, false},
		{"duplicate", []string{"--fixed-topology-text", "--fixed-topology-text"}, false, false, false, 0, 0, false},
		{"equals", []string{"--fixed-topology-text=true"}, false, false, false, 0, 0, false},
		{"value", []string{"--fixed-topology-text", "false"}, false, false, false, 0, 0, false},
		{"single-dash", []string{"-fixed-topology-text"}, false, false, false, 0, 0, false},
		{"alias", []string{"--fixed-topology"}, false, false, false, 0, 0, false},
		{"bad-output", []string{"--fixed-topology-text", "--max-output-tokens", "3999"}, false, false, false, 0, 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append(append([]string{}, preview...), tc.extra...)
			parsed, ok := parseTaskCoordinatorArgsV1(taskCoordinatorPreviewV1, args)
			if ok != tc.ok {
				t.Fatalf("preview accepted=%t want %t", ok, tc.ok)
			}
			if ok {
				o := parsed.options
				if o.FixedTopologyText != tc.fixed || o.StrictFourNodeSchema != tc.strict || o.PreserveReviewedPaths != tc.preserve || o.MaxWallSeconds != tc.wall || o.MaxOutputTokens != tc.output {
					t.Fatalf("preview lost exact mode or other options: %+v", o)
				}
				return
			}
			var out, errOut bytes.Buffer
			code := Run(context.Background(), append([]string{"task", taskCoordinatorPreviewV1}, args...), &out, &errOut)
			if code != ExitUsage || out.Len() != 0 || errOut.String() != taskCoordinatorPreviewUsageV1+"\n" {
				t.Fatalf("wrong mode reached config/service: exit=%d out=%q err=%q", code, out.String(), errOut.String())
			}
		})
	}
	if p, ok := parseTaskCoordinatorArgsV1(taskCoordinatorGenerateV1, generate); !ok || p.options.FixedTopologyText || p.options.StrictFourNodeSchema {
		t.Fatal("legacy generate must consume only original reviewed mode")
	}
	for _, tc := range []struct {
		action string
		args   []string
		usage  string
	}{
		{taskCoordinatorGenerateV1, generate, taskCoordinatorGenerateUsageV1},
		{taskCoordinatorStatusV1, []string{filepath.Join(root, "review.json"), "--confirm-digest", "sha256:" + strings.Repeat("a", 64), "--workspace", filepath.Join(root, "workspace"), "--state-dir", filepath.Join(root, "state"), "--json"}, taskCoordinatorStatusUsageV1},
	} {
		var out, errOut bytes.Buffer
		args := append(append([]string{"task", tc.action}, tc.args...), "--fixed-topology-text")
		code := Run(context.Background(), args, &out, &errOut)
		if code != ExitUsage || out.Len() != 0 || errOut.String() != tc.usage+"\n" {
			t.Fatalf("original mode override accepted: action=%s exit=%d out=%q err=%q", tc.action, code, out.String(), errOut.String())
		}
	}
	var out, errOut bytes.Buffer
	if code := Run(context.Background(), []string{"task", taskCoordinatorPreviewV1, "--help"}, &out, &errOut); code != ExitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "[--fixed-topology-text]") {
		t.Fatal("fixed topology option missing from preview help")
	}
	out.Reset()
	errOut.Reset()
	if code := Run(context.Background(), []string{"help"}, &out, &errOut); code != ExitOK || out.Len() != 0 || !strings.Contains(errOut.String(), "mutually exclusive with strict schema") || !strings.Contains(errOut.String(), "the host builds the fixed graph") || !strings.Contains(errOut.String(), "no save or execution approval and does not retry") {
		t.Fatal("global help missing original mode or authority boundary")
	}
}
