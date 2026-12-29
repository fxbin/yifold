//go:build darwin || linux

package tools

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

func projectedSingleTestProfileV1(t *testing.T) (ProjectedProgramPairProfileV1, []contract.VerificationCommandSpec) {
	t.Helper()
	profile, cmds := projectedPairTestProfileV1(t)
	profile.CommandsFingerprint = projectedSingleFingerprintV1(t, cmds[0])
	return profile, cmds
}

func projectedSingleFingerprintV1(t *testing.T, cmd contract.VerificationCommandSpec) string {
	t.Helper()
	digest, err := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{cmd})
	if err != nil {
		t.Fatal(err)
	}
	return digest
}

func TestProjectedSingleOnlyExplicitCanonicalCommandV1(t *testing.T) {
	profile, cmds := projectedSingleTestProfileV1(t)
	cmd := cmds[0]
	if err := ValidateProjectedProgramSingleProfileV1(profile, profile, cmd); err != nil {
		t.Fatal(err)
	}
	if ValidateProjectedProgramPairProfileV1(profile, profile, []contract.VerificationCommandSpec{cmd}) == nil ||
		ValidateProjectedProgramPairProfileV1(profile, profile, cmds) == nil {
		t.Fatal("singleton fingerprint must not authorize the legacy pair")
	}
	pair, pairCommands := projectedPairTestProfileV1(t)
	if err := ValidateProjectedProgramPairProfileV1(pair, pair, pairCommands); err != nil {
		t.Fatal(err)
	}
	if ValidateProjectedProgramSingleProfileV1(pair, pair, cmd) == nil ||
		ValidateProjectedProgramSingleProfileV1(profile, profile, cmds[1]) == nil {
		t.Fatal("pair fingerprint or different check must not authorize a singleton")
	}
	for _, tc := range []struct {
		name   string
		mutate func(*ProjectedProgramPairProfileV1)
	}{
		{"uid drift", func(p *ProjectedProgramPairProfileV1) { p.UID++ }},
		{"network drift", func(p *ProjectedProgramPairProfileV1) { p.Network = "host" }},
		{"socket drift", func(p *ProjectedProgramPairProfileV1) { p.DockerSocketInode++ }},
		{"binary digest drift", func(p *ProjectedProgramPairProfileV1) { p.DockerBinarySHA256 = "sha256:" + strings.Repeat("c", 64) }},
		{"daemon drift", func(p *ProjectedProgramPairProfileV1) { p.DockerDaemonID = "another-daemon" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := profile
			tc.mutate(&current)
			if ValidateProjectedProgramSingleProfileV1(profile, current, cmd) == nil {
				t.Fatal("accepted current profile drift")
			}
		})
	}
	for _, tc := range []struct {
		name   string
		mutate func(*ProjectedProgramPairProfileV1)
	}{
		{"root user", func(p *ProjectedProgramPairProfileV1) { p.UID = 0 }},
		{"zero group", func(p *ProjectedProgramPairProfileV1) { p.GID = 0 }},
		{"network", func(p *ProjectedProgramPairProfileV1) { p.Network = "host" }},
		{"pull", func(p *ProjectedProgramPairProfileV1) { p.PullPolicy = "always" }},
		{"writable root", func(p *ProjectedProgramPairProfileV1) { p.ReadOnlyRoot = false }},
		{"workspace alias", func(p *ProjectedProgramPairProfileV1) { p.WorkspaceMode = "rw" }},
		{"fallback", func(p *ProjectedProgramPairProfileV1) { p.Fallback = "host" }},
		{"socket path alias", func(p *ProjectedProgramPairProfileV1) { p.DockerSocketPath = "/tmp/../tmp/local-docker.sock" }},
		{"missing inode", func(p *ProjectedProgramPairProfileV1) { p.DockerSocketInode = 0 }},
		{"daemon alias", func(p *ProjectedProgramPairProfileV1) { p.DockerDaemonID = "daemon identity" }},
		{"image tag", func(p *ProjectedProgramPairProfileV1) { p.ImageID = "alpine:latest" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := profile
			tc.mutate(&bad)
			if ValidateProjectedProgramSingleProfileV1(bad, bad, cmd) == nil {
				t.Fatal("accepted weaker singleton runtime profile")
			}
		})
	}
}

