package app

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

const skillAuthorAcceptanceStatement = "候选方法经独立固定程序验证新样本正确及坏输入拒绝，且未安装或启用"
const maxSkillAuthorRequests = 64

var skillAuthorOption = regexp.MustCompile(`^--?[A-Za-z][A-Za-z0-9-]{0,63}$`)
var skillAuthorSubcommand = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)

type SkillAuthorDraftQuery struct {
	Learning         SkillLearningQuery `json:"learning"`
	CommandDigest    string             `json:"command_digest"`
	CandidateName    string             `json:"candidate_name"`
	CheckID          string             `json:"check_id"`
	MaxModelRequests uint64             `json:"max_model_requests"`
}

func (q SkillAuthorDraftQuery) Valid() bool {
	return q.Learning.Valid() && contract.ValidEvidenceDigest(q.CommandDigest) && ValidReviewedWorkspaceSkillName(q.CandidateName) && skillCandidateSourceIdentifier(q.CheckID) && q.MaxModelRequests > 0 && q.MaxModelRequests <= maxSkillAuthorRequests
}

type SkillAuthorDraft struct {
	ReviewOnly         bool                                `json:"review_only"`
	CandidateCreated   bool                                `json:"candidate_created"`
	TaskCreated        bool                                `json:"task_created"`
	ReviewDigest       string                              `json:"review_digest"`
	CandidatePath      string                              `json:"candidate_path"`
	ConfigFingerprint  string                              `json:"config_fingerprint"`
	MaxModelRequests   uint64                              `json:"max_model_requests"`
	Definition         TaskDefinition                      `json:"task_definition"`
	ArgumentShape      []string                            `json:"argument_shape"`
	Original           SkillLearningObservation            `json:"original,omitzero"`
	DocumentedPractice *SkillDocumentedPracticeObservation `json:"documented_practice,omitempty"`
	SourceRunID        domain.RunID                        `json:"source_run_id"`
	Source             *AcceptedTaskCriterion              `json:"source,omitempty"`
	SourceScopeDigest  string                              `json:"source_scope_digest"`
	TargetScopeDigest  string                              `json:"target_scope_digest"`
}

// The first literal is only a hint if it is documented in the exact
// observed help output. No CLI grammar is inferred for later argv tokens.
var authorHelpAssignment = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)

func skillAuthorDocumentedOption(help, option string) bool {
	if len(help) == 0 || len(help) > 64<<10 || !skillAuthorOption.MatchString(option) {
		return false
	}
	for _, line := range strings.Split(help, "\n") {
		line = strings.TrimSpace(line)
		if line == option {
			return true
		}
		if strings.HasPrefix(line, option) && len(line) > len(option) && strings.ContainsRune(" \t,=", rune(line[len(option)])) {
			return true
		}
		if label, doc, ok := strings.Cut(line, "="); ok && authorHelpAssignment.MatchString(strings.TrimSpace(label)) && strings.TrimSpace(doc) == option {
			return true
		}
	}
	return false
}

// A first literal subcommand is a hint only if the exact observed root help
// explicitly lists it in an unambiguous generic Commands section. This never
// interprets usage/prose or deeper CLI grammar; unsupported layouts fail closed.
func skillAuthorDocumentedSubcommand(help, name string) bool {
	if len(help) == 0 || len(help) > 64<<10 || !utf8.ValidString(help) || !skillAuthorSubcommand.MatchString(name) {
		return false
	}
	help = strings.ReplaceAll(help, "\r\n", "\n")
	if strings.ContainsFunc(help, func(r rune) bool {
		return (unicode.IsControl(r) && r != '\n' && r != '\t') || unicode.In(r, unicode.Cf, unicode.Bidi_Control) || r == '\u2028' || r == '\u2029'
	}) {
		return false
	}
	heading := func(line string) bool {
		header := strings.ToLower(strings.TrimSuffix(strings.TrimRight(line, " \t"), ":"))
		switch header {
		case "commands", "available commands", "subcommands", "available subcommands", "core commands", "additional commands", "general commands", "other commands", "basic commands", "advanced commands":
			return true
		}
		return false
	}
	section := false
	matches := 0
	for _, line := range strings.Split(help, "\n") {
		if strings.TrimSpace(line) == "" {
			section = false
			continue
		}
		row := strings.TrimLeft(line, " \t")
		if line == row {
			section = heading(line)
			continue
		}
		if !section || len(row) < len(name) || !strings.EqualFold(row[:len(name)], name) {
			continue
		}
		rest := row[len(name):]
		if len(rest) > 0 && ((rest[0] >= 'a' && rest[0] <= 'z') || (rest[0] >= 'A' && rest[0] <= 'Z') || (rest[0] >= '0' && rest[0] <= '9') || rest[0] == '-' || rest[0] == '_') {
			continue // a different complete name, not the requested literal.
		}
		// Same-token malformed rows and duplicate occurrences are ambiguous,
		// even if another row looks correct. A one-space prose line is not a command.
		if row[:len(name)] != name || (!strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "\t")) {
			return false
		}
		if strings.HasPrefix(rest, ":") {
			rest = rest[1:]
			if !strings.HasPrefix(rest, " ") && !strings.HasPrefix(rest, "\t") {
				return false
			}
		} else if !strings.HasPrefix(rest, "  ") && !strings.HasPrefix(rest, "\t") {
			return false
		}
		description := strings.TrimSpace(rest)
		if description == "" || strings.ContainsRune("=|,:", rune(description[0])) {
			return false
		}
		matches++
		if matches > 1 {
			return false
		}
	}
	return matches == 1
}

