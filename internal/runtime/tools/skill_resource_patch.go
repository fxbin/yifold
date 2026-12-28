package tools

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/ports"
)

// SkillStageResolver only resolves the host's exact active source bytes and
// current physical identity. It grants no write or execution permission.
type SkillStageResolver func(contract.SkillResourceStageSelector) ([]byte, string, error)

type skillStagePatchArgs struct {
	Path           string                              `json:"path"`
	Mode           string                              `json:"mode"`
	ExpectedSHA256 string                              `json:"expected_sha256"`
	Resource       contract.SkillResourceStageSelector `json:"skill_resource"`
}

var skillStageName = regexp.MustCompile("^[a-z0-9]+(-[a-z0-9]+)*$")

func stageArgError() error {
	return &contract.PatchArgumentsError{Mode: contract.SkillResourceStageMode, Message: "invalid exact skill resource selector or target"}
}
func stageExactMembers(raw json.RawMessage, keys ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != len(keys) {
		return false
	}
	for _, key := range keys {
		v, ok := fields[key]
		if !ok || string(v) == "null" {
			return false
		}
	}
	return true
}
func parseSkillStageArgs(raw json.RawMessage) (skillStagePatchArgs, error) {
	var q skillStagePatchArgs
	if len(raw) > 4096 {
		return q, stageArgError()
	}
	canonical, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil || !stageExactMembers(canonical, "path", "mode", "expected_sha256", "skill_resource") {
		return q, stageArgError()
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(canonical, &fields) != nil || !stageExactMembers(fields["skill_resource"], "name", "source_digest", "skill_sha256", "path", "sha256", "bytes") || json.Unmarshal(canonical, &q) != nil {
		return q, stageArgError()
	}
	r := q.Resource
	if q.Mode != contract.SkillResourceStageMode || q.ExpectedSHA256 != "absent" || len(r.Name) > 64 || !skillStageName.MatchString(r.Name) ||
		!contract.ValidEvidenceDigest(r.SourceDigest) || !contract.ValidEvidenceDigest(r.SkillSHA256) || !contract.ValidEvidenceDigest(r.SHA256) ||
		r.Bytes < 1 || r.Bytes > 64*1024 || strings.EqualFold(r.Path, "SKILL.md") || q.Path != "skill-material/"+r.Name+"/"+r.Path || !validateSkillStagePath(q.Path) {
		return skillStagePatchArgs{}, stageArgError()
	}
	return q, nil
}

func skillStagePatchSpec(spec ports.ToolSpec) ports.ToolSpec {
	var root map[string]json.RawMessage
	var props map[string]json.RawMessage
	if json.Unmarshal(spec.Parameters, &root) != nil || json.Unmarshal(root["properties"], &props) != nil {
		return spec
	}
	props["mode"] = json.RawMessage(`{"type":"string","enum":["create","update","delete","create_from_skill_resource"]}`)
	props["skill_resource"] = json.RawMessage(`{"type":"object","additionalProperties":false,"required":["name","source_digest","skill_sha256","path","sha256","bytes"],"properties":{"name":{"type":"string"},"source_digest":{"type":"string"},"skill_sha256":{"type":"string"},"path":{"type":"string"},"sha256":{"type":"string"},"bytes":{"type":"integer","minimum":1,"maximum":65536}}}`)
	root["properties"], _ = json.Marshal(props)
	spec.Parameters, _ = json.Marshal(root)
	spec.Description += " For an already loaded exact ordinary external Skill resource only, create_from_skill_resource copies the original safe text bytes to a new literal path skill-material/<name>/<resource-path>. Supply exactly path, mode, expected_sha256=absent and skill_resource with name/source_digest/skill_sha256/path/sha256/bytes from its active manifest. Omit content and replacements. Existing parent directories required. One independent write approval; never executes or installs it."
	return spec
}

func (tool ApplyPatch) planSkillStage(raw json.RawMessage) (PatchPlan, *skillStageTarget, error) {
	if tool.SkillStage == nil {
		return PatchPlan{}, nil, stageArgError()
	}
	q, e := parseSkillStageArgs(raw)
	if e != nil {
		return PatchPlan{}, nil, e
	}
	target, e := openSkillStageTarget(tool.Workspace, q.Path)
	if e != nil {
		return PatchPlan{}, nil, stageArgError()
	}
	failed := func() (PatchPlan, *skillStageTarget, error) { target.close(); return PatchPlan{}, nil, stageArgError() }
	content, source, e := tool.SkillStage(q.Resource)
	if e != nil || int64(len(content)) != q.Resource.Bytes || sha256Reference(content) != q.Resource.SHA256 || !contract.ValidEvidenceDigest(source) || !target.current() || !target.absent() {
		return failed()
	}
	binding, e := canonicaljson.Fingerprint("yifold-skill-stage-approval-binding-v1", struct {
		Request skillStagePatchArgs `json:"request"`
		Source  string              `json:"source_identity"`
		Target  string              `json:"target_identity"`
	}{q, source, target.identityDigest()})
	if e != nil || !contract.ValidEvidenceDigest(binding) || !contract.ValidEvidenceDigest(target.identityDigest()) {
		return failed()
	}
	return PatchPlan{Path: q.Path, Mode: q.Mode, BeforeHash: "absent", AfterHash: q.Resource.SHA256, After: content, ExecutionBinding: binding}, target, nil
}

func (tool ApplyPatch) executeSkillStage(ctx context.Context, raw json.RawMessage, binding string) contract.ToolResult {
	if !contract.ValidEvidenceDigest(binding) {
		return contract.ToolFailure("authorized_execution_unavailable", "exact staging binding required")
	}
	plan, target, e := tool.planSkillStage(raw)
	if e != nil || target == nil {
		return contract.ToolFailure("stale_precondition", "staging source or target changed")
	}
	defer target.close()
	if plan.ExecutionBinding != binding {
		return contract.ToolFailure("stale_precondition", "staging source or target identity changed")
	}
	// Re-observe the exact source and parent immediately before publication. A
	// different source cannot replace an already approved resource.
	e = target.publish(ctx, plan.After, plan.AfterHash, skillStagePublishOps{
		link: skillStageLink,
		sync: syncSkillStageDir,
		validate: func() bool {
			fresh, other, e := tool.planSkillStage(raw)
			if other != nil {
				other.close()
			}
			return e == nil && fresh.ExecutionBinding == binding
		},
	})
	if errors.Is(e, errSkillStageUnconfirmed) {
		return contract.ToolFailure(contract.CodeWorkspacePublicationUnconfirmed, "skill resource publication unconfirmed")
	}
	if e != nil {
		return contract.ToolFailure("stale_precondition", "skill resource was not published")
	}
	return contract.ToolSuccess(struct {
		Path       string `json:"path"`
		BeforeHash string `json:"before_hash"`
		AfterHash  string `json:"after_hash"`
	}{plan.Path, plan.BeforeHash, plan.AfterHash}, "staged "+plan.Path, int64(len(plan.After)), plan.AfterHash, false)
}

// SkillStageRegistry exposes an authorized executor only for the scoped static
// registry. No existing tool accepts an arbitrary nonempty execution binding.
type SkillStageRegistry struct {
	*Registry
	patch *ApplyPatch
}

func NewSkillStageRegistry(registry *Registry, patch *ApplyPatch) (*SkillStageRegistry, error) {
	if registry == nil || patch == nil || patch.SkillStage == nil || registry.tools["apply_patch"] != patch {
		return nil, errors.New("invalid staging tool assembly")
	}
	return &SkillStageRegistry{registry, patch}, nil
}
func (*SkillStageRegistry) RequiresAuthorizedExecution() bool { return true }
func (r *SkillStageRegistry) ExecuteWithBinding(ctx context.Context, name string, raw json.RawMessage, binding string) contract.ToolResult {
	if name == "apply_patch" && contract.IsSkillResourceStageMode(raw) {
		return r.patch.executeSkillStage(ctx, raw, binding)
	}
	if binding != "" {
		return contract.ToolFailure("authorized_execution_unavailable", "unexpected execution binding")
	}
	return r.Registry.Execute(ctx, name, raw)
}
