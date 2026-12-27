//go:build darwin || linux

package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// 独立真实 Git / 物化 / Journal 夹具；端口仅为进程内替身，不进行真实模型网络调用。
type syntheticTeamAcceptanceGit struct {
	Head, Tree, Status, Remotes string
	FileSHAs                    [3]string
}

type syntheticTeamAcceptanceStats struct {
	Coordinator           int
	Calls                 [3]int
	ReadSHAs              [3]string
	RootOverlap           bool
	DistinctViews         bool
	ViewPaths             [3]string
	ViewHashes            [3]string
	RootFinished          [2]bool
	ReviewInputs          [2]SyntheticAgentTeamRunReceiptV1
	ReviewAnswers         [2]string
	RootEntered, RootLeft [2]time.Time
}

type syntheticTeamAcceptanceFixture struct {
	req         SyntheticAgentTeamRequestV1
	readPaths   [3]string
	readBytes   [3][]byte
	answers     [3]string
	before      syntheticTeamAcceptanceGit
	coordinator ports.Provider
	providers   [3]ports.Provider
	failRoot    bool // 只在执行前设置：B 读后、两根已相遇时返回明确失败。
	mu          sync.Mutex
	observation syntheticTeamAcceptanceStats
	barrier     chan struct{}
	home        string
	git         string
}

type syntheticTeamAcceptanceProvider func(context.Context, ports.ModelRequest, func(ports.ModelEvent) error) error

func (f syntheticTeamAcceptanceProvider) Stream(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	return f(ctx, r, emit)
}

func syntheticTeamAcceptanceSHA(data []byte) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256(data))
}

func newSyntheticTeamAcceptanceFixture(t *testing.T) *syntheticTeamAcceptanceFixture {
	t.Helper()
	scope, _, _ := pairLocalTestScope(t)
	canonicalDir := func() string {
		dir, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0700); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	f := &syntheticTeamAcceptanceFixture{
		req:       SyntheticAgentTeamRequestV1{Workspace: scope.Workspace, StateDir: scope.StateDir, ViewParent: canonicalDir(), LaunchID: "team-acceptance-v1", Intent: "分别核查两份合成只读事实，然后独立审阅已有材料。"},
		readPaths: [3]string{"alpha.txt", "beta.txt", "review.txt"},
		readBytes: [3][]byte{[]byte("alpha\n"), []byte("beta\n"), []byte("review: alpha and beta are distinct fixture facts\n")},
		answers:   [3]string{"根甲：实际读取 alpha，保留独立观察。", "根乙：实际读取 beta，保留独立观察。", "审查：第三份本机资料与甲乙观察一致，仅交人工审阅。"},
		barrier:   make(chan struct{}), home: canonicalDir(), git: git,
	}
	if err := os.WriteFile(filepath.Join(f.req.Workspace, f.readPaths[2]), f.readBytes[2], 0644); err != nil {
		t.Fatal(err)
	}
	f.gitRun(t, "add", "--", f.readPaths[2])
	f.gitRun(t, "commit", "-m", "add independent synthetic reviewer source")
	f.req.Base = f.gitRun(t, "rev-parse", "HEAD")
	f.before = f.snapshot(t)
	if f.before.Status != "" || f.before.Remotes != "" || f.before.Head != f.req.Base {
		t.Fatal("合成 Git 初始状态异常")
	}
	f.coordinator = syntheticTeamAcceptanceProvider(f.draftStream)
	for i := range f.providers {
		role := i
		f.providers[i] = syntheticTeamAcceptanceProvider(func(ctx context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
			return f.runStream(ctx, role, r, emit)
		})
	}
	return f
}

func (f *syntheticTeamAcceptanceFixture) gitRun(t *testing.T, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, f.git, append([]string{"-c", "commit.gpgSign=false", "-c", "index.version=2", "-c", "core.hooksPath=" + f.home}, args...)...)
	cmd.Dir = f.req.Workspace
	cmd.Env = []string{"HOME=" + f.home, "PATH=/usr/bin:/bin", "LC_ALL=C", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_AUTHOR_NAME=Local Synthetic Fixture", "GIT_AUTHOR_EMAIL=fixture@example.invalid", "GIT_COMMITTER_NAME=Local Synthetic Fixture", "GIT_COMMITTER_EMAIL=fixture@example.invalid", "GIT_AUTHOR_DATE=2026-12-25T00:00:00Z", "GIT_COMMITTER_DATE=2026-12-25T00:00:00Z"}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("合成 Git %s: %v: %s", args[0], err, raw)
	}
	return strings.TrimSpace(string(raw))
}

