package app

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// NativeTodoReminderHistoryItem 索引已核验的本机授权身份，不代表当前提醒状态。
type NativeTodoReminderHistoryItem struct {
	MandateID  string    `json:"mandate_id"`
	RecordID   string    `json:"record_id"`
	ReminderID string    `json:"reminder_id"`
	CreatedAt  time.Time `json:"created_at"`
	DueAt      time.Time `json:"due_at"`
	Until      time.Time `json:"until"`
	Status     string    `json:"status"`
}

type NativeTodoReminderHistory struct {
	Coverage string                          `json:"coverage"`
	Items    []NativeTodoReminderHistoryItem `json:"items"`
	Gaps     []string                        `json:"gaps"`
}

// NativeTodoReminderWaitHistoryItem 只证明原等待领取，不推断活跃宿主、检查或结算。
type NativeTodoReminderWaitHistoryItem struct {
	WaitID    string    `json:"wait_id"`
	Revision  uint64    `json:"revision"`
	StartedAt time.Time `json:"started_at"`
	Until     time.Time `json:"until"`
	Status    string    `json:"status"`
}

type NativeTodoReminderWaitHistory struct {
	MandateID string                              `json:"mandate_id"`
	Coverage  string                              `json:"coverage"`
	Items     []NativeTodoReminderWaitHistoryItem `json:"items"`
	Gaps      []string                            `json:"gaps"`
}

const nativeTodoReminderHistoryOutputLimit = 24

// ListNativeTodoReminderHistory reads only persistent authorization metadata.
// The user must separately cold-read the selected original ID for its state.
func (Service) ListNativeTodoReminderHistory(ctx context.Context, state string) (NativeTodoReminderHistory, error) {
	rows, coverage, gaps, err := listNativeTodoReminderHistory(ctx, state)
	if err != nil {
		return unavailableNativeTodoReminderHistory(), err
	}
	if err = ctx.Err(); err != nil {
		return unavailableNativeTodoReminderHistory(), err
	}
	return projectNativeTodoReminderHistory(rows, coverage, gaps), nil
}

// ListNativeTodoReminderWaitHistory reads only the explicitly selected
// mandate's verified wait grants. No owner, terminal result, or data mutation.
func (Service) ListNativeTodoReminderWaitHistory(ctx context.Context, state, mandateID string) (NativeTodoReminderWaitHistory, error) {
	if !personal.ValidMandateID(mandateID) {
		return unavailableNativeTodoReminderWaitHistory(""), ErrTaskConflict
	}
	rows, coverage, gaps, err := listNativeTodoReminderWaitHistory(ctx, state, mandateID)
	if err != nil {
		return unavailableNativeTodoReminderWaitHistory(mandateID), err
	}
	if err = ctx.Err(); err != nil {
		return unavailableNativeTodoReminderWaitHistory(mandateID), err
	}
	return projectNativeTodoReminderWaitHistory(mandateID, rows, coverage, gaps), nil
}

func unavailableNativeTodoReminderHistory() NativeTodoReminderHistory {
	return NativeTodoReminderHistory{Coverage: "unavailable", Items: []NativeTodoReminderHistoryItem{}, Gaps: []string{"root_unavailable"}}
}

func unavailableNativeTodoReminderWaitHistory(mandateID string) NativeTodoReminderWaitHistory {
	return NativeTodoReminderWaitHistory{MandateID: mandateID, Coverage: "unavailable", Items: []NativeTodoReminderWaitHistoryItem{}, Gaps: []string{"root_unavailable"}}
}

func nativeTodoReminderHistoryCoverage(coverage string, count int, gaps []string) ([]string, bool) {
	if count < 0 || count > 128 {
		return nil, false
	}
	out := []string{}
	for _, gap := range gaps {
		switch gap {
		case "root_unavailable", "root_limit", "candidate_limit", "candidate_unverified", "changed", "output_limit":
		default:
			return nil, false
		}
		if !slices.Contains(out, gap) {
			out = append(out, gap)
		}
	}
	switch coverage {
	case "unavailable":
		return out, count == 0 && len(out) > 0
	case "complete":
		return out, len(out) == 0
	case "partial":
		return out, len(out) > 0
	default:
		return nil, false
	}
}

