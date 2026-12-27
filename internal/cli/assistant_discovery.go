// [INPUT]: 公开取材、导出流、探索授权、材料摘要、报告摘要和实验选择。
// [OUTPUT]: 缺口、双角色报告与持久实验任务的离线计划。
// [POS]: 只有 run 加载模型配置。adopt 只创建任务，不派发工作。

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
	"github.com/fxbin/yifold/internal/contract"
)

const discoveryUsage = `机会探索
  yifold assistant discover source --kind case|signal|counterexample (--url <公开 HTTPS 地址> | --stdin --source <出处>) [--match <起始文字>] [--confirm <摘录摘要> [--mandate <委托编号> --revision <当前修订>]]
  yifold assistant discover watch --url <公开 HTTPS 地址> [--match <起始文字>] --every 1h --for 8h --checks 8
  yifold assistant discover outcome --id <探索编号> --workspace <目录> --decision continue|hold|stop --minutes <分钟> --text <观察> --source <出处> [--confirm <候选摘要>]
  yifold assistant discover outcome-status --id <探索编号> --workspace <原目录>
  yifold assistant discover preview [--trial <试验名>] [证据选择参数]
  yifold assistant discover run --allow memory --confirm <确认摘要> [--trial <试验名>] [--config <文件>] [证据选择参数]
  yifold assistant discover report --id <探索编号>
  yifold assistant discover dismiss --id <探索编号> --revision <选择修订> --reason irrelevant|not_now|mistaken --confirm <报告摘要>
  yifold assistant discover reopen --id <探索编号> --revision <选择修订> --confirm <报告摘要>
  yifold assistant discover adopt --id <探索编号> --pick 1|2 --confirm <报告摘要> --workspace <目录>

watch 前台跟踪一条公开信号，首次及变化时输出，不入库。用 source --kind signal 重新确认。
outcome 复盘已立项的实验，确认后记作信号或反例，不改变任务验收状态。
outcome-status 离线查询该实验当前用户复盘与任务状态；自述不代表任务验收。
source 每次重新读取，只有确认摘录后才保存。带 --mandate 与 --revision 时只确认当前待审的公开信号。不会访问模型。
preview 离线选取 explorer 角色最新的意愿、约束、案例、信号和反例。
证据选择参数（八项同时提供）：--mandate <委托编号> --revision <修订> --intent <意愿编号> --signal <信号编号> --constraint <约束编号> --decision-version <决定版本> --case <案例编号> --counterexample <反例编号>
显式选择时，preview 返回材料确认摘要；run 使用材料确认摘要，不使用普通材料摘要。
run 将这份材料发给配置的模型，最多两次单轮请求，可能收费。重复试验不会自动重派。
dismiss 搁置待选报告，reopen 重新打开已搁置报告；显式指定 report 显示的选择修订（初次为 0）及当前报告摘要。两者均离线，不调用模型或执行任务。
adopt 只创建一项用户选定、审查标为 test 的任务，不执行。所有命令支持 --state-dir 和 --json。
`

// discoveryOnceFlag 拒绝重复参数，避免用最后一个值悄悄替换已指定的资料或确认。
type discoveryOnceFlag struct {
	flag.Value
	seen bool
}

func (f *discoveryOnceFlag) Set(value string) error {
	if f.seen {
		return errors.New("参数不能重复")
	}
	if err := f.Value.Set(value); err != nil {
		return err
	}
	f.seen = true
	return nil
}

func (f *discoveryOnceFlag) IsBoolFlag() bool {
	b, ok := f.Value.(interface{ IsBoolFlag() bool })
	return ok && b.IsBoolFlag()
}

