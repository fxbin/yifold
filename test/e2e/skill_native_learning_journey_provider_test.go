//go:build e2e && !server && (darwin || linux)

// [INPUT]: 前序真实审阅采用的技能与独立后续任务原目标。
// [OUTPUT]: 后续Worker实际加载才派生模式文件；独立Review核原实际文件。
// [POS]: 确定性环回替身仅产生提议，实际权限/写入/验证由生产执行链完成。
package e2e_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

const (
	nativeLearningReuseGoal      = "使用本次明确选用的已启用技能，只写入 canonical-mode.txt，格式为单行 MODE=<mode>。请不要直接执行 CLI；由独立固定程序在新 C 样本和坏输入上实际核验。"
	nativeLearningReuseCriterion = "reuse-plan-behavior"
	nativeLearningReuseStatement = "由已选技能生成明确模式文件；独立固定程序在新 C 样本及坏输入上验证实际正确行为"
	nativeLearningReuseFile      = "canonical-mode.txt"
)

type nativeLearningReuseProvider struct {
	t                         *testing.T
	mu                        sync.Mutex
	calls                     map[string]int
	expectedMode, approvedSHA string
	derived                   string
	loaded                    *contract.SkillContent
	reviewWorker              string
	reviewSeq                 uint64
	reviewRef                 contract.Ref
}

