//go:build darwin

package cli

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestBuilderAutoJoinHostExactArgsV1(t *testing.T) {
	dir := t.TempDir()
	d := "sha256:" + strings.Repeat("a", 64)
	common := []string{"--expect-review-digest", d, "--workspace", filepath.Join(dir, "workspace"), "--state-dir", filepath.Join(dir, "state"), "--json"}
	start := append(append([]string{filepath.Join(dir, "review.json")}, common...), "--config", filepath.Join(dir, "config.yaml"), "--allow-background-builder-auto-join")
	status := append([]string{"original-launch"}, common...)
	extra := func(a []string, f ...string) []string { return append(append([]string(nil), a...), f...) }
	for _, tc := range []struct {
		name, action string
		args         []string
		want         bool
	}{
		{"start", builderAutoJoinHostStartV1, start, true},
		{"status", builderAutoJoinHostStatusV1, status, true},
		{"status-bound", builderAutoJoinHostStatusV1, extra(status, "--launch-digest", d), true},
		{"missing-consent", builderAutoJoinHostStartV1, start[:len(start)-1], false},
		{"duplicate-consent", builderAutoJoinHostStartV1, extra(start, "--allow-background-builder-auto-join"), false},
		{"start-launch-digest", builderAutoJoinHostStartV1, extra(start, "--launch-digest", d), false},
		{"start-legacy-consent", builderAutoJoinHostStartV1, extra(start, "--allow-original-root-answers"), false},
		{"start-new-budget", builderAutoJoinHostStartV1, extra(start, "--total-max-model-requests", "9"), false},
		{"status-config", builderAutoJoinHostStatusV1, extra(status, "--config", filepath.Join(dir, "config.yaml")), false},
		{"status-consent", builderAutoJoinHostStatusV1, extra(status, "--allow-background-builder-auto-join"), false},
		{"status-bad-digest", builderAutoJoinHostStatusV1, extra(status, "--launch-digest", "bad"), false},
		{"status-dupe-digest", builderAutoJoinHostStatusV1, extra(status, "--launch-digest", d, "--launch-digest", d), false},
		{"status-path", builderAutoJoinHostStatusV1, append([]string{"/any/path"}, common...), false},
		{"status-no-json", builderAutoJoinHostStatusV1, status[:len(status)-1], false},
		{"wrong-action", "builder-auto-join-child-v1", start, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := parseBuilderAutoJoinHostArgsV1(tc.action, tc.args); ok != tc.want {
				t.Fatalf("parse accepted=%t want=%t", ok, tc.want)
			}
		})
	}
}

