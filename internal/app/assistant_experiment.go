package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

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

// ReviewOutcome 将投入、实际观察和去留决定一起交给用户核对。停止的实验作为反例。
func (service Service) ReviewOutcome(ctx context.Context, o ExperimentOutcome, confirm string) (MemoryReview, error) {
	if strings.TrimSpace(o.Workspace) == "" || strings.TrimSpace(o.Text) == "" || strings.TrimSpace(o.Source) == "" || o.Minutes <= 0 || (o.Decision != "continue" && o.Decision != "stop" && o.Decision != "hold") {
		return MemoryReview{}, errors.New("请指定实验工作区、实际观察、出处、正整数分钟和 continue、hold 或 stop")
	}
	r, err := service.DiscoveryHistory(ctx, o.StateDir, o.ID)
	if err != nil {
		return MemoryReview{}, err
	}
	if r.Phase != "adopted" || r.Reviews[r.Pick-1].Verdict != "test" {
		return MemoryReview{}, errors.New("只能复盘已立项的实验")
	}
	task, err := service.GetTask(ctx, TaskScope{Workspace: o.Workspace, StateDir: o.StateDir, Config: config.Defaults()}, r.TaskID)
	if err != nil {
		return MemoryReview{}, err
	}
	if task.WorkspaceHash != r.WorkspaceHash || task.ID != r.TaskID {
		return MemoryReview{}, ErrConfigDrift
	}
	d, err := SelectAssistant("explorer", "")
	if err != nil {
		return MemoryReview{}, err
	}
	e := PersonalEntry{
		Source: fmt.Sprintf("实验 %s #%d / %s", o.ID, r.Pick, r.TaskID),
		Text:   fmt.Sprintf("用户复盘 %s · %d 分钟 · %s · 出处 %s", o.Decision, o.Minutes, o.Text, o.Source),
		Kind:   "signal",
	}
	if o.Decision == "stop" {
		e.Kind = "counterexample"
	}
	scope := PersonalScope{StateDir: o.StateDir, Agent: d, Category: contract.CapabilityMemory}
	return scope.reviewMemory(ctx, e, "", confirm)
}
