package tools

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
)

const containedMCPInspectLimit = 256 << 10
const containedMCPWorkspaceEntries = 100000

// ErrContainedMCPWorkspaceUnsupported denotes an unsupported or unobserved mount object.
var ErrContainedMCPWorkspaceUnsupported = errors.New("contained MCP workspace metadata unsupported or unconfirmed")

// ErrContainedMCPTerminationUnconfirmed means this exact container cannot be
// confirmed removed (or its create identity was lost). It never permits retry.
var ErrContainedMCPTerminationUnconfirmed = errors.New("contained MCP termination unconfirmed")

// ContainedMCPWitness describes an actually inspected and reaped local container.
// It is not a statement about external service correctness, nor a reusable
// mutation/verification receipt. The ordinary process mutation barrier remains.
type ContainedMCPWitness struct {
	ContainerID              string
	ImageID                  string
	InspectedConfigSHA256    string
	RunningInspectionSHA256  string
	TerminalInspectionSHA256 string
	RunningObserved          bool
	Reaped                   bool
}

type containedMCPState struct {
	mu       sync.Mutex
	witness  ContainedMCPWitness
	docker   *containedDocker
	expected containedMCPExpected
	poisoned bool
}

func (s *containedMCPState) finish(ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.witness.Reaped = ok && s.witness.RunningObserved && !s.poisoned && s.witness.TerminalInspectionSHA256 != ""
}

// ContainedMCPWitness returns only a fully observed, actually reaped lifecycle.
func (p *StdioProcess) ContainedMCPWitness() (ContainedMCPWitness, bool) {
	if p.contained == nil {
		return ContainedMCPWitness{}, false
	}
	p.contained.mu.Lock()
	defer p.contained.mu.Unlock()
	if !p.contained.witness.Reaped {
		return ContainedMCPWitness{}, false
	}
	return p.contained.witness, true
}

// ContainedMCPRunningWitness returns the original actually observed running
// boundary, not a current liveness claim, before any confirmed cleanup.
func (p *StdioProcess) ContainedMCPRunningWitness() (ContainedMCPWitness, bool) {
	if p.contained == nil {
		return ContainedMCPWitness{}, false
	}
	s := p.contained
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.witness.RunningObserved || s.poisoned || s.witness.Reaped || s.witness.RunningInspectionSHA256 == "" {
		return ContainedMCPWitness{}, false
	}
	return s.witness, true
}

