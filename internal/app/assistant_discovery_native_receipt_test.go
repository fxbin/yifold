package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/fxbin/yifold/internal/domain"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func nativeStageProofFixture(cfg config.Config, synthetic bool) discoveryNativeStageProof {
	protocol := cfg.Provider.Protocol
	if protocol == "" {
		protocol = config.ProtocolOpenAIChatCompletions
	}
	return discoveryNativeStageProof{ConfigFingerprint: cfg.Fingerprint(), RoleID: cfg.Agent.ID, Protocol: protocol, Model: cfg.Provider.Model, InputCap: cfg.Budget.MaxInputTokens, OutputCap: cfg.Budget.MaxOutputTokens, Synthetic: synthetic}
}

func makeNativeClaimFixture(t *testing.T) (string, DiscoveryReceipt) {
	t.Helper()
	f := setupSelectedCourse(t)
	req := f.request()
	a, err := discoveryStageConfig(req.Config, false)
	if err != nil {
		t.Fatal(err)
	}
	b, err := discoveryStageConfig(req.Config, true)
	if err != nil {
		t.Fatal(err)
	}
	s := *req.Selection
	s.StateDir = ""
	r := DiscoveryReceipt{ID: f.preview.ID, InputDigest: f.preview.Digest, Phase: "proposal_started", Selection: &s, SelectionConfirm: f.preview.ConfirmDigest,
		Native: &discoveryNativeReceipt{ReviewDigest: "sha256:" + strings.Repeat("a", 64), PlanReviewDigest: "sha256:" + strings.Repeat("b", 64),
			Planner: nativeStageProofFixture(a, true), Reviewer: nativeStageProofFixture(b, true)}}
	return req.StateDir, r
}

