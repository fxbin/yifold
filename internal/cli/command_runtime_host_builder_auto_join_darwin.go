//go:build darwin

// 一次性、显式已审阅的后台双根及有限 Join；不接管、重派或产生后续授权。
package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"golang.org/x/sys/unix"
)

const builderAutoJoinHostStartV1 = "builder-auto-join-start"
const builderAutoJoinHostStatusV1 = "builder-auto-join-status"
const builderAutoJoinHostChildVersionV1 = "YIFOLD_BUILDER_AUTO_JOIN_CHILD_FDS_V1"
const builderAutoJoinHostModeV1 = "detached_builder_auto_join_v1"

var builderAutoJoinHostLaunchIDV1 = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

type builderAutoJoinHostArgsV1 struct {
	subject, reviewDigest, launchDigest, workspace, state, config string
}

func builderAutoJoinHostUsageV1(action string) string {
	const common = " --workspace <absolute> --state-dir <absolute>"
	if action == builderAutoJoinHostStartV1 {
		return "Usage: yifold runtime-host service " + action + " <original-review.json> --expect-review-digest <sha256> --allow-background-builder-auto-join" + common + " --config <absolute> --json (macOS)"
	}
	return "Usage: yifold runtime-host service " + action + " <original-launch-id> --expect-review-digest <sha256> [--launch-digest <sha256>]" + common + " --json (macOS)"
}

func parseBuilderAutoJoinHostArgsV1(action string, args []string) (p builderAutoJoinHostArgsV1, ok bool) {
	start := action == builderAutoJoinHostStartV1
	if !start && action != builderAutoJoinHostStatusV1 || len(args) == 0 {
		return p, false
	}
	p.subject = args[0]
	if start && !reviewedSkillAbsolutePath(p.subject) || !start && (!builderAutoJoinHostLaunchIDV1.MatchString(p.subject) || string(contract.Redact([]byte(p.subject))) != p.subject) {
		return p, false
	}
	values := map[string]string{}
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
		case "--allow-background-builder-auto-join":
			if !start {
				return p, false
			}
			continue
		case "--config":
			if !start {
				return p, false
			}
		case "--launch-digest":
			if start {
				return p, false
			}
		case "--expect-review-digest", "--workspace", "--state-dir":
		default:
			return p, false
		}
		i++
		if i >= len(args) || args[i] == "" || strings.HasPrefix(args[i], "-") || strings.TrimSpace(args[i]) != args[i] {
			return p, false
		}
		values[k] = args[i]
	}
	p.reviewDigest, p.launchDigest = values["--expect-review-digest"], values["--launch-digest"]
	p.workspace, p.state, p.config = values["--workspace"], values["--state-dir"], values["--config"]
	return p, seen["--json"] && start == seen["--allow-background-builder-auto-join"] &&
		contract.ValidEvidenceDigest(p.reviewDigest) && (!seen["--launch-digest"] || contract.ValidEvidenceDigest(p.launchDigest)) &&
		reviewedSkillAbsolutePath(p.workspace) && reviewedSkillAbsolutePath(p.state) && (!start || reviewedSkillAbsolutePath(p.config))
}

type builderAutoJoinHostChildRequestV1 struct {
	Nonce        string `json:"nonce"`
	Workspace    string `json:"workspace"`
	StateDir     string `json:"state_dir"`
	ReviewPath   string `json:"review_path"`
	ConfigPath   string `json:"config_path"`
	LaunchID     string `json:"launch_id"`
	ReviewDigest string `json:"review_digest"`
	LaunchDigest string `json:"launch_digest"`
}

type builderAutoJoinHostPinnedFileV1 struct {
	file *os.File
	info os.FileInfo
	path string
	max  int64
}

