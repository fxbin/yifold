// [INPUT]: 本机日程、委托与宿主回执、探索报告和当前有效材料。
// [OUTPUT]: 只读关注清单、未覆盖来源与需复核的异常。
// [POS]: 向原生桌面提供最小展示字段。禁止转交记忆原文和模型请求。

package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/capabilities/personal"
	"github.com/fxbin/yifold/internal/contract"
)

// AttentionReminderLocator 只关联经核验的原已创建、仍开放的本机提醒。
// 它不是已阅授权、可执行证明、现场运行状态或原待办的完成记录。
type AttentionReminderLocator struct {
	MandateID  string `json:"mandate_id"`
	ReminderID string `json:"reminder_id"`
}

// AttentionItem 只保存展示文本、来源编号和状态。引用不能启动任务。
type AttentionItem struct {
	ID              string                    `json:"id"`
	Title           string                    `json:"title"`
	Detail          string                    `json:"detail"`
	Status          string                    `json:"status"`
	Priority        string                    `json:"priority,omitempty"`         // later 仅调整展示优先级，不改变待核对状态。
	ReviewRevision  uint64                    `json:"review_revision,omitempty"`  // 仅用于打开当前有效的公开信号核对。
	ReminderLocator *AttentionReminderLocator `json:"reminder_locator,omitempty"` // 仅用于原编号定位，仍需手动冷读。
}

// AttentionView 缺失来源单列，避免空列表被解释为全部完成。
type AttentionView struct {
	At            string          `json:"at"`
	Agenda        []AttentionItem `json:"agenda"`
	Mandates      []AttentionItem `json:"mandates"`
	Opportunities []AttentionItem `json:"opportunities"`
	Issues        []AttentionItem `json:"issues"`
	Gaps          []string        `json:"gaps"`
}

