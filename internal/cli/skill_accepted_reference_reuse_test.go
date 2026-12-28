package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestReviewAcceptedReferenceSkillReuseCLIContract(t *testing.T) {
	var out, err bytes.Buffer
	c := Command{Stdout: &out, Stderr: &err}
	if code := c.Run(context.Background(), []string{"skills", "review-accepted-reference-reuse", "--help"}); code != ExitOK || err.Len() != 0 || !strings.Contains(out.String(), "review-accepted-reference-reuse") || strings.Contains(out.String(), "--config") {
		t.Fatal("usage contract")
	}
	for _, args := range [][]string{{"fixture", "--config", "/path"}, {"fixture", "--json", "--json"}, {"--workspace", "relative"}, {"--bogus"}} {
		out.Reset()
		err.Reset()
		if code := c.Run(context.Background(), append([]string{"skills", "review-accepted-reference-reuse"}, args...)); code != ExitUsage || out.Len() != 0 || err.Len() == 0 {
			t.Fatal("malformed route", code)
		}
	}
}
