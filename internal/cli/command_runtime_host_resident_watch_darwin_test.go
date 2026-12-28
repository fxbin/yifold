//go:build darwin

package cli

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
)

// Child uses a test-only exact local marker and no model/config/user filesystem.
func TestB89ResidentWatchLocalChild(t *testing.T) {
	path := os.Getenv("YIFOLD_B89_LOCAL_WATCH_FIXTURE")
	if path == "" {
		t.Skip("isolated subprocess only")
	}
	if !filepath.IsAbs(path) || filepath.Base(path) != "release" {
		t.Fatal("wrong fixture")
	}
	if e := os.WriteFile(path+".ready", []byte("ready"), 0600); e != nil {
		t.Fatal(e)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, e := os.Lstat(path); e == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("actual child timed out")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestB89ResidentParentWatchTimeoutNeverSignalsOwnChild(t *testing.T) {
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	release := filepath.Join(root, "release")
	cmd := exec.Command(executable, "-test.run=^TestB89ResidentWatchLocalChild$")
	cmd.Env = []string{"HOME=" + root, "PATH=/usr/bin:/bin", "YIFOLD_B89_LOCAL_WATCH_FIXTURE=" + release}
	if e := cmd.Start(); e != nil {
		t.Fatal(e)
	}
	done := make(chan struct{})
	waitErr := make(chan error, 1)
	go func() { waitErr <- cmd.Wait(); close(done) }()
	t.Cleanup(func() {
		select {
		case <-done:
		default:
			_ = cmd.Process.Kill()
			<-done
		}
	})
	deadline := time.Now().Add(4 * time.Second)
	for {
		if _, e := os.Lstat(release + ".ready"); e == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("child not actually live")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var stdout, stderr bytes.Buffer
	command := Command{Stdout: &stdout, Stderr: &stderr}
	if code := command.watchResidentAfterACK(t.Context(), residentStartRequest{}, app.RuntimeHostControlScope{}, runtimeHostAttendPath{}, nil, 30*time.Millisecond, done); code != ExitReconcile {
		t.Fatal(code, stderr.String())
	}
	if !bytes.Contains(stderr.Bytes(), []byte("original child was not stopped")) {
		t.Fatal(stderr.String())
	}
	select {
	case <-done:
		t.Fatal("watch timeout killed child")
	default:
	}
	if e := os.WriteFile(release, []byte("release after parent timeout"), 0600); e != nil {
		t.Fatal(e)
	}
	<-done
	if e := <-waitErr; e != nil {
		t.Fatal("actual original child could not exit normally after watcher returned", e)
	}
}

func TestB89ResidentWatchExplicitFlagBounds(t *testing.T) {
	var validOut, validErr bytes.Buffer
	valid := Command{Stdout: &validOut, Stderr: &validErr}
	if code := valid.runtimeHostResidentStart(t.Context(), []string{"fixture", "--watch-recovery=1s"}); code != ExitUsage || validOut.Len() != 0 || bytes.Contains(validErr.Bytes(), []byte("flag provided but not defined")) {
		t.Fatal(code, validErr.String())
	}
	for _, flag := range []string{"--watch-recovery=0s", "--watch-recovery=-1s", "--watch-recovery=2h1s", "--watch-recovery=unknown"} {
		var stdout, stderr bytes.Buffer
		c := Command{Stdout: &stdout, Stderr: &stderr}
		if code := c.runtimeHostResidentStart(t.Context(), []string{"fixture", flag}); code != ExitUsage || stdout.Len() != 0 {
			t.Fatal(flag, code, stdout.String())
		}
	}
}
