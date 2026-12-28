package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"unicode/utf8"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
)

// ReadSkillAuthorDraftFile 只读取用户明确选择的单个原作者草案；不创建、准备或授权。
func ReadSkillAuthorDraftFile(path, expected string) (SkillAuthorDraft, error) {
	raw, err := readAcceptedCandidateReviewBytes(path, true)
	if err != nil {
		return SkillAuthorDraft{}, ErrTaskConflict
	}
	return decodeSkillAuthorDraftFile(raw, expected)
}

func decodeSkillAuthorDraftFile(raw []byte, expected string) (SkillAuthorDraft, error) {
	var original SkillAuthorDraft
	if len(raw) == 0 || len(raw) > acceptedCandidateReviewMaxBytes || !utf8.Valid(raw) {
		return original, ErrTaskConflict
	}
	normalized, err := canonicaljson.Marshal(json.RawMessage(raw))
	if err != nil {
		return original, ErrTaskConflict
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(&original) != nil || dec.Decode(new(any)) != io.EOF {
		return SkillAuthorDraft{}, ErrTaskConflict
	}
	exact, err := canonicaljson.Marshal(original)
	if err != nil || !bytes.Equal(normalized, exact) || !validSkillAuthorFileDraft(original, expected) {
		return SkillAuthorDraft{}, ErrTaskConflict
	}
	return original, nil
}

// The same preexisting draft digest covers the typed review, not the JSON
// whitespace or member ordering chosen by the operator's external editor.
func validSkillAuthorFileDraft(d SkillAuthorDraft, expected string) bool {
	if !d.ReviewOnly || d.CandidateCreated || d.TaskCreated || d.Source != nil || d.ReviewDigest != expected || !contract.ValidEvidenceDigest(expected) ||
		!contract.ValidEvidenceDigest(d.SourceScopeDigest) || !contract.ValidEvidenceDigest(d.TargetScopeDigest) ||
		!contract.ValidEvidenceDigest(d.ConfigFingerprint) || !learningRunID.MatchString(string(d.SourceRunID)) ||
		d.MaxModelRequests == 0 || d.MaxModelRequests > maxSkillAuthorRequests {
		return false
	}
	_, _, ok := skillAuthorFileSelections(d)
	if !ok {
		return false
	}
	if d.Definition.Goal == "" || d.Definition.IssueSource != nil || len(d.Definition.Criteria) != 1 {
		return false
	}
	c, present, e := d.Definition.Contract()
	if e != nil || !present || !reflect.DeepEqual(c.Criteria, d.Definition.Criteria) ||
		d.Definition.Criteria[0].Statement != skillAuthorAcceptanceStatement {
		return false
	}
	// The original byte domain is typed json.Marshal before setting ReviewDigest.
	d.ReviewDigest = ""
	body, e := json.Marshal(d)
	if e != nil {
		return false
	}
	normal, e := canonicaljson.Marshal(json.RawMessage(body))
	if e != nil {
		return false
	}
	redacted, e := canonicaljson.Marshal(json.RawMessage(contract.RedactJSON(body)))
	return e == nil && bytes.Equal(normal, redacted) &&
		expected == fmt.Sprintf("sha256:%x", sha256.Sum256(append([]byte("yifold-skill-author-draft-v1\x00"), body...)))
}

func skillAuthorFileSelections(d SkillAuthorDraft) (name, digest string, ok bool) {
	p, found := strings.CutPrefix(d.CandidatePath, "candidate-skill/")
	if !found {
		return "", "", false
	}
	p, found = strings.CutSuffix(p, "/SKILL.md")
	if !found || !ValidReviewedWorkspaceSkillName(p) || len(d.Definition.Criteria) != 1 {
		return "", "", false
	}
	c := d.Definition.Criteria[0]
	if !c.Required || !skillCandidateSourceIdentifier(c.ID) || len(c.Checks) != 1 || c.Checks[0] != c.ID {
		return "", "", false
	}
	var witnesses []SkillLearningWitness
	nested := false
	if x := d.DocumentedPractice; x != nil {
		if d.Original != (SkillLearningObservation{}) {
			return "", "", false
		}
		digest, witnesses = x.CommandDigest, []SkillLearningWitness{x.Help}
		if x.GroupHelp != nil {
			nested = true
			witnesses = append(witnesses, *x.GroupHelp)
		}
		witnesses = append(witnesses, x.Practice)
	} else {
		digest = d.Original.CommandDigest
		witnesses = []SkillLearningWitness{d.Original.Failure, d.Original.Help, d.Original.Practice}
	}
	if !contract.ValidEvidenceDigest(digest) {
		return "", "", false
	}
	seen := map[string]bool{}
	var end uint64
	for _, w := range witnesses {
		id := string(w.OperationID)
		if !skillCandidateSourceIdentifier(id) || seen[id] || w.TerminalSequence <= end || w.AppendedSequence <= w.TerminalSequence ||
			w.AppendedSequence > taskDeliverySelectionMaxJSInteger || !contract.ValidEvidenceDigest("sha256:"+w.TerminalEventHash) ||
			!contract.ValidEvidenceDigest("sha256:"+w.AppendedEventHash) || !contract.ValidEvidenceDigest(w.ResultSHA256) {
			return "", "", false
		}
		seen[id], end = true, w.AppendedSequence
	}
	shape := d.ArgumentShape
	if len(shape) < 2 || len(shape) > 32 || !directLearningCommand(shape) {
		return "", "", false
	}
	exe := filepath.Base(shape[0])
	if shape[0] != exe && shape[0] != "./"+exe {
		return "", "", false
	}
	start := 2
	if d.DocumentedPractice != nil {
		if len(shape) < 3 || !skillAuthorSubcommand.MatchString(shape[1]) || (nested && !skillAuthorSubcommand.MatchString(shape[2])) {
			return "", "", false
		}
		if nested {
			start = 3
		}
	} else if !skillAuthorOption.MatchString(strings.TrimSuffix(shape[1], "=<VALUE>")) && !skillAuthorSubcommand.MatchString(shape[1]) {
		return "", "", false
	}
	for i := start; i < len(shape); i++ {
		if shape[i] != fmt.Sprintf("<ARG_%d>", i-start+1) {
			return "", "", false
		}
	}
	return p, digest, true
}

// Derive only the existing selection/physical scope; the imported goal and
// argument hints never become input to execution or direct Task insertion.
func skillAuthorQueryFromFile(source string, target TaskScope, original SkillAuthorDraft, d SkillAuthorCreateDecision) (SkillAuthorDraftQuery, error) {
	if !skillAuthorCreateDecisionValid(d) || !validSkillAuthorFileDraft(original, d.ReviewDigest) {
		return SkillAuthorDraftQuery{}, ErrTaskConflict
	}
	name, observation, _ := skillAuthorFileSelections(original)
	s, err := resolveAuthorCreateScope(source, target, original.SourceRunID, observation)
	if err != nil || s.key.SourceScopeDigest != original.SourceScopeDigest || s.key.TargetScopeDigest != original.TargetScopeDigest ||
		!s.verify() {
		return SkillAuthorDraftQuery{}, ErrTaskConflict
	}
	q := SkillAuthorDraftQuery{Learning: SkillLearningQuery{WorkspaceHash: s.hash, RunID: original.SourceRunID}, CommandDigest: observation,
		CandidateName: name, CheckID: original.Definition.Criteria[0].ID, MaxModelRequests: original.MaxModelRequests}
	if !q.Valid() {
		return SkillAuthorDraftQuery{}, ErrTaskConflict
	}
	return q, nil
}

// CreateSkillAuthorTaskFromDraft 沿用原作者领取槽。锁内和领取后的每次原重审
// 仍核验完整草案，不从文件直接写入任意任务定义。
func (service Service) CreateSkillAuthorTaskFromDraft(ctx context.Context, source string, target TaskScope, original SkillAuthorDraft, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	q, err := skillAuthorQueryFromFile(source, target, original, d)
	if err != nil || original.ConfigFingerprint != target.Config.Fingerprint() {
		return SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.createSkillAuthorTaskFromReview(ctx, source, target, q.Learning.RunID, q.CommandDigest, q.Learning.WorkspaceHash, d, false, func(scope TaskScope) (authorCreationDraftFacts, error) {
		v, e := service.ReviewSkillAuthorDraft(ctx, source, scope, q)
		if e != nil || !reflect.DeepEqual(v, original) {
			return authorCreationDraftFacts{}, ErrTaskConflict
		}
		return authorCreationDraftFacts{v.ReviewDigest, v.SourceScopeDigest, v.TargetScopeDigest, v.ConfigFingerprint, v.MaxModelRequests, v.Definition}, nil
	})
}

// ReadSkillAuthorTaskCreationFromDraft 冷核原领取；不要求当前候选、配置或模型可用。
// 不重审、不创建、不续期或回放原操作。
func (service Service) ReadSkillAuthorTaskCreationFromDraft(ctx context.Context, source string, target TaskScope, original SkillAuthorDraft, d SkillAuthorCreateDecision) (SkillAuthorCreateObservation, error) {
	target.Config = config.Defaults()
	q, err := skillAuthorQueryFromFile(source, target, original, d)
	if err != nil {
		return SkillAuthorCreateObservation{Status: "unconfirmed", ReviewDigest: d.ReviewDigest}, ErrTaskConflict
	}
	return service.ReadSkillAuthorTaskCreation(ctx, source, target, q.Learning.RunID, q.CommandDigest, d)
}
