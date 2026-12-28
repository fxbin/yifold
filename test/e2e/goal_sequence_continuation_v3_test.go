//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// JSON boundary mirrors proposed V3 without requiring new App symbols in the
// actual old-baseline compile. Final production tests also compare direct App.
type boundedGoalReviewWireV3 struct {
	Version               int                            `json:"version"`
	ReviewOnly            bool                           `json:"review_only"`
	ScopeDigest           string                         `json:"scope_digest"`
	Original              app.GoalHandoff                `json:"original"`
	GoalDigest            string                         `json:"goal_digest"`
	First                 app.GoalSequenceSourceAnchorV2 `json:"first"`
	FirstChildCriterionID string                         `json:"first_child_criterion_id"`
	FirstMaxModelRequests uint64                         `json:"first_max_model_requests"`
	Tail                  []app.GoalSequenceTailItemV2   `json:"tail"`
	TotalMaxModelRequests uint64                         `json:"total_max_model_requests"`
	Digest                string                         `json:"digest"`
}
type boundedGoalObservationWireV3 struct {
	Status       string                               `json:"status"`
	ReviewDigest string                               `json:"review_digest"`
	GrantDigest  string                               `json:"grant_digest"`
	ExpiresAt    time.Time                            `json:"expires_at"`
	Stages       []app.GoalSequenceStageObservationV2 `json:"stages"`
}
type boundedGoalFixtureV3 struct {
	g                        *goalContinuationFixture
	tasks                    [4]app.Task
	plans                    [4]app.TaskPlan
	criteria                 [4]string
	originalFile, reviewFile string
	review                   boundedGoalReviewWireV3
	decision                 app.GoalDeferredContinuationDecisionV1
	grant                    app.GoalDeferredContinuationGrantV1
	grantPath                string
	grantPin                 threePhysicalClaim
	pins                     map[string]threePhysicalClaim
}

