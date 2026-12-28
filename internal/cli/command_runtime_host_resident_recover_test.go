package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestResidentRecoveryCLIRequiresExactOriginalScopeAndConfig(t *testing.T) {
	workspace, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	state, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	const id = "0123456789abcdef0123456789abcdef"
	var stdout, stderr bytes.Buffer
	calls := 0
	command := Command{Stdout: &stdout, Stderr: &stderr, Service: app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		calls++
		return nil, errors.New("must not create a provider")
	}}}
	args := []string{"recover", id, "--workspace", workspace, "--state-dir", state}
	if code := command.runtimeHostService(t.Context(), args); code != ExitUsage || calls != 0 || stdout.Len() != 0 {
		t.Fatal(code, calls, stdout.String())
	}
	stderr.Reset()
	if code := command.runtimeHostService(t.Context(), append(append([]string{}, args...), "--config", filepath.Join(state, "unavailable.yaml"), "--json")); code != ExitUsage || calls != 0 || stdout.Len() != 0 {
		t.Fatal(code, calls, stdout.String(), stderr.String())
	}
	// Explicit terminal-to-Program mode cannot skip the same scope/config guard.
	stderr.Reset()
	terminal := append(append([]string{}, args...), "--through-program")
	if code := command.runtimeHostService(t.Context(), terminal); code != ExitUsage || calls != 0 || stdout.Len() != 0 {
		t.Fatal(code, calls, stdout.String(), stderr.String())
	}
	stderr.Reset()
	if code := command.runtimeHostService(t.Context(), append(append([]string{}, terminal...), "--config", filepath.Join(state, "unavailable.yaml"), "--json")); code != ExitUsage || calls != 0 || stdout.Len() != 0 {
		t.Fatal(code, calls, stdout.String(), stderr.String())
	}
	if fs, e := os.ReadDir(state); e != nil || len(fs) != 0 {
		t.Fatal(fs, e)
	}
}
