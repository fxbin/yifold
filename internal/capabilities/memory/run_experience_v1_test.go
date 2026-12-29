package memory

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func experienceTestHash(c string) string   { return "sha256:" + strings.Repeat(c, 64) }
func experienceTestCount(n uint64) *uint64 { return &n }

func experienceTestFixture(t *testing.T) (RunExperienceScopeV1, RunExperienceSourceV1, Candidate, []RunExperienceAttemptV1) {
	t.Helper()
	taskID, runID := domain.NewID("task"), string(domain.NewRunID())
	task := &RunExperienceTaskRefV1{TaskID: taskID, TaskRevision: 2}
	scope := RunExperienceScopeV1{Kind: RunExperienceTaskScopeV1, WorkspaceHash: experienceTestHash("a"),
		StateScopeHash: experienceTestHash("b"), ProjectDigest: experienceTestHash("c"), OwnerDigest: experienceTestHash("d"), Task: task}
	ref := func(seq uint64, kind domain.EventType, digest string) EventEvidenceRef {
		return EventEvidenceRef{RunID: runID, EventSeq: seq, EventType: string(kind), EventHash: experienceTestHash(digest)}
	}
	source := RunExperienceSourceV1{RunID: runID, Task: task, Workflow: &RunExperienceWorkflowRefV1{
		WorkflowID: "wf_reviewed_limit_" + strings.Repeat("e", 64), Sequence: 5, EventHash: experienceTestHash("f"),
	}, Created: ref(1, domain.EventRunCreated, "1"), Head: ref(10, domain.EventRunCompleted, "a")}
	finish := ref(4, domain.EventModelResponseFinished, "4")
	attempts := []RunExperienceAttemptV1{
		{AttemptID: string(domain.NewAttemptID()), Started: ref(3, domain.EventModelRequestStarted, "3"), Finished: &finish,
			Usage: &RunExperienceReportedUsageV1{PromptTokens: experienceTestCount(5), CompletionTokens: experienceTestCount(7), TotalTokens: experienceTestCount(12)},
			Transport: &RunExperienceTransportV1{IntentSHA256: experienceTestHash("5"), BodySHA256: experienceTestHash("6"),
				HTTP: &RunExperienceHTTPReceiptV1{ReceiptSHA256: experienceTestHash("7"), Status: 200}}},
		{AttemptID: string(domain.NewAttemptID()), Started: ref(8, domain.EventModelRequestStarted, "8")},
	}
	candidate, err := NewRunOutcomeCandidate(scope.WorkspaceHash, runID, experienceTestHash("2"),
		"completed", "", false, time.Unix(1000, 0).UTC(), time.Hour, []EventEvidenceRef{source.Head, source.Created}, "")
	if err != nil {
		t.Fatal(err)
	}
	return scope, source, candidate, attempts
}

func experienceTestAccepted(scope RunExperienceScopeV1, source RunExperienceSourceV1) RunExperienceAcceptedEvidenceV1 {
	return RunExperienceAcceptedEvidenceV1{WorkspaceHash: scope.WorkspaceHash, Task: *source.Task, Workflow: *source.Workflow,
		ReviewHead: source.Head, CriterionDigest: experienceTestHash("1"), AcceptanceDigest: experienceTestHash("2"), EvidenceSHA256: experienceTestHash("3")}
}

