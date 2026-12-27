// [INPUT]: 命令行指定的观察来源、单次提醒、任务、委托期限和检查限额。
// [OUTPUT]: 带来源的简报、委托控制与前台变化流和独立宿主回执。
// [POS]: 不读取模型配置。工作区只用于定位明确选择的持久任务。

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
)

const mandateUsage = `工作接续与长期委托
  yifold assistant brief [--allow todo,calendar,reminder] [--workspace <目录> --goal <任务编号>]
  yifold assistant mandate create --title <职责> --allow <类别> --every 24h --for 168h --checks 7
  yifold assistant mandate create --title <职责> --allow todo --remind-todo <待办编号> --every 1h --for 24h --checks 24
  yifold assistant mandate track --title <职责> --signal <信号编号> --url <原 HTTPS 地址> [--match <定位词>] --every 6h --for 168h --checks 28
  yifold assistant mandate review --id <委托编号> --revision <当前修订> --intent <意愿编号> --signal <新信号编号> [--constraint <约束编号>]
  yifold assistant mandate decide --id <委托编号> --revision <修订> --intent <意愿编号> --signal <新信号编号> [--constraint <约束编号>] --choice follow_up|defer|irrelevant|mistaken|withdraw [--until <RFC3339>] [--version <决定版本>] [--confirm <摘要>]
  yifold assistant mandate decision-status --id <委托编号> --revision <修订> --intent <意愿编号> --signal <新信号编号> [--constraint <约束编号>]
  yifold assistant mandate follow-up --id <委托编号> --revision <修订> --intent <意愿编号> --signal <新信号编号> [--constraint <约束编号>] --version <决定版本> --text <明确待办> --due <RFC3339> [--confirm <摘要>]
  yifold assistant mandate follow-up-status --id <跟进回执编号>
  yifold assistant mandate ack --id <委托编号> --revision <当前修订> --confirm <变化摘要>
  yifold assistant mandate list|inbox
  yifold assistant mandate status|tick --id <委托编号>
  yifold assistant mandate pause|resume|revoke --id <委托编号> --revision <当前修订>
  yifold assistant mandate start --id <委托编号> --revision <当前修订>
  yifold assistant mandate host --id <委托编号>
  yifold assistant mandate watch --id <委托编号> --duration 1h

track 只登记。公开信号在 tick、watch 或 start 时联网。变化后停止，ack 核对摘要后可重新 start。
inbox 离线集中查看需处理的委托，不读取网页正文。review 离线核对已确认的指定摘录和目标，不写入或授权。follow-up 只有有效 follow_up 决定并确认明确待办时创建一次本地记录，不执行任务。ack 不会保存摘录或追加次数。
默认只读。--remind-todo 只在指定待办逾期未完成时写一次本地提醒，不能绑定其他来源或任务。
create 也可用 --goal <任务编号> --workspace <目录> 绑定任务。tick、watch、start 需再次指定原工作区。
start 在 macOS 或 Linux 独立值守到原期限或额度用完。pause / revoke 停止值守，恢复后需重新 start。
每次到期只检查一次，额度用完、暂停、撤销或过期后停止。watch 限时前台运行，仅在观察发生变化时输出。
所有命令支持 --state-dir <目录> 和 --json。
`

