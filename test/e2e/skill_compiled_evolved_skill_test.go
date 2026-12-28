//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

// Immutable per-fixture contract. No global mutation of old A/B/C/E/F/G data.
type formalLearningVariant struct {
	Name, ExploreTask, OldMode, ProbeFile, ProbeInput, ProbeOutput                      string
	CheckFile, CheckInput, CheckOutput, CheckOutputLine                                 string
	TransferFile, TransferInput, TransferOutput, TransferProgramOutput, TransferSubtest string
	TransferGoal, TransferCriterion, TransferStatement                                  string
	CompiledFailure                                                                     bool
}

func (v *formalLearningVariant) value() formalLearningVariant {
	if v != nil {
		return *v
	}
	return formalLearningVariant{
		Name: learnSkillName, ExploreTask: formalLearningExploreTask, OldMode: "--legacy",
		ProbeFile: "a.txt", ProbeInput: "zebra-a\napple-a\nzebra-a\n", ProbeOutput: learnAResult,
		CheckFile: "b.txt", CheckInput: "market-b\nalpha-b\nmarket-b\n", CheckOutput: learnBResult, CheckOutputLine: "B_OUTPUT=alpha-b|market-b",
		TransferFile: "e.txt", TransferInput: transferInput, TransferOutput: "ash-e\ncedar-e\nsage-e\n", TransferProgramOutput: transferProgramOutput, TransferSubtest: "formal_sibling_selected_skill_new_E", TransferGoal: transferGoal, TransferCriterion: transferCriterion, TransferStatement: transferStatement,
	}
}
func chooseFormalLearningVariant(v []*formalLearningVariant) formalLearningVariant {
	if len(v) == 0 {
		return (*formalLearningVariant)(nil).value()
	}
	if len(v) != 1 || v[0] == nil {
		panic("expected at most one concrete variant")
	}
	return v[0].value()
}
func (v formalLearningVariant) Relative() string { return "candidate-skill/" + v.Name + "/SKILL.md" }
func (v formalLearningVariant) Draft(mode string) string {
	return strings.Replace(learnedDraft(mode), "name: "+learnSkillName+"\n", "name: "+v.Name+"\n", 1)
}
func (v formalLearningVariant) FailureMatches(result learnExecResult) bool {
	// The prior script printed a hint. Actual B93 compiled version's wrong
	// option exits 2 with no stdout/stderr. Neither is a successful tool call.
	if v.CompiledFailure {
		return result.Stdout == "" && result.Stderr == ""
	}
	return strings.Contains(result.Stderr, "use --help")
}
func (v formalLearningVariant) CandidateVerifier() string {
	// Formulae frozen by the test operator, never derived from observed model
	// answer or candidate body. Only substitute fixed path/sample literals.
	if v.Name == learnSkillName {
		return formalLearningVerifier()
	}
	return strings.NewReplacer(
		learnSkillName, v.Name,
		"b.txt", v.CheckFile,
		formalLearningShellLiteral(learnBResult), formalLearningShellLiteral(v.CheckOutput),
		"B_OUTPUT=alpha-b|market-b", v.CheckOutputLine,
	).Replace(formalLearningVerifier())
}
func (v formalLearningVariant) TransferVerifier() string {
	if v.Name == learnSkillName {
		return transferVerifier
	}
	expected := strings.ReplaceAll(v.TransferOutput, "\n", "\\n")
	// Exact expected stdout, trailing sentinel plus original exit0/invalid5.
	return strings.NewReplacer(
		" e.txt ", " "+v.TransferFile+" ",
		"ash-e\\ncedar-e\\nsage-e\\n", expected,
		"E_OUTPUT=ash-e|cedar-e|sage-e\\nINVALID_EXIT=5\\n", strings.ReplaceAll(v.TransferProgramOutput, "\n", "\\n"),
	).Replace(transferVerifier)
}
func (v formalLearningVariant) PrivateProbeData() []string {
	out := []string{v.ProbeFile}
	for _, line := range strings.Split(v.ProbeInput, "\n") {
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

// Insert within B93's changed-compiled test after the two stale/fresh arms:
// proveEvolvedCompiledSkillE2E(t,binary,source,raw,sourceProof,compiled,old,negative)
// Caller supplies exactly the B93 constructed executable bytes, not a rebuilt
// approximation; current option is intentionally not passed into this helper.
func proveEvolvedCompiledSkillE2E(t *testing.T, binary string, oldSource app.TaskScope, oldRaw string, oldProof app.WorkspaceSkillCandidateSourceReview, compiled []byte, oldMode string, negative *preparedChoiceNegativeB96) {
	t.Helper()
	t.Run("compiled_cli_relearn_publish_distinct_skill_H", func(t *testing.T) {
		if parsed, ok := learnModeFromSkill(oldRaw); !ok || parsed != oldMode || !learnModePattern.MatchString(oldMode) || oldProof.Name != learnSkillName || oldProof.SkillSHA256 != goalMemorySHA(oldRaw) || len(compiled) == 0 {
			t.Fatal("no original selected skill or compiled changed binary")
		}
		spec := &formalLearningVariant{
			Name:        "fixture-canonical-lines-v2",
			ExploreTask: "用户明确重新核对先前已采纳的本机旧选项 " + oldMode + "。仅先试旧选项处理 h.txt，失败后另行明确批准 --help，再按真实返回的新选项试 h.txt；不写候选、不安装、不更改旧技能。",
			OldMode:     oldMode, ProbeFile: "h.txt", ProbeInput: "spruce-h\nbirch-h\nspruce-h\n", ProbeOutput: "birch-h\nspruce-h\n",
			CheckFile: "h-two.txt", CheckInput: "elm-two\nash-two\nelm-two\n", CheckOutput: "ash-two\nelm-two\n", CheckOutputLine: "H_TWO_OUTPUT=ash-two|elm-two",
			TransferFile: "h-three.txt", TransferInput: "pine-three\ncedar-three\npine-three\n", TransferOutput: "cedar-three\npine-three\n", TransferProgramOutput: "H_THREE_OUTPUT=cedar-three|pine-three\nINVALID_EXIT=5\n", TransferSubtest: "formal_new_distinct_skill_new_H_three", CompiledFailure: true,
			TransferGoal:      "本次用户明确选择新验收的本机技能记录可用CLI选项，由固定独立程序验证第三个不同H样本与坏输入；Worker不自行运行外部命令。",
			TransferCriterion: "transfer-h-three-behavior", TransferStatement: "新选技能的单行参数记录经固定独立程序验证第三个不同H样本输出与坏输入拒绝，独立只读审查核对原文件。",
		}
		svc := app.Service{}
		read := func(p string) []byte {
			t.Helper()
			b, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			return b
		}
		info := func(p string) os.FileInfo {
			t.Helper()
			s, e := os.Lstat(p)
			if e != nil {
				t.Fatal(e)
			}
			return s
		}
		// Parent already disabled its old source explicitly in B68. Preserve
		// whatever its actual status is, rather than declaring old enabled.
		oldCandidate := filepath.Join(oldSource.Workspace, filepath.FromSlash(learnSkillRelative))
		oldInstalled := filepath.Join(oldSource.Workspace, ".agent", "skills", learnSkillName, "SKILL.md")
		type frozen struct {
			path string
			raw  []byte
			info os.FileInfo
		}
		var oldFiles []frozen
		for _, path := range []string{oldCandidate, oldInstalled, filepath.Join(oldSource.Workspace, ".agent", "skills", learnSkillName, ".yifold-disabled"), filepath.Join(oldSource.Workspace, ".agent", "skills", ".yifold-skills.lock"), filepath.Join(oldSource.Workspace, ".git", "index")} {
			oldFiles = append(oldFiles, frozen{path, read(path), info(path)})
		}
		oldTask, e := svc.GetTask(t.Context(), oldSource, oldProof.Source.TaskID)
		if e != nil || oldTask.Revision != oldProof.Source.TaskRevision || oldTask.State != "completed" {
			t.Fatal("old accepted author unavailable", e)
		}
		oldHead := formalLearningGit(t, oldSource.Workspace, "rev-parse", "HEAD")
		oldEvents := map[domain.RunID][]domain.Event{}
		for _, id := range []domain.RunID{oldProof.WorkerRunID, oldProof.ProgramRunID, domain.RunID(oldProof.Source.ReviewRunID)} {
			v, e := svc.Inspect(t.Context(), oldSource.Workspace, oldSource.StateDir, oldSource.Config, id, true)
			if e != nil {
				t.Fatal(e)
			}
			oldEvents[id] = v.Events
		}
		oldStable := func() {
			t.Helper()
			for _, x := range oldFiles {
				now := info(x.path)
				if !os.SameFile(now, x.info) || now.Mode() != x.info.Mode() || !now.ModTime().Equal(x.info.ModTime()) || !bytes.Equal(read(x.path), x.raw) {
					t.Fatal("old source package or index changed", filepath.Base(x.path))
				}
			}
			if got, e := svc.GetTask(t.Context(), oldSource, oldProof.Source.TaskID); e != nil || !reflect.DeepEqual(got, oldTask) {
				t.Fatal("old accepted task changed", e)
			}
			if formalLearningGit(t, oldSource.Workspace, "rev-parse", "HEAD") != oldHead {
				t.Fatal("old Git HEAD changed")
			}
			for id, events := range oldEvents {
				v, e := svc.Inspect(t.Context(), oldSource.Workspace, oldSource.StateDir, oldSource.Config, id, true)
				if e != nil || !reflect.DeepEqual(v.Events, events) {
					t.Fatal("old Run changed", id, e)
				}
			}
		}
		temp := func() string {
			t.Helper()
			p, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			return p
		}
		home, workspace, exploreState, state := temp(), temp(), temp(), temp()
		for k, v := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, "config"), "XDG_DATA_HOME": filepath.Join(home, "data"), "XDG_STATE_HOME": filepath.Join(home, "state"), "XDG_CACHE_HOME": filepath.Join(home, "cache"), "YIFOLD_E2E_SIGNAL_KEY": "e2e-task-fixture"} {
			t.Setenv(k, v)
		}
		files := map[string][]byte{"fixture-cli": compiled, spec.ProbeFile: []byte(spec.ProbeInput), spec.CheckFile: []byte(spec.CheckInput), "invalid.txt": []byte("bad=1\n"), "verify-candidate": []byte(spec.CandidateVerifier())}
		for name, body := range files {
			perm := os.FileMode(0600)
			if name == "fixture-cli" || name == "verify-candidate" {
				perm = 0700
			}
			if e := os.WriteFile(filepath.Join(workspace, name), body, perm); e != nil {
				t.Fatal(e)
			}
		}
		if e = os.MkdirAll(filepath.Join(workspace, filepath.Dir(spec.Relative())), 0700); e != nil {
			t.Fatal(e)
		}
		formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
		formalLearningGit(t, workspace, "add", "--", "fixture-cli", spec.ProbeFile, spec.CheckFile, "invalid.txt", "verify-candidate")
		formalLearningGit(t, workspace, "commit", "-q", "-m", "freeze changed compiled CLI and independent H tests")
		parent := formalLearningGit(t, workspace, "rev-parse", "HEAD")
		fixedBytes := func() {
			t.Helper()
			for name, body := range files {
				if !bytes.Equal(read(filepath.Join(workspace, name)), body) {
					t.Fatal("frozen independent fixture changed", name)
				}
			}
		}
		assertAbsent := func(p string) {
			t.Helper()
			if _, e := os.Lstat(p); !os.IsNotExist(e) {
				t.Fatal("candidate or registration unexpectedly exists", e)
			}
		}
		registry := filepath.Join(workspace, ".agent", "skills")
		oldStable()
		fixedBytes()
		assertAbsent(registry)
		assertAbsent(filepath.Join(workspace, spec.Relative()))
		p := &formalLearningProvider{t: t, counts: map[string]int{}, phase: "explore", variant: spec}
		srv := httptest.NewServer(http.HandlerFunc(p.serve))
		defer srv.Close()
		cfgPath := filepath.Join(home, ".yifold", "config.yaml")
		cfgRaw := baseSignalConfig(srv.URL) + "\npolicy:\n  write: ask\n  exec: ask\nskills:\n  enabled: true\nverification:\n  commands:\n    - id: candidate-behavior\n      argv: [./verify-candidate]\n      cwd: .\n"
		if e = os.MkdirAll(filepath.Dir(cfgPath), 0700); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(cfgPath, []byte(cfgRaw), 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(cfgPath, config.Overrides{})
		if e != nil || cfg.Provider.BaseURL != srv.URL || cfg.Policy.Exec != "ask" || cfg.Policy.Write != "ask" {
			t.Fatal("new isolated config unavailable", e)
		}
		if current, e := svc.Skills(workspace, false); e != nil || len(current.Entries()) != 0 {
			t.Fatal("new source already discovered", e)
		}
		exploreCfg := cfg
		exploreCfg.Verification.Commands = nil
		exploreCfg.Verification.AutoAfterPatch = false
		// The previous App-only exploration already froze the source config
		// without verification. Use its exact equivalent explicit CLI file;
		// the separately reviewed author config remains unchanged.
		sourceRaw, _, found := strings.Cut(cfgRaw, "\nverification:\n")
		sourcePath := filepath.Join(home, "evolved-source.yaml")
		if !found {
			t.Fatal("missing original author verification section")
		}
		if e = os.WriteFile(sourcePath, []byte(sourceRaw+"\n"), 0600); e != nil {
			t.Fatal(e)
		}
		actualSourceCfg, e := config.Load(sourcePath, config.Overrides{})
		if e != nil || actualSourceCfg.Fingerprint() != exploreCfg.Fingerprint() {
			t.Fatal("explicit H source config differs from original frozen exploration", e)
		}
		exploration, draft, rawDraft := runEvolvedCompletionDraftB101(t, binary, home, workspace, exploreState, state, sourcePath, cfgPath, actualSourceCfg, p)
		if exploration.Mode == oldMode || !learnModePattern.MatchString(exploration.Mode) || exploration.FailureRef.SHA256 == "" {
			t.Fatal("actual changed help did not discover different mode")
		}
		opportunity := reviewActualLearningOpportunityCLI(t, binary, workspace, exploreState, home, exploreCfg, exploration, spec)
		// Preserve the preexisting manual historical-review/negative oracle,
		// but use only the actual final approval response draft for creation.
		manual := reviewActualLearningAuthorDraftCLI(t, binary, workspace, exploreState, state, home, cfgPath, opportunity, cfg, exploration, spec)
		canonicalManual, e := json.Marshal(manual)
		if e != nil || !reflect.DeepEqual(draft, manual) || !bytes.Equal(rawDraft, canonicalManual) || draft.Original.CommandDigest != opportunity {
			t.Fatal("completion-time H draft differs from original independent manual read", e)
		}
		if !strings.Contains(draft.Definition.Goal, exploration.Mode) || strings.Contains(draft.Definition.Goal, oldMode) || draft.CandidatePath != spec.Relative() || draft.Original.Failure.ResultSHA256 != exploration.FailureRef.SHA256 || draft.Original.Help.ResultSHA256 != exploration.HelpRef.SHA256 || draft.Original.Practice.ResultSHA256 != exploration.SuccessRef.SHA256 {
			t.Fatal("new distinct author goal not based on selected actual new observed hint")
		}
		if formalLearningGit(t, workspace, "rev-parse", "HEAD") != parent || formalLearningGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "" {
			t.Fatal("exploration changed frozen fixture")
		}
		assertAbsent(registry)
		assertAbsent(filepath.Join(workspace, spec.Relative()))
		created := createActualReviewedAuthorTaskCLI(t, binary, workspace, exploreState, state, home, cfgPath, opportunity, cfg, exploration, draft, spec)
		p.mu.Lock()
		p.phase, p.authorGoal = "formal", draft.Definition.Goal
		p.mu.Unlock()
		source := app.TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
		f := taskCLI{binary, workspace, state, cfgPath}
		accepted := acceptFormalLearningVariant(t, f, parent, draft.Definition.Goal, p.draft, spec, created)
		newRaw := p.draft()
		if newRaw != spec.Draft(exploration.Mode) || newRaw == oldRaw || strings.Contains(newRaw, oldMode) || !bytes.Equal(read(filepath.Join(workspace, spec.Relative())), []byte(newRaw)) {
			t.Fatal("new candidate wrong name/mode/bytes")
		}
		if !reflect.DeepEqual(accepted.Definition, draft.Definition) {
			t.Fatal("new accepted Task not original generated author")
		}
		_, sourceProof := reviewFormalLearningCandidateCLI(t, binary, workspace, state, home, cfg, accepted, newRaw, spec)
		if sourceProof.Name != spec.Name || sourceProof.SkillSHA256 == oldProof.SkillSHA256 || sourceProof.PackageDigest == oldProof.PackageDigest || sourceProof.WorkspaceHash == oldProof.WorkspaceHash {
			t.Fatal("new candidate not independently identified")
		}
		counts, mode, target, _ := p.stats()
		if !reflect.DeepEqual(counts, map[string]int{"explore": 4, "worker": 2, "review": 2}) || mode != exploration.Mode || target != string(sourceProof.WorkerRunID) {
			t.Fatal("new actual exploration/author/reviewer counts", counts)
		}
		fixedBytes()
		assertAbsent(registry)
		// New source is still uninstalled. Explicit historical accepted transfer
		// to distinct target, then disabled status, explicit enable, selected
		// actual load, independently fixed H-three+bad and human acceptance.
		proveFormalReviewedSkillTransferVariant(t, binary, source, newRaw, sourceProof, spec, func(t *testing.T, positiveScope app.TaskScope, positive app.AcceptedManualSkillReuseReceipt) {
			provePreparedSkillChoiceEvidenceB96(t, binary, source, newRaw, sourceProof, spec, negative, positiveScope, positive)
		})
		fixedBytes()
		assertAbsent(registry)
		if got, e := svc.GetTask(t.Context(), source, accepted.ID); e != nil || !reflect.DeepEqual(got, accepted) {
			t.Fatal("new accepted author changed", e)
		}
		if got, e := svc.Inspect(t.Context(), workspace, exploreState, exploreCfg, exploration.RunID, true); e != nil || !reflect.DeepEqual(got.Events, exploration.Events) {
			t.Fatal("new standalone history changed", e)
		}
		if after, _, _, _ := p.stats(); !reflect.DeepEqual(after, counts) {
			t.Fatal("historical reads/adoption called author provider")
		}
		oldStable()
		t.Logf("new variant learned changed actual compiled CLI on H, accepted distinct package %s through fixed H-two/invalid Program + full independent Review, explicit target transfer/H-three; old package/accepted task unchanged, no automatic replacement or real LLM/effect claim", sourceProof.PackageDigest)
	})
}