func TestRunExperienceV1StableAndBound(t *testing.T) {
	scope, source, candidate, attempts := experienceTestFixture(t)
	x, err := NewRunExperienceV1(scope, source, &candidate, nil, attempts)
	if err != nil || x.Kind != RunExperienceObservationV1 || x.Outcome != "completed" || x.TrustedVerification || x.Accepted != nil {
		t.Fatal("结构化观察不能凭 Run 完成声称已验收", err)
	}
	y, err := NewRunExperienceV1(scope, source, &candidate, nil, attempts)
	if err != nil || x.ID != y.ID || x.Digest != y.Digest || !x.MatchesScopeV1(scope) {
		t.Fatal("相同来源必须确定性定位", err)
	}
	raw, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	cold, err := DecodeRunExperienceV1(raw)
	if err != nil || cold.Digest != x.Digest || cold.ID != x.ID || cold.ValidateSources(&candidate, nil) != nil {
		t.Fatal("冷读取不能改变原经验或来源", err)
	}
	for _, deny := range []string{"task_prompt_digest", "billing", "cost_usd", "prompt_text", "api_key", "argv", "messages"} {
		if bytes.Contains(raw, []byte(deny)) {
			t.Fatal("经验元数据不应复制额外字段", deny)
		}
	}
	count, err := cold.CountsV1()
	if err != nil || count != (RunExperienceCountsV1{LogicalStarted: 2, LogicalFinished: 1, LogicalResponses: 1, ReportedUsage: 1,
		SendIntentsObserved: 1, HTTPHeadersObserved: 1, TransportUnconfirmed: 1}) {
		t.Fatal("逻辑、报告用量、发送意图及实际观察须独立计数", count, err)
	}
	// 调用方后续篡改输入指针，冻结副本必须保持原事实。
	originalTask := *scope.Task
	scope.Task.TaskRevision++
	*attempts[0].Usage.PromptTokens = 99
	attempts[0].Transport.HTTP.Status = 500
	if x.Validate() != nil || x.Scope.Task.TaskRevision != originalTask.TaskRevision ||
		*x.Attempts[0].Usage.PromptTokens != 5 || x.Attempts[0].Transport.HTTP.Status != 200 || x.MatchesScopeV1(scope) {
		t.Fatal("冻结副本受外部可变引用影响")
	}
	// 不同后续传输观测即使绑定同一原 head，也需不同内容摘要，不能假装相同。
	scope.Task.TaskRevision = originalTask.TaskRevision
	attempts[0].Usage.PromptTokens = experienceTestCount(5)
	changed, err := NewRunExperienceV1(scope, source, &candidate, nil, attempts)
	if err != nil || changed.ID != x.ID || changed.Digest == x.Digest {
		t.Fatal("身份键和元数据内容摘要未分离", err)
	}
}

func TestRunExperienceV1ScopeNoImplicitPromotion(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	x, err := NewRunExperienceV1(scope, source, &c, nil, attempts)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*RunExperienceScopeV1){
		"owner":                 func(s *RunExperienceScopeV1) { s.OwnerDigest = experienceTestHash("e") },
		"workspace":             func(s *RunExperienceScopeV1) { s.WorkspaceHash = experienceTestHash("e") },
		"state":                 func(s *RunExperienceScopeV1) { s.StateScopeHash = experienceTestHash("e") },
		"project":               func(s *RunExperienceScopeV1) { s.ProjectDigest = experienceTestHash("e") },
		"task-revision":         func(s *RunExperienceScopeV1) { v := *s.Task; v.TaskRevision++; s.Task = &v },
		"another-task":          func(s *RunExperienceScopeV1) { v := *s.Task; v.TaskID = domain.NewID("task"); s.Task = &v },
		"project-inherits-task": func(s *RunExperienceScopeV1) { s.Kind = RunExperienceProjectScopeV1; s.Task = nil },
		"team-inherits-task": func(s *RunExperienceScopeV1) {
			s.Kind = RunExperienceTeamScopeV1
			s.Task = nil
			s.TeamDigest = experienceTestHash("e")
		},
		"personal": func(s *RunExperienceScopeV1) { s.Kind = "personal"; s.Task = nil },
	} {
		t.Run(name, func(t *testing.T) {
			changed := scope
			change(&changed)
			if x.MatchesScopeV1(changed) {
				t.Fatal("不得扩大原作用域")
			}
		})
	}
	teamScope := scope
	teamScope.Kind, teamScope.Task, teamScope.TeamDigest = RunExperienceTeamScopeV1, nil, experienceTestHash("e")
	if _, err := NewRunExperienceV1(teamScope, source, &c, nil, attempts); err == nil {
		t.Fatal("团队范围不能借任务来源假装成员资格")
	}
	source.TeamMembershipDigest = experienceTestHash("8")
	team, err := NewRunExperienceV1(teamScope, source, &c, nil, attempts)
	if err != nil || team.ID == x.ID || !team.MatchesScopeV1(teamScope) || team.MatchesScopeV1(scope) {
		t.Fatal("团队来源须独立绑定且不能继承任务范围", err)
	}
	foreign := teamScope
	foreign.TeamDigest = experienceTestHash("a")
	if team.MatchesScopeV1(foreign) {
		t.Fatal("不得扩大团队来源")
	}
}

