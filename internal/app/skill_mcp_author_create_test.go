//go:build darwin || linux

package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/domain"
)

// 旧CLI作者与MCP作者引用使用不同的scope域，即使调用者提供相同摘要也不
// 能用旧读入口把历史MCP领取当成CLI作者证明。只读解析不创建领取。
func TestSkillAuthorCreationScopeKindSeparation(t *testing.T) {
	dir := func() string {
		t.Helper()
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		return p
	}
	ws, src, dst := dir(), dir(), dir()
	q := TaskScope{Workspace: ws, StateDir: dst}
	run := domain.RunID(domain.NewID("run"))
	obs := "sha256:" + strings.Repeat("a", 64)
	old, e := resolveAuthorCreateScope(src, q, run, obs)
	if e != nil {
		t.Fatal(e)
	}
	now, e := resolveAuthorCreateScopeWithKind(src, q, run, obs, true)
	if e != nil {
		t.Fatal(e)
	}
	if old.hash != now.hash || old.key.SourceScopeDigest == now.key.SourceScopeDigest || old.key.TargetScopeDigest == now.key.TargetScopeDigest || old.key == now.key {
		t.Fatal("MCP and CLI author scope confused")
	}
	if files, e := os.ReadDir(dst); e != nil || len(files) != 0 {
		t.Fatal("scope review created claim", e)
	}
	child := filepath.Join(ws, "nested")
	if e = os.Mkdir(child, 0700); e != nil {
		t.Fatal(e)
	}
	if _, e = resolveAuthorCreateScopeWithKind(src, TaskScope{Workspace: ws, StateDir: child}, run, obs, true); e == nil {
		t.Fatal("MCP target state inside workspace")
	}
}
