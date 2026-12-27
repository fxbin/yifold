package app

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/personal"
)

// NativeSignalWatchHistoryItem 只呈现已核对的本机证据，不提供控制凭据或原信号正文。
type NativeSignalWatchHistoryItem struct {
	WatchID         string     `json:"watch_id"`
	Status          string     `json:"status"`
	MandateID       string     `json:"mandate_id,omitempty"`
	BaseRevision    uint64     `json:"base_revision,omitempty"`
	LastRevision    uint64     `json:"last_revision,omitempty"`
	StartedAt       *time.Time `json:"started_at,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	MaxChecks       *int       `json:"max_checks,omitempty"`
	ChecksAttempted *int       `json:"checks_attempted,omitempty"`
	ChecksConfirmed *int       `json:"checks_confirmed,omitempty"`
	Reason          string     `json:"reason,omitempty"`
	LastResult      string     `json:"last_result,omitempty"`
}

// NativeSignalWatchHistory 区分本次扫描覆盖与历史值守结算状态；无覆盖时不输出数量。
type NativeSignalWatchHistory struct {
	Coverage         string                         `json:"coverage"`
	ObservedCount    *int                           `json:"observed_count,omitempty"`
	ScannedCount     *int                           `json:"scanned_count,omitempty"`
	UnconfirmedCount *int                           `json:"unconfirmed_count,omitempty"`
	EndedCount       *int                           `json:"ended_count,omitempty"`
	Unconfirmed      []NativeSignalWatchHistoryItem `json:"unconfirmed"`
	Ended            []NativeSignalWatchHistoryItem `json:"ended"`
	Gaps             []string                       `json:"gaps"`
}

const nativeWatchHistoryOutputLimit = 24
const nativeWatchHistoryGapOutput = "每组最多展示24份回执，尚有本次已核对记录未展示"

// ListNativeSignalWatchHistory 只扫描已有回执，不创建新状态，也不推断前台进程正在运行。
func (Service) ListNativeSignalWatchHistory(ctx context.Context, state string) (NativeSignalWatchHistory, error) {
	rows, observed, coverage, gaps, e := listNativeSignalWatchHistory(ctx, state)
	if e != nil {
		return emptyNativeWatchHistory("unavailable"), e
	}
	if e = ctx.Err(); e != nil {
		return emptyNativeWatchHistory("unavailable"), e
	}
	return projectNativeSignalWatchHistory(rows, observed, coverage, gaps), nil
}

func emptyNativeWatchHistory(coverage string) NativeSignalWatchHistory {
	return NativeSignalWatchHistory{Coverage: coverage, Unconfirmed: []NativeSignalWatchHistoryItem{}, Ended: []NativeSignalWatchHistoryItem{}, Gaps: []string{}}
}

func nativeWatchHistoryGaps(raw []string) []string {
	out := []string{}
	for _, g := range raw {
		switch g {
		case nativeWatchHistoryGapRoot, nativeWatchHistoryGapRootLimit, nativeWatchHistoryGapCandidateLimit, nativeWatchHistoryGapCandidate, nativeWatchHistoryGapChanged:
		default:
			g = nativeWatchHistoryGapRoot
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}
func unavailableNativeWatchHistory(gaps []string) NativeSignalWatchHistory {
	out := emptyNativeWatchHistory("unavailable")
	out.Gaps = nativeWatchHistoryGaps(gaps)
	if len(out.Gaps) == 0 {
		out.Gaps = append(out.Gaps, nativeWatchHistoryGapRoot)
	}
	return out
}

func nativeWatchHistoryItem(v NativeSignalWatchView) (NativeSignalWatchHistoryItem, bool) {
	minimum := NativeSignalWatchHistoryItem{WatchID: v.WatchID, Status: "unconfirmed"}
	// 无法核对领取凭证时只相信经过枚举的原编号，不猜测委托/次数。
	if v.MandateID == "" {
		return minimum, v.Status == "unconfirmed"
	}
	if !personal.ValidMandateID(v.MandateID) || v.BaseRevision == 0 || v.BaseRevision >= nativeMaxSignalRevision || v.StartedAt == nil || v.Until == nil || v.StartedAt.IsZero() || !v.Until.After(*v.StartedAt) || v.Until.Sub(*v.StartedAt) > 24*time.Hour || v.MaxChecks == nil || v.ChecksAttempted == nil || v.ChecksConfirmed == nil {
		return minimum, false
	}
	a, b, n := *v.ChecksAttempted, *v.ChecksConfirmed, *v.MaxChecks
	if n < 1 || n > 8 || a < 0 || b < 0 || b > a || a > n || v.LastRevision != v.BaseRevision+uint64(b) || v.LastRevision > nativeMaxSignalRevision || !validNativeWatchReason(v.Reason) || (b == 0 && v.LastResult != "") || (b > 0 && !validNativeWatchResult(v.LastResult)) {
		return minimum, false
	}
	if v.Status != "ended" && v.Status != "unconfirmed" {
		return minimum, false
	}
	if v.Status == "ended" && (a != b || v.Reason == "pending" || v.Reason == "unknown") {
		return minimum, false
	}
	return NativeSignalWatchHistoryItem{WatchID: v.WatchID, Status: v.Status, MandateID: v.MandateID, BaseRevision: v.BaseRevision, LastRevision: v.LastRevision, StartedAt: v.StartedAt, Until: v.Until, MaxChecks: v.MaxChecks, ChecksAttempted: v.ChecksAttempted, ChecksConfirmed: v.ChecksConfirmed, Reason: v.Reason, LastResult: v.LastResult}, true
}

func projectNativeSignalWatchHistory(rows []NativeSignalWatchView, observed *int, coverage string, gaps []string) NativeSignalWatchHistory {
	if (coverage != "complete" && coverage != "partial") || observed == nil || *observed < 0 || *observed < len(rows) || *observed > 4096 || len(rows) > 128 {
		return unavailableNativeWatchHistory(gaps)
	}
	out := emptyNativeWatchHistory(coverage)
	out.Gaps = nativeWatchHistoryGaps(gaps)
	partial := func(g string) {
		out.Coverage = "partial"
		if !slices.Contains(out.Gaps, g) {
			out.Gaps = append(out.Gaps, g)
		}
	}
	if *observed > len(rows) {
		partial(nativeWatchHistoryGapCandidateLimit)
	}
	if len(out.Gaps) > 0 {
		out.Coverage = "partial"
	}
	seen := map[string]bool{}
	for _, v := range rows {
		if !nativeWatchIDPattern.MatchString(v.WatchID) || seen[v.WatchID] {
			return unavailableNativeWatchHistory(nil)
		}
		seen[v.WatchID] = true
		item, ok := nativeWatchHistoryItem(v)
		if !ok {
			partial(nativeWatchHistoryGapCandidate)
		}
		if item.Status == "ended" {
			out.Ended = append(out.Ended, item)
		} else {
			out.Unconfirmed = append(out.Unconfirmed, item)
		}
	}
	ordered := func(items []NativeSignalWatchHistoryItem) {
		sort.Slice(items, func(i, j int) bool {
			a, b := items[i], items[j]
			if a.StartedAt == nil && b.StartedAt != nil {
				return true
			}
			if a.StartedAt != nil && b.StartedAt == nil {
				return false
			}
			if a.StartedAt != nil && b.StartedAt != nil && !a.StartedAt.Equal(*b.StartedAt) {
				return a.StartedAt.After(*b.StartedAt)
			}
			return a.WatchID < b.WatchID
		})
	}
	ordered(out.Unconfirmed)
	ordered(out.Ended)
	o, scanned, unknown, ended := *observed, len(rows), len(out.Unconfirmed), len(out.Ended)
	out.ObservedCount = &o
	out.ScannedCount = &scanned
	out.UnconfirmedCount = &unknown
	out.EndedCount = &ended
	if unknown > nativeWatchHistoryOutputLimit {
		out.Unconfirmed = out.Unconfirmed[:nativeWatchHistoryOutputLimit]
		partial(nativeWatchHistoryGapOutput)
	}
	if ended > nativeWatchHistoryOutputLimit {
		out.Ended = out.Ended[:nativeWatchHistoryOutputLimit]
		partial(nativeWatchHistoryGapOutput)
	}
	if out.Coverage == "partial" && len(out.Gaps) == 0 {
		partial(nativeWatchHistoryGapCandidate)
	}
	return out
}