func TestRunExperienceV1AcceptedExactOrigin(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	proof := experienceTestAccepted(scope, source)
	view, err := NewRunExperienceV1(scope, source, &c, &proof, attempts)
	if err != nil || view.Kind != RunExperienceAcceptedV1 || view.Accepted == nil || view.ValidateSources(&c, &proof) != nil {
		t.Fatal("显式验收引用须匹配原独立 Review", err)
	}
	for name, change := range map[string]func(*RunExperienceAcceptedEvidenceV1){
		"foreign-workspace":     func(p *RunExperienceAcceptedEvidenceV1) { p.WorkspaceHash = experienceTestHash("b") },
		"foreign-task":          func(p *RunExperienceAcceptedEvidenceV1) { p.Task.TaskID = domain.NewID("task") },
		"stale-task":            func(p *RunExperienceAcceptedEvidenceV1) { p.Task.TaskRevision++ },
		"foreign-workflow":      func(p *RunExperienceAcceptedEvidenceV1) { p.Workflow.WorkflowID = domain.NewID("wf") },
		"stale-workflow":        func(p *RunExperienceAcceptedEvidenceV1) { p.Workflow.Sequence++ },
		"wrong-review-run":      func(p *RunExperienceAcceptedEvidenceV1) { p.ReviewHead.RunID = string(domain.NewRunID()) },
		"wrong-review-sequence": func(p *RunExperienceAcceptedEvidenceV1) { p.ReviewHead.EventSeq++ },
		"wrong-review-hash":     func(p *RunExperienceAcceptedEvidenceV1) { p.ReviewHead.EventHash = experienceTestHash("0") },
		"missing-evidence":      func(p *RunExperienceAcceptedEvidenceV1) { p.EvidenceSHA256 = "" },
	} {
		t.Run(name, func(t *testing.T) {
			forged := proof
			change(&forged)
			if _, err := NewRunExperienceV1(scope, source, &c, &forged, attempts); err == nil || view.ValidateSources(&c, &forged) == nil {
				t.Fatal("异源验收引用必须失败关闭")
			}
		})
	}
	differentCriterion := proof
	differentCriterion.CriterionDigest = experienceTestHash("8")
	if view.ValidateSources(&c, &differentCriterion) == nil || view.ValidateSources(&c, nil) == nil {
		t.Fatal("冷复核不得静默替换验收")
	}
	// 失败观察没有验收证据，即使具有合法的 Candidate 结构。
	source.Head.EventType = string(domain.EventRunFailed)
	c.Evidence[0] = source.Head
	c.Outcome, c.FailureClass = "failed", contract.FailureBudgetWallTime
	failed, err := NewRunExperienceV1(scope, source, &c, nil, attempts)
	if err != nil || failed.Kind != RunExperienceObservationV1 || failed.FailureClass != contract.FailureBudgetWallTime {
		t.Fatal("失败必须是观察而非验收", err)
	}
	proof.ReviewHead = source.Head
	if _, err := NewRunExperienceV1(scope, source, &c, &proof, attempts); err == nil {
		t.Fatal("失败的 Run 不能成为已验收证明")
	}
}

