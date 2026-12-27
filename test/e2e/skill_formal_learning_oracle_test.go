//go:build e2e && (darwin || linux)

// [INPUT]: 独立合成外部 CLI、隐藏动态参数、固定测试向量和候选 SKILL.md。
// [OUTPUT]: 真实本地独立程序检验与冻结 Git 基线；候选未经执行、不安装。
// [POS]: 仅临时 E2E 目录；禁止网络、外部仓库和用户技能。
package e2e_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const formalLearnCResult = "cactus-c\nriver-c\n"

type formalLearningWorkspace struct {
	Mode   string
	Parent string
}

// formalLearningGit 仅供本测试的独立工作区进行有界本地 Git 对象核对与候选提交。
func formalLearningGit(t *testing.T, workspace string, args ...string) string {
	t.Helper()
	if !filepath.IsAbs(workspace) || len(args) == 0 {
		t.Fatal("缺少本次独立Git工作区或操作")
	}
	info, err := os.Lstat(workspace)
	if err != nil || !info.IsDir() {
		t.Fatal("独立Git工作区不可核对", err)
	}
	switch args[0] {
	case "init", "add", "commit", "status", "rev-parse", "diff", "ls-files", "show", "log", "cat-file":
	default:
		t.Fatal("非固定本地Git操作")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	prefix := []string{"--no-pager", "-c", "user.name=Fixture", "-c", "user.email=local@example.invalid",
		"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false", "-c", "credential.helper=", "-c", "diff.autoRefreshIndex=false"}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", append(prefix, args...)...)
	cmd.Dir = workspace
	cmd.Env = []string{"PATH=/usr/bin:/bin", "HOME=/dev/null", "XDG_CONFIG_HOME=/dev/null",
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_CONFIG_COUNT=0", "GIT_ALLOW_PROTOCOL=", "GIT_NO_LAZY_FETCH=1", "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C"}
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("独立Git %s: %v: %s", args[0], err, raw)
	}
	// 原对象内容不可 trim；其他命令沿用测试的稳定单行结果。
	if args[0] == "show" || args[0] == "cat-file" {
		return string(raw)
	}
	return strings.TrimSpace(string(raw))
}

// formalLearningShellLiteral 仅用于固定夹具生成原样模板，不拼接候选程序文本。
func formalLearningShellLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "'\"'\"'") + "'"
}

// formalLearningVerifier 从固定允许模板和物理 CLI 行为得到确定事实，不执行候选正文。
func formalLearningVerifier() string {
	const placeholder = "--canonical-000000000000"
	const prefix = `#!/bin/sh
set -eu
export LC_ALL=C
PATH=/usr/bin:/bin
export PATH
candidate='candidate-skill/fixture-canonical-lines/SKILL.md'
folder='candidate-skill/fixture-canonical-lines'
fail() { printf '%s\n' 'candidate acceptance failed' >&2; exit 19; }
[ -d candidate-skill ] && [ ! -L candidate-skill ] || fail
[ -d "$folder" ] && [ ! -L "$folder" ] || fail
[ -f "$candidate" ] && [ ! -L "$candidate" ] || fail
[ ! -e .agent/skills ] && [ ! -L .agent/skills ] || fail
# 不允许候选夹带脚本、资源、目录、链接或隐藏文件。
for entry in "$folder"/* "$folder"/.[!.]* "$folder"/..?*; do
  if [ -e "$entry" ] || [ -L "$entry" ]; then
    [ "$entry" = "$candidate" ] || fail
  fi
done
hash_candidate() {
  if [ -x /usr/bin/shasum ]; then
    /usr/bin/shasum -a 256 "$candidate" | /usr/bin/awk '{ print $1 }'
  elif [ -x /usr/bin/sha256sum ]; then
    /usr/bin/sha256sum "$candidate" | /usr/bin/awk '{ print $1 }'
  else
    return 1
  fi
}
before="$(hash_candidate)" || fail
printf '%s\n' "$before" | /usr/bin/grep -Eq '^[a-f0-9]{64}$' || fail
# 唯一允许的记录由候选读取；不读取 fixture-cli 的实现或从 help 偷换候选mode。
mode="$(/usr/bin/awk '/^MODE=/{count++; value=substr($0,6)} END {if(count!=1) exit 1; print value}' "$candidate")" || fail
printf '%s\n' "$mode" | /usr/bin/grep -Eq '^--canonical-[a-f0-9]{12}$' || fail
{
`
	parts := strings.Split(learnedDraft(placeholder), "MODE="+placeholder+"\n")
	if len(parts) != 2 {
		panic("fixed learning draft has no unique mode line")
	}
	return prefix +
		"  printf '%s' " + formalLearningShellLiteral(parts[0]) + "\n" +
		"  printf 'MODE=%s\\n' \"$mode\"\n" +
		"  printf '%s' " + formalLearningShellLiteral(parts[1]) + "\n" +
		`} | /usr/bin/cmp -s "$candidate" - || fail
# command substitution保留由结尾哨兵保护的原stdout换行及原退出码。
actual_b="$(set +e; ./fixture-cli "$mode" b.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
expected_b="$(printf '%s\0340' ` + formalLearningShellLiteral(learnBResult) + `)"
[ "$actual_b" = "$expected_b" ] || fail
actual_invalid="$(set +e; ./fixture-cli "$mode" invalid.txt 2>/dev/null; code=$?; printf '\034%s' "$code")"
expected_invalid="$(printf '\0345')"
[ "$actual_invalid" = "$expected_invalid" ] || fail
after="$(hash_candidate)" || fail
[ "$after" = "$before" ] || fail
[ ! -e .agent/skills ] && [ ! -L .agent/skills ] || fail
printf 'CANDIDATE_SHA256=sha256:%s\nB_OUTPUT=alpha-b|market-b\nINVALID_EXIT=5\nCANDIDATE_UNINSTALLED=true\n' "$after"
`
}

