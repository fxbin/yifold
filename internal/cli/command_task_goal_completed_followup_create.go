package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

const completedGoalFollowupCreateActionV1 = "create-reviewed-completed-goal-followup"
const completedGoalFollowupReadActionV1 = "read-completed-goal-followup-creation"

type completedGoalFollowupCreationCLIArgsV1 struct {
	draft, workspace, state, config string
	decision                        app.CompletedGoalFollowupCreateDecisionV1
}

func completedGoalFollowupCreationUsageV1(action string) string {
	base := "Usage: yifold task " + action + " <draft.json> --expect-draft-digest <sha256> --accepted-at <UTC RFC3339Nano> --reason <text>"
	if action == completedGoalFollowupCreateActionV1 {
		base += " --allow-create"
	}
	return base + " --workspace <absolute-directory> --state-dir <absolute-directory> [--config <absolute-file>] --json"
}

func parseCompletedGoalFollowupCreationCLIArgsV1(action string, args []string) (completedGoalFollowupCreationCLIArgsV1, bool) {
	var out, zero completedGoalFollowupCreationCLIArgsV1
	create := action == completedGoalFollowupCreateActionV1
	if !create && action != completedGoalFollowupReadActionV1 {
		return zero, false
	}
	keys := map[string]bool{"--expect-draft-digest": true, "--accepted-at": true, "--reason": true, "--workspace": true, "--state-dir": true, "--config": false}
	values := map[string]string{}
	jsonOutput, consent := false, false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--json" {
			if jsonOutput {
				return zero, false
			}
			jsonOutput = true
			continue
		}
		if arg == "--allow-create" {
			if !create || consent {
				return zero, false
			}
			consent = true
			continue
		}
		if _, ok := keys[arg]; ok {
			if i+1 >= len(args) || values[arg] != "" || args[i+1] == "" || strings.HasPrefix(args[i+1], "-") {
				return zero, false
			}
			i++
			values[arg] = args[i]
			continue
		}
		if out.draft != "" || strings.HasPrefix(arg, "-") {
			return zero, false
		}
		out.draft = arg
	}
	for k, need := range keys {
		if need && values[k] == "" {
			return zero, false
		}
	}
	out.workspace, out.state, out.config = values["--workspace"], values["--state-dir"], values["--config"]
	if !jsonOutput || create != consent || !reviewedSkillAbsolutePath(out.draft) || !reviewedSkillAbsolutePath(out.workspace) || !reviewedSkillAbsolutePath(out.state) || (out.config != "" && !reviewedSkillAbsolutePath(out.config)) {
		return zero, false
	}
	raw, reason, digest := values["--accepted-at"], values["--reason"], values["--expect-draft-digest"]
	at, e := time.Parse(time.RFC3339Nano, raw)
	if e != nil || at.IsZero() || at.UTC().Format(time.RFC3339Nano) != raw || !contract.ValidEvidenceDigest(digest) || !utf8.ValidString(reason) ||
		reason == "" || len(reason) > 512 || strings.TrimSpace(reason) != reason || strings.ContainsFunc(reason, unicode.IsControl) || string(contract.Redact([]byte(reason))) != reason {
		return zero, false
	}
	// For read this reconstructs the original decision identity, not consent to create.
	out.decision = app.CompletedGoalFollowupCreateDecisionV1{DraftDigest: digest, AcceptedAt: at.UTC(), Reason: reason, AllowCreate: true}
	return out, true
}

func (command Command) taskCompletedGoalFollowupCreationV1(ctx context.Context, action string, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, completedGoalFollowupCreationUsageV1(action))
		return ExitOK
	}
	p, ok := parseCompletedGoalFollowupCreationCLIArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, completedGoalFollowupCreationUsageV1(action))
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "original completed Goal follow-up creation unconfirmed; use the exact original draft and creation decision cold read; do not retry or dispatch")
		if ctx.Err() != nil || errors.Is(e, context.Canceled) || errors.Is(e, context.DeadlineExceeded) {
			return ExitCancelled
		}
		return ExitFailed
	}
	create := action == completedGoalFollowupCreateActionV1
	if ctx.Err() != nil || !reviewedSkillDirectory(p.workspace) || !reviewedSkillDirectory(p.state) || (create && p.config != "" && !preparedSkillCLIConfigFile(p.config)) {
		return fail(ctx.Err())
	}
	d, e := app.ReadCompletedGoalFollowupDraftFileV1(p.draft, p.decision.DraftDigest)
	if e != nil {
		return fail(e)
	}
	cfg := config.Defaults()
	if create {
		cfg, e = command.loadConfig(p.workspace, p.config, config.Overrides{})
		if e != nil {
			return fail(e)
		}
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	var v app.CompletedGoalFollowupCreationViewV1
	if create {
		v, e = command.Service.CreateReviewedCompletedGoalFollowupV1(ctx, scope, d, p.decision)
	} else {
		v, e = command.Service.ReadCompletedGoalFollowupCreationV1(ctx, scope, d, p.decision)
	}
	decisionDigest, de := canonicaljson.Fingerprint("yifold.goal.completed-followup-create-decision.v1", p.decision)
	if e != nil || de != nil || ctx.Err() != nil || v.Authorization != "none" || v.DraftDigest != d.Digest || v.SourceParentTaskID != d.SourceParentTaskID || v.SourceResultRevision != d.SourceResultRevision ||
		v.SourceReviewDigest != d.SourceReviewDigest || v.SourceDecisionDigest != d.SourceDecisionDigest || v.SourceAcceptanceDigest != d.SourceAcceptanceDigest ||
		v.WorkspaceHash != d.WorkspaceHash || v.ScopeDigest != d.ScopeDigest || v.ReviewedConfigFingerprint != d.CurrentConfigFingerprint ||
		v.ProposedMaxModelRequests != d.ProposedMaxModelRequests || v.ProposedTotalModelRequests != d.ProposedTotalModelRequests || v.DecisionDigest != decisionDigest {
		return fail(e)
	}
	if create && v.Status != "created" {
		return fail(nil)
	}
	switch v.Status {
	case "unconfirmed":
		if create || v.TaskID != "" || v.CreationReceiptDigest != "" || v.CreatedAt != nil || v.TaskRevision != 0 || v.TaskState != "" {
			return fail(nil)
		}
	case "created", "recorded_initial":
		if create != (v.Status == "created") || v.TaskRevision != 1 || v.TaskState != "active" {
			return fail(nil)
		}
	case "reserved":
		if create || v.TaskRevision != 0 || v.TaskState != "" {
			return fail(nil)
		}
	case "present_current_only":
		if create || v.TaskRevision <= 1 || v.TaskState != "" {
			return fail(nil)
		}
	default:
		return fail(nil)
	}
	if v.Status != "unconfirmed" && (!preparedSkillCLITaskID.MatchString(string(v.TaskID)) || v.TaskID == d.SourceParentTaskID || !contract.ValidEvidenceDigest(v.CreationReceiptDigest) || v.CreatedAt == nil || v.CreatedAt.Location() != time.UTC || v.CreatedAt.Before(p.decision.AcceptedAt) || !v.CreatedAt.Before(p.decision.AcceptedAt.Add(5*time.Minute))) {
		return fail(nil)
	}
	return command.writeJSONOutput("task "+action, v)
}
