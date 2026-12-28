//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

type stageObservationProviderB102 struct {
	calls atomic.Int32
	args  json.RawMessage
}

func (p *stageObservationProviderB102) Stream(_ context.Context, _ ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	var call ports.ToolCall
	switch p.calls.Add(1) {
	case 1:
		call = ports.ToolCall{ID: "load-102", Name: "skill", Arguments: json.RawMessage(`{"name":"fixture-stage-observe"}`)}
	case 2:
		call = ports.ToolCall{ID: "stage-102", Name: "apply_patch", Arguments: p.args}
	default:
		return errors.New("unexpected fixture model dispatch")
	}
	if e := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &call}); e != nil {
		return e
	}
	if e := emit(ports.ModelEvent{Kind: ports.UsageEvent, Usage: &ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}}); e != nil {
		return e
	}
	return emit(ports.ModelEvent{Kind: ports.Done, StopReason: "stop"})
}

// The test observer interrupts after the actual durable original start event,
// before tool publication. This case does not claim physical publication. The
// separate App acknowledgement-loss fixture physically publishes a target.
func TestSkillStagePublicationColdActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	home, ws, state, external := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("YIFOLD_HOME", filepath.Join(home, ".yifold"))
	const name = "fixture-stage-observe"
	const rel = "scripts/filter.awk"
	const target = "skill-material/" + name + "/" + rel
	main := []byte("---\nname: " + name + "\ndescription: Fixture local stage observation\n---\nUse the isolated fixture only.\n")
	body := []byte("{ print $0 }\n")
	pkg := filepath.Join(external, name)
	src := filepath.Join(pkg, rel)
	dst := filepath.Join(ws, target)
	for _, d := range []string{filepath.Dir(src), filepath.Dir(dst)} {
		if e := os.MkdirAll(d, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for p, b := range map[string][]byte{filepath.Join(pkg, "SKILL.md"): main, src: body} {
		if e := os.WriteFile(p, b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	q := contract.SkillResourceStageSelector{Name: name, SourceDigest: goalMemorySHA(pkg), SkillSHA256: goalMemorySHA(string(main)), Path: rel, SHA256: goalMemorySHA(string(body)), Bytes: int64(len(body))}
	provider := &stageObservationProviderB102{args: encode(map[string]any{"path": target, "mode": contract.SkillResourceStageMode, "expected_sha256": "absent", "skill_resource": q})}
	var hits atomic.Int32
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer endpoint.Close()
	cp := filepath.Join(home, "stage.yaml")
	text := baseSignalConfig(endpoint.URL) + "\npolicy:\n  write: allow\n  exec: ask\nskills:\n  enabled: true\n  materialize_resources: true\n  extra_dirs: [" + fmt.Sprintf("%q", external) + "]\n"
	if e := os.WriteFile(cp, []byte(text), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(cp, config.Overrides{})
	if e != nil {
		t.Fatal(e)
	}
	s := app.Service{NewProvider: func(config.Config) (ports.Provider, error) { return provider, nil }}
	ctx := t.Context()
	run, e := s.Run(ctx, app.RunOptions{Task: "Load exact isolated fixture.", Workspace: ws, StateDir: state, Config: cfg})
	var wait *ports.WaitingApprovalError
	if !errors.As(e, &wait) || run.ID == "" || provider.calls.Load() != 2 {
		t.Fatal("actual original Ask absent", e)
	}
	interruption := errors.New("fixture interrupted after durable original start")
	func() {
		defer func() {
			if recover() != interruption {
				t.Fatal("actual original start not interrupted")
			}
		}()
		_, _ = s.Resume(ctx, app.ResumeOptions{RunID: run.ID, Workspace: ws, StateDir: state, Config: cfg, Approval: ports.Approval{Fingerprint: wait.Fingerprint, Approve: true}, OnEvent: func(ev domain.Event) {
			if ev.Type == domain.EventOperationStarted && ev.OperationID != nil && *ev.OperationID == wait.OperationID {
				panic(interruption)
			}
		}})
	}()
	cold := func() app.InspectResult {
		t.Helper()
		v, e := s.Inspect(ctx, ws, state, cfg, run.ID, true)
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	original := cold()
	p := original.Projection.PendingOperation
	if p == nil || p.ID != wait.OperationID || p.StartedEventHash == "" {
		t.Fatal("original pending missing")
	}
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		t.Fatal("fixture unexpectedly published")
	}
	f := subcommandCLIEnvB97{t, binary, home, ws}
	scope := []string{"--workspace", ws, "--state-dir", state, "--config", cp, "--json"}
	inspect := func(op, hash string) []string {
		return append(append([]string{"inspect", "--skill-stage-publication"}, scope...), "--operation-id", op, "--started-event-hash", hash, string(run.ID))
	}
	check := func(want string) {
		t.Helper()
		raw := f.require(cli.ExitOK, false, inspect(string(p.ID), p.StartedEventHash)...)
		var v app.SkillStagePublicationObservation
		if json.Unmarshal(raw, &v) != nil || v.RunID != run.ID || v.OperationID != p.ID || v.StartedEventHash != p.StartedEventHash || v.JournalHeadHash != original.Events[len(original.Events)-1].EventHash || v.Observation != want || v.PublicationAttribution != "unconfirmed" || !v.OriginalPending || bytes.Contains(raw, body) || strings.Contains(string(raw), external) {
			t.Fatal("wrong actual CLI cold evidence")
		}
		if !reflect.DeepEqual(cold().Events, original.Events) || provider.calls.Load() != 2 || hits.Load() != 0 {
			t.Fatal("cold observation caused side effect")
		}
	}
	check("absent")
	f.require(cli.ExitFailed, false, inspect(string(domain.NewOperationID()), p.StartedEventHash)...)
	f.require(cli.ExitFailed, false, inspect(string(p.ID), original.Events[0].EventHash)...)
	f.require(cli.ExitUsage, false, append(inspect(string(p.ID), p.StartedEventHash), "--events")...)
	if e := os.WriteFile(dst, body, 0600); e != nil {
		t.Fatal(e)
	}
	check("matching_bytes") // separately created same bytes, no attribution
	if e := os.Remove(dst); e != nil {
		t.Fatal(e)
	}
	// The original fixture was interrupted before publication. Record that
	// explicit human fact only, not a false applied-success conclusion.
	args := append(append([]string{"resume"}, scope...), string(run.ID), "--resolve", string(p.ID)+"=not_applied", "--note", "fixture interrupted before publication", "--evidence", "verified local fixture")
	f.require(cli.ExitOK, false, args...)
	after := cold()
	if len(after.Events) != len(original.Events)+3 || !reflect.DeepEqual(after.Events[:len(original.Events)], original.Events) || after.Projection.PendingOperation != nil || after.Projection.CurrentTurn != nil || after.Projection.State != domain.RunRunning || hits.Load() != 0 || provider.calls.Load() != 2 {
		t.Fatal("record-only CLI did not preserve original")
	}
	if _, e := os.Lstat(dst); !os.IsNotExist(e) {
		t.Fatal("record-only re-published")
	}
	f.require(cli.ExitFailed, false, inspect(string(p.ID), p.StartedEventHash)...)
	t.Log("actual original pending stage + no-key cold CLI absent/matching (independent same bytes, attribution unknown), wrong scope rejects, explicit record-only not_applied commits three same original events; zero physical HTTP, zero new model substitutes or publication")
}
