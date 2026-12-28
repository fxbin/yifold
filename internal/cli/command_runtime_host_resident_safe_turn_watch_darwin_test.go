//go:build darwin

package cli

import (
	"bytes"
	"testing"
)

func TestB90ResidentWatchModesExplicitMutuallyExclusive(t *testing.T) {
	for _, args := range [][]string{
		{"fixture", "--watch-safe-turn-recovery=0s"},
		{"fixture", "--watch-safe-turn-recovery=-1s"},
		{"fixture", "--watch-safe-turn-recovery=2h1s"},
		{"fixture", "--watch-safe-turn-recovery=1s", "--watch-recovery=1s"},
		{"fixture", "--watch-recovery=1s", "--watch-safe-turn-recovery=1s"},
		{"fixture", "--watch-safe-turn-recovery=1s", "--watch-safe-turn-recovery=1s"},
	} {
		var stdout, stderr bytes.Buffer
		c := Command{Stdout: &stdout, Stderr: &stderr}
		if code := c.runtimeHostResidentStart(t.Context(), args); code != ExitUsage || stdout.Len() != 0 || !bytes.Contains(stderr.Bytes(), []byte("choose only one")) && !bytes.Contains(stderr.Bytes(), []byte("one positive duration")) {
			t.Fatal(args, code, stderr.String())
		}
	}
	var stdout, stderr bytes.Buffer
	c := Command{Stdout: &stdout, Stderr: &stderr}
	if code := c.runtimeHostResidentStart(t.Context(), []string{"fixture", "--watch-safe-turn-recovery=1s"}); code != ExitUsage || stdout.Len() != 0 || bytes.Contains(stderr.Bytes(), []byte("flag provided but not defined")) {
		t.Fatal(code, stderr.String())
	}
}
