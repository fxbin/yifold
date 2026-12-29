//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestOriginalNativeSelectedCredentialedAskB380(t *testing.T) {
	for _, mode := range []string{"actual", "old3", "stale_callback", "wrong_digest", "legacy_mode", "stale_before_send", "stale_after_intent"} {
		t.Run(mode, func(t *testing.T) {
			var hits atomic.Int32
			var mu sync.Mutex
			var state string
			var review goalDAGNativeInitialRemoteReviewV1
			var actualIntent modelSendIntent
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				raw, e := io.ReadAll(r.Body)
				mu.Lock()
				defer mu.Unlock()
				if e != nil || r.Method != "POST" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer "+goalDAGNativeInitialFixtureBearerV1 || r.Header.Get("Cookie") != "" {
					t.Error("literal fixture-only wire")
				}
				dir := filepath.Join(state, modelSendsDir)
				entries, e := os.ReadDir(dir)
				if e != nil || len(entries) != 1 {
					t.Error("original durable intent before wire", e)
					return
				}
				rec, e := os.ReadFile(filepath.Join(dir, entries[0].Name()))
				if e != nil || json.Unmarshal(rec, &actualIntent) != nil || actualIntent.BodySHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256(raw)) || bytes.Contains(rec, []byte(goalDAGNativeInitialFixtureBearerV1)) {
					t.Error("exact original intent", e)
				}
				norm, ne := canonicaljson.NormalizeObjectMembers(raw)
				if ne != nil || len(norm) != review.Facts.RequestCanonicalBodyBytes || fmt.Sprintf("sha256:%x", sha256.Sum256(norm)) != review.Facts.RequestCanonicalBodyDigest {
					t.Error("physical canonical body does not match prospective review", ne)
				}
				if bytes.Contains(raw, []byte(goalDAGNativeInitialFixtureBearerV1)) {
					t.Error("credential on body")
				}
				b351SSE(w, mode == "old3")
			}))
			defer server.Close()
			cfg := b351WireCfg(server.URL)
			cfg.Provider.ID = contract.ProviderIDCustom
			cfg.Provider.APIKeyEnv = goalDAGNativeInitialFixtureRefV1
			cfg.Provider.Admission = config.ProviderAdmissionRequired
			cfg.Provider.Capability.ContextWindowTokens = 1000000
			cfg.Provider.Capability.MaxOutputTokens = 131072
			cfg.Context.AutoCompact = false
			cfg.Context.AdaptiveProtectedPrefix = false
			cfg.Policy.Write, cfg.Policy.Exec = "ask", "ask"
			cfg.Verification.Commands = []config.VerificationCommand{{ID: "check", Argv: []string{"/bin/true"}, CWD: ".", Timeout: "5s", MaxOutputBytes: 1024}}
			b := b340NewFrom(t, b340PreviewFixtureConfig(t, 2, cfg))
			o, _ := b312Owner(t, b)
			c, n, _, _, e := goalDAGNativeScopedRemoteOriginalMemberV1(o)
			if e != nil {
				t.Fatal(e)
			}
			mu.Lock()
			state = c.scope.StateDir
			mu.Unlock()
			ref, e := workflowsqlite.ReadColdDefinition(t.Context(), workflowDBPath(c.scope.StateDir, c.hash), c.hash, workflow.DefinitionID(n.Definition.ID))
			if e != nil {
				t.Fatal(e)
			}
			def, e := readWorkflowDefinitionArtifact(c.scope.StateDir, c.hash, ref)
			if e != nil {
				t.Fatal(e)
			}
			worker, e := workflowConfiguredNode(c.scope.Config, &def, def.Nodes[0])
			if e != nil {
				t.Fatal(e)
			}
			decision := b374SeedAdmission(t, c, worker, "strong")
			fixture, e := newGoalDAGNativeInitialCredentialedLoopbackV1(worker, server.Certificate().Raw)
			if e != nil {
				t.Fatal(e)
			}
			now := time.Now().UTC()
			trial := goalDAGNativeScopedRemoteTrialFactsV1{TrialID: "trial_credentialed_local_only", SourceDigest: b374TrialDigest("source"), BinaryDigest: b374TrialDigest("binary"), FixtureDigest: b374TrialDigest("local-synthetic-fixture"), HumanReviewDigest: b374TrialDigest("synthetic review"), ReviewedAt: now, ExpiresAt: now.Add(8 * time.Minute)}
			x, e := b.f.svc.newGoalDAGScopedNativeCredentialedAskReviewV1(t.Context(), o, trial, fixture)
			if e != nil {
				t.Fatal("prospective local actual native", e)
			}
			mu.Lock()
			review = x.review
			mu.Unlock()
			if review.Endpoint != server.URL+"/v1/chat/completions" || review.Facts.Subject.RunID != b.roster.Members[0].Subject.RunID || review.Admission.DecisionFingerprint != decision.DecisionFingerprint || review.matches(worker, review.Facts, review.Admission, review.Digest, now) {
				t.Fatal("direct remote review accepted local")
			}
			before, _ := b312Parent(t, b)
			if mode == "legacy_mode" {
				_, e := b.f.svc.observeOriginalNativeScopedInitialAskLoopbackV1(t.Context(), o, fixture.review, nil)
				after, _ := b312Parent(t, b)
				if e == nil || hits.Load() != 0 || o.claimUsed.Load() || !reflect.DeepEqual(before, after) || goalDAGAttachmentNoJournalV1(c) != nil || !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) {
					t.Fatal("legacy credentialed fixture bypass", e)
				}
				return
			}
			digest := review.Digest
			if mode == "wrong_digest" {
				digest = b374TrialDigest("foreign")
			}
			var authCalls int
			checkpoint := func(stage string, seq uint64) error {
				if (mode == "stale_before_send" && stage == "after_exact_append" || mode == "stale_after_intent" && stage == "after_native_intent") && seq == 4 {
					b374Revoke(t, c, worker, decision)
				}
				return nil
			}
			out, e := b.f.svc.observeOriginalNativeScopedCredentialedAskV1(t.Context(), o, x, digest, func(_ context.Context, r goalDAGNativeInitialRemoteReviewV1) error {
				authCalls++
				if !reflect.DeepEqual(r, review) {
					t.Fatal("different reviewed facts")
				}
				if mode == "stale_callback" {
					b374Revoke(t, c, worker, decision)
				}
				return nil
			}, checkpoint)
			if mode == "wrong_digest" || mode == "stale_callback" {
				after, _ := b312Parent(t, b)
				if e == nil || out.AskConfirmed || hits.Load() != 0 || !reflect.DeepEqual(before, after) || o.claimUsed.Load() || !goalDAGNativeInitialWireAbsentV1(c.scope.StateDir, c.roots.files[1]) || goalDAGAttachmentNoJournalV1(c) != nil {
					t.Fatal("stale preclaim path", e, hits.Load())
				}
				if (mode == "wrong_digest" && authCalls != 0) || (mode == "stale_callback" && authCalls != 1) {
					t.Fatal("review callback", authCalls)
				}
				return
			}
			if mode == "stale_before_send" || mode == "stale_after_intent" {
				if e == nil || out.AskConfirmed || hits.Load() != 0 || !o.held.Load() || !out.Birth.ParentConfirmed {
					t.Fatal("stale admitted send", e, hits.Load())
				}
				jp := b287OriginalJournal(t, b, 0)
				pin, pe := os.Lstat(jp)
				if pe != nil {
					t.Fatal(pe)
				}
				j, pe := journalsqlite.OpenBuilderJoinColdV1(t.Context(), jp, pin)
				if pe != nil {
					t.Fatal(pe)
				}
				rows, pe := j.Load(t.Context(), out.RunID)
				ce := j.Close()
				if pe != nil || ce != nil || len(rows) != 4 || rows[3].Type != domain.EventModelRequestStarted {
					t.Fatal("stale exact original seq4", pe, ce, len(rows))
				}
				records, pe := os.ReadDir(filepath.Join(c.scope.StateDir, modelSendsDir))
				wantRecords := 0
				if mode == "stale_after_intent" {
					wantRecords = 1
				}
				if pe != nil || len(records) != wantRecords {
					t.Fatal("stale native wire receipt", pe, len(records), wantRecords)
				}
				if wantRecords == 1 {
					raw, pe := os.ReadFile(filepath.Join(c.scope.StateDir, modelSendsDir, records[0].Name()))
					var retained modelSendIntent
					if pe != nil || json.Unmarshal(raw, &retained) != nil || retained.Run != out.RunID || rows[3].AttemptID == nil || retained.Attempt != *rows[3].AttemptID || bytes.Contains(raw, []byte(goalDAGNativeInitialFixtureBearerV1)) {
						t.Fatal("retained exact native intent", pe)
					}
				}
				return
			}
			mu.Lock()
			intent := actualIntent
			mu.Unlock()
			if hits.Load() != 1 || authCalls != 1 || !out.Birth.ParentConfirmed || intent.Run != out.RunID || intent.Attempt == "" {
				t.Fatal("original one POST", e, hits.Load(), authCalls)
			}
			if mode == "actual" {
				if e != nil || !out.AskConfirmed || out.AttemptConfirmed || out.AskHead.Sequence != 8 || o.held.Load() {
					t.Fatal("actual Ask8", e, out.AskConfirmed)
				}
				actual := b340Cold(t, b, out)
				if actual.ModelRequests != 1 || actual.Projection.PendingApproval == nil {
					t.Fatal("original pending Ask")
				}
			} else if e == nil || out.AskConfirmed || !o.held.Load() {
				t.Fatal("old3 permitted", e)
			}
			jp := b287OriginalJournal(t, b, 0)
			fi, e := os.Lstat(jp)
			if e != nil {
				t.Fatal(e)
			}
			j, e := journalsqlite.OpenBuilderJoinColdV1(t.Context(), jp, fi)
			if e != nil {
				t.Fatal(e)
			}
			events, e := j.Load(t.Context(), out.RunID)
			ce := j.Close()
			want := 8
			if mode == "old3" {
				want = 4
			}
			if e != nil || ce != nil || len(events) != want || events[3].AttemptID == nil || *events[3].AttemptID != intent.Attempt {
				t.Fatal("exact original tail", e, ce, len(events))
			}
			if _, e = domain.Replay(events); e != nil {
				t.Fatal(e)
			}
			_, v := b312Parent(t, b)
			if v.Sequence != 6 || v.NativeScope.Birth == nil || !o.intent.ledgerExact(t.Context(), o.grant, o.pin, o.head) {
				t.Fatal("parent or ledger changed")
			}
			sibling := b287OriginalJournal(t, b, 1)
			sf, e := os.Lstat(sibling)
			sd, de := os.Lstat(filepath.Dir(sibling))
			if e != nil || de != nil {
				t.Fatal(e, de)
			}
			pair := out.Birth.Pairs.Children[1].Attempted
			sr := out.Birth.Pairs.Artifacts.Draft.Children[1].Route
			got, e := journalsqlite.ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), sibling, journalsqlite.GoalDAGNativeSelectedBirthPinV1{File: sf, Directory: sd}, pair, sr)
			if e != nil || !reflect.DeepEqual(got, pair) {
				t.Fatal("sibling changed", e)
			}
			if _, e = os.Lstat(filepath.Join(c.scope.Workspace, "fixture.txt")); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("patch executed", e)
			}
			dir := filepath.Join(c.scope.StateDir, modelSendsDir)
			entries, e := os.ReadDir(dir)
			if e != nil || len(entries) != 2 {
				t.Fatal("exact receipts", e)
			}
			for _, entry := range entries {
				raw, e := os.ReadFile(filepath.Join(dir, entry.Name()))
				if e != nil || bytes.Contains(raw, []byte(goalDAGNativeInitialFixtureBearerV1)) {
					t.Fatal("receipt exposed credential", e)
				}
			}
			if _, e = b.f.svc.observeOriginalNativeScopedCredentialedAskV1(t.Context(), o, x, digest, func(context.Context, goalDAGNativeInitialRemoteReviewV1) error {
				t.Error("replay callback")
				return nil
			}, nil); e == nil || hits.Load() != 1 {
				t.Fatal("replayed original")
			}
		})
	}
}