func TestRunExperienceV1UnknownIsNotZeroOrCandidate(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	source.Head = attempts[1].Started
	attempts[1].Transport = &RunExperienceTransportV1{IntentSHA256: experienceTestHash("b"),
		BodySHA256: experienceTestHash("c"), HTTP: &RunExperienceHTTPReceiptV1{ReceiptSHA256: experienceTestHash("d"), Status: 0}}
	view, err := NewRunExperienceV1(scope, source, nil, nil, attempts)
	if err != nil || view.Kind != RunExperienceUnknownV1 || view.CandidateID != "" || view.Outcome != "" || view.Accepted != nil {
		t.Fatal("未知 head 不能伪装终态经验", err)
	}
	count, err := view.CountsV1()
	if err != nil || count.LogicalStarted != 2 || count.LogicalFinished != 1 || count.SendIntentsObserved != 2 ||
		count.HTTPHeadersObserved != 1 || count.TransportUnconfirmed != 1 || view.Attempts[1].Usage != nil {
		t.Fatal("HTTP 0 或缺失用量并不证明零花费或未发送", count, err)
	}
	if _, err := NewRunExperienceV1(scope, source, &c, nil, attempts); err == nil || view.ValidateSources(&c, nil) == nil {
		t.Fatal("不能把未知 Run 当作可存储候选")
	}
	if _, err := NewRunExperienceV1(scope, source, nil, nil, attempts[:1]); err == nil {
		t.Fatal("当前模型尝试 head 不得从逻辑尝试列表中消失")
	}
	attempts[1].Transport = nil
	missing, err := NewRunExperienceV1(scope, source, nil, nil, attempts)
	if err != nil || missing.ID != view.ID || missing.Digest == view.Digest {
		t.Fatal("未观测传输和 HTTP 0 不能被归作完全相同证据", err)
	}
	count, err = missing.CountsV1()
	if err != nil || count.SendIntentsObserved != 1 || count.TransportUnconfirmed != 1 {
		t.Fatal("缺失传输不应被计为已确认或零", count, err)
	}
}

func TestRunExperienceV1RejectInvalidAttemptOrCandidate(t *testing.T) {
	for name, change := range map[string]func(*RunExperienceScopeV1, *RunExperienceSourceV1, *Candidate, *[]RunExperienceAttemptV1){
		"foreign-candidate": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			c.WorkspaceHash = experienceTestHash("0")
			c.ID = CandidateID(c.WorkspaceHash, c.RunID)
		},
		"revoked": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			c.Status = StatusRevoked
		},
		"terminal-mismatch": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			c.Evidence[0].EventHash = experienceTestHash("0")
		},
		"duplicate-candidate-anchor": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			c.Evidence = append(c.Evidence, c.Evidence[0])
		},
		"conflicting-candidate-anchor": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			v := c.Evidence[0]
			v.EventHash = experienceTestHash("0")
			c.Evidence = append(c.Evidence, v)
		},
		"candidate-claims-future": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, c *Candidate, _ *[]RunExperienceAttemptV1) {
			v := c.Evidence[0]
			v.EventSeq++
			c.Evidence = append(c.Evidence, v)
		},
		"conflicting-created": func(_ *RunExperienceScopeV1, s *RunExperienceSourceV1, _ *Candidate, _ *[]RunExperienceAttemptV1) {
			s.Created.EventHash = experienceTestHash("0")
		},
		"free-text-owner": func(s *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, _ *[]RunExperienceAttemptV1) {
			s.OwnerDigest = "private user name"
		},
		"free-text-workflow": func(_ *RunExperienceScopeV1, s *RunExperienceSourceV1, _ *Candidate, _ *[]RunExperienceAttemptV1) {
			s.Workflow.WorkflowID = "wf_secret_path"
		},
		"unsafe-sequence": func(_ *RunExperienceScopeV1, s *RunExperienceSourceV1, _ *Candidate, _ *[]RunExperienceAttemptV1) {
			s.Head.EventSeq = 1 << 53
		},
		"duplicate-attempt": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].AttemptID = (*a)[0].AttemptID
		},
		"duplicate-start": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].Started = (*a)[0].Started
		},
		"foreign-start": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].Started.RunID = string(domain.NewRunID())
		},
		"future-start": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].Started.EventSeq = 11
		},
		"finish-before-start": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].Finished.EventSeq = 2
		},
		"duplicate-finish": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			v := *(*a)[0].Finished
			v.EventSeq = 9
			(*a)[0].Finished = &v
			(*a)[1].Finished = &v
		},
		"free-text-attempt": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].AttemptID = "attempt_secret_person"
		},
		"usage-without-finish": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].Usage = &RunExperienceReportedUsageV1{TotalTokens: experienceTestCount(10)}
		},
		"usage-empty": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].Usage = &RunExperienceReportedUsageV1{}
		},
		"usage-inconsistent": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].Usage.TotalTokens = experienceTestCount(1)
		},
		"usage-out-of-bounds": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].Usage.TotalTokens = experienceTestCount(1 << 63)
		},
		"bad-http": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[0].Transport.HTTP.Status = 700
		},
		"duplicate-intent": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			(*a)[1].Transport = (*a)[0].Transport
		},
		"oversized": func(_ *RunExperienceScopeV1, _ *RunExperienceSourceV1, _ *Candidate, a *[]RunExperienceAttemptV1) {
			*a = make([]RunExperienceAttemptV1, RunExperienceMaxAttemptsV1+1)
		},
	} {
		t.Run(name, func(t *testing.T) {
			scope, source, c, attempts := experienceTestFixture(t)
			change(&scope, &source, &c, &attempts)
			if _, err := NewRunExperienceV1(scope, source, &c, nil, attempts); err == nil {
				t.Fatal("invalid input accepted")
			}
		})
	}
}

