//go:build darwin || linux

package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/fxbin/yifold/internal/app"
)

func TestRuntimeHostServiceWaitPhysicalCloseReceipt(t *testing.T) {
	for _, kind := range []string{"hardlink", "symlink", "ordinary", "deadline", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			physical := func() string {
				t.Helper()
				p, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				return p
			}
			workspace, state := physical(), physical()
			const id = "0123456789abcdef0123456789abcdef"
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
			path := filepath.Join(host.Name(), app.RuntimeHostClosedMarker)
			switch kind {
			case "ordinary":
				err = app.WriteRuntimeHostMarker(host, app.RuntimeHostClosedMarker)
			case "hardlink", "symlink":
				other := filepath.Join(physical(), "synthetic-empty")
				if err = os.WriteFile(other, nil, 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "hardlink" {
					err = os.Link(other, path)
				} else {
					err = os.Symlink(other, path)
				}
			}
			if err != nil {
				t.Fatal(err)
			}
			before, beforeErr := host.Lstat(app.RuntimeHostClosedMarker)
			var out, stderr bytes.Buffer
			command := Command{Stdout: &out, Stderr: &stderr}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if kind == "cancel" {
				cancel()
			}
			timeout := "3s"
			if kind == "deadline" {
				timeout = "20ms"
			}
			code := command.runtimeHostServiceWait(ctx, []string{id, "--workspace", workspace, "--state-dir", state, "--timeout", timeout, "--json"})
			after, afterErr := host.Lstat(app.RuntimeHostClosedMarker)
			if kind == "deadline" || kind == "cancel" {
				if !os.IsNotExist(beforeErr) || !os.IsNotExist(afterErr) {
					t.Fatal(beforeErr, afterErr)
				}
			} else if beforeErr != nil || afterErr != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() ||
				before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("wait changed marker", beforeErr, afterErr)
			}
			var view hostCloseWaitResult
			if kind == "ordinary" || kind == "deadline" || kind == "hardlink" && code == ExitOK {
				if err := json.Unmarshal(out.Bytes(), &view); err != nil || view.HostID != id {
					t.Fatal(out.String(), err)
				}
			}
			switch kind {
			case "ordinary":
				if code != ExitOK || view.Observation != "close_receipt_observed" {
					t.Fatal(code, view)
				}
			case "deadline":
				if code != ExitFailed || view.Observation != "deadline_without_confirmation" {
					t.Fatal(code, view)
				}
			case "cancel":
				if code != ExitCancelled || out.Len() != 0 {
					t.Fatal(code, out.String())
				}
			default:
				if kind == "hardlink" && code == ExitOK && view.Observation == "close_receipt_observed" {
					t.Fatal("OLD_RUNTIME_CLOSE_ALIAS_GAP_CONFIRMED")
				}
				if code != ExitFailed || out.Len() != 0 {
					t.Fatal(code, out.String(), stderr.String())
				}
			}
		})
	}
}