func builderAutoJoinHostPrivateFileInfoV1(info os.FileInfo, max int64) bool {
	if info == nil || info.Mode() != 0600 || !info.Mode().IsRegular() || info.Size() <= 0 || info.Size() > max {
		return false
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	return ok && st.Nlink == 1 && st.Uid == uint32(os.Geteuid())
}

func (p builderAutoJoinHostPinnedFileV1) current() bool {
	if p.file == nil || !builderAutoJoinHostPrivateFileInfoV1(p.info, p.max) || !reviewedSkillAbsolutePath(p.path) {
		return false
	}
	actual, e := filepath.EvalSymlinks(p.path)
	if e != nil || actual != p.path {
		return false
	}
	a, ae := p.file.Stat()
	b, be := os.Lstat(p.path)
	matches := func(i os.FileInfo) bool {
		return builderAutoJoinHostPrivateFileInfoV1(i, p.max) && os.SameFile(p.info, i) && i.Size() == p.info.Size() && i.ModTime().Equal(p.info.ModTime())
	}
	return ae == nil && be == nil && matches(a) && matches(b)
}

func openBuilderAutoJoinHostFileV1(path string, max int64) (builderAutoJoinHostPinnedFileV1, error) {
	var z builderAutoJoinHostPinnedFileV1
	actual, e := filepath.EvalSymlinks(path)
	if e != nil || actual != path || !reviewedSkillAbsolutePath(path) {
		return z, app.ErrTaskConflict
	}
	before, e := os.Lstat(path)
	if e != nil || !builderAutoJoinHostPrivateFileInfoV1(before, max) {
		return z, app.ErrTaskConflict
	}
	fd, e := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if e != nil {
		return z, e
	}
	p := builderAutoJoinHostPinnedFileV1{os.NewFile(uintptr(fd), "original-builder-host-file"), before, path, max}
	if !p.current() {
		_ = p.file.Close()
		return z, app.ErrTaskConflict
	}
	return p, nil
}

func inheritedBuilderAutoJoinHostFileV1(fd uintptr, path string, max int64) (builderAutoJoinHostPinnedFileV1, error) {
	var z builderAutoJoinHostPinnedFileV1
	flags, e := unix.FcntlInt(fd, unix.F_GETFL, 0)
	if e != nil || flags&unix.O_ACCMODE != unix.O_RDONLY {
		return z, app.ErrTaskConflict
	}
	f := os.NewFile(fd, "original-builder-host-file")
	if f == nil {
		return z, app.ErrTaskConflict
	}
	i, e := f.Stat()
	p := builderAutoJoinHostPinnedFileV1{f, i, path, max}
	if e != nil || !p.current() {
		_ = f.Close()
		return z, app.ErrTaskConflict
	}
	return p, nil
}

func builderAutoJoinHostReceiptMatchesV1(v app.BuilderAutoJoinHostReceiptV1, req builderAutoJoinHostChildRequestV1, r app.BuilderAgentParallelRootsReviewV1, status string) bool {
	c := r.Claim
	if c.AutoJoin == nil || c.LaunchID != req.LaunchID || c.ReviewDigest != req.ReviewDigest {
		return false
	}
	deadline, e := time.Parse(time.RFC3339Nano, c.AutoJoin.Deadline)
	return e == nil && v.Mode == builderAutoJoinHostModeV1 && v.Status == status && v.LaunchID == req.LaunchID &&
		v.ReviewDigest == req.ReviewDigest && contract.ValidEvidenceDigest(v.WorkspaceHash) && contract.ValidEvidenceDigest(v.LaunchDigest) &&
		(req.LaunchDigest == "" || v.LaunchDigest == req.LaunchDigest) && v.ExpiresAt.Equal(deadline) &&
		v.RootRunIDs[0] == c.Claims[0].RunID && v.RootRunIDs[1] == c.Claims[1].RunID && v.JoinRunID == c.AutoJoin.Join.RunID &&
		v.TotalMaxModelRequests == c.AutoJoin.TotalMaxModelRequests
}

func (command Command) runtimeHostBuilderAutoJoin(ctx context.Context, action string, args []string) int {
	usage := builderAutoJoinHostUsageV1(action)
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fmt.Fprintln(command.Stdout, usage)
		return ExitOK
	}
	p, ok := parseBuilderAutoJoinHostArgsV1(action, args)
	if !ok {
		fmt.Fprintln(command.Stderr, usage)
		return ExitUsage
	}
	label := "runtime-host service " + action
	fail := func(e error) int {
		fmt.Fprintln(command.Stderr, label+": original background launch not confirmed; read original launch ID and review digest; do not retry")
		if e == nil {
			return ExitReconcile
		}
		return exitFor(e)
	}
	scope := app.WorkflowScope{Workspace: p.workspace, StateDir: p.state, Config: config.Defaults()}
	if action == builderAutoJoinHostStatusV1 {
		v, e := command.Service.ReadBuilderAutoJoinHostV1(ctx, scope, p.subject, p.reviewDigest, p.launchDigest)
		if e != nil || ctx.Err() != nil {
			return fail(e)
		}
		return command.writeJSONOutput(label, v)
	}
	control, e := app.ResolveRuntimeHostControlScope(p.workspace, p.state)
	if e != nil || control.Workspace != p.workspace || control.StateDir != p.state {
		return fail(e)
	}
	workspace, e := residentOpenedDirectory(p.workspace)
	if e != nil {
		return fail(e)
	}
	defer workspace.Close()
	state, e := residentOpenedDirectory(p.state)
	if e != nil {
		return fail(e)
	}
	defer state.Close()
	review, e := openBuilderAutoJoinHostFileV1(p.subject, 32*1024)
	if e != nil {
		return fail(e)
	}
	defer review.file.Close()
	conf, e := openBuilderAutoJoinHostFileV1(p.config, 64*1024)
	if e != nil {
		return fail(e)
	}
	defer conf.file.Close()
	current := func() bool {
		return control.ResidentHostOriginalDirectories(workspace, state) && review.current() && conf.current()
	}
	if !current() || ctx.Err() != nil {
		return fail(nil)
	}
	r, e := app.ReadBuilderAgentParallelRootsReviewFileV1(p.subject, p.reviewDigest)
	if e != nil || r.Claim.AutoJoin == nil || !current() {
		return fail(e)
	}
	scope.Config, e = command.loadConfig(p.workspace, p.config, config.Overrides{})
	if e != nil || !current() || ctx.Err() != nil {
		return fail(e)
	}
	nonce, e := residentRandomID(32)
	if e != nil {
		return fail(e)
	}
	req := builderAutoJoinHostChildRequestV1{Nonce: nonce, Workspace: p.workspace, StateDir: p.state, ReviewPath: p.subject, ConfigPath: p.config, LaunchID: r.Claim.LaunchID, ReviewDigest: p.reviewDigest}
	v, e := command.Service.ReserveBuilderAutoJoinHostV1(ctx, scope, r, p.reviewDigest, p.subject, p.config, req.Nonce)
	if e != nil {
		return fail(e)
	}
	// From reservation onward any uncertainty leaves the original consumed
	// launch slot alone. No fallback foreground execution or replacement child.
	if !builderAutoJoinHostReceiptMatchesV1(v, req, r, "launch_reserved") || !time.Now().Before(v.ExpiresAt) || !current() {
		return fail(nil)
	}
	req.LaunchDigest = v.LaunchDigest
	handshakeCtx, cancel := context.WithDeadline(ctx, v.ExpiresAt)
	defer cancel()
	if e = launchBuilderAutoJoinHostChildV1(handshakeCtx, req, current, workspace, state, review.file, conf.file); e != nil {
		return fail(nil)
	}
	v, e = command.Service.ReadBuilderAutoJoinHostV1(ctx, scope, req.LaunchID, req.ReviewDigest, req.LaunchDigest)
	if e != nil || !builderAutoJoinHostReceiptMatchesV1(v, req, r, "child_consumed") || ctx.Err() != nil {
		return fail(nil)
	}
	return command.writeJSONOutput(label, v)
}

