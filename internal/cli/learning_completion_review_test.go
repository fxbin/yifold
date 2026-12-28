package cli

import (
	"bytes"
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestLearningCompletionCLIOptionContract(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	old := []string{"run_1_ABCDEFGHIJKLMNOPQRSTUV", "--approve", digest, "--workspace", "/work", "--state-dir", "/source", "--config", "/cfg", "--json"}
	flags := []string{"--learn-candidate-name", "fixture", "--learn-target-state-dir", "/target", "--learn-target-config", "/target-cfg", "--learn-check-id", "check", "--learn-max-model-requests", "4"}
	full := append(append([]string{}, old...), flags...)
	if p, requested, ok := parseLearningCompletionCLIArgs(full); !requested || !ok || p.selection.CandidateName != "fixture" || string(p.run) != "run_1_ABCDEFGHIJKLMNOPQRSTUV" || p.approval != digest || p.targetState != "/target" {
		t.Fatal("exact flags rejected", requested, ok)
	}
	if _, requested, ok := parseLearningCompletionCLIArgs(old); requested || !ok {
		t.Fatal("legacy flags changed")
	}
	if _, requested, ok := parseLearningCompletionCLIArgs(append(append([]string{}, old...), "--reason", "--learn-candidate-name")); requested || !ok {
		t.Fatal("legacy quoted flag value treated as new opt-in")
	}
	originalNormalized := normalizeResumeArguments(old)
	want := append(append([]string{}, old[1:]...), old[0])
	if !reflect.DeepEqual(originalNormalized, want) {
		t.Fatal("old normalization changed")
	}
	for _, x := range [][]string{
		append(append([]string{}, old...), flags[:2]...),
		append(append([]string{}, full...), "--learn-check-id", "other"),
		append(append([]string{}, full...), "--approve", digest),
		append(append([]string{}, full...), "--json"),
		append(append([]string{}, full...), "--reason", "other"),
		append(append([]string{}, full...), "--mode", "coding"),
		append(append([]string{}, full...), "--abort-run"),
		append(append([]string{}, full...), "--deny", digest),
		append(append([]string{}, full...), "--resolve", "op=not_applied"),
		append(append([]string{}, full...), "--learn-unknown", "x"),
	} {
		if _, requested, ok := parseLearningCompletionCLIArgs(x); !requested || ok {
			t.Fatalf("invalid new request accepted %v", x)
		}
	}
	// Syntax errors cannot produce a result or dispatch.
	var stdout, stderr bytes.Buffer
	c := Command{Stdout: &stdout, Stderr: &stderr, Service: app.Service{}}
	if got := c.resume(context.Background(), append(append([]string{}, old...), flags[:2]...)); got != ExitUsage || stdout.Len() != 0 {
		t.Fatal("invalid learning opt-in not usage")
	}
}
