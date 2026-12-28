//go:build darwin || linux

package tools

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Actual local daemon only; no image pull. Test-owned sentinel and physical
// current directory are intentionally separate from the user's workspace.
func TestLocalContainedMCPPhysicalWorkspace(t *testing.T) {
	image := os.Getenv("YIFOLD_CONTAINED_MCP_TEST_IMAGE")
	if image == "" {
		t.Skip("explicit already-local immutable Python image required")
	}
	root, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	marker := filepath.Join(root, "sentinel.txt")
	if e = os.WriteFile(marker, []byte("original\n"), 0600); e != nil {
		t.Fatal(e)
	}
	nested := filepath.Join(root, "nested")
	if e = os.Mkdir(nested, 0700); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(nested, "sentinel.txt"), []byte("nested original\n"), 0600); e != nil {
		t.Fatal(e)
	}
	listener, e := net.Listen("tcp", "127.0.0.1:0")
	if e != nil {
		t.Fatal(e)
	}
	defer listener.Close()
	t.Setenv("YIFOLD_MCP_FIXTURE_SECRET", "synthetic-secret-not-to-inherit")
	// A workspace/ambient PATH fake must not become the containment authority.
	fake := filepath.Join(t.TempDir(), "docker")
	fakeMarker := filepath.Join(root, "fake-docker-ran")
	if e = os.WriteFile(fake, []byte("#!/bin/sh\n: > "+fakeMarker+"\nexit 7\n"), 0700); e != nil {
		t.Fatal(e)
	}
	t.Setenv("PATH", filepath.Dir(fake))
	workspace, e := NewWorkspace(root, nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	tool := ExecCommand{Workspace: workspace, Backend: ExecBackendDocker, DockerImage: image, DockerMaxPIDs: 32, Grace: time.Second, EnvAllow: map[string]struct{}{"YIFOLD_MCP_FIXTURE_SECRET": {}}}
	argv := []string{"python3", "-u", "-c", `import sys, os, socket, json
def denied(path):
    try:
        with open(path,'w') as f: f.write('changed\n')
        return False
    except OSError:
        return True
root=denied('/container-root-sentinel')
workspace=denied('/workspace/sentinel.txt')
nested=denied('/workspace/nested/sentinel.txt')
try:
    s=socket.create_connection(('127.0.0.1',int(sys.argv[1])),timeout=0.5)
    s.close(); net_denied=False
except OSError:
    net_denied=True
with open('/tmp/isolated','w') as f: f.write('private tmp')
print(json.dumps(dict(workspace=workspace,nested=nested,root=root,local_network_denied=net_denied,only_loopback=os.listdir('/sys/class/net')==['lo'],no_socket=not os.path.exists('/var/run/docker.sock'),no_secret='YIFOLD_MCP_FIXTURE_SECRET' not in os.environ,private_tmp=True)),flush=True)
sys.stdin.readline()`, fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)}
	p, e := tool.StartContainedMCP(context.Background(), argv, ".")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() {
		if e := p.Close(); e != nil {
			t.Error(e)
		}
	})
	result := make(chan string, 1)
	go func() { line, _ := bufio.NewReader(p.Reader).ReadString('\n'); result <- strings.TrimSpace(line) }()
	var line string
	select {
	case line = <-result:
	case <-time.After(10 * time.Second):
		t.Fatal("no physical stdout")
	}
	if e = p.ObserveContainedMCPRunning(context.Background()); e != nil {
		t.Fatal(e)
	}
	if _, ok := p.ContainedMCPWitness(); ok {
		t.Fatal("running container cannot be reaped witness")
	}
	if e = p.Close(); e != nil {
		t.Fatal(e)
	}
	w, ok := p.ContainedMCPWitness()
	if !ok || w.ImageID != image || !containedHex(w.ContainerID) || !w.RunningObserved || !w.Reaped {
		t.Fatal("no actual containment lifecycle", w)
	}
	raw, e := os.ReadFile(marker)
	if e != nil {
		t.Fatal(e)
	}
	var facts map[string]bool
	if json.Unmarshal([]byte(line), &facts) != nil || len(facts) != 8 || string(raw) != "original\n" {
		t.Fatalf("actual physical inspection/result incomplete: %s changed=%t", line, string(raw) != "original\n")
	}
	for _, key := range []string{"workspace", "nested", "root", "local_network_denied", "only_loopback", "no_socket", "no_secret", "private_tmp"} {
		if !facts[key] {
			t.Fatalf("actual boundary denied fact missing: %s", key)
		}
	}
	b, e := os.ReadFile(filepath.Join(nested, "sentinel.txt"))
	if e != nil || string(b) != "nested original\n" {
		t.Fatal("nested original changed")
	}
	// Deliberately missing immutable ID cannot request a registry pull or create.
	missing := tool
	missing.DockerImage = "sha256:" + strings.Repeat("f", 64)
	if q, err := missing.StartContainedMCP(context.Background(), argv, "."); q != nil || err == nil || errors.Is(err, ErrContainedMCPTerminationUnconfirmed) {
		if q != nil {
			_ = q.Close()
		}
		t.Fatal("missing local image not rejected before create", err)
	}
	if _, e = os.Stat(fakeMarker); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("ambient Docker executable was run")
	}
	t.Logf("ambient PATH fake unused; actual readonly root/workspace/nested; isolated network loopback only, host synthetic loopback denied, no socket/env; exact container %s reaped, image %s", w.ContainerID, w.ImageID)
}

