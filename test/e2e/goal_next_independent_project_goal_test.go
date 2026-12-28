//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 二次工程目标在原项目真实提交上追加两个新的边界测试，不重置旧源码。
type nextGoalCaseB100 struct {
	goal, criterion, statement, check, reference, referenceBody, path, content string
}

var nextGoalCasesB100 = [2]nextGoalCaseB100{
	{goal: "B100 independent larger-input unit regression E", criterion: "large-unit", statement: "大幅正负整数和零的两倍行为保持正确", check: "double-test", reference: "double/double.go", referenceBody: doubleSource, path: "double/large_input_test.go", content: `package double

import "testing"

func TestLargeInputs(t *testing.T) {
    for _, v := range []struct{input,want int}{{100000,200000},{-100000,-200000},{0,0}} {
        if got := Double(v.input); got != v.want { t.Fatalf("Double(%d)=%d want %d",v.input,got,v.want) }
    }
}
`},
	{goal: "B100 independent cross-package boundary regression F", criterion: "large-composition", statement: "大幅正负输入的三包组合在完整工程检查中保持正确", check: "all-test", reference: "integration_test.go", referenceBody: goalIntegrationSource, path: "integration_boundary_test.go", content: `package integration

import (
    "testing"
    "example.test/two-round/double"
    "example.test/two-round/triple"
    "example.test/two-round/quad"
)

func TestLargeIntegratedInputs(t *testing.T) {
    for _, v := range []struct{input,sum,composed int}{{10000,90000,240000},{-10000,-90000,-240000},{0,0,0}} {
        if got:=double.Double(v.input)+triple.Triple(v.input)+quad.Quad(v.input);got!=v.sum { t.Fatalf("sum(%d)=%d want %d",v.input,got,v.sum) }
        if got:=quad.Quad(triple.Triple(double.Double(v.input)));got!=v.composed { t.Fatalf("composition(%d)=%d want %d",v.input,got,v.composed) }
    }
}
`},
}

