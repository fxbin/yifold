//go:build darwin || linux

package app

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// Uses actual original parent/child attachment, actual dedicated seq2 append,
// same native Boot registry and exact original native RunCreated seq1. The
// private p fields are planted only by this isolated fixture, not a production
// hook or cold mint, and no Loop.Run/Provider.Stream is invoked.
type scopedDAGConsentFixtureB176 struct {
	x       dagWorkerFixtureV1
	service Service
	permit  *goalDAGFirstWorkerPermitV1
	boot    *Boot
	started workflow.Event
	first   domain.Event
	intent  *goalDAGScopedConsentIntentV1
	sends   *atomic.Int32
}

func newScopedDAGAttachedFixtureB176(t *testing.T) dagWorkerFixtureV1 {
	t.Helper()
	f := goalDAGWorkerPreviewFixtureV1(t, 2)
	parent, hash, e := f.parent.resolve()
	if e != nil {
		t.Fatal(e)
	}
	// Synthetic roots start private before the original Goal is reviewed; do
	// not fix permissions in production or mutate an already pinned root.
	for _, path := range []string{parent.StateDir, filepath.Join(parent.StateDir, "workspaces"), filepath.Dir(parent.databasePath(hash))} {
		if e = os.Chmod(path, 0700); e != nil {
			t.Fatal(e)
		}
	}
	preview, e := f.svc.PreviewGoalDAGV1(t.Context(), f.parent, f.goal.ID, f.goal.Revision, f.items, 2)
	if e != nil {
		t.Fatal(e)
	}
	at := time.Now().UTC()
	g, e := f.svc.recordGoalDAGGrantV1(t.Context(), f.parent, preview, f.items, goalDAGGrantDecisionV1{GraphDigest: preview.Digest, Principal: "synthetic_operator", ApprovalReceiptDigest: "sha256:" + strings.Repeat("9", 64), AcceptedAt: at, ExpiresAt: at.Add(time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	item := f.items[0]
	claim, e := f.svc.reserveGoalDAGRootWithWitnessV1(t.Context(), f.parent, preview.Plan, g.GrantDigest, item)
	if e != nil {
		t.Fatal(e)
	}
	prep, e := f.svc.prepareGoalDAGRootFromLiveWitnessV1(t.Context(), f.parent, preview.Plan, item, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	token, e := newGoalDAGAttachTokenV1(prep.Task, claim.Witness)
	if e != nil {
		t.Fatal(e)
	}
	attached, e := f.svc.attachGoalDAGRootFromLiveTokenV1(t.Context(), f.parent, preview.Plan, item, token)
	if e != nil || !attached.Attached {
		t.Fatal("actual attachment", e)
	}
	return dagWorkerFixtureV1{f: f, plan: preview.Plan, item: item, token: token, attached: attached}
}
func newScopedDAGConsentFixtureB176(t *testing.T, ttl time.Duration, authenticate scopedPermissionNativeAuthenticateV1) scopedDAGConsentFixtureB176 {
	t.Helper()
	x := newScopedDAGAttachedFixtureB176(t)
	w := x.token.witness
	child := w.child
	intent, e := newGoalDAGScopedConsentIntentV1(x.token, contract.ScopedPermissionSmartV1, []string{"safe.txt"}, contract.ScopedPermissionBudgetV1{MaxActions: 2, MaxPatchBytes: 128, MaxSinglePatchBytes: 128}, ttl, authenticate)
	if e != nil {
		t.Fatal(e)
	}
	if !w.phase.CompareAndSwap(goalDAGLiveAttachedV1, goalDAGLiveDispatchingWorkerV1) {
		t.Fatal("fixture live phase")
	}
	node, ok := goalDAGFindNodeV1(x.plan, x.item.TaskID)
	if !ok {
		t.Fatal("original node")
	}
	workflowPath := workflowDBPath(child.scope.StateDir, child.hash)
	info, e := os.Lstat(workflowPath)
	if e != nil || !os.SameFile(info, child.databaseFiles[1]) {
		t.Fatal("original workflow pin", e)
	}
	chain, e := workflowsqlite.ReadColdWorkflowChainV1(t.Context(), workflowPath, info, child.hash, x.attached.Created.WorkflowID, &x.token.createdHead)
	if e != nil || len(chain.Events) != 1 {
		t.Fatal("original workflow", e)
	}
	raw, e := goalDAGAttachmentDefinitionBytesV1(child, x.attached.Task)
	if e != nil {
		t.Fatal(e)
	}
	var def WorkflowDefinition
	if e = json.Unmarshal(raw, &def); e != nil {
		t.Fatal(e)
	}
	cfg, e := workflowConfiguredNode(child.scope.Config, &def, def.Nodes[0])
	if e != nil {
		t.Fatal(e)
	}
	p := &goalDAGFirstWorkerPermitV1{token: x.token, plan: x.plan, node: node, child: child, current: x.attached.Task, created: x.attached.Created, snapshot: chain.Snapshot, definitionJSON: raw, definition: def, cfg: cfg}
	p.self = p
	p.started.Store(true)
	p.factoryUsed.Store(true)
	p.bindUsed.Store(true)
	s := x.f.svc
	sends := &atomic.Int32{}
	s.NewProvider = func(config.Config) (ports.Provider, error) {
		return goalDAGWorkerFakeV1{check: func(context.Context, ports.ModelRequest) error { sends.Add(1); return errors.New("model forbidden") }}, nil
	}
	boot, e := s.assembleBoot(child.scope.Workspace, child.scope.StateDir, cfg, nil)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = boot.Close() })
	startedBody, e := canonicaljson.Marshal(workflow.StepStartedPayload{StepID: taskWorkerStepID, Attempt: 1, RunID: string(x.token.coords.RunID), CreationEventID: x.token.coords.CreationEventID, ConfigFingerprint: cfg.Fingerprint()})
	if e != nil {
		t.Fatal(e)
	}
	started, e := workflowsqlite.AppendGoalDAGClaimFirstWorkerV1(t.Context(), workflowPath, info, x.token.createdHead, workflow.EventDraft{WorkflowID: x.attached.Created.WorkflowID, WorkspaceHash: child.hash, Type: workflow.EventStepStarted, Payload: startedBody, OccurredAt: time.Now().UTC()}, raw)
	if e != nil {
		t.Fatal(e)
	}
	frozen, e := marshalFrozenRunConfig(cfg, cfg.Fingerprint())
	if e != nil {
		t.Fatal(e)
	}
	configRef, e := boot.Artifacts.Put(frozen, "application/json")
	if e != nil {
		t.Fatal(e)
	}
	link := workflowRunLink{WorkflowID: string(x.attached.Created.WorkflowID), StepID: taskWorkerStepID, MaxModelRequests: chain.Snapshot.GoalDAGClaimIntent.MaxModelRequests}
	ref, e := storeWorkflowRunLink(boot, link)
	if e != nil {
		t.Fatal(e)
	}
	build, e := currentBuildIdentity()
	if e != nil {
		t.Fatal(e)
	}
	body := contract.MustEncodeRedactedJSON(struct {
		domain.RunCreatedPayload
		ConfigRef                contract.Ref  `json:"config_ref"`
		TaskRef                  *contract.Ref `json:"task_ref"`
		WorkflowMaxModelRequests uint64        `json:"workflow_max_model_requests"`
	}{domain.RunCreatedPayload{Task: workflowAgentPrompt(def.Nodes[0].Prompt, nil, nil), Workspace: child.scope.Workspace, ConfigFingerprint: cfg.Fingerprint(), Build: build, SessionID: x.token.coords.SessionID}, configRef, &ref, link.MaxModelRequests})
	first, e := boot.Journal.Append(t.Context(), 0, domain.EventDraft{RunID: x.token.coords.RunID, WorkspaceHash: child.hash, EventID: x.token.coords.CreationEventID, Type: domain.EventRunCreated, Payload: body})
	if e != nil {
		t.Fatal(e)
	}
	return scopedDAGConsentFixtureB176{x, s, p, boot, started, first, intent, sends}
}
func TestGoalDAGScopedConsentBeforeModelB176(t *testing.T) {
	calls := 0
	var f scopedDAGConsentFixtureB176
	f = newScopedDAGConsentFixtureB176(t, time.Minute, func(_ context.Context, r scopedPermissionNativeReviewV1) error {
		calls++
		if f.sends.Load() != 0 || r.Review.ScopeID != string(f.x.plan.GoalID) || r.Review.ScopeRevision != f.x.plan.GoalRevision || len(r.Review.Subjects) != 1 || r.Review.Subjects[0].TaskRevision != f.x.attached.Task.Revision || r.Review.Subjects[0].RunID != string(f.first.RunID) {
			t.Fatal("wrong reviewed subject")
		}
		events, e := f.boot.Journal.Load(t.Context(), f.first.RunID)
		if e != nil || len(events) != 1 || !reflect.DeepEqual(events[0], f.first) {
			t.Fatal("must authenticate at exact first event before RunStarted", e)
		}
		return nil
	})
	p := f.permit
	if e := p.recheckAuthority(t.Context(), f.service); e != nil {
		t.Fatal("fixture live parent/child", e)
	}
	if e := p.checkBoundChain(t.Context(), f.started); e != nil {
		t.Fatal("fixture exact bound chain", e)
	}
	if e := f.boot.workspaceLock.RequireExistingPinned(workspaceLockPath(p.child.scope.StateDir, p.child.hash), f.intent.lockPin); e != nil {
		t.Fatal("fixture held child lock", e)
	}
	if _, e := goalDAGScopedHotJournalV1(p.child); e != nil {
		t.Fatal("fixture hot Journal pins", e)
	}
	if f.boot.Loop.Journal != f.boot.Journal || f.boot.Loop.ConfigFingerprint != p.cfg.Fingerprint() || f.boot.Loop.Tools == nil {
		t.Fatal("fixture native boot loop binding")
	}
	if _, e := scopedPermissionRegistryDigestV1(f.boot.Registry); e != nil {
		t.Fatal("fixture native registry", e)
	}
	if _, e := goalDAGScopedParentDirsV1(p.token.witness.parent); e != nil {
		t.Fatal("fixture parent private directories", e)
	}
	if e := checkRunArtifactReferences([]domain.Event{f.first}, p.child.scope.StateDir, p.child.hash); e != nil {
		t.Fatal("fixture native artifacts", e)
	}
	if e := checkFrozenRunContract([]domain.Event{f.first}, p.child.scope.StateDir, p.child.hash); e != nil {
		t.Fatal("fixture frozen config", e)
	}
	owner, e := issueGoalDAGScopedConsentBeforeModelV1(t.Context(), f.service, f.permit, f.started, f.boot, f.first, f.intent)
	if e != nil || owner == nil || calls != 1 {
		t.Fatal("issue", e, calls)
	}
	parent := f.x.token.witness.parent
	if filepath.Dir(owner.path) != filepath.Dir(parent.scope.databasePath(parent.hash)) {
		t.Fatal("ledger must be original parent scope", owner.path)
	}
	cold, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), owner.path, owner.pin, owner.grant, owner.head)
	if e != nil || len(cold.Events) != 0 || cold.Snapshot.Usage.ConsumedActions != 0 || cold.Snapshot.Usage.Revoked {
		t.Fatal("exact cold issued ledger", e)
	}
	if _, e = issueGoalDAGScopedConsentBeforeModelV1(t.Context(), f.service, f.permit, f.started, f.boot, f.first, f.intent); e == nil || calls != 1 {
		t.Fatal("intent repeated")
	}
	events, e := f.boot.Journal.Load(t.Context(), f.first.RunID)
	if e != nil || len(events) != 1 || f.sends.Load() != 0 {
		t.Fatal("no first send or RunStarted", e)
	}
	if _, e = os.Stat(filepath.Join(f.permit.child.scope.Workspace, "safe.txt")); !os.IsNotExist(e) {
		t.Fatal("effect forbidden", e)
	}
}