func TestBuilderAutoJoinHostPrivatePinnedOriginalV1(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "review.json")
	if e = os.WriteFile(path, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	p, e := openBuilderAutoJoinHostFileV1(path, 32*1024)
	if e != nil {
		t.Fatal(e)
	}
	defer p.file.Close()
	if !p.current() {
		t.Fatal("original pin refused")
	}
	alias := filepath.Join(dir, "hardlink")
	if e = os.Link(path, alias); e != nil {
		t.Fatal(e)
	}
	if p.current() {
		t.Fatal("original became multiply linked")
	}
	if q, e := openBuilderAutoJoinHostFileV1(alias, 32*1024); e == nil {
		q.file.Close()
		t.Fatal("hardlink accepted")
	}
	if e = os.Remove(alias); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(dir, "symlink")
	if e = os.Symlink(path, link); e != nil {
		t.Fatal(e)
	}
	if q, e := openBuilderAutoJoinHostFileV1(link, 32*1024); e == nil {
		q.file.Close()
		t.Fatal("symlink accepted")
	}
	if e = os.Chmod(path, 0644); e != nil {
		t.Fatal(e)
	}
	if p.current() {
		t.Fatal("nonprivate original accepted")
	}
	if e = os.Chmod(path, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(path, []byte("synthetic"), 0600); e != nil {
		t.Fatal(e)
	}
	if p.current() {
		t.Fatal("equal-byte replacement accepted")
	}
}

func TestBuilderAutoJoinHostHandshakeExactV1(t *testing.T) {
	for _, arm := range []string{"exact", "wrong-ready", "changed-original", "wrong-ack"} {
		t.Run(arm, func(t *testing.T) {
			fromParent, parentWrite, e := os.Pipe()
			if e != nil {
				t.Fatal(e)
			}
			defer fromParent.Close()
			defer parentWrite.Close()
			parentRead, toParent, e := os.Pipe()
			if e != nil {
				t.Fatal(e)
			}
			defer parentRead.Close()
			defer toParent.Close()
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			if e = residentHandshakeDeadline(ctx, parentRead, parentWrite); e != nil {
				t.Fatal(e)
			}
			if e = residentHandshakeDeadline(ctx, fromParent, toParent); e != nil {
				t.Fatal(e)
			}
			req := builderAutoJoinHostChildRequestV1{Nonce: strings.Repeat("a", 64), LaunchDigest: "sha256:" + strings.Repeat("b", 64)}
			peerErr := make(chan error, 1)
			peerGO := make(chan bool, 1)
			go func() {
				var got builderAutoJoinHostChildRequestV1
				if e := residentReadFrame(fromParent, &got); e != nil {
					peerErr <- e
					return
				}
				if got != req {
					peerErr <- io.ErrUnexpectedEOF
					return
				}
				m := residentMessage{Phase: "READY", Nonce: req.Nonce, Digest: req.LaunchDigest}
				if arm == "wrong-ready" {
					m.Nonce = strings.Repeat("c", 64)
				}
				if e := residentWriteFrame(toParent, m); e != nil {
					peerErr <- e
					return
				}
				m = residentMessage{}
				e := residentReadFrame(fromParent, &m)
				if arm == "wrong-ready" || arm == "changed-original" {
					peerGO <- e == nil
					if e != nil && e != io.EOF {
						peerErr <- e
					} else {
						peerErr <- nil
					}
					return
				}
				if e != nil || !residentMessageMatches(m, "GO", req.Nonce, req.LaunchDigest) {
					peerErr <- io.ErrUnexpectedEOF
					return
				}
				peerGO <- true
				m.Phase = "ACK"
				if arm == "wrong-ack" {
					m.Digest = "sha256:" + strings.Repeat("d", 64)
				}
				peerErr <- residentWriteFrame(toParent, m)
			}()
			e = builderAutoJoinHostParentHandshakeV1(ctx, req, func() bool { return arm != "changed-original" }, parentRead, parentWrite)
			_ = parentWrite.Close()
			if (e == nil) != (arm == "exact") {
				t.Fatalf("handshake=%v", e)
			}
			if e = <-peerErr; e != nil {
				t.Fatal(e)
			}
			if got := <-peerGO; got != (arm == "exact" || arm == "wrong-ack") {
				t.Fatal("unexpected original GO")
			}
		})
	}
}

func TestBuilderAutoJoinHostHiddenChildNoArgumentsOrAmbientAuthorityV1(t *testing.T) {
	t.Setenv(builderAutoJoinHostChildVersionV1, "")
	var out, errOut bytes.Buffer
	if code := Run(t.Context(), []string{"runtime-host", "service", "builder-auto-join-child-v1"}, &out, &errOut); code != ExitDenied || out.Len() != 0 {
		t.Fatal("hidden child direct invocation accepted")
	}
	if code := Run(t.Context(), []string{"runtime-host", "service", "builder-auto-join-child-v1", "explicit-argv"}, &out, &errOut); code != ExitDenied || out.Len() != 0 {
		t.Fatal("arbitrary child argument accepted")
	}
	t.Setenv("YIFOLD_B111_SYNTHETIC_API_KEY", "not-an-actual-secret")
	for _, entry := range residentChildEnvironment() {
		if strings.HasPrefix(entry, "YIFOLD_B111_SYNTHETIC_API_KEY=") {
			t.Fatal("ambient credential inherited")
		}
	}
}