// ObserveContainedMCPRunning verifies the original immutable, local container
// after the actual stdio handshake. A completed cleanup cannot turn a failed
// or unobserved launch into a positive lifecycle witness.
func (p *StdioProcess) ObserveContainedMCPRunning(ctx context.Context) error {
	s := p.contained
	if s == nil {
		return errors.New("contained MCP was not started")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	obs, digest, err := s.docker.inspect(ctx, s.expected)
	if err != nil || !obs.State.Running || obs.State.Status != "running" || s.poisoned || s.witness.Reaped {
		s.poisoned = true
		return errors.New("contained MCP running boundary is unconfirmed")
	}
	s.witness.RunningObserved = true
	s.witness.RunningInspectionSHA256 = digest
	return nil
}

type containedMCPExpected struct {
	ID, Image, Name, Root, User string
	RootInfo                    os.FileInfo
	Argv                        []string
	PIDs                        int
}

type containedDocker struct {
	binary, socket, config, daemon string
	binaryInfo, socketInfo         os.FileInfo
}

func containedHex(value string) bool {
	if len(value) != 64 || strings.Trim(value, "0") == "" {
		return false
	}
	_, e := hex.DecodeString(value)
	return e == nil && strings.ToLower(value) == value
}
func containedImage(value string) bool {
	return strings.HasPrefix(value, "sha256:") && containedHex(strings.TrimPrefix(value, "sha256:"))
}

// Resolve only the explicit conventional local Unix socket; never consult an
// ambient remote Docker context. The local Docker daemon/CLI is a trust root.
// containedMCPWorkspaceScan never reads file contents or follows symlinks. A
// cooperative host is assumed: an external writer can still race this scan.
// Reject special objects because read-only mounts do not isolate Unix IPC.
func containedMCPWorkspaceScan(ctx context.Context, root string, info os.FileInfo, max int) error {
	current, e := os.Stat(root)
	if e != nil || !os.SameFile(current, info) || max < 1 {
		return ErrContainedMCPWorkspaceUnsupported
	}
	count := 0
	e = filepath.WalkDir(root, func(_ string, d os.DirEntry, e error) error {
		if e != nil || ctx.Err() != nil || d == nil {
			return ErrContainedMCPWorkspaceUnsupported
		}
		count++
		if count > max {
			return ErrContainedMCPWorkspaceUnsupported
		}
		// DirEntry.Info returns an lstat-like type for symlinks; do not follow them.
		i, e := d.Info()
		if e != nil {
			return ErrContainedMCPWorkspaceUnsupported
		}
		if !i.Mode().IsRegular() && !i.IsDir() {
			return ErrContainedMCPWorkspaceUnsupported
		}
		return nil
	})
	if e != nil {
		return ErrContainedMCPWorkspaceUnsupported
	}
	current, e = os.Stat(root)
	if e != nil || !os.SameFile(current, info) {
		return ErrContainedMCPWorkspaceUnsupported
	}
	return nil
}

func trustedDockerBinaryInfo(i os.FileInfo) bool {
	return i != nil && i.Mode().IsRegular() && i.Mode().Perm()&0111 != 0 && i.Mode().Perm()&0022 == 0
}
func dockerBinaryWithinWorkspace(binary string, rootInfo os.FileInfo) bool {
	for at := filepath.Dir(binary); ; at = filepath.Dir(at) {
		i, e := os.Stat(at)
		if e != nil || os.SameFile(i, rootInfo) {
			return true
		}
		if filepath.Dir(at) == at {
			return false
		}
	}
}

// Do not resolve a workspace executable via ambient PATH. The operator's
// standard installed Docker CLI is an explicit local trust root.
func localContainedDockerBinary(rootInfo os.FileInfo) (string, os.FileInfo, error) {
	candidates := []string{"/usr/bin/docker", "/usr/local/bin/docker"}
	if runtime.GOOS == "darwin" {
		candidates = []string{"/opt/homebrew/bin/docker", "/usr/local/bin/docker", "/usr/bin/docker"}
	}
	for _, p := range candidates {
		if _, e := os.Lstat(p); errors.Is(e, os.ErrNotExist) {
			continue
		} else if e != nil {
			return "", nil, errors.New("contained MCP standard Docker CLI unavailable")
		}
		binary, e := filepath.EvalSymlinks(p)
		if e != nil || !filepath.IsAbs(binary) {
			return "", nil, errors.New("contained MCP standard Docker CLI unconfirmed")
		}
		i, e := os.Stat(binary)
		if e != nil || !trustedDockerBinaryInfo(i) || dockerBinaryWithinWorkspace(binary, rootInfo) {
			return "", nil, errors.New("contained MCP standard Docker CLI refused")
		}
		return binary, i, nil
	}
	return "", nil, errors.New("contained MCP standard Docker CLI unavailable")
}
func newContainedDocker(ctx context.Context, rootInfo os.FileInfo) (*containedDocker, error) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return nil, errors.New("contained MCP requires a supported local Unix Docker daemon")
	}
	binary, bi, e := localContainedDockerBinary(rootInfo)
	if e != nil {
		return nil, e
	}
	socket, e := filepath.EvalSymlinks("/var/run/docker.sock")
	if e != nil {
		return nil, errors.New("contained MCP local Docker socket is unavailable")
	}
	si, e := os.Stat(socket)
	if e != nil || si.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("contained MCP local Docker socket is unavailable")
	}
	dir, e := os.MkdirTemp("", "yifold-mcp-docker-config-")
	if e != nil {
		return nil, errors.New("contained MCP isolated Docker configuration unavailable")
	}
	d := &containedDocker{binary: binary, socket: socket, config: dir, binaryInfo: bi, socketInfo: si}
	raw, e := d.output(ctx, "info", "--format", "{{.ID}}")
	if e != nil || strings.TrimSpace(string(raw)) == "" || len(raw) > 256 {
		_ = os.Remove(dir)
		return nil, errors.New("contained MCP daemon identity unavailable")
	}
	d.daemon = strings.TrimSpace(string(raw))
	return d, nil
}
func (d *containedDocker) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	bi, e := os.Stat(d.binary)
	if e != nil || !trustedDockerBinaryInfo(bi) || !os.SameFile(bi, d.binaryInfo) {
		return nil, errors.New("contained MCP Docker executable changed")
	}
	si, e := os.Stat(d.socket)
	if e != nil || !os.SameFile(si, d.socketInfo) || si.Mode()&os.ModeSocket == 0 {
		return nil, errors.New("contained MCP Docker socket changed")
	}
	all := append([]string{"--host", "unix://" + d.socket, "--config", d.config}, args...)
	var cmd *exec.Cmd
	if ctx == nil {
		cmd = exec.Command(d.binary, all...)
	} else {
		cmd = exec.CommandContext(ctx, d.binary, all...)
	}
	cmd.Env = []string{}
	cmd.Stderr = io.Discard
	cmd.WaitDelay = time.Second
	return cmd, nil
}
func (d *containedDocker) output(ctx context.Context, args ...string) ([]byte, error) {
	limit, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd, e := d.command(limit, args...)
	if e != nil {
		return nil, e
	}
	buf := &limitedBuffer{limit: containedMCPInspectLimit}
	cmd.Stdout = buf
	if e = cmd.Run(); e != nil || buf.truncated {
		return nil, errors.New("contained MCP bounded Docker command failed")
	}
	return []byte(buf.String()), nil
}
func (d *containedDocker) current(ctx context.Context) error {
	raw, e := d.output(ctx, "info", "--format", "{{.ID}}")
	if e != nil || strings.TrimSpace(string(raw)) != d.daemon {
		return errors.New("contained MCP Docker daemon changed")
	}
	return nil
}

