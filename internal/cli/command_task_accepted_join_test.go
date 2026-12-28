package cli

import "testing"

func TestAcceptedJoinTaskCLIExactScopeV1(t *testing.T) {
	base := []string{"Explicit goal", "--source-workspace", "/source", "--source-state-dir", "/source-state", "--source-launch", "launch", "--decision-head", "hash", "--accept", "A", "--check", "a", "--criterion-id", "a", "--workspace", "/target", "--state-dir", "/target-state", "--config", "/config.yaml", "--json"}
	if _, ok := parseAcceptedJoinTaskArgsV1("preview-accepted-join", base); !ok {
		t.Fatal("structured draft rejected")
	}
	repeat := append(append([]string{}, base...), "--accept=B", "--check=b", "--criterion-id=b")
	if a, ok := parseAcceptedJoinTaskArgsV1("preview-accepted-join", repeat); !ok || len(a.values["--accept"]) != 2 {
		t.Fatal("explicit repeated criteria rejected")
	}
	for _, extra := range [][]string{{"--workspace=/target"}, {"--source-state-dir", "/source-state"}, {"--decision-head", "hash"}, {"--json"}, {"--autonomous"}, {"--max-model-requests", "5"}, {"unexpected"}, {"--unknown", "x"}} {
		if _, ok := parseAcceptedJoinTaskArgsV1("preview-accepted-join", append(append([]string{}, base...), extra...)); ok {
			t.Fatal("ambiguous/extra accepted", extra)
		}
	}
	read := []string{"/review.json", "--confirm-digest", "digest", "--source-workspace", "/source", "--source-state-dir", "/source-state", "--workspace", "/target", "--state-dir", "/target-state", "--json"}
	if _, ok := parseAcceptedJoinTaskArgsV1("read-accepted-join", read); !ok {
		t.Fatal("historical read rejected")
	}
	if _, ok := parseAcceptedJoinTaskArgsV1("read-accepted-join", append(read, "--config", "/config.yaml")); ok {
		t.Fatal("historical read accepted config")
	}
	if _, ok := parseAcceptedJoinTaskArgsV1("create-accepted-join", read); ok {
		t.Fatal("create absent target config accepted")
	}
}