func launchBuilderAutoJoinHostChildV1(ctx context.Context, req builderAutoJoinHostChildRequestV1, current func() bool, workspace, state, review, conf *os.File) error {
	program, e := os.Executable()
	if e != nil {
		return e
	}
	program, e = filepath.EvalSymlinks(program)
	if e != nil {
		return e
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
	if e = residentHandshakeDeadline(ctx, parentRead, parentWrite); e != nil || ctx.Err() != nil || !current() {
		return app.ErrTaskConflict
	}
	child := exec.Command(program, "runtime-host", "service", "builder-auto-join-child-v1")
	child.Dir = req.Workspace
	child.Env = append(residentChildEnvironment(), builderAutoJoinHostChildVersionV1+"=1")
	child.ExtraFiles = []*os.File{input, output, workspace, state, review, conf}
	child.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	// Nil standard streams, no inherited terminal, and no CommandContext
	// cancellation: the original authorized child is independent after GO.
	if e = child.Start(); e != nil {
		return e
	}
	defer child.Process.Release()
	_ = input.Close()
	_ = output.Close()
	return builderAutoJoinHostParentHandshakeV1(ctx, req, current, parentRead, parentWrite)
}

func builderAutoJoinHostParentHandshakeV1(ctx context.Context, req builderAutoJoinHostChildRequestV1, current func() bool, read, write *os.File) error {
	if e := residentWriteFrame(write, req); e != nil {
		return e
	}
	var m residentMessage
	if e := residentReadFrame(read, &m); e != nil || !residentMessageMatches(m, "READY", req.Nonce, req.LaunchDigest) || ctx.Err() != nil || !current() {
		return app.ErrTaskConflict
	}
	if e := residentWriteFrame(write, residentMessage{Phase: "GO", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
		return e
	}
	_ = write.Close()
	if e := residentReadFrame(read, &m); e != nil || !residentMessageMatches(m, "ACK", req.Nonce, req.LaunchDigest) || ctx.Err() != nil {
		return app.ErrTaskConflict
	}
	return nil
}

func (command Command) runtimeHostBuilderAutoJoinChild(ctx context.Context, args []string) int {
	if len(args) != 0 || os.Getenv(builderAutoJoinHostChildVersionV1) != "1" {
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
	workspace, state := os.NewFile(5, "original-workspace"), os.NewFile(6, "original-state")
	if workspace == nil || state == nil {
		return ExitDenied
	}
	defer workspace.Close()
	defer state.Close()
	if e = residentHandshakeDeadline(ctx, input, output); e != nil {
		return ExitDenied
	}
	var req builderAutoJoinHostChildRequestV1
	if e = residentReadFrame(input, &req); e != nil || !residentNonceValid(req.Nonce) ||
		!contract.ValidEvidenceDigest(req.ReviewDigest) || !contract.ValidEvidenceDigest(req.LaunchDigest) ||
		!builderAutoJoinHostLaunchIDV1.MatchString(req.LaunchID) || string(contract.Redact([]byte(req.LaunchID))) != req.LaunchID ||
		!reviewedSkillAbsolutePath(req.Workspace) || !reviewedSkillAbsolutePath(req.StateDir) ||
		!residentSameDirectory(workspace, req.Workspace) || !residentSameDirectory(state, req.StateDir) {
		return ExitDenied
	}
	control, e := app.ResolveRuntimeHostControlScope(req.Workspace, req.StateDir)
	if e != nil || control.Workspace != req.Workspace || control.StateDir != req.StateDir {
		return ExitDenied
	}
	review, e := inheritedBuilderAutoJoinHostFileV1(7, req.ReviewPath, 32*1024)
	if e != nil {
		return ExitDenied
	}
	defer review.file.Close()
	conf, e := inheritedBuilderAutoJoinHostFileV1(8, req.ConfigPath, 64*1024)
	if e != nil {
		return ExitDenied
	}
	defer conf.file.Close()
	current := func() bool {
		return control.ResidentHostOriginalDirectories(workspace, state) && review.current() && conf.current()
	}
	if !current() {
		return ExitDenied
	}
	r, e := app.ReadBuilderAgentParallelRootsReviewFileV1(req.ReviewPath, req.ReviewDigest)
	if e != nil || !current() {
		return ExitDenied
	}
	cfg, e := command.loadConfig(req.Workspace, req.ConfigPath, config.Overrides{})
	if e != nil || !current() {
		return ExitDenied
	}
	scope := app.WorkflowScope{Workspace: req.Workspace, StateDir: req.StateDir, Config: cfg}
	v, e := command.Service.ReadBuilderAutoJoinHostV1(ctx, scope, req.LaunchID, req.ReviewDigest, req.LaunchDigest)
	if e != nil || !builderAutoJoinHostReceiptMatchesV1(v, req, r, "launch_reserved") || !time.Now().Before(v.ExpiresAt) || !current() {
		return ExitDenied
	}
	originalCtx, cancel := context.WithDeadline(ctx, v.ExpiresAt)
	defer cancel()
	if e = residentHandshakeDeadline(originalCtx, input, output); e != nil || originalCtx.Err() != nil {
		return ExitDenied
	}
	if e = residentWriteFrame(output, residentMessage{Phase: "READY", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
		return ExitDenied
	}
	var goFrame residentMessage
	if e = residentReadFrame(input, &goFrame); e != nil || !residentMessageMatches(goFrame, "GO", req.Nonce, req.LaunchDigest) || !current() || originalCtx.Err() != nil {
		return ExitDenied
	}
	_, e = command.Service.ServeBuilderAutoJoinHostV1(originalCtx, scope, r, req.ReviewDigest, req.LaunchDigest, req.ReviewPath, req.ConfigPath, req.Nonce, func(receipt app.BuilderAutoJoinHostReceiptV1) error {
		if !builderAutoJoinHostReceiptMatchesV1(receipt, req, r, "child_consumed") || !current() || originalCtx.Err() != nil {
			return app.ErrTaskConflict
		}
		if e := residentWriteFrame(output, residentMessage{Phase: "ACK", Nonce: req.Nonce, Digest: req.LaunchDigest}); e != nil {
			return e
		}
		_ = input.Close()
		_ = output.Close()
		return nil
	}, nil)
	if e != nil {
		return exitFor(e)
	}
	return ExitOK
}
