// [INPUT]: 操作者通过参数明确列出的有限个原任务、准备修订、精确工作流和定义修订。
// [OUTPUT]: 整批只读预检或同进程顺序首启的有界回执；末槽结果独立于本轮取消。
// [POS]: 不读取任务文件夹，不长期排队、补跑、接管、安装或自动启动。

package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

const (
	// hostSuperviseLimit 仅接有限个一次性原任务，不作为长期队列。
	hostSuperviseLimit = app.RuntimeHostSupervisedSlotMax
	// hostSuperviseDefault 与上限约束这个进程，不改变单任务配额。
	hostSuperviseDefault = 30 * time.Minute
	hostSuperviseMax     = 2 * time.Hour
	// Read-only acceptance sampling leaves time for independent approval commands.
	hostSupervisorAcceptancePoll = 500 * time.Millisecond
	// hostDispatchLock 是监督器下一项入场与停止请求共同使用的私有锁。
	hostDispatchLock = app.HostControlDispatchLock
)

// hostSuperviseEntry 仅有原任务身份，不保存任务正文、模型输出或执行授权。
type hostSuperviseEntry app.RuntimeHostSupervisedAnchor

// runtimeHostSupervise 仅从显式参数加载一次固定清单；先整体复核再逐项首启。
func (command Command) runtimeHostSupervise(ctx context.Context, args []string) int {
	const label = "runtime-host service supervise"
	flags := command.appFlags(label, "--workspace <path> --state-dir <path> --task <id:rev:workflow:def-rev> ... [--timeout <duration>] [--check-only] [--wait-accepted] [--record-launch-witness]")
	checkOnly := flags.Bool("check-only", false, "inspect all bindings and admission offline; do not start a host or task")
	waitAccepted := flags.Bool("wait-accepted", false, "keep this finite foreground pass waiting for each exact original independent Task acceptance; never approve or resume")
	recordWitness := flags.Bool("record-launch-witness", false, "record immutable historical launch facts; requires explicit config and --wait-accepted; no recovery authority")
	// The opt-in is a literal separate choice, never a repeated/aliased bool.
	if !hostSupervisorWaitAcceptedLiteralV1(args) {
		flags.Usage()
		return ExitUsage
	}
	timeout := flags.Duration("timeout", hostSuperviseDefault, "wall-clock limit for this one supervisor pass")
	var entries []hostSuperviseEntry
	flags.Func("task", "exact existing prepared binding, repeated in intended order (1–4)", func(raw string) error {
		entry, err := parseHostSuperviseEntry(raw)
		if err != nil {
			return err
		}
		if len(entries) == hostSuperviseLimit {
			return errors.New("at most four prepared tasks are accepted")
		}
		for _, prior := range entries {
			if entry.Task == prior.Task || entry.Workflow == prior.Workflow {
				return errors.New("duplicate prepared task or workflow")
			}
		}
		entries = append(entries, entry)
		return nil
	})
	if !flags.parse(args, 0) {
		return ExitUsage
	}
	if flags.workspace == "" || flags.stateDir == "" || flags.jsonOutput || len(entries) == 0 ||
		*timeout <= 0 || *timeout > hostSuperviseMax {
		flags.Usage()
		return ExitUsage
	}
	if *recordWitness && (!*waitAccepted || flags.configPath == "" || !hostSupervisorWitnessArgsV1(args)) {
		flags.Usage()
		return ExitUsage
	}
	loadScope, pinnedPaths, err := pinRuntimeHostAttendScopeWithPaths(flags)
	if err != nil {
		fmt.Fprintf(command.Stderr, "%s: %q\n", label, err)
		return ExitUsage
	}
	initial, err := loadScope()
	if err != nil {
		fmt.Fprintln(command.Stderr, label+": scope unavailable")
		return ExitUsage
	}
	var passCtx context.Context
	var cancel context.CancelFunc
	var started, originalDeadline time.Time
	var configPin app.SupervisorLaunchWitnessConfigV1
	var witnessSlots []app.SupervisorLaunchWitnessSlotV1
	anchors := make([]app.RuntimeHostSupervisedAnchor, len(entries))
	for i, e := range entries {
		anchors[i] = app.RuntimeHostSupervisedAnchor(e)
	}
	if *recordWitness {
		if flags.workspace != pinnedPaths[0].path || flags.stateDir != pinnedPaths[1].path || flags.configPath != pinnedPaths[2].path {
			fmt.Fprintln(command.Stderr, label+": witness requires exact canonical explicit scope and configuration")
			return ExitUsage
		}
		configPin, err = app.CaptureSupervisorLaunchWitnessConfigV1(pinnedPaths[2].path, pinnedPaths[2].info)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+": original configuration identity unavailable")
			return ExitDenied
		}
		started = time.Now()
		passCtx, cancel = context.WithDeadline(ctx, started.Add(*timeout))
		originalDeadline, _ = passCtx.Deadline()
	} else {
		passCtx, cancel = context.WithTimeout(ctx, *timeout)
	}
	defer cancel()
	if *recordWitness {
		witnessSlots, err = command.Service.ReviewSupervisorLaunchWitnessSlotsV1(passCtx, initial, anchors)
		if err != nil {
			fmt.Fprintln(command.Stderr, label+": original launch witness preflight unavailable; no host or task started")
			if passCtx.Err() != nil {
				return ExitCancelled
			}
			return ExitDenied
		}
	}
	// 先排除整个固定清单中已知不可首启的项；此后每项仍由应用在原锁内重核。
	if code := command.checkHostSupervisorBatch(passCtx, label, initial, entries, *checkOnly, *waitAccepted); code != ExitOK || *checkOnly {
		return code
	}
	return command.withRuntimeHostControl(passCtx, label, initial, hostControlSupervised, func(root *os.Root, hostID string) error {
		if err := app.WriteRuntimeHostMarker(root, hostDispatchLock); err != nil {
			return err
		}
		body, err := json.Marshal(entries)
		if err != nil {
			return err
		}
		if err := writeHostSupervisorReceipt(root, app.RuntimeHostSupervisorScopeFile, body); err != nil {
			return err
		}
		if err := app.WriteRuntimeHostMarker(root, app.RuntimeHostSlotStopMarker); err != nil {
			return err
		}
		if *recordWitness {
			scope, err := loadScope()
			if err != nil {
				return err
			}
			if _, err := command.Service.RecordSupervisorAcceptanceLaunchWitnessV1(passCtx, scope, root, hostID, anchors, witnessSlots,
				pinnedPaths[2].path, pinnedPaths[2].info, configPin, started, originalDeadline, *timeout); err != nil {
				return err
			}
			_, err = loadScope()
			return err
		}
		return nil
	}, func(runCtx context.Context, _ app.TaskScope, root *os.Root) int {
		code := command.driveHostSupervisor(runCtx, label, root, loadScope, entries, *waitAccepted)
		outcome := []byte(strconv.Itoa(code) + "\n")
		if err := writeHostSupervisorReceipt(root, app.RuntimeHostSupervisorOutcomeFile, outcome); err != nil && code == ExitOK {
			return ExitFailed
		}
		return code
	})
}

