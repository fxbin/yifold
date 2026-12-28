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
	CommandDigest string               `json:"command_digest"`
	Help          SkillLearningWitness `json:"help"`
	Practice      SkillLearningWitness `json:"practice"`
}
type SkillDocumentedPracticeReview struct {
	Status       string                               `json:"status"`
	Coverage     string                               `json:"coverage"`
	Observations []SkillDocumentedPracticeObservation `json:"observations"`
}

func documentedPracticeDigest(executable string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte("yifold-learning-documented-practice-v1\x00"+executable)))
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

// Narrow to an explicitly documented first subcommand and a later practice
// argument, not another request for help, an arbitrary option or deeper grammar.
func documentedPracticeArgumentShape(args []string, help string) ([]string, bool) {
	if len(args) < 3 || !skillAuthorSubcommand.MatchString(args[1]) {
		return nil, false
	}
	for _, token := range args[1:] {
		switch strings.ToLower(token) {
		case "help", "--help", "-h", "version", "--version", "completion", "completions", "--completion", "--completions", "man":
			return nil, false
		}
	}
	return skillAuthorArgumentShape(args, help)
}

// A dual-step selector and the legacy three-step selector must never name the
// same original executable in a finished Run. Count all exact exec proposals,
// even previously cancelled, denied, malformed or unresolved attempts, before
// allowing exactly two complete machine successes. A missing executable scope
// prevents a complete scan rather than treating absence as evidence.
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
		if len(items) != 2 || !items[0].ok || !items[1].ok {
			continue
		}
		sort.Slice(items, func(i, j int) bool { return items[i].op.proposal.Seq < items[j].op.proposal.Seq })
		first, second := items[0], items[1]
		if first.step.exit != 0 || second.step.exit != 0 || len(first.step.args.Argv) != 2 || first.step.args.Argv[1] != "--help" || first.step.args.CWD != second.step.args.CWD || first.step.witness.AppendedSequence >= second.op.proposal.Seq {
			continue
		}
		if _, ok := documentedPracticeArgumentShape(second.step.args.Argv, observedLearningHelp(first.op.terminal)); !ok {
			continue
		}
		if len(out.Observations) >= maxLearningObservations {
			out.Coverage = "partial"
			continue
		}
		out.Observations = append(out.Observations, SkillDocumentedPracticeObservation{CommandDigest: documentedPracticeDigest(name), Help: first.step.witness, Practice: second.step.witness})
	}
	if len(out.Observations) > 0 {
		out.Status = "observed_needs_independent_review"
	}
	return out
}
