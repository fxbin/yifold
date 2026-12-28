//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	"github.com/fxbin/yifold/internal/ports"
)

type threePhysicalClaim struct {
	raw  []byte
	info os.FileInfo
}
type threeGoalSequenceFixture struct {
	g            *goalContinuationFixture
	c            app.Task
	cPlan        app.TaskPlan
	originalFile string
	reviewFile   string
	review       app.GoalSequenceContinuationReviewV2
	decision     app.GoalSequenceContinuationDecisionV2
	grant        app.GoalSequenceContinuationGrantV2
	grantPath    string
	grantRaw     []byte
	grantInfo    os.FileInfo
	claimPins    map[string]threePhysicalClaim
}

func newThreeGoalSequenceFixture(t *testing.T, optionalIntegration ...bool) *threeGoalSequenceFixture {
	t.Helper()
	g := newGoalRefactorScope(t, true, optionalIntegration...)
	f := g.f
	statementA := "Double 重构为乘法后对正数、零、负数准确返回两倍"
	statementB := "Triple 重构为乘法后对正数、零、负数准确返回三倍"
	statementC := "Quad 重构为乘法后对正数、零、负数准确返回四倍"
	g.goal = twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", "三个独立Go函数同一固定有序目标",
		"--accept", statementA, "--check", "double-test", "--criterion-id", "double",
		"--accept", statementB, "--check", "triple-test", "--criterion-id", "triple",
		"--accept", statementC, "--check", "quad-test", "--criterion-id", "quad",
		"--accept", "三个包共同通过完整工程独立检查", "--check", "all-test", "--criterion-id", "integration"))
	save := func(name, statement, check, criterion string) (app.Task, app.TaskPlan) {
		t.Helper()
		c := twoRoundJSON[app.Task](t, f.run(t, 0, "task", "create", name, "--accept", statement, "--check", check, "--criterion-id", criterion))
		p := twoRoundJSON[app.TaskPlan](t, f.run(t, 0, "task", "plan", string(c.ID), "--expected-revision", "0", "--max-model-requests", "5"))
		d := twoRoundJSON[app.WorkflowDefinition](t, f.run(t, 0, "task", "save-plan", string(c.ID), "--task-revision", "1", "--expected-revision", "0", "--plan-digest", p.Digest, "--max-model-requests", "5"))
		if c.Revision != 1 || c.State != task.Active || c.WorkflowBinding != nil || p.TaskID != c.ID || p.Definition.MaxModelRequests != 5 || d.Revision != 1 || d.MaxModelRequests != 5 {
			t.Fatal("独立冻结计划错误")
		}
		return c, p
	}
	g.a, g.aPlan = save("将 Double 原等价加法实现重构为乘法", statementA, "double-test", "double")
	g.b, g.bPlan = save("将 Triple 原等价加法实现重构为乘法", statementB, "triple-test", "triple")
	c, cp := save("将 Quad 原等价加法实现重构为乘法", statementC, "quad-test", "quad")
	g.old = f.run(t, 0, "task", "build-goal-sequence", string(g.goal.ID), "--task-revision", "1", "--handoff",
		"--item", "double:"+string(g.a.ID)+":1:1", "--item", "triple:"+string(g.b.ID)+":1:1", "--item", "quad:"+string(c.ID)+":1:1")
	old := twoRoundJSON[app.GoalHandoff](t, g.old)
	if old.Checkpoint.Total != 3 || old.Checkpoint.AcceptedPrefix != 0 || old.Checkpoint.TaskID != g.a.ID {
		t.Fatal("not original ordered three")
	}
	svc := app.Service{}
	ad, e := svc.ReviewGoalNextAdmission(t.Context(), g.scope, g.old)
	if e != nil || ad.Admission.Anchor.Digest != g.aPlan.Digest {
		t.Fatal(e)
	}
	if _, e = svc.PrepareGoalNextTask(t.Context(), g.scope, g.old, app.GoalNextPreparation{TaskID: g.a.ID, SequenceDigest: old.Checkpoint.SequenceDigest, PlanDigest: g.aPlan.Digest, ConfigFingerprint: ad.Admission.ConfigFingerprint}); e != nil {
		t.Fatal(e)
	}
	loc, e := svc.LocatePreparedGoalNext(t.Context(), g.scope, g.old)
	if e != nil || loc.AttachedBeforeDispatch {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(dir, "original-full-three.json")
	if e = os.WriteFile(file, g.old, 0600); e != nil {
		t.Fatal(e)
	}
	f.run(t, cli.ExitApproval, "task", "start-goal-next", string(g.a.ID), "--goal-handoff", file, "--sequence-digest", loc.SequenceDigest, "--revision", goalMemoryNum(loc.TaskRevision), "--workflow-id", loc.WorkflowID, "--definition-revision", goalMemoryNum(loc.Plan.DefinitionRevision))
	q := &threeGoalSequenceFixture{g: g, c: c, cPlan: cp, originalFile: file}
	q.assertCalls(t, 2, 0, 0, 0, 0, 0)
	return q
}
func (q *threeGoalSequenceFixture) assertCalls(t *testing.T, aw, ar, bw, br, cw, cr int) {
	t.Helper()
	want := twoRoundProviderCounts{DoubleWorker: aw, DoubleReview: ar, TripleWorker: bw, TripleReview: br, QuadWorker: cw, QuadReview: cr}
	if got := q.g.f.counts(); got != want {
		t.Fatalf("actual physical provider requests %+v want %+v", got, want)
	}
}

