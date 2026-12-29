//go:build darwin || linux

package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/decision"
	"github.com/fxbin/yifold/internal/capabilities/memory"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

func TestVerifiedProcedureAssistSelectionB218(t *testing.T) {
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
	if e := os.WriteFile(filepath.Join(scope.Workspace, b200Path), []byte(b200Old+"\n"), 0600); e != nil {
		t.Fatal(e)
	}
	worker := &b200Provider{readPath: b200Path}
	reviewer := &workflowReviewFixture{path: b200Path, output: `{"findings":[]}`}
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
		t.Fatal(e)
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
	scope.Config.Policy.Write = "ask"
	scope.Config.Policy.Exec = "ask"
	trap := Service{NewProvider: func(config.Config) (ports.Provider, error) { t.Fatal("selection assembled Provider"); return nil, nil }}
	makeTarget := func(name string, topic *verifiedExperienceTopicSelectionV1) (*verifiedProcedurePreparedSelectionV1, TaskView) {
		t.Helper()
		target, e := svc.CreateTask(ctx, scope, TaskDefinition{Goal: name, Criteria: []contract.AcceptanceCriterion{criterion}})
		if e != nil {
			t.Fatal(e)
		}
		p, e := svc.PreviewTaskPlanWithWorkerProfile(ctx, scope, target.ID, 0, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		saved, e := svc.SaveTaskPlanWithWorkerProfile(ctx, scope, target.ID, target.Revision, 0, p.Digest, 6, WorkerCapabilityProfileFileEditOnly)
		if e != nil {
			t.Fatal(e)
		}
		a := TaskPlanReviewAnchor{TaskRevision: target.Revision, DefinitionRevision: saved.Revision, Digest: p.Digest}
		ref, e := trap.reviewVerifiedExperienceRecallV1(ctx, scope, q, target.ID, a, "build", topic)
		if e != nil {
			t.Fatal(e)
		}
		proc, e := trap.reviewVerifiedExperienceProcedureV1(ctx, scope, q, target.ID, a, "build", topic, ref, ref.Digest, memory.VerifiedProcedureReadBeforeUpdateV1)
		if e != nil {
			t.Fatal(e)
		}
		c, e := trap.newVerifiedExperienceChoiceV1(ctx, scope, q, target.ID, a, "build", topic, ref, ref.Digest)
		if e != nil {
			t.Fatal(e)
		}
		choice, e := trap.writeVerifiedExperienceChoiceV1(ctx, c)
		if e != nil {
			t.Fatal(e)
		}
		live, e := trap.newVerifiedProcedurePreparedSelectionV1(ctx, scope, q, target.ID, a, "build", topic, ref, proc, proc.Digest, choice)
		if e != nil {
			t.Fatal(e)
		}
		prepared, e := trap.prepareReviewedTaskWorkflowColdV1(ctx, scope, target.ID, a, scope.Config.Fingerprint())
		if e != nil {
			t.Fatal(e)
		}
		return live, prepared
	}
	lp := workspaceLockPath(scope.StateDir, q.Scope.WorkspaceHash)
	tpath := scope.databasePath(q.Scope.WorkspaceHash)
	wpath := workflowDBPath(scope.StateDir, q.Scope.WorkspaceHash)
	equal := func(v TaskView) {
		t.Helper()
		actual, as, e := tasksqlite.ReadColdTask(ctx, tpath, v.ID)
		if e != nil || len(as) != 0 || !reflect.DeepEqual(actual, v.Task) {
			t.Fatal("original prepared Task changed", e)
		}
	}
	// Actual native same original row success, no extra Workflow/Run/artifact.
	live, prepared := makeTarget("synthetic explicit selected target", nil)
	beforeWorkflow, e := os.ReadFile(wpath)
	if e != nil {
		t.Fatal(e)
	}
	before := experienceFilesB121(t, scope.StateDir)
	calls := 0
	choose := func(c context.Context, r verifiedProcedurePreparedReceiptV1, m string) (string, error) {
		calls++
		if _, ok := c.Deadline(); !ok {
			t.Fatal("unbounded review")
		}
		held, e := lock.AcquireExistingPinned(lp, live.lockPin)
		if e != nil {
			t.Fatal("callback ran under workspace lock", e)
		}
		held.Release()
		if r.PreparedRevision != prepared.Revision || string(r.WorkflowID) != prepared.WorkflowBinding.WorkflowID || r.MaterialSHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(m))) || !r.ReviewOnly {
			t.Fatal("wrong reviewed receipt")
		}
		for _, secret := range []string{b200Old, b200New, b200Path, "/usr/bin/grep", criterion.Statement} {
			if strings.Contains(m, secret) {
				t.Fatal("raw source leaked")
			}
		}
		return r.Digest, nil
	}
	out, e := trap.reserveVerifiedProcedureAssistV1(ctx, live, choose)
	if e != nil || !out.Attempted || !out.Reserved || out.Task.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || out.Task.ID != prepared.ID || out.Task.Revision != prepared.Revision+1 || out.Task.WorkflowBinding.WorkflowID != prepared.WorkflowBinding.WorkflowID || out.IntentDigest == "" || !contract.ValidEvidenceDigest(out.SourcePinDigest) || calls != 1 {
		t.Fatal("actual reserved selection", out, e)
	}
	actual, as, e := tasksqlite.ReadColdTask(ctx, tpath, prepared.ID)
	if e != nil || len(as) != 0 || !reflect.DeepEqual(actual, out.Task) {
		t.Fatal("cold original reserved row", e)
	}
	afterWorkflow, e := os.ReadFile(wpath)
	if e != nil || !reflect.DeepEqual(beforeWorkflow, afterWorkflow) {
		t.Fatal("selection wrote workflow", e)
	}
	after := experienceFilesB121(t, scope.StateDir)
	// Exactly one original Task DB changed; every other original object remains.
	if len(before) != len(after) {
		t.Fatal("created new state file")
	}
	taskRel, e := filepath.Rel(scope.StateDir, tpath)
	if e != nil {
		t.Fatal(e)
	}
	for path, prior := range before {
		if path != taskRel && !reflect.DeepEqual(prior, after[path]) {
			t.Fatalf("non-Task state changed %s", filepath.Base(path))
		}
	}
	if _, e = trap.reserveVerifiedProcedureAssistV1(ctx, live, choose); e == nil || calls != 1 {
		t.Fatal("repeat callback")
	}
	if e = actual.AttachWorkflow(); e == nil {
		t.Fatal("generic attach")
	}
	pin, e := os.Lstat(tpath)
	if e != nil {
		t.Fatal(e)
	}
	db, e := tasksqlite.OpenExistingPinned(ctx, tpath, pin)
	if e != nil {
		t.Fatal(e)
	}
	downgraded := prepared.Task
	downgraded.Revision = out.Task.Revision
	if e = db.Commit(ctx, downgraded, nil); e == nil {
		t.Fatal("generic downgrade")
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}

	// The recovered bytes still authenticate the *content*, but the same
	// historical physical source object must survive the reviewed live wait.
	for _, kind := range []string{"run_db", "memory_db", "choice_artifact", "accepted_artifact", "target_definition", "artifact_root", "artifact_prefix"} {
		t.Run("same_bytes_"+kind, func(t *testing.T) {
			current, p := makeTarget("synthetic physical replacement "+kind, nil)
			root := manifestArtifactRoot(scope.StateDir, q.Scope.WorkspaceHash)
			f, e := readAcceptedRunCriterionColdV1(ctx, scope, q)
			if e != nil {
				t.Fatal(e)
			}
			paths := make([]string, 0, len(f.artifactPins))
			for path := range f.artifactPins {
				paths = append(paths, path)
			}
			sort.Strings(paths)
			if len(paths) == 0 {
				t.Fatal("missing actual source artifacts")
			}
			choicePath, e := experienceWorkflowRefPathV1(root, current.choice.Artifact.SHA256)
			if e != nil {
				t.Fatal(e)
			}
			definitionPath, e := experienceWorkflowRefPathV1(root, current.definition.Artifact.SHA256)
			if e != nil {
				t.Fatal(e)
			}
			path := map[string]string{"run_db": filepath.Join(filepath.Dir(tpath), "runs.db"), "memory_db": memoryDBPath(scope.StateDir, q.Scope.WorkspaceHash), "choice_artifact": choicePath, "accepted_artifact": paths[0], "target_definition": definitionPath, "artifact_root": root, "artifact_prefix": filepath.Dir(choicePath)}[kind]
			var restore func()
			result, e := trap.reserveVerifiedProcedureAssistV1(ctx, current, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
				info, e := os.Lstat(path)
				if e != nil {
					t.Fatal(e)
				}
				backup := path + ".b228-original"
				if info.IsDir() {
					entries, e := os.ReadDir(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, backup); e != nil {
						t.Fatal(e)
					}
					if e = os.Mkdir(path, info.Mode().Perm()); e != nil {
						t.Fatal(e)
					}
					for _, entry := range entries {
						if e = os.Rename(filepath.Join(backup, entry.Name()), filepath.Join(path, entry.Name())); e != nil {
							t.Fatal(e)
						}
					}
					restore = func() {
						for _, entry := range entries {
							if e := os.Rename(filepath.Join(path, entry.Name()), filepath.Join(backup, entry.Name())); e != nil {
								t.Fatal(e)
							}
						}
						if e := os.Remove(path); e != nil {
							t.Fatal(e)
						}
						if e := os.Rename(backup, path); e != nil {
							t.Fatal(e)
						}
					}
				} else {
					raw, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, backup); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, raw, info.Mode().Perm()); e != nil {
						t.Fatal(e)
					}
					if e = os.Chtimes(path, info.ModTime(), info.ModTime()); e != nil {
						t.Fatal(e)
					}
					restore = func() {
						if e := os.Remove(path); e != nil {
							t.Fatal(e)
						}
						if e := os.Rename(backup, path); e != nil {
							t.Fatal(e)
						}
					}
				}
				replacement, e := os.Lstat(path)
				if e != nil || os.SameFile(info, replacement) {
					t.Fatal("fixture did not replace original inode", e)
				}
				return r.Digest, nil
			})
			if restore != nil {
				restore()
			}
			if e == nil || result.Attempted || result.Reserved {
				t.Fatal("same-byte physical replacement admitted", kind, result, e)
			}
			equal(p)
		})
	}
	// A real private B127 topic ledger, with exact original accepted source.
	tf := newProjectTopicTestFixtureV1(t)
	member := decision.ProjectMemberV1{WorkspaceID: q.Scope.WorkspaceHash, StateScopeID: q.Scope.StateScopeHash}
	reg, e := decision.NewProjectRegistrationV1(tf.proof.Principal, projectTopicTestDigestV1("2"), 1, []decision.ProjectMemberV1{member})
	if e != nil {
		t.Fatal(e)
	}
	tf.proof.Registration = reg
	tf.proof.Member = member
	tf.topic, e = decision.NewProjectTopicIDV1(reg.ProjectID, projectTopicTestDigestV1("3"))
	if e != nil {
		t.Fatal(e)
	}
	if e = initializeProjectTopicLedgerV1(ctx, tf.origin, tf.scope); e != nil {
		t.Fatal(e)
	}
	ledger := decision.NewLedger()
	refs := []decision.EvidenceRef{{Kind: decision.EvidenceKindJournalEvent, RunID: live.reference.Accepted.ReviewHead.RunID, EventSeq: live.reference.Accepted.ReviewHead.EventSeq, EventHash: strings.TrimPrefix(live.reference.Accepted.ReviewHead.EventHash, "sha256:")}, {Kind: decision.EvidenceKindArtifact, Digest: live.reference.Accepted.EvidenceSHA256}}
	appendTopic := func(prev decision.ProjectTopicHeadV1, prior, action, refID string) (decision.DecisionRecord, decision.ProjectTopicHeadV1) {
		t.Helper()
		now := time.Now().UTC()
		rec, e := ledger.Propose(decision.Proposal{Project: reg.ProjectID, Owner: reg.OwnerID, Kind: decision.KindAuthoritative, Context: "synthetic private context", Decision: "synthetic private decision " + action, Rationale: "synthetic private rationale", Evidence: refs, Now: now, Supersedes: prior})
		if e != nil {
			t.Fatal(e)
		}
		report := decision.EvidenceReport{CheckedAt: now, Resolved: 2}
		for _, r := range rec.Evidence {
			d := r.EventHash
			if d == "" {
				d = r.Digest
			}
			report.Statuses = append(report.Statuses, decision.EvidenceStatus{RecordID: rec.ID, Ref: r, Status: decision.EvidenceResolutionFound, Digest: d})
		}
		b, e := decision.PreviewProjectTopicReviewV1(reg, tf.topic, member, prev, rec, report)
		if e != nil {
			t.Fatal(e)
		}
		h := decision.ProjectTopicHumanReviewV1{BindingDigest: b.Digest, ActorID: reg.OwnerID, Action: action, DecisionRef: refID, At: now}
		tf.sources[rec.ID] = decision.ProjectTopicSourceV1{Candidate: rec, Evidence: report, HumanReview: h}
		_, pr, e := appendProjectTopicLedgerV1(ctx, tf.origin, tf.topic, prev, b, h, tf.scope, tf.source)
		if e != nil {
			t.Fatal(e)
		}
		if action == decision.ActionConfirmed {
			if _, e = ledger.Confirm(rec.ID, decision.HumanApproval{Approver: reg.OwnerID, At: now}); e != nil {
				t.Fatal(e)
			}
		}
		return rec, pr.Head
	}
	record, head := appendTopic(decision.ProjectTopicHeadV1{}, "", decision.ActionConfirmed, projectTopicTestDigestV1("4"))
	var unknownID TaskID
	topic := &verifiedExperienceTopicSelectionV1{origin: tf.origin, topic: tf.topic, head: head, scope: tf.scope, source: tf.source, current: func(c context.Context, id string) (decision.DecisionRecord, error) {
		if unknownID != "" {
			row, _, e := tasksqlite.ReadColdTask(c, tpath, unknownID)
			if e == nil && row.SchemaVersion == task.VerifiedProcedureAssistSchemaVersionV1 {
				return decision.DecisionRecord{}, errors.New("synthetic source unavailable after actual CAS")
			}
		}
		return ledger.Get(id)
	}}

	physicalTopic, physicalTask := makeTarget("synthetic same-byte current topic receipt", topic)
	eventPath := filepath.Join(tf.origin.path, projectTopicEventNameV1(tf.topic, head.Seq))
	originalTopicPin, e := os.Lstat(eventPath)
	if e != nil {
		t.Fatal(e)
	}
	topicResult, e := trap.reserveVerifiedProcedureAssistV1(ctx, physicalTopic, func(c context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
		proof, e := loadProjectTopicScopeV1(c, tf.origin, tf.scope)
		if e != nil {
			t.Fatal(e)
		}
		held, e := acquireProjectTopicLedgerV1(tf.origin, proof)
		if e != nil {
			t.Fatal("topic lock held across callback", e)
		}
		held.held.Release()
		raw, e := os.ReadFile(eventPath)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Rename(eventPath, eventPath+".saved"); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(eventPath, raw, originalTopicPin.Mode().Perm()); e != nil {
			t.Fatal(e)
		}
		if e = os.Chtimes(eventPath, originalTopicPin.ModTime(), originalTopicPin.ModTime()); e != nil {
			t.Fatal(e)
		}
		return r.Digest, nil
	})
	if e2 := os.Remove(eventPath); e2 != nil {
		t.Fatal(e2)
	}
	if e2 := os.Rename(eventPath+".saved", eventPath); e2 != nil {
		t.Fatal(e2)
	}
	if e == nil || topicResult.Attempted || topicResult.Reserved {
		t.Fatal("same-byte physical topic receipt admitted", topicResult, e)
	}
	equal(physicalTask)
	unknown, u := makeTarget("synthetic post-CAS uncertainty", topic)
	unknownID = u.ID
	result, e := trap.reserveVerifiedProcedureAssistV1(ctx, unknown, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
		return r.Digest, nil
	})
	if e == nil || !result.Attempted || result.Reserved || result.IntentDigest == "" {
		t.Fatal("post-CAS unknown concealed", result, e)
	}
	stored, as, e := tasksqlite.ReadColdTask(ctx, tpath, u.ID)
	if e != nil || len(as) != 0 || stored.SchemaVersion != task.VerifiedProcedureAssistSchemaVersionV1 || stored.Revision != u.Revision+1 || stored.WorkflowBinding.WorkflowID != u.WorkflowBinding.WorkflowID {
		t.Fatal("uncertain CAS not retained", e)
	}
	if _, e = trap.reserveVerifiedProcedureAssistV1(ctx, unknown, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
		t.Fatal("unknown retried")
		return r.Digest, nil
	}); e == nil {
		t.Fatal("unknown replay")
	}
	unknownID = ""
	corrected, p := makeTarget("synthetic topic correction during review", topic)
	result, e = trap.reserveVerifiedProcedureAssistV1(ctx, corrected, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
		appendTopic(head, record.ID, decision.ActionRejected, projectTopicTestDigestV1("5"))
		return r.Digest, nil
	})
	if e == nil || result.Attempted || result.Reserved {
		t.Fatal("actual latest correction admitted", result, e)
	}
	equal(p)

	t.Run("post_task_same_inode_mode_drift", func(t *testing.T) {
		saved, e := os.Lstat(tpath)
		if e != nil {
			t.Fatal(e)
		}
		lpinfo, e := os.Lstat(lp)
		if e != nil {
			t.Fatal(e)
		}
		held, e := lock.AcquireExistingPinned(lp, lpinfo)
		if e != nil {
			t.Fatal(e)
		}
		defer held.Release()
		pins := &verifiedProcedureSourcePinsV1{scope: scope, lockPath: lp, taskPath: tpath, lockPin: lpinfo, objects: map[string]verifiedProcedureSourceObjectV1{}}
		defer pins.close()
		if e = pins.add("db", tpath, saved); e != nil || !pins.current(ctx, held, nil) {
			t.Fatal("actual initial post pin", e)
		}
		if e = os.Chmod(tpath, 0400); e != nil {
			t.Fatal(e)
		}
		defer os.Chmod(tpath, saved.Mode().Perm())
		after, e := os.Lstat(tpath)
		if e != nil || !os.SameFile(saved, after) {
			t.Fatal("mode fixture", e)
		}
		if _, _, e = tasksqlite.ReadColdTask(ctx, tpath, out.Task.ID); e != nil {
			t.Fatal("mode fixture should still be structurally readable", e)
		}
		if pins.current(ctx, held, after) {
			t.Fatal("different original mode accepted as legitimate CAS transition")
		}
		fd := pins.objects[tpath].fd
		pins.close()
		if _, e = fd.Stat(); e == nil {
			t.Fatal("retained descriptor leaked")
		}
	})
	for _, name := range []string{"deny", "wrong_digest", "cancel", "stale_prepared", "swapped_lock", "revoked_candidate"} {
		t.Run(name, func(t *testing.T) {
			current, p := makeTarget("synthetic "+name, nil)
			before := experienceFilesB121(t, scope.StateDir)
			called := 0
			result, e := trap.reserveVerifiedProcedureAssistV1(ctx, current, func(_ context.Context, r verifiedProcedurePreparedReceiptV1, _ string) (string, error) {
				called++
				switch name {
				case "deny":
					return "", nil
				case "wrong_digest":
					return projectTopicTestDigestV1("6"), nil
				case "cancel":
					return "", context.Canceled
				case "stale_prepared":
					// Actual same ordinary prepared revision changed by native generic CAS.
					pin, e := os.Lstat(tpath)
					if e != nil {
						t.Fatal(e)
					}
					db, e := tasksqlite.OpenExistingPinned(ctx, tpath, pin)
					if e != nil {
						t.Fatal(e)
					}
					mutated := p.Task
					mutated.UpdatedAt = time.Now().UTC()
					if e = db.Commit(ctx, mutated, nil); e != nil {
						t.Fatal(e)
					}
					if e = db.Close(); e != nil {
						t.Fatal(e)
					}
				case "swapped_lock":
					raw, e := os.ReadFile(lp)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(lp, lp+".saved"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(lp, raw, 0600); e != nil {
						t.Fatal(e)
					}
				case "revoked_candidate":
					if _, e := svc.RevokeMemory(ctx, MemoryRevokeOptions{CandidateID: candidate.ID, Reason: memory.RevokeHumanRequest, Workspace: scope.Workspace, StateDir: scope.StateDir, Config: scope.Config}); e != nil {
						t.Fatal(e)
					}
				}
				return r.Digest, nil
			})
			if e == nil || result.Attempted || result.Reserved || called != 1 {
				t.Fatal("invalid review attempted reservation", result, e)
			}
			if name == "swapped_lock" {
				if e := os.Remove(lp); e != nil {
					t.Fatal(e)
				}
				if e := os.Rename(lp+".saved", lp); e != nil {
					t.Fatal(e)
				}
			}
			if name != "stale_prepared" {
				equal(p)
			}
			if name != "stale_prepared" && name != "revoked_candidate" && !reflect.DeepEqual(before, experienceFilesB121(t, scope.StateDir)) {
				t.Fatal("denied choice wrote state")
			}
			if _, e = trap.reserveVerifiedProcedureAssistV1(ctx, current, func(context.Context, verifiedProcedurePreparedReceiptV1, string) (string, error) {
				t.Fatal("replayed callback")
				return "", errors.New("replay")
			}); e == nil {
				t.Fatal("spent intent replay")
			}
		})
	}
}

func TestVerifiedProcedureSourcePinsB228DescriptorBound(t *testing.T) {
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	p := &verifiedProcedureSourcePinsV1{objects: map[string]verifiedProcedureSourceObjectV1{}}
	defer p.close()
	for i := 0; i <= verifiedProcedureSourceMaxFDsV1; i++ {
		path := filepath.Join(root, fmt.Sprintf("source-%03d", i))
		if e = os.WriteFile(path, []byte("synthetic"), 0600); e != nil {
			t.Fatal(e)
		}
		pin, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		e = p.add("topic_receipt", path, pin)
		if (i < verifiedProcedureSourceMaxFDsV1) != (e == nil) {
			t.Fatalf("descriptor bound %d: %v", i, e)
		}
	}
	if len(p.objects) != verifiedProcedureSourceMaxFDsV1 {
		t.Fatal("FD bound not enforced")
	}
	fds := []*os.File{}
	for _, o := range p.objects {
		fds = append(fds, o.fd)
	}
	p.close()
	for _, f := range fds {
		if _, e = f.Stat(); e == nil {
			t.Fatal("retained FD still open")
		}
	}
}
