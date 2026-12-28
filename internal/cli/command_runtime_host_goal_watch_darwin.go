//go:build darwin

// 原 V3 Goal 授权仅经一次明确后台请求、固定自身程序与私有原目录句柄交接。
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
	"golang.org/x/sys/unix"
)

const goalWatchChildVersionV1 = "YIFOLD_GOAL_WATCH_CHILD_FDS_V1"

type goalWatchArgsV1 struct {
	review, reviewDigest, grant, launch, workspace, state, config string
}

func goalWatchUsageV1(action string) string {
	suffix := " [--launch-digest <sha256>]"
	if action == "goal-watch-start" {
		suffix = " --allow-background-goal-watch"
	}
	if action == "goal-watch-stop" {
		suffix = " --launch-digest <sha256> --allow-stop-background-goal-watch"
	}
	if action == "goal-watch-takeover" {
		suffix = " --launch-digest <sha256> --allow-stopped-goal-watch-takeover"
	}
	return "Usage: yifold runtime-host service " + action + " <original-v3-review.json> --expect-review-digest <sha256> --confirm-grant-digest <sha256>" + suffix + " --workspace <absolute> --state-dir <absolute> --config <absolute> --json"
}
func parseGoalWatchArgsV1(action string, args []string) (p goalWatchArgsV1, ok bool) {
	start, stop, takeover := action == "goal-watch-start", action == "goal-watch-stop", action == "goal-watch-takeover"
	if (!start && !stop && !takeover && action != "goal-watch-status") || len(args) == 0 || !reviewedSkillAbsolutePath(args[0]) {
		return p, false
	}
	p.review = args[0]
	vals := map[string]string{}
	seen := map[string]bool{}
	for i := 1; i < len(args); i++ {
		k := args[i]
		if seen[k] {
			return p, false
		}
		seen[k] = true
		switch k {
		case "--json":
			continue
		case "--allow-background-goal-watch":
			if !start {
				return p, false
			}
			continue
		case "--allow-stop-background-goal-watch":
			if !stop {
				return p, false
			}
			continue
		case "--allow-stopped-goal-watch-takeover":
			if !takeover {
				return p, false
			}
			continue
		case "--launch-digest":
			if start {
				return p, false
			}
		case "--expect-review-digest", "--confirm-grant-digest", "--workspace", "--state-dir", "--config":
		default:
			return p, false
		}
		i++
		if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "--") {
			return p, false
		}
		vals[k] = args[i]
	}
	p.reviewDigest, p.grant, p.launch = vals["--expect-review-digest"], vals["--confirm-grant-digest"], vals["--launch-digest"]
	p.workspace, p.state, p.config = vals["--workspace"], vals["--state-dir"], vals["--config"]
	if !seen["--json"] || start != seen["--allow-background-goal-watch"] || stop != seen["--allow-stop-background-goal-watch"] || takeover != seen["--allow-stopped-goal-watch-takeover"] || !contract.ValidEvidenceDigest(p.reviewDigest) || !contract.ValidEvidenceDigest(p.grant) || ((stop || takeover) && !contract.ValidEvidenceDigest(p.launch) || p.launch != "" && !contract.ValidEvidenceDigest(p.launch)) || !reviewedSkillAbsolutePath(p.workspace) || !reviewedSkillAbsolutePath(p.state) || !reviewedSkillAbsolutePath(p.config) {
		return p, false
	}
	return p, true
}
func goalWatchReviewFileV1(path, expected string) (app.GoalSequenceContinuationReviewV3, *os.File, error) {
	var z app.GoalSequenceContinuationReviewV3
	if !preparedSkillCLIConfigFile(path) {
		return z, nil, app.ErrTaskConflict
	}
	before, e := os.Lstat(path)
	if e != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > goalDeferredReviewMaxBytes {
		return z, nil, app.ErrTaskConflict
	}
	f, e := os.Open(path)
	if e != nil {
		return z, nil, e
	}
	fail := func() (app.GoalSequenceContinuationReviewV3, *os.File, error) {
		_ = f.Close()
		return z, nil, app.ErrTaskConflict
	}
	opened, e := f.Stat()
	if e != nil || !os.SameFile(before, opened) {
		return fail()
	}
	r, e := goalWatchReadReviewFDV1(f, expected)
	after, ae := os.Lstat(path)
	if e != nil || ae != nil || !os.SameFile(before, after) || after.Mode() != before.Mode() || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		return fail()
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		return fail()
	}
	return r, f, nil
}
func goalWatchReadReviewFDV1(f *os.File, expected string) (app.GoalSequenceContinuationReviewV3, error) {
	var z app.GoalSequenceContinuationReviewV3
	if f == nil {
		return z, app.ErrTaskConflict
	}
	before, e := f.Stat()
	if e != nil || !before.Mode().IsRegular() || before.Size() <= 0 || before.Size() > goalDeferredReviewMaxBytes {
		return z, app.ErrTaskConflict
	}
	raw, e := io.ReadAll(io.LimitReader(f, int64(goalDeferredReviewMaxBytes)+1))
	after, ae := f.Stat()
	if e != nil || ae != nil || int64(len(raw)) != before.Size() || !os.SameFile(before, after) || before.Size() != after.Size() || before.Mode() != after.Mode() || !before.ModTime().Equal(after.ModTime()) {
		return z, app.ErrTaskConflict
	}
	r, ok := decodeGoalSequenceReviewV3(raw, expected)
	if !ok {
		return z, app.ErrTaskConflict
	}
	return r, nil
}