func TestRunExperienceV1StrictDecodeRejectsUnknownAndTamper(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	x, err := NewRunExperienceV1(scope, source, &c, nil, attempts)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(x)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func([]byte) []byte{
		"unknown-top": func(b []byte) []byte { return append([]byte(`{"private_prompt":"never persist",`), b[1:]...) },
		"duplicate":   func(b []byte) []byte { return append([]byte(`{"version":1,`), b[1:]...) },
		"unknown-nested": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"scope":{`), []byte(`"scope":{"api_key":"never persist",`), 1)
		},
		"alias":          func(b []byte) []byte { return bytes.Replace(b, []byte(`"scope":`), []byte(`"Scope":`), 1) },
		"extra-document": func(b []byte) []byte { return append(append([]byte(nil), b...), []byte("{}")...) },
		"negative-number": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"prompt_tokens":5`), []byte(`"prompt_tokens":-1`), 1)
		},
		"float-number": func(b []byte) []byte {
			return bytes.Replace(b, []byte(`"prompt_tokens":5`), []byte(`"prompt_tokens":5.0`), 1)
		},
		"digest-tamper": func(b []byte) []byte { return bytes.Replace(b, []byte(x.Digest), []byte(experienceTestHash("0")), 1) },
		"scope-tamper": func(b []byte) []byte {
			return bytes.Replace(b, []byte(x.Scope.StateScopeHash), []byte(experienceTestHash("0")), 1)
		},
		"trailing-unknown": func(b []byte) []byte {
			r := append([]byte(nil), b[:len(b)-1]...)
			return append(r, []byte(`,"cost_usd":0}`)...)
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := mutate(raw)
			if bytes.Equal(b, raw) {
				t.Fatal("test did not mutate")
			}
			if _, err := DecodeRunExperienceV1(b); err == nil {
				t.Fatal("non-typed or stale digest accepted")
			}
		})
	}
	// A digest is not a signature: the caller must provide independently verified evidence.
	c.Status = StatusRevoked
	if x.ValidateSources(&c, nil) == nil {
		t.Fatal("revocation must not be revised away")
	}
}

