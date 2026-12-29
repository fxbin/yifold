//go:build !darwin && !linux

package app

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestGoalDAGProgramUnsupportedNoResourcesB187(t *testing.T) {
	permit := &goalDAGProgramPermitV1{}
	cfg := config.Defaults()
	state := filepath.Join(t.TempDir(), "must-not-create")
	calls := 0
	s := Service{goalDAGProgramBoot: permit, NewProvider: func(config.Config) (ports.Provider, error) { calls++; return nil, errors.New("provider forbidden") }}
	if permit.beginRun(RunOptions{}, true) {
		t.Fatal("unsupported Program authorized")
	}
	if j, l, e := permit.openBootJournal(t.TempDir(), state, "", cfg); j != nil || l != nil || !errors.Is(e, ErrWorkflowRunControlled) {
		t.Fatal("unsupported Program opened resources", e)
	}
	if !errors.Is(permit.checkSession(t.Context(), nil, RunOptions{}), ErrWorkflowRunControlled) || !errors.Is(permit.beforeAsk(t.Context(), nil, domain.Event{}), ErrWorkflowRunControlled) {
		t.Fatal("unsupported native Program continued")
	}
	o, e := s.dispatchGoalDAGProgramV1(t.Context(), &goalDAGWorkerSettledV1{}, nil)
	if e == nil || o.AttemptRecorded || o.RunObserved || o.RunID != "" {
		t.Fatal("unsupported dispatch progressed", e)
	}
	if out, e := s.run(t.Context(), RunOptions{Workspace: t.TempDir(), StateDir: state, Config: cfg, goalDAGProgram: permit}, nil); !errors.Is(e, ErrWorkflowRunControlled) || out.ID != "" || calls != 0 {
		t.Fatal("generic entry bypassed unsupported owner", e)
	}
	if _, e = os.Stat(state); !os.IsNotExist(e) {
		t.Fatal("unsupported route created state", e)
	}
}