// Every positive inspection is an exact preapproved container identity, not a
// caller-provided name, annotation, or successful stdout.
type containedMCPInspect struct {
	ID, Image, Name string
	State           struct {
		Status                    string
		Running, Restarting, Dead bool
	}
	Config struct {
		Image, User, WorkingDir                                 string
		Entrypoint, Cmd, Env                                    []string
		Volumes                                                 map[string]json.RawMessage
		Labels                                                  map[string]string
		Healthcheck                                             *struct{ Test []string }
		OpenStdin, AttachStdin, AttachStdout, AttachStderr, Tty bool
	}
	HostConfig struct {
		ReadonlyRootfs, Privileged, PublishAllPorts, AutoRemove                                                                      bool
		NetworkMode, PidMode, IpcMode, UTSMode, CgroupnsMode, UsernsMode                                                             string
		CapDrop, CapAdd, SecurityOpt, Binds, VolumesFrom, GroupAdd, ExtraHosts, Links, Dns, DnsOptions, DnsSearch, DeviceCgroupRules []string
		PidsLimit                                                                                                                    int
		Tmpfs                                                                                                                        map[string]string
		Devices, DeviceRequests                                                                                                      []json.RawMessage
		PortBindings, Sysctls                                                                                                        map[string]json.RawMessage
		RestartPolicy                                                                                                                struct {
			Name              string
			MaximumRetryCount int
		}
		Mounts []struct {
			Type, Source, Target string
			ReadOnly             bool
			BindOptions          *struct {
				Propagation                                                string
				ReadOnlyForceRecursive, ReadOnlyNonRecursive, NonRecursive bool
			}
		}
	}
	Mounts []struct {
		Type, Source, Destination, Propagation string
		RW                                     bool
	}
	NetworkSettings struct{ Networks map[string]json.RawMessage }
}