type goalWatchChildRequestV1 struct {
	Nonce        string `json:"nonce"`
	Workspace    string `json:"workspace"`
	StateDir     string `json:"state_dir"`
	ConfigPath   string `json:"config_path"`
	ReviewDigest string `json:"review_digest"`
	GrantDigest  string `json:"grant_digest"`
	LaunchDigest string `json:"launch_digest"`
}

func (command Command) runtimeHostGoalWatch(ctx context.Context, action string, args []string) int {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, goalWatchUsageV1(action))
		return ExitOK
	}
	p, ok := parseGoalWatchArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, goalWatchUsageV1(action))
		return ExitUsage
	}
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, "original goal background watch not confirmed; read original grant; do not retry unknown")
		if e == nil {
			return ExitFailed
		}
		return exitFor(e)
	}
	r, review, e := goalWatchReviewFileV1(p.review, p.reviewDigest)
	if e != nil {
		return fail(e)
	}
	defer review.Close()
	// Status/stop observe the original physical scope and grant; no key or
	// current provider configuration is needed to stop an old observer.
	cfg := config.Defaults()
	if action == "goal-watch-start" || action == "goal-watch-takeover" {
		if !preparedSkillCLIConfigFile(p.config) {
			return fail(nil)
		}
		cfg, e = command.loadConfig(p.workspace, p.config, config.Overrides{})
		if e != nil {
			return fail(e)
		}
	}
	scope := app.TaskScope{Workspace: p.workspace, StateDir: p.state, Config: cfg}
	var receipt app.GoalWatchReceiptV1
	switch action {
	case "goal-watch-takeover":
		// This is a new explicit foreground observation only after the exact
		// stopped original launch; it does not create another child.
		v, runErr := command.Service.TakeOverStoppedGoalWatchV1(ctx, scope, r, p.grant, p.launch, p.config, app.GoalSequenceContinuationWatchOptionsV2{OnWaiting: func(id app.TaskID) {
			fmt.Fprintln(command.Stderr, "waiting for exact original Task acceptance:", id)
		}})
		var waiting *ports.WaitingApprovalError
		if !errors.As(runErr, &waiting) || waiting == nil || v.ID == "" || ctx.Err() != nil {
			return fail(runErr)
		}
		// Match the ordinary V3 foreground output guard: independently recold
		// the original foreground takeover fact, all original claims, and the
		// exact final waiting approval before reporting it to the operator.
		observed, e := command.Service.ReadGoalWatchV1(ctx, scope, r, p.grant, p.launch)
		if e != nil {
			return fail(e)
		}
		claims, e := command.Service.ReadGoalSequenceContinuationV3(ctx, scope, r, p.grant)
		if e != nil {
			return fail(e)
		}
		cold, e := command.Service.GetTask(ctx, scope, r.Tail[len(r.Tail)-1].TaskID)
		if e != nil || !validGoalWatchTakeoverFinalV1(r, p, observed, claims, cold, v, waiting) {
			return fail(e)
		}
		again, e := command.Service.ReadGoalWatchV1(ctx, scope, r, p.grant, p.launch)
		if e != nil || again != observed || ctx.Err() != nil {
			return fail(e)
		}
		if code := command.writeJSONOutput("runtime-host service "+action, v); code != ExitOK {
			return code
		}
		return ExitApproval
	case "goal-watch-status":
		receipt, e = command.Service.ReadGoalWatchV1(ctx, scope, r, p.grant, p.launch)
	case "goal-watch-stop":
		receipt, e = command.Service.StopGoalWatchV1(ctx, scope, r, p.grant, p.launch)
	default:
		// The one original reservation precedes actual process creation. No
		// error/cancellation after it may automatically launch a replacement.
		receipt, e = command.Service.ReserveGoalWatchV1(ctx, scope, r, p.grant, p.config)
		if e == nil {
			nonce, ne := residentRandomID(32)
			if ne != nil {
				return fail(ne)
			}
			req := goalWatchChildRequestV1{Nonce: nonce, Workspace: p.workspace, StateDir: p.state, ConfigPath: p.config, ReviewDigest: p.reviewDigest, GrantDigest: p.grant, LaunchDigest: receipt.LaunchDigest}
			if e = command.launchGoalWatchChildV1(ctx, req, review); e != nil {
				return fail(e)
			}
			receipt, e = command.Service.ReadGoalWatchV1(ctx, scope, r, p.grant, req.LaunchDigest)
			if e == nil && receipt.Status != "child_consumed" {
				e = app.ErrTaskConflict
			}
		}
	}
	if e != nil || ctx.Err() != nil {
		return fail(e)
	}
	return command.writeJSONOutput("runtime-host service "+action, receipt)
}