func (f *syntheticTeamAcceptanceFixture) snapshot(t *testing.T) syntheticTeamAcceptanceGit {
	t.Helper()
	s := syntheticTeamAcceptanceGit{Head: f.gitRun(t, "rev-parse", "HEAD"), Tree: f.gitRun(t, "rev-parse", "HEAD^{tree}"), Status: f.gitRun(t, "status", "--porcelain=v1", "--untracked-files=all"), Remotes: f.gitRun(t, "remote")}
	for i, path := range f.readPaths {
		raw, err := os.ReadFile(filepath.Join(f.req.Workspace, path))
		if err != nil || !bytes.Equal(raw, f.readBytes[i]) {
			t.Fatalf("合成源 %s 内容变化: %v", path, err)
		}
		s.FileSHAs[i] = syntheticTeamAcceptanceSHA(raw)
	}
	return s
}

func (f *syntheticTeamAcceptanceFixture) assertSourceUnchanged(t *testing.T) {
	t.Helper()
	if after := f.snapshot(t); after != f.before {
		t.Fatalf("原合成 Git 发生变化: before=%+v after=%+v", f.before, after)
	}
}

func (f *syntheticTeamAcceptanceFixture) assertCleanup(t *testing.T) {
	t.Helper()
	entries, err := os.ReadDir(f.req.ViewParent)
	if err != nil || len(entries) != 0 {
		t.Fatalf("专用物化父目录未清理: %d %v", len(entries), err)
	}
}

func (f *syntheticTeamAcceptanceFixture) stats() syntheticTeamAcceptanceStats {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.observation
}

func (f *syntheticTeamAcceptanceFixture) draft(t *testing.T) SyntheticAgentTeamReviewV1 {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	review, err := (Service{}).DraftSyntheticAgentTeamV1(ctx, f.req, f.coordinator)
	if err != nil {
		t.Fatalf("公开 Coordinator 合成草案: %v", err)
	}
	return review
}

func (f *syntheticTeamAcceptanceFixture) draftStream(_ context.Context, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	f.mu.Lock()
	f.observation.Coordinator++
	ordinal := f.observation.Coordinator
	f.mu.Unlock()
	if ordinal != 1 || r.Model != syntheticTeamModelV1 || len(r.Tools) != 0 || len(r.Messages) != 2 || r.Messages[0].Role != "system" || r.Messages[1].Role != "user" || r.Messages[1].Content != f.req.Intent {
		return errors.New("合成协调者应仅观察一次无工具目标")
	}
	const draft = `{"name":"合成双根只读审查","nodes":[{"id":"root-a","kind":"analyse","goal":"核查甲事实"},{"id":"root-b","kind":"analyse","goal":"核查乙事实"},{"id":"review","kind":"summarize","goal":"独立审阅甲乙事实","depends_on":["root-a","root-b"]},{"id":"human","kind":"human","goal":"人工核对结果","depends_on":["review"]}]}`
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: draft}); err != nil {
		return err
	}
	return emitTestCompletion(emit)
}