func containedEnvironment(env []string) bool {
	if len(env) != 3 {
		return false
	}
	seen := map[string]bool{}
	for _, entry := range env {
		k, v, ok := strings.Cut(entry, "=")
		if !ok || seen[k] {
			return false
		}
		seen[k] = true
		switch k {
		case "HOME", "TMPDIR":
			if v != "/tmp" {
				return false
			}
		case "PATH":
			if v == "" || strings.ContainsAny(v, "\x00\r\n\t ") {
				return false
			}
			for _, part := range strings.Split(v, ":") {
				if !strings.HasPrefix(part, "/") || strings.Contains(part, "..") || strings.ContainsAny(part, "$`\\") {
					return false
				}
			}
		default:
			return false
		}
	}
	return seen["HOME"] && seen["TMPDIR"] && seen["PATH"]
}
func validContainedMCPInspection(o containedMCPInspect, x containedMCPExpected) bool {
	if len(x.Argv) == 0 || !containedHex(x.ID) || !containedImage(x.Image) {
		return false
	}
	c, h := o.Config, o.HostConfig
	if o.ID != x.ID || o.Image != x.Image || o.Name != "/"+x.Name || c.Labels["yifold.exec.id"] != x.Name || c.Image != x.Image || c.User != x.User || c.WorkingDir != "/workspace" || !slices.Equal(c.Entrypoint, x.Argv[:1]) || !slices.Equal(c.Cmd, x.Argv[1:]) || !containedEnvironment(c.Env) || len(c.Volumes) != 0 || c.Healthcheck != nil && !slices.Equal(c.Healthcheck.Test, []string{"NONE"}) || !c.OpenStdin || !c.AttachStdin || !c.AttachStdout || !c.AttachStderr || c.Tty {
		return false
	}
	if !h.ReadonlyRootfs || h.Privileged || h.PublishAllPorts || h.AutoRemove || h.NetworkMode != "none" || h.PidMode != "" || h.IpcMode != "none" || h.UTSMode != "" || h.CgroupnsMode != "private" || h.UsernsMode == "host" || !slices.Equal(h.CapDrop, []string{"ALL"}) || !slices.Equal(h.SecurityOpt, []string{"no-new-privileges"}) || h.PidsLimit != x.PIDs || h.Tmpfs["/tmp"] != "rw,nosuid,nodev,size=64m" || len(h.Tmpfs) != 1 || h.RestartPolicy.Name != "no" || h.RestartPolicy.MaximumRetryCount != 0 {
		return false
	}
	if len(h.CapAdd)+len(h.Binds)+len(h.VolumesFrom)+len(h.GroupAdd)+len(h.ExtraHosts)+len(h.Links)+len(h.Dns)+len(h.DnsOptions)+len(h.DnsSearch)+len(h.DeviceCgroupRules)+len(h.Devices)+len(h.DeviceRequests)+len(h.PortBindings)+len(h.Sysctls) != 0 {
		return false
	}
	if len(h.Mounts) != 1 || len(o.Mounts) != 1 {
		return false
	}
	b, m := h.Mounts[0], o.Mounts[0]
	if b.Type != "bind" || b.Source != x.Root || b.Target != "/workspace" || !b.ReadOnly || b.BindOptions == nil || b.BindOptions.Propagation != "rprivate" || !b.BindOptions.ReadOnlyForceRecursive || b.BindOptions.ReadOnlyNonRecursive || b.BindOptions.NonRecursive || m.Type != "bind" || m.Source != x.Root || m.Destination != "/workspace" || m.RW || m.Propagation != "rprivate" {
		return false
	}
	if len(o.NetworkSettings.Networks) > 1 {
		return false
	}
	for name := range o.NetworkSettings.Networks {
		if name != "none" {
			return false
		}
	}
	return !o.State.Restarting && !o.State.Dead
}
func (d *containedDocker) inspect(ctx context.Context, x containedMCPExpected) (containedMCPInspect, string, error) {
	var zero containedMCPInspect
	if e := d.current(ctx); e != nil {
		return zero, "", e
	}
	if e := containedMCPWorkspaceScan(ctx, x.Root, x.RootInfo, containedMCPWorkspaceEntries); e != nil {
		return zero, "", e
	}
	raw, e := d.output(ctx, "inspect", "--type", "container", x.ID)
	var rows []containedMCPInspect
	if e != nil || json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || !validContainedMCPInspection(rows[0], x) {
		return zero, "", errors.New("contained MCP actual isolation inspection refused")
	}
	// Bind the actual observed config to this session without exposing inspect body.
	return rows[0], fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), nil
}
func (d *containedDocker) absent(ctx context.Context, id string) bool {
	raw, e := d.output(ctx, "ps", "-a", "--no-trunc", "--filter", "id="+id, "--format", "{{.ID}}")
	return e == nil && strings.TrimSpace(string(raw)) == "" && d.current(ctx) == nil
}
func (d *containedDocker) remove(ctx context.Context, x containedMCPExpected) (string, error) {
	id := x.ID
	if !containedHex(id) || d.current(ctx) != nil {
		return "", ErrContainedMCPTerminationUnconfirmed
	}
	raw, e := d.output(ctx, "inspect", "--type", "container", id)
	if e != nil {
		if d.absent(ctx, id) {
			return "", errors.New("contained MCP disappeared before terminal containment inspection")
		}
		return "", ErrContainedMCPTerminationUnconfirmed
	}
	var rows []containedMCPInspect
	if json.Unmarshal(raw, &rows) != nil || len(rows) != 1 || rows[0].ID != id || rows[0].Name != "/"+x.Name || rows[0].Image != x.Image || rows[0].Config.Labels["yifold.exec.id"] != x.Name {
		return "", ErrContainedMCPTerminationUnconfirmed
	}
	// Even if exact own container is safely removed, do not emit a lifecycle
	// witness for a changed mount/namespace or workspace. Verify removal by ID.
	validFinal := containedMCPWorkspaceScan(ctx, x.Root, x.RootInfo, containedMCPWorkspaceEntries) == nil && validContainedMCPInspection(rows[0], x)
	_, _ = d.output(ctx, "rm", "-f", id)
	if !d.absent(ctx, id) {
		return "", ErrContainedMCPTerminationUnconfirmed
	}
	if !validFinal {
		return "", errors.New("contained MCP was removed but terminal isolation is unconfirmed")
	}
	return fmt.Sprintf("sha256:%x", sha256.Sum256(raw)), nil
}

