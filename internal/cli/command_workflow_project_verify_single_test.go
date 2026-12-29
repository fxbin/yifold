//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// 旧双检查信封不能声明独立标准中的单个检查；保留原边界作为新入口的基线。
func TestProjectVerificationSingleLegacyRejectsSelection(t *testing.T) {
	e := projectVerificationTestEnvelope()
	e.Request.LocalBase = strings.Repeat("a", 40)
	raw := projectVerificationTestBytes(t, e)
	raw = bytes.Replace(raw, []byte(`"criterion_id":"criterion-a"`), []byte(`"criterion_id":"criterion-a","check_id":"check-a"`), 1)
	if _, err := readProjectVerificationEnvelope("preview", bytes.NewReader(raw)); err == nil {
		t.Fatal("legacy pair must not accept a standalone selected check")
	}
}

func b113Digest(c string) string { return "sha256:" + strings.Repeat(c, 64) }

func b113Envelope(phase string) projectVerificationSingleEnvelope {
	old := projectVerificationTestEnvelope()
	r := old.Request
	e := projectVerificationSingleEnvelope{Version: 1, Phase: phase, Workspace: old.Workspace, StateDir: old.StateDir, ConfigFingerprint: old.ConfigFingerprint, Config: old.Config}
	if phase == "preview" || phase == "run" {
		e.Request = &app.ProjectVerificationSingleRequest{TaskID: r.TaskID, Anchor: r.Anchor, LaunchID: "single-example", Program: r.Program, FilePaths: r.FilePaths, CriterionID: "criterion-a", CheckID: "check-a", LocalBase: strings.Repeat("a", 40)}
	}
	if phase == "run" {
		e.Approval = &app.ProjectVerificationSingleApproval{ReviewDigest: b113Digest("4"), PlanDigest: b113Digest("5"), Fingerprint: b113Digest("6")}
	}
	locator := &app.ProjectVerificationSingleReviewRequest{LaunchID: "single-example", ExpectedPlanDigest: b113Digest("5"), CriterionID: "criterion-a", CheckID: "check-a"}
	if phase == "review" {
		e.Review = locator
	}
	if phase == "status" {
		e.Status = locator
	}
	return e
}

func b113JSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestProjectVerificationSingleExplicitPhasesAndFullConfig(t *testing.T) {
	for _, phase := range []string{"preview", "run", "review", "status"} {
		t.Run(phase, func(t *testing.T) {
			e := b113Envelope(phase)
			if got, err := readProjectVerificationSingleEnvelope(phase, bytes.NewReader(append(b113JSON(t, e), '\n'))); err != nil || got.ConfigFingerprint != e.ConfigFingerprint || len(got.Config.Verification.Commands) != 2 {
				t.Fatalf("original config or explicit phase rejected: %v", err)
			}
		})
	}
	for _, count := range []int{1, 32} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			e := b113Envelope("preview")
			e.Config.Verification.Commands = nil
			for i := 0; i < count; i++ {
				e.Config.Verification.Commands = append(e.Config.Verification.Commands, config.VerificationCommand{ID: fmt.Sprintf("check-%02d", i), Argv: []string{"/usr/bin/true"}, CWD: ".", Timeout: "30s", MaxOutputBytes: 1024})
			}
			e.Request.CheckID = e.Config.Verification.Commands[count-1].ID
			e.ConfigFingerprint = e.Config.Fingerprint()
			got, err := readProjectVerificationSingleEnvelope("preview", bytes.NewReader(b113JSON(t, e)))
			if err != nil || len(got.Config.Verification.Commands) != count || got.Request.CheckID != e.Request.CheckID || got.ConfigFingerprint != e.ConfigFingerprint {
				t.Fatalf("selected check did not preserve complete original config: %v", err)
			}
		})
	}
}

