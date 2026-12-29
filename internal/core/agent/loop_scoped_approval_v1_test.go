//go:build darwin || linux

package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/policy"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func scopedCoreDigestV1(c string) string { return "sha256:" + strings.Repeat(c, 64) }

type scopedCoreLedgerV1 struct {
	path     string
	pin      workflowsqlite.ScopedPermissionLedgerPinV1
	g        contract.ScopedPermissionGrantV1
	head     contract.ScopedPermissionHeadV1
	deadline time.Time
	barrier  *sync.WaitGroup
}
type scopedCoreHostV1 struct {
	t                  *testing.T
	ledger             *scopedCoreLedgerV1
	head               contract.ScopedPermissionHeadV1
	subject            contract.ScopedPermissionSubjectV1
	gate               *policy.Gate
	journal            *memory.Journal
	root               string
	original           os.FileInfo
	mode               string
	consumes, executes int
}

func (h *scopedCoreHostV1) PrepareScopedPatchV1(ctx context.Context, p ScopedPatchProposalV1) (*ScopedApprovalCandidateV1, error) {
	if h.mode == "unavailable" {
		return nil, errors.New("synthetic ledger unavailable")
	}
	l, e := workflowsqlite.ReadScopedPermissionLedgerV1(ctx, h.ledger.path, h.ledger.pin, h.ledger.g, h.head)
	if e != nil {
		return nil, e
	}
	if l.Snapshot.Usage.Revoked || h.mode == "expired" {
		return nil, errors.New("synthetic consent inactive")
	}
	in := policy.ScopedPermissionPreviewInputV1{Mode: h.ledger.g.Review.Mode, Review: &h.ledger.g.Review, Subject: h.subject, ScopeKind: h.ledger.g.Review.ScopeKind, ScopeID: h.ledger.g.Review.ScopeID, ScopeRevision: h.ledger.g.Review.ScopeRevision, ScopeAnchorDigest: h.ledger.g.Review.ScopeAnchorDigest, ObservedAt: time.Now().UTC(), Usage: l.Snapshot.Usage, ToolName: "apply_patch", Arguments: p.Arguments}
	preview, e := h.gate.PreviewScopedPermissionV1(in)
	if e != nil || !preview.Eligible {
		return nil, e
	}
	h.original, e = os.Lstat(filepath.Join(h.root, p.Path))
	if e != nil && !os.IsNotExist(e) {
		return nil, e
	}
	return &ScopedApprovalCandidateV1{Grant: h.ledger.g, Subject: h.subject, Deadline: h.ledger.deadline, PatchBytes: preview.PatchBytes, ExecutionBindingDigest: scopedCoreDigestV1("7")}, nil
}
func (h *scopedCoreHostV1) ConsumeScopedPatchV1(ctx context.Context, c ScopedApprovalCandidateV1, use contract.ScopedPermissionConsumptionV1) (contract.ScopedPermissionLedgerEventV1, error) {
	h.consumes++
	events, e := h.journal.Load(ctx, domain.RunID(use.Subject.RunID))
	if e != nil || len(events) < 2 || events[len(events)-1].Type != domain.EventScopedApprovalAttemptedV1 || "sha256:"+events[len(events)-1].EventHash != use.AttemptEventHash || "sha256:"+events[len(events)-2].EventHash != use.AskEventHash {
		return contract.ScopedPermissionLedgerEventV1{}, errors.New("synthetic original intent mismatch")
	}
	if h.ledger.barrier != nil {
		h.ledger.barrier.Done()
		h.ledger.barrier.Wait()
	}
	receipt, e := workflowsqlite.ConsumeScopedPermissionLedgerV1(ctx, h.ledger.path, h.ledger.pin, c.Grant, h.head, use)
	if e != nil || !receipt.Confirmed {
		return contract.ScopedPermissionLedgerEventV1{}, errors.Join(errors.New("synthetic consume unconfirmed"), e)
	}
	h.head = receipt.Head
	if h.mode == "unknown" {
		return receipt.Attempted, errors.New("synthetic post-commit acknowledgement lost")
	}
	if h.mode == "wrong-receipt" {
		receipt.Attempted.EventHash = scopedCoreDigestV1("9")
	}
	return receipt.Attempted, nil
}
func (h *scopedCoreHostV1) ExecuteScopedPatchV1(ctx context.Context, x ScopedApprovalEffectV1) (contract.ToolResult, error) {
	h.executes++
	if !boundedApprovalDeadlineCurrentV1(time.Now(), x.Candidate.Deadline, x.Candidate.Grant.Review.ExpiresAt) {
		return contract.ToolResult{}, errors.New("expired physical effect")
	}
	p := x.Proposal
	events, e := h.journal.Load(ctx, p.RunID)
	if e != nil || !reflect.DeepEqual(events[len(events)-1], x.Started) {
		return contract.ToolResult{}, errors.New("starter not durable")
	}
	if h.mode == "revoked-at-effect" {
		r := contract.ScopedPermissionRevocationV1{PrincipalDigest: h.ledger.g.PrincipalDigest, ConsentID: "consent_fixture_revoke", ConsentProofDigest: scopedCoreDigestV1("e")}
		receipt, e := workflowsqlite.RevokeScopedPermissionLedgerV1(ctx, h.ledger.path, h.ledger.pin, h.ledger.g, h.head, r)
		if e != nil || !receipt.Confirmed {
			return contract.ToolResult{}, errors.New("synthetic revoke failed")
		}
		h.head = receipt.Head
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(ctx, h.ledger.path, h.ledger.pin, h.ledger.g, h.head)
	if e != nil || read.Snapshot.Usage.Revoked || read.Snapshot.Head.Hash != x.Consumption.EventHash {
		return contract.ToolResult{}, errors.New("grant no longer current")
	}
	// This fixture is the explicit synthetic physical executor, not registry fallback.
	// Direct simple file under isolated root; refuse symlink/identity drift. Actual
	// production pinned replacement is intentionally a separate App/Runtime lane.
	target := filepath.Join(h.root, p.Path)
	if h.mode == "identity-drift" {
		if e = os.Symlink("elsewhere", target); e != nil {
			return contract.ToolResult{}, e
		}
	}
	info, e := os.Lstat(target)
	if p.Before == "absent" {
		if !os.IsNotExist(e) || h.original != nil {
			return contract.ToolResult{}, errors.New("create identity drift")
		}
	} else {
		if e != nil || info.Mode()&os.ModeSymlink != 0 || !os.SameFile(info, h.original) {
			return contract.ToolResult{}, errors.New("update identity drift")
		}
	}
	w, e := tools.NewWorkspace(h.root, nil, 1024, 100, 4096)
	if e != nil {
		return contract.ToolResult{}, e
	}
	patch := tools.ApplyPatch{Workspace: w}
	plan, e := patch.Plan(p.Arguments)
	if e != nil || plan.Path != p.Path || plan.BeforeHash != p.Before || plan.AfterHash != p.After || max(1, uint64(len(plan.Before)+len(plan.After))) != x.Candidate.PatchBytes {
		return contract.ToolResult{}, errors.New("exact plan drift")
	}
	if p.Before == "absent" {
		f, e := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if e != nil {
			return contract.ToolResult{}, e
		}
		_, e = f.Write(plan.After)
		if e = errors.Join(e, f.Sync(), f.Close()); e != nil {
			return contract.ToolResult{}, e
		}
	} else {
		if e = os.WriteFile(target, plan.After, 0600); e != nil {
			return contract.ToolResult{}, e
		}
	}
	actual, e := os.ReadFile(target)
	if e != nil || scopedApprovalDigestV1(actual) != p.After {
		return contract.ToolResult{}, errors.New("patch output mismatch")
	}
	return contract.ToolSuccess(map[string]string{"path": p.Path, "before_hash": p.Before, "after_hash": p.After}, "synthetic effect", int64(len(actual)), p.After, false), nil
}

type scopedCoreFixtureV1 struct {
	loop    *Loop
	input   RunInput
	host    *scopedCoreHostV1
	root    string
	subject contract.ScopedPermissionSubjectV1
}

func newScopedCoreFixtureV1(t *testing.T, path string, update bool) scopedCoreFixtureV1 {
	t.Helper()
	initial := map[string]string{}
	if update {
		initial[path] = "old"
	}
	root, loop, j, _ := snapshotFixture(t, initial, "ask")
	root, _ = filepath.EvalSymlinks(root)
	loop.ConfigFingerprint = scopedCoreDigestV1("2")
	id := domain.NewRunID()
	input := RunInput{RunID: id, WorkspaceHash: scopedApprovalDigestV1([]byte(root)), Task: "synthetic isolated patch", SessionID: domain.NewID("session")}
	for n, d := range []domain.EventDraft{{RunID: id, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunCreated, Payload: mustJSON(domain.RunCreatedPayload{Task: input.Task, Workspace: root, SessionID: input.SessionID, ConfigFingerprint: loop.ConfigFingerprint})}, {RunID: id, WorkspaceHash: input.WorkspaceHash, Type: domain.EventRunStarted}} {
		if _, e := j.Append(t.Context(), uint64(n), d); e != nil {
			t.Fatal(e)
		}
	}
	raw := json.RawMessage(`{"path":"` + path + `","mode":"create","expected_sha256":"absent","content":"new"}`)
	if update {
		raw = json.RawMessage(`{"path":"` + path + `","mode":"update","expected_sha256":"` + scopedApprovalDigestV1([]byte("old")) + `","replacements":[{"old":"old","new":"new"}]}`)
	}
	loop.Provider = &scriptedProvider{scripts: [][]ports.ModelEvent{{{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: "one", Name: "apply_patch", Arguments: raw}}, {Kind: ports.Done}}, {{Kind: ports.TextDelta, Text: "done"}, {Kind: ports.Done}}}}
	manifest, e := loop.scopedRegistryDigestV1()
	if e != nil {
		t.Fatal(e)
	}
	sub := contract.ScopedPermissionSubjectV1{WorkspaceHash: input.WorkspaceHash, TaskID: domain.NewID("task"), TaskRevision: 1, SessionID: input.SessionID, RunID: string(id), Role: "worker", ConfigFingerprint: loop.ConfigFingerprint, ToolManifestDigest: manifest}
	host := &scopedCoreHostV1{t: t, subject: sub, root: root, journal: j, gate: loop.Gate.(*policy.Gate)}
	loop.ScopedApprovalHostV1 = host
	return scopedCoreFixtureV1{loop, input, host, root, sub}
}
func attachScopedCoreLedgerV1(t *testing.T, fixtures []scopedCoreFixtureV1, allowed string, cap uint64) *scopedCoreLedgerV1 {
	t.Helper()
	now := time.Now()
	review := contract.ScopedPermissionReviewV1{Version: 1, Mode: contract.ScopedPermissionSmartV1, ScopeKind: "goal", ScopeID: "goal_test", ScopeRevision: 1, ScopeAnchorDigest: scopedCoreDigestV1("4"), IssuedAt: now.Add(-time.Second).UTC(), ExpiresAt: now.Add(time.Minute).UTC(), Budget: contract.ScopedPermissionBudgetV1{MaxActions: cap, MaxPatchBytes: 100, MaxSinglePatchBytes: 50}}
	for _, f := range fixtures {
		review.Subjects = append(review.Subjects, f.subject)
		review.PatchRoots = append(review.PatchRoots, contract.ScopedPermissionPatchRootV1{SubjectRunID: f.subject.RunID, Path: allowed})
	}
	d, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := contract.ScopedPermissionGrantV1{Version: 1, GrantID: "grant_synthetic", OwnerScopeDigest: scopedCoreDigestV1("5"), PrincipalDigest: scopedCoreDigestV1("6"), Review: review, ReviewDigest: d, ConsentID: "consent_synthetic", ConsentProofDigest: scopedCoreDigestV1("8"), ApprovedAt: now.UTC()}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(root, 0700); e != nil {
		t.Fatal(e)
	}
	name, e := workflowsqlite.ScopedPermissionLedgerFilenameV1(g)
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(root, name)
	pin, head, e := workflowsqlite.CreateScopedPermissionLedgerV1(t.Context(), path, g)
	if e != nil {
		t.Fatal(e)
	}
	l := &scopedCoreLedgerV1{path: path, pin: pin, g: g, head: head, deadline: now.Add(time.Minute)}
	for _, f := range fixtures {
		f.host.ledger = l
		f.host.head = head
	}
	return l
}
func TestScopedCoreB170ActualSyntheticPatch(t *testing.T) {
	for _, update := range []bool{false, true} {
		f := newScopedCoreFixtureV1(t, "a.txt", update)
		notifications := 0
		f.loop.Hooks = []HookRule{{Event: HookEventNotification, Enabled: true, Actions: []HookAction{{Kind: HookActionQueueFollowup, Content: "notify"}}}}
		f.loop.OnHookActions = func(event HookEvent, _ []HookAction) {
			if event == HookEventNotification {
				notifications++
			}
		}
		attachScopedCoreLedgerV1(t, []scopedCoreFixtureV1{f}, "a.txt", 1)
		if _, e := f.loop.Run(t.Context(), f.input); e != nil {
			t.Fatal(e)
		}
		if notifications != 0 {
			t.Fatal("scoped candidate raised manual notification")
		}
		b, e := os.ReadFile(filepath.Join(f.root, "a.txt"))
		if e != nil || string(b) != "new" || f.host.consumes != 1 || f.host.executes != 1 {
			t.Fatal(string(b), e, f.host.consumes, f.host.executes)
		}
		events, e := f.host.journal.Load(t.Context(), f.input.RunID)
		if e != nil || countEvent(events, domain.EventScopedApprovalAttemptedV1) != 1 || countEvent(events, domain.EventApprovalGrantedScopedV1) != 1 || countEvent(events, domain.EventApprovalGranted) != 0 || countEvent(events, domain.EventOperationStarted) != 1 || countEvent(events, domain.EventRunCompleted) != 1 {
			t.Fatal("incorrect actual journal", events, e)
		}
		if _, e = domain.Replay(events); e != nil {
			t.Fatal(e)
		}
		if update && startedBeforeRef(t, f.host.journal, f.input.RunID) == nil {
			t.Fatal("update lost rollback snapshot")
		}
		l, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), f.host.ledger.path, f.host.ledger.pin, f.host.ledger.g, f.host.head)
		if e != nil || l.Snapshot.Usage.ConsumedActions != 1 {
			t.Fatal(l, e)
		}
	}
}
func TestScopedCoreB170ManualAndHold(t *testing.T) {
	for _, mode := range []string{"outside", "unavailable", "expired", "unknown", "wrong-receipt", "identity-drift", "revoked-at-effect"} {
		t.Run(mode, func(t *testing.T) {
			f := newScopedCoreFixtureV1(t, "a.txt", false)
			allowed := "a.txt"
			if mode == "outside" {
				allowed = "other.txt"
			}
			attachScopedCoreLedgerV1(t, []scopedCoreFixtureV1{f}, allowed, 1)
			f.host.mode = mode
			_, e := f.loop.Run(t.Context(), f.input)
			var ask *ports.WaitingApprovalError
			if mode == "outside" {
				if !errors.As(e, &ask) || f.host.consumes != 0 || f.host.executes != 0 {
					t.Fatal(e)
				}
				return
			}
			if !errors.Is(e, ports.ErrWaitingReconcile) {
				t.Fatal("missing hold", e)
			}
			if mode != "identity-drift" {
				if _, e = os.Lstat(filepath.Join(f.root, "a.txt")); !os.IsNotExist(e) {
					t.Fatal("physical effect unexpectedly happened")
				}
			} else {
				info, e := os.Lstat(filepath.Join(f.root, "a.txt"))
				if e != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Fatal("fixture alias missing")
				}
			}
			events, e := f.host.journal.Load(t.Context(), f.input.RunID)
			if e != nil {
				t.Fatal(e)
			}
			if mode == "unknown" || mode == "wrong-receipt" {
				if events[len(events)-1].Type != domain.EventScopedApprovalAttemptedV1 || f.host.executes != 0 {
					t.Fatal("unknown consume not held")
				}
				p, e := domain.Replay(events)
				if e != nil {
					t.Fatal(e)
				}
				_, e = f.loop.Resume(t.Context(), f.input, ports.Approval{Fingerprint: p.PendingApproval.Fingerprint, Approve: true})
				if !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("generic manual fallback", e)
				}
				if _, e = f.loop.Run(t.Context(), f.input); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("generic Run fallback", e)
				}
				if _, e = f.loop.RunScriptedToolPlan(t.Context(), f.input, ports.Approval{Fingerprint: p.PendingApproval.Fingerprint, Approve: true}, nil); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("scripted fallback", e)
				}
				if _, e = PendingUnstartedOperationRepairs(events); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("generic repair fallback", e)
				}
			}
		})
	}
}
func TestScopedCoreB170ConcurrentSharedCap(t *testing.T) {
	a := newScopedCoreFixtureV1(t, "a.txt", false)
	b := newScopedCoreFixtureV1(t, "a.txt", false)
	l := attachScopedCoreLedgerV1(t, []scopedCoreFixtureV1{a, b}, "a.txt", 1)
	l.barrier = &sync.WaitGroup{}
	l.barrier.Add(2)
	type result struct {
		f scopedCoreFixtureV1
		e error
	}
	ch := make(chan result, 2)
	for _, f := range []scopedCoreFixtureV1{a, b} {
		go func(f scopedCoreFixtureV1) { _, e := f.loop.Run(context.Background(), f.input); ch <- result{f, e} }(f)
	}
	wins := 0
	var winner scopedCoreFixtureV1
	for range 2 {
		r := <-ch
		if r.e == nil {
			wins++
			winner = r.f
		} else if !errors.Is(r.e, ports.ErrWaitingReconcile) {
			t.Fatal(r.e)
		}
	}
	if wins != 1 || a.host.executes+b.host.executes != 1 {
		t.Fatal("shared cap overspent", wins, a.host.executes, b.host.executes)
	}
	read, e := workflowsqlite.ReadScopedPermissionLedgerV1(t.Context(), l.path, l.pin, l.g, winner.host.head)
	if e != nil || read.Snapshot.Usage.ConsumedActions != 1 {
		t.Fatal(read, e)
	}
}