func newBoundedGoalFourFixtureV3(t *testing.T, fault ...*boundedMiddleFaultV3) *boundedGoalFixtureV3 {
	t.Helper()
	g := newGoalRefactorScope(t, true, true)
	if len(fault) > 0 {
		if len(fault) != 1 || fault[0] == nil {
			t.Fatal("bad test-only middle fault")
		}
		fault[0].install(t, g)
	}
	q := &boundedGoalFixtureV3{g: g, criteria: [4]string{"double", "triple", "quad", "integration"}, pins: map[string]threePhysicalClaim{}}
	f := g.f
	statements := [4]string{"Double 重构为乘法后对正数、零、负数准确返回两倍", "Triple 重构为乘法后对正数、零、负数准确返回三倍", "Quad 重构为乘法后对正数、零、负数准确返回四倍", "三个包共同通过完整工程独立检查"}
	names := [4]string{"将 Double 原等价加法实现重构为乘法", "将 Triple 原等价加法实现重构为乘法", "将 Quad 原等价加法实现重构为乘法", goalIntegrationTask}
	checks := [4]string{"double-test", "triple-test", "quad-test", "all-test"}
	args := []string{"task", "create", "四项原始有序工程目标"}
	for i := range q.criteria {
		args = append(args, "--accept", statements[i], "--check", checks[i], "--criterion-id", q.criteria[i])
	}
	g.goal = twoRoundJSON[app.Task](t, f.run(t, 0, args...))
	for i := range q.tasks {
		q.tasks[i] = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", names[i], "--accept", statements[i], "--check", checks[i], "--criterion-id", q.criteria[i]))
		id := q.tasks[i].ID
		q.plans[i] = twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(id), "--expected-revision", "0", "--max-model-requests", "5"))
		saved := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(id), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", q.plans[i].Digest, "--max-model-requests", "5"))
		if q.tasks[i].State != task.Active || q.tasks[i].Revision != 1 || q.tasks[i].WorkflowBinding != nil || !reflect.DeepEqual(saved, q.plans[i].Definition) || saved.MaxModelRequests != 5 {
			t.Fatal("wrong exact initial ordinary Task/plan", i)
		}
	}
	g.a, g.b, g.aPlan, g.bPlan = q.tasks[0], q.tasks[1], q.plans[0], q.plans[1]
	args = []string{"task", "build-goal-sequence", string(g.goal.ID), "--task-revision", "1", "--handoff"}
	for i, c := range q.tasks {
		args = append(args, "--item", q.criteria[i]+":"+string(c.ID)+":1:1")
	}
	g.old = f.run(t, 0, args...)
	h := twoRoundJSON[app.GoalHandoff](t, g.old)
	if h.Checkpoint.Total != 4 || h.Checkpoint.AcceptedPrefix != 0 || h.Checkpoint.TaskID != g.a.ID {
		t.Fatal("wrong original four-row handoff")
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	q.originalFile = filepath.Join(dir, "original-four.json")
	if e = os.WriteFile(q.originalFile, g.old, 0600); e != nil {
		t.Fatal(e)
	}
	a := twoRoundJSON[app.GoalNextAdmission](t, f.run(t, 0, "task", "review-goal-next", q.originalFile))
	f.run(t, 0, "task", "prepare-goal-next", q.originalFile, "--task-id", string(g.a.ID), "--sequence-digest", h.Checkpoint.SequenceDigest, "--plan-digest", q.plans[0].Digest, "--config-fingerprint", a.Admission.ConfigFingerprint)
	loc := twoRoundJSON[app.PreparedGoalTaskLocation](t, f.run(t, 0, "task", "resume-goal-handoff", q.originalFile, "--locate-prepared"))
	f.run(t, cli.ExitApproval, "task", "start-goal-next", string(g.a.ID), "--goal-handoff", q.originalFile, "--sequence-digest", loc.SequenceDigest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	return q
}
func (q *boundedGoalFixtureV3) assertCounts(t *testing.T, aw, ar, bw, br, cw, cr, dw, dr int) {
	t.Helper()
	want := twoRoundProviderCounts{DoubleWorker: aw, DoubleReview: ar, TripleWorker: bw, TripleReview: br, QuadWorker: cw, QuadReview: cr, IntegrationWorker: dw, IntegrationReview: dr}
	if got := q.g.f.counts(); got != want {
		t.Fatal("actual physical requests", got, want)
	}
}
func (q *boundedGoalFixtureV3) args(action string, decision bool) []string {
	a := []string{"task", action, q.reviewFile, "--expect-review-digest", q.review.Digest}
	if decision {
		return append(a, "--accepted-at", q.decision.AcceptedAt.Format(time.RFC3339Nano), "--expires-at", q.decision.ExpiresAt.Format(time.RFC3339Nano), "--reason", q.decision.Reason)
	}
	return append(a, "--expect-grant-digest", q.grant.GrantDigest)
}
func (q *boundedGoalFixtureV3) grantActual(t *testing.T, short ...bool) {
	t.Helper()
	g, f := q.g, q.g.f
	before := g.journals(t, 1)
	// Actual old product rejects length four despite real original A Ask, and new
	// route has no old implementation. The first new review below is true RED.
	if out := f.run(t, cli.ExitFailed, "task", "review-goal-sequence-continuation", q.originalFile, "--b-max-model-requests", "5", "--c-max-model-requests", "5", "--total-model-requests", "15"); len(out) != 0 {
		t.Fatal("old V2 widened")
	}
	raw := f.run(t, cli.ExitOK, "task", "review-goal-bounded-sequence", q.originalFile, "--total-model-requests", "20")
	q.review = twoRoundJSON[boundedGoalReviewWireV3](t, raw)
	if q.review.Version != 3 || !q.review.ReviewOnly || q.review.Original.Checkpoint.Total != 4 || q.review.First.TaskID != g.a.ID || q.review.FirstMaxModelRequests != 5 || q.review.TotalMaxModelRequests != 20 || len(q.review.Tail) != 3 || !contract.ValidEvidenceDigest(q.review.Digest) {
		t.Fatal("actual bounded review mismatch", q.review)
	}
	for i, v := range q.review.Tail {
		if v.Ordinal != i+2 || v.TaskID != q.tasks[i+1].ID || v.CriterionID != q.criteria[i+1] || v.Admission.Anchor.Digest != q.plans[i+1].Digest || v.Admission.MaxModelRequests != 5 || v.Admission.ConfigFingerprint != g.scope.Config.Fingerprint() {
			t.Fatal("actual frozen tail mismatch", v)
		}
	}
	for _, total := range []string{"19", "21"} {
		if out := f.run(t, cli.ExitFailed, "task", "review-goal-bounded-sequence", q.originalFile, "--total-model-requests", total); len(out) != 0 {
			t.Fatal("budget mismatch admitted")
		}
	}
	q.reviewFile = filepath.Join(filepath.Dir(q.originalFile), "bounded-v3-review.json")
	if e := os.WriteFile(q.reviewFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	if len(short) == 1 && short[0] {
		at = at.Add(-14*time.Minute - 45*time.Second)
	}
	q.decision = app.GoalDeferredContinuationDecisionV1{ReviewDigest: q.review.Digest, AcceptedAt: at, ExpiresAt: at.Add(15 * time.Minute), Reason: "一次明确有限原四项许可，各工具与工作流、任务及父目标仍独立人工决定"}
	q.grant = twoRoundJSON[app.GoalDeferredContinuationGrantV1](t, f.run(t, 0, q.args("grant-goal-bounded-sequence", true)...))
	if q.grant.Version != 3 || q.grant.ReviewDigest != q.review.Digest || q.grant.AcceptedAt != at || q.grant.ExpiresAt != q.decision.ExpiresAt || !contract.ValidEvidenceDigest(q.grant.GrantDigest) {
		t.Fatal("wrong original grant")
	}
	files, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-grant.v1"))
	if e != nil || len(files) != 1 {
		t.Fatal("original shared grant slot", files, e)
	}
	q.grantPath = files[0]
	q.grantPin = q.readPin(t, q.grantPath)
	if out := f.run(t, cli.ExitFailed, q.args("grant-goal-bounded-sequence", true)...); len(out) != 0 {
		t.Fatal("grant replay")
	}
	q.read(t, 0)
	if !reflect.DeepEqual(before, g.journals(t, 1)) {
		t.Fatal("grant/review dispatched")
	}
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
}
func (q *boundedGoalFixtureV3) readPin(t *testing.T, path string) threePhysicalClaim {
	t.Helper()
	raw, e := os.ReadFile(path)
	info, se := os.Lstat(path)
	if e != nil || se != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || len(raw) == 0 {
		t.Fatal("bad physical original receipt", e, se)
	}
	return threePhysicalClaim{raw: raw, info: info}
}
func (q *boundedGoalFixtureV3) read(t *testing.T, n int) boundedGoalObservationWireV3 {
	t.Helper()
	f := q.g.f
	v := twoRoundJSON[boundedGoalObservationWireV3](t, f.run(t, 0, q.args("read-goal-bounded-sequence", false)...))
	other := twoRoundJSON[boundedGoalObservationWireV3](t, f.run(t, 0, q.args("read-goal-bounded-sequence", true)...))
	if !reflect.DeepEqual(v, other) || v.GrantDigest != q.grant.GrantDigest || v.ReviewDigest != q.review.Digest || v.ExpiresAt != q.decision.ExpiresAt || len(v.Stages) != 3 {
		t.Fatal("cold original bounded receipt mismatch", v)
	}
	wantStatus := "grant_recorded"
	if n > 0 {
		wantStatus = "claims_recorded"
	}
	if v.Status != wantStatus {
		t.Fatal(v)
	}
	for i, row := range v.Stages {
		want := "not_claimed_at_read"
		if i < n {
			want = "original_claim_recorded"
		}
		if row.Ordinal != i+2 || row.TaskID != q.tasks[i+1].ID || row.CriterionID != q.criteria[i+1] || row.Status != want || i < n && !contract.ValidEvidenceDigest(row.StageDigest) || i >= n && row.StageDigest != "" {
			t.Fatal("wrong original claim row", row)
		}
	}
	paths := q.g.claims(t)
	if len(paths) != n {
		t.Fatal("wrong exact shared claim inventory", paths, n)
	}
	seen := map[int]bool{}
	for _, p := range paths {
		now := q.readPin(t, p)
		if prev, ok := q.pins[p]; ok && (!os.SameFile(prev.info, now.info) || !bytes.Equal(prev.raw, now.raw)) {
			t.Fatal("original claim changed", p)
		}
		var claim struct {
			Version             int                                    `json:"version"`
			GrantDigest         string                                 `json:"grant_digest"`
			ReviewDigest        string                                 `json:"review_digest"`
			Ordinal             int                                    `json:"ordinal"`
			TaskID              app.TaskID                             `json:"task_id"`
			CriterionID         string                                 `json:"criterion_id"`
			Decision            app.GoalDeferredContinuationDecisionV1 `json:"decision"`
			PreviousStageDigest string                                 `json:"previous_stage_digest"`
			StageDigest         string                                 `json:"stage_digest"`
			Predecessor         struct {
				Source app.GoalSequenceSourceAnchorV2 `json:"source"`
				Runs   [3]struct {
					RunID     domain.RunID `json:"run_id"`
					Sequence  uint64       `json:"sequence"`
					EventHash string       `json:"event_hash"`
				} `json:"runs"`
			} `json:"predecessor"`
		}
		if json.Unmarshal(now.raw, &claim) != nil || claim.Version != 3 || claim.Ordinal < 2 || claim.Ordinal > n+1 || seen[claim.Ordinal] {
			t.Fatal("wrong actual original claim chain record", p)
		}
		i := claim.Ordinal - 2
		previous := ""
		if i > 0 {
			previous = v.Stages[i-1].StageDigest
		}
		source := f.get(t, q.tasks[i].ID)
		if source.State != task.Completed || source.Completion == nil || source.Workflow == nil || source.Workflow.Verification == nil ||
			claim.GrantDigest != v.GrantDigest || claim.ReviewDigest != v.ReviewDigest || claim.Decision != q.decision || claim.TaskID != q.tasks[i+1].ID ||
			claim.CriterionID != q.criteria[i+1] || claim.StageDigest != v.Stages[i].StageDigest || claim.PreviousStageDigest != previous ||
			claim.Predecessor.Source.TaskID != source.ID || claim.Predecessor.Source.WorkerRunID != source.Workflow.Verification.WorkerRunID ||
			claim.Predecessor.Runs[0].RunID != source.Workflow.Verification.WorkerRunID || claim.Predecessor.Runs[1].RunID != source.Workflow.Verification.ProgramRunID ||
			claim.Predecessor.Runs[2].RunID != source.Completion.RunID || claim.Predecessor.Runs[2].EventHash != source.Completion.EventHash ||
			claim.Predecessor.Runs[2].Sequence != source.Completion.Sequence {
			t.Fatal("wrong actual immutable predecessor chain", claim)
		}
		seen[claim.Ordinal] = true
		q.pins[p] = now
	}
	now := q.readPin(t, q.grantPath)
	if !os.SameFile(now.info, q.grantPin.info) || !bytes.Equal(now.raw, q.grantPin.raw) || len(q.pins) != n {
		t.Fatal("original grant/earlier claim changed")
	}
	return v
}

type boundedWatchProgressV3 struct {
	mu       sync.Mutex
	buf      bytes.Buffer
	ready    map[app.TaskID]chan struct{}
	notified map[app.TaskID]bool
}

func (p *boundedWatchProgressV3) Write(v []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n, e := p.buf.Write(v)
	for id, ch := range p.ready {
		if !p.notified[id] && bytes.Contains(p.buf.Bytes(), []byte("waiting for exact original Task acceptance: "+string(id))) {
			p.notified[id] = true
			close(ch)
		}
	}
	return n, e
}
func (p *boundedWatchProgressV3) text() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.buf.String()
}

type boundedWatchProcessV3 struct {
	cmd      *exec.Cmd
	out      bytes.Buffer
	progress *boundedWatchProgressV3
	done     chan struct{}
	err      error
}

func (q *boundedGoalFixtureV3) watch(t *testing.T) *boundedWatchProcessV3 {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 180*time.Second)
	w := &boundedWatchProcessV3{progress: &boundedWatchProgressV3{ready: map[app.TaskID]chan struct{}{}, notified: map[app.TaskID]bool{}}, done: make(chan struct{})}
	for _, c := range q.tasks[:3] {
		w.progress.ready[c.ID] = make(chan struct{})
	}
	w.cmd = q.g.f.command(ctx, q.args("watch-goal-bounded-sequence", false)...)
	w.cmd.Stdout = &w.out
	w.cmd.Stderr = w.progress
	if e := w.cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	go func() { w.err = w.cmd.Wait(); close(w.done) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-w.done:
		case <-time.After(5 * time.Second):
			t.Error("own actual watcher did not exit")
		}
	})
	w.wait(t, q.tasks[0].ID)
	return w
}
func (w *boundedWatchProcessV3) wait(t *testing.T, id app.TaskID) {
	t.Helper()
	select {
	case <-w.progress.ready[id]:
	case <-w.done:
		t.Fatal("watch ended early", w.err, w.progress.text())
	case <-time.After(25 * time.Second):
		t.Fatal("not exact original wait")
	}
}
func (w *boundedWatchProcessV3) still(t *testing.T) {
	t.Helper()
	select {
	case <-w.done:
		t.Fatal("watch ended before independent Task gate", w.err, w.progress.text())
	default:
	}
}
func (w *boundedWatchProcessV3) final(t *testing.T) app.TaskView {
	t.Helper()
	select {
	case <-w.done:
	case <-time.After(60 * time.Second):
		t.Fatal("actual final Ask did not return")
	}
	var x *exec.ExitError
	if !errors.As(w.err, &x) || x.ExitCode() != cli.ExitApproval {
		t.Fatal("original final pending result missing", w.err, w.progress.text())
	}
	return twoRoundJSON[app.TaskView](t, w.out.Bytes())
}
func TestGoalBoundedSequenceV3ActualFourStages(t *testing.T) {
	q := newBoundedGoalFourFixtureV3(t)
	q.grantActual(t)
	g, f := q.g, q.g.f
	w := q.watch(t)
	var rows []app.TaskView
	saved := map[domain.RunID][]domain.Event{}
	for i, c := range q.tasks {
		if i > 0 && i < 3 {
			w.wait(t, c.ID)
		}
		var pending app.TaskView
		if i == 3 {
			returned := w.final(t)
			pending = f.get(t, c.ID)
			if !reflect.DeepEqual(returned, pending) {
				t.Fatal("wrong original final Ask", returned, pending)
			}
		} else {
			pending = f.get(t, c.ID)
		}
		if pending.Workflow == nil || pending.Workflow.PendingApproval == nil || pending.WorkflowBinding.GoalSequenceDigest != q.review.Original.Checkpoint.SequenceDigest || pending.WorkflowBinding.ReviewedPlanDigest != q.plans[i].Digest {
			t.Fatal("original exact first Ask absent", i)
		}
		q.read(t, i)
		actual := g.journals(t, 3*i+1)
		for id, old := range saved {
			if !reflect.DeepEqual(actual[id], old) {
				t.Fatal("earlier terminal Journal changed", id)
			}
		}
		for j := i + 1; j < len(q.tasks); j++ {
			if got := f.get(t, q.tasks[j].ID); !reflect.DeepEqual(got.Task, q.tasks[j]) {
				t.Fatal("future Task changed early", j)
			}
		}
		want := [8]int{}
		for j := 0; j < i; j++ {
			want[2*j], want[2*j+1] = 3, 2
		}
		want[2*i] = 2
		q.assertCounts(t, want[0], want[1], want[2], want[3], want[4], want[5], want[6], want[7])
		g.acceptWithTargets(t, c.ID, g.old, q.originalFile, q.criteria[i], i, threeFixedTargets, func() {
			if i < 3 {
				time.Sleep(1100 * time.Millisecond)
				w.still(t)
			}
			q.read(t, i)
			want[2*i], want[2*i+1] = 3, 2
			q.assertCounts(t, want[0], want[1], want[2], want[3], want[4], want[5], want[6], want[7])
			for j := i + 1; j < len(q.tasks); j++ {
				if got := f.get(t, q.tasks[j].ID); !reflect.DeepEqual(got.Task, q.tasks[j]) {
					t.Fatal("Workflow-only gate dispatched future", j)
				}
			}
			saved = g.journals(t, 3*(i+1))
		})
		rows = append(rows, f.get(t, c.ID))
		if i == 0 {
			g.accepted = rows[0]
		}
	}
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	receipt := q.read(t, 3)
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("claimed old watcher replay")
	}
	svc := app.Service{}
	d := rows[3]
	parent := f.get(t, g.goal.ID)
	before := g.journals(t, 12)
	head := f.git(t, "rev-parse", "HEAD")
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, g.old)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 4 || coverage.Coverage.UncoveredRequiredCriteria != 0 || parent.State != task.Active {
		t.Fatal("actual four independent criteria/parent mismatch", e)
	}
	if out := f.run(t, cli.ExitFailed, "task", "complete", string(parent.ID), "--revision", "1", "--run", string(d.Completion.RunID)); len(out) != 0 {
		t.Fatal("child Run impersonated parent")
	}
	reviewRaw := f.run(t, 0, "task", "review-goal-aggregate-acceptance", q.originalFile, "--integration-task", string(d.ID))
	review := twoRoundJSON[app.GoalAggregateAcceptanceReviewV1](t, reviewRaw)
	direct, e := svc.ReviewGoalAggregateAcceptanceV1(t.Context(), g.scope, g.old, nil, d.ID)
	if e != nil || !reflect.DeepEqual(review, direct) || !review.ReviewOnly || len(review.Children) != 4 || len(review.PriorLineages) != 0 || len(review.IntegrationProgramProof.Checks) != 4 {
		t.Fatal("actual full single-lineage parent proof", e)
	}
	for i, c := range review.Children {
		if c.Pin.TaskID != rows[i].ID || c.Position != i+1 || c.SequenceDigest != q.review.Original.Checkpoint.SequenceDigest || c.Review.RunID != rows[i].Completion.RunID {
			t.Fatal("wrong exact original child aggregate", c)
		}
	}
	// The latest D fixed Program actually ran all packages including the real
	// newly written root integration test, not merely the previous child tests.
	proof := review.IntegrationProgramProof
	events := before[proof.RunID]
	last := proof.Checks[3]
	var operation struct {
		ToolName string              `json:"tool_name"`
		Result   contract.ToolResult `json:"result"`
	}
	var command struct {
		ExitCode     int    `json:"exit_code"`
		Stdout       string `json:"stdout"`
		OutputCapped bool   `json:"output_capped"`
	}
	if last.CheckID != "all-test" || last.Succeeded.Sequence == 0 || last.Succeeded.Sequence > uint64(len(events)) ||
		events[last.Succeeded.Sequence-1].EventHash != last.Succeeded.EventHash ||
		json.Unmarshal(events[last.Succeeded.Sequence-1].Payload, &operation) != nil || operation.ToolName != "exec_command" ||
		!operation.Result.OK || operation.Result.Truncated || json.Unmarshal(operation.Result.Data, &command) != nil || command.ExitCode != 0 || command.OutputCapped {
		t.Fatal("actual original root integration result missing")
	}
	packages := map[string]bool{}
	for _, line := range strings.Split(command.Stdout, "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "ok" {
			packages[fields[1]] = true
		}
	}
	for _, p := range []string{"example.test/two-round", "example.test/two-round/double", "example.test/two-round/triple", "example.test/two-round/quad"} {
		if !packages[p] {
			t.Fatal("actual Go integration package missing", p)
		}
	}
	at := time.Now().UTC()
	path := filepath.Join(filepath.Dir(q.originalFile), "aggregate-review.json")
	if e = os.WriteFile(path, reviewRaw, 0600); e != nil {
		t.Fatal(e)
	}
	args := []string{"task", "confirm-goal-aggregate-acceptance", path, "--expect-review-digest", review.Digest, "--accepted-at", at.Format(time.RFC3339Nano), "--reason", "明确独立接受原四项和最新整合固定检查"}
	if out := f.run(t, cli.ExitUsage, args...); len(out) != 0 {
		t.Fatal("missing separate parent consent")
	}
	complete := twoRoundJSON[app.TaskView](t, f.run(t, 0, append(args, "--allow-complete")...))
	if complete.State != task.Completed || complete.SchemaVersion != 8 || complete.Revision != 2 || complete.Completion != nil || complete.WorkflowBinding != nil || complete.GoalAggregateAcceptance == nil || complete.ID != parent.ID {
		t.Fatal("parent separate human completion missing")
	}
	cold := twoRoundJSON[app.GoalAggregateAcceptanceReceiptV1](t, f.run(t, 0, "task", "read-goal-aggregate-acceptance", string(parent.ID), "--result-revision", "2", "--expect-review-digest", review.Digest, "--expect-decision-digest", complete.GoalAggregateAcceptance.DecisionDigest))
	if !reflect.DeepEqual(cold.Review, review) || !reflect.DeepEqual(receipt, q.read(t, 3)) || !reflect.DeepEqual(before, g.journals(t, 12)) || head != f.git(t, "rev-parse", "HEAD") {
		t.Fatal("parent acceptance changed original authority or child evidence")
	}
	for _, row := range rows {
		if !reflect.DeepEqual(row, f.get(t, row.ID)) {
			t.Fatal("original accepted child changed")
		}
	}
	q.assertCounts(t, 3, 2, 3, 2, 3, 2, 3, 2)
	t.Log("Actual 4 originally selected criteria, one original finite grant/watch automatically first-starts B/C/D only after actual independent prior Task gates; 20 physical loopback,16 fixed Go,20 tool approvals,4 dual gates,4 Git candidates,12 terminal original Journals; one separate parent human decision, no parent Run, no extra dispatch.")
}
func TestGoalBoundedSequenceV3FuturePlanDriftStopsBeforeB(t *testing.T) {
	q := newBoundedGoalFourFixtureV3(t)
	q.grantActual(t)
	g, f := q.g, q.g.f
	d := q.tasks[3]
	p := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(d.ID), "--expected-revision", "1", "--max-model-requests", "5"))
	f.run(t, 0, "task", "save-plan", string(d.ID), "--task-revision", "1", "--expected-revision", "1", "--plan-digest", p.Digest, "--max-model-requests", "5")
	if !reflect.DeepEqual(d, f.get(t, d.ID).Task) {
		t.Fatal("D Task changed rather than only saved definition")
	}
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	before := g.journals(t, 3)
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("stale actual D allowed original B")
	}
	q.read(t, 0)
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
	if !reflect.DeepEqual(before, g.journals(t, 3)) {
		t.Fatal("saved-tail drift dispatched")
	}
	for _, v := range q.tasks[1:] {
		if !reflect.DeepEqual(v, f.get(t, v.ID).Task) {
			t.Fatal("untouched future Task changed")
		}
	}
}