func TestProjectVerificationSingleRejectsUnsafeInput(t *testing.T) {
	for _, tc := range []struct {
		name, phase string
		mutate      func(*projectVerificationSingleEnvelope)
	}{
		{"version", "preview", func(e *projectVerificationSingleEnvelope) { e.Version = 2 }},
		{"relative", "preview", func(e *projectVerificationSingleEnvelope) { e.Workspace = "relative" }},
		{"state-in-workspace", "preview", func(e *projectVerificationSingleEnvelope) { e.StateDir = e.Workspace + "/state" }},
		{"workspace-in-state", "preview", func(e *projectVerificationSingleEnvelope) { e.Workspace = e.StateDir + "/work" }},
		{"missing-task", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.TaskID = "task_" }},
		{"wrong-base", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.LocalBase = "HEAD" }},
		{"missing-base", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.LocalBase = "" }},
		{"zero-base", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.LocalBase = strings.Repeat("0", 40) }},
		{"missing-anchor", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.Anchor.DefinitionRevision = 0 }},
		{"bad-criterion", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.CriterionID = "criterion one" }},
		{"missing-check", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.CheckID = "" }},
		{"unconfigured-check", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.CheckID = "other-check" }},
		{"mixed-approval", "preview", func(e *projectVerificationSingleEnvelope) { e.Approval = b113Envelope("run").Approval }},
		{"mixed-status", "preview", func(e *projectVerificationSingleEnvelope) { e.Status = b113Envelope("status").Status }},
		{"bad-launch", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.LaunchID = "launch/other" }},
		{"pin-order", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.FilePaths = []string{"b", "a"} }},
		{"pin-alias", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.FilePaths = []string{"A", "a"} }},
		{"pin-traversal", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.FilePaths = []string{"../outside"} }},
		{"image-drift", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.Program.ImageID = b113Digest("9") }},
		{"root-user", "preview", func(e *projectVerificationSingleEnvelope) { e.Request.Program.UID = 0 }},
		{"unselected-command-drift", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.Commands[1].Argv = []string{"/usr/bin/changed"}
		}},
		{"duplicate-config-id", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.Commands[1].ID = "check-a"
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"no-config-command", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.Commands = nil
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"unsafe-config-env", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.Commands[1].Env = map[string]string{"TOKEN": "dummy"}
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"auto-exec", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.AutoAfterPatch = true
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"unselected-sensitive-flag", "preview", func(e *projectVerificationSingleEnvelope) {
			e.Config.Verification.Commands[1].Argv = []string{"/usr/bin/false", "--api-key", "dummy"}
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"too-many-original-commands", "preview", func(e *projectVerificationSingleEnvelope) {
			for i := 0; i < 31; i++ {
				c := e.Config.Verification.Commands[0]
				c.ID = fmt.Sprintf("extra-%02d", i)
				e.Config.Verification.Commands = append(e.Config.Verification.Commands, c)
			}
			e.ConfigFingerprint = e.Config.Fingerprint()
		}},
		{"missing-approval", "run", func(e *projectVerificationSingleEnvelope) { e.Approval = nil }},
		{"missing-fingerprint", "run", func(e *projectVerificationSingleEnvelope) { e.Approval.Fingerprint = "" }},
		{"bad-plan-digest", "run", func(e *projectVerificationSingleEnvelope) { e.Approval.PlanDigest = b113Digest("0") }},
		{"missing-review-check", "review", func(e *projectVerificationSingleEnvelope) { e.Review.CheckID = "" }},
		{"review-with-request", "review", func(e *projectVerificationSingleEnvelope) { e.Request = b113Envelope("preview").Request }},
		{"review-with-approval", "review", func(e *projectVerificationSingleEnvelope) { e.Approval = b113Envelope("run").Approval }},
		{"status-with-review", "status", func(e *projectVerificationSingleEnvelope) { e.Review = b113Envelope("review").Review }},
		{"status-missing-criterion", "status", func(e *projectVerificationSingleEnvelope) { e.Status.CriterionID = "" }},
		{"status-other-check", "status", func(e *projectVerificationSingleEnvelope) { e.Status.CheckID = "missing" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := b113Envelope(tc.phase)
			tc.mutate(&e)
			if _, err := readProjectVerificationSingleEnvelope(tc.phase, bytes.NewReader(b113JSON(t, e))); err == nil {
				t.Fatal("accepted unsafe standalone request")
			}
		})
	}
}