func TestGoalDAGScopedConsentBeforeModelB176Denials(t *testing.T) {
	for _, name := range []string{"auth_denied", "auth_late", "parent_task_replaced", "child_lock_replaced", "registry_drift", "native_started_during_auth", "wrong_first", "nonprivate_parent", "occupied_parent_scope", "review_alias"} {
		t.Run(name, func(t *testing.T) {
			calls := 0
			var f scopedDAGConsentFixtureB176
			var occupied string
			ttl := time.Minute
			if name == "auth_late" {
				ttl = 2 * time.Second
			}
			f = newScopedDAGConsentFixtureB176(t, ttl, func(ctx context.Context, r scopedPermissionNativeReviewV1) error {
				calls++
				switch name {
				case "auth_denied":
					return errors.New("user declined")
				case "auth_late":
					<-ctx.Done()
					return nil
				case "parent_task_replaced":
					parent := f.x.token.witness.parent
					path := parent.scope.databasePath(parent.hash)
					raw, e := os.ReadFile(path)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.Rename(path, path+".old"); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(path, raw, 0600); e != nil {
						t.Fatal(e)
					}
				case "child_lock_replaced":
					child := f.permit.child
					path := workspaceLockPath(child.scope.StateDir, child.hash)
					if e := os.Rename(path, path+".old"); e != nil {
						t.Fatal(e)
					}
					if e := os.WriteFile(path, nil, 0600); e != nil {
						t.Fatal(e)
					}
				case "registry_drift":
					f.boot.Registry = scopedConsentRegistryDriftB171{f.boot.Registry}
				case "native_started_during_auth":
					if _, e := f.boot.Journal.Append(ctx, 1, domain.EventDraft{RunID: f.first.RunID, WorkspaceHash: f.first.WorkspaceHash, Type: domain.EventRunStarted, Payload: contract.MustEncodeRedactedJSON(struct {
						Invocation string `json:"invocation"`
					}{domain.NewID(rangeCompactInvocationPrefix)})}); e != nil {
						t.Fatal(e)
					}
				case "occupied_parent_scope":
					g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: "grant_fixture", OwnerScopeDigest: r.OwnerScopeDigest, PrincipalDigest: r.PrincipalDigest, Review: r.Review, ReviewDigest: r.ReviewDigest, ConsentID: "consent_fixture", ConsentProofDigest: r.OwnerScopeDigest, ApprovedAt: time.Now().UTC()}
					name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
					if e != nil {
						t.Fatal(e)
					}
					parent := f.x.token.witness.parent
					occupied = filepath.Join(filepath.Dir(parent.scope.databasePath(parent.hash)), name)
					if e = os.WriteFile(occupied, []byte("existing reservation"), 0600); e != nil {
						t.Fatal(e)
					}
				case "review_alias":
					r.Review.PatchRoots[0].Path = "forged.txt"
					r.Review.Subjects[0].RunID = "forged"
				}
				return nil
			})
			first := f.first
			if name == "wrong_first" {
				first.EventHash = "forged"
			}
			if name == "nonprivate_parent" {
				parent := f.x.token.witness.parent
				if e := os.Chmod(filepath.Dir(parent.scope.databasePath(parent.hash)), 0755); e != nil {
					t.Fatal(e)
				}
			}
			owner, e := issueGoalDAGScopedConsentBeforeModelV1(t.Context(), f.service, f.permit, f.started, f.boot, first, f.intent)
			if name == "review_alias" {
				if e != nil || owner == nil || owner.grant.Review.PatchRoots[0].Path != "safe.txt" || owner.grant.Review.Subjects[0].RunID != string(first.RunID) {
					t.Fatal("canonical review aliased", e)
				}
				return
			}
			if e == nil || owner != nil {
				t.Fatal("accepted denied/changed source", e)
			}
			if name == "wrong_first" || name == "nonprivate_parent" {
				if calls != 0 {
					t.Fatal("invalid source authenticated")
				}
			} else if calls != 1 {
				t.Fatal("expected native callback", calls, e)
			}
			if _, e = issueGoalDAGScopedConsentBeforeModelV1(t.Context(), f.service, f.permit, f.started, f.boot, f.first, f.intent); e == nil {
				t.Fatal("failed intent replayed")
			}
			parent := f.x.token.witness.parent
			paths, e := filepath.Glob(filepath.Join(filepath.Dir(parent.scope.databasePath(parent.hash)), "scoped-permission-v1-*.db"))
			if e != nil {
				t.Fatal(e)
			}
			if name == "occupied_parent_scope" {
				raw, e := os.ReadFile(occupied)
				if e != nil || len(paths) != 1 || paths[0] != occupied || string(raw) != "existing reservation" {
					t.Fatal("existing scope overwritten", e)
				}
			} else if len(paths) != 0 {
				t.Fatal("unexpected grant persisted")
			}
			events, e := f.boot.Journal.Load(t.Context(), f.first.RunID)
			want := 1
			if name == "native_started_during_auth" {
				want = 2
			}
			if e != nil || len(events) != want || f.sends.Load() != 0 {
				t.Fatal("unexpected model/native event", e)
			}
		})
	}
}
