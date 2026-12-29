//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

const b200Old = "private_synthetic_before"
const b200New = "private_synthetic_after"
const b200Path = "private-synthetic-target.txt"

type b200Provider struct {
	calls    int
	readPath string
}

func (p *b200Provider) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	p.calls++
	var call *ports.ToolCall
	if p.readPath != "" && p.calls == 1 {
		raw, _ := json.Marshal(map[string]string{"path": p.readPath})
		call = &ports.ToolCall{ID: "read", Name: "read_file", Arguments: raw}
	} else if (p.readPath != "" && p.calls == 2) || (p.readPath == "" && p.calls == 1) {
		raw, _ := json.Marshal(map[string]any{"path": b200Path, "mode": "update", "expected_sha256": fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(b200Old+"\n"))), "replacements": []map[string]string{{"old": b200Old, "new": b200New}}})
		call = &ports.ToolCall{ID: "update", Name: "apply_patch", Arguments: raw}
	}
	if call != nil {
		if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: call}); e != nil {
			return e
		}
	} else {
		if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "synthetic update complete"}); e != nil {
			return e
		}
	}
	return emitTestCompletion(emit)
}

func TestVerifiedExperienceProcedureB200(t *testing.T) {
	for _, mode := range []string{"same_target", "wrong_target_same_bytes", "no_read"} {
		t.Run(mode, func(t *testing.T) {
			ctx := t.Context()
			canonical := func(p string) string {
				v, e := filepath.EvalSymlinks(p)
				if e != nil {
					t.Fatal(e)
				}
				return v
			}
			cfg := workflowExecConfig(nil)
			cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/usr/bin/grep", "-qx", b200New, b200Path}}}
			scope := TaskScope{Workspace: canonical(t.TempDir()), StateDir: canonical(t.TempDir()), Config: cfg}
			if e := os.Chmod(scope.StateDir, 0700); e != nil {
				t.Fatal(e)
			}
			for _, name := range []string{b200Path, "other.txt"} {
				if e := os.WriteFile(filepath.Join(scope.Workspace, name), []byte(b200Old+"\n"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			read := b200Path
			if mode == "wrong_target_same_bytes" {
				read = "other.txt"
			}
			if mode == "no_read" {
				read = ""
			}
			worker := &b200Provider{readPath: read}
			reviewer := &workflowReviewFixture{path: b200Path, output: "{\"findings\":[]}"}
			svc := Service{NewProvider: func(c config.Config) (ports.Provider, error) {
				if c.Tools.VerificationFilesOnly {
					return reviewer, nil
				}
				return worker, nil
			}}
			criterion := contract.AcceptanceCriterion{ID: "build", Statement: "synthetic selected criterion", Required: true, Checks: []string{"check"}}
			original, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "synthetic original update", Criteria: []contract.AcceptanceCriterion{criterion}})
			if e != nil {
				t.Fatal(e)
			}
			started, e := svc.StartTaskWorkflow(ctx, scope, original.ID, TaskWorkflowOptions{Revision: original.Revision})
			if e != nil {
				t.Fatal(e)
			}
			q := acceptedExperienceSelectionB126(t, scope, started)
			completed, e := svc.CompleteTask(ctx, scope, started.ID, started.Revision, q.RunID)
			if e != nil {
				t.Fatal("independent synthetic acceptance did not pass", e)
			}
			selection := TaskMemorySelection{TaskID: completed.ID, Revision: completed.Revision, CriterionID: "build", TTL: time.Hour}
			prev, e := svc.PreviewTaskMemory(ctx, scope, selection)
			if e != nil {
				t.Fatal(e)
			}
			candidate, e := svc.CaptureTaskMemory(ctx, scope, selection, prev.Digest)
			if e != nil {
				t.Fatal(e)
			}
			cold, e := svc.GetTask(ctx, scope, completed.ID)
			if e != nil {
				t.Fatal(e)
			}
			q = acceptedExperienceSelectionB126(t, scope, cold)
			target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: "independent next synthetic update", Criteria: []contract.AcceptanceCriterion{criterion}})
			if e != nil {
				t.Fatal(e)
			}
			plan, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, target.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
			if e != nil {
				t.Fatal(e)
			}
			saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, target.ID, target.Revision, 0, plan.Digest, 6, WorkerCapabilityProfileFileEditOnly)
			if e != nil {
				t.Fatal(e)
			}
			anchor := TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: saved.Revision, Digest: plan.Digest}
			trap := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				t.Fatal("candidate constructed Provider")
				return nil, nil
			}}
			r, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", nil)
			if e != nil {
				t.Fatal("accepted source reference", e)
			}
			before := experienceFilesB121(t, scope.StateDir)
			p, e := trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest, memory.VerifiedProcedureReadBeforeUpdateV1)
			if mode != "same_target" {
				if e == nil {
					t.Fatal("accepted outcome incorrectly proves read-before-update")
				}
				if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
					t.Fatal("failed preview wrote state")
				}
				return
			}
			if e != nil || !p.ReviewOnly || p.Evidence.ReadSucceeded.RunID != string(q.WorkerRunID) || p.Evidence.ProgramVerified.RunID != string(q.ProgramRunID) || p.Evidence.ReviewHead != r.Accepted.ReviewHead {
				t.Fatal("actual procedure", e)
			}
			raw, e := canonicaljson.Marshal(p)
			if e != nil {
				t.Fatal(e)
			}
			for _, v := range []string{b200Old, b200New, b200Path, "/usr/bin/grep", criterion.Statement, "replacements", "arguments"} {
				if bytes.Contains(raw, []byte(v)) {
					t.Fatal("raw source leaked")
				}
			}
			if !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
				t.Fatal("procedure preview wrote state")
			}
			if _, e = trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest, "run_command"); e == nil {
				t.Fatal("unknown recipe")
			}
			if _, e = trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", nil, r, "bad", memory.VerifiedProcedureReadBeforeUpdateV1); e == nil {
				t.Fatal("unreviewed reference")
			}
			// A real B127 correction after explicit topic candidate review invalidates
			// the procedure without copying private decision body or treating old active
			// historical confirmation as current authority.
			f := newProjectTopicTestFixtureV1(t)
			member := decision.ProjectMemberV1{WorkspaceID: q.Scope.WorkspaceHash, StateScopeID: q.Scope.StateScopeHash}
			reg, e := decision.NewProjectRegistrationV1(f.proof.Principal, projectTopicTestDigestV1("2"), 1, []decision.ProjectMemberV1{member})
			if e != nil {
				t.Fatal(e)
			}
			f.proof.Registration = reg
			f.proof.Member = member
			f.topic, e = decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("3"))
			if e != nil {
				t.Fatal(e)
			}
			if e = initializeProjectTopicLedgerV1(ctx, f.origin, f.scope); e != nil {
				t.Fatal(e)
			}
			l := decision.NewLedger()
			refs := []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: r.Accepted.ReviewHead.RunID, EventSeq: r.Accepted.ReviewHead.EventSeq, EventHash: strings.TrimPrefix(r.Accepted.ReviewHead.EventHash, "sha256:")}, {Kind: decision.EvidenceKindArtifact, Digest: r.Accepted.EvidenceSHA256}}
			appendReview := func(prev decision.ProjectTopicHeadV1, prior, text, action, refID string) (decision.DecisionRecord, decision.ProjectTopicHeadV1) {
				t.Helper()
				now := time.Now().UTC()
				rec, e := l.Propose(decision.Proposal{Project: reg.ProjectID, Owner: reg.OwnerID, Kind: decision.KindAuthoritative, Context: "synthetic private context", Decision: text, Rationale: "synthetic private rationale", Evidence: refs, Now: now, Supersedes: prior})
				if e != nil {
					t.Fatal(e)
				}
				report := decision.EvidenceReport{CheckedAt: now, Resolved: 2}
				for _, ref := range rec.Evidence {
					d := ref.EventHash
					if d == "" {
						d = ref.Digest
					}
					report.Statuses = append(report.Statuses, decision.EvidenceStatus{RecordID: rec.ID, Ref: ref, Status: decision.EvidenceResolutionFound, Digest: d})
				}
				b, e := decision.PreviewProjectTopicReviewV1(reg, f.topic, member, prev, rec, report)
				if e != nil {
					t.Fatal(e)
				}
				h := decision.ProjectTopicHumanReviewV1{BindingDigest: b.Digest, ActorID: reg.OwnerID, Action: action, DecisionRef: refID, At: now}
				f.sources[rec.ID] = decision.ProjectTopicSourceV1{Candidate: rec, Evidence: report, HumanReview: h}
				_, p, e := appendProjectTopicLedgerV1(ctx, f.origin, f.topic, prev, b, h, f.scope, f.source)
				if e != nil {
					t.Fatal(e)
				}
				if action == decision.ActionConfirmed {
					if _, e = l.Confirm(rec.ID, decision.HumanApproval{Approver: reg.OwnerID, At: now}); e != nil {
						t.Fatal(e)
					}
				}
				return rec, p.Head
			}
			current, head := appendReview(decision.ProjectTopicHeadV1{}, "", "synthetic private decision", decision.ActionConfirmed, projectTopicTestDigestV1("4"))
			topic := &verifiedExperienceTopicSelectionV1{origin: f.origin, topic: f.topic, head: head, scope: f.scope, source: f.source, current: func(_ context.Context, id string) (decision.DecisionRecord, error) { return l.Get(id) }}
			rt, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, anchor, "build", topic)
			if e != nil {
				t.Fatal(e)
			}
			pt, e := trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", topic, rt, rt.Digest, memory.VerifiedProcedureReadBeforeUpdateV1)
			if e != nil || pt.ReferenceDigest != rt.Digest {
				t.Fatal("topic procedure", e)
			}
			topicRaw, e := canonicaljson.Marshal(pt)
			if e != nil || bytes.Contains(topicRaw, []byte("synthetic private")) {
				t.Fatal("private topic content leaked", e)
			}
			_, _ = appendReview(head, current.ID, "synthetic rejected correction", decision.ActionRejected, projectTopicTestDigestV1("5"))
			if _, e = trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", topic, rt, rt.Digest, memory.VerifiedProcedureReadBeforeUpdateV1); e == nil {
				t.Fatal("superseding topic head did not hold")
			}
			// Actual evidence artifact changes inside this isolated fixture only.
			path, e := experienceWorkflowRefPathV1(manifestArtifactRoot(scope.StateDir, q.Scope.WorkspaceHash), r.Accepted.EvidenceSHA256)
			if e != nil {
				t.Fatal(e)
			}
			originalBytes, e := os.ReadFile(path)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(path, []byte("synthetic tampering"), 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest, memory.VerifiedProcedureReadBeforeUpdateV1); e == nil {
				t.Fatal("changed original evidence")
			}
			if e = os.WriteFile(path, originalBytes, 0600); e != nil {
				t.Fatal(e)
			}
			if _, e = svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}); e != nil {
				t.Fatal(e)
			}
			if _, e = trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, anchor, "build", nil, r, r.Digest, memory.VerifiedProcedureReadBeforeUpdateV1); e == nil {
				t.Fatal("revoked candidate")
			}
		})
	}
}
