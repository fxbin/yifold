package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
)

func skillAuthorFileTestDigest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func skillAuthorFileTestSeal(t *testing.T, d SkillAuthorDraft) SkillAuthorDraft {
	t.Helper()
	d.ReviewDigest = ""
	body, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	d.ReviewDigest = fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("yifold-skill-author-draft-v1\x00"), body...)))
	return d
}
func skillAuthorFileTestDraft(t *testing.T) SkillAuthorDraft {
	t.Helper()
	criterion := contract.AcceptanceCriterion{ID: "fixed-check", Statement: skillAuthorAcceptanceStatement, Required: true, Checks: []string{"fixed-check"}}
	c, e := contract.NewAcceptanceContract([]contract.AcceptanceCriterion{criterion})
	if e != nil {
		t.Fatal(e)
	}
	w := func(n uint64, letter string) SkillLearningWitness {
		return SkillLearningWitness{OperationID: domain.OperationID(fmt.Sprintf("op_%d", n)), TerminalSequence: n, AppendedSequence: n + 1, TerminalEventHash: strings.Repeat(letter, 64), AppendedEventHash: strings.Repeat("f", 64), ResultSHA256: skillAuthorFileTestDigest(letter)}
	}
	return skillAuthorFileTestSeal(t, SkillAuthorDraft{
		ReviewOnly: true, CandidatePath: "candidate-skill/fixture-skill/SKILL.md", ConfigFingerprint: skillAuthorFileTestDigest("a"), MaxModelRequests: 4,
		Definition:    TaskDefinition{Goal: "Independent candidate observed from real CLI.", Acceptance: []string{criterion.Statement}, Criteria: c.Criteria, AcceptanceDigest: c.Digest},
		ArgumentShape: []string{"./fixture-cli", "--mode=<VALUE>", "<ARG_1>"},
		Original:      SkillLearningObservation{CommandDigest: skillAuthorFileTestDigest("b"), Failure: w(3, "1"), Help: w(7, "2"), Practice: w(11, "3")},
		SourceRunID:   domain.NewRunID(), SourceScopeDigest: skillAuthorFileTestDigest("c"), TargetScopeDigest: skillAuthorFileTestDigest("d"),
	})
}
func skillAuthorFileTestJSON(t *testing.T, d SkillAuthorDraft) []byte {
	t.Helper()
	b, e := json.Marshal(d)
	if e != nil {
		t.Fatal(e)
	}
	return b
}
func TestSkillAuthorReviewFileTypedContract(t *testing.T) {
	d := skillAuthorFileTestDraft(t)
	raw := skillAuthorFileTestJSON(t, d)
	var pretty bytes.Buffer
	if e := json.Indent(&pretty, raw, "", "  "); e != nil {
		t.Fatal(e)
	}
	for _, body := range [][]byte{raw, append(pretty.Bytes(), '\n')} {
		got, e := decodeSkillAuthorDraftFile(body, d.ReviewDigest)
		if e != nil || !reflect.DeepEqual(got, d) {
			t.Fatal("exact typed legacy object", e)
		}
	}
	for _, nested := range []bool{false, true} {
		v := d
		v.DocumentedPractice = &SkillDocumentedPracticeObservation{CommandDigest: d.Original.CommandDigest, Help: d.Original.Failure, Practice: d.Original.Practice}
		v.Original = SkillLearningObservation{}
		v.ArgumentShape = []string{"./fixture-cli", "group", "<ARG_1>"}
		if nested {
			middle := d.Original.Help
			v.DocumentedPractice.GroupHelp = &middle
			v.ArgumentShape = []string{"./fixture-cli", "group", "leaf", "<ARG_1>"}
		}
		v = skillAuthorFileTestSeal(t, v)
		got, e := decodeSkillAuthorDraftFile(skillAuthorFileTestJSON(t, v), v.ReviewDigest)
		if e != nil || !reflect.DeepEqual(got, v) {
			t.Fatal("exact documented object", nested, e)
		}
	}
	for name, body := range map[string][]byte{
		"tamper":        bytes.Replace(raw, []byte("Independent candidate"), []byte("Changed candidate"), 1),
		"unknown":       append([]byte(`{"unrecognized":true,`), raw[1:]...),
		"duplicate":     append([]byte(`{"review_only":true,`), raw[1:]...),
		"wrong-case":    bytes.Replace(raw, []byte(`"review_only"`), []byte(`"REVIEW_ONLY"`), 1),
		"trailing":      append(append([]byte{}, raw...), []byte("\n{}")...),
		"envelope":      append(append([]byte(`{"draft":`), raw...), '}'),
		"invalid-utf8":  append(append([]byte{}, raw...), 0xff),
		"oversize":      bytes.Repeat([]byte(" "), acceptedCandidateReviewMaxBytes+1),
		"omitted-false": bytes.Replace(raw, []byte(`"candidate_created":false,`), nil, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if got, e := decodeSkillAuthorDraftFile(body, d.ReviewDigest); e == nil || got.ReviewDigest != "" {
				t.Fatal("invalid typed file accepted", e)
			}
		})
	}
	for name, mutate := range map[string]func(*SkillAuthorDraft){
		"not-review":            func(v *SkillAuthorDraft) { v.ReviewOnly = false },
		"candidate-created":     func(v *SkillAuthorDraft) { v.CandidateCreated = true },
		"task-created":          func(v *SkillAuthorDraft) { v.TaskCreated = true },
		"accepted-task-source":  func(v *SkillAuthorDraft) { v.Source = &AcceptedTaskCriterion{} },
		"bad-cap":               func(v *SkillAuthorDraft) { v.MaxModelRequests = 65 },
		"arbitrary-path":        func(v *SkillAuthorDraft) { v.CandidatePath = "candidate-skill/../SKILL.md" },
		"secret":                func(v *SkillAuthorDraft) { v.Definition.Goal = "password=0123456789abcdef" },
		"raw-argv":              func(v *SkillAuthorDraft) { v.ArgumentShape = []string{"./fixture-cli", "--mode", "private-input.txt"} },
		"wrong-operation-order": func(v *SkillAuthorDraft) { v.Original.Help.TerminalSequence = 2 },
		"duplicate-operation":   func(v *SkillAuthorDraft) { v.Original.Help.OperationID = v.Original.Failure.OperationID },
		"mixed-proof": func(v *SkillAuthorDraft) {
			v.DocumentedPractice = &SkillDocumentedPracticeObservation{CommandDigest: v.Original.CommandDigest, Help: v.Original.Help, Practice: v.Original.Practice}
		},
		"wrong-check": func(v *SkillAuthorDraft) {
			v.Definition.Criteria = append([]contract.AcceptanceCriterion{}, v.Definition.Criteria...)
			v.Definition.Criteria[0].Checks = []string{"wrong"}
		},
	} {
		t.Run(name, func(t *testing.T) {
			v := d
			mutate(&v)
			v = skillAuthorFileTestSeal(t, v)
			if _, e := decodeSkillAuthorDraftFile(skillAuthorFileTestJSON(t, v), v.ReviewDigest); e == nil {
				t.Fatal("independent rehashed invalid draft accepted")
			}
		})
	}
	if _, e := decodeSkillAuthorDraftFile(raw, skillAuthorFileTestDigest("e")); e == nil {
		t.Fatal("wrong explicit review digest accepted")
	}
}

