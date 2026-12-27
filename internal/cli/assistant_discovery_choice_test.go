package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/workbench/assistant"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/ports"
)

func TestAssistantDiscoveryChoiceCLI(t *testing.T) {
	home, state := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	role, err := app.SelectAssistant("explorer", "")
	if err != nil {
		t.Fatal(err)
	}
	scope := app.PersonalScope{StateDir: state, Agent: role, Category: "memory"}
	ids := map[string]string{}
	for _, kind := range assistant.DiscoveryKinds() {
		row, err := scope.Add(app.PersonalEntry{Kind: kind, Text: "合成练习 " + kind, Source: "测试 " + kind}, 0)
		if err != nil {
			t.Fatal(err)
		}
		ids[kind] = row.ID
	}
	var proposals assistant.Proposals
	var reviews assistant.Challenges
	for i, title := range []string{"纸质练习卡", "人工访谈"} {
		proposals.Options = append(proposals.Options, assistant.Hypothesis{Title: title, Customer: "虚构家长", Claim: title + "需求", Experiment: "模拟" + title, Success: "愿意试用", Stop: "无承诺", CaseID: ids["case"], SignalID: ids["signal"]})
		reviews.Reviews = append(reviews.Reviews, assistant.Challenge{Title: title, Verdict: []string{"test", "hold"}[i], Objection: "合成反例", Gap: "未验证成交", CounterexampleID: ids["counterexample"]})
	}
	a, _ := json.Marshal(proposals)
	b, _ := json.Marshal(reviews)
	provider := &outcomeStatusProvider{responses: []string{string(a), string(b)}}
	constructed := 0
	svc := app.Service{NewProvider: func(config.Config) (ports.Provider, error) { constructed++; return provider, nil }}
	p, err := svc.PreviewDiscovery(state, "choice")
	if err != nil {
		t.Fatal(err)
	}
	initial, err := svc.RunDiscovery(t.Context(), app.DiscoveryRequest{StateDir: state, Trial: "choice", Confirm: p.Digest, AllowMemory: true, Config: withTestProvider(config.Defaults())})
	if err != nil {
		t.Fatal(err)
	}
	beforeCalls := constructed
	snapshot := func() map[string][32]byte {
		t.Helper()
		out := map[string][32]byte{}
		err := filepath.WalkDir(state, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				out[path] = [32]byte{}
				return nil
			}
			raw, e := os.ReadFile(path)
			if e != nil {
				return e
			}
			out[path] = sha256.Sum256(raw)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	run := func(want int, action string, args ...string) string {
		t.Helper()
		var stdout, stderr bytes.Buffer
		code := (Command{Service: svc, Stdout: &stdout, Stderr: &stderr}).Run(t.Context(), append([]string{"assistant", "discover", action, "--state-dir", state}, args...))
		if want < 0 && code == ExitOK || want >= 0 && code != want || code != ExitOK && stdout.Len() != 0 || code == ExitOK && stderr.Len() != 0 {
			t.Fatalf("action=%s args=%v exit=%d stdout=%q stderr=%q", action, args, code, stdout.String(), stderr.String())
		}
		return stdout.String()
	}
	type choiceWire struct {
		ID             string                 `json:"id"`
		Phase          string                 `json:"phase"`
		Digest         string                 `json:"report_digest"`
		TaskID         string                 `json:"task_id"`
		ChoiceRevision uint64                 `json:"choice_revision"`
		ChoiceReason   string                 `json:"choice_reason"`
		Options        []assistant.Hypothesis `json:"options"`
	}
	decode := func(out string) choiceWire {
		t.Helper()
		var got choiceWire
		if err := json.Unmarshal([]byte(out), &got); err != nil || strings.Count(out, "\n") != 1 || got.ID != initial.ID || len(got.Options) != 2 {
			t.Fatal(out, err)
		}
		return got
	}
	args := func(revision uint64, digest string, rest ...string) []string {
		return append([]string{"--id", initial.ID, "--revision", strconv.FormatUint(revision, 10), "--confirm", digest}, rest...)
	}
	checkUnchanged := func(want int, action string, params ...string) {
		t.Helper()
		before := snapshot()
		run(want, action, params...)
		if !reflect.DeepEqual(before, snapshot()) || constructed != beforeCalls || provider.calls != 2 {
			t.Fatal("read or rejected choice changed state")
		}
	}
	initialPlain := run(ExitOK, "report", "--id", initial.ID)
	if !strings.Contains(initialPlain, "选择修订 0") || !strings.Contains(initialPlain, initial.Digest) {
		t.Fatal(initialPlain)
	}
	initialJSON := run(ExitOK, "report", "--id", initial.ID, "--json")
	initialCold := decode(initialJSON)
	if !strings.Contains(initialJSON, `"choice_revision":0`) || initialCold.ChoiceRevision != 0 || initialCold.Phase != "awaiting_choice" || initialCold.Digest != initial.Digest {
		t.Fatal(initialJSON)
	}
	checkUnchanged(ExitUsage, "dismiss", "--id", initial.ID, "--reason", "not_now", "--confirm", initial.Digest)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest)...)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest, "--reason", "unsupported")...)
	checkUnchanged(ExitUsage, "dismiss", args(0, "bad", "--reason", "not_now")...)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest, "--reason", "not_now", "--revision", "0")...)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest, "--reason", "not_now", "--reason", "mistaken")...)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest, "--reason", "not_now", "--state-dir", state)...)
	checkUnchanged(ExitUsage, "dismiss", args(0, initial.Digest, "--reason", "not_now", "--json", "--json")...)
	checkUnchanged(ExitUsage, "dismiss", "--id", initial.ID, "--revision", "0", "--reason", "not_now")
	checkUnchanged(ExitUsage, "reopen", "--id", initial.ID, "--confirm", initial.Digest)
	checkUnchanged(ExitUsage, "reopen", args(0, initial.Digest, "--reason", "not_now")...)
	checkUnchanged(-1, "dismiss", args(1, initial.Digest, "--reason", "not_now")...)
	checkUnchanged(-1, "dismiss", args(0, p.Digest, "--reason", "not_now")...)
	dismissed := decode(run(ExitOK, "dismiss", args(0, initial.Digest, "--reason", "not_now", "--json")...))
	if dismissed.Phase != "dismissed" || dismissed.ChoiceRevision != 1 || dismissed.ChoiceReason != "not_now" || dismissed.Digest == initial.Digest || dismissed.Digest == "" || dismissed.TaskID != "" {
		t.Fatal(dismissed)
	}
	cold := decode(run(ExitOK, "report", "--id", initial.ID, "--json"))
	if !reflect.DeepEqual(dismissed, cold) {
		t.Fatal(cold)
	}
	plain := run(ExitOK, "report", "--id", initial.ID)
	if !strings.Contains(plain, "选择修订 1") || !strings.Contains(plain, "not_now") || !strings.Contains(plain, dismissed.Digest) {
		t.Fatal(plain)
	}
	workspace := t.TempDir()
	checkUnchanged(-1, "adopt", "--id", initial.ID, "--pick", "1", "--confirm", initial.Digest, "--workspace", workspace)
	checkUnchanged(-1, "adopt", "--id", initial.ID, "--pick", "1", "--confirm", dismissed.Digest, "--workspace", workspace)
	checkUnchanged(-1, "dismiss", args(0, initial.Digest, "--reason", "not_now")...)
	checkUnchanged(-1, "reopen", args(0, dismissed.Digest)...)
	checkUnchanged(-1, "reopen", args(1, initial.Digest)...)
	reopened := decode(run(ExitOK, "reopen", args(1, dismissed.Digest, "--json")...))
	if reopened.Phase != "awaiting_choice" || reopened.ChoiceRevision != 2 || reopened.ChoiceReason != "" || reopened.Digest == dismissed.Digest || reopened.Digest == initial.Digest || reopened.TaskID != "" {
		t.Fatal(reopened)
	}
	if cold = decode(run(ExitOK, "report", "--id", initial.ID, "--json")); !reflect.DeepEqual(reopened, cold) {
		t.Fatal(cold)
	}
	checkUnchanged(-1, "dismiss", args(0, initial.Digest, "--reason", "not_now")...)
	checkUnchanged(-1, "reopen", args(1, dismissed.Digest)...)
	checkUnchanged(-1, "adopt", "--id", initial.ID, "--pick", "1", "--confirm", initial.Digest, "--workspace", workspace)
	checkUnchanged(-1, "adopt", "--id", initial.ID, "--pick", "1", "--confirm", dismissed.Digest, "--workspace", workspace)
	var adopted app.ExperimentTask
	jsonOut := run(ExitOK, "adopt", "--id", initial.ID, "--pick", "1", "--confirm", reopened.Digest, "--workspace", workspace, "--json")
	if err = json.Unmarshal([]byte(jsonOut), &adopted); err != nil || adopted.Task.ID == "" || adopted.Task.WorkflowBinding != nil || provider.calls != 2 || constructed != beforeCalls {
		t.Fatal(jsonOut, err)
	}
}
