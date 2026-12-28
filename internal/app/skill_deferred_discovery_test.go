package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

func TestDeferredSkillDiscoveryActualLoopback(t *testing.T) {
	home, workspace, state := t.TempDir(), t.TempDir(), t.TempDir()
	for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "AGENT_BASE_URL": "", "AGENT_MODEL": "", "AGENT_API_KEY_ENV": "", "YIFOLD_B88_LOOPBACK_UNUSED_KEY": "", "HTTP_PROXY": "", "HTTPS_PROXY": "", "ALL_PROXY": "", "http_proxy": "", "https_proxy": "", "all_proxy": "", "NO_PROXY": "127.0.0.1,localhost"} {
		t.Setenv(k, v)
	}
	const name = "fixture-external-method"
	const body = "SYNTHETIC_SELECTED_METHOD_BODY"
	write := func(root, skill, description, flags, instructions string) string {
		t.Helper()
		dir := filepath.Join(root, skill)
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		raw := fmt.Sprintf("---\nname: %s\ndescription: %s\n%s---\n%s\n", skill, description, flags, instructions)
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	share := filepath.Join(home, ".config", "skillshare", "skills")
	selected := write(share, name, "literal document parser method", "", body)
	native := filepath.Join(workspace, ".agent", "skills")
	write(native, "fixture-hidden-manual", "literal document parser manual", "disable-model-invocation: true\n", "MANUAL_PRIVATE_BODY")
	disabled := write(native, "fixture-hidden-disabled", "literal document parser disabled", "", "DISABLED_PRIVATE_BODY")
	if err := os.WriteFile(filepath.Join(disabled, ".yifold-disabled"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 8; i++ {
		write(share, fmt.Sprintf("unrelated-%d", i), "unrelated fixture", "", "UNRELATED_PRIVATE_BODY")
	}
	marker := filepath.Join(workspace, "unexpected-command")
	if err := os.WriteFile(filepath.Join(workspace, "fixture-cli"), []byte("#!/bin/sh\nprintf unexpected > "+marker+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reject := func(reason string) {
			t.Error(reason)
			http.Error(w, "synthetic fixture rejected", http.StatusBadRequest)
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil || !net.ParseIP(host).IsLoopback() || r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
			reject("unexpected endpoint or credential")
			return
		}
		raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
		var req struct {
			Model    string          `json:"model"`
			Stream   bool            `json:"stream"`
			Messages []ports.Message `json:"messages"`
			Tools    []struct {
				Function struct{ Name, Description string } `json:"function"`
			} `json:"tools"`
		}
		if err != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &req) != nil || req.Model != "synthetic-b88" || !req.Stream || len(req.Messages) == 0 {
			reject("invalid local synthetic request")
			return
		}
		skillSpec, searchSpec := "", ""
		for _, tool := range req.Tools {
			switch tool.Function.Name {
			case "skill":
				skillSpec = tool.Function.Description
			case "skill_search":
				searchSpec = tool.Function.Description
			}
		}
		if skillSpec == "" || searchSpec == "" || len(skillSpec) > 2048 || strings.Contains(skillSpec, name) || strings.Contains(skillSpec, "fixture-hidden") || strings.Contains(skillSpec, "unrelated-") {
			reject("actual model request eagerly loaded catalog or omitted search")
			return
		}
		ordinal := calls.Add(1)
		toolName, args, callID := "", "", ""
		switch ordinal {
		case 1:
			for _, message := range req.Messages {
				if strings.Contains(message.Content, body) || strings.Contains(message.Content, "UNRELATED_PRIVATE_BODY") {
					reject("initial request already contained skill body")
					return
				}
			}
			toolName, args, callID = "skill_search", `{"query":"document parser","limit":4}`, "search-1"
		case 2:
			last := req.Messages[len(req.Messages)-1]
			var result contract.ToolResult
			var report struct {
				Coverage     string                         `json:"coverage"`
				MatchedCount int                            `json:"matched_count"`
				Items        []struct{ Name, Scope string } `json:"items"`
			}
			if last.Role != "tool" || last.ToolCallID != "search-1" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || json.Unmarshal(result.Data, &report) != nil || report.Coverage != "complete" || report.MatchedCount != 1 || len(report.Items) != 1 || report.Items[0].Name != name || report.Items[0].Scope != "skillshare" || strings.Contains(last.Content, home) || strings.Contains(last.Content, body) || strings.Contains(last.Content, "fixture-hidden") {
				reject("bounded metadata did not return the exact available external skill")
				return
			}
			for _, message := range req.Messages {
				if strings.Contains(message.Content, body) {
					reject("search result treated as a loaded skill")
					return
				}
			}
			toolName, args, callID = "skill", `{"name":"fixture-external-method"}`, "load-2"
		case 3:
			found := false
			for _, message := range req.Messages {
				if strings.Contains(message.Content, body) {
					found = true
				}
				if strings.Contains(message.Content, "MANUAL_PRIVATE_BODY") || strings.Contains(message.Content, "DISABLED_PRIVATE_BODY") || strings.Contains(message.Content, "UNRELATED_PRIVATE_BODY") {
					reject("unselected body exposed")
					return
				}
			}
			if !found {
				reject("original successful load snapshot absent from model context")
				return
			}
			toolName, args, callID = "exec_command", `{"argv":["./fixture-cli","--help"]}`, "help-3"
		default:
			reject("runtime passed the explicit process approval gate")
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":%q,\"function\":{\"name\":%q,\"arguments\":%q}}]}}]}\n\n", callID, toolName, args)
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"tool_calls\"}],\"usage\":{\"prompt_tokens\":1,\"completion_tokens\":1,\"total_tokens\":2}}\n\ndata: [DONE]\n\n")
		w.(http.Flusher).Flush()
	}))
	defer srv.Close()
	cfg := withTestProvider(config.Defaults())
	cfg.Provider.BaseURL = srv.URL + "/v1"
	cfg.Provider.Model = "synthetic-b88"
	cfg.Provider.Protocol = config.ProtocolOpenAIChatCompletions
	cfg.Provider.APIKeyEnv = "YIFOLD_B88_LOOPBACK_UNUSED_KEY"
	cfg.Skills = &config.SkillsConfig{Enabled: true, Skillshare: true, DeferredDiscovery: true}
	cfg.Policy.Exec = "ask"
	service := Service{NewProvider: func(configuration config.Config) (ports.Provider, error) {
		if configuration.Provider.BaseURL != cfg.Provider.BaseURL || configuration.Provider.Model != cfg.Provider.Model || configuration.Provider.APIKeyEnv != cfg.Provider.APIKeyEnv {
			return nil, errors.New("unexpected synthetic provider scope")
		}
		return (Service{}).providerWithRequestPolicy(configuration, workspace, refuseBuilderRedirect, true, true)
	}}
	run, err := service.Run(t.Context(), RunOptions{Task: "Find a suitable document parser skill, inspect the selected instructions, then explicitly ask before running fixture help.", Workspace: workspace, StateDir: state, Config: cfg})
	var pending *ports.WaitingApprovalError
	if !errors.As(err, &pending) || pending == nil || run.ID == "" || pending.OperationID == "" || pending.Fingerprint == "" || calls.Load() != 3 {
		t.Fatalf("actual explicit approval boundary missing calls=%d run=%s err=%v", calls.Load(), run.ID, err)
	}
	view, err := service.Inspect(t.Context(), workspace, state, cfg, run.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	successes := map[string]int{}
	started := map[string]int{}
	approval := 0
	for _, e := range view.Events {
		var data struct {
			ToolName        string              `json:"tool_name"`
			Result          contract.ToolResult `json:"result"`
			SideEffectClass string              `json:"side_effect_class"`
		}
		if json.Unmarshal(e.Payload, &data) != nil {
			t.Fatal("journal payload malformed")
		}
		if e.Type == domain.EventOperationStarted {
			started[data.ToolName]++
			if data.ToolName == "skill_search" && data.SideEffectClass != "none" {
				t.Fatal("search treated as process")
			}
		}
		if e.Type == domain.EventOperationSucceeded {
			successes[data.ToolName]++
			if data.ToolName == "skill_search" && strings.Contains(string(data.Result.Data), body) {
				t.Fatal("metadata success included full instructions")
			}
			if data.ToolName == "skill" {
				var content contract.SkillContent
				if json.Unmarshal(data.Result.Data, &content) != nil || content.Name != name || content.Scope != "skillshare" || content.Instructions != body || !contract.ValidEvidenceDigest(content.SHA256) || !contract.ValidEvidenceDigest(content.SourceDigest) {
					t.Fatal("original selected body not persisted under exact source")
				}
			}
		}
		if e.Type == domain.EventApprovalRequested && e.OperationID != nil && *e.OperationID == pending.OperationID {
			approval++
		}
	}
	if started["skill_search"] != 1 || successes["skill_search"] != 1 || started["skill"] != 1 || successes["skill"] != 1 || started["exec_command"] != 0 || approval != 1 {
		t.Fatal("original operation chain not exact", started, successes, approval)
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("unapproved external command executed", err)
	}
	original, err := os.ReadFile(filepath.Join(selected, "SKILL.md"))
	if err != nil || !strings.Contains(string(original), body) || calls.Load() != 3 {
		t.Fatal("candidate changed or extra physical request", err)
	}
	t.Log("actual local SSE 3 requests: metadata search → exact archived skill load → original exec Ask; zero process starts, no real model")
}