func nativeTodoReminderHistoryTime(t time.Time) bool {
	y := t.UTC().Year()
	return !t.IsZero() && y >= 1 && y <= 9999
}

func projectNativeTodoReminderHistory(rows []nativeTodoReminderCheckpoint, coverage string, gaps []string) NativeTodoReminderHistory {
	clean, valid := nativeTodoReminderHistoryCoverage(coverage, len(rows), gaps)
	if !valid {
		return unavailableNativeTodoReminderHistory()
	}
	out := NativeTodoReminderHistory{Coverage: coverage, Items: []NativeTodoReminderHistoryItem{}, Gaps: clean}
	seenMandate, seenReminder := map[string]bool{}, map[string]bool{}
	for _, c := range rows {
		if !nativeTodoReminderCheckpointValid(c) || !nativeTodoReminderHistoryTime(c.CreatedAt) ||
			!nativeTodoReminderHistoryTime(c.DueAt) || !nativeTodoReminderHistoryTime(c.Until) ||
			seenMandate[c.MandateID] || seenReminder[c.ReminderID] {
			return unavailableNativeTodoReminderHistory()
		}
		seenMandate[c.MandateID], seenReminder[c.ReminderID] = true, true
		out.Items = append(out.Items, NativeTodoReminderHistoryItem{
			MandateID: c.MandateID, RecordID: c.RecordID, ReminderID: c.ReminderID, CreatedAt: c.CreatedAt.UTC(),
			DueAt: c.DueAt.UTC(), Until: c.Until.UTC(), Status: "recorded",
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.MandateID < b.MandateID
	})
	if len(out.Items) > nativeTodoReminderHistoryOutputLimit {
		out.Items = out.Items[:nativeTodoReminderHistoryOutputLimit]
		out.Coverage = "partial"
		if !slices.Contains(out.Gaps, "output_limit") {
			out.Gaps = append(out.Gaps, "output_limit")
		}
	}
	return out
}

func projectNativeTodoReminderWaitHistory(mandateID string, rows []nativeTodoReminderWaitGrant, coverage string, gaps []string) NativeTodoReminderWaitHistory {
	if !personal.ValidMandateID(mandateID) {
		return unavailableNativeTodoReminderWaitHistory("")
	}
	clean, valid := nativeTodoReminderHistoryCoverage(coverage, len(rows), gaps)
	if !valid {
		return unavailableNativeTodoReminderWaitHistory(mandateID)
	}
	out := NativeTodoReminderWaitHistory{MandateID: mandateID, Coverage: coverage, Items: []NativeTodoReminderWaitHistoryItem{}, Gaps: clean}
	seen := map[string]bool{}
	for _, g := range rows {
		if !nativeTodoReminderWaitGrantValid(g, true) || g.MandateID != mandateID ||
			!nativeTodoReminderHistoryTime(g.StartedAt) || !nativeTodoReminderHistoryTime(g.Until) || seen[g.WaitID] {
			return unavailableNativeTodoReminderWaitHistory(mandateID)
		}
		seen[g.WaitID] = true
		out.Items = append(out.Items, NativeTodoReminderWaitHistoryItem{
			WaitID: g.WaitID, Revision: g.Revision, StartedAt: g.StartedAt.UTC(), Until: g.Until.UTC(), Status: "claimed",
		})
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if !a.StartedAt.Equal(b.StartedAt) {
			return a.StartedAt.After(b.StartedAt)
		}
		return a.WaitID < b.WaitID
	})
	if len(out.Items) > nativeTodoReminderHistoryOutputLimit {
		out.Items = out.Items[:nativeTodoReminderHistoryOutputLimit]
		out.Coverage = "partial"
		if !slices.Contains(out.Gaps, "output_limit") {
			out.Gaps = append(out.Gaps, "output_limit")
		}
	}
	return out
}