func validGoalWatchTakeoverFinalV1(r app.GoalSequenceContinuationReviewV3, p goalWatchArgsV1, observed app.GoalWatchReceiptV1, claims app.GoalSequenceContinuationObservationV3, cold, v app.TaskView, waiting *ports.WaitingApprovalError) bool {
	if waiting == nil || !validGoalSequenceObservationV3(r, p.grant, claims) || claims.Status != "claims_recorded" ||
		observed.Status != "stop_recorded" || observed.GoalID != r.Original.Checkpoint.GoalTaskID || observed.GoalRevision != r.Original.Checkpoint.GoalRevision || observed.ReviewDigest != r.Digest || observed.GrantDigest != p.grant || observed.LaunchDigest != p.launch || !contract.ValidEvidenceDigest(observed.TakeoverDigest) || !observed.ExpiresAt.Equal(claims.ExpiresAt) {
		return false
	}
	for _, stage := range claims.Stages {
		if stage.Status != "original_claim_recorded" {
			return false
		}
	}
	item := r.Tail[len(r.Tail)-1]
	b, w := v.WorkflowBinding, v.Workflow
	anchor := item.Admission.Anchor
	return v.ID == item.TaskID && reflect.DeepEqual(cold, v) && b != nil && w != nil && b.Attached && b.GoalSequenceDigest == r.Original.Checkpoint.SequenceDigest &&
		b.AuthorizedRevision == anchor.TaskRevision && b.DefinitionRevision == anchor.DefinitionRevision && b.ReviewedPlanDigest == anchor.Digest && b.ConfigFingerprint == item.Admission.ConfigFingerprint && w.WorkflowID == b.WorkflowID && w.TaskID == string(v.ID) &&
		w.PendingApproval != nil && waiting.RunID != "" && waiting.OperationID != "" && waiting.Fingerprint != "" &&
		w.PendingApproval.RunID == waiting.RunID && w.PendingApproval.OperationID == waiting.OperationID && w.PendingApproval.Fingerprint == waiting.Fingerprint
}

