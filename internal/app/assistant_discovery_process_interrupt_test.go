// 真正的测试子进程与本机回环 HTTP。未出现返回事实时保留原领取，不重派。
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

type nativeDiscoveryInterruptFixture struct {
	State, Study, Mode string
	Base               config.Config
	Request            SelectedDiscoveryRunRequest
}

func TestNativeDiscoveryProcessInterrupt(t *testing.T) {
	if raw := os.Getenv("YIFOLD_DISCOVERY_PROCESS_FIXTURE"); raw != "" {
		var f nativeDiscoveryInterruptFixture
		if json.Unmarshal([]byte(raw), &f) != nil {
			os.Exit(90)
		}
		svc := Service{}
		loader := func() (*config.Config, string) {
			if f.Mode == "first_settled_before_second" {
				// Test-only callback; production uses loadNativeDiscoveryConfig.
				// This runs at the existing exact-plan recheck before second assembly.
				_ = withAssistantState(f.State, f.Study+".json", false, func(root *os.Root) error {
					r, err := loadCheckpoint[DiscoveryReceipt](root, f.Study+".json")
					if errors.Is(err, os.ErrNotExist) {
						return nil
					}
					if err != nil {
						os.Exit(91)
					}
					if r.Phase == "challenge_started" {
						if r.Native == nil || r.Reviewer != (DiscoveryRun{}) ||
							svc.verifyNativeDiscoveryStage(context.Background(), f.State, r.Planner, r.Native.Planner, false) != nil {
							os.Exit(92)
						}
						// 已核实际首腿 Journal 与 HTTP 证明，然后不运行任何 defer 地退出。
						os.Exit(78)
					}
					return nil
				})
			}
			return &f.Base, "configured"
		}
		_, err := svc.confirmSelectedDiscovery(t.Context(), f.State, f.Request, loader)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(93)
		}
		os.Exit(94)
	}
	for _, mode := range []string{"first_post_before_response", "first_settled_before_second"} {
		t.Run(mode, func(t *testing.T) {
			fixture := setupSelectedCourse(t)
			var calls atomic.Int32
			reached := make(chan struct{}, 1)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				leg := calls.Add(1)
				body, e := io.ReadAll(r.Body)
				if e != nil || len(body) == 0 || leg != 1 {
					t.Error("unexpected physical request", leg, e)
					w.WriteHeader(500)
					return
				}
				select {
				case reached <- struct{}{}:
				default:
				}
				if mode == "first_post_before_response" {
					// No status, headers or body are emitted before the real child kill.
					select {
					case <-release:
					case <-r.Context().Done():
					}
					return
				}
				answer, _ := json.Marshal(fixture.model.responses[0])
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprintf(w, `data: {"choices":[{"delta":{"content":%s},"finish_reason":"stop"}],"usage":{"prompt_tokens":120,"completion_tokens":70,"total_tokens":190}}`+"\n\ndata: [DONE]\n\n", answer)
			}))
			defer server.Close()
			defer close(release)
			base := assistantProbeLoopbackConfig(t, server.URL, config.ProtocolOpenAIChatCompletions)
			base.Provider.Admission = config.ProviderAdmissionOptional
			q := nativeRequestForFixture(t, &fixture, base)
			state, study := fixture.scope.StateDir, fixture.preview.ID
			raw, e := json.Marshal(nativeDiscoveryInterruptFixture{State: state, Study: study, Mode: mode, Base: base, Request: q})
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNativeDiscoveryProcessInterrupt$")
			cmd.Env = append(os.Environ(), "YIFOLD_DISCOVERY_PROCESS_FIXTURE="+string(raw))
			// Collect diagnostics without leaving child processes or goroutines.
			outCh := make(chan struct {
				out []byte
				err error
			}, 1)
			if mode == "first_post_before_response" {
				var out syncBufferForDiscovery
				cmd.Stdout = &out
				cmd.Stderr = &out
				if e = cmd.Start(); e != nil {
					t.Fatal(e)
				}
				go func() {
					err := cmd.Wait()
					outCh <- struct {
						out []byte
						err error
					}{out.Bytes(), err}
				}()
				select {
				case <-reached:
					if e = cmd.Process.Kill(); e != nil {
						t.Fatal("kill", e)
					}
				case result := <-outCh:
					t.Fatalf("child exited before first POST: %v %s", result.err, result.out)
				case <-ctx.Done():
					<-outCh
					t.Fatal("first POST latch timeout")
				}
				result := <-outCh
				var exit *exec.ExitError
				if !errors.As(result.err, &exit) || exit.ExitCode() == 0 || ctx.Err() != nil {
					t.Fatalf("unexpected process result %v %s", result.err, result.out)
				}
			} else {
				out, e := cmd.CombinedOutput()
				var exit *exec.ExitError
				if !errors.As(e, &exit) || exit.ExitCode() != 78 || ctx.Err() != nil {
					t.Fatalf("did not exit after verified first leg: %v %s", e, out)
				}
			}
			if calls.Load() != 1 {
				t.Fatal("physical calls", calls.Load())
			}
			svc := Service{}
			cold, e := svc.ReadNativeDiscoveryStatus(t.Context(), state, study)
			phase := "proposal_started"
			if mode == "first_settled_before_second" {
				phase = "challenge_started"
			}
			if e != nil || cold.State != "unconfirmed" || cold.Phase != phase || cold.ReportDigest != "" ||
				cold.PlanReviewDigest != q.PlanReviewDigest {
				t.Fatal(cold, e)
			}
			known := 0
			if mode == "first_settled_before_second" {
				known = 1
			}
			assertNativeResourceUsage(t, cold.Resources, known, 120, 70)
			history, e := svc.DiscoveryHistory(t.Context(), state, study)
			if e != nil || history.Reviewer != (DiscoveryRun{}) || history.Digest != "" {
				t.Fatal(history, e)
			}
			sessions, e := svc.ListAssistantSessions(t.Context(), state)
			if e != nil || len(sessions) != 1 || sessions[0].Turns != 1 {
				t.Fatal(sessions, e)
			}
			root, e := assistantRoot(state)
			if e != nil {
				t.Fatal(e)
			}
			dir, hash, e := assistantStorage(root, sessions[0].ID)
			if e != nil {
				t.Fatal(e)
			}
			journal, e := openReadOnlyJournalContext(t.Context(), dir, hash)
			if e != nil {
				t.Fatal(e)
			}
			ids, e := journal.RunIDs(t.Context())
			if e != nil || len(ids) != 1 {
				journal.Close()
				t.Fatal(ids, e)
			}
			events, e := journal.Load(t.Context(), ids[0])
			closeErr := journal.Close()
			if e != nil || closeErr != nil {
				t.Fatal(e, closeErr)
			}
			starts, finishes := 0, 0
			for _, v := range events {
				if v.Type == domain.EventModelRequestStarted {
					starts++
				}
				if v.Type == domain.EventModelResponseFinished {
					finishes++
				}
			}
			intents, e := filepath.Glob(filepath.Join(dir, modelSendsDir, "*.intent.json"))
			if e != nil || len(intents) != 1 {
				t.Fatal(intents, e)
			}
			observations, e := filepath.Glob(filepath.Join(dir, modelSendsDir, "*.http.json"))
			if e != nil {
				t.Fatal(e)
			}
			if starts != 1 {
				t.Fatal("actual Journal start count", starts)
			}
			if mode == "first_post_before_response" {
				if finishes != 0 || len(observations) != 0 || history.Planner != (DiscoveryRun{}) {
					t.Fatal("fabricated settlement after kill", finishes, observations, history.Planner)
				}
			} else {
				if finishes != 1 || len(observations) != 1 || history.Native == nil ||
					svc.verifyNativeDiscoveryStage(t.Context(), state, history.Planner, history.Native.Planner, false) != nil {
					t.Fatal("missing verified first settlement")
				}
			}
			before := followupStateSnapshot(t, state)
			if _, e = svc.confirmSelectedDiscovery(t.Context(), state, q, func() (*config.Config, string) { return &base, "configured" }); e == nil {
				t.Fatal("reclaimed original study")
			}
			after, e := svc.ReadNativeDiscoveryStatus(t.Context(), state, study)
			if e != nil || after.State != cold.State || after.Phase != cold.Phase || !reflect.DeepEqual(after.Resources, cold.Resources) || !reflect.DeepEqual(before, followupStateSnapshot(t, state)) || calls.Load() != 1 {
				t.Fatal(after, e)
			}
		})
	}
}

// The test process has stdout/stderr writers concurrently; avoid racing a
// shared bytes.Buffer while preserving a bounded fixture diagnostic.
type syncBufferForDiscovery struct {
	mu   sync.Mutex
	data []byte
}

func (b *syncBufferForDiscovery) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.data) < 4096 {
		b.data = append(b.data, p[:min(len(p), 4096-len(b.data))]...)
	}
	return len(p), nil
}
func (b *syncBufferForDiscovery) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]byte(nil), b.data...)
}