func (f *syntheticTeamAcceptanceFixture) runStream(ctx context.Context, role int, r ports.ModelRequest, emit func(ports.ModelEvent) error) error {
	f.mu.Lock()
	f.observation.Calls[role]++
	ordinal := f.observation.Calls[role]
	f.mu.Unlock()
	if ordinal < 1 || ordinal > 2 || r.Model != syntheticTeamModelV1 {
		return errors.New("合成角色请求超出冻结预算")
	}
	readAvailable := false
	for _, tool := range r.Tools {
		switch tool.Name {
		case "read_file":
			readAvailable = true
		case "list_files", "search_text":
		default:
			return fmt.Errorf("意外工具 %s", tool.Name)
		}
	}
	if !readAvailable {
		return errors.New("没有真实只读工具")
	}
	callID := fmt.Sprintf("team-fixture-read-%d", role)
	if ordinal == 1 {
		if role == 2 {
			if err := f.checkReviewInputs(ctx, r); err != nil {
				return err
			}
		}
		for _, m := range r.Messages {
			if m.Role == "tool" {
				return errors.New("首次请求不应含旧工具回执")
			}
		}
		args, err := json.Marshal(struct {
			Path string `json:"path"`
		}{f.readPaths[role]})
		if err != nil {
			return err
		}
		if err := emit(ports.ModelEvent{Kind: ports.ToolCallEvent, ToolCall: &ports.ToolCall{ID: callID, Name: "read_file", Arguments: args}}); err != nil {
			return err
		}
		return emitTestCompletion(emit)
	}
	sha, err := f.checkRead(role, callID, r)
	if err != nil {
		return err
	}
	f.mu.Lock()
	f.observation.ReadSHAs[role] = sha
	f.mu.Unlock()
	if role < 2 {
		if err := f.joinRootBarrier(ctx, role); err != nil {
			return err
		}
		if role == 1 && f.failRoot {
			return errors.New("合成乙端口在真实只读证据后明确失败")
		}
	}
	if err := emit(ports.ModelEvent{Kind: ports.TextDelta, Text: f.answers[role]}); err != nil {
		return err
	}
	if err := emitTestCompletion(emit); err != nil {
		return err
	}
	if role < 2 {
		f.mu.Lock()
		f.observation.RootFinished[role] = true
		f.mu.Unlock()
	}
	return nil
}

func (f *syntheticTeamAcceptanceFixture) checkRead(role int, id string, r ports.ModelRequest) (string, error) {
	want := f.readBytes[role]
	count := 0
	var sha string
	for _, m := range r.Messages {
		if m.Role != "tool" {
			continue
		}
		count++
		var result contract.ToolResult
		var data struct {
			Path, Content string
			Offset, Limit int64
			TotalBytes    int64 `json:"total_bytes"`
			Truncated     bool
		}
		if m.ToolCallID != id || json.Unmarshal([]byte(m.Content), &result) != nil || json.Unmarshal(result.Data, &data) != nil ||
			!result.OK || result.Code != "ok" || result.Truncated || result.Bytes != int64(len(want)) ||
			data.Path != f.readPaths[role] || data.Content != string(want) || data.Offset != 0 || data.Limit < int64(len(want)) || data.TotalBytes != int64(len(want)) || data.Truncated || result.SHA256 != syntheticTeamAcceptanceSHA(want) {
			return "", fmt.Errorf("原真实 read_file DTO 不匹配角色 %d", role)
		}
		sha = result.SHA256
	}
	if count != 1 {
		return "", fmt.Errorf("角色 %d 工具回执数 %d 非唯一", role, count)
	}
	return sha, nil
}

func (f *syntheticTeamAcceptanceFixture) joinRootBarrier(ctx context.Context, role int) error {
	f.mu.Lock()
	f.observation.RootEntered[role] = time.Now()
	if !f.observation.RootEntered[1-role].IsZero() {
		paths, hashes, err := f.checkPhysicalViews()
		if err != nil {
			f.mu.Unlock()
			return err
		}
		f.observation.ViewPaths, f.observation.ViewHashes = paths, hashes
		f.observation.DistinctViews = true
		f.observation.RootOverlap = true
		close(f.barrier)
	}
	f.mu.Unlock()
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case <-f.barrier:
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return errors.New("两个真实只读根未同时抵达二次模型请求")
	}
	f.mu.Lock()
	f.observation.RootLeft[role] = time.Now()
	f.mu.Unlock()
	return nil
}

// 屏障中真实核三份物化目录而非根据返回值猜测身份；包括未启动的独立审查副本。
func (f *syntheticTeamAcceptanceFixture) checkPhysicalViews() ([3]string, [3]string, error) {
	var paths, hashes [3]string
	rows, err := os.ReadDir(f.req.ViewParent)
	if err != nil || len(rows) != 3 {
		return paths, hashes, fmt.Errorf("需要三份真实物化根，实际 %d: %v", len(rows), err)
	}
	cfg, err := syntheticTeamConfigV1()
	if err != nil {
		return paths, hashes, err
	}
	var infos [3]os.FileInfo
	source, err := os.Lstat(f.req.Workspace)
	if err != nil {
		return paths, hashes, err
	}
	for i, row := range rows {
		paths[i] = filepath.Join(f.req.ViewParent, row.Name())
		infos[i], err = os.Lstat(paths[i])
		if err != nil {
			return paths, hashes, err
		}
		if !infos[i].IsDir() || os.SameFile(source, infos[i]) {
			return paths, hashes, errors.New("物化视图不能是原源")
		}
		for _, old := range infos[:i] {
			if os.SameFile(old, infos[i]) {
				return paths, hashes, errors.New("物化根 inode 重复")
			}
		}
		if _, err := os.Lstat(filepath.Join(paths[i], ".git")); !os.IsNotExist(err) {
			return paths, hashes, errors.New("视图不应包含 Git 控制根")
		}
		for j, p := range f.readPaths {
			raw, err := os.ReadFile(filepath.Join(paths[i], p))
			if err != nil || !bytes.Equal(raw, f.readBytes[j]) {
				return paths, hashes, fmt.Errorf("视图实际文件 %s 不匹配", p)
			}
		}
		_, hash, err := workspaceFor(paths[i], cfg)
		if err != nil {
			return paths, hashes, err
		}
		hashes[i] = hash
		for _, old := range hashes[:i] {
			if old == hash {
				return paths, hashes, errors.New("视图工作区摘要重复")
			}
		}
	}
	return paths, hashes, nil
}

