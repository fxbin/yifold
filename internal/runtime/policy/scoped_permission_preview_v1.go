package policy

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/contract"
)

// ScopedPermissionPreviewInputV1 由宿主提供观察材料；不包含可执行许可。
// FixedProgram 只能由冻结验证计划的未来可信装配层提供，不能由模型参数解码。
type ScopedPermissionPreviewInputV1 struct {
	Mode                                  contract.ScopedPermissionModeV1
	Review                                *contract.ScopedPermissionReviewV1
	Subject                               contract.ScopedPermissionSubjectV1
	ScopeKind, ScopeID, ScopeAnchorDigest string
	ScopeRevision                         uint64
	ObservedAt                            time.Time
	Usage                                 contract.ScopedPermissionUsageV1
	FixedProgram                          *contract.ScopedPermissionProgramV1
	ToolName                              string
	Arguments                             json.RawMessage
}

// ScopedPermissionPreviewV1 是风险/审批建议，不是 AuthorizationDecision，不可直接交给工具执行。
// Eligible 表示声明上可进入未来的可信签发及一次消费检查，不表示已签发、已批准或已开始。
type ScopedPermissionPreviewV1 struct {
	ReviewOnly           bool                            `json:"review_only"`
	Mode                 contract.ScopedPermissionModeV1 `json:"mode"`
	BaseEffect           contract.AuthorizationEffect    `json:"base_effect"`
	RiskClass            string                          `json:"risk_class"`
	Recommendation       string                          `json:"recommendation"`
	Reason               string                          `json:"reason"`
	Eligible             bool                            `json:"eligible"`
	ReviewDigest         string                          `json:"review_digest,omitempty"`
	OperationFingerprint string                          `json:"operation_fingerprint,omitempty"`
	PatchBytes           uint64                          `json:"patch_bytes,omitempty"`
	ProgramCount         uint64                          `json:"program_count,omitempty"`
}

