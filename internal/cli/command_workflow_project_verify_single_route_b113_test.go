//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestB113SinglePublicRouteDispatch(t *testing.T) {
	for _, args := range [][]string{
		{"workflow", "project-verify-single"},
		{"workflow", "project-verify-single", "local-create", "--stdin"},
		{"workflow", "project-verify-single", "status", "--stdin", "--config", "OUTSIDE"},
	} {
		var out, err bytes.Buffer
		c := Command{Stdout: &out, Stderr: &err}
		if code := c.Run(context.Background(), args); code != ExitUsage || out.Len() != 0 ||
			!strings.Contains(err.String(), "usage: yifold workflow project-verify-single <preview|run|review|status> --stdin") ||
			strings.Contains(err.String(), "OUTSIDE") {
			t.Fatalf("single public route did not enforce its typed usage: %v exit=%d", args, code)
		}
	}
}