func TestNativeDiscoveryReceiptClaimCrashAndReplay(t *testing.T) {
	if os.Getenv("YIFOLD_DISCOVERY_RECEIPT_CHILD") == "1" {
		state := os.Getenv("YIFOLD_DISCOVERY_RECEIPT_FIXTURE")
		var r DiscoveryReceipt
		if json.Unmarshal([]byte(os.Getenv("YIFOLD_DISCOVERY_RECEIPT_JSON")), &r) != nil {
			os.Exit(92)
		}
		_ = withAssistantState(state, r.ID+".json", true, func(root *os.Root) error {
			if saveNativeDiscoveryClaim(root, r.ID+".json", r) != nil {
				os.Exit(93)
			}
			// 真正退出，故意不运行 defer：只领取，尚未模型装配。
			os.Exit(77)
			return nil
		})
		os.Exit(94)
	}
	state, r := makeNativeClaimFixture(t)
	raw, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	child := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeDiscoveryReceiptClaimCrashAndReplay$")
	child.Env = append(os.Environ(), "YIFOLD_DISCOVERY_RECEIPT_CHILD=1", "YIFOLD_DISCOVERY_RECEIPT_FIXTURE="+state, "YIFOLD_DISCOVERY_RECEIPT_JSON="+string(raw))
	out, err := child.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 77 || ctx.Err() != nil {
		t.Fatal("child did not exit after claim", err, string(out))
	}
	before := followupStateSnapshot(t, state)
	report, err := (Service{}).DiscoveryHistory(t.Context(), state, r.ID)
	if err != nil || report.Phase != "proposal_started" || report.Digest != "" || report.Planner != (DiscoveryRun{}) || !reflect.DeepEqual(report.Native, r.Native) {
		t.Fatal(report, err)
	}
	err = withAssistantState(state, r.ID+".json", true, func(root *os.Root) error {
		if e := saveNativeDiscoveryClaim(root, r.ID+".json", r); e == nil {
			t.Fatal("duplicate claim after process crash")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, followupStateSnapshot(t, state)) {
		t.Fatal("cold read or rejected claim changed state")
	}
}

func TestNativeDiscoveryReceiptMonotone(t *testing.T) {
	state, r := makeNativeClaimFixture(t)
	name := r.ID + ".json"
	err := withAssistantState(state, name, true, func(root *os.Root) error {
		if saveNativeDiscoveryCheckpoint(root, name, r) == nil {
			t.Fatal("created receipt via update")
		}
		if e := saveNativeDiscoveryClaim(root, name, r); e != nil {
			return e
		}
		before, e := readAssistantProbeBytes(root, name)
		if e != nil {
			return e
		}
		for _, mutate := range []func(*DiscoveryReceipt){
			func(q *DiscoveryReceipt) { q.Native = nil },
			func(q *DiscoveryReceipt) {
				n := *q.Native
				n.ReviewDigest = q.InputDigest
				q.Native = &n
			},
			func(q *DiscoveryReceipt) {
				n := *q.Native
				n.PlanReviewDigest = "sha256:" + strings.Repeat("c", 64)
				q.Native = &n
			},
			func(q *DiscoveryReceipt) { q.Phase = "challenge_started" },
			func(q *DiscoveryReceipt) { q.Phase = "awaiting_choice" },
			func(q *DiscoveryReceipt) { q.SelectionConfirm = "sha256:" + strings.Repeat("d", 64) },
		} {
			bad := r
			mutate(&bad)
			if saveNativeDiscoveryCheckpoint(root, name, bad) == nil {
				t.Fatal("mutated claim accepted", bad.Phase)
			}
			after, e := readAssistantProbeBytes(root, name)
			if e != nil || string(before) != string(after) {
				t.Fatal("rejected mutation changed receipt", e)
			}
		}
		stop := r
		stop.Phase = "proposal_stopped"
		if e := saveNativeDiscoveryCheckpoint(root, name, stop); e != nil {
			return e
		}
		if saveNativeDiscoveryCheckpoint(root, name, r) == nil {
			t.Fatal("restart accepted")
		}
		cold, _, e := readAssistantProbeRecord[DiscoveryReceipt](root, name)
		if e != nil || !reflect.DeepEqual(cold, stop) {
			t.Fatal(cold, e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type nativeDiscoveryReceiptFixtureProvider struct{ usage bool }

func (p nativeDiscoveryReceiptFixtureProvider) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	if e := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: "isolated fixture response"}); e != nil {
		return e
	}
	if p.usage {
		return emitTestCompletion(emit)
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

func TestNativeDiscoveryStageJournalKnownUsage(t *testing.T) {
	for _, known := range []bool{false, true} {
		name := "missing"
		if known {
			name = "known"
		}
		t.Run(name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			t.Setenv("USERPROFILE", t.TempDir())
			state := t.TempDir()
			cfg, err := discoveryStageConfig(withTestProvider(config.Defaults()), false)
			if err != nil {
				t.Fatal(err)
			}
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				return nativeDiscoveryReceiptFixtureProvider{usage: known}, nil
			}}
			res, err := svc.AskAssistant(t.Context(), AssistantScope{StateDir: state, Config: cfg}, AssistantMessage{Text: "synthetic fixture"})
			if !known {
				// Current admitted App capability requires usage and may reject
				// at Core before a completed record exists.
				if err == nil {
					t.Fatal("Core accepted missing streaming usage")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			ref := DiscoveryRun{Session: res.SessionID, ID: res.ID, Config: cfg.Fingerprint()}
			proof := nativeStageProofFixture(cfg, true)
			err = svc.verifyNativeDiscoveryStage(t.Context(), state, ref, proof, true)
			if err != nil {
				t.Fatal("strict actual Journal usage", err)
			}
			// Exercise the additional read-side estimate guard independent
			// from Core's current strict adapter requirement. Mutate only the
			// in-memory copy of actual events, never the real isolated Journal.
			root, err := assistantRoot(state)
			if err != nil {
				t.Fatal(err)
			}
			dir, hash, err := assistantStorage(root, ref.Session)
			if err != nil {
				t.Fatal(err)
			}
			journal, err := openReadOnlyJournalContext(t.Context(), dir, hash)
			if err != nil {
				t.Fatal(err)
			}
			events, err := journal.Load(t.Context(), ref.ID)
			closeErr := journal.Close()
			if err != nil || closeErr != nil {
				t.Fatal(err, closeErr)
			}
			for _, field := range []string{"usage_estimated", "usage"} {
				copyEvents := append([]domain.Event(nil), events...)
				for i := range copyEvents {
					if copyEvents[i].Type != domain.EventModelResponseFinished {
						continue
					}
					var payload map[string]json.RawMessage
					if json.Unmarshal(copyEvents[i].Payload, &payload) != nil {
						t.Fatal("fixture decode")
					}
					if field == "usage_estimated" {
						payload[field] = json.RawMessage("true")
					} else {
						delete(payload, field)
					}
					copyEvents[i].Payload, err = json.Marshal(payload)
					if err != nil {
						t.Fatal(err)
					}
				}
				if _, err = nativeDiscoveryJournalEvidence(copyEvents, proof); err == nil {
					t.Fatal("unverified usage accepted", field)
				}
			}
			if (Service{}).verifyNativeDiscoveryStage(t.Context(), state, ref, proof, true) == nil {
				t.Fatal("production accepted synthetic receipt")
			}
			proof.Synthetic = false
			if svc.verifyNativeDiscoveryStage(t.Context(), state, ref, proof, true) == nil {
				t.Fatal("physical receipt synthesized from Journal")
			}
			proof.Synthetic = true
			proof.Model = "wrong-model"
			if svc.verifyNativeDiscoveryStage(t.Context(), state, ref, proof, true) == nil {
				t.Fatal("wrong model accepted")
			}
		})
	}
}

func TestNativeDiscoveryStagePhysicalEvidence(t *testing.T) {
	var count atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		count.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(assistantProbeSyntheticFrames(config.ProtocolOpenAIChatCompletions, 2, "")))
	}))
	defer server.Close()
	base := assistantProbeLoopbackConfig(t, server.URL, config.ProtocolOpenAIChatCompletions)
	base.Provider.Admission = config.ProviderAdmissionOptional
	cfg, err := discoveryStageConfig(base, false)
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	svc := Service{}
	res, err := svc.AskAssistant(t.Context(), AssistantScope{StateDir: state, Config: cfg}, AssistantMessage{Text: "isolated loopback only"})
	if err != nil {
		t.Fatal(err)
	}
	ref := DiscoveryRun{Session: res.SessionID, ID: res.ID, Config: cfg.Fingerprint()}
	p := nativeStageProofFixture(cfg, false)
	if err = svc.verifyNativeDiscoveryStage(t.Context(), state, ref, p, false); err != nil || count.Load() != 1 {
		t.Fatal("actual physical proof", err, count.Load())
	}
	root, err := assistantRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	dir, _, err := assistantStorage(root, ref.Session)
	if err != nil {
		t.Fatal(err)
	}
	wire := filepath.Join(dir, modelSendsDir)
	files, err := filepath.Glob(filepath.Join(wire, "*.http.json"))
	if err != nil || len(files) != 1 {
		t.Fatal(files, err)
	}
	orig, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	var observation modelHTTPObservation
	if json.Unmarshal(orig, &observation) != nil {
		t.Fatal("bad fixture")
	}
	observation.Status = 500
	wrong, err := json.Marshal(observation)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(files[0], wrong, 0600); err != nil {
		t.Fatal(err)
	}
	if svc.verifyNativeDiscoveryStage(t.Context(), state, ref, p, false) == nil {
		t.Fatal("non-2xx accepted")
	}
	if err = os.Remove(files[0]); err != nil {
		t.Fatal(err)
	}
	if svc.verifyNativeDiscoveryStage(t.Context(), state, ref, p, false) == nil {
		t.Fatal("missing observation accepted")
	}
	if err = os.WriteFile(files[0], orig, 0600); err != nil {
		t.Fatal(err)
	}
	p.OutputCap--
	if svc.verifyNativeDiscoveryStage(t.Context(), state, ref, p, false) == nil {
		t.Fatal("wrong effective cap accepted")
	}
	p.OutputCap++
	if err = svc.verifyNativeDiscoveryStage(t.Context(), state, ref, p, false); err != nil || count.Load() != 1 {
		t.Fatal("restored cold proof", err, count.Load())
	}
}
