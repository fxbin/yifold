// [INPUT]: 用户显式命令、角色与带时区的日程时间。
// [OUTPUT]: 离线角色目录、记忆维护、日程维护和今日清单。
// [POS]: 写入仅由用户明确发起。此路径不解析模型配置、读取凭据或联网。

package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/contract"
)

// personalArgs 以动作限制可用参数，防止误将无效选项当成成功写入。
type personalArgs struct {
	session, run, confirm                                               string
	all                                                                 bool
	category                                                            contract.AgentCapability
	action, agent, definition, state, id, text, kind, source, at, until string
	ttl                                                                 time.Duration
	json                                                                bool
}

// parsePersonal 仅接受本地目录和资料命令。未知动词失败关闭。
func (command Command) parsePersonal(args []string) (personalArgs, error) {
	f := personalArgs{category: contract.AgentCapability(args[0])}
	args = args[1:]
	flags := flag.NewFlagSet("assistant "+string(f.category), flag.ContinueOnError)
	flags.SetOutput(command.Stderr)
	flags.Usage = func() { fmt.Fprint(command.Stderr, assistantUsage) }
	flags.BoolVar(&f.json, "json", false, "输出 JSON")
	if f.category != "agents" {
		flags.StringVar(&f.agent, "agent", "", "资料所属角色，默认 organizer")
		flags.StringVar(&f.definition, "definition", "", "角色定义文件")
		flags.StringVar(&f.state, "state-dir", "", "状态根")
	}
	if f.category != "agents" && f.category != "today" {
		if len(args) == 0 {
			return f, errors.New("请输入资料操作，详见 yifold assistant --help")
		}
		f.action, args = args[0], args[1:]
		switch f.action {
		case "--help", "-h", "help":
			flags.Usage()
			return f, flag.ErrHelp
		case "list":
			flags.BoolVar(&f.all, "all", false, "含已关闭或已过期的本地记录")
		case "candidates", "skip":
			if f.category != contract.CapabilityMemory {
				return f, errors.New("只支持记忆操作")
			}
			flags.StringVar(&f.session, "session", "", "同角色会话")
			if f.action == "candidates" {
				flags.StringVar(&f.run, "before", "", "从指定轮次向前翻页")
				flags.BoolVar(&f.all, "include-reviewed", false, "含已处理但当前未保存的自述")
			} else {
				flags.StringVar(&f.run, "run", "", "指定轮次")
			}
		case "learn", "correct":
			if f.category != contract.CapabilityMemory {
				return f, errors.New("只支持记忆操作")
			}
			flags.StringVar(&f.confirm, "confirm", "", "核对后的摘要")
			if f.action == "learn" {
				flags.StringVar(&f.session, "session", "", "同角色会话")
				flags.StringVar(&f.id, "replace", "", "替换指定的同类记忆")
				flags.StringVar(&f.run, "run", "", "已完成轮次")
			} else {
				flags.StringVar(&f.id, "id", "", "原记忆编号")
				flags.StringVar(&f.text, "text", "", "更正内容")
			}
		case "add":
			flags.StringVar(&f.text, "text", "", "单行正文")
			if f.category == contract.CapabilityMemory {
				flags.StringVar(&f.kind, "kind", "preference", "记忆类别")
				flags.StringVar(&f.source, "source", "", "案例或信号来源")
				flags.DurationVar(&f.ttl, "ttl", 0, "记忆有效期")
			} else {
				flags.StringVar(&f.at, "at", "", "开始或到期时间")
				if f.category == contract.CapabilityCalendar {
					flags.StringVar(&f.until, "until", "", "结束时间")
				}
			}
		default:
			allowed := f.action == "forget" && f.category == contract.CapabilityMemory ||
				f.action == "remove" && f.category != contract.CapabilityMemory ||
				f.action == "done" && f.category == contract.CapabilityTodo ||
				f.action == "cancel" && f.category == contract.CapabilityCalendar ||
				f.action == "dismiss" && f.category == contract.CapabilityReminder
			if !allowed {
				return f, errors.New("操作与资料类别不匹配")
			}
			flags.StringVar(&f.id, "id", "", "准确记录编号")
		}
	}
	if err := flags.Parse(args); err != nil {
		return f, err
	}
	invalid := flags.NArg() != 0
	flags.Visit(func(opt *flag.Flag) {
		if opt.Value.String() == "" || opt.Name == "ttl" && f.ttl <= 0 {
			invalid = true
		}
	})
	if invalid || flags.Lookup("text") != nil && f.text == "" || flags.Lookup("session") != nil && f.session == "" || flags.Lookup("run") != nil && f.run == "" || flags.Lookup("id") != nil && f.id == "" {
		return f, errors.New("请检查 --text、--id 或时间参数")
	}
	if f.agent == "" && f.definition == "" {
		f.agent = "organizer"
	}
	return f, nil
}

// personalTime 拒绝无时区的歧义输入。
func personalTime(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, errors.New("请使用带时区的时间，例如 2027-01-08T09:00:00+08:00")
	}
	return &t, nil
}

