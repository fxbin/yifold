// 显式两根只读文本合同：模型提供目标文本，宿主确定拓扑，仍需独立人工审阅。
package workflow

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

const fixedReadOnlyTeamNameV1 = "Read-only team evidence review"
const fixedReadOnlyTeamSummaryV1 = "Summarize and compare evidence from both independent read-only analyses. Identify disagreements and unverified claims; do not claim acceptance."
const fixedReadOnlyTeamHumanV1 = "Review the combined evidence and explicitly decide whether to accept or reject it."

type fixedReadOnlyTeamTextErrorV1 struct{ issue string }

func (e *fixedReadOnlyTeamTextErrorV1) Error() string {
	return fmt.Sprintf("%v: invalid fixed read-only team text plan", ErrConflict)
}
func (e *fixedReadOnlyTeamTextErrorV1) Unwrap() error { return ErrConflict }

// ValidFixedReadOnlyTeamTextIssue 仅允许持久化无正文的固定拒绝类目。
func ValidFixedReadOnlyTeamTextIssue(issue string) bool {
	switch issue {
	case "text_plan_schema", "text_plan_bounds", "text_plan_root_conflict":
		return true
	default:
		return false
	}
}

// FixedReadOnlyTeamTextIssue 只报告此合同实际拒绝的类目；其余错误不推断。
func FixedReadOnlyTeamTextIssue(err error) string {
	var e *fixedReadOnlyTeamTextErrorV1
	if errors.As(err, &e) && e != nil && ValidFixedReadOnlyTeamTextIssue(e.issue) {
		return e.issue
	}
	return ""
}

func fixedReadOnlyTeamTextValidV1(s string) bool {
	// 原通用规范化器会 TrimSpace；此处提前拒绝而非静默修改。
	// Go JSON 会将不完整 Unicode 代理对替换成 U+FFFD；显式语义合同保守拒绝替换字符。
	return validBuilderText(s) && strings.TrimSpace(s) == s &&
		!strings.ContainsFunc(s, func(r rune) bool {
			return r == utf8.RuneError || r == '\u2028' || r == '\u2029' || unicode.Is(unicode.Cf, r)
		})
}

func fixedReadOnlyTeamDraftV1(a, b string) (BuilderDraft, error) {
	var zero BuilderDraft
	if !fixedReadOnlyTeamTextValidV1(a) || !fixedReadOnlyTeamTextValidV1(b) {
		return zero, &fixedReadOnlyTeamTextErrorV1{"text_plan_bounds"}
	}
	if a == b {
		return zero, &fixedReadOnlyTeamTextErrorV1{"text_plan_root_conflict"}
	}
	d := BuilderDraft{Name: fixedReadOnlyTeamNameV1, Nodes: []BuilderNode{
		{ID: "analyse-a", Kind: "analyse", Goal: a},
		{ID: "analyse-b", Kind: "analyse", Goal: b},
		{ID: "summarize", Kind: "summarize", Goal: fixedReadOnlyTeamSummaryV1, DependsOn: []string{"analyse-a", "analyse-b"}},
		{ID: "human", Kind: "human", Goal: fixedReadOnlyTeamHumanV1, DependsOn: []string{"summarize"}},
	}}
	nodes, _, err := normalizeBuilderGraph(d.Nodes)
	if err != nil {
		// 常量图构造若与通用约束不一致，不生成可运行草案。
		return zero, &fixedReadOnlyTeamTextErrorV1{"text_plan_schema"}
	}
	d.Nodes = nodes
	return d, nil
}

// CompileFixedReadOnlyTeamTextV1 将两个完全受限的目标字符串转为固定只读团队
// 候选。没有模型生成的节点、路由、权限、安排或执行配置；不写状态、不批准任务。
func CompileFixedReadOnlyTeamTextV1(raw []byte) ([]byte, error) {
	if len(raw) == 0 || len(raw) > BuilderProposalLimit || !utf8.Valid(raw) {
		return nil, &fixedReadOnlyTeamTextErrorV1{"text_plan_bounds"}
	}
	normal, err := canonicaljson.NormalizeObjectMembers(raw)
	if err != nil {
		return nil, &fixedReadOnlyTeamTextErrorV1{"text_plan_schema"}
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(normal, &fields) != nil || len(fields) != 2 {
		return nil, &fixedReadOnlyTeamTextErrorV1{"text_plan_schema"}
	}
	var a, b *string
	if json.Unmarshal(fields["analyse_a"], &a) != nil || json.Unmarshal(fields["analyse_b"], &b) != nil || a == nil || b == nil {
		return nil, &fixedReadOnlyTeamTextErrorV1{"text_plan_schema"}
	}
	d, err := fixedReadOnlyTeamDraftV1(*a, *b)
	if err != nil {
		return nil, err
	}
	return json.Marshal(d)
}

// ValidFixedReadOnlyTeamGraphV1 验证已规范化历史候选仍是同一宿主固定拓扑。
// 根目标仍是不可信模型文本，不能作为批准或执行证据。
func ValidFixedReadOnlyTeamGraphV1(d BuilderDraft) bool {
	if len(d.Nodes) != 4 {
		return false
	}
	want, err := fixedReadOnlyTeamDraftV1(d.Nodes[0].Goal, d.Nodes[1].Goal)
	return err == nil && reflect.DeepEqual(want, d)
}
