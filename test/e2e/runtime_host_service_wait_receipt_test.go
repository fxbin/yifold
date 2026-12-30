//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

const b419CloseFixtureHost = "0123456789abcdef0123456789abcdef"
const b419CloseFixtureMarker = "b419-close-receipt-test-only\n"

// TestB419CloseMarkerFixtureChild is only a synthetic receipt publisher.
// It does not start a runtime host, Task, Run, provider, or command.
func TestB419CloseMarkerFixtureChild(t *testing.T) {
	if os.Getenv("YIFOLD_B419_CLOSE_FIXTURE") != "1" {
		return
	}
	home, err := os.UserHomeDir()
	wd, we := os.Getwd()
	physical, pe := filepath.EvalSymlinks(home)
	if err != nil || we != nil || pe != nil || !filepath.IsAbs(home) || wd != home || physical != home {
		t.Fatal("isolated fixture home required")
	}
	marker := filepath.Join(home, "b419-fixture.marker")
	info, err := os.Lstat(marker)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() != int64(len(b419CloseFixtureMarker)) {
		t.Fatal("isolated fixture marker required")
	}
	raw, err := os.ReadFile(marker)
	if err != nil || string(raw) != b419CloseFixtureMarker {
		t.Fatal("isolated fixture marker required")
	}
	scope, err := app.ResolveRuntimeHostControlScope(filepath.Join(home, "workspace"), filepath.Join(home, "state"))
	if err != nil {
		t.Fatal(err)
	}
	base, err := scope.OpenRuntimeHostControlBase(false)
	if err != nil {
		t.Fatal(err)
	}
	defer base.Close()
	host, _, err := app.OpenRuntimeHostPrivateDirectory(base, b419CloseFixtureHost)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if _, err := fmt.Fprintln(os.Stdout, "ready"); err != nil {
		t.Fatal(err)
	}
	type release struct {
		raw []byte
		err error
	}
	released := make(chan release, 1)
	go func() {
		raw, err := io.ReadAll(io.LimitReader(os.Stdin, 9))
		released <- release{raw, err}
	}()
	select {
	case r := <-released:
		if r.err != nil {
			t.Fatal(r.err)
		}
		if len(r.raw) == 0 {
			return // normal fixture cleanup closes the input without publishing
		}
		if string(r.raw) != "publish\n" {
			t.Fatal("unexpected fixture release")
		}
	case <-time.After(20 * time.Second):
		t.Fatal("fixture release deadline")
	}
	if err = app.WriteRuntimeHostMarker(host, app.RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	if _, err = fmt.Fprintln(os.Stdout, "published"); err != nil {
		t.Fatal(err)
	}
}

func TestB419RuntimeCloseObservationActualHelper(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	workspace, state := filepath.Join(home, "workspace"), filepath.Join(home, "state")
	for _, dir := range []string{workspace, state, filepath.Join(home, "tmp")} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.WriteFile(filepath.Join(home, "b419-fixture.marker"), []byte(b419CloseFixtureMarker), 0600); err != nil {
		t.Fatal(err)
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
	if err = base.Mkdir(b419CloseFixtureHost, 0700); err != nil {
		t.Fatal(err)
	}
	host, _, err := app.OpenRuntimeHostPrivateDirectory(base, b419CloseFixtureHost)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	statePaths := func() []string {
		t.Helper()
		var paths []string
		err := filepath.WalkDir(state, func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && entry.Name() != app.RuntimeHostClosedMarker {
				return errors.New("unexpected state file")
			}
			rel, err := filepath.Rel(state, path)
			if err != nil {
				return err
			}
			paths = append(paths, rel)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		sort.Strings(paths)
		return paths
	}
	before := statePaths()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	child := exec.Command(executable, "-test.run=^TestB419CloseMarkerFixtureChild$")
	child.Dir = home
	child.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + filepath.Join(home, "tmp"), "YIFOLD_B419_CLOSE_FIXTURE=1"}
	input, err := child.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := child.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var childErr bytes.Buffer
	child.Stderr = &childErr
	if err = child.Start(); err != nil {
		t.Fatal(err)
	}
	var closeOnce sync.Once
	closeInput := func() { closeOnce.Do(func() { _ = input.Close() }) }
	type readiness struct {
		line string
		err  error
	}
	ready := make(chan readiness, 1)
	done := make(chan struct{})
	var rest []byte
	var readErr, waitErr error
	go func() {
		reader := bufio.NewReader(output)
		line, err := reader.ReadString('\n')
		ready <- readiness{line, err}
		rest, readErr = io.ReadAll(reader)
		waitErr = child.Wait()
		close(done)
	}()
	t.Cleanup(func() {
		closeInput()
		select {
		case <-done:
		case <-time.After(25 * time.Second):
			t.Error("bounded fixture did not exit after input close")
		}
	})
	select {
	case r := <-ready:
		if r.err != nil || r.line != "ready\n" {
			t.Fatal("synthetic publisher not ready", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("synthetic publisher readiness deadline")
	}

	// An actual public CLI entry with synthetic empty state and a provider trap.
	// Context cancellation is directed only at the wait call, never the publisher.
	var providerCalls atomic.Int32
	service := app.Service{NewProvider: func(config.Config) (ports.Provider, error) {
		providerCalls.Add(1)
		return nil, errors.New("unexpected provider access")
	}}
	type result struct {
		HostID      string `json:"host_id"`
		Observation string `json:"observation"`
	}
	invoke := func(ctx context.Context, timeout string, wantCode int, wantObservation string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		command := cli.Command{Service: service, Stdout: &stdout, Stderr: &stderr}
		code := command.Run(ctx, []string{"runtime-host", "service", "wait", b419CloseFixtureHost, "--workspace", workspace, "--state-dir", state, "--timeout", timeout, "--json"})
		if code != wantCode {
			t.Fatal("unexpected wait exit", code, stdout.String(), stderr.String())
		}
		if wantObservation == "" {
			if stdout.Len() != 0 {
				t.Fatal("cancelled wait emitted a receipt", stdout.String())
			}
			return
		}
		var r result
		if err := json.Unmarshal(stdout.Bytes(), &r); err != nil || r.HostID != b419CloseFixtureHost || r.Observation != wantObservation {
			t.Fatal(stdout.String(), err)
		}
	}
	invoke(t.Context(), "40ms", cli.ExitFailed, "deadline_without_confirmation")
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	invoke(cancelled, "2s", cli.ExitCancelled, "")
	if !reflect.DeepEqual(before, statePaths()) {
		t.Fatal("wait created state files before publication")
	}
	if _, err = host.Lstat(app.RuntimeHostClosedMarker); !os.IsNotExist(err) {
		t.Fatal("close marker appeared before release", err)
	}
	select {
	case <-done:
		t.Fatal("publisher exited before release", waitErr)
	default:
	}

	if _, err = io.WriteString(input, "publish\n"); err != nil {
		t.Fatal(err)
	}
	closeInput()
	select {
	case <-done:
		if readErr != nil || waitErr != nil || !strings.HasPrefix(string(rest), "published\n") {
			t.Fatal("fixture publisher did not return normally", readErr, waitErr, childErr.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("fixture publisher did not publish after release")
	}
	observed, err := host.Lstat(app.RuntimeHostClosedMarker)
	if err != nil || !observed.Mode().IsRegular() || observed.Mode().Perm() != 0600 || observed.Size() != 0 {
		t.Fatal("synthetic marker missing", err)
	}
	afterPublication := statePaths()
	markerPath, err := filepath.Rel(state, filepath.Join(host.Name(), app.RuntimeHostClosedMarker))
	if err != nil {
		t.Fatal(err)
	}
	expectedPaths := append(append([]string(nil), before...), markerPath)
	sort.Strings(expectedPaths)
	if !reflect.DeepEqual(expectedPaths, afterPublication) {
		t.Fatal("publisher produced unexpected files")
	}
	invoke(t.Context(), "2s", cli.ExitOK, "close_receipt_observed")
	current, err := host.Lstat(app.RuntimeHostClosedMarker)
	if err != nil || !os.SameFile(observed, current) || observed.Mode() != current.Mode() ||
		observed.Size() != current.Size() || !observed.ModTime().Equal(current.ModTime()) ||
		!reflect.DeepEqual(afterPublication, statePaths()) || providerCalls.Load() != 0 {
		t.Fatal("wait mutated receipt or opened provider", err, providerCalls.Load())
	}
}
