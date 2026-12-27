package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func nativePersonalChatHistoryFixture(i int, created time.Time) nativePersonalChatClaim {
	return nativePersonalChatClaim{
		ChatID: fmt.Sprintf("chat_1_%022d", i), RunID: domain.RunID(fmt.Sprintf("run_1_%022d", i)),
		Role: "organizer", CreatedAt: created, ValidUntil: created.Add(5 * time.Minute),
		QuestionDigest: "private-digest", ReviewDigest: "private-review", ConfigFingerprint: "private-config",
		ProviderID: "private-provider", Model: "private-model", Protocol: "private-protocol", MaxOutputTokens: 1234,
	}
}

func TestNativePersonalChatHistoryProjection(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	rows := []nativePersonalChatClaim{}
	for i := 30; i >= 1; i-- {
		created := now.Add(-time.Duration(i/2) * time.Minute).In(time.FixedZone("offset", 8*60*60))
		rows = append(rows, nativePersonalChatHistoryFixture(i, created))
	}
	out := projectNativePersonalChatHistory(rows, "complete", nil, false, now)
	if out.Coverage != "partial" || !reflect.DeepEqual(out.Gaps, []string{"output_limit"}) || len(out.Items) != 24 {
		t.Fatal(out)
	}
	for i, item := range out.Items {
		expected := nativePersonalChatHistoryFixture(i+1, now.Add(-time.Duration((i+1)/2)*time.Minute))
		if item.Status != "claimed" || item.ChatID != expected.ChatID || item.FirstRunID != string(expected.RunID) || !item.CreatedAt.Equal(expected.CreatedAt) || item.CreatedAt.Location() != time.UTC || item.Role != "organizer" {
			t.Fatal(i, item)
		}
	}
	raw, e := json.Marshal(out)
	if e != nil {
		t.Fatal(e)
	}
	var wire struct {
		Items []map[string]json.RawMessage `json:"items"`
	}
	if e = json.Unmarshal(raw, &wire); e != nil {
		t.Fatal(e)
	}
	for _, item := range wire.Items {
		if len(item) != 5 {
			t.Fatal("unexpected metadata fields", item)
		}
		for _, key := range []string{"chat_id", "first_run_id", "created_at", "role", "status"} {
			if _, ok := item[key]; !ok {
				t.Fatal("missing", key)
			}
		}
	}

	synthetic := nativePersonalChatHistoryFixture(99, now)
	synthetic.Synthetic = true
	pair := []nativePersonalChatClaim{rows[0], synthetic}
	out = projectNativePersonalChatHistory(pair, "partial", []string{"changed", "changed"}, false, now)
	if out.Coverage != "partial" || len(out.Items) != 1 || !reflect.DeepEqual(out.Gaps, []string{"changed", "candidate_unverified"}) || out.Items[0].ChatID != pair[0].ChatID {
		t.Fatal(out)
	}
	out = projectNativePersonalChatHistory(pair, "complete", nil, true, now)
	if out.Coverage != "complete" || len(out.Items) != 2 || len(out.Gaps) != 0 || out.Items[0].ChatID != synthetic.ChatID || out.Items[0].Status != "claimed" {
		t.Fatal(out)
	}
	out = projectNativePersonalChatHistory([]nativePersonalChatClaim{synthetic}, "complete", nil, false, now)
	if out.Coverage != "partial" || len(out.Items) != 0 || !reflect.DeepEqual(out.Gaps, []string{"candidate_unverified"}) {
		t.Fatal(out)
	}
	empty := projectNativePersonalChatHistory(nil, "complete", nil, false, now)
	if empty.Coverage != "complete" || empty.Items == nil || empty.Gaps == nil || len(empty.Items) != 0 || len(empty.Gaps) != 0 {
		t.Fatal(empty)
	}
	unavailable := projectNativePersonalChatHistory(nil, "unavailable", []string{"root_limit"}, false, now)
	if unavailable.Coverage != "unavailable" || unavailable.Items == nil || len(unavailable.Items) != 0 || !reflect.DeepEqual(unavailable.Gaps, []string{"root_limit"}) {
		t.Fatal(unavailable)
	}
}

