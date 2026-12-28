package agent

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/adapters/journal/memory"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

var errAsyncDeliveryInterrupted = errors.New("test interruption before child delivery consumption")

// The first submitted event reaches the real journal; only the following
// consumption append fails. No fabricated submitted or consumed event is used.
type asyncDeliveryInterruptedJournal struct {
	*memory.Journal
	child      domain.RunID
	fail       bool
	childLoads int
}

func (j *asyncDeliveryInterruptedJournal) Append(ctx context.Context, seq uint64, draft domain.EventDraft) (domain.Event, error) {
	if j.fail && draft.Type == domain.EventSteeringInputConsumed {
		j.fail = false
		return domain.Event{}, errAsyncDeliveryInterrupted
	}
	return j.Journal.Append(ctx, seq, draft)
}

func (j *asyncDeliveryInterruptedJournal) Load(ctx context.Context, id domain.RunID) ([]domain.Event, error) {
	if id == j.child {
		j.childLoads++
	}
	return j.Journal.Load(ctx, id)
}

type asyncDeliveryCountStore struct {
	ArtifactStore
	puts int
}

func (s *asyncDeliveryCountStore) Put(body []byte, media string) (contract.Ref, error) {
	s.puts++
	return s.ArtifactStore.Put(body, media)
}

func asyncDeliveryFacts(t *testing.T, f *asyncFixture, child string) ([]domain.Event, []steeringInputPayload, []steeringConsumedPayload) {
	t.Helper()
	events, err := f.journal.Load(context.Background(), f.runID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := domain.Replay(events); err != nil {
		t.Fatal(err)
	}
	var submitted []steeringInputPayload
	var consumed []steeringConsumedPayload
	for _, event := range events {
		switch event.Type {
		case domain.EventSteeringInputSubmitted:
			var p steeringInputPayload
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.InputID == asyncChildResultInputID(child) {
				submitted = append(submitted, p)
			}
		case domain.EventSteeringInputConsumed:
			var p steeringConsumedPayload
			if err := json.Unmarshal(event.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.InputID == asyncChildResultInputID(child) {
				consumed = append(consumed, p)
			}
		}
	}
	return events, submitted, consumed
}

func TestAsyncChildDeliveryRecoversFrozenSubmission(t *testing.T) {
	ctx := context.Background()
	f := newAsyncFixture(t)
	child := string(domain.NewRunID())
	f.appendChildFact(t, child, false, "")
	f.appendChildFact(t, child, true, "ok")
	f.seedChildRun(t, child, "original child result")
	j := &asyncDeliveryInterruptedJournal{Journal: f.journal, child: domain.RunID(child), fail: true}
	store := &asyncDeliveryCountStore{ArtifactStore: f.loop.Artifacts}
	f.loop.Journal = j
	f.loop.Artifacts = store
	input := RunInput{RunID: f.runID, WorkspaceHash: "ws"}
	p := f.projection(t)
	first, err := f.loop.deliverCompletedAsyncChildren(ctx, &p, input, nil)
	if !errors.Is(err, errAsyncDeliveryInterrupted) || len(first) != 0 {
		t.Fatalf("interruption: messages=%#v err=%v", first, err)
	}
	pending, submitted, consumed := asyncDeliveryFacts(t, f, child)
	if len(submitted) != 1 || len(consumed) != 0 || submitted[0].ContentRef == nil || store.puts != 1 || j.childLoads != 1 {
		t.Fatalf("first durable facts: submitted=%d consumed=%d puts=%d reads=%d", len(submitted), len(consumed), store.puts, j.childLoads)
	}
	frozen := *submitted[0].ContentRef
	raw, err := store.Open(frozen)
	if err != nil {
		t.Fatal(err)
	}
	// Fresh runtime object and freshly replayed journal, not the interrupted
	// projection or its mutable in-process delivery map.
	cold := &Loop{Journal: j, Artifacts: store, steeringConsumed: steeringConsumedFromEvents(pending)}
	p = f.projection(t)
	messages, err := cold.deliverCompletedAsyncChildren(ctx, &p, input, nil)
	if err != nil {
		t.Fatal(err)
	}
	settled, submitted, consumed := asyncDeliveryFacts(t, f, child)
	if len(submitted) != 1 || len(consumed) != 1 || !reflect.DeepEqual(submitted[0].ContentRef, &frozen) || !reflect.DeepEqual(consumed[0].ContentRef, &frozen) || store.puts != 1 || j.childLoads != 1 {
		t.Fatalf("recovered facts: submitted=%d consumed=%d puts=%d reads=%d", len(submitted), len(consumed), store.puts, j.childLoads)
	}
	if consumed[0].Kind != steeringKindSubagentResult || consumed[0].Outcome != "applied" || len(messages) != 1 || messages[0].Role != "user" || messages[0].Content != asyncChildResultMessagePrefix+string(raw) {
		t.Fatalf("recovered delivery: %#v %#v", consumed, messages)
	}
	rebuilt, err := cold.rebuildMessagesFromEvents(settled, "parent", false)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, m := range rebuilt {
		if strings.HasPrefix(m.Content, asyncChildResultMessagePrefix) {
			count++
			if m.Content != messages[0].Content {
				t.Fatal("cold message diverges from delivered artifact")
			}
		}
	}
	if count != 1 {
		t.Fatalf("replayed message count %d", count)
	}
	again := &Loop{Journal: j, Artifacts: store, steeringConsumed: steeringConsumedFromEvents(settled)}
	p = f.projection(t)
	repeated, err := again.deliverCompletedAsyncChildren(ctx, &p, input, nil)
	if err != nil || len(repeated) != 0 || j.childLoads != 1 || store.puts != 1 {
		t.Fatalf("second cold delivery: messages=%d reads=%d puts=%d err=%v", len(repeated), j.childLoads, store.puts, err)
	}
	final, _, _ := asyncDeliveryFacts(t, f, child)
	if !reflect.DeepEqual(final, settled) {
		t.Fatal("already settled history changed")
	}
}

func TestAsyncChildDeliveryRejectsAmbiguousFrozenSubmission(t *testing.T) {
	for _, mode := range []string{"missing_ref", "wrong_kind", "wrong_child", "wrong_outcome", "wrong_size", "wrong_media", "missing_artifact", "duplicate", "before_completion", "unknown_ref_field", "duplicate_ref_field"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			f := newAsyncFixture(t)
			child := string(domain.NewRunID())
			f.appendChildFact(t, child, false, "")
			if mode != "before_completion" {
				f.appendChildFact(t, child, true, "ok")
			}
			f.seedChildRun(t, child, "do not fetch again")
			summary := "child_run_id: " + child + "\noutcome: ok\nsummary: frozen"
			if mode == "wrong_child" {
				summary = "child_run_id: " + string(domain.NewRunID()) + "\noutcome: ok"
			}
			if mode == "wrong_outcome" {
				summary = "child_run_id: " + child + "\noutcome: failed"
			}
			ref, err := f.loop.Artifacts.Put([]byte(summary), "text/plain")
			if err != nil {
				t.Fatal(err)
			}
			payload := steeringInputPayload{InputID: asyncChildResultInputID(child), Kind: steeringKindSubagentResult, ContentRef: &ref}
			switch mode {
			case "missing_ref":
				payload.ContentRef = nil
			case "wrong_kind":
				payload.Kind = steeringKindSteer
			case "wrong_size":
				ref.Bytes++
			case "wrong_media":
				ref.MediaType = "application/json"
			case "missing_artifact":
				ref.SHA256 = "sha256:" + strings.Repeat("f", 64)
			}
			draft := domain.EventDraft{RunID: f.runID, WorkspaceHash: "ws", Type: domain.EventSteeringInputSubmitted, Payload: mustJSON(payload)}
			if mode == "unknown_ref_field" || mode == "duplicate_ref_field" {
				extra := `,"extra":true`
				if mode == "duplicate_ref_field" {
					extra = `,"bytes":1`
				}
				rawRef, err := json.Marshal(ref)
				if err != nil {
					t.Fatal(err)
				}
				draft.Payload = json.RawMessage(`{"input_id":"` + payload.InputID + `","kind":"subagent_result","content_ref":` + strings.TrimSuffix(string(rawRef), "}") + extra + `}}`)
			}
			f.appendEvent(t, draft)
			if mode == "before_completion" {
				f.appendChildFact(t, child, true, "ok")
			}
			if mode == "duplicate" {
				f.appendEvent(t, draft)
			}
			before, _, _ := asyncDeliveryFacts(t, f, child)
			j := &asyncDeliveryInterruptedJournal{Journal: f.journal, child: domain.RunID(child)}
			store := &asyncDeliveryCountStore{ArtifactStore: f.loop.Artifacts}
			cold := &Loop{Journal: j, Artifacts: store, steeringConsumed: steeringConsumedFromEvents(before)}
			p := f.projection(t)
			messages, err := cold.deliverCompletedAsyncChildren(ctx, &p, RunInput{RunID: f.runID, WorkspaceHash: "ws"}, []ports.Message{})
			after, _, _ := asyncDeliveryFacts(t, f, child)
			if err == nil || len(messages) != 0 || j.childLoads != 0 || store.puts != 0 || !reflect.DeepEqual(before, after) {
				t.Fatalf("ambiguous %s must fail closed: messages=%d reads=%d puts=%d journal changed=%v err=%v", mode, len(messages), j.childLoads, store.puts, !reflect.DeepEqual(before, after), err)
			}
		})
	}
}
