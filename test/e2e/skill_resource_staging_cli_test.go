//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestSkillResourceStagingActualCLI(t *testing.T) {
	binary := buildYiFoldBinary(t)
	for _, arm := range []string{"legacy", "exact", "source-replaced", "target-parent-replaced", "target-arrived"} {
		t.Run(arm, func(t *testing.T) {
			home, ws, state, external := subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t), subcommandPhysicalB97(t)
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			t.Setenv("YIFOLD_HOME", filepath.Join(home, ".yifold"))
			t.Setenv("YIFOLD_E2E_SIGNAL_KEY", "e2e-task-fixture")
			const name = "fixture-external-resource"
			const rel = "scripts/normalize.awk"
			const target = "skill-material/" + name + "/" + rel
			main := []byte("---\nname: " + name + "\ndescription: Fixture exact external resource normalization\n---\nUse the bounded fixture text data.\n")
			script := []byte("{ print toupper($0) }\n# EXACT_STAGED_BYTES_101 \n")
			pkg := filepath.Join(external, name)
			src := filepath.Join(pkg, rel)
			dst := filepath.Join(ws, target)
			for _, d := range []string{filepath.Dir(src), filepath.Dir(dst)} {
				if e := os.MkdirAll(d, 0700); e != nil {
					t.Fatal(e)
				}
			}
			for p, b := range map[string][]byte{filepath.Join(pkg, "SKILL.md"): main, src: script, filepath.Join(ws, "sample.txt"): []byte("alpha\nbeta\n")} {
				if e := os.WriteFile(p, b, 0600); e != nil {
					t.Fatal(e)
				}
			}
			q := contract.SkillResourceStageSelector{Name: name, SourceDigest: goalMemorySHA(pkg), SkillSHA256: goalMemorySHA(string(main)), Path: rel, SHA256: goalMemorySHA(string(script)), Bytes: int64(len(script))}
			args := encode(map[string]any{"path": target, "mode": contract.SkillResourceStageMode, "expected_sha256": "absent", "skill_resource": q})
			var hits atomic.Int32
			provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				reject := func(why string) { t.Error(why); w.WriteHeader(http.StatusBadRequest) }
				var in struct {
					Model    string          `json:"model"`
					Messages []ports.Message `json:"messages"`
					Tools    []struct {
						Function struct {
							Name       string
							Parameters json.RawMessage
						}
					} `json:"tools"`
				}
				if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&in) != nil || in.Model != "signal-model" || len(in.Messages) == 0 {
					reject("invalid fixture request")
					return
				}
				stageSpec, delegate := false, false
				for _, tool := range in.Tools {
					if tool.Function.Name == "apply_patch" {
						stageSpec = bytes.Contains(tool.Function.Parameters, []byte(contract.SkillResourceStageMode))
					}
					if tool.Function.Name == "delegate_task" {
						delegate = true
					}
				}
				if stageSpec != (arm != "legacy") || arm != "legacy" && delegate {
					reject("wrong scoped tool spec")
					return
				}
				for _, m := range in.Messages {
					if strings.Contains(m.Content, "EXACT_STAGED_BYTES_101") || strings.Contains(m.Content, external) {
						reject("raw resource/source path entered model")
						return
					}
				}
				n := int(hits.Add(1))
				last := in.Messages[len(in.Messages)-1]
				var result contract.ToolResult
				if n > 1 && (last.Role != "tool" || json.Unmarshal([]byte(last.Content), &result) != nil) {
					reject("missing exact original result")
					return
				}
				switch n {
				case 1:
					learnSSE(w, "stage", n, "skill_search", encode(map[string]any{"query": "fixture external resource normalization", "limit": 4}), "")
				case 2:
					if !result.OK || !bytes.Contains(result.Data, []byte(name)) {
						reject("no actual exact discovery")
						return
					}
					learnSSE(w, "stage", n, "skill", encode(map[string]string{"name": name}), "")
				case 3:
					found := false
					for _, m := range in.Messages {
						found = found || strings.Contains(m.Content, "Use the bounded fixture text data.")
					}
					if !found || !result.OK {
						reject("original active skill missing")
						return
					}
					learnSSE(w, "stage", n, "apply_patch", args, "")
				case 4:
					if arm != "exact" {
						if result.OK {
							reject("unapproved stale/legacy proposal succeeded")
							return
						}
						learnSSE(w, "stage", n, "", nil, "Stopped without copying.")
						return
					}
					var data struct {
						Path       string
						BeforeHash string `json:"before_hash"`
						AfterHash  string `json:"after_hash"`
					}
					if !result.OK || result.SHA256 != q.SHA256 || result.Bytes != q.Bytes || json.Unmarshal(result.Data, &data) != nil || data.Path != target || data.BeforeHash != "absent" || data.AfterHash != q.SHA256 {
						reject("missing actual exact staged receipt")
						return
					}
					learnSSE(w, "stage", n, "exec_command", encode(map[string]any{"argv": []string{"awk", "-f", target, "sample.txt"}, "cwd": "."}), "")
				case 5:
					var data learnExecResult
					if arm != "exact" || !result.OK || json.Unmarshal(result.Data, &data) != nil || data.ExitCode != 0 || data.Stdout != "ALPHA\nBETA\n" || !reflect.DeepEqual(data.Argv, []string{"awk", "-f", target, "sample.txt"}) {
						reject("missing actual separate execution oracle")
						return
					}
					learnSSE(w, "stage", n, "", nil, "Fixed independent sample passed.")
				default:
					reject("unexpected retry or model call")
				}
			}))
			defer provider.Close()
			cp := filepath.Join(home, "stage.yaml")
			text := baseSignalConfig(provider.URL) + "\npolicy:\n  write: allow\n  exec: ask\nskills:\n  enabled: true\n  deferred_discovery: true\n  extra_dirs: [" + fmt.Sprintf("%q", external) + "]\n"
			if arm != "legacy" {
				text += "  materialize_resources: true\n"
			}
			if e := os.WriteFile(cp, []byte(text), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(cp, config.Overrides{})
			if e != nil {
				t.Fatal(e)
			}
			f := subcommandCLIEnvB97{t, binary, home, ws}
			action := func(cmd string, rest ...string) []string {
				return append([]string{cmd, "--workspace", ws, "--state-dir", state, "--config", cp, "--json"}, rest...)
			}
			want := cli.ExitApproval
			if arm == "legacy" {
				want = cli.ExitOK
			}
			f.require(want, true, action("run", "Find exact external fixture resource; use ordinary independent approvals.")...)
			svc := app.Service{}
			runs, e := svc.ListRuns(t.Context(), ws, state, cfg)
			if e != nil || len(runs) != 1 {
				t.Fatal("actual original run unavailable", e)
			}
			id := runs[0].ID
			cold := func() app.InspectResult {
				t.Helper()
				v, e := svc.Inspect(t.Context(), ws, state, cfg, id, true)
				if e != nil || v.Projection.ID != id {
					t.Fatal("cold original missing", e)
				}
				return v
			}
			original := cold()
			if _, e := os.Lstat(dst); !os.IsNotExist(e) {
				t.Fatal("before stage approval wrote target")
			}
			if arm == "legacy" {
				if hits.Load() != 4 || original.Projection.State != domain.RunCompleted {
					t.Fatal("old default unsupported mode not rejected")
				}
				return
			}
			ask := original.Projection.PendingApproval
			if ask == nil || !contract.ValidEvidenceDigest(ask.Fingerprint) || hits.Load() != 3 {
				t.Fatal("exact stage did not wait for human Ask")
			}
			wrong := "sha256:" + strings.Repeat("f", 64)
			if wrong == ask.Fingerprint {
				wrong = "sha256:" + strings.Repeat("e", 64)
			}
			f.require(cli.ExitFailed, true, action("resume", string(id), "--approve", wrong)...)
			if !reflect.DeepEqual(original.Events, cold().Events) || hits.Load() != 3 {
				t.Fatal("wrong approval changed exact original")
			}
			switch arm {
			case "source-replaced":
				moved := src + "-original"
				if e := os.Rename(src, moved); e != nil {
					t.Fatal(e)
				}
				if e := os.WriteFile(src, script, 0600); e != nil {
					t.Fatal(e)
				}
			case "target-parent-replaced":
				dir := filepath.Dir(dst)
				if e := os.Rename(dir, dir+"-original"); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(dir, 0700); e != nil {
					t.Fatal(e)
				}
			case "target-arrived":
				if e := os.WriteFile(dst, []byte("operator sentinel"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			want = cli.ExitOK
			if arm == "exact" {
				want = cli.ExitApproval
			}
			f.require(want, true, action("resume", string(id), "--approve", ask.Fingerprint)...)
			after := cold()
			if arm != "exact" {
				if hits.Load() != 4 || after.Projection.State != domain.RunCompleted {
					t.Fatal("stale operation did not stop")
				}
				if arm == "target-arrived" {
					if b, e := os.ReadFile(dst); e != nil || string(b) != "operator sentinel" {
						t.Fatal("arrived target changed", e)
					}
				} else if _, e := os.Lstat(dst); !os.IsNotExist(e) {
					t.Fatal("stale original copied")
				}
				for _, ev := range after.Events {
					if ev.OperationID != nil && *ev.OperationID == ask.OperationID && ev.Type == domain.EventOperationStarted {
						t.Fatal("stale original actually dispatched")
					}
				}
				return
			}
			execAsk := after.Projection.PendingApproval
			if execAsk == nil || execAsk.OperationID == ask.OperationID || execAsk.Fingerprint == ask.Fingerprint || hits.Load() != 4 {
				t.Fatal("no separate execution Ask")
			}
			b, e := os.ReadFile(dst)
			info, ie := os.Lstat(dst)
			if e != nil || ie != nil || !bytes.Equal(b, script) || info.Mode().Perm() != 0600 {
				t.Fatal("wrong staged physical bytes/mode", e)
			}
			f.require(cli.ExitFailed, true, action("resume", string(id), "--approve", ask.Fingerprint)...)
			if !reflect.DeepEqual(after.Events, cold().Events) || hits.Load() != 4 {
				t.Fatal("staging grant reused for execution")
			}
			f.require(cli.ExitOK, true, action("resume", string(id), "--approve", execAsk.Fingerprint)...)
			done := cold()
			if done.Projection.State != domain.RunCompleted || hits.Load() != 5 {
				t.Fatal("final original not completed")
			}
			stageStarts, stageEnds, execStarts, execEnds, grants := 0, 0, 0, 0, 0
			for _, ev := range done.Events {
				if bytes.Contains(ev.Payload, []byte("EXACT_STAGED_BYTES_101")) || bytes.Contains(ev.Payload, []byte(external)) {
					t.Fatal("raw resource or host path persisted in staging flow")
				}
				if ev.Type == domain.EventApprovalGranted {
					grants++
				}
				if ev.OperationID == nil {
					continue
				}
				if *ev.OperationID == ask.OperationID {
					if ev.Type == domain.EventOperationStarted {
						stageStarts++
					}
					if ev.Type == domain.EventOperationSucceeded {
						stageEnds++
					}
				}
				if *ev.OperationID == execAsk.OperationID {
					if ev.Type == domain.EventOperationStarted {
						execStarts++
					}
					if ev.Type == domain.EventOperationSucceeded {
						execEnds++
					}
				}
			}
			if stageStarts != 1 || stageEnds != 1 || execStarts != 1 || execEnds != 1 || grants != 2 {
				t.Fatal("operation count mismatch")
			}
			if original, e := os.ReadFile(src); e != nil || !bytes.Equal(original, script) {
				t.Fatal("source resource changed", e)
			}
			t.Log("actual native source manifest -> stage Ask (write allow) -> cold exact nonexec copy -> distinct exec Ask -> physical sample fixed oracle; two grants, five local requests, one stage and one exec")
		})
	}
}