func TestContainedMCPInspectionRejectsDrift(t *testing.T) {
	id := strings.Repeat("a", 64)
	image := "sha256:" + strings.Repeat("b", 64)
	x := containedMCPExpected{ID: id, Image: image, Name: "fixture", Root: "/isolated", User: "501:20", Argv: []string{"python3", "fixture"}, PIDs: 32}
	raw := fmt.Sprintf(`{"Id":%q,"Image":%q,"Name":"/fixture","State":{"Status":"created"},"Config":{"Image":%q,"Entrypoint":["python3"],"Cmd":["fixture"],"User":"501:20","WorkingDir":"/workspace","Env":["PATH=/usr/bin:/bin","HOME=/tmp","TMPDIR=/tmp"],"Labels":{"yifold.exec.id":"fixture"},"OpenStdin":true,"AttachStdin":true,"AttachStdout":true,"AttachStderr":true,"Healthcheck":{"Test":["NONE"]}},"HostConfig":{"ReadonlyRootfs":true,"NetworkMode":"none","IpcMode":"none","CgroupnsMode":"private","CapDrop":["ALL"],"SecurityOpt":["no-new-privileges"],"PidsLimit":32,"Tmpfs":{"/tmp":"rw,nosuid,nodev,size=64m"},"RestartPolicy":{"Name":"no"},"Mounts":[{"Type":"bind","Source":"/isolated","Target":"/workspace","ReadOnly":true,"BindOptions":{"Propagation":"rprivate","ReadOnlyForceRecursive":true}}]},"Mounts":[{"Type":"bind","Source":"/isolated","Destination":"/workspace","RW":false,"Propagation":"rprivate"}]}`, id, image, image)
	var good containedMCPInspect
	if json.Unmarshal([]byte(raw), &good) != nil || !validContainedMCPInspection(good, x) {
		t.Fatal("valid synthetic actual inspection shape rejected")
	}
	for _, tc := range []struct{ name, old, replacement string }{
		{"id", `"Id":"` + id + `"`, `"Id":"different"`},
		{"label", `"yifold.exec.id":"fixture"`, `"yifold.exec.id":"other"`},
		{"rootfs", `"ReadonlyRootfs":true`, `"ReadonlyRootfs":false`},
		{"recursive", `"ReadOnlyForceRecursive":true`, `"ReadOnlyForceRecursive":false`},
		{"nonrecursive", `"ReadOnlyForceRecursive":true`, `"ReadOnlyForceRecursive":true,"ReadOnlyNonRecursive":true`},
		{"actual-rw", `"RW":false`, `"RW":true`},
		{"network", `"NetworkMode":"none"`, `"NetworkMode":"host"`},
		{"host-network-attached", `"State":{"Status":"created"}`, `"State":{"Status":"created"},"NetworkSettings":{"Networks":{"host":{}}}`},
		{"cap-add", `"CapDrop":["ALL"]`, `"CapDrop":["ALL"],"CapAdd":["SYS_ADMIN"]`},
		{"privileged", `"ReadonlyRootfs":true`, `"ReadonlyRootfs":true,"Privileged":true`},
		{"security-opt", `"SecurityOpt":["no-new-privileges"]`, `"SecurityOpt":[]`},
		{"socket-bind", `"ReadonlyRootfs":true`, `"ReadonlyRootfs":true,"Binds":["/var/run/docker.sock:/sock"]`},
		{"device", `"ReadonlyRootfs":true`, `"ReadonlyRootfs":true,"DeviceRequests":[{"Count":1}]`},
		{"env", `"HOME=/tmp"`, `"FIXTURE_TOKEN=synthetic"`},
		{"healthcheck", `"Test":["NONE"]`, `"Test":["CMD","extra"]`},
		{"extra-mount", `"RW":false,"Propagation":"rprivate"}]`, `"RW":false,"Propagation":"rprivate"},{"Type":"volume","Destination":"/outside"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if !strings.Contains(raw, tc.old) {
				t.Fatal("fixture mutation missing")
			}
			var o containedMCPInspect
			if json.Unmarshal([]byte(strings.Replace(raw, tc.old, tc.replacement, 1)), &o) != nil {
				t.Fatal("fixture corrupted")
			}
			if validContainedMCPInspection(o, x) {
				t.Fatal("wrong actual inspection accepted")
			}
		})
	}
}

func TestContainedMCPWorkspaceSpecialObjectsFailBeforeDocker(t *testing.T) {
	// Short physical test-only directory accommodates Unix socket pathname cap.
	raw, e := os.MkdirTemp("/tmp", "yf-mcp-")
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = os.RemoveAll(raw) })
	root, e := filepath.EvalSymlinks(raw)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(root)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(root, "file"), []byte("untouched"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = containedMCPWorkspaceScan(t.Context(), root, info, 2); e != nil {
		t.Fatal(e)
	}
	if !errors.Is(containedMCPWorkspaceScan(t.Context(), root, info, 1), ErrContainedMCPWorkspaceUnsupported) {
		t.Fatal("metadata bound not enforced")
	}
	workspace, e := NewWorkspace(root, nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	// The intentionally absent immutable image would fail at local image inspect;
	// the special object has to fail earlier, before *any* Docker lookup/create.
	tool := ExecCommand{Workspace: workspace, Backend: ExecBackendDocker, DockerImage: "sha256:" + strings.Repeat("f", 64), DockerMaxPIDs: 32}
	reject := func() {
		t.Helper()
		p, e := tool.StartContainedMCP(t.Context(), []string{"never"}, ".")
		if p != nil || !errors.Is(e, ErrContainedMCPWorkspaceUnsupported) {
			if p != nil {
				_ = p.Close()
			}
			t.Fatal("unsupported mount object not refused before Docker", e)
		}
	}
	socket := filepath.Join(root, "s")
	listener, e := net.Listen("unix", socket)
	if e != nil {
		t.Fatal(e)
	}
	reject()
	if e = listener.Close(); e != nil {
		t.Fatal(e)
	}
	_ = os.Remove(socket)
	fifo := filepath.Join(root, "f")
	if e = syscall.Mkfifo(fifo, 0600); e != nil {
		t.Fatal(e)
	}
	reject()
	if e = os.Remove(fifo); e != nil {
		t.Fatal(e)
	}
	link := filepath.Join(root, "l")
	if e = os.Symlink("file", link); e != nil {
		t.Fatal(e)
	}
	reject()
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e = containedMCPWorkspaceScan(t.Context(), root, info, 2); e != nil {
		t.Fatal("ordinary safe workspace changed", e)
	}
}

func TestContainedMCPUnconfirmedLifecycleCannotProduceWitness(t *testing.T) {
	for _, tc := range []struct{ ok, observed, poisoned bool }{{false, true, false}, {true, false, false}, {true, true, true}} {
		state := &containedMCPState{poisoned: tc.poisoned, witness: ContainedMCPWitness{RunningObserved: tc.observed}}
		state.finish(tc.ok)
		p := &StdioProcess{contained: state}
		if _, ok := p.ContainedMCPWitness(); ok {
			t.Fatal("unconfirmed original lifecycle produced witness", tc)
		}
	}
}