// Attention 只读默认角色的今日事项和有效机会。单份损坏不遮蔽其他来源。
func (service Service) Attention(ctx context.Context, state string) (AttentionView, error) {
	v := AttentionView{Agenda: []AttentionItem{}, Mandates: []AttentionItem{}, Opportunities: []AttentionItem{}, Issues: []AttentionItem{}, Gaps: []string{}}
	// Capture the existing root before the Agenda sample. This is only an
	// additional identity check for optional created-reminder locators; a
	// failure must not turn the old Attention result into another read policy.
	briefRoot, _ := assistantRoot(state)
	var briefRootInfo os.FileInfo
	if briefRoot != "" {
		briefRootInfo, _ = os.Lstat(briefRoot)
	}
	b, err := service.Brief(ctx, BriefScope{StateDir: state, Sources: []contract.AgentCapability{contract.CapabilityCalendar, contract.CapabilityReminder, contract.CapabilityTodo}})
	if err != nil {
		return v, err
	}
	v.At = b.At.Format(time.RFC3339)
	names := map[string]string{"todo": "待办", "calendar": "日历", "reminder": "提醒", "case": "案例", "signal": "信号", "constraint": "约束", "intent": "意愿", "counterexample": "反例"}
	for _, source := range b.Coverage {
		label := names[string(source.Category)]
		switch source.Status {
		case personal.Missing:
			v.Gaps = append(v.Gaps, label+"未录入")
		case personal.Unavailable:
			v.Issues = append(v.Issues, AttentionItem{ID: string(source.Category), Title: label + "读取失败", Detail: "请核对本机记录", Status: "unavailable"})
		}
	}
	for _, item := range b.Items {
		detail := names[string(item.Category)]
		if item.At != nil {
			startFormat := "01/02 15:04"
			if item.Until != nil && item.At.Local().Year() != item.Until.Local().Year() {
				startFormat = "2006/01/02 15:04"
			}
			detail += " · " + item.At.Local().Format(startFormat)
		}
		if item.Until != nil {
			endFormat := "15:04"
			if item.At == nil || item.At.Local().Year() != item.Until.Local().Year() {
				endFormat = "2006/01/02 15:04"
			} else if item.At.Local().YearDay() != item.Until.Local().YearDay() {
				endFormat = "01/02 15:04"
			}
			detail += " – " + item.Until.Local().Format(endFormat)
		}
		status := item.Status
		if len(item.Conflicts) > 0 {
			status = "conflict"
		}
		v.Agenda = append(v.Agenda, AttentionItem{ID: item.ID, Title: item.Text, Detail: detail, Status: status})
	}
	preview, err := service.PreviewDiscovery(state, "first")
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: "memory", Title: "探索材料无法核对", Detail: "请核对材料完整性和长度", Status: "unavailable"})
	} else if len(preview.Missing) > 0 {
		var missing []string
		for _, key := range preview.Missing {
			missing = append(missing, names[key])
		}
		v.Gaps = append(v.Gaps, "探索还缺"+strings.Join(missing, "、"))
	}
	dir, err := assistantRoot(state)
	if err != nil {
		return v, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return v, ctx.Err()
	}
	if err != nil {
		return v, err
	}
	// 原生提醒授权独立于 CLI 委托。保留原 pending 异常；已到核对时间
	// 的原授权只提供定位，不推断等待/现场运行、创建提醒或结算未知结果。
	reminderRootInfo, _ := os.Lstat(dir)
	reminders, coverage, _, err := listNativeTodoReminderHistory(ctx, state)
	if err != nil {
		return v, err
	}
	if coverage != "complete" {
		v.Gaps = append(v.Gaps, "本机提醒授权暂无法完整核对")
	}
	sort.Slice(reminders, func(i, j int) bool {
		if !reminders[i].UpdatedAt.Equal(reminders[j].UpdatedAt) {
			return reminders[i].UpdatedAt.After(reminders[j].UpdatedAt)
		}
		return reminders[i].MandateID < reminders[j].MandateID
	})
	for _, reminder := range reminders {
		if reminder.State == "pending" {
			v.Issues = append(v.Issues, AttentionItem{
				ID: "native-todo-reminder-" + reminder.MandateID, Title: "本机提醒结果待核对",
				Detail: "原授权 " + reminder.MandateID + " · 请在本机提醒授权区手动核对原编号，不重复检查",
				Status: "check_host",
			})
		}
	}
	if err = attentionNativeTodoReminders(ctx, state, dir, reminderRootInfo, b.At, reminders, &v); err != nil {
		return v, err
	}
	createdRootInfo := briefRootInfo
	if briefRoot != dir || briefRootInfo == nil || reminderRootInfo == nil || !briefRootInfo.IsDir() ||
		!os.SameFile(briefRootInfo, reminderRootInfo) {
		createdRootInfo = nil
	}
	createdLocators, locatorGap, err := attentionCreatedNativeReminderLocators(ctx, state, dir, createdRootInfo, b.At, reminders, b.Items)
	if err != nil {
		return v, err
	}
	if attentionApplyCreatedReminderLocators(&v, b.Items, createdLocators) || locatorGap {
		nativeTodoReminderAttentionGap(&v, "本机已创建提醒的原授权暂无法完整核对")
	}
	var studies, followups []os.DirEntry
	for _, e := range entries {
		if err = ctx.Err(); err != nil {
			return v, err
		}
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok {
			continue
		}
		if personal.ValidMandateID(id) {
			service.attentionMandate(ctx, state, id, &v)
		}
		if studyID.MatchString(id) {
			studies = append(studies, e)
		}
		if followupID.MatchString(id) {
			followups = append(followups, e)
		}
	}
	// 限制单次回放的报告数量。报告身份是摘要，必须按修改时间选取。
	const reportLimit = 12
	type candidate struct {
		id string
		at time.Time
	}
	var recent []candidate
	for _, entry := range studies {
		info, e := entry.Info()
		if e != nil {
			v.Gaps = append(v.Gaps, "有探索报告无法定位")
			continue
		}
		recent = append(recent, candidate{strings.TrimSuffix(entry.Name(), ".json"), info.ModTime()})
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].at.After(recent[j].at) })
	if len(recent) > reportLimit {
		v.Gaps = append(v.Gaps, fmt.Sprintf("只核对最近更新的 %d 份探索报告", reportLimit))
		recent = recent[:reportLimit]
	}
	for _, item := range recent {
		if err = ctx.Err(); err != nil {
			return v, err
		}
		service.attentionStudy(ctx, state, item.id, &v)
	}
	if err := service.attentionFollowups(ctx, state, followups, &v); err != nil {
		return v, err
	}
	return v, ctx.Err()
}

