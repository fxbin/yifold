package policy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/tools"
)

func TestSkillResourceStageSeparateAskFingerprint(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("physical stage target only on Darwin/Linux")
	}
	root := t.TempDir()
	ws, e := tools.NewWorkspace(root, nil, 1024, 100, 4096)
	if e != nil {
		t.Fatal(e)
	}
	path := "skill-material/fixture/scripts/stage.awk"
	if e := os.MkdirAll(filepath.Join(ws.Root, filepath.Dir(path)), 0700); e != nil {
		t.Fatal(e)
	}
	content := []byte("abc")
	digest := "sha256:ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	source := "sha256:" + strings.Repeat("a", 64)
	ref := contract.SkillResourceStageSelector{Name: "fixture", SourceDigest: "sha256:" + strings.Repeat("b", 64), SkillSHA256: "sha256:" + strings.Repeat("c", 64), Path: "scripts/stage.awk", SHA256: digest, Bytes: 3}
	raw, _ := json.Marshal(map[string]any{"path": path, "mode": contract.SkillResourceStageMode, "expected_sha256": "absent", "skill_resource": ref})
	patch := &tools.ApplyPatch{Workspace: ws, SkillStage: func(contract.SkillResourceStageSelector) ([]byte, string, error) { return content, source, nil }}
	g, e := New("allow", "ask", nil, patch)
	if e != nil {
		t.Fatal(e)
	}
	d, e := g.Decide("apply_patch", raw)
	if e != nil || d.Effect != Deny {
		t.Fatal("scope missing accepted", d, e)
	}
	g.SkillResourceStageEnabled = true
	first, e := g.Decide("apply_patch", raw)
	if e != nil || first.Effect != Ask || !contract.ValidEvidenceDigest(first.Fingerprint) || !contract.ValidEvidenceDigest(first.ExecutionBinding) {
		t.Fatal("write allow bypassed independent aspect", first, e)
	}
	source = "sha256:" + strings.Repeat("d", 64)
	changed, e := g.Decide("apply_patch", raw)
	if e != nil || changed.Effect != Ask || changed.Fingerprint == first.Fingerprint || changed.ExecutionBinding == first.ExecutionBinding {
		t.Fatal("source identity not bound")
	}
	g.WriteMode = Deny
	d, e = g.Decide("apply_patch", raw)
	if e != nil || d.Effect != Deny {
		t.Fatal("write deny bypassed")
	}
	g.WriteMode = Allow
	g.ProtectedPaths = []string{"skill-material/fixture"}
	d, e = g.Decide("apply_patch", raw)
	if e != nil || d.Effect != Deny {
		t.Fatal("protected path bypassed")
	}
	d, e = g.Decide("delegate_task", json.RawMessage(`{}`))
	if e != nil || d.Effect != Deny {
		t.Fatal("staging delegated")
	}
	if _, e := os.Lstat(filepath.Join(ws.Root, path)); !os.IsNotExist(e) {
		t.Fatal("planning wrote destination")
	}
}
