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
