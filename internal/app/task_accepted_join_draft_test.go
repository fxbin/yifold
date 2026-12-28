//go:build darwin || linux

package app

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func TestAcceptedJoinTaskV1InitialProgressAndIdentity(t *testing.T) {
	d := TaskDefinition{Goal: "Explicit implementation", Criteria: []contract.AcceptanceCriterion{{ID: "verify", Statement: "Fixed independent verification", Required: true, Checks: []string{"test"}}}}
	id := TaskID(domain.NewID("task"))
	summary := "Exact historical untrusted data"
	at := time.Now().UTC()
	v, e := acceptedJoinInitialTaskV1("workspace-hash", d, summary, at, id)
	if e != nil || v.ID != id || v.Revision != 1 || v.Progress.Summary != summary || len(v.Progress.Remaining) != 1 || v.Progress.Remaining[0] != d.Criteria[0].Statement || v.WorkflowBinding != nil || v.Completion != nil || v.CreatedAt != at {
		t.Fatal(v, e)
	}
	if _, e = acceptedJoinInitialTaskV1("workspace-hash", d, " "+summary, at, id); e == nil {
		t.Fatal("changed initial source data")
	}
	d.Criteria[0].Required = false
	if _, e = acceptedJoinInitialTaskV1("workspace-hash", d, summary, at, id); e == nil {
		t.Fatal("unstructured/unrequired checks accepted")
	}
	if _, e = (Service{}).PreviewAcceptedJoinTaskV1(nil, WorkflowScope{}, TaskScope{}, "launch", strings.Repeat("a", 64), d); e == nil {
		t.Fatal("nil context accepted")
	}
}
func TestAcceptedJoinTaskV1LiteralPrivateOperations(t *testing.T) {
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	workspace := filepath.Join(physical(), "LiteralWorkspace")
	state := filepath.Join(physical(), "LiteralState")
	for _, p := range []string{workspace, state} {
		if e := os.Mkdir(p, 0700); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []string{workspace, state} {
		literal, e := acceptedJoinLiteralDirectoryV1(p)
		if e != nil || literal == nil {
			t.Fatal(e)
		}
		alias := filepath.Join(filepath.Dir(p), strings.ToUpper(filepath.Base(p)))
		if other, e := os.Stat(alias); e == nil && os.SameFile(literal, other) {
			if _, e = acceptedJoinLiteralDirectoryV1(alias); e == nil {
				t.Fatal("case alias accepted")
			}
			t.Log("actual case-insensitive alias rejected")
		}
	}
	scope, e := resolveBuilderParallelScopeV1(WorkflowScope{Workspace: workspace, StateDir: state, Config: config.Defaults()})
	if e != nil {
		t.Fatal(e)
	}
	if a, e := openAcceptedJoinTaskStoreV1(scope, false); !errors.Is(e, os.ErrNotExist) || a != nil {
		t.Fatal("missing cold state", e)
	}
	if entries, e := os.ReadDir(state); e != nil || len(entries) != 0 {
		t.Fatal("read created state", e)
	}
	outside := physical()
	if e = os.Symlink(outside, filepath.Join(state, "workspaces")); e != nil {
		t.Fatal(e)
	}
	if a, e := openAcceptedJoinTaskStoreV1(scope, true); e == nil || a != nil {
		t.Fatal("redirected workspaces accepted")
	}
	if entries, e := os.ReadDir(outside); e != nil || len(entries) != 0 {
		t.Fatal("outside writes", e)
	}
	if e = os.Remove(filepath.Join(state, "workspaces")); e != nil {
		t.Fatal(e)
	}
	anchor, e := openAcceptedJoinTaskStoreV1(scope, true)
	if e != nil {
		t.Fatal(e)
	}
	defer anchor.close()
	lease, info, e := anchor.acquire()
	if e != nil || !anchor.fileCurrent("run.lock", info) {
		t.Fatal(e)
	}
	defer lease.Release()
	dbPath := filepath.Join(outside, "foreign.db")
	if e = os.WriteFile(dbPath, []byte("outside immutable marker"), 0600); e != nil {
		t.Fatal(e)
	}
	leafPath := filepath.Dir(workspaceLockPath(state, scope.hash))
	if e = os.Link(dbPath, filepath.Join(leafPath, "tasks.db")); e != nil {
		t.Fatal(e)
	}
	if _, e = anchor.privateFile("tasks.db", true); e == nil {
		t.Fatal("hardlinked Task DB accepted")
	}
	if body, e := os.ReadFile(dbPath); e != nil || string(body) != "outside immutable marker" {
		t.Fatal("outside bytes changed")
	}
}