// attentionApplyCreatedReminderLocators only annotates the existing Agenda
// row corresponding to the exact original reminder item in Brief. It does
// not parse titles or move IDs/statuses, nor attach to other categories
// even if an independently created item happens to have the same ID.
func attentionApplyCreatedReminderLocators(v *AttentionView, items []personal.Commitment, locators map[string]AttentionReminderLocator) (gap bool) {
	if len(locators) == 0 {
		return false
	}
	if v == nil || len(v.Agenda) != len(items) || len(locators) > nativeTodoReminderAttentionLimit {
		return true
	}
	itemCounts, mandateCounts := map[string]int{}, map[string]int{}
	for _, item := range items {
		itemCounts[item.ID]++
	}
	for _, locator := range locators {
		mandateCounts[locator.MandateID]++
	}
	used := map[string]bool{}
	for i, item := range items {
		if item.Category != contract.CapabilityReminder {
			continue
		}
		locator, ok := locators[item.ID]
		if !ok {
			continue
		}
		row := &v.Agenda[i]
		if item.Status != "due" || item.Closed != nil || item.Validate() != nil || len(item.Conflicts) != 0 ||
			!personal.ValidMandateID(locator.MandateID) || !decisionRecordID.MatchString(locator.ReminderID) ||
			locator.ReminderID != item.ID || itemCounts[item.ID] != 1 || mandateCounts[locator.MandateID] != 1 ||
			row.ID != item.ID || row.Status != "due" || row.Title != item.Text {
			gap = true
			continue
		}
		frozen := locator
		row.ReminderLocator = &frozen
		used[item.ID] = true
	}
	return gap || len(used) != len(locators)
}

// 跟进回执独立于委托当前状态；ack 或 revoke 都不能消除未结算写入。
func (service Service) attentionFollowups(ctx context.Context, state string, entries []os.DirEntry, v *AttentionView) error {
	const followupLimit = 24
	type candidate struct {
		id string
		at time.Time
	}
	var recent []candidate
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			v.Gaps = append(v.Gaps, "有跟进回执无法定位")
			continue
		}
		recent = append(recent, candidate{strings.TrimSuffix(entry.Name(), ".json"), info.ModTime()})
	}
	sort.SliceStable(recent, func(i, j int) bool { return recent[i].at.After(recent[j].at) })
	if len(recent) > followupLimit {
		v.Gaps = append(v.Gaps, fmt.Sprintf("只核对最近更新的 %d 份跟进回执", followupLimit))
		recent = recent[:followupLimit]
	}
	for _, item := range recent {
		if err := ctx.Err(); err != nil {
			return err
		}
		status, err := service.SignalFollowupStatus(ctx, state, item.id)
		row := AttentionItem{ID: item.id, Title: "本地跟进待核对", Status: "unavailable", Detail: "回执无法核对；不要重派"}
		if err == nil {
			switch status.State {
			case "created":
				// 成功创建和后续完成/删除不是未知写入，不重复提醒。
				continue
			case "pending":
				switch status.TodoStatus {
				case "open":
					row.Status, row.Detail = "reconcile", "已找到原待办；回执尚待对账，不要重派"
				case "closed":
					row.Status, row.Detail = "reconcile", "原待办已完成；回执尚待对账，不要重派"
				case "missing":
					row.Status, row.Detail = "unknown", "未找到原待办，写入结果尚不确定；请核对原回执，不要重派"
				}
			}
		}
		v.Issues = append(v.Issues, row)
	}
	return ctx.Err()
}

