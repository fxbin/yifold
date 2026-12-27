package workflow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

// 原 schema1 不应静默消化尚未理解的明确候选首启意图。
func TestManualSkillStartIntentCreationOnlySchema9(t *testing.T) {
	created := goalMemoryIntentFixture()
	created.GoalWorkerMemoryIntent = nil
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(contract.MustEncodeRedactedJSON(created), &fields); err != nil {
		t.Fatal(err)
	}
	fields["manual_skill_start_intent_v1"] = json.RawMessage(`{"prepared_revision":2,"review_digest":"sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","name":"fixture-verified-skill","package_digest":"sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb","skill_sha256":"sha256:cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc","content_digest":"sha256:dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd","source_digest":"sha256:eeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee"}`)
	draft := EventDraft{WorkflowID: ID("wf_reviewed_limit_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"), WorkspaceHash: goalMemoryIntentDigest("1"), Type: EventRunCreated, Payload: contract.MustEncodeRedactedJSON(fields)}
	first, err := NewEvent(draft, 1, "")
	t.Logf("actual creation carrying raw manual skill intent: schema=%d err=%v", first.SchemaVersion, err)
	if err != nil || first.SchemaVersion != ManualSkillStartIntentEventSchemaV1 || SchemaVersion != 1 {
		t.Fatal("明确原手工技能首启意图不能以旧schema1保存或被读取层忽略", err)
	}
	snapshot, err := Project([]Event{first})
	if err != nil || snapshot.ManualSkillStartIntent == nil || snapshot.ManualSkillStartIntent.Name != "fixture-verified-skill" || snapshot.ManualSkillStartIntent.PreparedRevision != 2 || snapshot.GoalWorkerMemoryIntent != nil {
		t.Fatal("原明确手工技能意图未进入权威冷读", err)
	}
}

func manualSkillIntentFixture() RunCreatedPayload {
	p := goalMemoryIntentFixture()
	p.GoalWorkerMemoryIntent = nil
	p.ManualSkillStartIntent = &ManualSkillStartIntentV1{
		PreparedRevision: 2, ReviewDigest: goalMemoryIntentDigest("a"), Name: "fixture-verified-skill",
		PackageDigest: goalMemoryIntentDigest("b"), SkillSHA256: goalMemoryIntentDigest("c"),
		ContentDigest: goalMemoryIntentDigest("d"), SourceDigest: goalMemoryIntentDigest("e"),
	}
	return p
}

func manualSkillIntentDraft(t *testing.T, p RunCreatedPayload) EventDraft {
	t.Helper()
	return EventDraft{WorkflowID: ID("wf_reviewed_limit_" + strings.Repeat("a", 64)), WorkspaceHash: goalMemoryIntentDigest("1"),
		Type: EventRunCreated, Payload: contract.MustEncodeRedactedJSON(p)}
}