// skillAuthorArgumentShape retains at most a documented first option/subcommand hint.
// Every subsequent token is a placeholder, irrespective of dash spelling;
// even the hint must be rechecked and is not an argv to replay.
func skillAuthorArgumentShape(args []string, help string) ([]string, bool) {
	if len(args) < 2 || len(args) > 32 || !directLearningCommand(args) {
		return nil, false
	}
	executable := filepath.Base(args[0])
	if args[0] == "./"+executable {
		executable = "./" + executable
	}
	name, _, hasValue := strings.Cut(args[1], "=")
	option := skillAuthorOption.MatchString(name)
	if string(contract.Redact([]byte(name))) != name {
		return nil, false
	}
	if option {
		if !skillAuthorDocumentedOption(help, name) {
			return nil, false
		}
	} else if hasValue || !skillAuthorDocumentedSubcommand(help, name) {
		return nil, false
	}
	low := strings.ToLower(name)
	for _, part := range []string{"token", "secret", "password", "credential", "api-key", "apikey", "authorization", "access-key", "customer", "email", "account"} {
		if strings.Contains(low, part) {
			return nil, false
		}
	}
	if !option {
		// A conservative additional restriction for new literal hints only;
		// the historical option checks and their review bytes remain unchanged.
		for _, part := range []string{"auth", "login", "logout", "key"} {
			if strings.Contains(low, part) {
				return nil, false
			}
		}
	}
	if hasValue {
		name += "=<VALUE>"
	}
	out := []string{executable, name}
	for i, arg := range args[2:] {
		if len(arg) > 8192 {
			return nil, false
		}
		out = append(out, fmt.Sprintf("<ARG_%d>", i+1))
	}
	return out, true
}

// Conservative folded ancestor overlap also rejects future paths that may
// alias on a case-insensitive filesystem. It is not a universal alias proof.
func skillAuthorFoldedContains(root, path string) bool {
	a := strings.Split(filepath.Clean(root), string(filepath.Separator))
	b := strings.Split(filepath.Clean(path), string(filepath.Separator))
	if len(a) > len(b) {
		return false
	}
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}

type authorDestination struct {
	observations []reviewedSkillRootObservation
	candidate    os.FileInfo
	homePath     string
	home         os.FileInfo
}

