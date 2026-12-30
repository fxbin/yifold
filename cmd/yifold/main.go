// [INPUT]: 进程参数和系统信号。
// [OUTPUT]: CLI 退出码和取消上下文。
// [POS]: 个人助手和离线证据核对跳过凭据预加载。

// Package main 提供 YiFold CLI 进程入口：建立可取消根上下文，并将两次中断
// 分别映射为优雅取消和强制退出；只读观察、离线核对及居留握手入口不预加载本地凭据。
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
)

// main 建立可取消根上下文，并将两次中断分别映射为优雅取消和强制退出。
func main() {
	if handled, code := app.LaunchTrustedEvaluationChild(os.Args[1:]); handled {
		os.Exit(code)
	}
	// 离线核对、本机冷查与居留握手前不加载凭据，其余保持原顺序。
	if !credentialFreeCommand(os.Args[1:]) {
		app.LoadLocalCredentials()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	go func() {
		<-signals
		cancel()
		// 第一次信号由 Loop 持久化为取消；第二次表示不再等待优雅清理。
		<-signals
		os.Exit(130)
	}()
	os.Exit(cli.Run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}

// credentialFreeCommand 保持精确只读命令与不需要凭据的入口绑定。
func credentialFreeCommand(args []string) bool {
	if len(args) > 0 && args[0] == "inspect" && cli.IsSkillStageObservationCommand(args[1:]) {
		return true
	}
	if len(args) > 0 && (args[0] == "assistant" || args[0] == "acp") {
		return true
	}
	if len(args) >= 2 && (args[0] == "package" || args[0] == "packages") && args[1] == "inspect" {
		return true
	}
	if len(args) >= 2 && (args[0] == "skills" || args[0] == "skill") {
		switch args[1] {
		case "inspect-source", "review-source", "review-candidate", "review-candidate-source", "review-reference-candidate-source",
			"install-reviewed", "status-reviewed", "enable-reviewed", "disable-reviewed",
			"list-configured", "show-configured", "review-accepted-reuse", "review-accepted-reference-reuse", "review-failed-reuse", "review-failed-reference-reuse", "review-accepted-transfer", "review-accepted-author-history", "install-accepted-candidate", "install-accepted-reference-candidate", "install-accepted-transfer", "install-accepted-reference-transfer", "review-learning-opportunities", "compare-observed-reuse", "review-author-draft", "review-mcp-author-draft", "create-reviewed-author-task", "read-reviewed-author-task", "create-reviewed-mcp-author-task", "read-reviewed-mcp-author-task", "review-author-plan", "prepare-reviewed-author-plan", "read-author-plan", "review-mcp-author-plan", "prepare-reviewed-mcp-author-plan", "read-mcp-author-plan":
			return true
		}
	}
	if len(args) >= 2 && args[0] == "mcp" && args[1] == "inspect-contained-run" {
		return true
	}
	if len(args) >= 2 && args[0] == "workflow" {
		switch args[1] {
		case "builder-agent-root-pair", "builder-agent-parallel-roots-preview", "builder-agent-parallel-roots-status", "builder-agent-parallel-roots-settle", "builder-agent-parallel-auto-join-preview", "builder-agent-parallel-join-preview", "builder-agent-parallel-join-status", "builder-agent-parallel-human-preview", "builder-agent-parallel-human-decide", "builder-agent-parallel-accepted-handoff", "builder-agent-parallel-evidence", "builder-agent-join-target-preview", "builder-agent-role-inspect", "project-verify", "project-verify-single":
			return true
		}
	}
	if len(args) >= 3 && args[0] == "runtime-host" && args[1] == "service" {
		switch args[2] {
		case "supervisor-witness", "goal-watch-start", "goal-watch-status", "goal-watch-stop", "goal-watch-takeover", "goal-watch-child-v1",
			"builder-auto-join-start", "builder-auto-join-status", "builder-auto-join-child-v1":
			return true
		}
	}
	if len(args) >= 3 && args[0] == "runtime-host" && args[1] == "service" && (args[2] == "start" || args[2] == "resident-child-v1" || args[2] == "minimax-probe-review" || args[2] == "minimax-probe" || args[2] == "minimax-review" || args[2] == "minimax-reserve" || args[2] == "minimax-start") {
		return true
	}
	if len(args) >= 3 && args[0] == "runtime-host" && ((args[1] == "service" || args[1] == "recovery") && args[2] == "status" || args[1] == "service" && args[2] == "resident-status") {
		return true
	}
	if len(args) >= 2 && args[0] == "task" {
		switch args[1] {
		case "issue-observe", "pr-ci-observe": // 旧命令只输出迁移提示。
			return true
		case "goal-dag-preview", "issue-plan-check", "pr-checkout-inspect", "pr-snapshot-check", "delivery-check",
			"builder-coordinator-preview", "builder-coordinator-status", "builder-coordinator-save-preview", "builder-coordinator-save", "builder-coordinator-save-status", "review-builder-join-progress", "confirm-builder-join-progress", "read-builder-join-progress", "review-goal-bounded-sequence", "grant-goal-bounded-sequence", "read-goal-bounded-sequence", "review-goal-bounded-sequence-plan-repair", "grant-goal-repaired-tail", "read-goal-repaired-tail", "draft-goal-next-batch", "review-completed-goal-followup", "create-reviewed-completed-goal-followup", "read-completed-goal-followup-creation", "review-prepared-goal-worker-memory", "review-prepared-skill", "review-prepared-reference-skill", "review-prepared-skill-option", "resume-goal-handoff", "review-goal-continuation", "read-goal-continuation",
			"review-deferred-goal-continuation", "grant-deferred-goal-continuation", "read-deferred-goal-continuation", "review-goal-sequence-continuation", "grant-goal-sequence-continuation", "read-goal-sequence-continuation", "review-goal-sequence-plan-repair", "review-goal-sequence-final-plan-repair", "preview-accepted-join", "create-accepted-join", "read-accepted-join", "review-goal-aggregate-acceptance", "confirm-goal-aggregate-acceptance", "read-goal-aggregate-acceptance":
			return true
		}
	}
	return false
}
