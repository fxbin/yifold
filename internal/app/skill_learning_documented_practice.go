package app

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

// SkillDocumentedPracticeObservation 仅记录同一原Run的实际帮助与首次成功实践，不编造失败或复用权限。
type SkillDocumentedPracticeObservation struct {
	CommandDigest string                `json:"command_digest"`
	Help          SkillLearningWitness  `json:"help"`
	GroupHelp     *SkillLearningWitness `json:"group_help,omitempty"`
	Practice      SkillLearningWitness  `json:"practice"`
}
type SkillDocumentedPracticeReview struct {
	Status       string                               `json:"status"`
	Coverage     string                               `json:"coverage"`
	Observations []SkillDocumentedPracticeObservation `json:"observations"`
}

func documentedPracticeDigest(executable string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-documented-practice-v1\x00"+executable)))
}

func documentedNestedPracticeDigest(executable string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-documented-nested-practice-v1\x00"+executable)))
}

func observedLearningHelp(terminal domain.Event) string {
	var t struct {
		Result contract.ToolResult `json:"result"`
	}
	var out struct {
		Stdout string `json:"stdout"`
	}
	if json.Unmarshal(terminal.Payload, &t) != nil || json.Unmarshal(t.Result.Data, &out) != nil || len(out.Stdout) == 0 || len(out.Stdout) > 64<<10 {
		return ""
	}
	return out.Stdout
}

// Reject obvious documentation/control requests rather than practising them.
func documentedPracticeHasMetaToken(args []string) bool {
	for _, token := range args {
		switch strings.ToLower(token) {
		case "help", "--help", "-h", "version", "--version", "completion", "completions", "--completion", "--completions", "man":
			return true
		}
	}
	return false
}

// Preserve the original B98 single-level argument-shape contract.
func documentedPracticeArgumentShape(args []string, help string) ([]string, bool) {
	if len(args) < 3 || !skillAuthorSubcommand.MatchString(args[1]) || documentedPracticeHasMetaToken(args[1:]) {
		return nil, false
	}
	return skillAuthorArgumentShape(args, help)
}

// 两级提示必须分别来自实际根帮助与同组帮助。后续任何字面值仍仅为占位，
// 不推断第三层、全局参数或重放命令。
func documentedNestedPracticeArgumentShape(args []string, rootHelp, groupHelp string) ([]string, bool) {
	if len(args) < 3 || len(args) > 32 || !skillAuthorSubcommand.MatchString(args[1]) || !skillAuthorSubcommand.MatchString(args[2]) || documentedPracticeHasMetaToken(args[1:]) {
		return nil, false
	}
	// A common explicit help/version assignment is still a documentation
	// request, not an independent nested practice. Do not reinterpret old B98.
	for _, token := range args[1:] {
		if key, _, assigned := strings.Cut(token, "="); assigned && documentedPracticeHasMetaToken([]string{key}) {
			return nil, false
		}
	}
	shape, ok := skillAuthorArgumentShape(args, rootHelp)
	if !ok {
		return nil, false
	}
	leaf, ok := skillAuthorArgumentShape([]string{args[0], args[2]}, groupHelp)
	if !ok {
		return nil, false
	}
	shape[2] = leaf[1]
	for i := 3; i < len(shape); i++ {
		shape[i] = fmt.Sprintf("<ARG_%d>", i-2)
	}
	return shape, true
}

// 作者重读原中间帮助时再次核确切请求归属与已附终态，不依据模型转述。
func documentedPracticeGroupHelp(events []domain.Event, witness SkillLearningWitness, practice contract.ExecArguments) (string, bool) {
	ops, _ := collectLearningOperations(events)
	op := ops[witness.OperationID]
	if op == nil || len(practice.Argv) < 3 {
		return "", false
	}
	step, ok := readLearningStep(*op)
	if !ok || step.exit != 0 || step.witness != witness || len(step.args.Argv) != 3 || step.args.Argv[0] != practice.Argv[0] || step.args.Argv[1] != practice.Argv[1] || step.args.Argv[2] != "--help" || step.args.CWD != practice.CWD {
		return "", false
	}
	text := observedLearningHelp(op.terminal)
	return text, text != ""
}