func observeSkillAuthorDestination(workspace, name string, cfg config.Config) (authorDestination, error) {
	var out authorDestination
	home, err := os.UserHomeDir()
	if err != nil {
		return out, ErrTaskUnverified
	}
	physical, homeInfo, err := reviewedSkillPhysicalDirectory(home)
	if err != nil || physical != home {
		return out, ErrTaskUnverified
	}
	roots, err := reviewedSkillDiscoveryPaths(workspace, home, *cfg.Skills)
	if err != nil {
		return out, ErrTaskUnverified
	}
	parent := filepath.Join(workspace, "candidate-skill")
	target := filepath.Join(parent, name)
	for _, root := range roots {
		if skillAuthorFoldedContains(root, target) || skillAuthorFoldedContains(target, root) {
			return out, ErrTaskUnverified
		}
		obs, e := observeReviewedSkillRoot(root, name)
		if e != nil {
			return out, ErrTaskUnverified
		}
		out.observations = append(out.observations, obs)
	}
	info, err := os.Lstat(target)
	if err == nil {
		cp, actual, e := reviewedSkillPhysicalDirectory(target)
		if e != nil || cp != target || !os.SameFile(info, actual) {
			return out, ErrTaskUnverified
		}
		root, e := os.OpenRoot(target)
		if e != nil {
			return out, ErrTaskUnverified
		}
		inside, e := root.Stat(".")
		if e != nil || !os.SameFile(inside, info) {
			root.Close()
			return out, ErrTaskUnverified
		}
		dir, e := root.Open(".")
		if e != nil {
			root.Close()
			return out, ErrTaskUnverified
		}
		items, e := dir.ReadDir(1)
		dir.Close()
		root.Close()
		if len(items) != 0 || !errors.Is(e, io.EOF) {
			return out, ErrTaskUnverified
		}
		out.candidate = info
	} else if !errors.Is(err, os.ErrNotExist) {
		return out, ErrTaskUnverified
	}
	obs, e := observeReviewedSkillRootSelection(parent, name, out.candidate)
	if e != nil {
		return out, ErrTaskUnverified
	}
	out.observations = append(out.observations, obs)
	out.homePath, out.home = home, homeInfo
	return out, nil
}
func sameSkillAuthorDestination(a, b authorDestination) bool {
	if a.homePath != b.homePath || !os.SameFile(a.home, b.home) || len(a.observations) != len(b.observations) || (a.candidate == nil) != (b.candidate == nil) {
		return false
	}
	if a.candidate != nil && !os.SameFile(a.candidate, b.candidate) {
		return false
	}
	for i, x := range a.observations {
		y := b.observations[i]
		if x.path != y.path || x.ancestor != y.ancestor || !os.SameFile(x.ancestorInfo, y.ancestorInfo) || (x.info == nil) != (y.info == nil) {
			return false
		}
		if x.info != nil && !os.SameFile(x.info, y.info) {
			return false
		}
	}
	return true
}