func TestProjectVerificationSingleRejectsNoncanonicalWire(t *testing.T) {
	raw := b113JSON(t, b113Envelope("run"))
	for _, test := range []struct {
		name string
		raw  []byte
	}{
		{"leading-space", append([]byte(" "), raw...)},
		{"extra-object", append(append([]byte{}, raw...), []byte("{}")...)},
		{"extra-LF", append(append([]byte{}, raw...), '\n', '\n')},
		{"oversize", bytes.Repeat([]byte{'x'}, projectVerificationInputLimit+1)},
		{"duplicate-check", bytes.Replace(raw, []byte(`"check_id":"check-a"`), []byte(`"check_id":"check-a","check_id":"check-a"`), 1)},
		{"case-alias", bytes.Replace(raw, []byte(`"check_id":"check-a"`), []byte(`"Check_id":"check-a"`), 1)},
		{"extra-argv", bytes.Replace(raw, []byte(`"check_id":"check-a"`), []byte(`"check_id":"check-a","argv":["/bin/false"]`), 1)},
		{"null-required", bytes.Replace(raw, []byte(`"check_id":"check-a"`), []byte(`"check_id":null`), 1)},
		{"missing-member", bytes.Replace(raw, []byte(`"check_id":"check-a",`), nil, 1)},
		{"two-fingerprints", bytes.Replace(raw, []byte(`"fingerprint":`), []byte(`"fingerprints":["ignored"],"fingerprint":`), 1)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if bytes.Equal(raw, test.raw) || len(test.raw) == 0 {
				t.Fatal("fixture did not change")
			}
			if _, err := readProjectVerificationSingleEnvelope("run", bytes.NewReader(test.raw)); err == nil {
				t.Fatal("accepted noncanonical input")
			}
		})
	}
	if _, err := readProjectVerificationSingleEnvelope("preview", bytes.NewReader(raw)); err == nil {
		t.Fatal("phase mismatch accepted")
	}
}

type b113NeverRead struct{ t *testing.T }

func (r b113NeverRead) Read([]byte) (int, error) {
	r.t.Fatal("unsafe arguments read stdin")
	return 0, errors.New("unexpected read")
}

func TestProjectVerificationSingleCLIRejectsBeforeStdin(t *testing.T) {
	for _, args := range [][]string{
		{}, {"preview"}, {"local-create", "--stdin"}, {"run", "--stdin=true"}, {"status", "--stdin", "--config", "OUTSIDE"},
		{"run", "--stdin", "--argv", "OUTSIDE"}, {"review", "--workspace", "OUTSIDE"}, {"preview", "--stdin", "--stdin"},
	} {
		var stdout, stderr bytes.Buffer
		cmd := Command{Stdout: &stdout, Stderr: &stderr}
		if code := cmd.workflowProjectVerifySingleInput(context.Background(), args, b113NeverRead{t}); code != ExitUsage || stdout.Len() != 0 || !strings.Contains(stderr.String(), projectVerificationSingleLabel) || strings.Contains(stderr.String(), "OUTSIDE") {
			t.Fatalf("unsafe arguments passed: %v", args)
		}
	}
	var stdout, stderr bytes.Buffer
	cmd := Command{Stdout: &stdout, Stderr: &stderr}
	if code := cmd.workflowProjectVerifySingleInput(context.Background(), []string{"run", "--stdin"}, strings.NewReader(`{"secret":"PRIVATE_SYNTHETIC_SENTINEL"}`)); code != ExitUsage || stdout.Len() != 0 || stderr.String() != projectVerificationSingleLabel+": invalid explicit request\n" {
		t.Fatal("malformed request disclosed details or produced output")
	}
}

func b113Ref(c string, size int64, media string) contract.Ref {
	return contract.Ref{SHA256: b113Digest(c), Bytes: size, MediaType: media}
}

func b113Definition(rev uint64) app.WorkflowDefinitionRef {
	return app.WorkflowDefinitionRef{ID: "task-plan-task_example", Revision: rev, Artifact: b113Ref("b", 42, "application/json")}
}

func b113Ask(checkID string) app.ProjectVerificationPairAsk {
	return app.ProjectVerificationPairAsk{CommandID: checkID, Fingerprint: b113Digest("6"), RuleID: "verification_process_execution", Effect: "ask"}
}

