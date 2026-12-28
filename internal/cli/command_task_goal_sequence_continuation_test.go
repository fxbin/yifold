package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalSequenceCLIExactFlagsV2(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(root, "review.json")
	sha := "sha256:" + strings.Repeat("a", 64)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	scope := []string{"--workspace", root, "--state-dir", root, "--json"}
	add := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	replace := func(a []string, k, v string) []string {
		b := append([]string{}, a...)
		for i := range b {
			if b[i] == k {
				b[i+1] = v
				return b
			}
		}
		t.Fatal("fixture flag missing", k)
		return nil
	}
	review := add([]string{file, "--b-max-model-requests", "5", "--c-max-model-requests", "5", "--total-model-requests", "15"}, scope...)
	base := add([]string{file, "--expect-review-digest", sha}, scope...)
	grant := add(base, "--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15*time.Minute).Format(time.RFC3339Nano), "--reason", "明确原三阶段")
	grantDigest := add(base, "--expect-grant-digest", sha)
	for _, c := range []struct {
		action string
		args   []string
	}{{goalSequenceReviewActionV2, review}, {goalSequenceGrantActionV2, grant}, {goalSequenceWatchActionV2, grantDigest}, {goalSequenceReadActionV2, grant}, {goalSequenceReadActionV2, grantDigest}, {goalSequencePlanRepairActionV1, grantDigest}} {
		p, ok := parseGoalSequenceCLIArgsV2(c.action, c.args)
		if !ok || p.file != file || p.workspace != root || p.state != root || !p.json {
			t.Fatal("valid strict scope rejected", c.action)
		}
		if c.action == goalSequenceReviewActionV2 && (p.b != 5 || p.c != 5 || p.total != 15) {
			t.Fatal("wrong budget")
		}
	}
	for _, c := range []struct {
		name, action string
		args         []string
	}{
		{"duplicate cap", goalSequenceReviewActionV2, add(review, "--b-max-model-requests", "5")},
		{"zero tail", goalSequenceReviewActionV2, replace(review, "--c-max-model-requests", "0")},
		{"same aggregate as tail", goalSequenceReviewActionV2, replace(review, "--total-model-requests", "10")},
		{"noncanonical", goalSequenceReviewActionV2, replace(review, "--c-max-model-requests", "05")},
		{"overflow", goalSequenceReviewActionV2, replace(review, "--total-model-requests", "9007199254740992")},
		{"relative scope", goalSequenceReviewActionV2, replace(review, "--workspace", ".")},
		{"relative file", goalSequenceReviewActionV2, append([]string{"review.json"}, review[1:]...)},
		{"extra candidate", goalSequenceReviewActionV2, add(review, "--next-task", "task_any")},
		{"duplicate JSON", goalSequenceWatchActionV2, add(grantDigest, "--json")},
		{"repair no grant", goalSequencePlanRepairActionV1, base},
		{"repair decision", goalSequencePlanRepairActionV1, grant},
		{"repair renew", goalSequencePlanRepairActionV1, add(grantDigest, "--expires-at", at.Add(15*time.Minute).Format(time.RFC3339Nano))},
		{"repair extra candidate", goalSequencePlanRepairActionV1, add(grantDigest, "--next-task", "task_other")},
		{"repair duplicate grant", goalSequencePlanRepairActionV1, add(grantDigest, "--expect-grant-digest", sha)},
		{"repair changed cap", goalSequencePlanRepairActionV1, add(grantDigest, "--max-model-requests", "6")},
		{"watch no grant", goalSequenceWatchActionV2, base},
		{"watch duration override", goalSequenceWatchActionV2, add(grantDigest, "--duration", "60")},
		{"watch changed cap", goalSequenceWatchActionV2, add(grantDigest, "--c-max-model-requests", "6")},
		{"watch duplicate grant", goalSequenceWatchActionV2, add(grantDigest, "--expect-grant-digest", sha)},
		{"grant no decision", goalSequenceGrantActionV2, base},
		{"grant longer", goalSequenceGrantActionV2, replace(grant, "--expires-at", at.Add(16*time.Minute).Format(time.RFC3339Nano))},
		{"read both", goalSequenceReadActionV2, add(grant, "--expect-grant-digest", sha)},
		{"read neither", goalSequenceReadActionV2, base},
		{"read relative config", goalSequenceReadActionV2, add(grantDigest, "--config", "relative.yaml")},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, ok := parseGoalSequenceCLIArgsV2(c.action, c.args); ok {
				t.Fatal("invalid flags accepted")
			}
		})
	}
}
func TestGoalSequenceCLIReviewFileStrictV2(t *testing.T) {
	r := app.GoalSequenceContinuationReviewV2{Version: 2, ReviewOnly: true, ScopeDigest: "sha256:" + strings.Repeat("a", 64)}
	var e error
	r.Digest, e = canonicaljson.Fingerprint("yifold.goal-sequence-continuation.review.v2", r)
	if e != nil {
		t.Fatal(e)
	}
	raw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, ok := decodeGoalSequenceReviewV2(raw, r.Digest); !ok {
		t.Fatal("canonical review DTO rejected")
	}
	for n, b := range map[string][]byte{
		"duplicate":        bytes.Replace(raw, []byte(`"version":2`), []byte(`"version":2,"version":2`), 1),
		"nested duplicate": bytes.Replace(raw, []byte(`"original":{"version":0`), []byte(`"original":{"version":0,"version":0`), 1),
		"case alias":       bytes.Replace(raw, []byte(`"version":2`), []byte(`"Version":2`), 1),
		"missing":          bytes.Replace(raw, []byte(`"version":2,`), nil, 1),
		"tampered":         bytes.Replace(raw, []byte(r.ScopeDigest), []byte("sha256:"+strings.Repeat("b", 64)), 1),
		"unknown":          append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"extra":true}`)...),
		"trailing":         append(append([]byte{}, raw...), []byte("{}")...),
		"oversize":         make([]byte, goalDeferredReviewMaxBytes+1),
	} {
		t.Run(n, func(t *testing.T) {
			if bytes.Equal(b, raw) {
				t.Fatal("fixture unchanged")
			}
			if _, ok := decodeGoalSequenceReviewV2(b, r.Digest); ok {
				t.Fatal("ambiguous review accepted")
			}
		})
	}
	if _, ok := decodeGoalSequenceReviewV2(raw, r.ScopeDigest); ok {
		t.Fatal("wrong expected digest")
	}
}
func TestGoalSequenceCLINoFalseClaimOrInvalidDispatchV2(t *testing.T) {
	r := app.GoalSequenceContinuationReviewV2{Digest: "review", Tail: [2]app.GoalSequenceTailItemV2{{TaskID: "task_b", CriterionID: "b"}, {TaskID: "task_c", CriterionID: "c"}}}
	o := app.GoalSequenceContinuationObservationV2{Status: "claims_recorded", ReviewDigest: "review", GrantDigest: "grant", ExpiresAt: time.Now(),
		Stages: [2]app.GoalSequenceStageObservationV2{{Ordinal: 2, TaskID: "task_b", CriterionID: "b", Status: "original_claim_recorded", StageDigest: "sha256:" + strings.Repeat("a", 64)}, {Ordinal: 3, TaskID: "task_c", CriterionID: "c", Status: "not_claimed_at_read"}}}
	if !validGoalSequenceObservationV2(r, "grant", o) {
		t.Fatal("exact B claim observation lost")
	}
	bad := o
	bad.Stages[0].Status = "not_claimed_at_read"
	bad.Stages[0].StageDigest = ""
	bad.Stages[1].Status = "original_claim_recorded"
	bad.Stages[1].StageDigest = "sha256:" + strings.Repeat("b", 64)
	if validGoalSequenceObservationV2(r, "grant", bad) {
		t.Fatal("skips missing B claim")
	}
	bad = o
	bad.Stages[0].TaskID = "other"
	if validGoalSequenceObservationV2(r, "grant", bad) {
		t.Fatal("different original B")
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	t.Setenv("HOME", root)
	file := filepath.Join(root, "bad.json")
	if e = os.WriteFile(file, []byte(`{"private":"SYNTHETIC_PRIVATE"}`), 0600); e != nil {
		t.Fatal(e)
	}
	state := filepath.Join(root, "state")
	if e = os.Mkdir(state, 0700); e != nil {
		t.Fatal(e)
	}
	sha := "sha256:" + strings.Repeat("a", 64)
	var out, stderr bytes.Buffer
	constructs := 0
	cmd := Command{Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) { constructs++; return nil, errors.New("unexpected model") }}, Stdout: &out, Stderr: &stderr}
	code := cmd.Run(context.Background(), []string{"task", goalSequenceWatchActionV2, file, "--expect-review-digest", sha, "--expect-grant-digest", sha, "--workspace", root, "--state-dir", state, "--json"})
	if code != ExitUsage || out.Len() != 0 || constructs != 0 || strings.Contains(stderr.String(), "SYNTHETIC_PRIVATE") {
		t.Fatal("invalid watch leaked or dispatched", code)
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("invalid watch wrote state", e)
	}
}