func (q *threeGoalSequenceFixture) reviewAndGrant(t *testing.T, short bool) {
	t.Helper()
	g, svc := q.g, app.Service{}
	before := g.journals(t, 1)
	r, e := svc.ReviewGoalSequenceContinuationV2(t.Context(), g.scope, g.old, 5, 5, 15)
	if e != nil || r.Version != 2 || !r.ReviewOnly || r.Original.Checkpoint.Total != 3 || r.Original.Checkpoint.AcceptedPrefix != 0 || r.First.TaskID != g.a.ID ||
		r.FirstMaxModelRequests != 5 || r.TotalMaxModelRequests != 15 || r.Tail[0].TaskID != g.b.ID || r.Tail[1].TaskID != q.c.ID || r.Tail[0].Admission.Anchor.Digest != g.bPlan.Digest || r.Tail[1].Admission.Anchor.Digest != q.cPlan.Digest {
		t.Fatal("exact original review", e)
	}
	actual := twoRoundJSON[app.GoalSequenceContinuationReviewV2](t, g.f.run(t, cli.ExitOK, "task", "review-goal-sequence-continuation", q.originalFile, "--b-max-model-requests", "5", "--c-max-model-requests", "5", "--total-model-requests", "15"))
	if !reflect.DeepEqual(r, actual) {
		t.Fatal("CLI review not same app review")
	}
	for _, budget := range [][3]uint64{{0, 5, 10}, {5, 5, 14}, {5, 5, 16}, {4, 6, 15}, {5, 6, 16}} {
		if _, e = svc.ReviewGoalSequenceContinuationV2(t.Context(), g.scope, g.old, budget[0], budget[1], budget[2]); e == nil {
			t.Fatal("wrong aggregate or original stage budget accepted", budget)
		}
	}
	q.review = r
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	q.reviewFile = filepath.Join(dir, "original-three-review.json")
	if e = os.WriteFile(q.reviewFile, b, 0600); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if short {
		now = now.Add(-14*time.Minute - 30*time.Second)
	}
	q.decision = app.GoalSequenceContinuationDecisionV2{ReviewDigest: r.Digest, AcceptedAt: now, ExpiresAt: now.Add(15 * time.Minute), Reason: "一次明确授权同一原三阶段 B+C，各自保留独立人工验收"}
	invalid := q.decision
	invalid.ExpiresAt = invalid.ExpiresAt.Add(time.Nanosecond)
	if _, e = svc.GrantGoalSequenceContinuationV2(t.Context(), g.scope, r, invalid); e == nil {
		t.Fatal("extended original grant")
	}
	digest, e := app.GoalSequenceContinuationGrantDigestV2(r, q.decision)
	if e != nil {
		t.Fatal(e)
	}
	q.grant = twoRoundJSON[app.GoalSequenceContinuationGrantV2](t, g.f.run(t, cli.ExitOK, q.args("grant-goal-sequence-continuation", true)...))
	if q.grant.Version != 2 || q.grant.GrantDigest != digest || q.grant.ReviewDigest != r.Digest || q.grant.AcceptedAt != q.decision.AcceptedAt || q.grant.ExpiresAt != q.decision.ExpiresAt {
		t.Fatal("original grant facts changed")
	}
	files, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-grant.v1"))
	if e != nil || len(files) != 1 {
		t.Fatal("not the original shared grant slot", files, e)
	}
	q.grantPath = files[0]
	q.grantRaw, e = os.ReadFile(q.grantPath)
	if e != nil {
		t.Fatal(e)
	}
	q.grantInfo, e = os.Lstat(q.grantPath)
	if e != nil || q.grantInfo.Mode().Perm() != 0600 {
		t.Fatal("original grant physical metadata", e)
	}
	if out := g.f.run(t, cli.ExitFailed, q.args("grant-goal-sequence-continuation", true)...); len(out) != 0 {
		t.Fatal("duplicate grant returned partial")
	}
	if !reflect.DeepEqual(before, g.journals(t, 1)) {
		t.Fatal("review/grant altered original A journal")
	}
	q.assertCalls(t, 2, 0, 0, 0, 0, 0)
	q.read(t, 0)
}
func (q *threeGoalSequenceFixture) args(action string, decision bool) []string {
	a := []string{"task", action, q.reviewFile, "--expect-review-digest", q.review.Digest}
	if decision {
		return append(a, "--accepted-at", q.decision.AcceptedAt.Format(time.RFC3339Nano), "--expires-at", q.decision.ExpiresAt.Format(time.RFC3339Nano), "--reason", q.decision.Reason)
	}
	return append(a, "--expect-grant-digest", q.grant.GrantDigest)
}
func (q *threeGoalSequenceFixture) read(t *testing.T, claims int) app.GoalSequenceContinuationObservationV2 {
	t.Helper()
	got, e := (app.Service{}).ReadGoalSequenceContinuationV2(t.Context(), q.g.scope, q.review, q.grant.GrantDigest)
	if e != nil || got.GrantDigest != q.grant.GrantDigest || got.ReviewDigest != q.review.Digest || got.ExpiresAt != q.decision.ExpiresAt {
		t.Fatal("cold original grant", got, e)
	}
	wantStatus := "grant_recorded"
	if claims > 0 {
		wantStatus = "claims_recorded"
	}
	if got.Status != wantStatus {
		t.Fatal("wrong original stage status", got)
	}
	for i, row := range got.Stages {
		want := "not_claimed_at_read"
		if i < claims {
			want = "original_claim_recorded"
		}
		if row.Status != want || row.TaskID != q.review.Tail[i].TaskID || row.Ordinal != i+2 {
			t.Fatal(row, want)
		}
	}
	for _, decision := range []bool{false, true} {
		other := twoRoundJSON[app.GoalSequenceContinuationObservationV2](t, q.g.f.run(t, cli.ExitOK, q.args("read-goal-sequence-continuation", decision)...))
		if !reflect.DeepEqual(other, got) {
			t.Fatal("CLI exact cold mismatch", other, got)
		}
	}
	paths := q.g.claims(t)
	if len(paths) != claims {
		t.Fatal("shared criterion claims incorrect", paths)
	}
	if q.claimPins == nil {
		q.claimPins = map[string]threePhysicalClaim{}
	}
	for _, path := range paths {
		raw, e := os.ReadFile(path)
		info, se := os.Lstat(path)
		if e != nil || se != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || len(raw) == 0 {
			t.Fatal("invalid original physical criterion claim", e, se)
		}
		if prior, ok := q.claimPins[path]; ok {
			if !bytes.Equal(prior.raw, raw) || !os.SameFile(prior.info, info) {
				t.Fatal("original criterion claim replaced or mutated", path)
			}
		} else {
			q.claimPins[path] = threePhysicalClaim{raw: raw, info: info}
		}
	}
	if len(q.claimPins) != claims {
		t.Fatal("prior criterion claim disappeared")
	}

	raw, e := os.ReadFile(q.grantPath)
	info, se := os.Lstat(q.grantPath)
	if e != nil || se != nil || !bytes.Equal(raw, q.grantRaw) || !os.SameFile(info, q.grantInfo) {
		t.Fatal("physical original grant changed", e, se)
	}
	return got
}