// assistantMandate 严格按动作解析选项，避免把授权范围误用于另一个动作。
func (command Command) assistantMandate(ctx context.Context, args []string) int {
	action := args[0]
	args = args[1:]
	if action == "mandate" {
		if len(args) == 0 {
			fmt.Fprint(command.Stderr, mandateUsage)
			return ExitUsage
		}
		action, args = args[0], args[1:]
	}
	if action == "--help" || action == "help" || action == "-h" {
		fmt.Fprint(command.Stdout, mandateUsage)
		return ExitOK
	}
	flags := flag.NewFlagSet("assistant "+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, mandateUsage) }
	cmd := app.MandateCommand{Action: action}
	var spec app.AssistantMandateSpec
	var signal app.SignalRequest
	var review app.SignalReviewRequest
	var decision app.SignalDecisionRequest
	var follow app.SignalFollowupRequest
	var until, due string
	var raw string
	var duration time.Duration
	flags.StringVar(&cmd.StateDir, "state-dir", "", "状态根")
	jsonOut := flags.Bool("json", false, "逐行输出 JSON")
	switch action {
	case "brief", "create":
		flags.StringVar(&raw, "allow", "", "要核对的本地资料")
		flags.StringVar(&cmd.Workspace, "workspace", "", "目标工作区")
		flags.StringVar(&spec.GoalID, "goal", "", "持久任务编号")
		if action == "create" {
			flags.StringVar(&spec.RemindTodo, "remind-todo", "", "逾期时创建一次本地提醒的待办编号")
			flags.StringVar(&spec.Title, "title", "", "委托标题")
			flags.DurationVar(&spec.Every, "every", 0, "检查间隔")
			flags.DurationVar(&duration, "for", 0, "有效期")
			flags.IntVar(&spec.Checks, "checks", 0, "最多检查次数")
		}
	case "track":
		flags.StringVar(&signal.Title, "title", "", "委托标题")
		flags.StringVar(&signal.RecordID, "signal", "", "已保存的信号")
		flags.StringVar(&signal.URL, "url", "", "再次指定公开网址")
		flags.StringVar(&signal.Match, "match", "", "原定位词")
		flags.DurationVar(&signal.Every, "every", 0, "至少 15 分钟")
		flags.DurationVar(&signal.Duration, "for", 0, "跟踪期限")
		flags.IntVar(&signal.Checks, "checks", 0, "最多检查次数")
	case "review", "decide", "decision-status", "follow-up":
		flags.StringVar(&cmd.ID, "id", "", "委托编号")
		flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		flags.StringVar(&review.IntentID, "intent", "", "用户选择的意愿")
		flags.StringVar(&review.SignalID, "signal", "", "本次变化后已确认的信号")
		flags.StringVar(&review.ConstraintID, "constraint", "", "用户选择的约束")
		if action == "decide" {
			flags.StringVar(&decision.Choice, "choice", "", "事件级选择")
			flags.StringVar(&until, "until", "", "决定截止时刻 RFC3339")
			flags.Uint64Var(&decision.ExpectedVersion, "version", 0, "所见决定版本")
			flags.StringVar(&cmd.Confirm, "confirm", "", "已核对决定摘要")
		}
		if action == "follow-up" {
			flags.Uint64Var(&follow.DecisionVersion, "version", 0, "已确认决定版本")
			flags.StringVar(&follow.Text, "text", "", "用户明确选择的待办内容")
			flags.StringVar(&due, "due", "", "待办截止时刻 RFC3339")
			flags.StringVar(&cmd.Confirm, "confirm", "", "已核对跟进摘要")
		}
	case "follow-up-status":
		flags.StringVar(&cmd.ID, "id", "", "跟进回执编号")
	case "ack":
		flags.StringVar(&cmd.ID, "id", "", "委托编号")
		flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		flags.StringVar(&cmd.Confirm, "confirm", "", "已核对的变化摘要")
	case "list", "inbox":
	case "host", "start", "serve", "status", "pause", "resume", "revoke", "watch", "tick":
		flags.StringVar(&cmd.ID, "id", "", "委托编号")
		switch action {
		case "start", "serve":
			flags.StringVar(&cmd.Workspace, "workspace", "", "原目标工作区")
			flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		case "pause", "resume", "revoke":
			flags.Uint64Var(&cmd.Revision, "revision", 0, "所见修订")
		case "watch", "tick":
			flags.StringVar(&cmd.Workspace, "workspace", "", "原目标工作区")
			if action == "watch" {
				flags.DurationVar(&duration, "duration", 0, "前台值守时长")
			}
		}
	default:
		flags.Usage()
		return ExitUsage
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	invalid := flags.NArg() != 0 || (action == "review" || action == "decide" || action == "decision-status" || action == "follow-up") && (review.IntentID == "" || review.SignalID == "") || action == "follow-up" && (follow.DecisionVersion == 0 || follow.Text == "" || due == "") || action == "decide" && (decision.Choice == "" || (decision.Choice == "withdraw") != (until == "")) || action == "ack" && cmd.Confirm == "" || action == "track" && (signal.Title == "" || signal.RecordID == "" || signal.URL == "" || signal.Every <= 0 || signal.Duration <= 0 || signal.Checks <= 0)
	flags.Visit(func(f *flag.Flag) {
		if strings.TrimSpace(f.Value.String()) == "" {
			invalid = true
		}
	})
	if invalid || flags.Lookup("id") != nil && cmd.ID == "" || flags.Lookup("revision") != nil && cmd.Revision == 0 {
		flags.Usage()
		return ExitUsage
	}
	if !*jsonOut {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	emit := func(v app.MandateView) error {
		if *jsonOut {
			return writeJSONChecked(command.Stdout, v)
		}
		return writeMandate(command.Stdout, v)
	}
	var result app.MandateView
	var err error
	switch action {
	case "brief", "create":
		d, e := app.SelectAssistant("organizer", "")
		if e != nil {
			return command.assistantError(e)
		}
		if action == "brief" && raw == "" && spec.GoalID == "" {
			raw = "calendar,todo,reminder"
		}
		spec.Sources, err = config.ParseAssistantAccess(d, raw)
		if err != nil {
			fmt.Fprintln(command.Stderr, err)
			return ExitUsage
		}
		if action == "brief" {
			b, e := command.Service.Brief(ctx, app.BriefScope{StateDir: cmd.StateDir, Sources: spec.Sources, Workspace: cmd.Workspace, GoalID: spec.GoalID})
			if e != nil {
				return command.assistantError(e)
			}
			if *jsonOut {
				return command.writeJSONOutput("brief", b)
			}
			if e = writeBrief(command.Stdout, b); e != nil {
				return command.assistantError(e)
			}
			return ExitOK
		}
		spec.Until = time.Now().Add(duration)
		result, err = command.Service.CreateMandate(ctx, cmd.StateDir, cmd.Workspace, spec)
	case "track":
		signal.StateDir = cmd.StateDir
		result, err = command.Service.TrackSignal(ctx, signal)
	case "follow-up", "follow-up-status":
		var v app.SignalFollowupView
		if action == "follow-up-status" {
			v, err = command.Service.SignalFollowupStatus(ctx, cmd.StateDir, cmd.ID)
		} else {
			review.StateDir, review.ID, review.Revision = cmd.StateDir, cmd.ID, cmd.Revision
			follow.SignalReviewRequest = review
			follow.Due, err = time.Parse(time.RFC3339, due)
			if err != nil {
				fmt.Fprintln(command.Stderr, "截止时间须使用 RFC3339")
				return ExitUsage
			}
			v, err = command.Service.PrepareSignalFollowup(ctx, follow, cmd.Confirm)
		}
		if err != nil {
			return command.assistantError(err)
		}
		if *jsonOut {
			return command.writeJSONOutput("followup", v)
		}
		_, err = fmt.Fprintf(command.Stdout, "%s · %s · 决定版本 %d\n截止 %s · 待办 %s · %s\n确认摘要 %s\n", v.ID, v.State, v.DecisionVersion, v.Due.Format(time.RFC3339), v.TodoID, v.TodoStatus, v.Digest)
		if err != nil {
			return command.assistantError(err)
		}
		if v.Text != "" {
			if _, err = fmt.Fprintln(command.Stdout, "明确待办：", v.Text); err != nil {
				return command.assistantError(err)
			}
		}
		if v.State == "pending" {
			if _, err = fmt.Fprintln(command.Stdout, "写入结果需人工对账；不会自动重派。"); err != nil {
				return command.assistantError(err)
			}
		}
		return ExitOK
	case "decide", "decision-status":
		review.StateDir, review.ID, review.Revision = cmd.StateDir, cmd.ID, cmd.Revision
		if action == "decision-status" {
			v, e := command.Service.SignalDecisionStatus(ctx, review)
			if e != nil {
				return command.assistantError(e)
			}
			if *jsonOut {
				return command.writeJSONOutput("signal decision status", v)
			}
			_, e = fmt.Fprintf(command.Stdout, "决定状态 %s · 版本 %d · %s · %s\n", v.State, v.Version, v.Choice, v.Until.Format(time.RFC3339))
			if e != nil {
				return command.assistantError(e)
			}
			return ExitOK
		}
		decision.SignalReviewRequest = review
		if until != "" {
			decision.Until, err = time.Parse(time.RFC3339, until)
			if err != nil {
				fmt.Fprintln(command.Stderr, "截止时间须使用 RFC3339")
				return ExitUsage
			}
		}
		v, e := command.Service.DecideSignal(ctx, decision, cmd.Confirm)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("signal decision", v)
		}
		_, e = fmt.Fprintf(command.Stdout, "%s · 修订 %d · 意愿 %s · 信号 %s · 约束 %s\n决定 %s · 版本 %d · 截止 %s\n确认摘要 %s · 已保存 %t\n仅记录事件级选择，不授权执行。\n", v.ID, v.Revision, v.IntentID, v.SignalID, v.ConstraintID, v.Choice, v.Version, v.Until.Format(time.RFC3339), v.Digest, v.Saved)
		if e != nil {
			return command.assistantError(e)
		}
		return ExitOK
	case "review":
		review.StateDir, review.ID, review.Revision = cmd.StateDir, cmd.ID, cmd.Revision
		v, e := command.Service.ReviewSignal(ctx, review)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("signal review", v)
		}
		if e = writeSignalReview(command.Stdout, v); e != nil {
			return command.assistantError(e)
		}
		return ExitOK
	case "inbox":
		issues, e := command.Service.MandateInbox(ctx, cmd.StateDir)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("inbox", issues)
		}
		if len(issues) == 0 {
			fmt.Fprintln(command.Stdout, "当前没有需要核对的委托。")
		}
		for _, item := range issues {
			fmt.Fprintln(command.Stdout, item.Title, "·", item.Detail, "·", item.ID)
		}
		return ExitOK
	case "list":
		views, e := command.Service.ListMandates(ctx, cmd.StateDir)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("mandates", views)
		}
		if len(views) == 0 {
			fmt.Fprintln(command.Stdout, "暂无本地委托。")
		}
		for _, v := range views {
			if e = emit(v); e != nil {
				return command.assistantError(e)
			}
		}
		return ExitOK
	case "host", "start", "serve":
		emitHost := func(host app.MandateHost) error {
			if *jsonOut {
				return writeJSONChecked(command.Stdout, host)
			}
			_, e := fmt.Fprintf(command.Stdout, "%s  宿主 %s  %s  启动修订 %d\n", host.ID, host.State, host.Session, host.Revision)
			return e
		}
		if action == "serve" {
			err = command.Service.ServeMandate(ctx, cmd, emitHost)
		} else {
			cmd.Action = "status"
			var v app.MandateView
			v, err = command.Service.RunMandate(ctx, cmd)
			var host app.MandateHost
			if err == nil {
				if action == "host" {
					host, err = command.Service.HostStatus(ctx, cmd.StateDir, cmd.ID)
				} else if v.Revision != cmd.Revision || (v.Phase != "due" && v.Phase != "waiting") {
					err = errors.New("请核对委托修订、状态和检查额度")
				} else {
					host, err = startMandateHost(ctx, cmd)
				}
				if err == nil {
					err = emitHost(host)
				}
			}
		}
		if err != nil {
			return command.assistantError(err)
		}
		return ExitOK
	case "watch":
		if err = command.Service.WatchMandate(ctx, cmd, duration, emit); err != nil {
			return command.assistantError(err)
		}
		return ExitOK
	default:
		result, err = command.Service.RunMandate(ctx, cmd)
	}
	if err == nil {
		err = emit(result)
	}
	if err != nil {
		return command.assistantError(err)
	}
	return ExitOK
}

