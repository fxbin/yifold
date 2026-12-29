package workflow

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

func projectVerificationSingleTestPlanV1(t *testing.T) ProjectVerificationSinglePlanV1 {
	t.Helper()
	p := projectVerificationPairTestPlanV1(t)
	return ProjectVerificationSinglePlanV1{
		Version: ProjectVerificationSingleVersionV1, Mode: ProjectVerificationSingleModeV1,
		LaunchID: p.LaunchID, WorkspaceHash: p.WorkspaceHash, StateScopeHash: p.StateScopeHash,
		TaskID: p.TaskID, TaskRevision: p.TaskRevision, AcceptanceDigest: p.AcceptanceDigest,
		CriterionID: "criterion-single", ReadScope: ProjectVerificationSingleReadScopeV1,
		Baseline: p.Baseline, Program: p.Program, Command: p.Commands[0], Files: p.Files,
		MaxCommands: ProjectVerificationSingleMaxCommandsV1,
	}
}

func TestProjectVerificationSinglePlanV1CanonicalRoundTrip(t *testing.T) {
	p := projectVerificationSingleTestPlanV1(t)
	raw, err := EncodeProjectVerificationSinglePlanV1(p)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeProjectVerificationSinglePlanV1(raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := EncodeProjectVerificationSinglePlanV1(decoded)
	if err != nil || !bytes.Equal(raw, again) {
		t.Fatal("canonical plan drift", err)
	}
	digest, err := p.Digest()
	want, wantErr := canonicaljson.Fingerprint(projectVerificationSingleDomainV1, p)
	decodedDigest, decodeErr := decoded.Digest()
	if err != nil || wantErr != nil || decodeErr != nil || digest != want || decodedDigest != digest {
		t.Fatal("review digest round trip")
	}
	// 双命令模式的旧解码器拒绝单命令；单命令也不能从双命令声明隐式转换。
	pair := projectVerificationPairTestPlanV1(t)
	pair.Mode = ProjectVerificationPairLocalModeV1
	pairRaw, err := EncodeProjectVerificationPairPlanV1(pair)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeProjectVerificationSinglePlanV1(pairRaw); !errors.Is(err, ErrProjectVerificationSinglePlanV1) {
		t.Fatal("accepted pair as single", err)
	}
	if _, err := DecodeProjectVerificationPairPlanV1(raw); !errors.Is(err, ErrProjectVerificationPairPlanV1) {
		t.Fatal("accepted single as pair", err)
	}
	pairDigest, err := pair.Digest()
	if err != nil || pairDigest == digest {
		t.Fatal("distinct domains required", err)
	}
	for name, change := range map[string]func(*ProjectVerificationSinglePlanV1){
		"launch":    func(v *ProjectVerificationSinglePlanV1) { v.LaunchID = "other-launch" },
		"workspace": func(v *ProjectVerificationSinglePlanV1) { v.WorkspaceHash = projectVerificationPairTestDigestV1("5") },
		"state":     func(v *ProjectVerificationSinglePlanV1) { v.StateScopeHash = projectVerificationPairTestDigestV1("6") },
		"task":      func(v *ProjectVerificationSinglePlanV1) { v.TaskID = "task_other" },
		"revision":  func(v *ProjectVerificationSinglePlanV1) { v.TaskRevision++ },
		"acceptance": func(v *ProjectVerificationSinglePlanV1) {
			v.AcceptanceDigest = projectVerificationPairTestDigestV1("5")
		},
		"criterion": func(v *ProjectVerificationSinglePlanV1) { v.CriterionID = "other-criterion" },
		"check":     func(v *ProjectVerificationSinglePlanV1) { v.Command.ID = "other-check" },
		"argv": func(v *ProjectVerificationSinglePlanV1) {
			v.Command = projectVerificationPairTestCommandV1(t, v.Command.ID, []string{"/bin/cat", "src/a.txt"})
		},
		"commit": func(v *ProjectVerificationSinglePlanV1) { v.Baseline.Base = strings.Repeat("c", 40) },
		"tree":   func(v *ProjectVerificationSinglePlanV1) { v.Baseline.Tree = strings.Repeat("c", 40) },
		"observation": func(v *ProjectVerificationSinglePlanV1) {
			v.Baseline.Observation = projectVerificationPairTestDigestV1("5")
		},
		"config": func(v *ProjectVerificationSinglePlanV1) {
			v.Baseline.ConfigFingerprint = projectVerificationPairTestDigestV1("6")
		},
		"protected": func(v *ProjectVerificationSinglePlanV1) {
			v.Baseline.ProtectedDigest = projectVerificationPairTestDigestV1("6")
		},
		"image":  func(v *ProjectVerificationSinglePlanV1) { v.Program.ImageID = projectVerificationPairTestDigestV1("7") },
		"socket": func(v *ProjectVerificationSinglePlanV1) { v.Program.DockerSocketInode++ },
		"file":   func(v *ProjectVerificationSinglePlanV1) { v.Files[0].SHA256 = projectVerificationPairTestDigestV1("8") },
	} {
		t.Run(name, func(t *testing.T) {
			candidate := projectVerificationSingleTestPlanV1(t)
			change(&candidate)
			got, err := candidate.Digest()
			if err != nil || got == digest {
				t.Fatal("review digest did not pin", name, err)
			}
		})
	}
}

func TestProjectVerificationSinglePlanV1InvalidDeclarations(t *testing.T) {
	for name, change := range map[string]func(*ProjectVerificationSinglePlanV1){
		"version":         func(p *ProjectVerificationSinglePlanV1) { p.Version++ },
		"pair-mode":       func(p *ProjectVerificationSinglePlanV1) { p.Mode = ProjectVerificationPairLocalModeV1 },
		"narrow-scope":    func(p *ProjectVerificationSinglePlanV1) { p.ReadScope = "only-pinned-files" },
		"launch":          func(p *ProjectVerificationSinglePlanV1) { p.LaunchID = "../bad" },
		"workspace":       func(p *ProjectVerificationSinglePlanV1) { p.WorkspaceHash = projectVerificationPairTestDigestV1("0") },
		"state":           func(p *ProjectVerificationSinglePlanV1) { p.StateScopeHash = "" },
		"task":            func(p *ProjectVerificationSinglePlanV1) { p.TaskID = "task_" },
		"revision":        func(p *ProjectVerificationSinglePlanV1) { p.TaskRevision = math.MaxUint64 },
		"acceptance":      func(p *ProjectVerificationSinglePlanV1) { p.AcceptanceDigest = "" },
		"criterion":       func(p *ProjectVerificationSinglePlanV1) { p.CriterionID = "bad/criterion" },
		"criterion-empty": func(p *ProjectVerificationSinglePlanV1) { p.CriterionID = "" },
		"config": func(p *ProjectVerificationSinglePlanV1) {
			p.Baseline.ConfigFingerprint = projectVerificationPairTestDigestV1("A")
		},
		"base":       func(p *ProjectVerificationSinglePlanV1) { p.Baseline.Base = "short" },
		"projection": func(p *ProjectVerificationSinglePlanV1) { p.Baseline.Projection = "all" },
		"image-tag":  func(p *ProjectVerificationSinglePlanV1) { p.Program.ImageID = "alpine:latest" },
		"uid":        func(p *ProjectVerificationSinglePlanV1) { p.Program.UID = 0 },
		"socket-alias": func(p *ProjectVerificationSinglePlanV1) {
			p.Program.DockerSocketPath = "/private/../var/run/docker.sock"
		},
		"commands-cap":    func(p *ProjectVerificationSinglePlanV1) { p.MaxCommands = 2 },
		"missing-command": func(p *ProjectVerificationSinglePlanV1) { p.Command = contract.VerificationCommandSpec{} },
		"unapproved-shell": func(p *ProjectVerificationSinglePlanV1) {
			p.Command = projectVerificationPairTestCommandV1(t, "check-a", []string{"/bin/sh", "-c", "echo x"})
		},
		"unknown-arguments": func(p *ProjectVerificationSinglePlanV1) {
			p.Command.Arguments = json.RawMessage(`{"argv":["/bin/cat","src/a.txt"],"extra":true}`)
		},
		"missing-files": func(p *ProjectVerificationSinglePlanV1) { p.Files = nil },
		"file-order":    func(p *ProjectVerificationSinglePlanV1) { p.Files[0], p.Files[1] = p.Files[1], p.Files[0] },
		"case-alias":    func(p *ProjectVerificationSinglePlanV1) { p.Files[0].Path = "SRC/B.TXT" },
		"protected":     func(p *ProjectVerificationSinglePlanV1) { p.Files[0].Path = ".env.local" },
		"traversal":     func(p *ProjectVerificationSinglePlanV1) { p.Files[0].Path = "../a.txt" },
		"mode":          func(p *ProjectVerificationSinglePlanV1) { p.Files[0].Mode = "120000" },
		"file-size":     func(p *ProjectVerificationSinglePlanV1) { p.Files[0].Bytes++ },
	} {
		t.Run(name, func(t *testing.T) {
			p := projectVerificationSingleTestPlanV1(t)
			change(&p)
			if err := p.Validate(); !errors.Is(err, ErrProjectVerificationSinglePlanV1) {
				t.Fatal("invalid single declaration accepted", err)
			}
			if _, err := p.Digest(); !errors.Is(err, ErrProjectVerificationSinglePlanV1) {
				t.Fatal("invalid single digest accepted", err)
			}
		})
	}
}

func TestProjectVerificationSinglePlanV1RejectsNoncanonicalRaw(t *testing.T) {
	raw, err := EncodeProjectVerificationSinglePlanV1(projectVerificationSingleTestPlanV1(t))
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string][]byte{
		"whitespace":  append([]byte(" "), raw...),
		"duplicate":   bytes.Replace(raw, []byte(`"max_commands":1`), []byte(`"max_commands":1,"max_commands":1`), 1),
		"null-single": bytes.Replace(raw, []byte(`"command":{`), []byte(`"Command":{`), 1),
		"pair-field":  bytes.Replace(raw, []byte(`"command":{`), []byte(`"commands":{`), 1),
		"unknown":     append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"authorization":true}`)...),
		"too-large":   bytes.Repeat([]byte(" "), ProjectVerificationSingleMaxPlanBytesV1+1),
	} {
		t.Run(name, func(t *testing.T) {
			if bytes.Equal(change, raw) {
				t.Fatal("mutation not applied")
			}
			if _, err := DecodeProjectVerificationSinglePlanV1(change); !errors.Is(err, ErrProjectVerificationSinglePlanV1) {
				t.Fatal("invalid raw accepted", err)
			}
		})
	}
}
