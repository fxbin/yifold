//go:build darwin || linux

package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGNativeScopedBirthDraftB280TwoOriginalFactual(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	var trap atomic.Int32
	b.f.svc.NewProvider = func(config.Config) (ports.Provider, error) { trap.Add(1); return nil, errors.New("provider forbidden") }
	var before map[string]string
	out, e := b.f.svc.claimPrepareAttachBindDraftNativeScopedCohortObservedV1(t.Context(), o, func() error { before = b198SnapshotV1(t, b.f.scopes()...); return nil })
	if e != nil || !out.ReviewOnly || !out.Complete || len(out.Children) != 2 || o.held.Load() {
		t.Fatalf("original factual birth drafts completed=%v children=%d %v", out.Complete, len(out.Children), e)
	}
	b272Chain(t, b, out.Binding, 2)
	for j, m := range b.roster.Members {
		f := out.Children[j]
		row, c := b232Child(t, b, task.ID(m.Subject.TaskID))
		if e = validateGoalDAGScopedBirthDraftFactsV1(f); e != nil || f.Route.NativeSelectedScope == nil || f.Route.NativeSelectedScope.Grant.GrantDigest != o.pin.GrantDigest || f.Route.NativeSelectedScope.LiteralPath != m.PatchLeaf.Path || f.Route.NativeSelectedScope.LiteralMode != m.PatchLeaf.Mode || f.Route.TaskID != m.Subject.TaskID || f.Route.TaskRevision != row.Revision || f.Route.WorkerRunID != domain.RunID(m.Subject.RunID) || f.Route.WorkerCreationEventID != m.CreationEventID || f.Route.SessionID != m.Subject.SessionID || f.Route.ConfigFingerprint != m.Subject.ConfigFingerprint || f.Route.ToolManifestDigest != m.Subject.ToolManifestDigest || f.Route.WorkflowCreatedHash != "sha256:"+out.Binding.Attachment.Children[j].AttemptedCreatedEventHash || f.Route.WorkerStartedHash != "sha256:"+out.Binding.Children[j].AttemptedStartedEventHash || f.Route.NativeSelectedScope.MaxModelRequests != m.MaxModelRequests || goalDAGAttachmentNoJournalV1(c) != nil {
			t.Fatal("exact original route/draft ownership", e)
		}
	}
	if trap.Load() != 0 || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
		t.Fatal("factual draft wrote actual state, artifact, ledger or provider")
	}
}
func TestGoalDAGNativeScopedBirthDraftB280DetachedTamper(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	out, e := b.f.svc.claimPrepareAttachBindDraftNativeScopedCohortV1(t.Context(), o)
	if e != nil || !out.Complete {
		t.Fatal(e)
	}
	before := b198SnapshotV1(t, b.f.scopes()...)
	// Even the factual result is integrity checked, but it never grants an owner.
	for _, mode := range []string{"literal", "config-ref", "link-bytes", "admission", "extra payload"} {
		t.Run(mode, func(t *testing.T) {
			raw, e := json.Marshal(out.Children[0])
			if e != nil {
				t.Fatal(e)
			}
			var f goalDAGScopedBirthDraftFactV1
			if e = json.Unmarshal(raw, &f); e != nil {
				t.Fatal(e)
			}
			switch mode {
			case "literal":
				f.Route.NativeSelectedScope.LiteralPath = "other.txt"
			case "config-ref":
				f.ConfigRef.Bytes++
			case "link-bytes":
				f.TaskJSON = append(f.TaskJSON, ' ')
			case "admission":
				f.Drafts[1].EventID = domain.NewID("evt")
			case "extra payload":
				var body map[string]json.RawMessage
				if e = json.Unmarshal(f.Drafts[0].Payload, &body); e != nil {
					t.Fatal(e)
				}
				body["workspace_hash"] = json.RawMessage(`"extra"`)
				f.Drafts[0].Payload, _ = json.Marshal(body)
			}
			if validateGoalDAGScopedBirthDraftFactsV1(f) == nil {
				t.Fatal("tampered factual candidate accepted")
			}
		})
	}
	if _, e = b.f.svc.claimPrepareAttachBindDraftNativeScopedCohortV1(t.Context(), o); e == nil || !reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...)) {
		t.Fatal("factual result/owner replay")
	}
}
func TestGoalDAGNativeScopedBirthDraftB280SiblingDriftHold(t *testing.T) {
	b := b219New(t)
	o, _ := b264BirthOwner(t, b)
	out, e := b.f.svc.claimPrepareAttachBindDraftNativeScopedCohortObservedV1(t.Context(), o, func() error {
		_, c := b232Child(t, b, task.ID(b.roster.Members[1].Subject.TaskID))
		// Actual synthetic reviewed UPDATE preimage drift after all seq2 bindings.
		return os.WriteFile(filepath.Join(c.scope.Workspace, b.roster.Members[1].PatchLeaf.Path), []byte("different reviewed preimage\n"), 0600)
	})
	if e == nil || out.Complete || len(out.Children) != 0 || !o.held.Load() {
		t.Fatal("drift did not hold factual draft")
	}
	b272Chain(t, b, out.Binding, 2)
}