// attentionMandate 分别呈现委托状态与宿主锁。当前结论不能沿用到错过检查之后。
func (service Service) attentionMandate(ctx context.Context, state, id string, v *AttentionView) {
	m, err := service.RunMandate(ctx, MandateCommand{StateDir: state, ID: id, Action: "status"})
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "委托无法读取", Detail: "请核对原始记录", Status: "unavailable"})
		return
	}
	if m.Phase == "revoked" {
		return
	}
	host, err := service.HostStatus(ctx, state, id)
	if err != nil {
		host.State = "unavailable"
	}
	label := map[string]string{"leased": "宿主持锁", "not_started": "未启动后台", "interrupted": "后台中断", "failed": "后台失败", "finished": "后台已结束", "control_changed": "后台已停止", "unavailable": "宿主状态未知"}[host.State]
	detail := fmt.Sprintf("%s · 已查 %d/%d 次", label, len(m.History), m.Spec.Checks)
	if m.Spec.Signal != nil {
		detail = "公开信号 · " + detail
	}
	now := time.Now()
	kind, problem := mandateProblem(m, host, now)
	priority := ""
	var reviewRevision uint64
	if kind == "review" && m.Phase == personal.SignalReview {
		if k, p := attentionSignalReview(state, m, now); p != "" {
			kind, problem = k, p
		} else {
			decision, err := service.CurrentSignalDecision(ctx, state, id, m.Revision)
			// 已记录的选择只是当前事件的参考，不改变原待审状态。
			after := time.Now()
			if after.Before(m.Updated) {
				kind, problem = "check_host", "系统时钟早于最近检查，请先核对时间"
			} else if !after.Before(m.Spec.Until) {
				kind, problem = mandateProblem(m, host, after)
			} else {
				problem += " · " + attentionDecisionSummary(decision, err, after)
				priority = attentionDecisionPriority(decision, err, after, host)
				// 入口只表示可重新读取核对候选，而非操作授权。决定账本不可读时不提供入口。
				if err == nil && decision.State != "unavailable" && decision.State != "" {
					current, readErr := service.RunMandate(ctx, MandateCommand{StateDir: state, ID: id, Action: "status"})
					if readErr == nil && current.Revision == m.Revision && current.Phase == personal.SignalReview && time.Now().Before(current.Spec.Until) {
						reviewRevision = m.Revision
					}
				}
			}
		}
	}
	if problem != "" {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: m.Spec.Title, Detail: problem + " · " + detail, Status: kind, Priority: priority, ReviewRevision: reviewRevision})
		return
	}
	status := m.Phase
	if status == "waiting" {
		detail += " · 下次 " + m.Next.Local().Format("01/02 15:04")
		status = m.Assessment
	}
	if err != nil || host.State == "failed" || host.State == "interrupted" || m.Phase == "clock_regressed" {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: m.Spec.Title, Detail: detail, Status: "check_host"})
		return
	}
	v.Mandates = append(v.Mandates, AttentionItem{ID: id, Title: m.Spec.Title, Detail: detail, Status: status})
}

// attentionStudy 只向用户展示仍与当前材料匹配的候选。未确认的动作仅提示核对。
func (service Service) attentionStudy(ctx context.Context, state, id string, v *AttentionView) {
	report, err := service.DiscoveryHistory(ctx, state, id)
	if err != nil {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索报告无法核验", Detail: "请检查原会话和回执", Status: "unavailable"})
		return
	}
	if report.Phase == "adopted" || report.Phase == "dismissed" {
		return
	}
	if report.Phase != "awaiting_choice" {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索尚未确认", Detail: "核对原记录 · " + report.Phase, Status: "review"})
		return
	}
	current, err := service.previewDiscoveryRequest(ctx, state, report.Input.Trial, report.Selection)
	if err != nil || !discoveryReceiptMatches(report.DiscoveryReceipt, current) {
		v.Issues = append(v.Issues, AttentionItem{ID: id, Title: "探索材料已变化或失效", Detail: "重新核对材料后再决定", Status: "stale"})
		return
	}
	for i, option := range report.Options {
		review := report.Reviews[i]
		v.Opportunities = append(v.Opportunities, AttentionItem{ID: id, Title: option.Title, Detail: fmt.Sprintf("方案 %d · %s · 待核实 %s", i+1, option.Experiment, review.Gap), Status: review.Verdict})
	}
}

// MandateInbox 只核对本地检查点和宿主。损坏的单份委托不能遮蔽其他异常。
func (service Service) MandateInbox(ctx context.Context, state string) ([]AttentionItem, error) {
	dir, err := assistantRoot(state)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	v := AttentionView{Issues: []AttentionItem{}}
	if errors.Is(err, os.ErrNotExist) {
		return v.Issues, ctx.Err()
	}
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !personal.ValidMandateID(id) {
			continue
		}
		service.attentionMandate(ctx, state, id, &v)
	}
	return v.Issues, ctx.Err()
}

// 仅有明确且仍有效的用户选择及已停止的健康宿主才可降低展示优先级。
// 保留统一待核对状态；任何不可读、失效、未决结果或未知枚举均在优先清单。
func attentionDecisionPriority(v SignalDecisionStatus, err error, now time.Time, host MandateHost) string {
	if err != nil || v.State != "active" || !now.Before(v.Until) {
		return ""
	}
	switch host.State {
	case "not_started", "finished", "control_changed":
	default:
		return ""
	}
	switch v.Choice {
	case "defer", "irrelevant", "mistaken":
		return "later"
	default:
		return ""
	}
}