func TestManualSkillStartIntentOrdinaryChainAndOldSchemas(t *testing.T) {
	p := manualSkillIntentFixture()
	d := manualSkillIntentDraft(t, p)
	first, err := NewEvent(d, 1, "")
	if err != nil || first.SchemaVersion != 9 {
		t.Fatal("原手工技能创建标记写入失败", err)
	}
	pause := EventDraft{WorkflowID: d.WorkflowID, WorkspaceHash: d.WorkspaceHash, Type: EventWorkflowPaused,
		Payload: payload(t, ControlPayload{Reason: "before first independent dispatch"})}
	next, err := NewEvent(pause, 2, first.EventHash)
	if err != nil || next.SchemaVersion != SchemaVersion {
		t.Fatal("标记后的普通暂停不应变更schema", err)
	}
	snapshot, err := Project([]Event{first, next})
	if err != nil || snapshot.GoalWorkerMemoryIntent != nil || !snapshot.Paused ||
		!reflect.DeepEqual(snapshot.ManualSkillStartIntent, p.ManualSkillStartIntent) || snapshot.LastSeq != 2 {
		t.Fatal("普通后续事件未保持原意图", err)
	}
	// 原B53独立schema8和原无标记/Host创建的1保持其各自序列化形状。
	oldGoal := goalMemoryIntentFixture()
	goal, err := NewEvent(goalMemoryIntentDraft(t, oldGoal), 1, "")
	if err != nil || goal.SchemaVersion != 8 || strings.Contains(string(goal.Payload), manualSkillStartIntentFieldV1) {
		t.Fatal("旧目标参考schema8变更", err)
	}
	goalSnapshot, err := Project([]Event{goal})
	if err != nil || goalSnapshot.ManualSkillStartIntent != nil || !reflect.DeepEqual(goalSnapshot.GoalWorkerMemoryIntent, oldGoal.GoalWorkerMemoryIntent) {
		t.Fatal("旧目标参考投影污染", err)
	}
	legacy := manualSkillIntentFixture()
	legacy.ManualSkillStartIntent = nil
	legacy.HostLaunch = &HostLaunchRecordV1{PreparedRevision: 2, LaunchSHA256: goalMemoryIntentDigest("f")}
	plain, err := NewEvent(goalMemoryIntentDraft(t, legacy), 1, "")
	if err != nil || plain.SchemaVersion != 1 || strings.Contains(string(plain.Payload), manualSkillStartIntentFieldV1) {
		t.Fatal("旧创建schema1变化", err)
	}
	legacySnapshot, err := Project([]Event{plain})
	if err != nil || legacySnapshot.ManualSkillStartIntent != nil || !reflect.DeepEqual(legacySnapshot.HostLaunch, legacy.HostLaunch) {
		t.Fatal("原Host投影污染", err)
	}

	for _, version := range []uint32{0, 1, 2, 3, 4, 5, 6, 7, 8, 10} {
		bad := first
		bad.SchemaVersion = version
		if err := VerifyChain([]Event{goalMemoryIntentRehash(t, bad)}); err == nil {
			t.Fatalf("带手工技能的错误schema%d被接受", version)
		}
	}
	unmarked := plain
	unmarked.SchemaVersion = 9
	if err := VerifyChain([]Event{goalMemoryIntentRehash(t, unmarked)}); err == nil {
		t.Fatal("没有新标记的schema9被接受")
	}
	for _, version := range []uint32{0, 2, 3, 4, 5, 6, 7, 8, 9, 10} {
		bad := next
		bad.SchemaVersion = version
		if err := VerifyChain([]Event{first, goalMemoryIntentRehash(t, bad)}); err == nil {
			t.Fatalf("非schema1普通后续事件%d被接受", version)
		}
	}
	if _, err := NewEvent(d, 2, first.EventHash); err == nil {
		t.Fatal("后续新标记创建被接受")
	}
	forged := first
	forged.Seq = 2
	forged.PrevHash = plain.EventHash
	forged.WorkflowID = plain.WorkflowID
	if err := VerifyChain([]Event{plain, goalMemoryIntentRehash(t, forged)}); err == nil {
		t.Fatal("原无标记历史的后续schema9被接受")
	}
	for v := uint32(0); v < 11; v++ {
		if IsOrdinaryCreationIntentSchema(v) != (v == 8 || v == 9) {
			t.Fatal("专属或未知schema分类污染", v)
		}
	}
}

