package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// SignalWatch 仅在当前进程定时复查一个公开摘录。次数和总时长同时生效。
type SignalWatch struct {
	Source          DiscoverySource
	Every, Duration time.Duration
	Checks          int
}

// WatchSignals 不跟随链接，不保存网页，不调用模型。确认另走单次重新取材。
func (service Service) WatchSignals(ctx context.Context, w SignalWatch, emit func(SourceExcerpt) error) error {
	return w.watch(ctx, func(ctx context.Context) (SourceExcerpt, error) {
		return service.ReadDiscoverySource(ctx, "", w.Source, "")
	}, emit)
}

func (w SignalWatch) watch(ctx context.Context, read func(context.Context) (SourceExcerpt, error), emit func(SourceExcerpt) error) error {
	const maxChecks = 96
	const maxDuration = 24 * time.Hour
	s := w.Source
	if s.URL == "" || s.Label != "" || s.Export != nil || s.Kind != "signal" || emit == nil || w.Every < time.Minute || w.Duration <= w.Every || w.Duration > maxDuration || w.Checks < 2 || w.Checks > maxChecks {
		return errors.New("跟踪需要单个公开地址、至少 1 分钟间隔、长于间隔且不超过 24 小时的期限和 2 至 96 次检查")
	}
	watch, cancel := context.WithTimeout(ctx, w.Duration)
	defer cancel()
	last := ""
	for i := 0; i < w.Checks; i++ {
		if i > 0 {
			select {
			case <-watch.Done():
				return ctx.Err()
			case <-time.After(w.Every):
			}
		}
		if watch.Err() != nil {
			return ctx.Err()
		}
		item, err := read(watch)
		if watch.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			return err
		}
		if item.Digest != last {
			if err = emit(item); err != nil {
				return err
			}
			last = item.Digest
		}
	}
	return nil
}

// ExperimentOutcome 是用户对已立项实验的陈述，不改变任务状态或验收证据。
type ExperimentOutcome struct {
	ID, Workspace, StateDir string
	Decision, Text, Source  string
	Minutes                 int
}

func validateExperimentOutcome(o ExperimentOutcome) error {
	if strings.TrimSpace(o.Workspace) == "" || strings.TrimSpace(o.Text) == "" || strings.TrimSpace(o.Source) == "" || o.Minutes <= 0 || (o.Decision != "continue" && o.Decision != "stop" && o.Decision != "hold") {
		return errors.New("请指定实验工作区、实际观察、出处、正整数分钟和 continue、hold 或 stop")
	}
	// 先校验原字段，再为展示加引号，不能让转义掩盖无效字节、控制字符或敏感内容。
	for _, field := range []string{o.Text, o.Source} {
		if !utf8.ValidString(field) || hasMemoryControl(PersonalEntry{Text: field}) || string(contract.Redact([]byte(field))) != field {
			return errors.New("观察和出处须为不含控制字符或敏感值的单行文字")
		}
	}
	return nil
}

// ReviewOutcome 将投入、实际观察和去留决定一起交给用户核对。停止的实验作为反例。
func (service Service) ReviewOutcome(ctx context.Context, o ExperimentOutcome, confirm string) (MemoryReview, error) {
	if err := validateExperimentOutcome(o); err != nil {
		return MemoryReview{}, err
	}
	r, _, err := service.adoptedExperiment(ctx, o.StateDir, o.Workspace, o.ID)
	if err != nil {
		return MemoryReview{}, err
	}
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return MemoryReview{}, err
	}
	e := PersonalEntry{
		Source: experimentOutcomeSource(r),
		Text:   fmt.Sprintf("用户复盘（自述，未独立核实） %s · %d 分钟 · 观察 %q · 出处 %q", o.Decision, o.Minutes, o.Text, o.Source),
		Kind:   "signal",
	}
	if o.Decision == "stop" {
		e.Kind = "counterexample"
	}
	scope := PersonalScope{StateDir: o.StateDir, Agent: d, Category: contract.CapabilityMemory}
	return scope.reviewMemory(ctx, e, "", confirm)
}

