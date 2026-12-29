//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/domain"
)

// 一个新的原审阅独占领取，保留 fixture 中旧成功候选作隔离对照。
func taskCoordinatorFailureFixtureB106(t *testing.T) (TaskScope, *taskCoordinatorSendRootV1, TaskBuilderCoordinatorCandidateV1) {
	t.Helper()
	scope, _, candidate := taskCoordinatorSaveFixtureV1(t)
	s, _, err := taskCoordinatorScopeV1(scope)
	if err != nil {
		t.Fatal(err)
	}
	candidate.Source.AttemptID = domain.NewAttemptID()
	candidate.Source.ReviewDigest, err = taskCoordinatorReviewDigestV1(candidate.Source)
	if err != nil {
		t.Fatal(err)
	}
	candidate.CandidateDigest, err = taskCoordinatorCandidateDigestV1(candidate)
	if err != nil {
		t.Fatal(err)
	}
	h, err := openTaskCoordinatorSendRootV1(s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if e := h.close(); e != nil {
			t.Error(e)
		}
	})
	if err = h.consume(t.Context(), candidate.Source); err != nil {
		t.Fatal(err)
	}
	return scope, h, candidate
}

func taskCoordinatorFailureObservationB106() TaskBuilderCoordinatorFailureObservationV1 {
	return TaskBuilderCoordinatorFailureObservationV1{Stage: "stream", Reason: "transport", StreamEntered: true}
}

func TestTaskBuilderCoordinatorFailureStorageB106ColdExact(t *testing.T) {
	scope, h, c := taskCoordinatorFailureFixtureB106(t)
	v := c.Source
	ctx := t.Context()
	obs := taskCoordinatorFailureObservationB106()
	name := taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorFailureSuffixV1)
	dir := filepath.Join(scope.StateDir, modelSendsDir)
	before, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := readTaskBuilderCoordinatorFailureV1(ctx, h, v); err != nil || got != nil {
		t.Fatal("legacy absent observation promoted", got, err)
	}
	after, err := os.ReadDir(dir)
	if err != nil || len(after) != len(before) {
		t.Fatal("cold read created files", after, err)
	}
	stale := v
	stale.ReviewDigest = taskCoordinatorSHA256V1([]byte("wrong original"))
	if err = h.recordFailure(ctx, stale, obs); err == nil {
		t.Fatal("stale digest wrote observation")
	}
	if _, err = h.sends.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("stale observation exists", err)
	}
	if err = h.recordFailure(ctx, v, obs); err != nil {
		t.Fatal(err)
	}
	raw, info, err := taskCoordinatorReadRecordV1(h.sends, name)
	if err != nil {
		t.Fatal(err)
	}
	want, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: taskCoordinatorClaimOfV1(v), Observation: obs})
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatal("not exact observed data", err)
	}
	if err = h.recordFailure(ctx, v, obs); err == nil {
		t.Fatal("duplicate observation published")
	}
	now, nowInfo, err := taskCoordinatorReadRecordV1(h.sends, name)
	if err != nil || !bytes.Equal(raw, now) || !os.SameFile(info, nowInfo) {
		t.Fatal("replaced original observation", err)
	}
	s, _, err := taskCoordinatorScopeV1(scope)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := openTaskCoordinatorSendRootModeV1(s, false)
	if err != nil {
		t.Fatal(err)
	}
	defer cold.close()
	got, err := readTaskBuilderCoordinatorFailureV1(ctx, cold, v)
	if err != nil || got == nil || !reflect.DeepEqual(*got, obs) {
		t.Fatal(got, err)
	}
	if got, err := readTaskBuilderCoordinatorFailureV1(ctx, cold, stale); err == nil || got != nil {
		t.Fatal("incorrect original received observation", got, err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := readTaskBuilderCoordinatorFailureV1(cancelled, cold, v); err == nil || got != nil {
		t.Fatal("cancelled cold returned fact", got, err)
	}
	if _, err = h.sends.Lstat(taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorResultSuffixV1)); !os.IsNotExist(err) {
		t.Fatal("failure published candidate", err)
	}
	after, err = os.ReadDir(dir)
	if err != nil || len(after) != len(before)+1 {
		t.Fatal("not exactly one observation", len(before), len(after), err)
	}
	now, nowInfo, err = taskCoordinatorReadRecordV1(h.sends, name)
	if err != nil || !bytes.Equal(raw, now) || !os.SameFile(info, nowInfo) || !info.ModTime().Equal(nowInfo.ModTime()) {
		t.Fatal("cold changed observation", err)
	}
}