// 默认/旧管理配置不增加模型工具；doctor 与同一真实 Boot 的可用能力保持一致。
func TestDeferredSkillDiscoveryActualConfiguredRegistry(t *testing.T) {
	home, workspace := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	const key = "YIFOLD_B88_DOCTOR_SYNTHETIC_KEY"
	t.Setenv(key, "synthetic-fixture-not-real-key")
	name := "fixture-existing"
	dir := filepath.Join(workspace, ".agent", "skills", name)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("---\nname: "+name+"\ndescription: fixture method\n---\nPRIVATE_FIXTURE_BODY\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, fixture := range []struct {
		name            string
		skills          *config.SkillsConfig
		visible, search bool
	}{
		{"default", nil, false, false},
		{"legacy", &config.SkillsConfig{Enabled: true}, true, false},
		{"deferred", &config.SkillsConfig{Enabled: true, DeferredDiscovery: true}, true, true},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			cfg := withTestProvider(config.Defaults())
			cfg.Provider.APIKeyEnv = key
			cfg.Skills = fixture.skills
			service := Service{NewProvider: func(config.Config) (ports.Provider, error) { return finalProvider{}, nil }}
			boot, err := service.assembleBoot(workspace, t.TempDir(), cfg, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer boot.Close()
			skillDescription := ""
			search := false
			for _, tool := range boot.Registry.Specs() {
				switch tool.Name {
				case "skill":
					skillDescription = tool.Description
				case "skill_search":
					search = true
				}
			}
			if (skillDescription != "") != fixture.visible || search != fixture.search || boot.Gate.SkillSearchEnabled != fixture.search {
				t.Fatal("actual boot registered wrong skill surface")
			}
			if fixture.visible && strings.Contains(skillDescription, name) == fixture.search {
				t.Fatal("legacy/lazy descriptor mismatched", fixture.name)
			}
			doc, err := service.Doctor(t.Context(), workspace, t.TempDir(), cfg)
			if err != nil || !doc.ConfigValid {
				t.Fatal("actual doctor capability projection failed", err)
			}
			seenSkill, seenSearch := false, false
			for _, tool := range doc.Capabilities.Tools {
				switch tool.Name {
				case "skill":
					seenSkill = true
				case "skill_search":
					seenSearch = tool.SideEffect == string(contract.SideEffectNone)
				}
			}
			if seenSkill != fixture.visible || seenSearch != fixture.search {
				t.Fatal("doctor diverges effective configured registry", doc.Capabilities.Tools)
			}
		})
	}
}