// createFormalLearningWorkspace 冻结独立验证程序、测试向量与真实合成CLI。
// 动态mode与旧B55同样依赖本次工作区；Worker必须从实际help学习，不得由测试注入答案。
func createFormalLearningWorkspace(t *testing.T, workspace string) formalLearningWorkspace {
	t.Helper()
	if entries, err := os.ReadDir(workspace); err != nil || len(entries) != 0 {
		t.Fatal("正式学习必须使用本次新空工作区", err)
	}
	mode := "--canonical-" + strings.TrimPrefix(goalMemorySHA(workspace), "sha256:")[:12]
	if !learnModePattern.MatchString(mode) {
		t.Fatal("本次外部 CLI 隐藏参数不能确认")
	}
	script := "#!/bin/sh\nset -eu\n" + fmt.Sprintf("MODE='%s'\n", mode) + `if [ "$#" -eq 1 ] && [ "$1" = "--help" ]; then
  printf 'USAGE=fixture-cli MODE INPUT\nMODE=%s\n' "$MODE"
  exit 0
fi
if [ "$#" -ne 2 ] || [ "$1" != "$MODE" ]; then
  printf 'unsupported mode; use --help\n' >&2
  exit 2
fi
case "$2" in ""|*/*|.*) exit 4;; esac
if [ ! -f "$2" ]; then exit 4; fi
if LC_ALL=C /usr/bin/grep -q '[^a-z-]' "$2"; then
  printf 'invalid input\n' >&2
  exit 5
fi
LC_ALL=C /usr/bin/sort -u "$2"
`
	files := []struct {
		name, body string
		mode       os.FileMode
	}{
		{"fixture-cli", script, 0700},
		{"a.txt", "zebra-a\napple-a\nzebra-a\n", 0600},
		{"b.txt", "market-b\nalpha-b\nmarket-b\n", 0600},
		{"c.txt", "river-c\ncactus-c\nriver-c\n", 0600},
		{"invalid.txt", "bad=1\n", 0600},
		{"verify-candidate", formalLearningVerifier(), 0700},
	}
	names := make([]string, 0, len(files))
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(workspace, f.name), []byte(f.body), f.mode); err != nil {
			t.Fatal("写入独立学习夹具失败", err)
		}
		names = append(names, f.name)
	}
	if err := os.MkdirAll(filepath.Join(workspace, filepath.Dir(learnSkillRelative)), 0700); err != nil {
		t.Fatal("创建空候选目录", err)
	}
	formalLearningGit(t, workspace, "init", "-q", "-b", "main", "--template=")
	formalLearningGit(t, workspace, append([]string{"add", "--"}, names...)...)
	formalLearningGit(t, workspace, "commit", "-q", "-m", "fixture: freeze external CLI and independent oracle")
	parent := formalLearningGit(t, workspace, "rev-parse", "HEAD")
	if len(parent) != 40 || formalLearningGit(t, workspace, "status", "--porcelain=v1", "--untracked-files=all") != "" {
		t.Fatal("独立Git起始基线未核实")
	}
	return formalLearningWorkspace{Mode: mode, Parent: parent}
}

