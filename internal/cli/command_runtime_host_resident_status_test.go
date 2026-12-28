package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestResidentStatusCLIReadsOriginalLaunchOnly(t *testing.T) {
	physical := func() string {
		t.Helper()
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	workspace, state := physical(), physical()
	var out, stderr bytes.Buffer
	command := Command{Stdout: &out, Stderr: &stderr}
	const id = "0123456789abcdef0123456789abcdef"
	args := []string{"resident-status", id, "--workspace", workspace, "--state-dir", state, "--json"}
	if runtime.GOOS != "darwin" {
		if code := command.runtimeHostService(t.Context(), args); code == ExitOK {
			t.Fatal("unsupported platform reported success")
		}
		if files, err := os.ReadDir(state); err != nil || len(files) != 0 {
			t.Fatal(files, err)
		}
		return
	}
	scope, err := app.ResolveRuntimeHostControlScope(workspace, state)
	if err != nil {
		t.Fatal(err)
	}
	base, err := scope.OpenRuntimeHostControlBase(true)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	if err = base.Mkdir(id, 0700); err != nil {
		t.Fatal(err)
	}
	host, _, err := app.OpenRuntimeHostPrivateDirectory(base, id)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	selection := app.RuntimeHostSelectedTask{Task: "task_1_demo", Revision: 2, Workflow: "wf_demo", DefinitionRevision: 1}
	if err = app.WriteRuntimeHostSelection(host, id, selection); err != nil {
		t.Fatal(err)
	}
	attempt := app.ResidentHostLaunchAttempt{Version: 1, HostID: id, Selection: selection, ScopeDigest: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-resident-scope-v1\x00"+workspace+"\x00"+state))), ConfigFingerprint: fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("synthetic"))), MaxModelRequests: 4}
	digest, err := app.WriteResidentHostLaunchAttempt(host, attempt)
	if err != nil {
		t.Fatal(err)
	}
	// Existing service status sees only original selection, never resident launch stage.
	if code := command.runtimeHostService(t.Context(), append([]string{"status"}, args[1:]...)); code != ExitOK || bytes.Contains(out.Bytes(), []byte("launch_recorded")) {
		t.Fatal(code, out.String(), stderr.String())
	}
	out.Reset()
	stderr.Reset()
	if code := command.runtimeHostService(t.Context(), args); code != ExitOK {
		t.Fatalf("resident-status unavailable on actual selected launch, exit=%d stderr=%q", code, stderr.String())
	}
	var view struct {
		HostID        string                       `json:"host_id"`
		Status        string                       `json:"status"`
		AttemptDigest string                       `json:"attempt_digest"`
		Selection     *app.RuntimeHostSelectedTask `json:"selection"`
	}
	if err = json.Unmarshal(out.Bytes(), &view); err != nil || view.HostID != id || view.Status != "launch_recorded" || view.AttemptDigest != digest || view.Selection == nil || *view.Selection != selection {
		t.Fatal(out.String(), err)
	}
	for _, extra := range [][]string{{"--config", ""}, {"--config", "/does/not/exist"}, {"--expect-slot", "1"}} {
		out.Reset()
		stderr.Reset()
		if code := command.runtimeHostService(t.Context(), append(append([]string{}, args...), extra...)); code != ExitUsage || out.Len() != 0 {
			t.Fatal("invalid flags accepted", extra, code, out.String())
		}
	}

}