// personalCommand 处理本地资料。任何命令都不改变未来模型请求的授权。
func (command Command) personalCommand(ctx context.Context, args []string) int {
	f, err := command.parsePersonal(args)
	if errors.Is(err, flag.ErrHelp) {
		return ExitOK
	}
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	if !f.json {
		command.Stdout = hostAttendPlainWriter{output: command.Stdout}
	}
	if f.category == "agents" {
		roles, err := app.AssistantRoles()
		if err != nil {
			return command.assistantError(err)
		}
		if f.json {
			return command.writeJSONOutput("agents", roles)
		}
		for _, r := range roles {
			fmt.Fprintf(command.Stdout, "%s  %s  %v\n", r.ID, r.Source, r.Capabilities)
		}
		return ExitOK
	}
	d, err := app.SelectAssistant(f.agent, f.definition)
	if err != nil {
		fmt.Fprintln(command.Stderr, err)
		return ExitUsage
	}
	if f.category == "today" {
		rows, err := app.PersonalToday(f.state, d)
		if err != nil {
			return command.assistantError(err)
		}
		return command.writePersonalList(rows, f.json)
	}
	if !d.Has(f.category) {
		fmt.Fprintln(command.Stderr, "该角色未声明此类别")
		return ExitUsage
	}
	scope := app.PersonalScope{StateDir: f.state, Agent: d, Category: f.category}
	if f.action == "learn" || f.action == "correct" {
		var v app.MemoryReview
		if f.action == "learn" {
			v, err = command.Service.LearnMemory(ctx, scope, f.session, f.run, f.id, f.confirm)
		} else {
			v, err = scope.CorrectMemory(ctx, f.id, f.text, f.confirm)
		}
		return command.writeMemoryReview(v, err, f.json)
	}
	var record app.PersonalRecord
	switch f.action {
	case "skip":
		if e := command.Service.DismissCandidate(ctx, scope, f.session, f.run); e != nil {
			return command.assistantError(e)
		}
		if f.json {
			return command.writeJSONOutput("skip", struct {
				Run string `json:"run_id"`
			}{f.run})
		}
		fmt.Fprintln(command.Stdout, "已隐藏该轮自述", f.run)
		return ExitOK
	case "candidates":
		items, e := command.Service.ReviewCandidates(ctx, scope, f.session, f.run, f.all)
		if e != nil {
			return command.assistantError(e)
		}
		if f.json {
			return command.writeJSONOutput("candidates", items)
		}
		if len(items) == 0 {
			fmt.Fprintln(command.Stdout, "未找到新的自述候选。")
		}
		for _, item := range items {
			fmt.Fprintln(command.Stdout, item.Run, item.At.Local().Format(time.DateTime), item.Entry.Kind, item.Entry.Text)
			for _, old := range item.Related {
				fmt.Fprintln(command.Stdout, "  同类记忆", old.ID, old.Text)
			}
		}
		return ExitOK
	case "list":
		var rows []app.PersonalRecord
		if f.all {
			rows, err = scope.All()
		} else {
			rows, err = scope.List(false)
		}
		if err != nil {
			return command.assistantError(err)
		}
		return command.writePersonalList(rows, f.json)
	case "add":
		at, errAt := personalTime(f.at)
		until, errUntil := personalTime(f.until)
		if errAt != nil || errUntil != nil {
			fmt.Fprintln(command.Stderr, errors.Join(errAt, errUntil))
			return ExitUsage
		}
		record, err = scope.Add(app.PersonalEntry{Text: f.text, Kind: f.kind, Source: f.source, At: at, Until: until}, f.ttl)
	default:
		record, err = scope.Close(f.id, f.action == "forget" || f.action == "remove")
	}
	if err != nil {
		return command.assistantError(err)
	}
	if f.json {
		return command.writeJSONOutput("personal", struct {
			Action string `json:"action"`
			ID     string `json:"id"`
			Agent  string `json:"agent"`
		}{f.action, record.ID, d.ID})
	}
	fmt.Fprintln(command.Stdout, d.ID, f.category, f.action, record.ID)
	return ExitOK
}

// writePersonalList 只输出实际核验过的记录，不推断外部日历或后台投递状态。
func (command Command) writePersonalList(rows []app.PersonalRecord, jsonOutput bool) int {
	if jsonOutput {
		return command.writeJSONOutput("personal", rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(command.Stdout, "本次查询没有匹配的本地记录。")
	}
	for _, r := range rows {
		label := string(r.Category)
		if r.Kind != "" {
			label = r.Kind
		}
		if r.At != nil {
			label += " " + r.At.Local().Format(time.DateTime)
		}
		if r.Until != nil {
			label += " – " + r.Until.Local().Format(time.DateTime)
		}
		if r.Closed != nil {
			label += " 已关闭 " + r.Closed.Local().Format(time.DateTime)
		}
		if r.Expires != nil {
			label += " 有效至 " + r.Expires.Local().Format(time.DateTime)
		}
		fmt.Fprintf(command.Stdout, "%s  %s  %s\n", r.ID, label, r.Text)
		if r.Replaces != "" {
			fmt.Fprintln(command.Stdout, "  用户修订，替换", r.Replaces)
		}
		if r.Source != "" {
			fmt.Fprintln(command.Stdout, "  来源", r.Source)
		}
	}
	return ExitOK
}

func (command Command) writeMemoryReview(v app.MemoryReview, err error, jsonOut bool) int {
	if err != nil {
		return command.assistantError(err)
	}
	if jsonOut {
		return command.writeJSONOutput("memory", v)
	}
	if v.Previous != nil {
		fmt.Fprintln(command.Stdout, "原记录", v.Previous.ID, v.Previous.Text, "有效至", v.Previous.Expires.Local().Format(time.DateTime))
	} else {
		fmt.Fprintln(command.Stdout, "有效期", v.TTL)
	}
	fmt.Fprintln(command.Stdout, v.Entry.Kind, v.Entry.Text)
	if v.Entry.Source != "" {
		fmt.Fprintln(command.Stdout, "来源", v.Entry.Source)
	}
	if v.RecordID != "" {
		fmt.Fprintln(command.Stdout, "已保存", v.RecordID)
	} else {
		fmt.Fprintln(command.Stdout, "尚未保存。核对后用相同输入追加 --confirm", v.Digest)
	}
	return ExitOK
}