// 双步、两级三成功、旧失败三段选择绝不同时对应同一原Run的原可执行字面值。
// Count all exact exec proposals, even denied, malformed or unresolved attempts;
// a missing executable scope prevents a complete scan rather than treating absence as evidence.
func documentedPracticeObservations(events []domain.Event) SkillDocumentedPracticeReview {
	out := SkillDocumentedPracticeReview{Status: "none_observed", Coverage: "complete", Observations: []SkillDocumentedPracticeObservation{}}
	if len(events) > maxLearningObservationEvents {
		out.Coverage = "unconfirmed"
		return out
	}
	ops, _ := collectLearningOperations(events)
	type pair struct {
		op   *learningOperation
		step learningObservationStep
		ok   bool
	}
	groups := map[string][]pair{}
	for _, op := range ops {
		if op.proposal.Seq == 0 { // Real replay forbids orphan exec starts; fail closed in the reducer as well.
			if op.start.Seq != 0 || op.terminal.Seq != 0 || op.append.Seq != 0 {
				out.Coverage = "unconfirmed"
				return out
			}
			continue
		}
		var p struct {
			ToolName  string          `json:"tool_name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(op.proposal.Payload, &p) != nil || p.ToolName == "" {
			out.Coverage = "unconfirmed"
			return out
		}
		if p.ToolName != "exec_command" {
			continue
		}
		args, e := contract.ParseExecArguments(p.Arguments)
		if e != nil || len(args.Argv) == 0 || args.Argv[0] == "" {
			out.Coverage = "unconfirmed"
			return out
		}
		step, ok := readLearningStep(*op)
		groups[args.Argv[0]] = append(groups[args.Argv[0]], pair{op, step, ok})
	}
	names := make([]string, 0, len(groups))
	for name := range groups {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		items := groups[name]
		if len(items) != 2 && len(items) != 3 {
			continue
		}
		sort.Slice(items, func(i, j int) bool { return items[i].op.proposal.Seq < items[j].op.proposal.Seq })
		first, second := items[0], items[1]
		if !first.ok || !second.ok || first.step.exit != 0 || second.step.exit != 0 || len(first.step.args.Argv) != 2 || first.step.args.Argv[1] != "--help" || first.step.args.CWD != second.step.args.CWD || first.step.witness.AppendedSequence >= second.op.proposal.Seq {
			continue
		}
		rootHelp := observedLearningHelp(first.op.terminal)
		row := SkillDocumentedPracticeObservation{CommandDigest: documentedPracticeDigest(name), Help: first.step.witness, Practice: second.step.witness}
		if len(items) == 2 {
			if _, ok := documentedPracticeArgumentShape(second.step.args.Argv, rootHelp); !ok {
				continue
			}
		} else {
			third := items[2]
			middleArgs, practiceArgs := second.step.args.Argv, third.step.args.Argv
			if !third.ok || third.step.exit != 0 || len(middleArgs) != 3 || middleArgs[2] != "--help" || len(practiceArgs) < 3 || middleArgs[1] != practiceArgs[1] || second.step.args.CWD != third.step.args.CWD || second.step.witness.AppendedSequence >= third.op.proposal.Seq {
				continue
			}
			if _, ok := documentedNestedPracticeArgumentShape(practiceArgs, rootHelp, observedLearningHelp(second.op.terminal)); !ok {
				continue
			}
			groupWitness := second.step.witness
			row.CommandDigest, row.GroupHelp, row.Practice = documentedNestedPracticeDigest(name), &groupWitness, third.step.witness
		}
		if len(out.Observations) >= maxLearningObservations {
			out.Coverage = "partial"
			continue
		}
		out.Observations = append(out.Observations, row)
	}
	if len(out.Observations) > 0 {
		out.Status = "observed_needs_independent_review"
	}
	return out
}