type threeWatchProgress struct {
	buf            bytes.Buffer
	first, second  app.TaskID
	readyA, readyB chan struct{}
	onceA, onceB   sync.Once
}

func (p *threeWatchProgress) Write(v []byte) (int, error) {
	n, e := p.buf.Write(v)
	if bytes.Contains(p.buf.Bytes(), []byte("waiting for exact original Task acceptance: "+string(p.first))) {
		p.onceA.Do(func() { close(p.readyA) })
	}
	if bytes.Contains(p.buf.Bytes(), []byte("waiting for exact original Task acceptance: "+string(p.second))) {
		p.onceB.Do(func() { close(p.readyB) })
	}
	return n, e
}

type threeWatchProcess struct {
	cmd      *exec.Cmd
	out      bytes.Buffer
	progress threeWatchProgress
	exited   chan struct{}
	err      error
}

func (q *threeGoalSequenceFixture) startWatch(t *testing.T) *threeWatchProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 120*time.Second)
	p := &threeWatchProcess{progress: threeWatchProgress{first: q.g.a.ID, second: q.g.b.ID, readyA: make(chan struct{}), readyB: make(chan struct{})}, exited: make(chan struct{})}
	p.cmd = q.g.f.command(ctx, q.args("watch-goal-sequence-continuation", false)...)
	p.cmd.Stdout = &p.out
	p.cmd.Stderr = &p.progress
	if e := p.cmd.Start(); e != nil {
		cancel()
		t.Fatal(e)
	}
	go func() { p.err = p.cmd.Wait(); close(p.exited) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-p.exited:
		case <-time.After(5 * time.Second):
			t.Error("own watcher did not exit")
		}
	})
	p.waitReady(t, p.progress.readyA)
	return p
}
func (p *threeWatchProcess) waitReady(t *testing.T, ready chan struct{}) {
	t.Helper()
	select {
	case <-ready:
	case <-p.exited:
		t.Fatalf("actual watch ended before expected original pending: %v %s", p.err, p.progress.buf.String())
	case <-time.After(20 * time.Second):
		t.Fatal("watch no verified waiting state")
	}
	p.assertWaiting(t)
}
func (p *threeWatchProcess) assertWaiting(t *testing.T) {
	t.Helper()
	select {
	case <-p.exited:
		t.Fatalf("watch ended before independent acceptance: %v %s", p.err, p.progress.buf.String())
	default:
	}
}
func (p *threeWatchProcess) result(t *testing.T) (int, []byte, string) {
	t.Helper()
	select {
	case <-p.exited:
	case <-time.After(60 * time.Second):
		t.Fatal("own actual watch did not finish")
	}
	code := cli.ExitOK
	if p.err != nil {
		var exit *exec.ExitError
		if !errors.As(p.err, &exit) {
			t.Fatal(p.err)
		}
		code = exit.ExitCode()
	}
	return code, bytes.Clone(p.out.Bytes()), p.progress.buf.String()
}