// The only fault seam is a synthetic owned loopback proxy. All original
// A/B tool/evidence traffic reaches the existing strict provider fixture. The
// first actual C request reaches the proxy, then the owning watcher dies
// without a response; no fake Journal/receipt or production fault hook.
type boundedMiddleFaultV3 struct {
	arrived chan struct{}
	release chan struct{}
	total   atomic.Int32
	unknown atomic.Int32
	once    sync.Once
}

func (f *boundedMiddleFaultV3) install(t *testing.T, g *goalContinuationFixture) {
	t.Helper()
	target, e := url.Parse(g.scope.Config.Provider.BaseURL)
	if e != nil || target.Scheme != "http" || target.Hostname() != "127.0.0.1" || target.User != nil || target.Path != "" {
		t.Fatal("strict local original fixture target", e)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	proxy.Transport = &http.Transport{Proxy: nil}
	f.arrived = make(chan struct{})
	f.release = make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
		_ = r.Body.Close()
		if e != nil || r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" {
			t.Error("foreign synthetic proxy request")
			w.WriteHeader(400)
			return
		}
		var request struct {
			Messages []struct{ Role, Content string }
		}
		if json.Unmarshal(raw, &request) != nil {
			t.Error("invalid synthetic proxy body")
			w.WriteHeader(400)
			return
		}
		f.total.Add(1)
		for _, m := range request.Messages {
			if m.Role == "user" && strings.Contains(m.Content, "将 Quad 原等价加法实现重构为乘法") {
				if f.unknown.Add(1) != 1 {
					t.Error("unknown middle request repeated")
					w.WriteHeader(400)
					return
				}
				f.once.Do(func() { close(f.arrived) })
				select {
				case <-r.Context().Done():
				case <-f.release:
				}
				return
			}
		}
		r.Body = io.NopCloser(bytes.NewReader(raw))
		r.ContentLength = int64(len(raw))
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { close(f.release); server.Close(); proxy.Transport.(*http.Transport).CloseIdleConnections() })
	raw, e := os.ReadFile(g.f.config)
	if e != nil || bytes.Count(raw, []byte(target.String())) != 1 {
		t.Fatal("wrong original fixture config", e)
	}
	if e = os.WriteFile(g.f.config, bytes.Replace(raw, []byte(target.String()), []byte(server.URL), 1), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(g.f.config, config.Overrides{})
	if e != nil || cfg.Provider.BaseURL != server.URL {
		t.Fatal("wrong synthetic proxy endpoint", e)
	}
	g.scope.Config = cfg
}
func TestGoalBoundedSequenceV3UnknownMiddleStopsTail(t *testing.T) {
	fault := &boundedMiddleFaultV3{}
	q := newBoundedGoalFourFixtureV3(t, fault)
	q.grantActual(t)
	g, f := q.g, q.g.f
	w := q.watch(t)
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	w.wait(t, g.b.ID)
	q.read(t, 1)
	var source map[domain.RunID][]domain.Event
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets, func() { source = g.journals(t, 6) })
	select {
	case <-fault.arrived:
	case <-w.done:
		t.Fatal("watch exited before actual middle request", w.err, w.progress.text())
	case <-time.After(25 * time.Second):
		t.Fatal("original middle request not physically observed")
	}
	c := f.get(t, q.tasks[2].ID)
	if c.Workflow == nil || c.WorkflowBinding == nil || !c.WorkflowBinding.Attached || c.Workflow.PendingApproval != nil || len(c.Workflow.Steps) == 0 || c.Workflow.Steps[0].RunID == "" {
		t.Fatal("original C actual in-flight identity missing", c)
	}
	r := c.Workflow.Steps[0].RunID
	// Exact own subprocess only; original started model event stays unknown.
	if e := w.cmd.Process.Kill(); e != nil {
		t.Fatal(e)
	}
	select {
	case <-w.done:
	case <-time.After(5 * time.Second):
		t.Fatal("own watcher not reaped")
	}
	var killed *exec.ExitError
	if !errors.As(w.err, &killed) || killed.ProcessState.Exited() || w.out.Len() != 0 {
		t.Fatal("did not physically kill original watcher", w.err)
	}
	receipt := q.read(t, 2)
	svc := app.Service{}
	v, e := svc.Inspect(t.Context(), g.scope.Workspace, g.scope.StateDir, g.scope.Config, r, true)
	if e != nil || len(v.Events) == 0 || v.Events[len(v.Events)-1].Type != domain.EventModelRequestStarted {
		t.Fatal("original middle uncertain actual journal not preserved", e, v.Projection.State)
	}
	saved := g.journals(t, 7)
	for id, events := range source {
		if !reflect.DeepEqual(saved[id], events) {
			t.Fatal("already accepted earlier Journal changed", id)
		}
	}
	if !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) || fault.unknown.Load() != 1 || fault.total.Load() != 11 {
		t.Fatal("future D or actual request count wrong", fault.unknown.Load(), fault.total.Load())
	}
	q.assertCounts(t, 3, 2, 3, 2, 0, 0, 0, 0)
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("unknown middle grant replay started")
	}
	if !reflect.DeepEqual(receipt, q.read(t, 2)) || !reflect.DeepEqual(saved, g.journals(t, 7)) || fault.total.Load() != 11 || fault.unknown.Load() != 1 || !reflect.DeepEqual(f.get(t, q.tasks[3].ID).Task, q.tasks[3]) {
		t.Fatal("unknown original replay changed facts")
	}
	t.Log("actual middle C first request reached isolated proxy once; own watcher killed/reaped with ModelRequestStarted original head, two original shared claims retained, no D task binding/claim/physical request, replay refused")
}
func TestGoalBoundedSequenceV3OriginalExpiryStopsUnacceptedA(t *testing.T) {
	q := newBoundedGoalFourFixtureV3(t)
	q.grantActual(t, true)
	g, f := q.g, q.g.f
	w := q.watch(t)
	before := g.journals(t, 1)
	select {
	case <-w.done:
	case <-time.After(25 * time.Second):
		t.Fatal("original bounded watcher failed to expire")
	}
	var stopped *exec.ExitError
	if !errors.As(w.err, &stopped) || stopped.ExitCode() != cli.ExitFailed || w.out.Len() != 0 || time.Now().UTC().Before(q.grant.ExpiresAt) {
		t.Fatal("original expiry was not exact stop", w.err)
	}
	q.read(t, 0)
	q.assertCounts(t, 2, 0, 0, 0, 0, 0, 0, 0)
	if !reflect.DeepEqual(before, g.journals(t, 1)) {
		t.Fatal("expired watcher mutated pending original A")
	}
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets)
	if out := f.run(t, cli.ExitFailed, q.args("watch-goal-bounded-sequence", false)...); len(out) != 0 {
		t.Fatal("expired grant replay")
	}
	q.read(t, 0)
	q.assertCounts(t, 3, 2, 0, 0, 0, 0, 0, 0)
	for _, v := range q.tasks[1:] {
		if !reflect.DeepEqual(v, f.get(t, v.ID).Task) {
			t.Fatal("expired original authorization changed future", v.ID)
		}
	}
}