func (command Command) launchGoalWatchChildV1(ctx context.Context, req goalWatchChildRequestV1, review *os.File) error {
	program, e := os.Executable()
	if e != nil {
		return e
	}
	program, e = filepath.EvalSymlinks(program)
	if e != nil {
		return e
	}
	workspace, e := residentOpenedDirectory(req.Workspace)
	if e != nil {
		return e
	}
	defer workspace.Close()
	state, e := residentOpenedDirectory(req.StateDir)
	if e != nil {
		return e
	}
	defer state.Close()
	control, e := app.ResolveRuntimeHostControlScope(req.Workspace, req.StateDir)
	if e != nil || !control.ResidentHostOriginalDirectories(workspace, state) {
		return app.ErrTaskConflict
	}
	input, parentWrite, e := os.Pipe()
	if e != nil {
		return e
	}
	defer input.Close()
	defer parentWrite.Close()
	parentRead, output, e := os.Pipe()
	if e != nil {
		return e
	}
	defer parentRead.Close()
	defer output.Close()
	if e = residentHandshakeDeadline(ctx, parentRead, parentWrite); e != nil || ctx.Err() != nil {
		return app.ErrTaskConflict
	}
	child := exec.Command(program, "runtime-host", "service", "goal-watch-child-v1")
	child.Dir = req.Workspace
	child.Env = append(residentChildEnvironment(), goalWatchChildVersionV1+"=1")
	child.ExtraFiles = []*os.File{input, output, workspace, state, review}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// No inherited terminal or caller cancellation: after ACK the original
	// process waits independently; parent never signals it on uncertainty.
	if e = child.Start(); e != nil {
		return e
	}
	defer child.Process.Release()
	_ = input.Close()
	_ = output.Close()
	if e = residentWriteFrame(parentWrite, req); e != nil {
		return e
	}
	var m residentMessage
	if e = residentReadFrame(parentRead, &m); e != nil || !residentMessageMatches(m, "READY", req.Nonce, req.LaunchDigest) || ctx.Err() != nil {
		return app.ErrTaskConflict
	}
	if e = residentWriteFrame(parentWrite, residentMessage{Phase: "GO", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
		return e
	}
	_ = parentWrite.Close()
	if e = residentReadFrame(parentRead, &m); e != nil || !residentMessageMatches(m, "ACK", req.Nonce, req.LaunchDigest) {
		return app.ErrTaskConflict
	}
	return ctx.Err()
}

func (command Command) runtimeHostGoalWatchChild(ctx context.Context, args []string) int {
	if len(args) != 0 || os.Getenv(goalWatchChildVersionV1) != "1" {
		return ExitDenied
	}
	input, e := residentInheritedPipe(3, unix.O_RDONLY)
	if e != nil {
		return ExitDenied
	}
	defer input.Close()
	output, e := residentInheritedPipe(4, unix.O_WRONLY)
	if e != nil {
		return ExitDenied
	}
	defer output.Close()
	workspace, state, review := os.NewFile(5, "original-workspace"), os.NewFile(6, "original-state"), os.NewFile(7, "original-review")
	if workspace == nil || state == nil || review == nil {
		return ExitDenied
	}
	defer workspace.Close()
	defer state.Close()
	defer review.Close()
	if e = residentHandshakeDeadline(ctx, input, output); e != nil {
		return ExitDenied
	}
	var req goalWatchChildRequestV1
	if e = residentReadFrame(input, &req); e != nil || !residentNonceValid(req.Nonce) || !contract.ValidEvidenceDigest(req.GrantDigest) || !contract.ValidEvidenceDigest(req.LaunchDigest) || !residentSameDirectory(workspace, req.Workspace) || !residentSameDirectory(state, req.StateDir) {
		return ExitDenied
	}
	control, e := app.ResolveRuntimeHostControlScope(req.Workspace, req.StateDir)
	if e != nil || control.Workspace != req.Workspace || control.StateDir != req.StateDir || !control.ResidentHostOriginalDirectories(workspace, state) || !preparedSkillCLIConfigFile(req.ConfigPath) {
		return ExitDenied
	}
	r, e := goalWatchReadReviewFDV1(review, req.ReviewDigest)
	if e != nil {
		return ExitDenied
	}
	cfg, e := command.loadConfig(req.Workspace, req.ConfigPath, config.Overrides{})
	if e != nil {
		return ExitDenied
	}
	scope := app.TaskScope{Workspace: req.Workspace, StateDir: req.StateDir, Config: cfg}
	observed, e := command.Service.ReadGoalWatchV1(ctx, scope, r, req.GrantDigest, req.LaunchDigest)
	if e != nil || observed.Status != "launch_reserved" {
		return ExitDenied
	}
	if e = residentWriteFrame(output, residentMessage{Phase: "READY", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
		return ExitDenied
	}
	var goFrame residentMessage
	if e = residentReadFrame(input, &goFrame); e != nil || !residentMessageMatches(goFrame, "GO", req.Nonce, req.LaunchDigest) || !control.ResidentHostOriginalDirectories(workspace, state) {
		return ExitDenied
	}
	v, e := command.Service.ServeGoalWatchV1(ctx, scope, r, req.GrantDigest, req.LaunchDigest, req.ConfigPath, func(receipt app.GoalWatchReceiptV1) error {
		if receipt.LaunchDigest != req.LaunchDigest || receipt.Status != "child_consumed" || !control.ResidentHostOriginalDirectories(workspace, state) {
			return app.ErrTaskConflict
		}
		if e := residentWriteFrame(output, residentMessage{Phase: "ACK", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
			return e
		}
		_ = input.Close()
		_ = output.Close()
		_ = review.Close()
		return nil
	})
	var waiting *ports.WaitingApprovalError
	if errors.As(e, &waiting) && v.ID != "" {
		return ExitApproval
	}
	if e != nil {
		return ExitFailed
	}
	return ExitOK
}
