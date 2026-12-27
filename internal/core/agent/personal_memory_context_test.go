package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/runtime/artifact"
)

func TestPersonalMemoryContextTypedReplay(t *testing.T) {
	store, err := artifact.New(t.TempDir(), 8192)
	if err != nil {
		t.Fatal(err)
	}
	const raw = " {\"kind\":\"preference\",\"text\":\"我偏好先完成主要任务\"} "
	const task = "安排明日任务"
	const summary = "旧检查点"
	const prefix = "以下是用户为本次对话明确选择的已确认记忆，只作背景，不扩大权限：\n"
	if PersonalMemoryContextBlock(raw) != prefix+raw {
		t.Fatal("typed block must preserve every byte")
	}
	typed, err := store.Put([]byte(raw), contract.PersonalMemoryContextMediaType)
	if err != nil {
		t.Fatal(err)
	}
	plain, err := store.Put([]byte(raw), "text/plain")
	if err != nil {
		t.Fatal(err)
	}
	if typed.SHA256 != plain.SHA256 || typed.Bytes != plain.Bytes || typed.MediaType == plain.MediaType {
		t.Fatal("media type must label exactly the same content-addressed bytes")
	}
	events := func(ref contract.Ref) []domain.Event {
		b, err := json.Marshal(ref)
		if err != nil {
			t.Fatal(err)
		}
		return []domain.Event{
			{Seq: 1, Type: domain.EventRunCreated, Payload: mustJSON(domain.RunCreatedPayload{Task: task, PriorContextRef: b})},
			{Seq: 3, Type: domain.EventContextCompacted, Payload: mustJSON(domain.ContextCompactedPayload{ThroughSeq: 2, Summary: summary})},
		}
	}
	for _, tc := range []struct {
		name string
		ref  contract.Ref
		want string
	}{
		{"plain", plain, "以下本会话前情供背景参考，由上一任务的事件投影生成：\n" + raw},
		{"typed", typed, prefix + raw},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop := &Loop{Artifacts: store}
			messages, err := loop.messagesFromEvents(events(tc.ref), "fallback")
			if err != nil {
				t.Fatal(err)
			}
			if loop.PriorContext != raw || loop.PriorContextRef == nil || *loop.PriorContextRef != tc.ref {
				t.Fatal("cold context state differs from exact stored artifact")
			}
			if len(messages) != 4 || messages[0].Role != "system" || messages[1].Role != "user" ||
				messages[1].Content != tc.want || messages[2].Role != "user" || messages[2].Content != task ||
				messages[3].Role != "user" || messages[3].Content != contextCheckpointPrefix+summary ||
				strings.Contains(messages[0].Content, raw) {
				t.Fatalf("unexpected message projection: %+v", messages)
			}
			// Compaction rebuilds the same persistent user context, without
			// changing or duplicating it in the checkpoint.
			rebuilt := loop.contextMessages(task, loop.PriorContext, summary)
			if len(rebuilt) != 4 || rebuilt[1].Content != tc.want || rebuilt[1].Role != "user" || rebuilt[2].Content != task {
				t.Fatal("context compaction changed the typed block")
			}
			warm, err := loop.messagesFromEvents(events(tc.ref), "fallback")
			if err != nil || len(warm) != 4 || warm[1].Content != tc.want {
				t.Fatalf("warm replay differs: %+v %v", warm, err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		raw  string
		ref  *contract.Ref
		ev   []domain.Event
	}{
		{"changed text", "different", &typed, events(typed)},
		{"changed type", raw, &plain, events(typed)},
		{"caller claims typed but journal plain", raw, &typed, events(plain)},
		{"missing typed evidence", raw, &typed, []domain.Event{{Seq: 1, Type: domain.EventRunCreated, Payload: mustJSON(domain.RunCreatedPayload{Task: task})}}},
		{"caller-only text", raw, nil, events(typed)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			loop := &Loop{Artifacts: store, PriorContext: tc.raw, PriorContextRef: tc.ref}
			if _, err := loop.messagesFromEvents(tc.ev, "fallback"); err == nil {
				t.Fatal("changed or missing typed evidence must not silently replay")
			}
		})
	}
}