// hostSupervisorWaitAcceptedLiteralV1 preserves existing flag values (even
// unusual relative path names) while accepting only one separate new literal.
func hostSupervisorWaitAcceptedLiteralV1(args []string) bool {
	seen := false
	seenWitness := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if !strings.HasPrefix(arg, "-") {
			continue
		}
		name, _, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
		switch name {
		case "workspace", "state-dir", "config", "timeout", "task":
			if !inline {
				i++
			}
		case "wait-accepted":
			if arg != "--wait-accepted" || seen {
				return false
			}
			seen = true
		case "record-launch-witness":
			if arg != "--record-launch-witness" || seenWitness {
				return false
			}
			seenWitness = true
		}
	}
	return !seenWitness || seen
}

// New explicit witness mode rejects ambiguous duplicate or aliased options;
// the original supervisor flags retain their existing parsing behavior.
func hostSupervisorWitnessArgsV1(args []string) bool {
	seen := make(map[string]bool)
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg != "--task" && seen[arg] {
			return false
		}
		seen[arg] = true
		switch arg {
		case "--workspace", "--state-dir", "--config", "--timeout", "--task":
			i++
			if i == len(args) || args[i] == "" {
				return false
			}
		case "--wait-accepted", "--record-launch-witness", "--check-only":
		default:
			return false
		}
	}
	return seen["--workspace"] && seen["--state-dir"] && seen["--config"] && seen["--task"] && seen["--wait-accepted"] && seen["--record-launch-witness"]
}

