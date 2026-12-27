package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func TestResolveSessionContextPersonalMemoryAuthorization(t *testing.T) {
	store, err := artifact.New(t.TempDir(), 8192)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	const raw = `{"kind":"preference","text":"我偏好先完成主要任务"}`
	digest, err := nativePersonalChatMemoryContextDigest(raw)
	if err != nil {
		t.Fatal(err)
	}
	fakeDigest := "sha256:" + strings.Repeat("a", 64)
	claim := nativePersonalChatClaim{
		ChatID: "chat_123_" + strings.Repeat("a", 22), RunID: domain.RunID("run_123_" + strings.Repeat("b", 22)),
		Memory: &nativePersonalChatMemoryBinding{
			RecordID: "item_123_" + strings.Repeat("c", 22), BaseDigest: fakeDigest, RecordDigest: fakeDigest,
			ContextDigest: digest, ExpiresAt: time.Now().Add(time.Hour),
		},
	}
	guardCalls := 0
	service := Service{nativePersonalChatWire: &nativePersonalChatWire{claim: claim}, nativePersonalChatGuard: func(context.Context) error {
		guardCalls++
		return nil
	}}
	opts := RunOptions{SessionID: claim.ChatID, PreassignedRunID: claim.RunID, PriorContext: raw, personalMemoryContext: true, Config: config.Config{Preset: config.PresetAssistant}}
	id, got, ref, err := service.resolveSessionContext(ctx, nil, store, opts)
	if err != nil || ref == nil || ref.MediaType != contract.PersonalMemoryContextMediaType || got != raw || id != claim.ChatID || guardCalls != 1 {
		t.Fatalf("exact authorized typed context did not persist: id=%q ref=%+v err=%v guard=%d", id, ref, err, guardCalls)
	}
	stored, err := store.Open(*ref)
	if err != nil || string(stored) != raw {
		t.Fatal("exact typed bytes not independently read back")
	}
	normal := Service{}
	_, plain, plainRef, err := normal.resolveSessionContext(ctx, nil, store, RunOptions{PriorContext: raw})
	if err != nil || plain != raw || plainRef == nil || plainRef.MediaType != "text/plain" || plainRef.SHA256 != ref.SHA256 {
		t.Fatal("unprivileged context must stay legacy text/plain")
	}
	for _, tc := range []struct {
		name string
		svc  Service
		opts RunOptions
	}{
		{"external typed ref", normal, RunOptions{PriorContextRef: ref}},
		{"external typed ref even with text", normal, RunOptions{PriorContext: raw, PriorContextRef: ref}},
		{"private flag without claim", normal, opts},
		{"missing private flag", service, RunOptions{SessionID: claim.ChatID, PriorContext: raw}},
		{"changed bytes", service, func() RunOptions { o := opts; o.PriorContext += " "; return o }()},
		{"supplied ref", service, func() RunOptions { o := opts; o.PriorContextRef = plainRef; return o }()},
		{"wrong session", service, func() RunOptions { o := opts; o.SessionID = "other"; return o }()},
		{"wrong run", service, func() RunOptions { o := opts; o.PreassignedRunID = "other"; return o }()},
		{"old previous run", service, func() RunOptions { o := opts; o.PrevRunID = "previous"; return o }()},
		{"fork", service, func() RunOptions { o := opts; o.ForkSource = &domain.SessionForkSource{}; return o }()},
		{"parent", service, func() RunOptions { o := opts; o.ParentRunID = "parent"; return o }()},
		{"normal preset", service, func() RunOptions { o := opts; o.Config = config.Defaults(); return o }()},
		{"implicit recall", service, func() RunOptions {
			o := opts
			o.Config.AssistantAccess = []contract.AgentCapability{contract.CapabilityMemory}
			return o
		}()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, _, _, err := tc.svc.resolveSessionContext(ctx, nil, store, tc.opts); !errors.Is(err, ErrSessionContinuation) {
				t.Fatalf("invalid typed authority accepted or wrong error: %v", err)
			}
		})
	}
	if guardCalls != 1 {
		t.Fatalf("rejected inputs touched native guard: %d", guardCalls)
	}
	denied := service
	denied.nativePersonalChatGuard = func(context.Context) error { return ErrTaskConflict }
	if _, _, _, err := denied.resolveSessionContext(ctx, nil, store, opts); !errors.Is(err, ErrTaskConflict) {
		t.Fatal("native guard rejection ignored")
	}
}
