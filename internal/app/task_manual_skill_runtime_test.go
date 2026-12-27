package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func manualSkillRuntimeFixtureIntent() workflow.ManualSkillStartIntentV1 {
	digest := func(c string) string { return "sha256:" + strings.Repeat(c, 64) }
	return workflow.ManualSkillStartIntentV1{PreparedRevision: 2, ReviewDigest: digest("a"), Name: "fixture-manual", PackageDigest: digest("b"), SkillSHA256: digest("c"), ContentDigest: digest("d"), SourceDigest: digest("e")}
}

func TestManualSkillFirstDispatchRequiresOriginalRequest(t *testing.T) {
	const tid TaskID = "task_1_AAAAAAAAAAAAAAAAAAAAAA"
	const wid workflow.ID = "wf_reviewed_limit_0123456789012345678901234567890123456789012345678901234567890123"
	intent := manualSkillRuntimeFixtureIntent()
	s := workflow.Snapshot{TaskID: string(tid), WorkflowID: wid, LastSeq: firstDispatchSequence, ResumeIndex: 0, Steps: []workflow.Step{{ID: taskWorkerStepID, State: workflow.StepPending}}, Attempts: map[string][]workflow.Attempt{}}
	original := Service{manualSkillStart: &manualSkillStartRequest{intent: intent, taskID: tid, workflowID: wid}}
	if err := (Service{}).requireManualSkillFirstDispatch(&s); err != nil {
		t.Fatal("ordinary unchanged", err)
	}
	if err := original.requireManualSkillFirstDispatch(&s); !errors.Is(err, ErrManualSkillFirstDispatchUnconfirmed) {
		t.Fatal("request cannot be used without durable intent", err)
	}
	s.ManualSkillStartIntent = &intent
	if err := original.requireManualSkillFirstDispatch(&s); err != nil {
		t.Fatal("same original request", err)
	}
	deny := func(service Service, v workflow.Snapshot) {
		t.Helper()
		if err := service.requireManualSkillFirstDispatch(&v); !errors.Is(err, ErrManualSkillFirstDispatchUnconfirmed) || !errors.Is(err, ErrTaskConflict) {
			t.Fatal("missing original request admitted", err)
		}
	}
	deny(Service{}, s)
	for _, mutate := range []func(*workflow.Snapshot){func(v *workflow.Snapshot) { v.LastSeq++ }, func(v *workflow.Snapshot) { v.Paused = true }, func(v *workflow.Snapshot) { v.Finished = true }, func(v *workflow.Snapshot) { v.ResumeIndex = 1 }, func(v *workflow.Snapshot) { v.TaskID = "different" }, func(v *workflow.Snapshot) { v.WorkflowID = "different" }, func(v *workflow.Snapshot) { v.Steps = nil }, func(v *workflow.Snapshot) { v.GoalWorkerMemoryIntent = &workflow.GoalWorkerMemoryIntentV1{} }} {
		v := s
		mutate(&v)
		deny(original, v)
	}
	other := *original.manualSkillStart
	other.intent.PackageDigest = other.intent.ContentDigest
	deny(Service{manualSkillStart: &other}, s)
	s.Attempts[taskWorkerStepID] = []workflow.Attempt{{Number: 1}}
	if err := (Service{}).requireManualSkillFirstDispatch(&s); err != nil {
		t.Fatal("already reserved attempt uses normal cold binding verification", err)
	}
}

func TestManualSkillCreationLinkExact(t *testing.T) {
	intent := manualSkillRuntimeFixtureIntent()
	wid := workflow.ID("wf_reviewed_limit_0123456789012345678901234567890123456789012345678901234567890123")
	store := &artifact.Store{Root: t.TempDir()}
	good := workflowRunLink{WorkflowID: string(wid), StepID: taskWorkerStepID, MaxModelRequests: 5, ManualSkillStartIntent: &intent}
	encode := func(link workflowRunLink, limit uint64) []byte {
		t.Helper()
		ref, err := storeWorkflowRunLink(&Boot{Artifacts: store}, link)
		if err != nil {
			t.Fatal(err)
		}
		return contract.MustEncodeRedactedJSON(struct {
			TaskRef *contract.Ref `json:"task_ref"`
			Max     uint64        `json:"workflow_max_model_requests"`
		}{&ref, limit})
	}
	if err := verifyManualSkillCreationLink(store, &intent, wid, encode(good, 5)); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*workflowRunLink){func(l *workflowRunLink) { l.ManualSkillStartIntent = nil }, func(l *workflowRunLink) { l.StepID = taskReviewStepID }, func(l *workflowRunLink) { l.WorkflowID = "different" }, func(l *workflowRunLink) { l.MaxModelRequests = 4 }, func(l *workflowRunLink) {
		other := intent
		other.PackageDigest = other.ContentDigest
		l.ManualSkillStartIntent = &other
	}, func(l *workflowRunLink) { l.GoalWorkerMemoryIntent = &workflow.GoalWorkerMemoryIntentV1{} }} {
		v := good
		mutate(&v)
		if err := verifyManualSkillCreationLink(store, &intent, wid, encode(v, 5)); err == nil {
			t.Fatal("wrong original selection link admitted")
		}
	}
	if err := verifyManualSkillCreationLink(store, &intent, wid, encode(good, 0)); err == nil {
		t.Fatal("unbounded run admitted")
	}
}