// assistantDiscovery 将离线预览、显式双角色调用和最终人工决定分开。
func (command Command) assistantDiscovery(ctx context.Context, args []string, in io.Reader) int {
	if len(args) == 0 {
		fmt.Fprint(command.Stderr, discoveryUsage)
		return ExitUsage
	}
	action := args[0]
	flags := flag.NewFlagSet("discover "+action, flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, discoveryUsage) }
	state := flags.String("state-dir", "", "独立状态目录")
	jsonOut := flags.Bool("json", false, "输出 JSON")
	var trial, id, allow, confirm, path, workspace string
	var pick int
	var source app.DiscoverySource
	var watch app.SignalWatch
	var outcome app.ExperimentOutcome
	var choiceRevision uint64
	var choiceReason string
	var selected app.DiscoverySelection
	var selection *app.DiscoverySelection
	var stdin bool
	switch action {
	case "help", "--help", "-h":
		fmt.Fprint(command.Stdout, discoveryUsage)
		return ExitOK
	case "watch":
		watch.Source.Kind = "signal"
		flags.StringVar(&watch.Source.URL, "url", "", "单个公开 HTTPS 地址")
		flags.StringVar(&watch.Source.Match, "match", "", "定位词")
		flags.DurationVar(&watch.Every, "every", 0, "检查间隔")
		flags.DurationVar(&watch.Duration, "for", 0, "前台时长")
		flags.IntVar(&watch.Checks, "checks", 0, "检查上限")
	case "outcome":
		flags.StringVar(&outcome.ID, "id", "", "探索编号")
		flags.StringVar(&outcome.Workspace, "workspace", "", "原工作区")
		flags.StringVar(&outcome.Decision, "decision", "", "continue、hold 或 stop")
		flags.StringVar(&outcome.Text, "text", "", "实际观察")
		flags.StringVar(&outcome.Source, "source", "", "观察出处")
		flags.IntVar(&outcome.Minutes, "minutes", 0, "实际耗时（分钟）")
		flags.StringVar(&confirm, "confirm", "", "确认复盘")
	case "outcome-status":
		flags.StringVar(&id, "id", "", "探索编号")
		flags.StringVar(&workspace, "workspace", "", "原工作区")
	case "source":
		flags.StringVar(&source.Kind, "kind", "", "材料类型")
		flags.StringVar(&source.URL, "url", "", "公开 HTTPS 地址")
		flags.BoolVar(&stdin, "stdin", false, "从标准输入读取已获授权的导出")
		flags.StringVar(&source.Label, "source", "", "导出出处")
		flags.StringVar(&source.Match, "match", "", "从匹配文字开始取材")
		flags.StringVar(&confirm, "confirm", "", "确认摘录并写入")
		flags.StringVar(&source.MandateID, "mandate", "", "待审信号委托")
		flags.Uint64Var(&source.MandateRevision, "revision", 0, "所见委托修订")
	case "preview", "run":
		flags.StringVar(&trial, "trial", "first", "试验名")
		flags.StringVar(&selected.ID, "mandate", "", "待审信号委托")
		flags.Uint64Var(&selected.Revision, "revision", 0, "所见委托修订")
		flags.StringVar(&selected.IntentID, "intent", "", "意愿编号")
		flags.StringVar(&selected.SignalID, "signal", "", "已审阅信号编号")
		flags.StringVar(&selected.ConstraintID, "constraint", "", "约束编号")
		flags.Uint64Var(&selected.DecisionVersion, "decision-version", 0, "所见决定版本")
		flags.StringVar(&selected.CaseID, "case", "", "案例编号")
		flags.StringVar(&selected.CounterexampleID, "counterexample", "", "反例编号")
		for _, name := range []string{"mandate", "revision", "intent", "signal", "constraint", "decision-version", "case", "counterexample"} {
			f := flags.Lookup(name)
			f.Value = &discoveryOnceFlag{Value: f.Value}
		}
		if action == "run" {
			flags.StringVar(&allow, "allow", "", "允许发送本次记忆材料")
			flags.StringVar(&confirm, "confirm", "", "已核对的材料摘要")
			flags.StringVar(&path, "config", "", "模型配置")
		}
	case "dismiss", "reopen":
		flags.StringVar(&id, "id", "", "探索编号")
		flags.Uint64Var(&choiceRevision, "revision", 0, "所见选择修订（初次为 0，必须指定）")
		flags.StringVar(&confirm, "confirm", "", "已核对的报告摘要")
		if action == "dismiss" {
			flags.StringVar(&choiceReason, "reason", "", "搁置原因")
		}
		flags.VisitAll(func(f *flag.Flag) {
			f.Value = &discoveryOnceFlag{Value: f.Value}
		})
	case "report", "adopt":
		flags.StringVar(&id, "id", "", "探索编号")
		if action == "adopt" {
			flags.IntVar(&pick, "pick", 0, "选择一项方案")
			flags.StringVar(&confirm, "confirm", "", "已核对的报告摘要")
			flags.StringVar(&workspace, "workspace", "", "任务工作区")
		}
	default:
		flags.Usage()
		return ExitUsage
	}
	if err := flags.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitOK
		}
		return ExitUsage
	}
	invalid := flags.NArg() != 0
	selectedCount := 0
	choiceRevisionSet := false
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "revision" && (action == "dismiss" || action == "reopen") {
			choiceRevisionSet = true
		}
		if _, ok := f.Value.(*discoveryOnceFlag); ok && (action == "preview" || action == "run") {
			selectedCount++
		}
		if strings.TrimSpace(f.Value.String()) == "" {
			invalid = true
		}
	})
	if selectedCount != 0 {
		if selectedCount != 8 || selected.Revision == 0 || selected.DecisionVersion == 0 {
			invalid = true
		}
		selection = &selected
	}
	if action == "dismiss" || action == "reopen" {
		if !choiceRevisionSet || !contract.ValidEvidenceDigest(confirm) || action == "dismiss" && choiceReason != "irrelevant" && choiceReason != "not_now" && choiceReason != "mistaken" {
			invalid = true
		}
	}
	if invalid || action == "run" && (allow != "memory" || confirm == "") || action == "adopt" && (pick < 1 || pick > 2 || workspace == "" || confirm == "") || action == "outcome-status" && workspace == "" || flags.Lookup("id") != nil && id == "" && outcome.ID == "" {
		flags.Usage()
		return ExitUsage
	}
	command.Stderr = hostAttendPlainWriter{output: command.Stderr}
	if !*jsonOut {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	var report app.DiscoveryReport
	var err error
	switch action {
	case "watch":
		err = command.Service.WatchSignals(ctx, watch, func(item app.SourceExcerpt) error {
			if *jsonOut {
				return writeJSONChecked(command.Stdout, item)
			}
			_, err := fmt.Fprintf(command.Stdout, "%s 待核对信号 %s\n%s\n摘录摘要 %s\n", item.ObservedAt.Local().Format(time.RFC3339), item.Entry.Source, item.Entry.Text, item.Digest)
			return err
		})
		if err != nil {
			return command.assistantError(err)
		}
		return ExitOK
	case "outcome":
		outcome.StateDir = *state
		v, e := command.Service.ReviewOutcome(ctx, outcome, confirm)
		return command.writeMemoryReview(v, e, *jsonOut)
	case "outcome-status":
		v, e := command.Service.ExperimentOutcomeStatus(ctx, *state, workspace, id)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("experiment outcome status", v)
		}
		fmt.Fprintf(command.Stdout, "实验 %s #%d\n任务 %s · 状态 %s · 修订 %d\n", v.StudyID, v.Pick, v.TaskID, v.TaskState, v.TaskRevision)
		fmt.Fprintln(command.Stdout, "复盘为用户自述，未独立核实，不代表任务验收。")
		if v.Report == nil {
			fmt.Fprintln(command.Stdout, "没有当前有效复盘（未记录、已过期或已撤回）。")
		} else {
			fmt.Fprintf(command.Stdout, "%s · %s\n%s\n", v.Report.ID, v.Report.Kind, v.Report.Text)
		}
		return ExitOK
	case "source":
		if stdin && source.URL != "" || (source.MandateID != "" || source.MandateRevision != 0) && (source.MandateID == "" || source.MandateRevision == 0 || confirm == "" || source.Kind != "signal" || source.URL == "" || stdin || source.Label != "") {
			flags.Usage()
			return ExitUsage
		}
		if stdin {
			source.Export = in
		}
		item, e := command.Service.ReadDiscoverySource(ctx, *state, source, confirm)
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("source", item)
		}
		fmt.Fprintf(command.Stdout, "%s  %s\n%s\n摘录摘要 %s\n", item.Entry.Kind, item.Entry.Source, item.Entry.Text, item.Digest)
		if item.RecordID == "" {
			fmt.Fprintln(command.Stdout, "尚未保存。核对后用相同输入和 --confirm 确认。")
		} else {
			fmt.Fprintln(command.Stdout, "已保存", item.RecordID)
		}
		return ExitOK
	case "preview":
		var p app.DiscoveryPreview
		var e error
		if selection == nil {
			p, e = command.Service.PreviewDiscovery(*state, trial)
		} else {
			p, e = command.Service.PreviewSelectedDiscovery(ctx, *state, trial, *selection)
		}
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("discover", p)
		}
		for _, source := range p.Input.Evidence {
			fmt.Fprintf(command.Stdout, "%s  %s  %s  %s\n", source.Kind, source.ID, source.Text, source.Source)
		}
		if len(p.Missing) > 0 {
			fmt.Fprintln(command.Stdout, "尚缺", strings.Join(p.Missing, ", "), "。请用 memory add --agent explorer 补充。")
		} else {
			fmt.Fprintf(command.Stdout, "探索编号 %s\n材料摘要 %s\n", p.ID, p.Digest)
			if selection != nil {
				fmt.Fprintf(command.Stdout, "材料确认摘要 %s（run 使用此摘要，不是普通材料摘要）\n", p.ConfirmDigest)
			}
		}
		return ExitOK
	case "run":
		base, e := config.LoadAssistantBase(path)
		if e != nil {
			fmt.Fprintln(command.Stderr, "请检查助手的模型配置")
			return ExitUsage
		}
		report, err = command.Service.RunDiscovery(ctx, app.DiscoveryRequest{Config: base, StateDir: *state, Trial: trial, Confirm: confirm, AllowMemory: allow == "memory", Selection: selection})
	case "report":
		report, err = command.Service.DiscoveryHistory(ctx, *state, id)
	case "dismiss", "reopen":
		report, err = command.Service.ChooseDiscovery(ctx, app.DiscoveryChoiceRequest{StateDir: *state, ID: id, Action: action, Reason: choiceReason, ExpectedRevision: choiceRevision, Confirm: confirm})
	case "adopt":
		result, e := command.Service.AdoptDiscovery(ctx, app.Adoption{StateDir: *state, Workspace: workspace, ID: id, Pick: pick, Confirm: confirm})
		if e != nil {
			return command.assistantError(e)
		}
		if *jsonOut {
			return command.writeJSONOutput("experiment", result)
		}
		fmt.Fprintf(command.Stdout, "已创建实验任务 %s  修订 %d\n%s\n待审计划 %s，尚未执行。\n", result.Task.ID, result.Task.Revision, result.Task.Definition.Goal, result.Plan.Digest)
		return ExitOK
	}
	if err != nil {
		return command.assistantError(err)
	}
	if *jsonOut {
		// CLI 必须明确显示初始修订 0；持久回执仍可省略旧版零值。
		return command.writeJSONOutput("discovery", struct {
			app.DiscoveryReport
			ChoiceRevision uint64 `json:"choice_revision"`
		}{DiscoveryReport: report, ChoiceRevision: report.ChoiceRevision})
	}
	fmt.Fprintln(command.Stdout, report.ID, report.Phase)
	if report.Phase == "awaiting_choice" || report.Phase == "dismissed" || report.ChoiceRevision != 0 {
		fmt.Fprintln(command.Stdout, "选择修订", report.ChoiceRevision)
	}
	if report.ChoiceReason != "" {
		fmt.Fprintln(command.Stdout, "搁置原因", report.ChoiceReason)
	}
	if report.TaskID != "" {
		fmt.Fprintln(command.Stdout, "已立项", report.TaskID)
	}
	if report.Digest == "" {
		fmt.Fprintln(command.Stdout, "未形成完整报告。请核对既有运行，不会重发。")
		return ExitOK
	}
	for _, e := range report.Input.Evidence {
		fmt.Fprintf(command.Stdout, "[%s] %s  %s  %s\n", e.Kind, e.Text, e.Source, e.ID)
	}
	for i, h := range report.Options {
		c := report.Reviews[i]
		fmt.Fprintf(command.Stdout, "\n%d. %s [%s]\n客户 %s\n假设 %s\n实验 %s\n成功 %s\n停止 %s\n反驳 %s\n缺口 %s\n", i+1, h.Title, c.Verdict, h.Customer, h.Claim, h.Experiment, h.Success, h.Stop, c.Objection, c.Gap)
	}
	fmt.Fprintln(command.Stdout, "报告摘要", report.Digest)
	return ExitOK
}
