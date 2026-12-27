// [INPUT]: 显式工作区、启动确认和有界 stdin 文本。
// [OUTPUT]: 本机目录、无模型握手或一次外部回合的终态。
// [POS]: 与 Studio 共用 App 连接，不开放 shell 或自动下载。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

func (command Command) acp(ctx context.Context, args []string, stdin io.Reader) int {
	usage := func() int {
		fmt.Fprintln(command.Stderr, "用法见 yifold --help 的 acp list、probe 和 prompt")
		return ExitUsage
	}
	if len(args) == 0 {
		return usage()
	}
	f := flag.NewFlagSet("acp", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	var q app.ACPRequest
	f.StringVar(&q.Workspace, "workspace", "", "项目绝对路径")
	jsonMode := f.Bool("json", false, "NDJSON")
	switch args[0] {
	case "list":
	case "prompt":
		f.StringVar(&q.Session, "session", "", "恢复外部会话")
		f.BoolVar(&q.Network, "network", false, "允许外部 Agent 联网")
		f.BoolVar(&q.UseKey, "use-key", false, "仅传递目录标出的环境凭据")
		fallthrough
	case "probe":
		q.Probe = args[0] == "probe"
		f.StringVar(&q.Agent, "agent", "", "启动项")
		f.StringVar(&q.Digest, "confirm", "", "已核对的摘要")
	default:
		return usage()
	}
	if f.Parse(args[1:]) != nil || f.NArg() != 0 || q.Workspace == "" || !uniqueSnapshotFlags(args[1:], &appCommandFlags{FlagSet: f}) {
		return usage()
	}
	if args[0] == "list" {
		rows, err := command.Service.ACPAgents(q.Workspace)
		if err != nil {
			fmt.Fprintln(command.Stderr, err)
			return ExitFailed
		}
		if *jsonMode {
			return command.writeJSONOutput("acp list", rows)
		}
		for _, r := range rows {
			fmt.Fprintf(command.Stdout, "%s · %s · %s %v · CLI=%t · %s · %s · %s\n", r.ID, r.Name, r.Adapter, r.Args, r.CLIInstalled, r.Executable, r.KeyEnv, r.Digest)
		}
		return ExitOK
	}
	if q.Agent == "" || q.Digest == "" || q.UseKey && !q.Network {
		return usage()
	}
	if !q.Probe {
		data, err := io.ReadAll(io.LimitReader(stdin, (64<<10)+1))
		if err != nil || len(data) > 64<<10 {
			return usage()
		}
		q.Text = string(data)
	}
	if ctx.Err() != nil {
		return ExitFailed
	}
	var c app.ACPConnection
	v, err := c.Start(q)
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	cancelled := ctx.Done()
	for v.Running {
		select {
		case <-cancelled:
			_ = c.Stop(v.ID)
			cancelled = nil
		case <-ticker.C:
		}
		v, err = c.Read(v.ID)
		if err != nil {
			break
		}
	}
	if closeErr := c.Shutdown(8 * time.Second); (closeErr != nil && v.Phase != "unknown") || err != nil {
		fmt.Fprintln(command.Stderr, "ACP 结果未确认")
		return ExitFailed
	}
	v.Connected = false
	if *jsonMode {
		if code := command.writeJSONOutput("acp", v); code != ExitOK {
			return code
		}
	} else {
		fmt.Fprintf(command.Stdout, "%s · %s · %s · 会话 %s · 恢复 %t · 历史加载 %t\n", v.Agent, v.Phase, v.StopReason, v.Session, v.Capabilities.Resume, v.Capabilities.Load)
		if v.Answer != "" {
			fmt.Fprintln(command.Stdout, v.Answer)
		}
		if v.Detail != "" {
			fmt.Fprintln(command.Stderr, v.Detail)
		}
	}
	if v.Phase == "ready" || v.Phase == "finished" && v.StopReason == "end_turn" {
		return ExitOK
	}
	return ExitFailed
}