func TestScopedCoreB170HardDenyAndNoHost(t *testing.T) {
	for _, mode := range []string{"deny", "no-host"} {
		t.Run(mode, func(t *testing.T) {
			f := newScopedCoreFixtureV1(t, "a.txt", false)
			attachScopedCoreLedgerV1(t, []scopedCoreFixtureV1{f}, "a.txt", 1)
			if mode == "deny" {
				f.host.gate.WriteMode = policy.Deny
			} else {
				f.loop.ScopedApprovalHostV1 = nil
			}
			_, e := f.loop.Run(t.Context(), f.input)
			if mode == "no-host" {
				var ask *ports.WaitingApprovalError
				if !errors.As(e, &ask) {
					t.Fatal(e)
				}
			}
			if f.host.consumes != 0 || f.host.executes != 0 {
				t.Fatal("scope bypassed hard deny or missing host")
			}
			if _, e = os.Lstat(filepath.Join(f.root, "a.txt")); !os.IsNotExist(e) {
				t.Fatal("unexpected file")
			}
		})
	}
}

type scopedAppendFaultJournalV1 struct {
	*memory.Journal
	target domain.EventType
	post   bool
}

func (j scopedAppendFaultJournalV1) Append(ctx context.Context, expected uint64, d domain.EventDraft) (domain.Event, error) {
	hit := d.Type == j.target
	if hit && d.Type == domain.EventPolicyDecided {
		hit = strings.Contains(string(d.Payload), domain.ScopedApprovalRuleV1)
	}
	if hit && !j.post {
		return domain.Event{}, errors.New("synthetic append loss before commit")
	}
	ev, e := j.Journal.Append(ctx, expected, d)
	if hit && e == nil {
		return ev, errors.New("synthetic append ack lost after commit")
	}
	return ev, e
}
func TestScopedCoreB170CrashReceiptAndPolicyHolds(t *testing.T) {
	for _, target := range []domain.EventType{domain.EventApprovalGrantedScopedV1, domain.EventPolicyDecided, domain.EventOperationStarted} {
		for _, post := range []bool{false, true} {
			t.Run(string(target)+map[bool]string{false: "-before", true: "-after"}[post], func(t *testing.T) {
				f := newScopedCoreFixtureV1(t, "a.txt", false)
				attachScopedCoreLedgerV1(t, []scopedCoreFixtureV1{f}, "a.txt", 1)
				f.loop.Journal = scopedAppendFaultJournalV1{f.host.journal, target, post}
				if _, e := f.loop.Run(t.Context(), f.input); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("crash did not hold", e)
				}
				if f.host.consumes != 1 || f.host.executes != 0 {
					t.Fatal("operation dispatched after unknown append")
				}
				if _, e := os.Lstat(filepath.Join(f.root, "a.txt")); !os.IsNotExist(e) {
					t.Fatal("unexpected patch")
				}
				events, e := f.host.journal.Load(t.Context(), f.input.RunID)
				if e != nil {
					t.Fatal(e)
				}
				p, e := domain.Replay(events)
				if e != nil {
					t.Fatal(e)
				}
				if _, ok := p.ScopedApprovalHeldV1(); !ok {
					t.Fatal("lost hold", p)
				}
				f.loop.Journal = f.host.journal
				if _, e = f.loop.Resume(t.Context(), f.input, ports.Approval{Approve: true, Fingerprint: scopedCoreDigestV1("a")}); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("generic manual resumed unknown", e)
				}
				if _, e = f.loop.Run(t.Context(), f.input); !errors.Is(e, ports.ErrWaitingReconcile) {
					t.Fatal("generic run resumed unknown", e)
				}
				after, e := f.host.journal.Load(t.Context(), f.input.RunID)
				if e != nil || !reflect.DeepEqual(after, events) {
					t.Fatal("generic retry mutated held journal")
				}
			})
		}
	}
}