func TestTaskBuilderCoordinatorFailureStorageB106FailClosed(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(*testing.T, TaskScope, *taskCoordinatorSendRootV1, TaskBuilderCoordinatorCandidateV1)
	}{
		{"invalid_observation", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			obs := taskCoordinatorFailureObservationB106()
			obs.Reason = "raw unexpected value"
			if err := h.recordFailure(t.Context(), c.Source, obs); err == nil {
				t.Fatal("raw observation accepted")
			}
			if _, err := h.sends.Lstat(taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorFailureSuffixV1)); !os.IsNotExist(err) {
				t.Fatal("invalid observation written", err)
			}
		}},
		{"candidate_collision", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			if err := h.record(t.Context(), c); err != nil {
				t.Fatal(err)
			}
		}},
		{"candidate_case_alias", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			name := strings.ToUpper(taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorResultSuffixV1))
			if err := os.WriteFile(filepath.Join(scope.StateDir, modelSendsDir, name), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"observation_case_alias", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			name := strings.ToUpper(taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorFailureSuffixV1))
			if err := os.WriteFile(filepath.Join(scope.StateDir, modelSendsDir, name), []byte("synthetic"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"observation_symlink", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			outside := filepath.Join(t.TempDir(), "sentinel")
			if err := os.WriteFile(outside, []byte("untouched"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(scope.StateDir, modelSendsDir, taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorFailureSuffixV1))); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				raw, e := os.ReadFile(outside)
				if e != nil || string(raw) != "untouched" {
					t.Error("outside changed", e)
				}
			})
		}},
		{"observation_hardlink", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			if err := h.recordFailure(t.Context(), c.Source, taskCoordinatorFailureObservationB106()); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(filepath.Join(scope.StateDir, modelSendsDir, taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorFailureSuffixV1)), filepath.Join(t.TempDir(), "another")); err != nil {
				t.Fatal(err)
			}
		}},
		{"malformed_unknown_field", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			raw, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: taskCoordinatorClaimOfV1(c.Source), Observation: taskCoordinatorFailureObservationB106()})
			if err != nil {
				t.Fatal(err)
			}
			var body map[string]json.RawMessage
			if err = json.Unmarshal(raw, &body); err != nil {
				t.Fatal(err)
			}
			body["unknown"] = json.RawMessage("true")
			raw, err = canonicaljson.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
			if err = writeResidentReceipt(h.sends, taskCoordinatorRecordNameV1(c.Source.AttemptID, taskCoordinatorFailureSuffixV1), raw); err != nil {
				t.Fatal(err)
			}
		}},
		{"root_replaced", func(t *testing.T, scope TaskScope, h *taskCoordinatorSendRootV1, c TaskBuilderCoordinatorCandidateV1) {
			dir := filepath.Join(scope.StateDir, modelSendsDir)
			if err := os.Rename(dir, dir+"-original"); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, h, c := taskCoordinatorFailureFixtureB106(t)
			tc.arrange(t, scope, h, c)
			if tc.name == "invalid_observation" {
				return
			}
			ctx := t.Context()
			if err := h.recordFailure(ctx, c.Source, taskCoordinatorFailureObservationB106()); err == nil {
				t.Fatal("ambiguous original authorized observation")
			}
			if got, err := readTaskBuilderCoordinatorFailureV1(ctx, h, c.Source); err == nil || got != nil {
				t.Fatal("ambiguous original returned fact", got, err)
			}
		})
	}
}