var threeFixedTargets = []string{"./double", "./triple", "./quad", "./..."}

func (q *threeGoalSequenceFixture) acceptA(t *testing.T, checks ...func()) {
	t.Helper()
	g := q.g
	g.acceptWithTargets(t, g.a.ID, g.old, q.originalFile, "double", 0, threeFixedTargets, append(checks, func() { g.initialSourceRuns = g.journals(t, 3) })...)
	g.accepted = g.f.get(t, g.a.ID)
}
func (q *threeGoalSequenceFixture) assertStop(t *testing.T, p *threeWatchProcess) {
	t.Helper()
	code, out, stderr := p.result(t)
	if code != cli.ExitFailed || len(out) != 0 || !strings.Contains(stderr, "read-goal-sequence-continuation") {
		t.Fatal("original tail uncertainty returned partial or wrong status", code, stderr)
	}
}
func TestGoalSequenceContinuationV2ActualThreeStages(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, false)
	g := q.g
	p := q.startWatch(t)
	q.read(t, 0)
	q.assertCalls(t, 2, 0, 0, 0, 0, 0)
	q.acceptA(t, func() {
		time.Sleep(1100 * time.Millisecond)
		p.assertWaiting(t)
		q.read(t, 0)
		q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	})
	p.waitReady(t, p.progress.readyB)
	b := g.f.get(t, g.b.ID)
	if b.Workflow == nil || b.Workflow.PendingApproval == nil || b.Workflow.PendingApproval.RunID == "" || g.f.get(t, q.c.ID).WorkflowBinding != nil {
		t.Fatal("B exact Ask missing or C premature")
	}
	q.assertCalls(t, 3, 2, 2, 0, 0, 0)
	q.read(t, 1)
	g.unchangedSource(t, 4)
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets, func() {
		time.Sleep(1100 * time.Millisecond)
		p.assertWaiting(t)
		q.read(t, 1)
		q.assertCalls(t, 3, 2, 3, 2, 0, 0)
		// No C before separate B Task acceptance. Pin A and B actual terminal Journals.
		g.unchangedSource(t, 6)
		g.initialSourceRuns = g.journals(t, 6)
	})
	acceptedB := g.f.get(t, g.b.ID)
	code, out, stderr := p.result(t)
	if code != cli.ExitApproval {
		t.Fatal("original final C Ask not returned", code, stderr)
	}
	current := twoRoundJSON[app.TaskView](t, out)
	if current.ID != q.c.ID || current.Workflow == nil || current.Workflow.PendingApproval == nil || !reflect.DeepEqual(current, g.f.get(t, q.c.ID)) {
		t.Fatal("wrong exact final C receipt")
	}
	q.assertCalls(t, 3, 2, 3, 2, 2, 0)
	q.read(t, 2)
	g.unchangedSource(t, 7)
	if out := g.f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("claimed sequence replay")
	}
	g.acceptWithTargets(t, q.c.ID, g.old, q.originalFile, "quad", 2, threeFixedTargets)
	q.assertCalls(t, 3, 2, 3, 2, 3, 2)
	g.unchangedSource(t, 9)
	q.read(t, 2)
	if !reflect.DeepEqual(g.f.get(t, g.b.ID), acceptedB) {
		t.Fatal("original B changed")
	}
	coverage, e := (app.Service{}).ReadGoalHandoffInspection(t.Context(), g.scope, g.old)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 3 || coverage.Coverage.UncoveredRequiredCriteria != 1 || g.f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("local listed accepted incorrectly completed parent", e)
	}
	t.Log("Actual three stages: one grant/watch, A and B separately accepted before automatic next first start, 15 physical loopback substitutes, 12 fixed Go checks, 15 exact tool approvals, 3 distinct human Workflow/Task gates, original A+B unchanged, parent gap remains")
}
func TestGoalSequenceContinuationV2UnknownStopsWholeTail(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, false)
	g := q.g
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	ready := make(chan struct{})
	done := make(chan error, 1)
	sentinel := errors.New("synthetic B provider assembly interrupted before first request")
	var builds atomic.Int32
	svc := app.Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		builds.Add(1)
		if c.Provider.BaseURL != g.scope.Config.Provider.BaseURL || c.Provider.Model != g.scope.Config.Provider.Model || c.Provider.APIKeyEnv != g.scope.Config.Provider.APIKeyEnv {
			return nil, errors.New("wrong original synthetic provider")
		}
		return nil, sentinel
	}}
	go func() {
		_, e := svc.WatchGoalSequenceContinuationV2(ctx, g.scope, q.review, q.grant.GrantDigest, app.GoalSequenceContinuationWatchOptionsV2{OnWaiting: func(id app.TaskID) {
			if id == g.a.ID {
				close(ready)
			}
		}})
		done <- e
	}()
	select {
	case <-ready:
	case e := <-done:
		t.Fatal("not original pending A", e)
	case <-time.After(10 * time.Second):
		t.Fatal("not observing")
	}
	q.acceptA(t)
	select {
	case e := <-done:
		if !errors.Is(e, sentinel) || builds.Load() != 1 {
			t.Fatal("wrong original B assembly result", e, builds.Load())
		}
	case <-time.After(15 * time.Second):
		t.Fatal("unknown not returned")
	}
	b := g.f.get(t, g.b.ID)
	if b.Workflow == nil || b.Workflow.Sequence != 1 || b.Completion != nil || g.f.get(t, q.c.ID).WorkflowBinding != nil {
		t.Fatal("unexpected original unknown boundary")
	}
	for _, s := range b.Workflow.Steps {
		if s.RunID != "" || len(s.Attempts) != 0 {
			t.Fatal("unexpected B run/step")
		}
	}
	q.read(t, 1)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	g.unchangedSource(t, 3)
	if out := g.f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("unknown repeated")
	}
	if !reflect.DeepEqual(g.f.get(t, g.b.ID), b) || builds.Load() != 1 {
		t.Fatal("unknown original state changed")
	}
	q.read(t, 1)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
}
func TestGoalSequenceContinuationV2ExpiryBlocksFinalC(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, true)
	g := q.g
	p := q.startWatch(t)
	q.acceptA(t)
	p.waitReady(t, p.progress.readyB)
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets, func() {
		// B Workflow accepted, but B Task has not. Let the single original
		// absolute grant expire before its actual separate Task completion.
		delay := time.Until(q.decision.ExpiresAt)
		if delay > 31*time.Second {
			t.Fatal("fixture original deadline")
		}
		if delay > 0 {
			time.Sleep(delay + 15*time.Millisecond)
		}
		q.assertStop(t, p)
		q.read(t, 1)
		q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	})
	q.read(t, 1)
	q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	if g.f.get(t, q.c.ID).WorkflowBinding != nil {
		t.Fatal("C starts after original expiry")
	}
	if out := g.f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("expired consumed tail replay")
	}
}
func TestGoalSequenceContinuationV2ChangedTailStopsWithoutC(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, false)
	g := q.g
	p := q.startWatch(t)
	q.acceptA(t)
	p.waitReady(t, p.progress.readyB)
	// Explicit independent user mutation to unstarted C, while B remains
	// originally pending. The stale preauthorization may not adopt new C.
	changed, e := (app.Service{}).PauseTask(t.Context(), g.scope, q.c.ID, q.c.Revision)
	if e != nil || changed.State != task.Paused || changed.Revision != q.c.Revision+1 {
		t.Fatal("actual C changed task", e)
	}
	q.assertStop(t, p)
	q.read(t, 1)
	q.assertCalls(t, 3, 2, 2, 0, 0, 0)
	g.acceptWithTargets(t, g.b.ID, g.old, q.originalFile, "triple", 1, threeFixedTargets)
	q.read(t, 1)
	q.assertCalls(t, 3, 2, 3, 2, 0, 0)
	if out := g.f.run(t, cli.ExitFailed, q.args("watch-goal-sequence-continuation", false)...); len(out) != 0 {
		t.Fatal("stale tail restart")
	}
	c := g.f.get(t, q.c.ID)
	if c.WorkflowBinding != nil || c.State != task.Paused || c.Revision != changed.Revision {
		t.Fatal("changed C modified")
	}
}