// parseHostSuperviseEntry 接受一个完整锚点，不接受正文、路径或省略版本的缩写。
func parseHostSuperviseEntry(raw string) (hostSuperviseEntry, error) {
	parts := strings.Split(raw, ":")
	if len(parts) == 4 && app.WorkflowDefinitionID(parts[0]).Valid() && app.WorkflowDefinitionID(parts[2]).Valid() {
		revision, err := strconv.ParseUint(parts[1], 10, 64)
		definition, defErr := strconv.ParseUint(parts[3], 10, 64)
		if err == nil && defErr == nil && revision > 0 && definition > 0 &&
			strconv.FormatUint(revision, 10) == parts[1] && strconv.FormatUint(definition, 10) == parts[3] {
			return hostSuperviseEntry{Task: app.TaskID(parts[0]), Revision: revision, Workflow: parts[2], DefinitionRevision: definition}, nil
		}
	}
	return hostSuperviseEntry{}, errors.New("expected task-id:prepared-revision:workflow-id:definition-revision")
}

// checkHostSupervisorBatch 在创建宿主前只读核对全部槽；仅预检入口打印通过时的请求上限。
func (command Command) checkHostSupervisorBatch(ctx context.Context, label string, scope app.TaskScope, entries []hostSuperviseEntry, reportSuccess, waitAccepted bool) int {
	budgets := make([]uint64, len(entries))
	blocked := 0
	for i, entry := range entries {
		var budget uint64
		var err error
		if waitAccepted {
			budget, err = command.Service.PreviewManualHostAcceptanceEntryV1(ctx, scope, app.RuntimeHostSupervisedAnchor(entry))
		} else {
			budget, err = command.Service.PreviewManualHostPreparedTask(ctx, scope, app.RuntimeHostSupervisedAnchor(entry))
		}
		if ctx.Err() != nil {
			return ExitCancelled
		}
		if err != nil {
			blocked++
			hint := "check the prepared binding, unused workflow and local provider admission"
			if errors.Is(err, app.ErrTaskConflict) {
				hint = "compare the task revision and workflow binding with the original records"
			} else if errors.Is(err, app.ErrConfigDrift) {
				hint = "compare the current configuration with the frozen binding"
			}
			if _, writeErr := fmt.Fprintf(command.Stderr, "%s: slot %d task %s failed preflight: %s; inspect with yifold task get %s using the same --workspace, --state-dir and config\n", label, i+1, entry.Task, hint, entry.Task); writeErr != nil {
				return ExitFailed
			}
			continue
		}
		budgets[i] = budget
	}
	if blocked > 0 {
		if _, err := fmt.Fprintf(command.Stderr, "Preflight blocked: %d of %d slots; no host or task started.\n", blocked, len(entries)); err != nil {
			return ExitFailed
		}
		return ExitDenied
	}
	if !reportSuccess {
		return ExitOK
	}
	for i, entry := range entries {
		if _, err := fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s request limit %d\n", i+1, entry.Task, entry.Workflow, budgets[i]); err != nil {
			return ExitFailed
		}
	}
	if _, err := fmt.Fprintln(command.Stdout, "Preflight passed at time of check; no host or task started."); err != nil {
		return ExitFailed
	}
	return ExitOK
}

