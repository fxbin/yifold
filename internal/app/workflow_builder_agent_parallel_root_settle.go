package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/core/agent"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"github.com/fxbin/yifold/internal/runtime/lock"
)

type builderRootSettlementSampleV1 struct {
	reservation workflow.BuilderAgentParallelRootsReservationV1
	index       int
	heads       [2]BuilderAgentParallelRootViewV1
	events      [2][]domain.Event
	projection  domain.RunProjection
	response    string
	budget      agent.ReadOnlyFinalResponseBudget
	deadline    time.Time
}

// Only a real empty, untrusted verification plan, never "verified delivery".
func builderRootEmptyVerificationV1(events []domain.Event, p domain.RunProjection, state, hash string) error {
	raw, e := readLatestVerificationPlan(events, p.LastVerificationSeq, state, hash)
	if e != nil || len(raw) == 0 {
		return errors.Join(workflow.ErrConflict, e)
	}
	expectedCommands, e := agent.FingerprintVerificationCommands(nil)
	if e != nil {
		return e
	}
	var plan struct {
		Version             string            `json:"version"`
		ID                  string            `json:"verification_id"`
		Config              string            `json:"config_fingerprint"`
		Mutation            uint64            `json:"last_mutation_seq"`
		CommandsFingerprint string            `json:"commands_fingerprint"`
		Commands            []json.RawMessage `json:"commands"`
		Acceptance          json.RawMessage   `json:"acceptance"`
	}
	if json.Unmarshal(raw, &plan) != nil || plan.Version != contract.VerificationPlanVersion || plan.ID == "" || plan.Config != p.ConfigFingerprint || plan.Mutation != 0 || plan.CommandsFingerprint != expectedCommands || len(plan.Commands) != 0 || len(plan.Acceptance) != 0 {
		return workflow.ErrConflict
	}
	for _, ev := range events {
		if ev.Type != domain.EventVerificationStarted {
			continue
		}
		var v struct {
			ID                  string `json:"verification_id"`
			CommandsFingerprint string `json:"commands_fingerprint"`
		}
		if json.Unmarshal(ev.Payload, &v) != nil || v.ID != plan.ID || v.CommandsFingerprint != plan.CommandsFingerprint {
			return workflow.ErrConflict
		}
	}
	return nil
}

func builderRootSettlementDeadlineV1(r workflow.BuilderAgentParallelRootsReservationV1, p domain.RunProjection, cfg config.Config, now time.Time) (time.Time, error) {
	wall, e := cfg.WallTime()
	valid, e2 := time.Parse(time.RFC3339Nano, r.Claim.ValidUntil)
	if e != nil || e2 != nil || wall <= 0 || r.Claim.MaxWallSeconds <= 0 || r.Event.OccurredAt.IsZero() || p.CreatedAt.Before(r.Event.OccurredAt) || now.Before(p.UpdatedAt) || now.Before(p.CreatedAt) {
		return time.Time{}, workflow.ErrConflict
	}
	end := r.Event.OccurredAt.Add(time.Duration(r.Claim.MaxWallSeconds) * time.Second)
	for _, candidate := range []time.Time{valid, p.CreatedAt.Add(wall)} {
		if candidate.Before(end) {
			end = candidate
		}
	}
	if !now.Before(end) {
		return time.Time{}, workflow.ErrConflict
	}
	return end, nil
}

// Recovery is deliberately manual-only. A present auto-Join permission (even
// if expired or not yet dispatched) belongs to the original live host. Cold
// settlement never makes that permission usable after a host interruption.
func builderRootManualSettlementAllowedV1(r workflow.BuilderAgentParallelRootsReservationV1) bool {
	return r.Claim.AutoJoin == nil && r.JoinEvent == nil && r.Join == nil && r.DecisionEvent == nil && r.Decision == nil
}

// SettleBuilderAgentParallelRootV1 only records the original already complete
// readonly final turn under the exact original launch, head and lease. It
// never constructs a provider, launches a root, invokes a tool, or starts Join.
func (service Service) SettleBuilderAgentParallelRootV1(ctx context.Context, input WorkflowScope, launch string, run domain.RunID, seq uint64, head string) (BuilderAgentParallelRootsViewV1, error) {
	return service.settleBuilderAgentParallelRoot(ctx, input, launch, run, seq, head, false)
}

// SettleBuilderAgentParallelRootResponseV1 explicitly settles a durable final
// response before the original final turn was closed. It never sends or executes.
func (service Service) SettleBuilderAgentParallelRootResponseV1(ctx context.Context, input WorkflowScope, launch string, run domain.RunID, seq uint64, head string) (BuilderAgentParallelRootsViewV1, error) {
	return service.settleBuilderAgentParallelRoot(ctx, input, launch, run, seq, head, true)
}