func TestProjectVerificationSinglePreviewExactSelectedCommand(t *testing.T) {
	e := b113Envelope("preview")
	r := e.Request
	args, err := canonicaljson.Marshal(contract.ExecArguments{Argv: e.Config.Verification.Commands[0].Argv, CWD: ".", TimeoutMS: 30000, MaxOutputBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	plan := workflow.ProjectVerificationSinglePlanV1{Version: 1, Mode: projectVerificationSingleMode, LaunchID: r.LaunchID, WorkspaceHash: b113Digest("a"), StateScopeHash: b113Digest("b"), TaskID: string(r.TaskID), TaskRevision: r.Anchor.TaskRevision, AcceptanceDigest: b113Digest("c"), CriterionID: r.CriterionID, ReadScope: workflow.ProjectVerificationSingleReadScopeV1, Baseline: workflow.ProjectedPlanBaseline{Base: r.LocalBase, Tree: strings.Repeat("b", 40), Observation: b113Digest("d"), Files: 2, Bytes: 8, Projection: "protected-absent-v1", ProtectedDigest: b113Digest("e"), ConfigFingerprint: e.ConfigFingerprint}, Program: r.Program, Command: contract.VerificationCommandSpec{ID: r.CheckID, Arguments: args}, Files: []workflow.ProjectVerificationPairFileV1{{Path: r.FilePaths[0], SHA256: b113Digest("1"), Bytes: 4, Mode: "100644"}, {Path: r.FilePaths[1], SHA256: b113Digest("2"), Bytes: 4, Mode: "100644"}}, MaxCommands: 1}
	digest, err := plan.Digest()
	if err != nil {
		t.Fatal(err)
	}
	v := app.ProjectVerificationSinglePreview{Version: 1, Plan: plan, Anchor: r.Anchor, Definition: b113Definition(r.Anchor.DefinitionRevision), PlanDigest: digest, Approval: b113Ask(r.CheckID), ReviewDigest: b113Digest("4"), ReviewOnly: true, SlotDigest: b113Digest("5")}
	if !validProjectVerificationSinglePreview(e, v) {
		t.Fatal("valid original preview refused")
	}
	v.Plan.Command.Arguments, err = canonicaljson.Marshal(contract.ExecArguments{Argv: []string{"/usr/bin/false"}, CWD: ".", TimeoutMS: 30000, MaxOutputBytes: 1024})
	if err != nil {
		t.Fatal(err)
	}
	v.PlanDigest, err = v.Plan.Digest() // 即使替换命令重新封签，原完整配置的选定检查也不同。
	if err != nil {
		t.Fatal(err)
	}
	if validProjectVerificationSinglePreview(e, v) {
		t.Fatal("accepted re-sealed other command")
	}
}

func b113Run(e projectVerificationSingleEnvelope, outcome string) app.ProjectVerificationSingleRun {
	r, a := e.Request, e.Approval
	at := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	c := app.ProjectVerificationSingleClaim{Version: 1, Mode: projectVerificationSingleMode, LaunchID: r.LaunchID, WorkspaceHash: b113Digest("a"), StateScopeHash: b113Digest("b"), PlanDigest: a.PlanDigest, TaskID: string(r.TaskID), TaskRevision: r.Anchor.TaskRevision, AcceptanceDigest: b113Digest("c"), CriterionID: r.CriterionID, CheckID: r.CheckID, SlotDigest: b113Digest("d"), PlanRef: b113Ref("e", 64, "application/json"), Anchor: r.Anchor, Definition: b113Definition(r.Anchor.DefinitionRevision), Approval: b113Ask(r.CheckID), ReviewDigest: a.ReviewDigest, StartedAt: at}
	v := app.ProjectVerificationSingleRun{Claim: c, ClaimDigest: b113Digest("f"), ClaimRef: b113Ref("9", 64, "application/json")}
	if outcome != "" {
		v.Terminal = &app.ProjectVerificationSingleTerminal{Version: 1, Mode: c.Mode, LaunchID: c.LaunchID, WorkspaceHash: c.WorkspaceHash, StateScopeHash: c.StateScopeHash, PlanDigest: c.PlanDigest, ClaimDigest: v.ClaimDigest, ClaimRef: v.ClaimRef, CriterionID: c.CriterionID, CheckID: c.CheckID, SlotDigest: c.SlotDigest, ResultRef: b113Ref("3", 64, "application/json"), StartedAt: at, FinishedAt: at.Add(time.Second), CleanupConfirmed: true, State: "results_recorded", Outcome: outcome}
	}
	return v
}

func TestProjectVerificationSingleRunReceiptExitBoundary(t *testing.T) {
	e := b113Envelope("run")
	for _, tc := range []struct {
		name, outcome    string
		err              error
		mutate           func(*app.ProjectVerificationSingleRun)
		want             int
		output, terminal bool
	}{
		{"durable-pass", "check_passed", nil, nil, ExitOK, true, true},
		{"durable-red", "check_failed", nil, nil, ExitOK, true, true},
		{"unknown", "", errors.New("PRIVATE_SYNTHETIC_SENTINEL"), nil, ExitFailed, true, false},
		{"cancel-known-terminal", "check_passed", context.Canceled, nil, ExitCancelled, true, false},
		{"missing-terminal", "", nil, nil, ExitCorrupt, false, false},
		{"wrong-terminal-check", "check_passed", nil, func(v *app.ProjectVerificationSingleRun) { v.Terminal.CheckID = "check-b" }, ExitCorrupt, false, false},
		{"wrong-claim-approval", "check_passed", nil, func(v *app.ProjectVerificationSingleRun) { v.Claim.Approval.Fingerprint = b113Digest("8") }, ExitCorrupt, false, false},
		{"unconfirmed-cleanup", "check_failed", nil, func(v *app.ProjectVerificationSingleRun) { v.Terminal.CleanupConfirmed = false }, ExitCorrupt, false, false},
		{"raw-preview", "check_passed", nil, func(v *app.ProjectVerificationSingleRun) { v.ClaimRef.TruncatedPreview = "PRIVATE_SYNTHETIC_SENTINEL" }, ExitCorrupt, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := b113Run(e, tc.outcome)
			if tc.mutate != nil {
				tc.mutate(&v)
			}
			var stdout, stderr bytes.Buffer
			cmd := Command{Stdout: &stdout, Stderr: &stderr}
			code := cmd.writeVerifiedProjectVerificationSingleRun(e, v, tc.err)
			if code != tc.want || (stdout.Len() != 0) != tc.output || strings.Contains(stderr.String()+stdout.String(), "PRIVATE_SYNTHETIC_SENTINEL") {
				t.Fatalf("incorrect run output boundary: code=%d", code)
			}
			if tc.output {
				if !tc.terminal {
					v.Terminal = nil
				}
				if stdout.String() != string(b113JSON(t, v))+"\n" {
					t.Fatal("not exact NDJSON receipt")
				}
			}
		})
	}
}

func TestProjectVerificationSingleReviewAndStatusExitBoundary(t *testing.T) {
	r := *b113Envelope("review").Review
	v := b113Run(b113Envelope("run"), "check_failed")
	review := app.ProjectVerificationSingleReview{Version: 1, LaunchID: r.LaunchID, PlanDigest: r.ExpectedPlanDigest, ClaimDigest: v.ClaimDigest, ClaimRef: v.ClaimRef, TaskID: v.Claim.TaskID, TaskRevision: v.Claim.TaskRevision, AcceptanceDigest: v.Claim.AcceptanceDigest, CriterionID: r.CriterionID, CheckID: r.CheckID, SlotDigest: v.Claim.SlotDigest, Check: app.ProjectVerificationPairCheckReview{CommandID: r.CheckID, CommandIndex: 0, ArgumentsSHA256: b113Digest("1"), ContainerID: strings.Repeat("2", 64), Outcome: "failed", ExitCode: 1, OutputSHA256: b113Digest("3"), OutputBytes: 4, ResultRef: b113Ref("4", 64, "application/json"), OutputRef: b113Ref("3", 4, "application/octet-stream")}, CheckPassed: false, Status: "check_failed", ReviewOnly: true}
	status := app.ProjectVerificationSingleStatus{Version: 1, LaunchID: r.LaunchID, ExpectedPlanDigest: r.ExpectedPlanDigest, CriterionID: r.CriterionID, CheckID: r.CheckID, Status: "results_recorded", ObservationComplete: true, IndexObserved: true, WorkspaceHash: v.Claim.WorkspaceHash, StateScopeHash: v.Claim.StateScopeHash, ClaimDigest: v.ClaimDigest, ClaimRef: &v.ClaimRef, Terminal: v.Terminal, ReadOnly: true, HistoricalOnly: true, HostLiveness: "not_observed", ContainerLiveness: "not_observed"}
	check := func(t *testing.T, want int, receipt any, invoke func(Command) int) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := invoke(Command{Stdout: &stdout, Stderr: &stderr})
		if code != want {
			t.Fatalf("unexpected exit=%d want=%d", code, want)
		}
		if receipt == nil {
			if stdout.Len() != 0 {
				t.Fatal("invalid evidence emitted")
			}
		} else if stdout.String() != string(b113JSON(t, receipt))+"\n" {
			t.Fatal("not exact NDJSON receipt")
		}
	}
	check(t, ExitFailed, review, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleReview(r, review, nil) })
	passed := review
	passed.Status = "check_passed"
	passed.CheckPassed = true
	passed.Check.ExitCode = 0
	passed.Check.Outcome = "completed"
	check(t, ExitOK, passed, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleReview(r, passed, nil) })
	for _, mutate := range []func(*app.ProjectVerificationSingleReview){func(v *app.ProjectVerificationSingleReview) { v.AcceptanceGranted = true }, func(v *app.ProjectVerificationSingleReview) { v.TaskCompletionAuthorized = true }, func(v *app.ProjectVerificationSingleReview) { v.Check.ExitCode = 0 }, func(v *app.ProjectVerificationSingleReview) { v.CheckID = "check-b" }, func(v *app.ProjectVerificationSingleReview) { v.Check.OutputRef.TruncatedPreview = "raw" }} {
		bad := review
		mutate(&bad)
		check(t, ExitCorrupt, nil, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleReview(r, bad, nil) })
	}
	check(t, ExitOK, status, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleStatus(r, status, nil) }) // 已结算 RED 是有效历史观察，不是检查通过。
	unknown := status
	unknown.Status = "claim_recorded"
	unknown.Terminal = nil
	check(t, ExitOK, unknown, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleStatus(r, unknown, nil) })
	absent := unknown
	absent.Status = "not_observed"
	absent.ClaimRef = nil
	absent.ClaimDigest = ""
	absent.IndexObserved = false
	check(t, ExitOK, absent, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleStatus(r, absent, nil) })
	unavailable := absent
	unavailable.Status = "unavailable"
	unavailable.ObservationComplete = false
	unavailable.WorkspaceHash, unavailable.StateScopeHash = "", ""
	check(t, ExitFailed, unavailable, func(cmd Command) int {
		return cmd.writeVerifiedProjectVerificationSingleStatus(r, unavailable, errors.New("sentinel"))
	})
	for _, mutate := range []func(*app.ProjectVerificationSingleStatus){
		func(v *app.ProjectVerificationSingleStatus) { v.IndexObserved = true },
		func(v *app.ProjectVerificationSingleStatus) { v.WorkspaceHash = b113Digest("a") },
		func(v *app.ProjectVerificationSingleStatus) { v.DispatchAuthorized = true },
	} {
		bad := unavailable
		mutate(&bad)
		check(t, ExitCorrupt, nil, func(cmd Command) int {
			return cmd.writeVerifiedProjectVerificationSingleStatus(r, bad, errors.New("sentinel"))
		})
	}
	for _, mutate := range []func(*app.ProjectVerificationSingleStatus){func(v *app.ProjectVerificationSingleStatus) { v.RecoveryAuthorized = true }, func(v *app.ProjectVerificationSingleStatus) { v.HostLiveness = "running" }, func(v *app.ProjectVerificationSingleStatus) { v.Status = "claim_recorded" }, func(v *app.ProjectVerificationSingleStatus) { v.ExpectedPlanDigest = b113Digest("8") }} {
		bad := status
		mutate(&bad)
		check(t, ExitCorrupt, nil, func(cmd Command) int { return cmd.writeVerifiedProjectVerificationSingleStatus(r, bad, nil) })
	}
}