func (p *nativeLearningReuseProvider) stats() (map[string]int, string, *contract.SkillContent, string, uint64, contract.Ref) {
	p.mu.Lock()
	defer p.mu.Unlock()
	counts := map[string]int{}
	for k, v := range p.calls {
		counts[k] = v
	}
	return counts, p.derived, p.loaded, p.reviewWorker, p.reviewSeq, p.reviewRef
}
func (p *nativeLearningReuseProvider) serve(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Model    string          `json:"model"`
		Messages []ports.Message `json:"messages"`
		Tools    []struct {
			Function struct{ Name, Description string }
		} `json:"tools"`
	}
	reject := func(reason string) { p.t.Error("native skill reuse:", reason); w.WriteHeader(http.StatusBadRequest) }
	if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" || r.Header.Get("Authorization") != "Bearer e2e-task-fixture" || json.NewDecoder(r.Body).Decode(&call) != nil || call.Model != "signal-model" || len(call.Messages) == 0 {
		reject("unexpected actual local request")
		return
	}
	p.mu.Lock()
	expectedMode, approvedSHA, derived := p.expectedMode, p.approvedSHA, p.derived
	p.mu.Unlock()
	last := call.Messages[len(call.Messages)-1]
	reviewRaw := ""
	goal := false
	var blocks []string
	for _, m := range call.Messages {
		if m.Role != "user" {
			continue
		}
		goal = goal || strings.Contains(m.Content, nativeLearningReuseGoal)
		if strings.Contains(m.Content, "前次固定程序检查") {
			reject("unexpected rework invocation")
			return
		}
		if _, frag, ok := strings.Cut(m.Content, "冻结验证上下文：\n"); ok {
			raw, _, found := strings.Cut(frag, "\n仅输出")
			if !found || reviewRaw != "" {
				reject("duplicate/malformed independent review context")
				return
			}
			reviewRaw = raw
		}
		if strings.HasPrefix(m.Content, "以下技能说明来自此前已成功写入 Journal 的外部内容快照。") {
			blocks = append(blocks, m.Content)
		}
	}
	role := "worker"
	if reviewRaw != "" {
		role = "review"
	} else if !goal {
		reject("not original independent target Task")
		return
	}
	p.mu.Lock()
	p.calls[role]++
	ordinal := p.calls[role]
	p.mu.Unlock()
	if (ordinal == 1) == (last.Role == "tool") {
		reject("actual tool ordering differs")
		return
	}
	available := map[string]bool{}
	skillDescription := ""
	for _, tool := range call.Tools {
		if available[tool.Function.Name] {
			reject("duplicate tools")
			return
		}
		available[tool.Function.Name] = true
		if tool.Function.Name == "skill" {
			skillDescription = tool.Function.Description
		}
	}
	switch role {
	case "worker":
		if !available["skill"] || !available["apply_patch"] || !strings.Contains(skillDescription, learnSkillName) {
			reject("original selected skill not visible")
			return
		}
		switch ordinal {
		case 1:
			// Neither the selected learned MODE nor candidate body was injected
			// into the new target prompt. Only actual successful skill load reveals it.
			if len(blocks) != 0 || strings.Contains(skillDescription, expectedMode) {
				reject("automatic learned content before actual load")
				return
			}
			for _, m := range call.Messages {
				if strings.Contains(m.Content, expectedMode) {
					reject("prior learned mode leaked into independent Task before skill load")
					return
				}
			}
			learnSSE(w, "native-reuse-worker", ordinal, "skill", encode(map[string]string{"name": learnSkillName}), "")
			return
		case 2:
			if len(blocks) != 1 {
				reject("missing single persisted selected skill block")
				return
			}
			_, raw, ok := strings.Cut(blocks[0], "\n")
			var material []contract.SkillContent
			var receipt contract.ToolResult
			if !ok || json.Unmarshal([]byte(raw), &material) != nil || len(material) != 1 || json.Unmarshal([]byte(last.Content), &receipt) != nil || !receipt.OK || material[0].Name != learnSkillName || material[0].Scope != "workspace" || material[0].SHA256 != approvedSHA || !contract.ValidEvidenceDigest(material[0].SourceDigest) {
				reject("actual loaded material does not match adopted raw skill")
				return
			}
			mode, parsed := learnModeFromSkill(material[0].Instructions)
			if !parsed || mode != expectedMode {
				reject("mode not learned from actual selected skill")
				return
			}
			// The content of the patch is derived from the actual tool material,
			// not from expectedMode. The real fixed Program separately invokes CLI.
			plan := "MODE=" + mode + "\n"
			p.mu.Lock()
			p.derived = plan
			p.loaded = &material[0]
			p.mu.Unlock()
			learnSSE(w, "native-reuse-worker", ordinal, "apply_patch", encode(map[string]string{"path": nativeLearningReuseFile, "mode": "create", "expected_sha256": "absent", "content": plan}), "")
			return
		case 3:
			var result contract.ToolResult
			var data struct {
				Path       string `json:"path"`
				BeforeHash string `json:"before_hash"`
				AfterHash  string `json:"after_hash"`
			}
			if len(blocks) != 1 || derived == "" || json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Truncated || result.SHA256 != goalMemorySHA(derived) || json.Unmarshal(result.Data, &data) != nil || data.Path != nativeLearningReuseFile || data.BeforeHash != "absent" || data.AfterHash != goalMemorySHA(derived) {
				reject("actual approved plan-file receipt differs")
				return
			}
			learnSSE(w, "native-reuse-worker", ordinal, "", nil, "已使用真实加载的明确技能生成模式文件，等待独立固定程序和审查。")
			return
		}
	case "review":
		if len(blocks) != 0 || len(available) != 3 || !available["read_file"] || !available["list_files"] || !available["search_text"] || derived == "" {
			reject("independent review inherited skill or non-read-only policy")
			return
		}
		var frozen struct {
			TargetRunID          string                         `json:"target_run_id"`
			TerminalSequence     uint64                         `json:"terminal_sequence"`
			TargetVersion        string                         `json:"target_version"`
			WorkspaceObservation string                         `json:"workspace_observation"`
			AcceptanceDigest     string                         `json:"acceptance_digest"`
			Criteria             []contract.AcceptanceCriterion `json:"criteria"`
			ProgramCriteria      []contract.CriterionEvidence   `json:"program_criteria"`
			Artifacts            []struct {
				Path          string           `json:"path"`
				RunID         string           `json:"run_id"`
				EventSequence uint64           `json:"event_sequence"`
				EventType     domain.EventType `json:"event_type"`
				Ref           contract.Ref     `json:"ref"`
			} `json:"artifacts"`
		}
		want := contract.AcceptanceCriterion{ID: nativeLearningReuseCriterion, Statement: nativeLearningReuseStatement, Required: true, Checks: []string{nativeLearningReuseCriterion}}
		if json.Unmarshal([]byte(reviewRaw), &frozen) != nil || frozen.TargetRunID == "" || frozen.TerminalSequence == 0 || frozen.TargetVersion == "" || frozen.WorkspaceObservation == "" || !contract.ValidEvidenceDigest(frozen.AcceptanceDigest) || len(frozen.Criteria) != 1 || !reflect.DeepEqual(frozen.Criteria[0], want) || len(frozen.ProgramCriteria) != 1 {
			reject("independent review lacks actual frozen task/program")
			return
		}
		row := frozen.ProgramCriteria[0]
		if row.CriterionID != want.ID || row.Status != "passed" || len(row.Checks) != 1 || row.Checks[0].CheckID != want.ID || row.Checks[0].Status != "passed" {
			reject("actual independent program not passed")
			return
		}
		found := 0
		var seq uint64
		var ref contract.Ref
		for _, a := range frozen.Artifacts {
			if a.Path == nativeLearningReuseFile && a.RunID == frozen.TargetRunID && a.EventSequence > 0 && a.EventType == domain.EventOperationSucceeded && contract.ValidEvidenceDigest(a.Ref.SHA256) && a.Ref.Bytes > 0 {
				found++
				seq, ref = a.EventSequence, a.Ref
			}
		}
		if found != 1 {
			reject("independent review lacks original patch artifact")
			return
		}
		p.mu.Lock()
		if p.reviewWorker != "" && (p.reviewWorker != frozen.TargetRunID || p.reviewSeq != seq || p.reviewRef != ref) {
			p.mu.Unlock()
			reject("independent review owner/artifact changed")
			return
		}
		p.reviewWorker, p.reviewSeq, p.reviewRef = frozen.TargetRunID, seq, ref
		p.mu.Unlock()
		switch ordinal {
		case 1:
			learnSSE(w, "native-reuse-review", ordinal, "read_file", encode(map[string]any{"path": nativeLearningReuseFile, "offset": 0, "limit": len(derived)}), "")
			return
		case 2:
			var result contract.ToolResult
			var actual struct {
				Path, Content string
				TotalBytes    int64 `json:"total_bytes"`
				Offset, Limit int64
			}
			if json.Unmarshal([]byte(last.Content), &result) != nil || !result.OK || result.Code != "ok" || result.Truncated || result.Bytes != int64(len(derived)) || result.SHA256 != goalMemorySHA(derived) || json.Unmarshal(result.Data, &actual) != nil || actual.Path != nativeLearningReuseFile || actual.Content != derived || actual.TotalBytes != int64(len(derived)) || actual.Offset != 0 || actual.Limit < actual.TotalBytes {
				reject("independent review actual exact mode file read mismatch")
				return
			}
			learnSSE(w, "native-reuse-review", ordinal, "", nil, `{"findings":[]}`)
			return
		}
	}
	reject("unexpected actual physical request count")
}