func TestRunExperienceV1FailedLogicalCloseVersusUnknown(t *testing.T) {
	scope, source, candidate, attempts := experienceTestFixture(t)
	// 原尝试显式失败；没有响应结束事件或提供方报告用量。
	failed := *attempts[0].Finished
	failed.EventType = string(domain.EventModelRequestFailed)
	attempts[0].Finished, attempts[0].Usage = &failed, nil
	attempts[0].Transport.HTTP.Status = 429
	source.Head = failed
	unknown, err := NewRunExperienceV1(scope, source, nil, nil, attempts[:1])
	if err != nil || unknown.Kind != RunExperienceUnknownV1 {
		t.Fatal("当前模型请求失败还不是 Run 终态", err)
	}
	count, err := unknown.CountsV1()
	if err != nil || count.LogicalStarted != 1 || count.LogicalFinished != 1 || count.LogicalFailed != 1 ||
		count.LogicalResponses != 0 || count.ReportedUsage != 0 || count.HTTPHeadersObserved != 1 || count.TransportUnconfirmed != 0 {
		t.Fatal("失败关闭与未关闭尝试/传输未知不可混淆", count, err)
	}
	// 独立重试的响应成功，不覆盖原失败或拼接其用量。
	source.Head = candidate.Evidence[0]
	retryFinished := EventEvidenceRef{RunID: source.RunID, EventSeq: 9, EventType: string(domain.EventModelResponseFinished), EventHash: experienceTestHash("9")}
	attempts[1].Finished = &retryFinished
	attempts[1].Usage = &RunExperienceReportedUsageV1{PromptTokens: experienceTestCount(7)}
	view, err := NewRunExperienceV1(scope, source, &candidate, nil, attempts)
	if err != nil {
		t.Fatal(err)
	}
	count, err = view.CountsV1()
	if err != nil || count.LogicalStarted != 2 || count.LogicalFinished != 2 || count.LogicalFailed != 1 ||
		count.LogicalResponses != 1 || count.ReportedUsage != 1 || count.TransportUnconfirmed != 1 ||
		view.Attempts[1].Usage.CompletionTokens != nil || view.Attempts[1].Usage.TotalTokens != nil {
		t.Fatal("保留失败历史和重试成功，部分报告字段仍未知", count, err)
	}
	attempts[0].Usage = &RunExperienceReportedUsageV1{TotalTokens: experienceTestCount(1)}
	if _, err := NewRunExperienceV1(scope, source, &candidate, nil, attempts); err == nil {
		t.Fatal("无原响应报告的失败尝试不得附加用量")
	}
}

func TestRunExperienceV1ExplicitZeroAndMissingUsage(t *testing.T) {
	scope, source, c, attempts := experienceTestFixture(t)
	attempts[0].Usage = &RunExperienceReportedUsageV1{
		PromptTokens: experienceTestCount(0), CompletionTokens: experienceTestCount(0), TotalTokens: experienceTestCount(0),
	}
	zero, err := NewRunExperienceV1(scope, source, &c, nil, attempts)
	if err != nil {
		t.Fatal(err)
	}
	attempts[0].Usage = nil
	missing, err := NewRunExperienceV1(scope, source, &c, nil, attempts)
	if err != nil || zero.ID != missing.ID || zero.Digest == missing.Digest ||
		missing.Attempts[0].Usage != nil || zero.Attempts[0].Usage.TotalTokens == nil || *zero.Attempts[0].Usage.TotalTokens != 0 {
		t.Fatal("明确报告零和缺失用量不得归为同一元数据", err)
	}
	a, ae := zero.CountsV1()
	b, be := missing.CountsV1()
	if ae != nil || be != nil || a.ReportedUsage != 1 || b.ReportedUsage != 0 {
		t.Fatal("实际报告零仍然是一个报告；缺失不算报告")
	}
	changed := zero
	changed.FailureClass = ""
	changed.Digest = experienceTestHash("0")
	if changed.ValidateSources(&c, nil) == nil {
		t.Fatal("来源匹配不能挽救伪造冻结摘要")
	}
}