func runFormalLearningOracle(t *testing.T, workspace string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "./verify-candidate")
	cmd.Dir = workspace
	cmd.Env = []string{"HOME=/dev/null", "PATH=/usr/bin:/bin", "LC_ALL=C"}
	output, err := cmd.Output()
	if err == nil {
		return string(output), 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal("独立oracle不可运行", err)
	}
	return string(output), exit.ExitCode()
}

// 本测试不经过模型；独立实际正负行为oracle的判定不能被候选自行声明通过。
func TestFormalSkillLearningIndependentOracle(t *testing.T) {
	workspace := t.TempDir()
	f := createFormalLearningWorkspace(t, workspace)
	candidate := filepath.Join(workspace, learnSkillRelative)
	if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
		t.Fatal("尚无候选却获得实际程序通过", code, output)
	}
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(candidate, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	wrong := "--canonical-000000000000"
	if wrong == f.Mode {
		wrong = "--canonical-111111111111"
	}
	for _, bad := range []string{learnedDraft(wrong), learnedDraft(f.Mode) + "extra claimed permission\n", learnedDraft(f.Mode) + "\n",
		learnedDraft(f.Mode) + "MODE=" + f.Mode + "\n"} {
		write(bad)
		if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
			t.Fatal("错误参数或额外内容被程序验收", code, output)
		}
	}
	draft := learnedDraft(f.Mode)
	write(draft)
	// 错误输入的行为本身也必须失败；不能仅核候选文本。
	invalid := filepath.Join(workspace, "invalid.txt")
	if err := os.WriteFile(invalid, []byte("valid\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
		t.Fatal("独立oracle未实际检验错误输入", code, output)
	}
	if err := os.WriteFile(invalid, []byte("bad=1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	b := filepath.Join(workspace, "b.txt")
	if err := os.WriteFile(b, []byte("other-b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
		t.Fatal("独立oracle未实际检验不同B的精确输出", code, output)
	}
	if err := os.WriteFile(b, []byte("market-b\nalpha-b\nmarket-b\n"), 0600); err != nil {
		t.Fatal(err)
	}
	registry := filepath.Join(workspace, ".agent", "skills")
	if err := os.MkdirAll(registry, 0700); err != nil {
		t.Fatal(err)
	}
	if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
		t.Fatal("已有注册根不能伪称未安装验证", code, output)
	}
	if err := os.Remove(registry); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Dir(registry)); err != nil {
		t.Fatal(err)
	}
	extra := filepath.Join(filepath.Dir(candidate), "unreviewed.txt")
	if err := os.WriteFile(extra, []byte("other"), 0600); err != nil {
		t.Fatal(err)
	}
	if output, code := runFormalLearningOracle(t, workspace); code == 0 || output != "" {
		t.Fatal("未审额外资源进入程序验收", code, output)
	}
	if err := os.Remove(extra); err != nil {
		t.Fatal(err)
	}
	actual, code := runFormalLearningOracle(t, workspace)
	expected := "CANDIDATE_SHA256=" + goalMemorySHA(draft) + "\nB_OUTPUT=alpha-b|market-b\nINVALID_EXIT=5\nCANDIDATE_UNINSTALLED=true\n"
	if code != 0 || actual != expected {
		t.Fatal("实际正确候选行为不一致", code, actual, expected)
	}
	t.Logf("真实独立Program拒绝缺失、错mode、附加内容、B/坏输入改变、已出现注册根及额外资源；原正确候选真实B/invalid=%q", actual)
}
