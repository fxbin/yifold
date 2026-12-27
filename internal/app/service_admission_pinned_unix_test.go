//go:build unix

package app

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/runtime/provider"
)

func TestAdmissionGatePinnedFIFO(t *testing.T) {
	state, workspace := t.TempDir(), t.TempDir()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.Admission = config.ProviderAdmissionRequired
	hash, e := WorkspaceHash(workspace, cfg)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = provider.OpenDecisionStore(state, hash); e != nil {
		t.Fatal(e)
	}
	file := filepath.Join(state, "workspaces", safeWorkspaceDir(hash), "provider", "admission", strings.Repeat("a", 64)+".json")
	if e = syscall.Mkfifo(file, 0600); e != nil {
		t.Fatal(e)
	}
	done := make(chan error, 1)
	go func() { done <- enforceAdmissionGate(state, hash, cfg) }()
	select {
	case e := <-done:
		if e == nil {
			t.Fatal("required gate accepted FIFO")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("required admission blocked on FIFO")
	}
	cfg.Provider.Admission = config.ProviderAdmissionOptional
	done = make(chan error, 1)
	go func() { done <- enforceAdmissionGate(state, hash, cfg) }()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal("optional gate changed semantics", e)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("optional admission blocked on FIFO")
	}
}