// writeBrief 标记实际覆盖范围和冲突编号，不以缺失资料推断正常。
func writeBrief(w io.Writer, b app.AssistantBrief) error {
	var out strings.Builder
	fmt.Fprintf(&out, "%s  %s  共 %d 项\n", b.At.Local().Format(time.DateTime), b.Status, len(b.Items))
	for _, c := range b.Coverage {
		fmt.Fprintf(&out, "%s=%s  ", c.Category, c.Status)
	}
	out.WriteByte('\n')
	if b.NextAction != "" {
		fmt.Fprintf(&out, "优先处理  %s  %s\n", b.NextAction, b.FocusID)
	}
	if g := b.Goal; g != nil {
		fmt.Fprintf(&out, "任务 %s  修订 %d  %s  剩余 %d 项  待对账 %d\n", g.ID, g.Revision, g.State, g.Remaining, g.Reconcile)
	}
	for _, item := range b.Items {
		fmt.Fprintf(&out, "- %s  %s  %s", item.Status, item.Category, item.Text)
		if item.At != nil {
			fmt.Fprintf(&out, "  %s", item.At.Local().Format(time.DateTime))
		}
		if item.Until != nil {
			fmt.Fprintf(&out, " 至 %s", item.Until.Local().Format(time.DateTime))
		}
		fmt.Fprintf(&out, "  [%s]", item.ID)
		if len(item.Conflicts) > 0 {
			fmt.Fprintf(&out, "  冲突 %s", strings.Join(item.Conflicts, ", "))
		}
		out.WriteByte('\n')
	}
	_, err := io.WriteString(w, out.String())
	return err
}

