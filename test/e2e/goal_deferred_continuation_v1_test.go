//go:build e2e && (darwin || linux)

// 独立实际验收 B87：同原目标的 A 已明确首启但尚未验收时，只明确授权有限 B。
// 不用真实模型，不复用 A 的权限或预算；原工具和两层人工门仍独立。
package e2e_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

type deferredGoalFixture struct {
	g                      *goalContinuationFixture
	path, reviewFile       string
	review                 app.GoalDeferredContinuationReviewV1
	grant                  app.GoalDeferredContinuationGrantV1
	decision               app.GoalDeferredContinuationDecisionV1
	beforeA                app.TaskView
	beforeB                app.TaskView
	grantFile, advanceFile string
	grantRaw, advanceRaw   []byte
	grantInfo, advanceInfo os.FileInfo
}

// Already-authorized A has actually reached its original first patch Ask. One
// separate new grant names only exact B; it neither runs A nor approves A tools.
func prepareDeferredGoal(t *testing.T, shortExpiry bool) *deferredGoalFixture {
	t.Helper()
	g, path := newPendingGoalContinuationFixture(t)
	f, svc := g.f, app.Service{}
	beforeA, beforeB := f.get(t, g.a.ID), f.get(t, g.b.ID)
	if beforeA.State != task.Active || beforeA.Completion != nil || beforeA.Workflow == nil || beforeA.Workflow.PendingApproval == nil ||
		beforeB.Revision != g.b.Revision || beforeB.WorkflowBinding != nil || beforeB.Workflow != nil {
		t.Fatal("真实前置A/B状态不符")
	}
	q := &deferredGoalFixture{g: g, path: path, beforeA: beforeA, beforeB: beforeB}
	before := g.journals(t, 1)
	if _, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 0, 10); e == nil {
		t.Fatal("零B预算接受")
	}
	if _, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 4, 9); e == nil {
		t.Fatal("错B冻结预算接受")
	}
	if _, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5, 9); e == nil {
		t.Fatal("不足 aggregate 接受")
	}
	if _, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5, 11); e == nil {
		t.Fatal("扩大 aggregate 接受")
	}
	wrong := g.next()
	wrong.TaskRevision++
	if _, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, wrong, 5, 10); e == nil {
		t.Fatal("后批旧/错修订接受")
	}
	r, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5, 10)
	if e != nil || !r.ReviewOnly || r.Version != 1 || !contract.ValidEvidenceDigest(r.Digest) || !contract.ValidEvidenceDigest(r.ScopeDigest) || r.SourceTaskID != g.a.ID || r.SourceTaskRevision != beforeA.Revision ||
		string(r.SourceWorkflowID) != beforeA.Workflow.WorkflowID || r.SourceWorkerRunID != beforeA.Workflow.PendingApproval.RunID || r.SourceMaxModelRequests != 5 || r.Next.TaskID != g.b.ID ||
		r.NextCriterionID != "triple" || r.Admission.Anchor.Digest != g.bPlan.Digest || r.Admission.ConfigFingerprint != g.scope.Config.Fingerprint() || r.Admission.MaxModelRequests != 5 || r.TotalMaxModelRequests != 10 {
		t.Fatal("原预授权前审阅事实不符", r, e)
	}
	originalPath, e := filepath.EvalSymlinks(path)
	if e != nil {
		t.Fatal(e)
	}
	cliReview := twoRoundJSON[app.GoalDeferredContinuationReviewV1](t, f.run(t, cli.ExitOK, "task", "review-deferred-goal-continuation", originalPath, "--next-task", string(g.b.ID), "--task-revision", goalMemoryNum(g.b.Revision), "--definition-revision", "1", "--max-model-requests", "5", "--total-model-requests", "10"))
	if !reflect.DeepEqual(r, cliReview) {
		t.Fatal("真实CLI预授权审阅与App原事实不同")
	}
	again, e := svc.ReviewDeferredGoalContinuationV1(t.Context(), g.scope, g.old, g.next(), 5, 10)
	if e != nil || !reflect.DeepEqual(r, again) {
		t.Fatal("无变化复核不可复现", e)
	}
	q.review = r
	reviewRaw, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	reviewDir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	q.reviewFile = filepath.Join(reviewDir, "original-deferred-review.json")
	if e = os.WriteFile(q.reviewFile, reviewRaw, 0600); e != nil {
		t.Fatal(e)
	}
	now := time.Now().UTC()
	if shortExpiry {
		now = now.Add(-14*time.Minute - 50*time.Second)
	}
	q.decision = app.GoalDeferredContinuationDecisionV1{ReviewDigest: r.Digest, AcceptedAt: now, ExpiresAt: now.Add(15 * time.Minute), Reason: "明确同一有限后批B，A必须先单独通过本机独立验收"}
	expired := q.decision
	expired.AcceptedAt = time.Now().UTC().Add(-16 * time.Minute)
	expired.ExpiresAt = expired.AcceptedAt.Add(15 * time.Minute)
	if _, e = svc.GrantDeferredGoalContinuationV1(t.Context(), g.scope, r, expired); e == nil {
		t.Fatal("原过期决定能授予")
	}
	longer := q.decision
	longer.ExpiresAt = longer.ExpiresAt.Add(time.Minute)
	if _, e = svc.GrantDeferredGoalContinuationV1(t.Context(), g.scope, r, longer); e == nil {
		t.Fatal("擅自延长原有限授权")
	}
	changed := r
	changed.Admission.MaxModelRequests++
	if _, e = svc.GrantDeferredGoalContinuationV1(t.Context(), g.scope, changed, q.decision); e == nil {
		t.Fatal("改审阅允许领取")
	}
	if !reflect.DeepEqual(g.journals(t, 1), before) {
		t.Fatal("只读报价/拒绝改变原 A Journal")
	}
	g.assertCalls(t, 2, 0, 0, 0)
	expectedGrant, e := app.GoalDeferredContinuationGrantDigestV1(r, q.decision)
	if e != nil {
		t.Fatal(e)
	}
	grant := twoRoundJSON[app.GoalDeferredContinuationGrantV1](t, f.run(t, cli.ExitOK, q.commandArgs("grant-deferred-goal-continuation", true)...))
	if grant.GrantDigest != expectedGrant || grant.Version != 1 || grant.ReviewDigest != r.Digest || !contract.ValidEvidenceDigest(grant.GrantDigest) || !grant.AcceptedAt.Equal(q.decision.AcceptedAt) || !grant.ExpiresAt.Equal(q.decision.ExpiresAt) {
		t.Fatal("原授权不固定明确时间", e, grant)
	}
	q.grant = grant
	q.grantFile, q.grantRaw, q.grantInfo = q.physical(t, "grant")
	var stored struct {
		Version     int                                    `json:"version"`
		Decision    app.GoalDeferredContinuationDecisionV1 `json:"decision"`
		GrantDigest string                                 `json:"grant_digest"`
	}
	if json.Unmarshal(q.grantRaw, &stored) != nil || stored.Version != 1 || stored.Decision != q.decision || stored.GrantDigest != grant.GrantDigest {
		t.Fatal("真实原预授权物理回执错误")
	}
	if out := f.run(t, cli.ExitFailed, q.commandArgs("grant-deferred-goal-continuation", true)...); len(out) != 0 {
		t.Fatal("相同授权重复领取返回部分回执")
	}
	otherDecision := q.decision
	otherDecision.Reason = "改变理由不能再次建立本目标授权"
	if _, e = svc.GrantDeferredGoalContinuationV1(t.Context(), g.scope, r, otherDecision); e == nil {
		t.Fatal("新理由覆盖原授权")
	}
	wrongScope := g.scope
	wrongScope.StateDir, _ = filepath.EvalSymlinks(t.TempDir())
	if _, e = svc.ReadDeferredGoalContinuationV1(t.Context(), wrongScope, r, grant.GrantDigest); e == nil {
		t.Fatal("错误物理状态根读出原授权")
	}
	if _, e = svc.AdvanceDeferredGoalContinuationV1(t.Context(), wrongScope, r, grant.GrantDigest, nil); e == nil {
		t.Fatal("错误物理状态根派发")
	}
	if entries, e := os.ReadDir(wrongScope.StateDir); e != nil || len(entries) != 0 {
		t.Fatal("错误根被修改", e)
	}
	if _, e = svc.AdvanceDeferredGoalContinuationV1(t.Context(), g.scope, r, grant.GrantDigest, nil); e == nil {
		t.Fatal("A 未真实验收 B 已启动")
	}
	if _, e = svc.AdvanceDeferredGoalContinuationV1(t.Context(), g.scope, r, goalMemoryRefSHA([]byte("wrong grant")), nil); e == nil {
		t.Fatal("错摘要启B")
	}
	if !reflect.DeepEqual(f.get(t, g.a.ID), beforeA) || !reflect.DeepEqual(f.get(t, g.b.ID), beforeB) || !reflect.DeepEqual(g.journals(t, 1), before) {
		t.Fatal("授权或过早推进改变原A/B事实")
	}
	g.assertCalls(t, 2, 0, 0, 0)
	q.assertGrantOnly(t)
	return q
}
func (q *deferredGoalFixture) commandArgs(action string, decision bool) []string {
	args := []string{"task", action, q.reviewFile, "--expect-review-digest", q.review.Digest}
	if decision {
		return append(args, "--accepted-at", q.decision.AcceptedAt.Format(time.RFC3339Nano), "--expires-at", q.decision.ExpiresAt.Format(time.RFC3339Nano), "--reason", q.decision.Reason)
	}
	return append(args, "--expect-grant-digest", q.grant.GrantDigest)
}
func (q *deferredGoalFixture) assertCLICOLD(t *testing.T, expected app.GoalDeferredContinuationObservationV1) {
	t.Helper()
	for _, decision := range []bool{false, true} {
		got := twoRoundJSON[app.GoalDeferredContinuationObservationV1](t, q.g.f.run(t, cli.ExitOK, q.commandArgs("read-deferred-goal-continuation", decision)...))
		if !reflect.DeepEqual(got, expected) {
			t.Fatal("真实CLI原授权冷读与App不一致", decision)
		}
	}
}
func (q *deferredGoalFixture) physical(t *testing.T, suffix string) (string, []byte, os.FileInfo) {
	t.Helper()
	paths, e := filepath.Glob(filepath.Join(q.g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-"+suffix+".v1"))
	if e != nil || len(paths) != 1 {
		t.Fatal("真实原物理回执不是唯一", paths, e)
	}
	b, e := os.ReadFile(paths[0])
	i, se := os.Lstat(paths[0])
	if e != nil || se != nil || !i.Mode().IsRegular() || i.Mode().Perm() != 0600 || len(b) == 0 {
		t.Fatal("原私有回执错误", e, se)
	}
	return paths[0], b, i
}
func (q *deferredGoalFixture) assertPhysicalGrant(t *testing.T) {
	t.Helper()
	path, raw, info := q.physical(t, "grant")
	if path != q.grantFile || !bytes.Equal(q.grantRaw, raw) || !os.SameFile(q.grantInfo, info) {
		t.Fatal("原授权回执被替换或刷新")
	}
}
func (q *deferredGoalFixture) assertGrantOnly(t *testing.T) {
	t.Helper()
	g := q.g
	q.assertPhysicalGrant(t)
	cold, e := (app.Service{}).ReadDeferredGoalContinuationV1(t.Context(), g.scope, q.review, q.grant.GrantDigest)
	if e != nil || cold.Status != "grant_recorded" || cold.GrantDigest != q.grant.GrantDigest || cold.ReviewDigest != q.review.Digest ||
		!cold.ExpiresAt.Equal(q.decision.ExpiresAt) || cold.DerivedReview != nil || cold.Current != nil || len(g.claims(t)) != 0 {
		t.Fatal("授权冷读错误当作实际派发", cold, e)
	}
	q.assertCLICOLD(t, cold)
	if paths, e := filepath.Glob(filepath.Join(g.scope.StateDir, "runtime-host-*", "goal-deferred-continuation-*-advance.v1")); e != nil || len(paths) != 0 {
		t.Fatal("过早或拒绝推进消费原槽", paths, e)
	}
	b := g.f.get(t, g.b.ID)
	if !reflect.DeepEqual(b, q.beforeB) {
		t.Fatal("原B提前变化")
	}
}
func (q *deferredGoalFixture) acceptA(t *testing.T) {
	t.Helper()
	g, svc := q.g, app.Service{}
	g.accept(t, g.a.ID, g.old, q.path, "double", 0, func() {
		a := g.f.get(t, g.a.ID)
		if a.State != task.Active || a.Completion != nil || a.Workflow == nil || !a.Workflow.Finished {
			t.Fatal("独立Workflow批准尚非Task验收")
		}
		if _, e := svc.AdvanceDeferredGoalContinuationV1(t.Context(), g.scope, q.review, q.grant.GrantDigest, nil); e == nil {
			t.Fatal("仅Workflow批准已派发B")
		}
		q.assertGrantOnly(t)
		g.assertCalls(t, 3, 2, 0, 0)
	})
	g.accepted = g.f.get(t, g.a.ID)
	g.initialSourceRuns = g.journals(t, 3)
	if g.accepted.Revision != q.beforeA.Revision+1 || g.accepted.Completion == nil {
		t.Fatal("原精确Task接受修订")
	}
	g.assertCalls(t, 3, 2, 0, 0)
}
func (q *deferredGoalFixture) coldAttempt(t *testing.T) app.GoalDeferredContinuationObservationV1 {
	t.Helper()
	g := q.g
	q.assertPhysicalGrant(t)
	cold, e := (app.Service{}).ReadDeferredGoalContinuationV1(t.Context(), g.scope, q.review, q.grant.GrantDigest)
	if e != nil || cold.Status != "attempt_recorded" || cold.GrantDigest != q.grant.GrantDigest || !cold.ExpiresAt.Equal(q.decision.ExpiresAt) || cold.DerivedReview == nil || cold.Current == nil ||
		!reflect.DeepEqual(*cold.Current, g.f.get(t, g.b.ID)) || cold.DerivedReview.Admission.Anchor.Digest != g.bPlan.Digest || cold.DerivedReview.Predecessor.RunID != g.accepted.Completion.RunID {
		t.Fatal("真实原B冷读错误归因", cold, e)
	}
	// Existing V1 claim must carry *original grant time*, never a newly generated
	// accepted-at value, even though review digest is derived only after actual A.
	path, raw, info := q.physical(t, "advance")
	var stored struct {
		Version     int                          `json:"version"`
		GrantDigest string                       `json:"grant_digest"`
		Derived     app.GoalContinuationReviewV1 `json:"derived"`
	}
	if json.Unmarshal(raw, &stored) != nil || stored.Version != 1 || stored.GrantDigest != q.grant.GrantDigest || !reflect.DeepEqual(stored.Derived, *cold.DerivedReview) {
		t.Fatal("真实派发领取原始回执不符")
	}
	if q.advanceInfo == nil {
		q.advanceFile, q.advanceRaw, q.advanceInfo = path, raw, info
	} else if path != q.advanceFile || !bytes.Equal(raw, q.advanceRaw) || !os.SameFile(q.advanceInfo, info) {
		t.Fatal("原派发领取被替换")
	}
	inner := app.GoalContinuationDecisionV1{ReviewDigest: cold.DerivedReview.Digest, AcceptedAt: q.decision.AcceptedAt, Reason: q.decision.Reason}
	g.claim(t, inner)
	q.assertCLICOLD(t, cold)
	return cold
}

func TestDeferredGoalContinuationV1GrantBeforeAcceptedAActual(t *testing.T) {
	q := prepareDeferredGoal(t, false)
	g, svc := q.g, app.Service{}
	q.acceptA(t)
	driftScope := g.scope
	driftScope.Config.Budget.MaxTurns++
	if _, e := svc.AdvanceDeferredGoalContinuationV1(t.Context(), driftScope, q.review, q.grant.GrantDigest, nil); e == nil {
		t.Fatal("当前配置变更仍获原B首启")
	}
	q.assertGrantOnly(t)
	// Real source drift after acceptance must not authorize B; restore exact original bytes.
	aFile := filepath.Join(g.scope.Workspace, "double", "double.go")
	raw, e := os.ReadFile(aFile)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(aFile, append(bytes.Clone(raw), []byte("\n// synthetic drift\n")...), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = svc.AdvanceDeferredGoalContinuationV1(t.Context(), g.scope, q.review, q.grant.GrantDigest, nil); e == nil {
		t.Fatal("A接受后实际工作区漂移仍派发 B")
	}
	if e = os.WriteFile(aFile, raw, 0600); e != nil {
		t.Fatal(e)
	}
	q.assertGrantOnly(t)
	start := twoRoundJSON[app.TaskView](t, g.f.run(t, cli.ExitApproval, q.commandArgs("advance-deferred-goal-continuation", false)...))
	if start.ID != g.b.ID || start.Workflow == nil || start.Workflow.PendingApproval == nil || start.Workflow.PendingApproval.RunID == "" || start.Workflow.PendingApproval.OperationID == "" || start.Workflow.PendingApproval.Fingerprint == "" {
		t.Fatal("原授权未到真实B独立待批")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	cold := q.coldAttempt(t)
	if !reflect.DeepEqual(start, *cold.Current) {
		t.Fatal("真实CLI返回和原持久B不一致")
	}
	if out := g.f.run(t, cli.ExitFailed, q.commandArgs("advance-deferred-goal-continuation", false)...); len(out) != 0 {
		t.Fatal("专属领取重派返回部分结果")
	}
	g.assertCalls(t, 3, 2, 2, 0)
	g.unchangedSource(t, 4)
	current, e := json.Marshal(cold.DerivedReview.Next)
	if e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(t.TempDir(), "v1-current.json")
	if e = os.WriteFile(file, current, 0600); e != nil {
		t.Fatal(e)
	}
	g.accept(t, g.b.ID, current, file, "triple", 1)
	g.assertCalls(t, 3, 2, 3, 2)
	g.unchangedSource(t, 6)
	final := q.coldAttempt(t)
	if final.Current.State != task.Completed || !reflect.DeepEqual(*final.DerivedReview, *cold.DerivedReview) {
		t.Fatal("原领取/派发证据被更新")
	}
	coverage, e := svc.ReadGoalHandoffInspection(t.Context(), g.scope, current)
	if e != nil || coverage.Progress.Preview.AcceptedPrefix != 2 || coverage.Coverage.UncoveredRequiredCriteria != 1 || g.f.get(t, g.goal.ID).State != task.Active {
		t.Fatal("局部验收伪装父目标验收", e)
	}
	t.Log("同一原预授权，A先真Workflow及Task独立验收，B仅一次显式推进；10个物理替身请求、6个原固定Go命令、原三Run不变")
}

func TestDeferredGoalContinuationV1OriginalUnknownNoResend(t *testing.T) {
	q := prepareDeferredGoal(t, false)
	g := q.g
	q.acceptA(t)
	sentinel := errors.New("synthetic provider assembly interrupted before actual B Run creation")
	calls := 0
	fail := app.Service{NewProvider: func(c config.Config) (ports.Provider, error) {
		calls++
		if c.Provider.BaseURL != g.scope.Config.Provider.BaseURL {
			t.Error("配置漂移")
		}
		return nil, sentinel
	}}
	var out, stderr bytes.Buffer
	args := g.f.command(t.Context(), q.commandArgs("advance-deferred-goal-continuation", false)...).Args[1:]
	command := cli.Command{Service: fail, Stdout: &out, Stderr: &stderr}
	if code := command.Run(t.Context(), args); code != cli.ExitFailed || calls != 1 || out.Len() != 0 || !strings.Contains(stderr.String(), "read-deferred-goal-continuation") || strings.Contains(stderr.String(), sentinel.Error()) {
		t.Fatal("未达真实首派发前中断/泄露错误/不诚实原回执", code, calls, stderr.String())
	}
	cold := q.coldAttempt(t)
	w := cold.Current.Workflow
	if w == nil || w.Sequence != 1 || w.Phase != "ready" || cold.Current.State != task.Active || cold.Current.Completion != nil {
		t.Fatal("原B未确认为已挂接首派发前")
	}
	for _, step := range w.Steps {
		if step.RunID != "" || len(step.Attempts) != 0 {
			t.Fatal("原B已有Run或StepStarted")
		}
	}
	if out := g.f.run(t, cli.ExitFailed, q.commandArgs("advance-deferred-goal-continuation", false)...); len(out) != 0 {
		t.Fatal("中断未知重新派发或返回部分结果")
	}
	g.assertCalls(t, 3, 2, 0, 0)
	g.unchangedSource(t, 3)
	if !reflect.DeepEqual(q.coldAttempt(t), cold) {
		t.Fatal("原领取或任务改变")
	}
	// Targeted physical collision test: only the isolated synthetic inner
	// receipt is replaced by a canonical independent ordinary decision. Its
	// review coordinates are identical; its explicit decision is not ours.
	// This does not execute another start or manufacture another Run.
	original := app.GoalContinuationDecisionV1{ReviewDigest: cold.DerivedReview.Digest, AcceptedAt: q.decision.AcceptedAt, Reason: q.decision.Reason}
	claimPath, _, claimInfo := g.claim(t, original)
	for _, alt := range []app.GoalContinuationDecisionV1{
		{ReviewDigest: original.ReviewDigest, AcceptedAt: original.AcceptedAt.Add(time.Nanosecond), Reason: original.Reason},
		{ReviewDigest: original.ReviewDigest, AcceptedAt: original.AcceptedAt, Reason: "another explicitly distinct synthetic ordinary decision"},
	} {
		body, e := canonicaljson.Marshal(struct {
			Version  int                            `json:"version"`
			Decision app.GoalContinuationDecisionV1 `json:"decision"`
		}{1, alt})
		if e != nil {
			t.Fatal(e)
		}
		tmp, e := os.CreateTemp(filepath.Dir(claimPath), "fixture-independent-claim-")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = tmp.Write(body); e != nil {
			t.Fatal(e)
		}
		if e = tmp.Sync(); e != nil {
			t.Fatal(e)
		}
		if e = tmp.Close(); e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(tmp.Name(), claimPath); e != nil {
			t.Fatal(e)
		}
		independentInfo, e := os.Lstat(claimPath)
		if e != nil || os.SameFile(independentInfo, claimInfo) {
			t.Fatal("fixture distinct inode unavailable", e)
		}
		ordinary, e := (app.Service{}).ReadGoalContinuationV1(t.Context(), g.scope, *cold.DerivedReview)
		if e != nil || !ordinary.AttemptRecorded || ordinary.Current.ID != g.b.ID {
			t.Fatal("ordinary original-review cold control failed", e)
		}
		observed, e := (app.Service{}).ReadDeferredGoalContinuationV1(t.Context(), g.scope, q.review, q.grant.GrantDigest)
		if e != nil || observed.Status != "advance_reserved" || observed.Current != nil || !reflect.DeepEqual(observed.DerivedReview, cold.DerivedReview) {
			t.Fatalf("不同明确决定被归因为原预授权自己的 attempt: status=%s current=%t err=%v", observed.Status, observed.Current != nil, e)
		}
		q.assertCLICOLD(t, observed)
		if out := g.f.run(t, cli.ExitFailed, q.commandArgs("advance-deferred-goal-continuation", false)...); len(out) != 0 {
			t.Fatal("collision after consume re-dispatched")
		}
		after, e := os.ReadFile(claimPath)
		afterInfo, se := os.Lstat(claimPath)
		if e != nil || se != nil || !bytes.Equal(after, body) || !os.SameFile(independentInfo, afterInfo) {
			t.Fatal("cold/replay changed independent ordinary receipt", e, se)
		}
		q.assertPhysicalGrant(t)
		g.assertCalls(t, 3, 2, 0, 0)
		g.unchangedSource(t, 3)
	}
	t.Log("原同审阅但不同明确决定物理冲突：普通冷读可见，原预授权只 advance_reserved；0 新 B 请求")

	t.Log("真实B组装中断，B Run/HTTP/Step=0；专属预授权消费不重新派发，冷核原 grant AcceptedAt 未刷新")
}
func TestDeferredGoalContinuationV1OriginalExpiryNotRefreshed(t *testing.T) {
	q := prepareDeferredGoal(t, true)
	g := q.g
	q.acceptA(t)
	delay := time.Until(q.decision.ExpiresAt)
	if delay > 11*time.Second {
		t.Fatal("测试期限错误")
	}
	if delay > 0 {
		time.Sleep(delay + 2*time.Millisecond)
	}
	if out := g.f.run(t, cli.ExitFailed, q.commandArgs("advance-deferred-goal-continuation", false)...); len(out) != 0 {
		t.Fatal("原有限授权到期返回部分结果")
	}
	q.assertGrantOnly(t)
	g.assertCalls(t, 3, 2, 0, 0)
	g.unchangedSource(t, 3)
	t.Log("原有限绝对期限之后仍可冷核授权；不得刷新期限或派发B")
}