// ReviewSkillAuthorDraft only proposes a frozen author Task definition. It does
// not create the Task or its directory, start a model, publish or adopt a skill.
func (service Service) ReviewSkillAuthorDraft(ctx context.Context, sourceState string, target TaskScope, q SkillAuthorDraftQuery) (SkillAuthorDraft, error) {
	var z SkillAuthorDraft
	if ctx == nil || ctx.Err() != nil || !q.Valid() || target.Config.Preset != config.PresetCoding || target.Config.Skills == nil || !target.Config.Skills.Enabled || config.Validate(target.Config) != nil {
		return z, ErrTaskUnverified
	}
	workspace, wi, err := reviewedSkillPhysicalDirectory(target.Workspace)
	if err != nil || workspace != target.Workspace {
		return z, ErrTaskUnverified
	}
	source, si, err := reviewedSkillPhysicalDirectory(sourceState)
	if err != nil || source != sourceState {
		return z, ErrTaskUnverified
	}
	state, ti, err := reviewedSkillPhysicalDirectory(target.StateDir)
	if err != nil || state != target.StateDir {
		return z, ErrTaskUnverified
	}
	scope, hash, err := taskMemoryScope(target)
	if err != nil || scope.Workspace != workspace || scope.StateDir != state || hash != q.Learning.WorkspaceHash {
		return z, ErrTaskUnverified
	}
	checks := 0
	for i, c := range target.Config.Verification.Commands {
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("verification-%d", i+1)
		}
		if id == q.CheckID && len(c.Argv) > 0 {
			checks++
		}
	}
	if checks != 1 {
		return z, ErrTaskUnverified
	}
	initial, err := observeSkillAuthorDestination(workspace, q.CandidateName, target.Config)
	if err != nil {
		return z, err
	}
	sourceScope := TaskScope{Workspace: workspace, StateDir: source, Config: config.Defaults()}
	observed, err := service.ReadSkillLearningOpportunitiesIncludingDocumentedPractice(ctx, sourceScope, q.Learning, false)
	if err != nil || observed.Coverage != "complete" || observed.DocumentedPractice == nil {
		return z, ErrTaskUnverified
	}
	var selected SkillLearningObservation
	count := 0
	for _, o := range observed.Observations {
		if o.CommandDigest == q.CommandDigest {
			selected = o
			count++
		}
	}
	var practiceOnly *SkillDocumentedPracticeObservation
	if observed.DocumentedPractice.Coverage == "complete" {
		for _, o := range observed.DocumentedPractice.Observations {
			if o.CommandDigest == q.CommandDigest {
				v := o
				practiceOnly = &v
				count++
			}
		}
	}
	if count != 1 {
		return z, ErrTaskUnverified
	}
	helpWitness, practiceWitness := selected.Help, selected.Practice
	if practiceOnly != nil {
		// 新双步作者必须独立于原历史状态。旧三段作者的目录合同保持不变。
		if os.SameFile(wi, si) || os.SameFile(wi, ti) || os.SameFile(si, ti) || !independentMCPAuthorScopes(workspace, source, state) {
			return z, ErrTaskUnverified
		}
		helpWitness, practiceWitness = practiceOnly.Help, practiceOnly.Practice
	}
	j, err := openReadOnlyJournalContext(ctx, source, hash)
	if err != nil {
		return z, ErrTaskUnverified
	}
	defer j.Close()
	events, err := j.Load(ctx, q.Learning.RunID)
	if err != nil || len(events) == 0 || len(events) > maxLearningObservationEvents {
		return z, ErrTaskUnverified
	}
	projection, err := domain.Replay(events)
	if err != nil || projection.ID != q.Learning.RunID || projection.WorkspaceHash != hash || projection.State != domain.RunCompleted || checkRunArtifactReferences(events, source, hash) != nil || checkFrozenRunContract(events, source, hash) != nil {
		return z, ErrTaskUnverified
	}
	rows, coverage := learningObservations(events)
	if coverage != "complete" || !reflect.DeepEqual(rows, observed.Observations) || !reflect.DeepEqual(documentedPracticeObservations(events), *observed.DocumentedPractice) {
		return z, ErrTaskUnverified
	}
	var observedHelp string
	for _, event := range events {
		if event.OperationID == nil || *event.OperationID != helpWitness.OperationID || event.Type != domain.EventOperationSucceeded {
			continue
		}
		if event.Seq != helpWitness.TerminalSequence || event.EventHash != helpWitness.TerminalEventHash || observedHelp != "" {
			return z, ErrTaskUnverified
		}
		var terminal struct {
			Result contract.ToolResult `json:"result"`
		}
		var output struct {
			Stdout string `json:"stdout"`
		}
		if json.Unmarshal(event.Payload, &terminal) != nil || json.Unmarshal(terminal.Result.Data, &output) != nil || output.Stdout == "" || len(output.Stdout) > 64<<10 {
			return z, ErrTaskUnverified
		}
		observedHelp = output.Stdout
	}
	if observedHelp == "" {
		return z, ErrTaskUnverified
	}
	var shape []string
	for _, e := range events {
		if e.OperationID == nil || *e.OperationID != practiceWitness.OperationID || e.Type != domain.EventToolCallProposed {
			continue
		}
		if shape != nil {
			return z, ErrTaskUnverified
		}
		var p struct {
			ToolName  string          `json:"tool_name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(e.Payload, &p) != nil || p.ToolName != "exec_command" {
			return z, ErrTaskUnverified
		}
		a, e2 := contract.ParseExecArguments(p.Arguments)
		if e2 != nil {
			return z, ErrTaskUnverified
		}
		var ok bool
		if practiceOnly != nil && practiceOnly.GroupHelp != nil {
			groupHelp, verified := documentedPracticeGroupHelp(events, *practiceOnly.GroupHelp, a)
			if !verified {
				return z, ErrTaskUnverified
			}
			shape, ok = documentedNestedPracticeArgumentShape(a.Argv, observedHelp, groupHelp)
		} else if practiceOnly != nil {
			shape, ok = documentedPracticeArgumentShape(a.Argv, observedHelp)
		} else {
			shape, ok = skillAuthorArgumentShape(a.Argv, observedHelp)
		}
		if !ok {
			return z, ErrTaskUnverified
		}
	}
	if len(shape) == 0 {
		return z, ErrTaskUnverified
	}
	again, err := service.ReadSkillLearningOpportunitiesIncludingDocumentedPractice(ctx, sourceScope, q.Learning, false)
	if err != nil || !reflect.DeepEqual(again, observed) || ctx.Err() != nil || !reviewedSkillSameDirectory(workspace, wi) || !reviewedSkillSameDirectory(source, si) || !reviewedSkillSameDirectory(state, ti) {
		return z, ErrTaskUnverified
	}
	final, err := observeSkillAuthorDestination(workspace, q.CandidateName, target.Config)
	if err != nil || !sameSkillAuthorDestination(initial, final) {
		return z, ErrTaskUnverified
	}
	path := "candidate-skill/" + q.CandidateName + "/SKILL.md"
	shapeRaw, err := json.Marshal(shape)
	if err != nil {
		return z, ErrTaskUnverified
	}
	hint := "选项"
	if !strings.HasPrefix(shape[1], "-") {
		hint = "子命令"
	}
	goal := fmt.Sprintf("依据原本机CLI观察（独立效果仍待验证）编写未安装的候选技能，只能在 %s 创建单一非可执行 SKILL.md；不安装、不启用、不启动其它任务。\n原Run %s：失败制品 %s；帮助制品 %s；实践制品 %s。\nObserved argv shape: %s\n仅保留原帮助中明确出现的首个%s提示，后续参数全部占位；未推断CLI参数语法，须重新核实，不得直接重放或复制原输入/路径/凭据。用明确选定的独立固定程序检查 %s 验证新样本和坏输入，保留原审批与权限边界。", path, q.Learning.RunID, selected.Failure.ResultSHA256, selected.Help.ResultSHA256, selected.Practice.ResultSHA256, string(shapeRaw), hint, q.CheckID)
	if practiceOnly != nil {
		goal = fmt.Sprintf("依据原本机CLI先查帮助及首次成功实践的观察（独立效果仍待验证）编写未安装的候选技能，只能在 %s 创建单一非可执行 SKILL.md；不安装、不启用、不启动其它任务。\n原Run %s：帮助制品 %s；实践制品 %s。未要求或制造失败。\nObserved argv shape: %s\n仅保留原帮助中明确出现的首个子命令提示，后续参数全部占位；未推断CLI参数语法，须重新核实，不得直接重放或复制原输入/路径/凭据。用明确选定的独立固定程序检查 %s 验证新样本和坏输入，保留原审批与权限边界。", path, q.Learning.RunID, helpWitness.ResultSHA256, practiceWitness.ResultSHA256, string(shapeRaw), q.CheckID)
	}
	if practiceOnly != nil && practiceOnly.GroupHelp != nil {
		goal = fmt.Sprintf("依据原本机CLI根帮助、同组帮助及成功实践的观察（独立效果仍待验证）编写未安装的候选技能，只能在 %s 创建单一非可执行 SKILL.md；不安装、不启用、不启动其它任务。\n原Run %s：根帮助制品 %s；组帮助制品 %s；实践制品 %s。未要求或制造失败。\nObserved argv shape: %s\n仅保留两份原帮助分别明确出现的组及子命令两级提示，后续参数全部占位；未推断更深CLI参数语法，须重新核实，不得直接重放或复制原输入/路径/凭据。用明确选定的独立固定程序检查 %s 验证新样本和坏输入，保留原审批与权限边界。", path, q.Learning.RunID, helpWitness.ResultSHA256, practiceOnly.GroupHelp.ResultSHA256, practiceWitness.ResultSHA256, string(shapeRaw), q.CheckID)
	}
	criterion := contract.AcceptanceCriterion{ID: q.CheckID, Statement: skillAuthorAcceptanceStatement, Required: true, Checks: []string{q.CheckID}}
	acceptance, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{criterion})
	if e != nil {
		return z, ErrTaskUnverified
	}
	scopeDigest := func(p string) string {
		return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-skill-author-scope-v1\x00"+hash+"\x00"+p)))
	}
	draft := SkillAuthorDraft{ReviewOnly: true, CandidatePath: path, ConfigFingerprint: target.Config.Fingerprint(), MaxModelRequests: q.MaxModelRequests, Definition: TaskDefinition{Goal: goal, Acceptance: []string{criterion.Statement}, Criteria: acceptance.Criteria, AcceptanceDigest: acceptance.Digest}, ArgumentShape: shape, Original: selected, DocumentedPractice: practiceOnly, SourceRunID: q.Learning.RunID, Source: observed.Source, SourceScopeDigest: scopeDigest(source), TargetScopeDigest: scopeDigest(state)}
	body, e := json.Marshal(draft)
	if e != nil {
		return z, ErrTaskUnverified
	}
	draft.ReviewDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("yifold-skill-author-draft-v1\x00"), body...)))
	return draft, nil
}