// 即使仅为未确认领取，状态范围也必须是已核对摘要，不能将异常内容写到 stdout。
func TestProjectVerificationSingleStatusRejectsUnverifiedScopeHash(t *testing.T) {
	r := *b113Envelope("status").Status
	v := b113Run(b113Envelope("run"), "")
	status := app.ProjectVerificationSingleStatus{Version: 1, LaunchID: r.LaunchID, ExpectedPlanDigest: r.ExpectedPlanDigest, CriterionID: r.CriterionID, CheckID: r.CheckID, Status: "claim_recorded", ObservationComplete: true, IndexObserved: true, WorkspaceHash: "PRIVATE_SYNTHETIC_SENTINEL", StateScopeHash: v.Claim.StateScopeHash, ClaimDigest: v.ClaimDigest, ClaimRef: &v.ClaimRef, ReadOnly: true, HistoricalOnly: true, HostLiveness: "not_observed", ContainerLiveness: "not_observed"}
	var stdout, stderr bytes.Buffer
	cmd := Command{Stdout: &stdout, Stderr: &stderr}
	if code := cmd.writeVerifiedProjectVerificationSingleStatus(r, status, nil); code != ExitCorrupt || stdout.Len() != 0 || strings.Contains(stderr.String(), "PRIVATE_SYNTHETIC_SENTINEL") {
		t.Fatal("unverified status scope emitted")
	}
}