func TestNativePersonalChatHistoryProjectionFailsClosed(t *testing.T) {
	now := time.Now().UTC()
	valid := nativePersonalChatHistoryFixture(1, now)
	for _, mode := range []string{"chat", "run", "role", "zero-time", "future", "year-overflow", "review-window", "duplicate-chat", "duplicate-run", "over-limit", "coverage", "unknown-gap", "partial-empty", "complete-gap", "unavailable-rows", "unavailable-empty"} {
		t.Run(mode, func(t *testing.T) {
			rows := []nativePersonalChatClaim{valid}
			coverage, gaps := "complete", []string{}
			switch mode {
			case "chat":
				rows[0].ChatID = "private chat"
			case "run":
				rows[0].RunID = "private run"
			case "role":
				rows[0].Role = "private role"
			case "zero-time":
				rows[0].CreatedAt = time.Time{}
			case "future":
				rows[0].CreatedAt = now.Add(time.Second)
				rows[0].ValidUntil = rows[0].CreatedAt.Add(5 * time.Minute)
			case "year-overflow":
				rows[0].CreatedAt = time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)
			case "review-window":
				rows[0].ValidUntil = now.Add(6 * time.Minute)
			case "duplicate-chat":
				rows = append(rows, nativePersonalChatHistoryFixture(2, now))
				rows[1].ChatID = valid.ChatID
			case "duplicate-run":
				rows = append(rows, nativePersonalChatHistoryFixture(2, now))
				rows[1].RunID = valid.RunID
			case "over-limit":
				for i := 2; i <= 129; i++ {
					rows = append(rows, nativePersonalChatHistoryFixture(i, now))
				}
			case "coverage":
				coverage = "private status"
			case "unknown-gap":
				coverage, gaps = "partial", []string{"private source path"}
			case "partial-empty":
				coverage = "partial"
			case "complete-gap":
				gaps = []string{"changed"}
			case "unavailable-rows":
				coverage, gaps = "unavailable", []string{"root_limit"}
			case "unavailable-empty":
				coverage, rows = "unavailable", nil
			}
			out := projectNativePersonalChatHistory(rows, coverage, gaps, true, now)
			if out.Coverage != "unavailable" || out.Items == nil || len(out.Items) != 0 || !reflect.DeepEqual(out.Gaps, []string{"root_unavailable"}) {
				t.Fatal(mode, out)
			}
		})
	}
}

func TestNativePersonalChatHistoryServiceReadsOnlyClaim(t *testing.T) {
	state, claim, _ := nativeChatStorageFixture(t)
	ctx := t.Context()
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	models := 0
	svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
		models++
		return nil, errors.New("must not construct a model")
	}}
	empty, err := svc.ListNativePersonalChatHistory(ctx, state)
	if err != nil || empty.Coverage != "complete" || len(empty.Items) != 0 || len(empty.Gaps) != 0 {
		t.Fatal(empty, err)
	}
	if _, err = os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created state", err)
	}

	h, err := claimNativePersonalChat(ctx, state, claim)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	// Claim-only, no Run: a second valid ID with non-synthetic marker still
	// means no more than claimed, never a verified or running conversation.
	other := claim
	other.ChatID, other.RunID, other.Synthetic = domain.NewID("chat"), domain.NewRunID(), false
	h, err = claimNativePersonalChat(ctx, state, other)
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Close(); err != nil {
		t.Fatal(err)
	}
	// A legacy CLI-shaped directory without a native claim is not a history
	// candidate for display; its putative Journal is deliberately invalid.
	legacy := domain.NewID("chat")
	if err = os.Mkdir(filepath.Join(root, legacy), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(root, legacy, "journal.sqlite"), []byte("not a journal"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []nativePersonalChatClaim{claim, other} {
		if _, e := os.Lstat(filepath.Join(root, c.ChatID, "workspaces")); !errors.Is(e, os.ErrNotExist) {
			t.Fatal("unexpected run state", e)
		}
	}
	before := followupStateSnapshot(t, state)
	out, err := svc.ListNativePersonalChatHistory(ctx, state)
	if err != nil || out.Coverage != "complete" || len(out.Items) != 2 || len(out.Gaps) != 0 {
		t.Fatal(out, err)
	}
	for _, item := range out.Items {
		if item.ChatID == legacy || item.Status != "claimed" || item.Role != claim.Role {
			t.Fatal("incorrect metadata", item)
		}
	}
	production, err := (Service{}).ListNativePersonalChatHistory(ctx, state)
	if err != nil || production.Coverage != "partial" || !reflect.DeepEqual(production.Gaps, []string{"candidate_unverified"}) || len(production.Items) != 1 || production.Items[0].ChatID != other.ChatID || production.Items[0].Status != "claimed" {
		t.Fatal(production, err)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || models != 0 {
		t.Fatal("history changed local state or constructed model")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	out, err = svc.ListNativePersonalChatHistory(cancelled, state)
	if !errors.Is(err, context.Canceled) || out.Coverage != "unavailable" || len(out.Items) != 0 || !slices.Contains(out.Gaps, "root_unavailable") {
		t.Fatal(out, err)
	}
}