// 新模型输运只允许同一隔离端点上的固定替身，实际新读取/补丁回执及独审读取必须精确。
func nextGoalProviderB100(t *testing.T, forbidden []string) (string, func() [4]int) {
	t.Helper()
	var mu sync.Mutex
	var calls [4]int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Model    string          `json:"model"`
			Messages []ports.Message `json:"messages"`
			Tools    []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		reject := func(why string) { t.Error(why); w.WriteHeader(http.StatusBadRequest) }
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "signal-model" || len(in.Messages) == 0 {
			reject("wrong new independent fixture HTTP")
			return
		}
		selected, review := -1, false
		for _, msg := range in.Messages {
			if msg.Role != "user" {
				continue
			}
			for _, old := range forbidden {
				if old == "" || strings.Contains(msg.Content, old) {
					reject("old Goal identity/authority reached new request")
					return
				}
			}
			if strings.Contains(msg.Content, "前次固定程序检查") {
				reject("unexpected rework in second Goal")
				return
			}
			if _, fragment, found := strings.Cut(msg.Content, "冻结验证上下文：\n"); found {
				review = true
				body, _, found := strings.Cut(fragment, "\n仅输出")
				var frozen struct {
					Criteria []struct {
						ID     string   `json:"id"`
						Checks []string `json:"checks"`
					} `json:"criteria"`
					Artifacts []struct {
						Path string `json:"path"`
					} `json:"artifacts"`
				}
				if !found || json.Unmarshal([]byte(body), &frozen) != nil || len(frozen.Criteria) != 1 {
					reject("missing new frozen Review")
					return
				}
				for i, spec := range nextGoalCasesB100 {
					if frozen.Criteria[0].ID == spec.criterion && reflect.DeepEqual(frozen.Criteria[0].Checks, []string{spec.check}) {
						selected = i
					}
				}
				if selected < 0 {
					reject("wrong new Review criterion")
					return
				}
				hasArtifact := false
				for _, a := range frozen.Artifacts {
					hasArtifact = hasArtifact || a.Path == nextGoalCasesB100[selected].path
				}
				if !hasArtifact {
					reject("new Review lacks exact patch path")
					return
				}
			} else {
				for i, spec := range nextGoalCasesB100 {
					if strings.Contains(msg.Content, spec.goal) {
						if selected >= 0 && selected != i {
							reject("mixed new Goal stages")
							return
						}
						selected = i
					}
				}
			}
		}
		if selected < 0 {
			reject("no exact new stage")
			return
		}
		if review {
			if len(in.Tools) != 3 {
				reject("new Review tool scope changed")
				return
			}
			for _, tool := range in.Tools {
				switch tool.Function.Name {
				case "read_file", "list_files", "search_text":
				default:
					reject("new Review not read-only")
					return
				}
			}
		}
		spec := nextGoalCasesB100[selected]
		key := 2 * selected
		if review {
			key++
		}
		mu.Lock()
		calls[key]++
		n := calls[key]
		mu.Unlock()
		last := in.Messages[len(in.Messages)-1]
		max := 3
		if review {
			max = 2
		}
		if n > max || (n == 1) == (last.Role == "tool") {
			reject("new physical request sequence exceeded")
			return
		}
		readOK := func(path, body string) bool {
			var result contract.ToolResult
			var data struct {
				Path, Content string
				TotalBytes    int64 `json:"total_bytes"`
				Offset        int64 `json:"offset"`
				Limit         int64 `json:"limit"`
			}
			return json.Unmarshal([]byte(last.Content), &result) == nil && result.OK && result.Code == "ok" && !result.Truncated && result.SHA256 == goalMemorySHA(body) && result.Bytes == int64(len(body)) && json.Unmarshal(result.Data, &data) == nil && data.Path == path && data.Content == body && data.Offset == 0 && data.TotalBytes == int64(len(body)) && data.Limit >= data.TotalBytes
		}
		tool, answer := "", ""
		var arg json.RawMessage
		switch {
		case n == 1:
			path := spec.reference
			if review {
				path = spec.path
			}
			tool = "read_file"
			arg = encode(map[string]string{"path": path})
		case review:
			if !readOK(spec.path, spec.content) {
				reject("new independent Review did not read complete created bytes")
				return
			}
			answer = `{"findings":[]}`
		case n == 2:
			if !readOK(spec.reference, spec.referenceBody) {
				reject("new Worker did not read actual prior source")
				return
			}
			tool = "apply_patch"
			arg = encode(map[string]string{"path": spec.path, "mode": "create", "expected_sha256": "absent", "content": spec.content})
		default:
			var result contract.ToolResult
			var patch struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Code != "ok" || result.Truncated || result.SHA256 != goalMemorySHA(spec.content) || result.Bytes != int64(len(spec.content)) || json.Unmarshal(result.Data, &patch) != nil || patch.Path != spec.path || patch.BeforeHash != "absent" || patch.AfterHash != result.SHA256 {
				reject("new Worker missing exact create result")
				return
			}
			answer = "Added independent boundary test."
		}
		learnSSE(w, fmt.Sprintf("nextgoal-%d", key), n, tool, arg, answer)
	}))
	t.Cleanup(s.Close)
	return s.URL, func() [4]int { mu.Lock(); defer mu.Unlock(); return calls }
}