// driveHostSupervisor 仅沿固定清单走一遍；取不到明确安全停点时不再领取下一项。
func (command Command) driveHostSupervisor(ctx context.Context, label string, root *os.Root,
	loadScope func() (app.TaskScope, error), entries []hostSuperviseEntry, waitAccepted bool) int {
	for index, entry := range entries {
		if ctx.Err() != nil {
			return ExitCancelled
		}
		scope, err := loadScope()
		if err != nil {
			fmt.Fprintln(command.Stderr, label+": frozen scope changed; no further task started")
			return ExitDenied
		}
		if waitAccepted {
			// All still-unstarted tasks remain the original independently
			// selected prepared rows; no new pending/changed future slot.
			if code := command.checkHostSupervisorBatch(ctx, label, scope, entries[index:], false, true); code != ExitOK {
				return code
			}
		}
		slot := fmt.Sprintf("slot-%02d", index+1)
		if err := admitHostSupervisorSlot(ctx, root, slot); err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return ExitCancelled
			}
			fmt.Fprintln(command.Stderr, label+": cannot record next slot; stopped")
			return ExitFailed
		}
		options := app.PreparedTaskFirstStartOptions{
			Revision: entry.Revision, WorkflowID: app.WorkflowID(entry.Workflow), DefinitionRevision: entry.DefinitionRevision,
		}
		view, runErr := command.Service.StartManualHostPreparedTask(ctx, scope, entry.Task, options)
		result := "requires_readback"
		safePoint := runErr == nil && hostAttendMayPrompt(view) &&
			(!view.Workflow.Finished || view.Workflow.FinishState == "completed")
		if waitAccepted {
			watch, e := command.Service.BeginManualHostAcceptanceWatchV1(ctx, scope, app.RuntimeHostSupervisedAnchor(entry), view, runErr)
			if e == nil {
				e = command.waitHostSupervisorAcceptanceV1(ctx, loadScope, watch, entry.Task)
			}
			runErr, safePoint = e, e == nil
			if safePoint {
				result = "completed"
			}
		} else if safePoint {
			result = view.Workflow.Phase
		}
		if writeErr := recordHostSupervisorOutcome(ctx, root, slot, result); writeErr != nil {
			return ExitFailed
		}
		if _, err := fmt.Fprintf(command.Stdout, "slot %d: task %s workflow %s %s\n", index+1, entry.Task, entry.Workflow, result); err != nil {
			return ExitFailed
		}
		if !safePoint {
			if runErr != nil {
				if waitAccepted {
					fmt.Fprintln(command.Stderr, label+": original Task acceptance unconfirmed; inspect original task; no further slot started")
				} else {
					fmt.Fprintf(command.Stderr, "%s: inspect the original task before taking action: %q\n", label, runErr)
				}
			}
			if ctx.Err() != nil {
				return ExitCancelled
			}
			return ExitFailed
		}
	}
	// 收尾可以在取消后写完末槽回执，但已观察到取消的监督循环不能报成功。
	if ctx.Err() != nil {
		return ExitCancelled
	}
	return ExitOK
}

// waitHostSupervisorAcceptanceV1 only polls a same-pass anchored original Task.
// Neither blocked/unknown operations nor a missing result are resumed.
func (command Command) waitHostSupervisorAcceptanceV1(ctx context.Context, loadScope func() (app.TaskScope, error), watch *app.ManualHostAcceptanceWatchV1, id app.TaskID) error {
	if _, e := fmt.Fprintln(command.Stderr, "waiting for exact original Task acceptance:", id); e != nil {
		return e
	}
	for {
		if e := ctx.Err(); e != nil {
			return e
		}
		scope, e := loadScope()
		if e != nil {
			return e
		}
		accepted, e := command.Service.ObserveManualHostAcceptanceV1(ctx, scope, watch)
		if e != nil || accepted {
			return e
		}
		timer := time.NewTimer(hostSupervisorAcceptancePoll)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// admitHostSupervisorSlot 串行化取消与下一槽开始；先到的停止请求使本轮没有新的入场记录。
func admitHostSupervisorSlot(ctx context.Context, root *os.Root, slot string) error {
	if present, err := app.ReadRuntimeHostMarker(root, hostDispatchLock); err != nil || !present {
		return errors.New("supervisor dispatch lock missing or invalid")
	}
	release, err := app.AcquireHostControlDispatchGate(ctx, root, true)
	if err != nil {
		return err
	}
	defer release()
	stop, err := app.ReadRuntimeHostMarker(root, app.RuntimeHostCancelMarker)
	if err != nil {
		return err
	}
	if stop {
		return context.Canceled
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeHostSupervisorReceipt(root, slot+".attempting", nil)
}

// recordHostSupervisorOutcome 在同一个门内提交槽结果，避免旧的条件停止从已结算槽跳到下一项。
func recordHostSupervisorOutcome(ctx context.Context, root *os.Root, slot, result string) error {
	// 即使原任务已取消也只允许走这个有内建等待上限的收尾。
	release, err := app.AcquireHostControlDispatchGate(context.WithoutCancel(ctx), root, true)
	if err != nil {
		return err
	}
	defer release()
	return writeHostSupervisorReceipt(root, slot+".outcome", []byte(result+"\n"))
}

// writeHostSupervisorReceipt 持久化窄进程记录；没有任何入口把它读回执行或恢复。
func writeHostSupervisorReceipt(root *os.Root, name string, body []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(body)
	return errors.Join(writeErr, file.Sync(), file.Close())
}