// writeMandate 同时展示检查次数和状态，避免把未触发误报为已检查。
func writeMandate(w io.Writer, v app.MandateView) error {
	if _, err := fmt.Fprintf(w, "%s  %s  修订 %d  %s  检查 %d/%d  范围 %v %s\n", v.ID, v.Spec.Title, v.Revision, v.Phase, len(v.History), v.Spec.Checks, v.Spec.Sources, v.Spec.GoalID); err != nil {
		return err
	}
	if source := v.Spec.Signal; source != nil {
		if _, err := fmt.Fprintln(w, "公开信号", source.RecordID, "有效至", v.Spec.Until.Local().Format(time.DateTime)); err != nil {
			return err
		}
		if len(v.History) == 0 {
			return nil
		}
		last := v.History[len(v.History)-1]
		if _, err := fmt.Fprintln(w, "上次检查", last.At.Local().Format(time.DateTime), last.Signal); err != nil {
			return err
		}
		if v.Excerpt != nil {
			if _, err := fmt.Fprintln(w, "未入库摘录", v.Excerpt.Entry.Text); err != nil {
				return err
			}
		}
		if last.Signal == "changed" {
			_, err := fmt.Fprintln(w, "跟踪已停止。请用 discover source 核对公开材料，保存确认的摘录后用 mandate review 核对目标，再按需用 mandate ack 确认变化摘要", last.Digest)
			return err
		}
		if v.Phase == "waiting" {
			_, err := fmt.Fprintln(w, "下次", v.Next.Local().Format(time.DateTime))
			return err
		}
		return nil
	}
	if v.Spec.RemindTodo != "" {
		status := v.ReminderState
		if status == "" {
			status = "未触发"
		}
		if _, err := fmt.Fprintln(w, "单次本地提醒", v.Spec.RemindTodo, status, v.ReminderID); err != nil {
			return err
		}
		if status == "pending" {
			if _, err := fmt.Fprintln(w, "结果未确认，不会重试。请按提醒编号核对 reminder list --all。"); err != nil {
				return err
			}
		}
	}
	if len(v.History) > 0 {
		last := v.History[len(v.History)-1]
		if _, err := fmt.Fprintf(w, "最近检查 %s  %s  %d 项\n", last.At.Local().Format(time.DateTime), last.Status, last.Count); err != nil {
			return err
		}
	}
	if v.Phase == "waiting" || v.Phase == "due" {
		if _, err := fmt.Fprintf(w, "下次 %s  有效至 %s  当前判断 %s\n", v.Next.Local().Format(time.DateTime), v.Spec.Until.Local().Format(time.DateTime), v.Assessment); err != nil {
			return err
		}
	}
	if v.Change != nil {
		return writeBrief(w, *v.Change)
	}
	if v.Checked {
		_, err := fmt.Fprintln(w, "本次已检查，结果无变化。")
		return err
	}
	return nil
}