// attentionDecisionSummary 仅投影经过复核的枚举与当前期限，不携带记录编号和内容。
func attentionDecisionSummary(v SignalDecisionStatus, err error, now time.Time) string {
	const unknown = "事件选择状态无法核对"
	if err != nil {
		return unknown
	}
	switch v.State {
	case "active":
		label := map[string]string{"follow_up": "继续核对", "defer": "延后核对", "irrelevant": "与所选意愿无关", "mistaken": "观察有误"}[v.Choice]
		if label == "" || v.Until.IsZero() {
			return unknown
		}
		if !now.Before(v.Until) {
			return "事件选择已到期"
		}
		return "已记录事件选择：" + label + "（截至 " + v.Until.Local().Format(time.RFC3339) + "）"
	case "expired":
		return "事件选择已到期"
	case "withdrawn":
		return "事件选择已撤回"
	case "stale":
		return "事件选择已失效"
	case "ambiguous":
		return "存在多个事件选择范围，请核对各选择，不能推断唯一决定"
	case "missing":
		return "尚未记录事件选择"
	default:
		return unknown
	}
}

// attentionSignalReview 只核验原绑定，不读取网页，不保存检查点。待审变化不会再 tick，
// 所以原记录的撤回不能依赖下一次轮询才能呈现。
func attentionSignalReview(state string, m MandateView, now time.Time) (string, string) {
	const stale = "原绑定信号已失效；不能继续按原委托核对或启动"
	const unavailable = "原绑定信号无法核对；请先检查本机资料和角色"
	d, err := SelectAssistant("explorer", "")
	if err != nil || d.Fingerprint() != m.AgentDigest {
		return "unavailable", unavailable
	}
	b := m.Spec.Signal
	if b == nil || m.State != "active" {
		return "stale", stale
	}
	r, err := signalRecord(state, d, b.RecordID, now)
	if errors.Is(err, errSignalLost) {
		return "stale", stale
	}
	if err != nil {
		return "unavailable", unavailable
	}
	digest, err := signalDigest(m.AgentDigest, r.Entry)
	if err != nil {
		return "unavailable", unavailable
	}
	if digest != b.Baseline || len(r.Text) > 512 || len(r.Text) < b.MatchBytes || !utf8.ValidString(r.Text[:b.MatchBytes]) || hasMemoryControl(r.Entry) {
		return "stale", stale
	}
	return "", ""
}

// 同一检查点可同时留下未知结果与到期事实；到期后不能建议按旧修订继续。
func mandateProblem(m MandateView, host MandateHost, now time.Time) (string, string) {
	switch {
	case m.ReminderState == "pending":
		return "review", "提醒写入结果不明，请核对提醒编号 " + m.ReminderID
	case m.ReminderState == "blocked":
		return "review", "未能创建提醒，请检查提醒存储和待办状态"
	case m.Phase == "clock_regressed":
		return "check_host", "系统时钟早于最近检查，请先核对时间"
	case m.Phase == personal.SignalReview:
		if !now.Before(m.Spec.Until) {
			return "expired", "曾观察到摘录变化，委托已到期；不能继续核对或启动原委托"
		}
		return "review", fmt.Sprintf("公开摘录已变化；请先确认新摘录，再按修订 %d 用 mandate review 对照所选意愿；这不是行动授权", m.Revision)
	case m.Phase == personal.SignalLost:
		return "stale", "绑定信号已失效，跟踪已停止"
	}
	if m.Spec.Signal != nil && len(m.History) > 0 {
		switch m.History[len(m.History)-1].Signal {
		case personal.SignalPending:
			return "unknown", "本次检查已占用额度，结果尚不确定；先核对状态，不要重派本次检查"
		case personal.SignalUnavailable:
			return "unavailable", "上次未取得有效摘录，不代表没有变化；请检查来源和剩余额度"
		}
	}
	if m.Phase == "due" && host.State != "leased" && host.State != "failed" && host.State != "interrupted" && host.State != "unavailable" {
		return "review", "已到检查时间，请核对是否需要值守"
	}
	return "", ""
}