// ContainedMCPConfigurationValid checks only static shape, never Docker availability.
func (tool ExecCommand) ContainedMCPConfigurationValid() bool {
	return tool.executionBackend() == ExecBackendDocker && containedImage(tool.DockerImage)
}

// StartContainedMCP is a distinct, explicit local-only mode. The existing
// StartMCP never falls into this method and an isolation failure never falls back.
func (tool ExecCommand) StartContainedMCP(ctx context.Context, argv []string, cwd string) (*MCPProcess, error) {
	if !tool.ContainedMCPConfigurationValid() || cwd != "." || len(argv) == 0 || argv[0] == "" {
		return nil, errors.New("contained MCP requires exact local Docker, workspace root and no inherited environment")
	}
	if e := tool.validateDockerConfiguration(); e != nil {
		return nil, e
	}
	root, e := filepath.EvalSymlinks(tool.Workspace.Root)
	if e != nil || root != tool.Workspace.Root || strings.Contains(root, ",") {
		return nil, errors.New("contained MCP canonical workspace is unavailable")
	}
	ri, e := os.Stat(root)
	if e != nil || !ri.IsDir() {
		return nil, errors.New("contained MCP workspace is unavailable")
	}
	if e = containedMCPWorkspaceScan(ctx, root, ri, containedMCPWorkspaceEntries); e != nil {
		return nil, e
	}
	d, e := newContainedDocker(ctx, ri)
	if e != nil {
		return nil, e
	}
	cleanConfig := func() { _ = os.Remove(d.config) }
	// Inspect only this full local ID; never query or pull a missing image remotely.
	localImage, err := d.output(ctx, "image", "inspect", tool.DockerImage, "--format", "{{.Id}}")
	if err != nil || strings.TrimSpace(string(localImage)) != tool.DockerImage || d.current(ctx) != nil {
		cleanConfig()
		return nil, errors.New("contained MCP exact local image is unavailable")
	}
	name := dockerContainerName()
	userArgs := dockerUserArgs()
	if len(userArgs) != 2 || userArgs[0] != "--user" {
		cleanConfig()
		return nil, errors.New("contained MCP explicit non-root host user is unavailable")
	}
	if strings.HasPrefix(userArgs[1], "0:") {
		cleanConfig()
		return nil, errors.New("contained MCP refuses root user")
	}
	x := containedMCPExpected{Image: tool.DockerImage, Name: name, Root: root, RootInfo: ri, Argv: append([]string(nil), argv...), User: userArgs[1], PIDs: tool.dockerPIDLimit()}
	args := []string{"create", "--name", name, "--interactive", "--label", "yifold.exec.id=" + name, "--cidfile", filepath.Join(d.config, "cid"), "--ipc", "none", "--cgroupns", "private", "--restart", "no", "--no-healthcheck"}
	args = append(args, userArgs...)
	args = append(args, dockerSandboxArgs(x.PIDs, root, "/workspace", true)...)
	args = append(args, "--entrypoint", argv[0], x.Image)
	args = append(args, argv[1:]...)
	if e = containedMCPWorkspaceScan(ctx, root, ri, containedMCPWorkspaceEntries); e != nil {
		cleanConfig()
		return nil, e
	}
	raw, createErr := d.output(ctx, args...)
	id := strings.TrimSpace(string(raw))
	cidPath := filepath.Join(d.config, "cid")
	var cid []byte
	fi, readErr := os.Lstat(cidPath)
	if readErr == nil {
		if !fi.Mode().IsRegular() || fi.Size() > 128 {
			readErr = errors.New("contained MCP invalid cid receipt")
		} else {
			f, e := os.Open(cidPath)
			if e != nil {
				readErr = e
			} else {
				cid, readErr = io.ReadAll(io.LimitReader(f, 129))
				_ = f.Close()
				if len(cid) > 128 {
					readErr = errors.New("contained MCP invalid cid receipt")
				}
			}
		}
	}
	_ = os.Remove(cidPath)
	if readErr == nil && containedHex(strings.TrimSpace(string(cid))) {
		if id == "" {
			id = strings.TrimSpace(string(cid))
		} else if id != strings.TrimSpace(string(cid)) {
			cleanConfig()
			return nil, ErrContainedMCPTerminationUnconfirmed
		}
	}
	if !containedHex(id) {
		cleanConfig()
		return nil, ErrContainedMCPTerminationUnconfirmed
	}
	x.ID = id
	var proofState *containedMCPState
	cleanup := func() error {
		defer cleanConfig()
		cc, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		terminal, err := d.remove(cc, x)
		if err != nil {
			return errors.Join(ErrContainedMCPTerminationUnconfirmed, err)
		}
		if proofState != nil {
			proofState.mu.Lock()
			proofState.witness.TerminalInspectionSHA256 = terminal
			proofState.mu.Unlock()
		}
		return nil
	}
	fail := func(err error) (*MCPProcess, error) { return nil, errors.Join(err, cleanup()) }
	if createErr != nil || readErr != nil || strings.TrimSpace(string(cid)) != id {
		return fail(errors.New("contained MCP create was not verified"))
	}
	obs, digest, e := d.inspect(ctx, x)
	if e != nil || obs.State.Running || obs.State.Status != "created" {
		return fail(errors.New("contained MCP pre-start inspection refused"))
	}
	if e = ctx.Err(); e != nil {
		return fail(e)
	}
	cmd, e := d.command(nil, "start", "--attach", "--interactive", id)
	if e != nil {
		return fail(e)
	}
	group, e := prepareProcessGroup(cmd)
	if e != nil {
		return fail(e)
	}
	reader, e := cmd.StdoutPipe()
	if e != nil {
		releaseProcessGroup(group)
		return fail(e)
	}
	writer, e := cmd.StdinPipe()
	if e != nil {
		releaseProcessGroup(group)
		_ = reader.Close()
		return fail(e)
	}
	if e = cmd.Start(); e != nil {
		releaseProcessGroup(group)
		_ = reader.Close()
		_ = writer.Close()
		return fail(e)
	}
	afterProcessStart(cmd, group)
	grace := tool.Grace
	if grace <= 0 {
		grace = mcpDefaultTerminationGrace
	}
	proofState = &containedMCPState{docker: d, expected: x, witness: ContainedMCPWitness{ContainerID: id, ImageID: x.Image, InspectedConfigSHA256: digest}}
	p := &MCPProcess{Reader: reader, Writer: writer, command: cmd, group: group, done: make(chan struct{}), grace: grace, cleanup: cleanup, contained: proofState}
	go func() { _ = cmd.Wait(); close(p.done) }()
	return p, nil
}