func TestTaskBuilderCoordinatorFailureStorageB108HistoricalOutput(t *testing.T) {
	for _, tc := range []struct {
		name                          string
		requested, actual, completion int
		valid                         bool
	}{
		{"legacy_small", 0, 512, 512, true},
		{"legacy_at_limit", 0, 4000, 4000, true},
		{"explicit_4000", 4000, 4000, 4000, true},
		{"explicit_16384", 16384, 16384, 16384, true},
		{"legacy_over", 0, 4001, 4000, false},
		{"negative_marker", -1, 4000, 10, false},
		{"under_marker", 3999, 3999, 10, false},
		{"over_marker", 16385, 16385, 10, false},
		{"downgraded_actual", 16384, 4000, 10, false},
		{"inflated_actual", 4000, 16384, 10, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope, h, c := taskCoordinatorFailureFixtureB106(t)
			// 单独构造一个完全匹配的合成历史 claim；不通过新预审和发送。
			v := c.Source
			v.AttemptID = domain.NewAttemptID()
			v.RequestedMaxOutputTokens = tc.requested
			v.Budget.MaxOutputTokens = tc.actual
			var err error
			v.ReviewDigest, err = taskCoordinatorReviewDigestV1(v)
			if err != nil {
				t.Fatal(err)
			}
			if err = h.consume(t.Context(), v); err != nil {
				t.Fatal(err)
			}
			obs := TaskBuilderCoordinatorFailureObservationV1{
				Stage: "stream", Reason: "stop_length", StreamEntered: true, DoneObserved: true,
				UsageObserved: true, TextBytes: 0, StopReason: "length",
				Usage: &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: tc.completion, TotalTokens: 1 + tc.completion},
			}
			name := taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorFailureSuffixV1)
			if _, err := taskCoordinatorFailureClaimV1(t.Context(), h, v); (err == nil) != tc.valid {
				t.Fatal("historical cap gate mismatch for exact resealed claim", err)
			}
			err = h.recordFailure(t.Context(), v, obs)
			if (err == nil) != tc.valid {
				t.Fatal("historical publication mismatch", err)
			}
			if !tc.valid {
				if _, err = h.sends.Lstat(name); !os.IsNotExist(err) {
					t.Fatal("invalid review wrote observation", err)
				}
				// 模拟已有原始规范但非法的历史回执，冷读必须再次拒绝。
				fixture, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: taskCoordinatorClaimOfV1(v), Observation: obs})
				if err != nil {
					t.Fatal(err)
				}
				if err = writeResidentReceipt(h.sends, name, fixture); err != nil {
					t.Fatal(err)
				}
			}
			raw, info, err := taskCoordinatorReadRecordV1(h.sends, name)
			if err != nil {
				t.Fatal(err)
			}
			s, _, err := taskCoordinatorScopeV1(scope)
			if err != nil {
				t.Fatal(err)
			}
			cold, err := openTaskCoordinatorSendRootModeV1(s, false)
			if err != nil {
				t.Fatal(err)
			}
			defer cold.close()
			got, err := readTaskBuilderCoordinatorFailureV1(t.Context(), cold, v)
			if tc.valid && (err != nil || got == nil || !reflect.DeepEqual(*got, obs)) || !tc.valid && (err == nil || got != nil) {
				t.Fatal("cold historical proof mismatch", got, err)
			}
			after, afterInfo, err := taskCoordinatorReadRecordV1(h.sends, name)
			if err != nil || !bytes.Equal(raw, after) || !os.SameFile(info, afterInfo) || !info.ModTime().Equal(afterInfo.ModTime()) {
				t.Fatal("cold changed original receipt", err)
			}
			if tc.requested == 0 && tc.valid {
				legacy, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: taskCoordinatorClaimOfV1(v), Observation: obs})
				if err != nil || !bytes.Equal(raw, legacy) || bytes.Contains(raw, []byte("requested_max_output_tokens")) {
					t.Fatal("legacy receipt shape changed", err)
				}
			}
			if tc.valid {
				bad := v
				bad.RequestedMaxOutputTokens = 4000
				if bad.RequestedMaxOutputTokens == v.RequestedMaxOutputTokens {
					bad.RequestedMaxOutputTokens = 0
				}
				bad.ReviewDigest, err = taskCoordinatorReviewDigestV1(bad)
				if err != nil {
					t.Fatal(err)
				}
				if got, err = readTaskBuilderCoordinatorFailureV1(t.Context(), cold, bad); err == nil || got != nil {
					t.Fatal("rewritten marker attributed to old claim", got, err)
				}
			}
		})
	}
}

func TestTaskBuilderCoordinatorFailureStorageB108UsageOverCap(t *testing.T) {
	_, h, c := taskCoordinatorFailureFixtureB106(t)
	v := c.Source
	v.AttemptID = domain.NewAttemptID()
	v.RequestedMaxOutputTokens = 16384
	v.Budget.MaxOutputTokens = 16384
	var err error
	v.ReviewDigest, err = taskCoordinatorReviewDigestV1(v)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.consume(t.Context(), v); err != nil {
		t.Fatal(err)
	}
	obs := TaskBuilderCoordinatorFailureObservationV1{
		Stage: "stream", Reason: "stop_length", StreamEntered: true, DoneObserved: true, UsageObserved: true, StopReason: "length",
		Usage: &TaskBuilderCoordinatorUsageObservationV1{PromptTokens: 1, CompletionTokens: 16385, TotalTokens: 16386},
	}
	if err = h.recordFailure(t.Context(), v, obs); err == nil {
		t.Fatal("provider usage above exact replayed cap accepted")
	}
	name := taskCoordinatorRecordNameV1(v.AttemptID, taskCoordinatorFailureSuffixV1)
	if _, err = h.sends.Lstat(name); !os.IsNotExist(err) {
		t.Fatal("overcap published observation", err)
	}
	raw, err := canonicaljson.Marshal(taskCoordinatorFailureReceiptV1{Claim: taskCoordinatorClaimOfV1(v), Observation: obs})
	if err != nil {
		t.Fatal(err)
	}
	if err = writeResidentReceipt(h.sends, name, raw); err != nil {
		t.Fatal(err)
	}
	if got, err := readTaskBuilderCoordinatorFailureV1(t.Context(), h, v); err == nil || got != nil {
		t.Fatal("cold trusted overcap provider usage", got, err)
	}
}