// ScopedPermissionProgramArgumentsDigestV1 绑定验证器与现有命令执行器共用的解析后参数。
// P0 仅允许没有自定义环境或凭据引用的固定验证；无网络和实际 runner 仍需单独核验。
func ScopedPermissionProgramArgumentsDigestV1(raw json.RawMessage) (string, error) {
	n, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil {
		return "", contract.ErrScopedPermissionV1
	}
	if !scopedPermissionExactFieldsV1(n, "argv", "cwd", "timeout_ms", "max_output_bytes", "env", "env_refs") {
		return "", contract.ErrScopedPermissionV1
	}
	p, e := contract.ParseExecArguments(n)
	if e != nil || len(p.Env) != 0 || len(p.EnvRefs) != 0 || (p.CWD != "." && !contract.ValidScopedPermissionPathV1(p.CWD)) || !filepath.IsAbs(p.Argv[0]) || filepath.Clean(p.Argv[0]) != p.Argv[0] || !scopedPermissionNoSecretsV1(n) {
		return "", contract.ErrScopedPermissionV1
	}
	// Shells and identity/environment wrappers are not fixed verification in this
	// first risk class even if their text happens to have been reviewed.
	switch strings.ToLower(filepath.Base(p.Argv[0])) {
	case "sh", "bash", "zsh", "fish", "dash", "ksh", "csh", "tcsh", "cmd.exe", "powershell.exe", "pwsh", "env", "sudo", "su", "doas":
		return "", contract.ErrScopedPermissionV1
	}
	return canonicaljson.Fingerprint("yifold-scoped-permission-fixed-arguments-v1", p)
}
func scopedPermissionExactFieldsV1(raw []byte, names ...string) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return false
	}
	for k := range fields {
		found := false
		for _, name := range names {
			if k == name {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func scopedPermissionNoSecretsV1(raw []byte) bool {
	n, e := canonicaljson.NormalizeObjectMembers(raw)
	if e != nil {
		return false
	}
	r, e := canonicaljson.NormalizeObjectMembers(contract.RedactJSON(raw))
	return e == nil && bytes.Equal(n, r)
}

// PreviewScopedPermissionV1 不改变 Gate.Decide 或任何配置；即使声明完全命中，
// 也只返回候选建议。实际执行仍必须经过未来可信授权与持久化消费门。
func (gate *Gate) PreviewScopedPermissionV1(in ScopedPermissionPreviewInputV1) (out ScopedPermissionPreviewV1, err error) {
	mode := in.Mode
	if mode == "" {
		mode = contract.ScopedPermissionReviewModeV1
	}
	out = ScopedPermissionPreviewV1{ReviewOnly: true, Mode: mode, BaseEffect: contract.AuthorizationDeny, RiskClass: "unknown", Recommendation: "deny", Reason: "invalid_request"}
	if gate == nil || !mode.Valid() || len(in.Arguments) == 0 || len(in.Arguments) > 1<<20 {
		return out, contract.ErrScopedPermissionV1
	}
	n, e := canonicaljson.NormalizeObjectMembers(in.Arguments)
	if e != nil || !scopedPermissionNoSecretsV1(n) {
		out.Reason = "unsafe_or_ambiguous_arguments"
		return out, nil
	}
	if gate.Patch == nil && (in.ToolName == "apply_patch" || in.ToolName == "exec_command" || in.ToolName == "delegate_task") {
		out.Reason = "workspace_authority_unavailable"
		return out, nil
	}
	// Planner reads the target; block special files and aliases before invoking
	// it. Also reject case-folded JSON field aliases (encoding/json allows them).
	if in.ToolName == "apply_patch" {
		var p struct {
			Path         string            `json:"path"`
			Replacements []json.RawMessage `json:"replacements"`
		}
		if !scopedPermissionExactFieldsV1(n, "path", "mode", "expected_sha256", "content", "replacements") || json.Unmarshal(n, &p) != nil || !scopedPermissionExactPhysicalPathV1(gate.Patch, p.Path) || !scopedPermissionRegularOrAbsentV1(gate.Patch, p.Path) {
			out.Reason = "patch_path_or_arguments_unproved"
			return out, nil
		}
		for _, replacement := range p.Replacements {
			if !scopedPermissionExactFieldsV1(replacement, "old", "new", "occurrence") {
				out.Reason = "patch_arguments_unproved"
				return out, nil
			}
		}
	}
	// Preserve hard policy denial, including final tool constraints.
	base, e := gate.Decide(in.ToolName, n)
	if e != nil {
		return out, e
	}
	out.BaseEffect = base.Effect
	out.OperationFingerprint = base.Fingerprint
	if base.Effect == Deny {
		out.RiskClass = "blocked"
		out.Reason = "base_policy_denied"
		return out, nil
	}
	if base.Effect != Ask && base.Effect != Allow {
		out.Reason = "unknown_base_policy"
		return out, nil
	}
	switch in.ToolName {
	case "list_files", "read_file", "search_text", "git_status", "git_diff", "git_log", "skill_search", "command_presence", "lsp_diagnostics":
		out.RiskClass = "local_read"
		if base.Effect == Allow {
			out.Recommendation = "read_only"
			out.Reason = "existing_read_policy"
		} else {
			out.Recommendation = "ask"
			out.Reason = "base_policy_asks"
		}
		return out, nil
	case "apply_patch":
		out.RiskClass = "local_mutation"
	case "exec_command":
		if in.FixedProgram != nil {
			out.RiskClass = "fixed_program"
		} else {
			out.RiskClass = "arbitrary_process"
		}
	case "web_fetch", "web_search", "browser":
		out.RiskClass = "external_interaction"
	case "git_commit", "run_tests", "exec_session", "delegate_task", "send_message", "todo", "memory_recall", "skill":
		out.RiskClass = "other_effect"
	default:
		out.RiskClass = "unknown"
	}
	if mode == contract.ScopedPermissionObserveV1 {
		out.Reason = "observe_no_side_effect"
		return out, nil
	}
	out.Recommendation = "ask"
	out.Reason = "manual_review_required"
	if mode == contract.ScopedPermissionReviewModeV1 {
		return out, nil
	}
	// Old allow settings are not proof of a scoped user decision. A future scoped
	// route must enter the native Ask path, even when the old direct policy allows.
	if len(gate.ToolConstraints) != 0 {
		out.Reason = "additional_tool_constraint_requires_manual_review"
		return out, nil
	}
	if base.Effect != Ask {
		out.Reason = "requires_native_ask_boundary"
		return out, nil
	}
	if in.Review == nil || in.Review.Mode != mode || in.Review.Validate() != nil {
		out.Reason = "missing_or_invalid_scope"
		return out, nil
	}
	r := *in.Review
	d, e := r.ReviewDigest()
	if e != nil {
		return out, e
	}
	out.ReviewDigest = d
	if r.ScopeKind != in.ScopeKind || r.ScopeID != in.ScopeID || r.ScopeRevision != in.ScopeRevision || r.ScopeAnchorDigest != in.ScopeAnchorDigest || !r.ContainsSubject(in.Subject) {
		out.Reason = "scope_or_subject_changed"
		return out, nil
	}
	if in.Usage.Revoked || !r.ActiveAt(in.ObservedAt) {
		out.Reason = "scope_expired_or_revoked"
		return out, nil
	}
	switch out.RiskClass {
	case "local_mutation":
		if gate.WriteMode != Ask || base.RuleID != "workspace_write" {
			out.Reason = "nonstandard_patch_policy"
			return out, nil
		}
		if in.Subject.Role != "worker" && in.Subject.Role != "standalone" {
			out.Reason = "wrong_patch_role"
			return out, nil
		}
		var q struct {
			Path         string            `json:"path"`
			Mode         string            `json:"mode"`
			Expected     string            `json:"expected_sha256"`
			Content      *string           `json:"content,omitempty"`
			Replacements []json.RawMessage `json:"replacements,omitempty"`
		}
		if contract.DecodeToolArguments(n, &q) != nil || !r.ContainsPatchPath(in.Subject.RunID, q.Path) || (q.Mode != "create" && q.Mode != "update") || ((q.Mode == "create") != (q.Expected == "absent")) || (!contract.ValidEvidenceDigest(q.Expected) && q.Expected != "absent") {
			out.Reason = "patch_outside_reviewed_scope"
			return out, nil
		}
		if gate.Patch == nil || !scopedPermissionExactPhysicalPathV1(gate.Patch, q.Path) {
			out.Reason = "patch_path_identity_unproved"
			return out, nil
		}
		plan, e := gate.Patch.Plan(n)
		if e != nil || plan.Path != q.Path || plan.Mode != q.Mode || plan.BeforeHash != q.Expected || !contract.ValidEvidenceDigest(plan.AfterHash) || plan.ExecutionBinding != "" || ((q.Mode == "update") != plan.Exists) || patchFingerprint(plan) != base.Fingerprint {
			out.Reason = "patch_plan_changed"
			return out, nil
		}
		if !scopedPermissionExactPhysicalPathV1(gate.Patch, q.Path) {
			out.Reason = "patch_path_changed"
			return out, nil
		}
		// Count the full before/after file footprint, not a model-provided diff size.
		out.PatchBytes = max(1, uint64(len(plan.Before))+uint64(len(plan.After)))
	case "fixed_program":
		if gate.ExecMode != Ask || base.RuleID != "process_execution" {
			out.Reason = "nonstandard_program_policy"
			return out, nil
		}
		p := *in.FixedProgram
		if in.Subject.Role != "program" || p.SubjectRunID != in.Subject.RunID || !r.ContainsProgram(p) {
			out.Reason = "fixed_program_outside_reviewed_scope"
			return out, nil
		}
		a, e := ScopedPermissionProgramArgumentsDigestV1(n)
		if e != nil || a != p.ArgumentsDigest {
			out.Reason = "fixed_program_arguments_changed"
			return out, nil
		}
		args, e := contract.ParseExecArguments(n)
		if e != nil || args.CWD != p.CWD || gate.Patch == nil || (p.CWD != "." && !scopedPermissionExactPhysicalPathV1(gate.Patch, p.CWD)) {
			out.Reason = "fixed_program_cwd_unproved"
			return out, nil
		}
		observed, e := gate.Patch.WorkspaceObservation()
		if e != nil || observed != p.WorkspaceObservation {
			out.Reason = "fixed_program_subject_changed"
			return out, nil
		}
		fixed, e := gate.DecideVerificationWithObservation(n, p.PlanDigest, p.CommandIndex, in.Subject.ConfigFingerprint, p.WorkspaceObservation)
		if e != nil || fixed.Effect != Ask || fixed.Fingerprint == base.Fingerprint {
			out.Reason = "fixed_program_policy_unproved"
			return out, nil
		}
		out.OperationFingerprint = fixed.Fingerprint
		out.ProgramCount = 1
	default:
		out.Reason = "risk_not_eligible_for_scoped_preview"
		return out, nil
	}
	if !r.Budget.CanPreview(in.Usage, out.PatchBytes, out.ProgramCount) {
		out.Reason = "scoped_budget_exhausted"
		return out, nil
	}
	out.Eligible = true
	out.Recommendation = "scoped_candidate"
	out.Reason = "reviewed_low_risk_candidate_requires_live_grant"
	return out, nil
}

// scopedPermissionExactPhysicalPathV1 deliberately rejects aliases, symbolic
// links, case-folded spelling and nonregular targets. It is a read-only preview;
// actual consumption must separately pin the same path and recheck to execution.
func scopedPermissionExactPhysicalPathV1(p PatchAuthority, relative string) bool {
	if !contract.ValidScopedPermissionPathV1(relative) {
		return false
	}
	root := p.WorkspaceRoot()
	abs, rel, e := p.ResolveWorkspace(relative)
	if e != nil || rel != relative || abs != filepath.Join(root, filepath.FromSlash(relative)) {
		return false
	}
	segments := strings.Split(relative, "/")
	cur := root
	for i, s := range segments {
		entries, e := os.ReadDir(cur)
		if e != nil {
			return false
		}
		exact := false
		for _, entry := range entries {
			if entry.Name() == s {
				exact = true
				break
			}
		}
		next := filepath.Join(cur, s)
		info, e := os.Lstat(next)
		if e != nil {
			return i == len(segments)-1 && os.IsNotExist(e) && !exact
		}
		if !exact || info.Mode()&os.ModeSymlink != 0 {
			return false
		}
		if i < len(segments)-1 && !info.IsDir() {
			return false
		}
		if i == len(segments)-1 && !info.IsDir() && !info.Mode().IsRegular() {
			return false
		}
		cur = next
	}
	return true
}

func scopedPermissionRegularOrAbsentV1(p PatchAuthority, relative string) bool {
	abs, _, e := p.ResolveWorkspace(relative)
	if e != nil {
		return false
	}
	info, e := os.Lstat(abs)
	return os.IsNotExist(e) || (e == nil && info.Mode().IsRegular())
}