func continueIndependentProjectGoalB100(t *testing.T, old *repairedTailFixtureB98, oldTail app.GoalRepairedTailGrantV1, oldParent app.TaskView, oldReceipt app.GoalAggregateAcceptanceReceiptV1, oldChildren []app.TaskView, oldRuns map[domain.RunID][]domain.Event, oldTailPath string, oldTailPin threePhysicalClaim) {
	t.Helper()
	q, g, f := old.q, old.q.g, old.q.g.f
	svc := app.Service{}
	oldHead := f.git(t, "rev-parse", "HEAD")
	workspaceInfo, err := os.Stat(f.workspace)
	if err != nil {
		t.Fatal(err)
	}
	stateInfo, err := os.Stat(f.state)
	if err != nil {
		t.Fatal(err)
	}
	pins := map[string]threePhysicalClaim{q.grantPath: q.grantPin, oldTailPath: oldTailPin}
	for p, pin := range q.pins {
		pins[p] = pin
	}
	for p, pin := range old.newPins {
		pins[p] = pin
	}
	if len(pins) != 5 || len(oldRuns) != 12 || len(oldChildren) != 4 {
		t.Fatal("incomplete old actual pins")
	}
	oldRead := []string{"task", "read-goal-aggregate-acceptance", string(oldParent.ID), "--result-revision", "2", "--expect-review-digest", oldReceipt.Review.Digest, "--expect-decision-digest", oldReceipt.DecisionDigest}
	checkOld := func(n int) {
		t.Helper()
		if got := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, 0, oldRead...)); !reflect.DeepEqual(got, oldReceipt) {
			t.Fatal("old receipt changed after independent new work")
		}
		if got := f.get(t, oldParent.ID); !reflect.DeepEqual(got.Task, oldParent.Task) {
			t.Fatal("old parent changed")
		}
		for _, row := range oldChildren {
			if got := f.get(t, row.ID); !reflect.DeepEqual(got.Task, row.Task) {
				t.Fatal("old child changed", row.ID)
			}
		}
		actual := g.journals(t, n)
		for id, events := range oldRuns {
			if !reflect.DeepEqual(actual[id], events) {
				t.Fatal("old Run changed", id)
			}
		}
		for p, pin := range pins {
			now := q.readPin(t, p)
			if !bytes.Equal(now.raw, pin.raw) || !os.SameFile(now.info, pin.info) {
				t.Fatal("old finite authority changed", p)
			}
		}
		wi, we := os.Stat(f.workspace)
		si, se := os.Stat(f.state)
		if we != nil || se != nil || !os.SameFile(wi, workspaceInfo) || !os.SameFile(si, stateInfo) {
			t.Fatal("physical scope changed")
		}
		q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	}
	checkOld(12)
	endpoint, counts := nextGoalProviderB100(t, []string{string(oldParent.ID), oldReceipt.Review.Digest, oldReceipt.DecisionDigest, q.grant.GrantDigest, oldTail.GrantDigest})
	originalConfig, err := os.ReadFile(f.config)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(originalConfig, []byte(g.scope.Config.Provider.BaseURL)) != 1 {
		t.Fatal("old isolated endpoint not exact")
	}
	newConfig := filepath.Join(filepath.Dir(f.config), "new-independent-b100.yaml")
	if err = os.WriteFile(newConfig, bytes.Replace(originalConfig, []byte(g.scope.Config.Provider.BaseURL), []byte(endpoint), 1), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(newConfig, config.Overrides{})
	if err != nil || cfg.Provider.BaseURL != endpoint || cfg.Fingerprint() == g.scope.Config.Fingerprint() || cfg.Policy.Exec != "ask" || cfg.Policy.Write != "ask" {
		t.Fatal("new independent config invalid", err)
	}
	nf := *f
	nf.config = newConfig
	ng := &goalContinuationFixture{f: &nf, scope: app.TaskScope{Workspace: f.workspace, StateDir: f.state, Config: cfg}}
	hash, err := app.WorkspaceHash(f.workspace, cfg)
	if err != nil || hash != oldReceipt.Review.WorkspaceHash {
		t.Fatal("new Goal not same project physical scope", err)
	}
	parentArgs := []string{"task", "create", "Second independently authorized project regression Goal"}
	for _, spec := range nextGoalCasesB100 {
		parentArgs = append(parentArgs, "--accept", spec.statement, "--check", spec.check, "--criterion-id", spec.criterion)
	}
	parent := twoRoundJSON[app.Task](t, nf.run(t, 0, parentArgs...))
	if parent.ID == oldParent.ID || parent.Revision != 1 || parent.State != task.Active {
		t.Fatal("new parent not independent")
	}
	var tasks [2]app.Task
	var plans [2]app.TaskPlan
	for i, spec := range nextGoalCasesB100 {
		tasks[i] = twoRoundJSON[app.Task](t, nf.run(t, 0, "task", "create", spec.goal, "--accept", spec.statement, "--check", spec.check, "--criterion-id", spec.criterion))
		id := tasks[i].ID
		plans[i] = twoRoundJSON[app.TaskPlan](t, nf.run(t, 0, "task", "plan", string(id), "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, nf.run(t, 0, "task", "save-plan", string(id), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", plans[i].Digest, "--max-model-requests", "5"))
		if id == parent.ID || id == oldParent.ID || tasks[i].Revision != 1 || tasks[i].State != task.Active || tasks[i].WorkflowBinding != nil || !reflect.DeepEqual(saved, plans[i].Definition) || saved.MaxModelRequests != 5 {
			t.Fatal("new plan identity")
		}
		for _, prior := range oldChildren {
			if id == prior.ID {
				t.Fatal("old child reused")
			}
		}
	}
	if tasks[0].ID == tasks[1].ID || counts() != ([4]int{}) {
		t.Fatal("new plans already dispatched")
	}
	build := func(id app.TaskID, rev string) []string {
		return []string{"task", "build-goal-sequence", string(id), "--task-revision", rev, "--handoff", "--item", nextGoalCasesB100[0].criterion + ":" + string(tasks[0].ID) + ":1:1", "--item", nextGoalCasesB100[1].criterion + ":" + string(tasks[1].ID) + ":1:1"}
	}
	if out := nf.run(t, cli.ExitFailed, build(oldParent.ID, "2")...); len(out) != 0 {
		t.Fatal("old completed parent reused")
	}
	raw := nf.run(t, 0, build(parent.ID, "1")...)
	h := twoRoundJSON[app.GoalHandoff](t, raw)
	seq := h.Checkpoint.SequenceDigest
	if h.Checkpoint.GoalTaskID != parent.ID || h.Checkpoint.Total != 2 || h.Checkpoint.AcceptedPrefix != 0 || seq == oldReceipt.Review.FinalHandoff.Checkpoint.SequenceDigest || h.Checkpoint.TaskID != tasks[0].ID {
		t.Fatal("new handoff incorrect")
	}
	file := filepath.Join(filepath.Dir(old.handoffFile), "b100-two-stage-handoff.json")
	if err = os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	ad := twoRoundJSON[app.GoalNextAdmission](t, nf.run(t, 0, "task", "review-goal-next", file))
	nf.run(t, 0, "task", "prepare-goal-next", file, "--task-id", string(tasks[0].ID), "--sequence-digest", seq, "--plan-digest", plans[0].Digest, "--config-fingerprint", ad.Admission.ConfigFingerprint)
	loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, nf.run(t, 0, "task", "resume-goal-handoff", file, "--locate-prepared"))
	nf.run(t, cli.ExitApproval, "task", "start-goal-next", string(tasks[0].ID), "--goal-handoff", file, "--sequence-digest", seq, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
	if counts() != ([4]int{2, 0, 0, 0}) {
		t.Fatal("new first exact Ask")
	}
	reviewRaw := nf.run(t, 0, "task", "review-goal-bounded-sequence", file, "--total-model-requests", "10")
	review := twoRoundJSON[app.GoalSequenceContinuationReviewV3](t, reviewRaw)
	direct, err := svc.ReviewGoalSequenceContinuationV3(t.Context(), ng.scope, raw, 10)
	if err != nil || !reflect.DeepEqual(direct, review) || review.Version != 3 || review.First.TaskID != tasks[0].ID || review.FirstMaxModelRequests != 5 || review.TotalMaxModelRequests != 10 || len(review.Tail) != 1 || review.Tail[0].TaskID != tasks[1].ID || review.Tail[0].Admission.Anchor.Digest != plans[1].Digest || review.Tail[0].Admission.MaxModelRequests != 5 || review.ScopeDigest != q.review.ScopeDigest || review.Digest == q.review.Digest {
		t.Fatal("new exact V3 review", err)
	}
	reviewPath := filepath.Join(filepath.Dir(file), "b100-v3-review.json")
	if err = os.WriteFile(reviewPath, reviewRaw, 0600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC()
	grantArgs := []string{"task", "grant-goal-bounded-sequence", reviewPath, "--expect-review-digest", review.Digest, "--accepted-at", at.Format(time.RFC3339Nano), "--expires-at", at.Add(15 * time.Minute).Format(time.RFC3339Nano), "--reason", "Separate explicit second engineering Goal, fixed E/F budgets"}
	newGrant := twoRoundJSON[app.GoalDeferredContinuationGrantV1](t, nf.run(t, 0, grantArgs...))
	if newGrant.GrantDigest == q.grant.GrantDigest || newGrant.GrantDigest == oldTail.GrantDigest || newGrant.ReviewDigest != review.Digest || newGrant.AcceptedAt != at || newGrant.ExpiresAt != at.Add(15*time.Minute) {
		t.Fatal("new grant not independent")
	}
	if out := nf.run(t, cli.ExitFailed, grantArgs...); len(out) != 0 {
		t.Fatal("new grant replay")
	}
	grantFiles, err := filepath.Glob(filepath.Join(f.state, "runtime-host-*", "goal-deferred-continuation-*-grant.v1"))
	if err != nil || len(grantFiles) != 2 {
		t.Fatal("second goal did not get its own original physical grant", grantFiles, err)
	}
	var newGrantPath string
	var newGrantPin threePhysicalClaim
	for _, path := range grantFiles {
		if path == q.grantPath {
			continue
		}
		newGrantPath, newGrantPin = path, q.readPin(t, path)
	}
	var physicalGrant struct {
		Version     int                                    `json:"version"`
		Decision    app.GoalDeferredContinuationDecisionV1 `json:"decision"`
		GrantDigest string                                 `json:"grant_digest"`
	}
	if newGrantPath == "" || json.Unmarshal(newGrantPin.raw, &physicalGrant) != nil || physicalGrant.Version != 3 || physicalGrant.GrantDigest != newGrant.GrantDigest || physicalGrant.Decision.ReviewDigest != review.Digest || physicalGrant.Decision.AcceptedAt != at || physicalGrant.Decision.ExpiresAt != newGrant.ExpiresAt {
		t.Fatal("second goal physical grant not exact", physicalGrant)
	}
	if out := nf.run(t, cli.ExitFailed, "task", "read-goal-bounded-sequence", reviewPath, "--expect-review-digest", review.Digest, "--expect-grant-digest", q.grant.GrantDigest); len(out) != 0 {
		t.Fatal("old Goal grant used to locate new Goal")
	}
	args := func(action string) []string {
		return []string{"task", action, reviewPath, "--expect-review-digest", review.Digest, "--expect-grant-digest", newGrant.GrantDigest}
	}
	var newClaimPath string
	var newClaimPin threePhysicalClaim
	observe := func(claimed bool) app.GoalSequenceContinuationObservationV3 {
		t.Helper()
		o := twoRoundJSON[app.GoalSequenceContinuationObservationV3](t, nf.run(t, 0, args("read-goal-bounded-sequence")...))
		d, e := svc.ReadGoalSequenceContinuationV3(t.Context(), ng.scope, review, newGrant.GrantDigest)
		want := "not_claimed_at_read"
		if claimed {
			want = "original_claim_recorded"
		}
		if e != nil || !reflect.DeepEqual(o, d) || o.GrantDigest != newGrant.GrantDigest || len(o.Stages) != 1 || o.Stages[0].Ordinal != 2 || o.Stages[0].CriterionID != nextGoalCasesB100[1].criterion || o.Stages[0].TaskID != tasks[1].ID || o.Stages[0].Status != want || claimed && !contract.ValidEvidenceDigest(o.Stages[0].StageDigest) || !claimed && o.Stages[0].StageDigest != "" {
			t.Fatal("new exact claim observation", o, e)
		}
		grantNow := q.readPin(t, newGrantPath)
		if !bytes.Equal(grantNow.raw, newGrantPin.raw) || !os.SameFile(grantNow.info, newGrantPin.info) {
			t.Fatal("new grant changed")
		}
		claimPaths := g.claims(t)
		wantCount := 3
		if claimed {
			wantCount++
		}
		if len(claimPaths) != wantCount {
			t.Fatal("new physical claim inventory", claimPaths)
		}
		for _, p := range claimPaths {
			if _, isOld := pins[p]; isOld {
				continue
			}
			if !claimed {
				t.Fatal("new claim physically published before E Task acceptance")
			}
			now := q.readPin(t, p)
			var physical struct {
				Version             int        `json:"version"`
				GrantDigest         string     `json:"grant_digest"`
				ReviewDigest        string     `json:"review_digest"`
				Ordinal             int        `json:"ordinal"`
				TaskID              app.TaskID `json:"task_id"`
				CriterionID         string     `json:"criterion_id"`
				StageDigest         string     `json:"stage_digest"`
				PreviousStageDigest string     `json:"previous_stage_digest"`
				Predecessor         struct {
					Source app.GoalSequenceSourceAnchorV2 `json:"source"`
					Runs   [3]struct {
						RunID     domain.RunID `json:"run_id"`
						Sequence  uint64       `json:"sequence"`
						EventHash string       `json:"event_hash"`
					} `json:"runs"`
				} `json:"predecessor"`
			}
			pred := nf.get(t, tasks[0].ID)
			if pred.State != task.Completed || pred.Completion == nil || pred.Workflow == nil || pred.Workflow.Verification == nil || json.Unmarshal(now.raw, &physical) != nil || physical.Version != 3 || physical.GrantDigest != newGrant.GrantDigest || physical.ReviewDigest != review.Digest || physical.Ordinal != 2 || physical.TaskID != tasks[1].ID || physical.CriterionID != o.Stages[0].CriterionID || physical.StageDigest != o.Stages[0].StageDigest || physical.PreviousStageDigest != "" || physical.Predecessor.Source.TaskID != pred.ID || physical.Predecessor.Runs[0].RunID != pred.Workflow.Verification.WorkerRunID || physical.Predecessor.Runs[1].RunID != pred.Workflow.Verification.ProgramRunID || physical.Predecessor.Runs[2].RunID != pred.Completion.RunID || physical.Predecessor.Runs[2].Sequence != pred.Completion.Sequence || physical.Predecessor.Runs[2].EventHash != pred.Completion.EventHash {
				t.Fatal("new claim not pinned to actual E proof", physical)
			}
			if newClaimPath != "" && (newClaimPath != p || !os.SameFile(now.info, newClaimPin.info) || !bytes.Equal(now.raw, newClaimPin.raw)) {
				t.Fatal("new claim changed")
			}
			newClaimPath, newClaimPin = p, now
		}
		if claimed && newClaimPath == "" {
			t.Fatal("new physical claim absent")
		}
		return o
	}
	observe(false)
	if counts() != ([4]int{2, 0, 0, 0}) {
		t.Fatal("new review/grant dispatched")
	}
	// Real separate CLI process with existing original watcher, no fake scheduler.
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	defer cancel()
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{tasks[0].ID: make(chan struct{})}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	w.cmd = nf.command(ctx, args("watch-goal-bounded-sequence")...)
	w.cmd.Stdout = &w.out
	w.cmd.Stderr = w.progress
	if err = w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { w.err = w.cmd.Wait(); close(w.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-w.done:
		case <-time.After(5 * time.Second):
			t.Error("new independent watcher did not exit")
		}
	})
	w.wait(t, tasks[0].ID)
	commit := func(spec nextGoalCaseB100) string {
		t.Helper()
		b, e := os.ReadFile(filepath.Join(f.workspace, spec.path))
		if e != nil || string(b) != spec.content || f.git(t, "status", "--porcelain") != "?? "+spec.path || f.git(t, "diff", "--cached", "--name-only") != "" {
			t.Fatal("new candidate not sole exact actual file", e)
		}
		f.git(t, "add", spec.path)
		f.git(t, "commit", "-qm", "Independent later goal "+spec.criterion)
		if f.git(t, "status", "--porcelain") != "" {
			t.Fatal("new Git candidate dirty")
		}
		return f.git(t, "rev-parse", "HEAD")
	}
	var rows [2]app.TaskView
	for i, spec := range nextGoalCasesB100 {
		if i == 1 {
			returned := w.final(t)
			pending := nf.get(t, tasks[i].ID)
			if !reflect.DeepEqual(returned, pending) || pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding.GoalSequenceDigest != seq || counts() != ([4]int{3, 2, 2, 0}) {
				t.Fatal("new F did not start exact after E")
			}
			observe(true)
		}
		ng.acceptWithCandidate(t, tasks[i].ID, raw, file, spec.criterion, i, threeFixedTargets, func() {
			if _, e := os.Lstat(filepath.Join(f.workspace, spec.path)); !os.IsNotExist(e) {
				t.Fatal("write before separate approval", e)
			}
		}, func() string { return commit(spec) }, func() {
			if i == 0 {
				time.Sleep(1100 * time.Millisecond)
				w.still(t)
				observe(false)
				if counts() != ([4]int{3, 2, 0, 0}) || !reflect.DeepEqual(nf.get(t, tasks[1].ID).Task, tasks[1]) {
					t.Fatal("new Workflow-only gate dispatched F")
				}
			}
			if nf.get(t, parent.ID).State != task.Active {
				t.Fatal("parent accepted before own decision")
			}
		})
		rows[i] = nf.get(t, tasks[i].ID)
	}
	if counts() != ([4]int{3, 2, 3, 2}) {
		t.Fatal("new physical model count", counts())
	}
	claimed := observe(true)
	if out := nf.run(t, cli.ExitFailed, args("watch-goal-bounded-sequence")...); len(out) != 0 {
		t.Fatal("new watcher replay")
	}
	if out := nf.run(t, cli.ExitFailed, "task", "complete", string(parent.ID), "--revision", "1", "--run", string(rows[1].Completion.RunID)); len(out) != 0 {
		t.Fatal("new child impersonated parent")
	}
	mark := ng.journals(t, 18)
	checkOld(18)
	newReviewRaw := nf.run(t, 0, "task", "review-goal-aggregate-acceptance", file, "--integration-task", string(tasks[1].ID))
	ar := twoRoundJSON[app.GoalAggregateAcceptanceReviewV1](t, newReviewRaw)
	actual, err := svc.ReviewGoalAggregateAcceptanceV1(t.Context(), ng.scope, raw, nil, tasks[1].ID)
	if err != nil || !reflect.DeepEqual(actual, ar) || ar.ParentTaskID != parent.ID || ar.FinalHandoff.Checkpoint.AcceptedPrefix != 2 || len(ar.Children) != 2 || len(ar.PriorLineages) != 0 || len(ar.IntegrationProgramProof.Checks) != 4 || ar.CurrentWorkspaceObservation == oldReceipt.Review.CurrentWorkspaceObservation {
		t.Fatal("new independent aggregate review", err, ar)
	}
	for i, c := range ar.Children {
		r := rows[i]
		if c.Pin.TaskID != r.ID || c.Pin.TaskRevision != r.Revision || c.Pin.CriterionID != nextGoalCasesB100[i].criterion || c.SequenceDigest != seq || c.Review.RunID != r.Completion.RunID {
			t.Fatal("new child evidence mismatch", c)
		}
		for _, a := range []app.GoalAggregateRunAnchorV1{c.Worker, c.Program, c.Review} {
			events := mark[a.RunID]
			if _, old := oldRuns[a.RunID]; old || len(events) == 0 || events[0].EventHash != a.CreationEventHash || events[len(events)-1].EventHash != a.Terminal.EventHash {
				t.Fatal("new original independent Run identity mismatch", a)
			}
		}
	}
	last := ar.IntegrationProgramProof.Checks[3]
	ev := mark[ar.IntegrationProgramProof.RunID]
	var op struct {
		ToolName string              `json:"tool_name"`
		Result   contract.ToolResult `json:"result"`
	}
	var result struct {
		ExitCode     int    `json:"exit_code"`
		Stdout       string `json:"stdout"`
		OutputCapped bool   `json:"output_capped"`
	}
	if last.CheckID != "all-test" || last.Succeeded.Sequence == 0 || last.Succeeded.Sequence > uint64(len(ev)) || ev[last.Succeeded.Sequence-1].EventHash != last.Succeeded.EventHash || json.Unmarshal(ev[last.Succeeded.Sequence-1].Payload, &op) != nil || op.ToolName != "exec_command" || !op.Result.OK || op.Result.Truncated || json.Unmarshal(op.Result.Data, &result) != nil || result.ExitCode != 0 || result.OutputCapped {
		t.Fatal("new F all actual Program result missing")
	}
	for _, pkg := range []string{"example.test/two-round", "example.test/two-round/double", "example.test/two-round/triple", "example.test/two-round/quad"} {
		found := false
		for _, line := range strings.Split(result.Stdout, "\n") {
			v := strings.Fields(line)
			found = found || len(v) >= 2 && v[0] == "ok" && v[1] == pkg
		}
		if !found {
			t.Fatal("new Program missing package", pkg)
		}
	}
	arFile := filepath.Join(filepath.Dir(file), "b100-aggregate-review.json")
	if err = os.WriteFile(arFile, newReviewRaw, 0600); err != nil {
		t.Fatal(err)
	}
	confirm := []string{"task", "confirm-goal-aggregate-acceptance", arFile, "--expect-review-digest", ar.Digest, "--accepted-at", time.Now().UTC().Format(time.RFC3339Nano), "--reason", "Separate explicit human acceptance of subsequent new project Goal"}
	if out := nf.run(t, cli.ExitUsage, confirm...); len(out) != 0 {
		t.Fatal("no new parent consent")
	}
	accepted := twoRoundJSON[app.TaskView](t, nf.run(t, 0, append(confirm, "--allow-complete")...))
	if accepted.ID != parent.ID || accepted.State != task.Completed || accepted.SchemaVersion != 8 || accepted.Revision != 2 || accepted.Completion != nil || accepted.WorkflowBinding != nil || accepted.GoalAggregateAcceptance == nil {
		t.Fatal("new parent not independently accepted")
	}
	read := []string{"task", "read-goal-aggregate-acceptance", string(parent.ID), "--result-revision", "2", "--expect-review-digest", ar.Digest, "--expect-decision-digest", accepted.GoalAggregateAcceptance.DecisionDigest}
	second := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, nf.run(t, 0, read...))
	cold, err := svc.ReadGoalAggregateAcceptanceV1(t.Context(), ng.scope, parent.ID, 2, ar.Digest, accepted.GoalAggregateAcceptance.DecisionDigest)
	if err != nil || !reflect.DeepEqual(cold, second) || !reflect.DeepEqual(second.Review, ar) || second.DecisionDigest == oldReceipt.DecisionDigest {
		t.Fatal("new cold parent decision mismatch", err)
	}
	if out := nf.run(t, cli.ExitFailed, append(confirm, "--allow-complete")...); len(out) != 0 {
		t.Fatal("new parent replay")
	}
	if out := f.run(t, cli.ExitFailed, old.withGrant("watch-goal-repaired-tail", oldTail.GrantDigest)...); len(out) != 0 {
		t.Fatal("old replacement replay")
	}
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("old expired grant replay")
	}
	checkOld(18)
	priorCold, err := svc.ReadGoalAggregateAcceptanceV1(t.Context(), ng.scope, oldParent.ID, 2, oldReceipt.Review.Digest, oldReceipt.DecisionDigest)
	if err != nil || !reflect.DeepEqual(priorCold, oldReceipt) || !reflect.DeepEqual(twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, nf.run(t, 0, oldRead...)), oldReceipt) {
		t.Fatal("new current config obstructed historical parent read", err)
	}
	newHead := f.git(t, "rev-parse", "HEAD")
	if newHead == oldHead || f.git(t, "rev-parse", "HEAD~2") != oldHead || f.git(t, "diff", "--name-only", oldHead, newHead) != "double/large_input_test.go\nintegration_boundary_test.go" || f.git(t, "status", "--porcelain") != "" || !reflect.DeepEqual(mark, ng.journals(t, 18)) || counts() != ([4]int{3, 2, 3, 2}) || !reflect.DeepEqual(claimed, observe(true)) {
		t.Fatal("new candidate/history or dispatch changed unexpectedly")
	}
	cfgNow, e := os.ReadFile(f.config)
	if e != nil || !bytes.Equal(cfgNow, originalConfig) {
		t.Fatal("old config rewritten")
	}
	checkCompletedGoalFollowupDraftB101(t, nf, ng, accepted, second, file, oldReceipt, mark, counts, func() { checkOld(18); observe(true) })
	t.Log("B100 actual new independently scoped E/F Goal in same physical project/state; two real new Git candidates, existing two-row V3 original grant/watch only after E Task acceptance, 10 new physical substitutes, eight actual Go checks, ten asks, six new original Runs and independent second parent schema8/rev2; prior accepted parent receipt/four child rows/12 Journals/two grants/three claims and 20 original physical unchanged despite subsequent actual project commits; no parent fake Run or real model")
}