// writeSignalReview 只展示已选择的记录，不把比较结果当成目标相关性证明。
func writeSignalReview(w io.Writer, v app.SignalReview) error {
	var out strings.Builder
	fmt.Fprintf(&out, "%s  修订 %d  核对时间 %s\n", v.ID, v.Revision, v.At.Format(time.RFC3339))
	fmt.Fprintf(&out, "用户意愿 [%s] %s\n", v.Intent.ID, v.Intent.Text)
	if v.Constraint != nil {
		fmt.Fprintf(&out, "用户约束 [%s] %s\n", v.Constraint.ID, v.Constraint.Text)
	}
	fmt.Fprintf(&out, "原绑定摘录 [%s] %s\n比较基准摘要 %s\n", v.Original.ID, v.Original.Text, v.BaselineDigest)
	fmt.Fprintf(&out, "本次观察 %s 摘要 %s\n已确认摘录 [%s] %s\n来源 %s · 录入时间 %s\n", v.Change.At.Format(time.RFC3339), v.Change.Digest, v.Signal.ID, v.Signal.Text, v.Signal.Source, v.Signal.Created.Format(time.RFC3339))
	fmt.Fprintln(&out, v.Evidence)
	for _, gap := range v.Gaps {
		fmt.Fprintln(&out, "待核实：", gap)
	}
	fmt.Fprintln(&out, "下一步：", v.NextCheck)
	_, err := io.WriteString(w, out.String())
	return err
}
