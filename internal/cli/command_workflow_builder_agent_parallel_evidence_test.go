package cli

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuilderParallelTeamEvidenceV1PublicHelp(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := Run(t.Context(), []string{"workflow", "builder-agent-parallel-evidence", "--help"}, &out, &errOut); code != ExitOK || errOut.Len() != 0 || !strings.Contains(out.String(), "--expect-head <raw64>") {
		t.Fatalf("evidence help unavailable: exit=%d out=%q err=%q", code, out.String(), errOut.String())
	}
}

func TestBuilderParallelTeamEvidenceV1PublicInvalidOptions(t *testing.T) {
	dir := t.TempDir()
	base := []string{"workflow", "builder-agent-parallel-evidence", "original-launch", "--expect-head", strings.Repeat("a", 64), "--workspace", filepath.Join(dir, "workspace"), "--state-dir", filepath.Join(dir, "state"), "--json"}
	for _, extra := range [][]string{{"--config", filepath.Join(dir, "config.yaml")}, {"--allow-original-root-answers"}, {"--expect-head", strings.Repeat("b", 64)}, {"--json"}, {"--include-human-review-note"}, {"--expect-head=" + strings.Repeat("c", 64)}} {
		var out, errOut bytes.Buffer
		code := Run(t.Context(), append(append([]string(nil), base...), extra...), &out, &errOut)
		if code != ExitUsage || out.Len() != 0 {
			t.Fatalf("unexpected result for extra option: code=%d", code)
		}
	}
}

func TestBuilderParallelTeamEvidenceV1ExactArgs(t *testing.T) {
	dir := t.TempDir()
	head, w, s := strings.Repeat("a", 64), filepath.Join(dir, "workspace"), filepath.Join(dir, "state")
	base := []string{"original-launch", "--expect-head", head, "--workspace", w, "--state-dir", s, "--json"}
	p, ok := parseBuilderParallelTeamEvidenceArgsV1(base)
	if !ok || p.launchID != "original-launch" || p.head != head || p.workspace != w || p.state != s {
		t.Fatal("valid exact original selection lost")
	}
	changed := func(i int, value string) []string { a := append([]string(nil), base...); a[i] = value; return a }
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"zero-head", changed(2, strings.Repeat("0", 64))},
		{"uppercase-head", changed(2, strings.Repeat("A", 64))},
		{"prefixed-head", changed(2, "sha256:"+head)},
		{"short-head", changed(2, head[:63])},
		{"relative-root", changed(4, "workspace")},
		{"unclean-root", changed(4, w+"/../other")},
		{"relative-state", changed(6, "state")},
		{"launch-path", changed(0, "../launch")},
		{"launch-empty", changed(0, "")},
		{"launch-spaced", changed(0, "original launch")},
		{"launch-overbound", changed(0, strings.Repeat("a", 129))},
		{"missing-json", base[:len(base)-1]},
		{"duplicate-head", append(append([]string(nil), base...), "--expect-head", head)},
		{"equals", append(append([]string(nil), base...), "--json=true")},
		{"config", append(append([]string(nil), base...), "--config", filepath.Join(dir, "config.yaml"))},
		{"extra", append(append([]string(nil), base...), "other-launch")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseBuilderParallelTeamEvidenceArgsV1(tc.args); ok {
				t.Fatal("invalid original selection accepted")
			}
		})
	}
}