func (service Service) settleBuilderAgentParallelRoot(ctx context.Context, input WorkflowScope, launch string, run domain.RunID, seq uint64, head string, fromResponse bool) (out BuilderAgentParallelRootsViewV1, retErr error) {
	if ctx == nil || ctx.Err() != nil || launch == "" || run == "" || seq == 0 || !contract.ValidEvidenceDigest("sha256:"+head) {
		return out, workflow.ErrConflict
	}
	s, e := resolveBuilderParallelScopeV1(input)
	if e != nil || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	cfg, e := builderParallelConfigV1(s.scope.Config)
	if e != nil || len(cfg.Verification.Commands) != 0 || cfg.Verification.AutoAfterPatch {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	store, e := openWorkflowStoreReadOnly(s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	defer store.Close()
	lockPath := workspaceLockPath(s.scope.StateDir, s.hash)
	dbPath := filepath.Join(s.scope.StateDir, "workspaces", safeWorkspaceDir(s.hash), "runs.db")
	li, e := os.Lstat(lockPath)
	if e != nil || !li.Mode().IsRegular() {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	di, e := os.Lstat(dbPath)
	if e != nil || !di.Mode().IsRegular() {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	physical := func() bool {
		l, le := os.Lstat(lockPath)
		d, de := os.Lstat(dbPath)
		return le == nil && de == nil && l.Mode() == li.Mode() && d.Mode() == di.Mode() && os.SameFile(l, li) && os.SameFile(d, di) && s.unchanged()
	}
	sample := func(j ports.Journal) (builderRootSettlementSampleV1, error) {
		var z builderRootSettlementSampleV1
		r, e := store.ReadBuilderAgentParallelRootsV1(ctx, s.hash, launch)
		if e != nil || r.Claim.ScopeDigest != s.digest || r.Claim.ConfigFingerprint != s.scope.Config.Fingerprint() || r.Claim.WorkerConfigFingerprint != cfg.Fingerprint() || !builderRootManualSettlementAllowedV1(r) || !physical() || ctx.Err() != nil {
			return z, errors.Join(workflow.ErrConflict, e)
		}
		seal, e := builderParallelAdmissionV1(s, cfg)
		if e != nil || seal != r.Claim.AdmissionDigest {
			return z, errors.Join(workflow.ErrConflict, e)
		}
		z.reservation = r
		z.index = -1
		for i, c := range r.Claim.Claims {
			ev, e := j.Load(ctx, c.RunID)
			if e != nil || len(ev) == 0 {
				return builderRootSettlementSampleV1{}, errors.Join(workflow.ErrConflict, e)
			}
			v, p, e := validateBuilderParallelRootV1(s, r, i, ev)
			if e != nil || checkRunArtifactReferences(ev, s.scope.StateDir, s.hash) != nil {
				return builderRootSettlementSampleV1{}, errors.Join(workflow.ErrConflict, e)
			}
			z.events[i] = ev
			z.heads[i] = v
			if c.RunID == run {
				if z.index != -1 || v.Status != "run_unconfirmed" || v.Sequence != seq || v.EventHash != head {
					return builderRootSettlementSampleV1{}, workflow.ErrConflict
				}
				z.index = i
				z.projection = p
				if fromResponse {
					z.budget = agent.ReadOnlyFinalResponseBudget{ModelRequests: c.Allowance, MaxTurns: cfg.Budget.MaxTurns, MaxToolCalls: cfg.Budget.MaxToolCalls, MaxInputTokens: cfg.Budget.MaxInputTokens, MaxOutputTokens: cfg.Budget.MaxOutputTokens, MaxCostUSD: cfg.Budget.MaxCostUSD, InputTokenUSD: cfg.Pricing.InputTokenUSD, OutputTokenUSD: cfg.Pricing.OutputTokenUSD}
					z.response, e = agent.RecoverableOpenReadOnlyFinalResponse(ev, z.budget)
				} else {
					z.response, e = agent.RecoverableClosedReadOnlyFinalResponse(ev)
					if e == nil {
						e = builderRootEmptyVerificationV1(ev, p, s.scope.StateDir, s.hash)
					}
				}
				if e != nil {
					return builderRootSettlementSampleV1{}, errors.Join(workflow.ErrConflict, e)
				}
				z.deadline, e = builderRootSettlementDeadlineV1(r, p, cfg, time.Now().UTC())
				if e != nil {
					return builderRootSettlementSampleV1{}, e
				}
			} else if v.Status != "succeeded" {
				return builderRootSettlementSampleV1{}, workflow.ErrConflict
			}
		}
		active, e := j.NonTerminalRuns(ctx, s.hash)
		if e != nil || z.index < 0 || len(active) != 1 || active[0].ID != run || !physical() {
			return builderRootSettlementSampleV1{}, errors.Join(workflow.ErrConflict, e)
		}
		return z, nil
	}
	firstJ, e := openReadOnlyJournalContext(ctx, s.scope.StateDir, s.hash)
	if e != nil {
		return out, e
	}
	before, e := sample(firstJ)
	e = errors.Join(e, firstJ.Close())
	if e != nil {
		return out, e
	}
	lease, e := lock.AcquireExistingPinned(lockPath, li)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, lease.Release()) }()
	if !physical() {
		return out, workflow.ErrConflict
	}
	// Existing-only write connection, no create/migrate or provider Boot.
	j, e := journalsqlite.OpenExistingReadWriteContext(ctx, dbPath, di)
	if e != nil {
		return out, e
	}
	defer func() { retErr = errors.Join(retErr, j.Close()) }()
	fresh, e := sample(j)
	if e != nil || !reflect.DeepEqual(before, fresh) {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	commitCtx, cancel := context.WithDeadline(ctx, fresh.deadline)
	defer cancel()
	if commitCtx.Err() != nil || !physical() || rejectResidentMiniMaxReservedMutationV1(s.scope.StateDir) != nil {
		return out, workflow.ErrConflict
	}
	draft := domain.EventDraft{RunID: run, WorkspaceHash: s.hash, Type: domain.EventRunCompleted, Payload: contract.MustEncodeRedactedJSON(domain.RunCompletedPayload{FinalResponse: fresh.response})}
	var drafts [5]domain.EventDraft
	var verifyObservation func() bool
	if fromResponse {
		ws, hash, e := workspaceFor(s.scope.Workspace, cfg)
		if e != nil || hash != s.hash || !physical() {
			return out, errors.Join(workflow.ErrConflict, e)
		}
		observationView := ws.ObservationView(cfg.Verification.VolatilePaths)
		ob, e := observationView.Observation()
		if e != nil || !physical() || commitCtx.Err() != nil {
			return out, errors.Join(workflow.ErrConflict, e)
		}
		artifactRoot := manifestArtifactRoot(s.scope.StateDir, s.hash)
		canonical, ai, e := reviewedSkillPhysicalDirectory(artifactRoot)
		if e != nil || canonical != artifactRoot || ai.Mode().Perm() != 0o700 || !physical() {
			return out, errors.Join(workflow.ErrConflict, e)
		}
		hashes := filepath.Join(artifactRoot, "sha256")
		canonical, hi, e := reviewedSkillPhysicalDirectory(hashes)
		if e != nil || canonical != hashes || hi.Mode().Perm() != 0o700 || !physical() {
			return out, errors.Join(workflow.ErrConflict, e)
		}
		unchangedArtifacts := func() bool {
			return physical() && builderRootSamePrivateDirectory(artifactRoot, ai) && builderRootSamePrivateDirectory(hashes, hi)
		}
		artifacts := &builderRootNewVerificationArtifact{Store: artifact.Store{Root: artifactRoot, PreviewSize: cfg.Output.MaxPreviewBytes, MaxBytes: cfg.Output.MaxArtifactBytes}, unchanged: unchangedArtifacts}
		drafts, e = agent.PrepareOpenReadOnlyFinalDrafts(fresh.events[fresh.index], fresh.budget, ob, artifacts)
		if e != nil || !unchangedArtifacts() {
			return out, errors.Join(workflow.ErrConflict, e)
		}
		verifyObservation = func() bool {
			current, e := observationView.Observation()
			return e == nil && current == ob && unchangedArtifacts() && artifacts.confirm() && commitCtx.Err() == nil
		}

	} else if e = fresh.projection.ValidateDraft(draft); e != nil {
		return out, e
	}
	// Last sample of exact original immutable claim, admission, both peer/target
	// heads, pinned identity and deadline before the one SQLite exact-head CAS.
	last, e := sample(j)
	if e != nil || !reflect.DeepEqual(fresh, last) || commitCtx.Err() != nil || (fromResponse && !verifyObservation()) {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	var appended []domain.Event
	if fromResponse {
		all, e := j.AppendExactFinalResponseHead(commitCtx, seq, head, drafts)
		if e != nil {
			return out, e
		}
		appended = all[:]
	} else {
		event, e := j.AppendExactHead(commitCtx, seq, head, draft)
		if e != nil {
			return out, e
		}
		appended = []domain.Event{event}
	}
	coldCtx, stop := context.WithTimeout(context.WithoutCancel(ctx), workflowCommitTimeout)
	defer stop()
	target, e := j.Load(coldCtx, run)
	if e != nil || len(target) != len(fresh.events[fresh.index])+len(appended) || !reflect.DeepEqual(target[:len(target)-len(appended)], fresh.events[fresh.index]) || !reflect.DeepEqual(target[len(target)-len(appended):], appended) || !physical() {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	if fromResponse {
		p, e := domain.Replay(target)
		if e != nil || p.State != domain.RunCompleted || p.VerificationSucceeded || p.LastAssistantMessage != fresh.response || builderRootEmptyVerificationV1(target, p, s.scope.StateDir, s.hash) != nil {
			return out, errors.Join(workflow.ErrConflict, e)
		}
	}
	peerID := fresh.heads[1-fresh.index].RunID
	peer, e := j.Load(coldCtx, peerID)
	if e != nil || !reflect.DeepEqual(peer, fresh.events[1-fresh.index]) {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	again, e := store.ReadBuilderAgentParallelRootsV1(coldCtx, s.hash, launch)
	if e != nil || !builderRootManualSettlementAllowedV1(again) || !reflect.DeepEqual(again, fresh.reservation) {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	observed, e := service.ReadBuilderAgentParallelRootsV1(coldCtx, input, launch)
	if e != nil || observed.Status != "roots_succeeded" || observed.Roots[1-fresh.index] != fresh.heads[1-fresh.index] || observed.Roots[fresh.index].RunID != run || observed.Roots[fresh.index].Sequence != seq+uint64(len(appended)) || observed.Roots[fresh.index].EventHash != appended[len(appended)-1].EventHash || observed.Roots[fresh.index].ResponseDigest != workflow.BuilderAgentParallelGoalDigestV1(fresh.response) || !physical() {
		return out, errors.Join(workflow.ErrConflict, e)
	}
	return observed, nil
}

// The selected shard is the digest of the new actual verification plan. Stable
// aliases in the existing private state never become a new write destination.
type builderRootNewVerificationArtifact struct {
	artifact.Store
	unchanged           func() bool
	shard, file         string
	shardInfo, fileInfo os.FileInfo
	ref                 contract.Ref
}

func (a *builderRootNewVerificationArtifact) Put(content []byte, media string) (contract.Ref, error) {
	bad := func() (contract.Ref, error) { return contract.Ref{}, workflow.ErrConflict }
	if a.shard != "" || !a.unchanged() || media != "application/json" {
		return bad()
	}
	digest := sha256.Sum256(contract.RedactJSON(content))
	h := hex.EncodeToString(digest[:])
	a.shard = filepath.Join(a.Root, "sha256", h[:2])
	a.file = filepath.Join(a.shard, h)
	si, e := os.Lstat(a.shard)
	if e == nil {
		canonical, info, e := reviewedSkillPhysicalDirectory(a.shard)
		if e != nil || canonical != a.shard || info.Mode().Perm() != 0o700 || !os.SameFile(si, info) {
			return bad()
		}
	} else if !os.IsNotExist(e) {
		return bad()
	}
	fi, e := os.Lstat(a.file)
	if e == nil && (!fi.Mode().IsRegular() || fi.Mode().Perm() != 0o600) || e != nil && !os.IsNotExist(e) {
		return bad()
	}
	if !a.unchanged() {
		return bad()
	}
	ref, e := a.Store.Put(content, media)
	if e != nil {
		return contract.Ref{}, e
	}
	a.ref = ref
	canonical, info, e := reviewedSkillPhysicalDirectory(a.shard)
	if e != nil || canonical != a.shard || info.Mode().Perm() != 0o700 || si != nil && !os.SameFile(si, info) {
		return bad()
	}
	a.shardInfo = info
	a.fileInfo, e = os.Lstat(a.file)
	if e != nil || !a.fileInfo.Mode().IsRegular() || a.fileInfo.Mode().Perm() != 0o600 || fi != nil && !os.SameFile(fi, a.fileInfo) || ref.SHA256 != "sha256:"+h || !a.unchanged() {
		return bad()
	}
	return ref, nil
}
func (a *builderRootNewVerificationArtifact) confirm() bool {
	if !a.unchanged() || a.shardInfo == nil || a.fileInfo == nil || !builderRootSamePrivateDirectory(a.shard, a.shardInfo) {
		return false
	}
	f, e := os.Lstat(a.file)
	if e != nil || !f.Mode().IsRegular() || f.Mode().Perm() != 0o600 || !os.SameFile(f, a.fileInfo) {
		return false
	}
	_, e = a.Store.OpenBounded(a.ref, 16*1024)
	return e == nil && a.unchanged() && builderRootSamePrivateDirectory(a.shard, a.shardInfo)
}
func (a *builderRootNewVerificationArtifact) OpenBounded(ref contract.Ref, max int64) ([]byte, error) {
	if ref != a.ref || !a.confirm() {
		return nil, workflow.ErrConflict
	}
	return a.Store.OpenBounded(ref, max)
}

func builderRootSamePrivateDirectory(path string, expected os.FileInfo) bool {
	current, e := os.Lstat(path)
	return e == nil && current.IsDir() && current.Mode() == expected.Mode() && current.Mode().Perm() == 0o700 && os.SameFile(current, expected)
}