func TestManualSkillStartIntentStrictIdentityAndShape(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*RunCreatedPayload)
	}{
		{"revision-small", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.PreparedRevision = 1 }},
		{"revision-over", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.PreparedRevision = 1 << 53 }},
		{"name-invalid", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.Name = "Fixture/Skill" }},
		{"name-size", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.Name = strings.Repeat("a", 65) }},
		{"review-digest", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.ReviewDigest = "" }},
		{"package-digest", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.PackageDigest = goalMemoryIntentDigest("0") }},
		{"skill-digest", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.SkillSHA256 = goalMemoryIntentDigest("X") }},
		{"content-digest", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.ContentDigest = "bad" }},
		{"source-digest", func(p *RunCreatedPayload) { p.ManualSkillStartIntent.SourceDigest = "" }},
		{"host-launch", func(p *RunCreatedPayload) {
			p.HostLaunch = &HostLaunchRecordV1{PreparedRevision: 2, LaunchSHA256: goalMemoryIntentDigest("a")}
		}},
		{"goal-intent", func(p *RunCreatedPayload) {
			p.GoalWorkerMemoryIntent = goalMemoryIntentFixture().GoalWorkerMemoryIntent
		}},
		{"task", func(p *RunCreatedPayload) { p.TaskID = "task_foreign" }},
		{"session", func(p *RunCreatedPayload) { p.SessionID = "session_foreign" }},
		{"authorization", func(p *RunCreatedPayload) { p.AuthorizationSource = "builder" }},
		{"def-foreign", func(p *RunCreatedPayload) { p.Definition.ID = DefinitionID("other") }},
		{"def-missing", func(p *RunCreatedPayload) { p.Definition = nil }},
		{"step-attempt", func(p *RunCreatedPayload) { p.Steps[0].MaxAttempts = 2 }},
		{"step-mismatch", func(p *RunCreatedPayload) { p.Steps[1].Kind = StepKindExecute }},
		{"missing-step", func(p *RunCreatedPayload) { p.Steps = p.Steps[:3] }},
		{"retry", func(p *RunCreatedPayload) { p.Steps[2].RetryFrom = "worker" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := manualSkillIntentFixture()
			tc.mutate(&p)
			if _, err := NewEvent(manualSkillIntentDraft(t, p), 1, ""); err == nil {
				t.Fatal("非法手工技能创建被接受")
			}
		})
	}
	d := manualSkillIntentDraft(t, manualSkillIntentFixture())
	for _, id := range []ID{NewID(), "wf_schedule_foreign", "wf_task_parallel_v2_foreign", "wf_reviewed_limit_" + ID(strings.Repeat("0", 64))} {
		bad := d
		bad.WorkflowID = id
		if _, err := NewEvent(bad, 1, ""); err == nil {
			t.Fatal("非有限普通工作流被接受", id)
		}
	}
	raw := string(d.Payload)
	if !strings.Contains(raw, `"prepared_revision":2`) {
		t.Fatal("原fixture缺少标准字段")
	}
	for _, bad := range []string{
		strings.Replace(raw, `"manual_skill_start_intent_v1":`, `"Manual_Skill_Start_Intent_V1":`, 1),
		strings.TrimSuffix(raw, "}") + `,"manual_skill_start_intent_v1":null}`,
		strings.Replace(raw, `"prepared_revision":2`, `"prepared_revision":2.0`, 1),
		strings.Replace(raw, `"prepared_revision":2`, `"prepared_revision":2,"prepared_revision":2`, 1),
		strings.Replace(raw, `"prepared_revision":2`, `"prepared_revision":2,"instructions":"not allowed"`, 1),
		strings.TrimSuffix(raw, "}") + `,"other":"not allowed"}`,
		strings.TrimSuffix(raw, "}") + `,"goal_worker_memory_intent_v1":null}`,
	} {
		x := d
		x.Payload = json.RawMessage(bad)
		if _, err := NewEvent(x, 1, ""); err == nil {
			t.Fatal("非规范手工技能标记被接受")
		}
	}
	bad := d
	bad.Payload = append([]byte(strings.Repeat(" ", MaxManualSkillStartIntentPayloadBytes)), d.Payload...)
	if _, err := NewEvent(bad, 1, ""); err == nil {
		t.Fatal("超限标记被接受")
	}
}

// 从未脱敏的合成原始输入核对新标记的名称边界；不依赖上层先行脱敏。
func TestManualSkillStartIntentRejectsCredentialLikeName(t *testing.T) {
	p := manualSkillIntentFixture()
	p.ManualSkillStartIntent.Name = "sk-" + strings.Repeat("x", 16)
	if !manualSkillIntentName.MatchString(p.ManualSkillStartIntent.Name) ||
		string(contract.Redact([]byte(p.ManualSkillStartIntent.Name))) == p.ManualSkillStartIntent.Name {
		t.Fatal("合成名称夹具必须触发原脱敏规则而非名称字符限制")
	}
	d := manualSkillIntentDraft(t, manualSkillIntentFixture())
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	d.Payload = raw
	if _, err := NewEvent(d, 1, ""); err == nil {
		t.Fatal("新标记接受了合成凭据形名称")
	}
}