// 审查者首请求必须来自前两根真实持久终态，同一完整回执及实际回答；不依赖替身自述。
func (f *syntheticTeamAcceptanceFixture) checkReviewInputs(ctx context.Context, r ports.ModelRequest) error {
	stats := f.stats()
	if stats.Calls[0] != 2 || stats.Calls[1] != 2 || !stats.RootFinished[0] || !stats.RootFinished[1] ||
		!stats.RootOverlap || !stats.DistinctViews {
		return errors.New("独立审查早于两根收束")
	}
	var payload struct {
		Runs    [2]SyntheticAgentTeamRunReceiptV1
		Answers [2]string
	}
	found := 0
	for _, m := range r.Messages {
		if m.Role != "user" {
			continue
		}
		_, raw, ok := strings.Cut(m.Content, "\n资料 JSON：")
		if !ok {
			continue
		}
		found++
		if err := json.Unmarshal([]byte(raw), &payload); err != nil {
			return err
		}
	}
	if found != 1 {
		return errors.New("缺少唯一完整的双根审查输入")
	}
	for i, receipt := range payload.Runs {
		wantNode := []string{"root-a", "root-b"}[i]
		if receipt.NodeID != wantNode || payload.Answers[i] != f.answers[i] || receipt.ResponseSHA256 != syntheticTeamAcceptanceSHA([]byte(payload.Answers[i])) ||
			receipt.ReadCount != 1 || receipt.RunID == "" || receipt.SessionID == "" || receipt.TerminalSeq == 0 || receipt.TerminalHash == "" {
			return fmt.Errorf("审查输入根 %d 凭据不完整", i)
		}
		cold, err := (Service{}).inspectRun(ctx, f.req.StateDir, receipt.WorkspaceHash, receipt.RunID, true, nil)
		if err != nil {
			return err
		}
		proj := cold.Projection
		if proj.ID != receipt.RunID || proj.State != domain.RunCompleted || proj.LastSeq != receipt.TerminalSeq || proj.WorkspaceHash != receipt.WorkspaceHash || proj.SessionID != receipt.SessionID ||
			proj.LastAssistantMessage != payload.Answers[i] || proj.LastMutationSeq != 0 || syntheticTeamAcceptanceSHA([]byte(proj.Task)) != receipt.TaskSHA256 ||
			len(cold.Events) == 0 || cold.Events[len(cold.Events)-1].Type != domain.EventRunCompleted || cold.Events[len(cold.Events)-1].EventHash != receipt.TerminalHash {
			return errors.New("审查输入未指向原根真实终态")
		}
		var starts, successes int
		for _, event := range cold.Events {
			switch event.Type {
			case domain.EventOperationStarted:
				starts++
			case domain.EventOperationSucceeded:
				successes++
			}
		}
		if starts != 1 || successes != 1 {
			return errors.New("审查输入原根工具读取数不唯一")
		}
	}
	if payload.Runs[0].RunID == payload.Runs[1].RunID || payload.Runs[0].WorkspaceHash == payload.Runs[1].WorkspaceHash || payload.Runs[0].SessionID == payload.Runs[1].SessionID {
		return errors.New("审查输入双根身份重复")
	}
	f.mu.Lock()
	f.observation.ReviewInputs, f.observation.ReviewAnswers = payload.Runs, payload.Answers
	f.mu.Unlock()
	return nil
}