func TestProjectedSingleRejectsResealedUnsafeArgumentsV1(t *testing.T) {
	profile, cmds := projectedSingleTestProfileV1(t)
	for _, tc := range []struct {
		name   string
		mutate func(*contract.ExecArguments)
	}{
		{"shell", func(a *contract.ExecArguments) { a.Argv = []string{"/bin/sh", "-c", "printf x"} }},
		{"mounted executable", func(a *contract.ExecArguments) { a.Argv = []string{"/workspace/bin/verify"} }},
		{"environment", func(a *contract.ExecArguments) { a.Env = map[string]string{} }},
		{"environment refs", func(a *contract.ExecArguments) { a.EnvRefs = map[string]string{"FIXTURE": "fixture_reference"} }},
		{"relative executable", func(a *contract.ExecArguments) { a.Argv[0] = "cat" }},
		{"network executable", func(a *contract.ExecArguments) { a.Argv[0] = "/bin/wget" }},
		{"interpreter eval", func(a *contract.ExecArguments) { a.Argv = []string{"/usr/bin/python3", "-c", "print(1)"} }},
		{"cwd alias", func(a *contract.ExecArguments) { a.CWD = "/workspace" }},
		{"timeout", func(a *contract.ExecArguments) { a.TimeoutMS = projectedPairTimeoutLimitV1 + 1 }},
		{"output", func(a *contract.ExecArguments) { a.MaxOutputBytes = projectedPairOutputLimitV1 + 1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, err := projectedPairArgumentsV1(cmds[0])
			if err != nil {
				t.Fatal(err)
			}
			tc.mutate(&a)
			raw, err := canonicaljson.Marshal(a)
			if err != nil {
				t.Fatal(err)
			}
			cmd := contract.VerificationCommandSpec{ID: cmds[0].ID, Arguments: raw}
			resealed := profile
			resealed.CommandsFingerprint = projectedSingleFingerprintV1(t, cmd)
			if ValidateProjectedProgramSingleProfileV1(resealed, resealed, cmd) == nil {
				t.Fatal("accepted unsafe command even when resealed")
			}
		})
	}
	for _, tc := range []struct {
		name string
		raw  []byte
	}{
		{"noncanonical whitespace", append([]byte(" "), cmds[0].Arguments...)},
		{"explicit empty env_refs", bytes.Replace(cmds[0].Arguments, []byte(`"env":null`), []byte(`"env":null,"env_refs":{}`), 1)},
		{"duplicate cwd", bytes.Replace(cmds[0].Arguments, []byte(`"cwd":"."`), []byte(`"cwd":".","cwd":"."`), 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if bytes.Equal(tc.raw, cmds[0].Arguments) {
				t.Fatal("invalid test mutation")
			}
			cmd := contract.VerificationCommandSpec{ID: cmds[0].ID, Arguments: tc.raw}
			resealed := profile
			// Some malformed arguments are rejected during fingerprint calculation itself.
			if fp, err := contract.FingerprintVerificationCommands([]contract.VerificationCommandSpec{cmd}); err == nil {
				resealed.CommandsFingerprint = fp
			}
			if ValidateProjectedProgramSingleProfileV1(resealed, resealed, cmd) == nil {
				t.Fatal("accepted ambiguous or noncanonical arguments")
			}
		})
	}
}

func TestProjectedSingleInvalidStartReturnsUnstartedV1(t *testing.T) {
	profile, cmds := projectedSingleTestProfileV1(t)
	if err := CheckProjectedProgramSingleRuntimeV1(context.Background(), "/not-opened", profile, profile, cmds[1]); err == nil {
		t.Fatal("preflight accepted changed command")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	for _, tc := range []struct {
		name string
		ctx  context.Context
		cmd  contract.VerificationCommandSpec
	}{
		{"changed command", context.Background(), cmds[1]},
		{"missing view", context.Background(), cmds[0]},
		{"cancelled", ctx, cmds[0]},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, output, err := RunProjectedProgramSingleCommandV1(tc.ctx, nil, ProjectedGitBaseline{}, profile, profile, tc.cmd)
			if err == nil || output != nil || got != (ProjectedProgramPairCommandReceiptV1{CommandIndex: 0, ExitCode: -1, Outcome: "not_started"}) {
				t.Fatalf("unexpected start receipt: %#v %v", got, err)
			}
		})
	}
}