func TestSkillAuthorReviewFilePhysicalAndScope(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	d := skillAuthorFileTestDraft(t)
	path := filepath.Join(dir, "review.json")
	raw := skillAuthorFileTestJSON(t, d)
	if e = os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	// 原物理回执读取与作者创建只支持 Darwin/Linux，其他平台必须闭合拒绝。
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		if _, e := ReadSkillAuthorDraftFile(path, d.ReviewDigest); e == nil {
			t.Fatal("unsupported physical file reader accepted")
		}
		return
	}
	if got, e := ReadSkillAuthorDraftFile(path, d.ReviewDigest); e != nil || !reflect.DeepEqual(got, d) {
		t.Fatal("physical exact file", e)
	}
	if e = os.Symlink(path, filepath.Join(dir, "linked.json")); e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(dir, "folder.json"), 0700); e != nil {
		t.Fatal(e)
	}
	for _, p := range []string{"review.json", filepath.Join(dir, "linked.json"), filepath.Join(dir, "folder.json"), filepath.Join(dir, "absent.json"), dir + "/./review.json"} {
		if _, e := ReadSkillAuthorDraftFile(p, d.ReviewDigest); e == nil {
			t.Fatal("invalid file selection accepted")
		}
	}
	alias := filepath.Join(dir, "REVIEW.json")
	if a, e := os.Stat(alias); e == nil {
		b, e := os.Stat(path)
		if e != nil || !os.SameFile(a, b) {
			t.Fatal("unexpected alias fixture", e)
		}
		if _, e = ReadSkillAuthorDraftFile(alias, d.ReviewDigest); e == nil {
			t.Fatal("actual case alias accepted")
		}
	}
	physical := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	source, target, workspace := physical(), physical(), physical()
	scope := TaskScope{Workspace: workspace, StateDir: target, Config: config.Defaults()}
	decision := SkillAuthorCreateDecision{ReviewDigest: d.ReviewDigest, AcceptedAt: time.Now().UTC(), Reason: "explicit isolated review"}
	if _, e := skillAuthorQueryFromFile(source, scope, d, decision); e == nil {
		t.Fatal("different scope accepted")
	}
	if _, e := (Service{}).CreateSkillAuthorTaskFromDraft(context.Background(), source, scope, d, decision); e == nil {
		t.Fatal("different scope created")
	}
	if _, e := (Service{}).ReadSkillAuthorTaskCreationFromDraft(context.Background(), source, scope, d, decision); e == nil {
		t.Fatal("different scope read")
	}
	if files, e := os.ReadDir(target); e != nil || len(files) != 0 {
		t.Fatal("invalid input changed target", e)
	}
	if got, e := os.ReadFile(path); e != nil || !bytes.Equal(got, raw) {
		t.Fatal("read changed input file", e)
	}
}