// ExperimentOutcomeReport 只展示一条当前有效的用户陈述；没有机器推断的去留决定。
type ExperimentOutcomeReport struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"`
	Text      string    `json:"text"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
}

// ExperimentOutcomeView 将真实任务状态与用户复盘分开。复盘不是可信验收。
type ExperimentOutcomeView struct {
	StudyID         string                   `json:"study_id"`
	Pick            int                      `json:"pick"`
	TaskID          TaskID                   `json:"task_id"`
	TaskState       string                   `json:"task_state"`
	TaskRevision    uint64                   `json:"task_revision"`
	ReportState     string                   `json:"report_state"`
	ReportAuthority string                   `json:"report_authority"`
	Report          *ExperimentOutcomeReport `json:"report,omitempty"`
}

func experimentOutcomeSource(r DiscoveryReport) string {
	return fmt.Sprintf("实验 %s #%d / %s", r.ID, r.Pick, r.TaskID)
}

// adoptedExperiment 在原工作区核验原始立项与任务身份。
func (service Service) adoptedExperiment(ctx context.Context, state, workspace, id string) (DiscoveryReport, TaskView, error) {
	if err := ctx.Err(); err != nil {
		return DiscoveryReport{}, TaskView{}, err
	}
	if strings.TrimSpace(workspace) == "" {
		return DiscoveryReport{}, TaskView{}, errors.New("请指定实验原工作区")
	}
	r, err := service.DiscoveryHistory(ctx, state, id)
	if err != nil {
		return DiscoveryReport{}, TaskView{}, err
	}
	if r.Phase != "adopted" || r.Pick < 1 || r.Pick > len(r.Reviews) || r.Reviews[r.Pick-1].Verdict != "test" {
		return DiscoveryReport{}, TaskView{}, errors.New("只能复盘已立项的实验")
	}
	task, err := service.GetTask(ctx, TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}, r.TaskID)
	if err != nil {
		return DiscoveryReport{}, TaskView{}, err
	}
	if task.WorkspaceHash != r.WorkspaceHash || task.ID != r.TaskID {
		return DiscoveryReport{}, TaskView{}, ErrConfigDrift
	}
	return r, task, nil
}

// ExperimentOutcomeStatus 只读查询所选实验的当前复盘。缺失、过期或撤回
// 均为没有当前记录；不从旧格式或用户更正的正文推断结构化决定。
func (service Service) ExperimentOutcomeStatus(ctx context.Context, state, workspace, id string) (ExperimentOutcomeView, error) {
	r, task, err := service.adoptedExperiment(ctx, state, workspace, id)
	if err != nil {
		return ExperimentOutcomeView{}, err
	}
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return ExperimentOutcomeView{}, err
	}
	rows, err := (PersonalScope{StateDir: state, Agent: d, Category: contract.CapabilityMemory}).All()
	if err != nil {
		return ExperimentOutcomeView{}, err
	}
	now := time.Now().UTC()
	v := ExperimentOutcomeView{
		StudyID: r.ID, Pick: r.Pick, TaskID: task.ID, TaskState: string(task.State), TaskRevision: task.Revision,
		ReportState: "no_current_report", ReportAuthority: "user_reported_unverified",
	}
	source := experimentOutcomeSource(r)
	for _, row := range rows {
		if row.Source != source || !now.Before(*row.Expires) {
			continue
		}
		if v.Report != nil || (row.Kind != "signal" && row.Kind != "counterexample") || now.Before(row.Created) || hasMemoryControl(row.Entry) {
			return ExperimentOutcomeView{}, errors.New("实验复盘来源不唯一或记录不适合展示，请先核对个人资料")
		}
		v.ReportState = "reported"
		v.Report = &ExperimentOutcomeReport{ID: row.ID, Kind: row.Kind, Text: row.Text, CreatedAt: row.Created, ExpiresAt: *row.Expires}
	}
	if err := ctx.Err(); err != nil {
		return ExperimentOutcomeView{}, err
	}
	return v, nil
}