// Direct malformed internal union input; no provider or real authority. The
// original pre-claim gate must deny before even native Task/Workflow changes.
func TestNativeCredentialedModeUnionB380Phase2(t *testing.T) {
	for _, kind := range []string{"factory_credentialed", "single_unsealed_credentialed", "dual_credentialed"} {
		t.Run(kind, func(t *testing.T) {
			b := b340New(t)
			o, _ := b312Owner(t, b)
			before := b198SnapshotV1(t, b.f.scopes()...)
			callbacks := 0
			req := &goalDAGScopedRuntimeOwnerRequestV1{original: o, observe: func(context.Context, *goalDAGNativeScopedRuntimeOwnerV1) error {
				callbacks++
				return errors.New("fixture observation trap: no model or effect")
			}}
			req.self = req
			credentialed := &goalDAGScopedNativeCredentialedAskReviewV1{original: o}
			credentialed.self = credentialed
			one := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: &goalDAGScopedNativeInitialAskOutcomeV1{}, credentialed: credentialed}
			one.self = one
			switch kind {
			case "factory_credentialed":
				one.factory = func(config.Config) (ports.Provider, error) {
					callbacks++
					return nil, errors.New("unexpected fixture provider")
				}
				req.initialAsk = one
			case "single_unsealed_credentialed":
				one.wireReview = &goalDAGNativeInitialWireReviewV1{}
				req.initialAsk = one
			case "dual_credentialed":
				dout := &goalDAGScopedNativeDualInitialAskOutcomeV1{}
				d := &goalDAGScopedNativeDualInitialAskV1{original: o, out: dout, failedCh: make(chan struct{})}
				d.self = d
				for i := range d.requests {
					q := &goalDAGScopedNativeInitialAskRequestV1{original: o, out: &dout.Members[i], wireReview: &goalDAGNativeInitialWireReviewV1{}, dual: d}
					q.self = q
					d.requests[i] = q
					d.readyCh[i] = make(chan struct{})
				}
				d.requests[0].credentialed = credentialed
				req.dualAsk = d
			}
			got, e := b.f.svc.claimPrepareAttachBindBirthPublishNativeScopedCohortInlineV1(t.Context(), o, nil, req)
			unchanged := reflect.DeepEqual(before, b198SnapshotV1(t, b.f.scopes()...))
			if e == nil || got.ParentConfirmed || o.claimUsed.Load() || o.held.Load() || callbacks != 0 || !unchanged {
				t.Fatalf("credentialed mixed mode reached original work: err=%v claimed=%v published=%v held=%v callbacks=%d unchanged=%v", e, o.claimUsed.Load(), got.ParentConfirmed, o.held.Load(), callbacks, unchanged)
			}
		})
	}
}
