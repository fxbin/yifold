package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestBuilderRootSettleExactFlagsV1(t *testing.T) {
	p := filepath.Join(t.TempDir(), "state")
	args := []string{"original-launch", "--run-id", "run_1234567890123456789_abcdefghijklmnopqrstuv", "--expected-seq", "42", "--expected-event-hash", strings.Repeat("a", 64), "--workspace", p, "--state-dir", p, "--config", filepath.Join(p, "config.yaml"), "--json"}
	if got, ok := parseBuilderSettleArgsV1(args); !ok || got.seq != 42 || got.fromResponse {
		t.Fatal(got, ok)
	}
	if got, ok := parseBuilderSettleArgsV1(append(append([]string(nil), args...), "--from-finished-response")); !ok || !got.fromResponse || got.seq != 42 {
		t.Fatal(got, ok)
	}
	for _, edit := range []func([]string) []string{
		func(a []string) []string { return append(a, "--allow-model") },
		func(a []string) []string { return append(a, "--from-finished-response", "--from-finished-response") },
		func(a []string) []string { return append(a, "--from-finished-response=true") },
		func(a []string) []string { return a[:len(a)-1] },
		func(a []string) []string { a[3] = "--run-id"; return a },
		func(a []string) []string { a[4] = "042"; return a },
		func(a []string) []string { a[6] = strings.Repeat("A", 64); return a },
		func(a []string) []string { a[8] = "relative"; return a },
	} {
		if _, ok := parseBuilderSettleArgsV1(edit(append([]string(nil), args...))); ok {
			t.Fatal("ambiguous or unauthorized argument admitted")
		}
	}
}