// Changing only C's saved definition does not change its Task row. The whole
// fixed grant nevertheless requires every still-unstarted tail plan at B binding.
func TestGoalSequenceContinuationV2SavedFinalPlanDriftBlocksB(t *testing.T) {
	q := newThreeGoalSequenceFixture(t)
	q.reviewAndGrant(t, false)
	g := q.g
	p := q.startWatch(t)
	before := g.f.get(t, q.c.ID)
	replacement := twoRoundJSON[app.TaskPlan](t, g.f.run(t, 0, "task", "plan", string(q.c.ID), "--expected-revision", "1", "--max-model-requests", "6"))
	saved := twoRoundJSON[app.WorkflowDefinition](t, g.f.run(t, 0, "task", "save-plan", string(q.c.ID), "--task-revision", "1", "--expected-revision", "1", "--plan-digest", replacement.Digest, "--max-model-requests", "6"))
	if saved.Revision != 2 || saved.MaxModelRequests != 6 || replacement.Digest == q.cPlan.Digest || !reflect.DeepEqual(before, g.f.get(t, q.c.ID)) {
		t.Fatal("fixture did not change only C's saved definition")
	}
	q.acceptA(t)
	select {
	case <-p.progress.readyB:
		t.Fatalf("drifted original C saved plan wrongly permitted actual B first Ask; physical requests=%+v", g.f.counts())
	case <-p.exited:
		q.assertStop(t, p)
	case <-time.After(8 * time.Second):
		t.Fatal("watch did not stop on drifted saved C plan")
	}
	q.read(t, 0)
	q.assertCalls(t, 3, 2, 0, 0, 0, 0)
	g.unchangedSource(t, 3)
	if g.f.get(t, g.b.ID).WorkflowBinding != nil || g.f.get(t, q.c.ID).WorkflowBinding != nil {
		t.Fatal("drift consumed B or C")
	}
	t.Log("actual C saved definition rev2/cap6, original C Task row unchanged, original grant stopped before B/C claim or physical request")
}
