package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fxbin/yifold/internal/contract"
)

func TestSkillResourcePatchStrictBoundRegistry(t *testing.T) {
	ws, path, parent := skillStageFixture(t)
	raw := []byte("bounded fixture")
	ref := contract.SkillResourceStageSelector{Name: "fixture", SourceDigest: sha256Reference([]byte("source")), SkillSHA256: sha256Reference([]byte("main")), Path: "scripts/normalize.awk", SHA256: sha256Reference(raw), Bytes: int64(len(raw))}
	valid, _ := json.Marshal(skillStagePatchArgs{Path: path, Mode: contract.SkillResourceStageMode, ExpectedSHA256: "absent", Resource: ref})
	calls := 0
	patch := &ApplyPatch{Workspace: ws, SkillStage: func(q contract.SkillResourceStageSelector) ([]byte, string, error) {
		calls++
		if q != ref {
			t.Fatal("unverified selector reached resolver")
		}
		return raw, sha256Reference([]byte("source-id")), nil
	}}
	for _, bad := range []string{
		strings.Replace(string(valid), `"mode":"create_from_skill_resource"`, `"mode":"create_from_skill_resource","mode":"create_from_skill_resource"`, 1),
		strings.Replace(string(valid), `"bytes":15`, `"bytes":15,"bytes":15`, 1),
		strings.Replace(string(valid), `"bytes":15`, `"bytes":null`, 1),
		strings.Replace(string(valid), `"bytes":15`, `"bytes":15.0`, 1),
		strings.Replace(string(valid), `"bytes":15`, `"Bytes":15`, 1),
		strings.Replace(string(valid), `"expected_sha256":"absent"`, `"expected_sha256":"absent","content":"unexpected"`, 1),
		strings.Replace(string(valid), `"expected_sha256":"absent"`, `"expected_sha256":"absent","replacements":[]`, 1),
		strings.Replace(string(valid), path, "outside.txt", 1),
		string(valid) + ` {}`,
	} {
		if bad == string(valid) {
			t.Fatal("invalid fixture mutation did not occur")
		}
		if _, e := patch.Plan(json.RawMessage(bad)); e == nil {
			t.Fatal("malformed stage accepted")
		}
	}
	if calls != 0 {
		t.Fatal("invalid shape performed source resolution", calls)
	}
	base := ApplyPatch{Workspace: ws}
	if _, e := base.Plan(valid); e == nil || strings.Contains(string(base.Spec().Parameters), contract.SkillResourceStageMode) {
		t.Fatal("default patch exposed staging")
	}
	if !strings.Contains(string(patch.Spec().Parameters), contract.SkillResourceStageMode) {
		t.Fatal("scoped patch missing mode")
	}
	plan, e := patch.Plan(valid)
	if e != nil || !contract.ValidEvidenceDigest(plan.ExecutionBinding) || plan.BeforeHash != "absent" || plan.AfterHash != ref.SHA256 {
		t.Fatal("exact host plan missing", e)
	}
	encoded, _ := json.Marshal(plan)
	if strings.Contains(string(encoded), plan.ExecutionBinding) {
		t.Fatal("private execution binding serialized")
	}
	if v := patch.Execute(context.Background(), valid); v.OK {
		t.Fatal("direct unbound staging")
	}
	registry, e := NewRegistry(patch)
	if e != nil {
		t.Fatal(e)
	}
	bound, e := NewSkillStageRegistry(registry, patch)
	if e != nil {
		t.Fatal(e)
	}
	for _, binding := range []string{"", sha256Reference([]byte("wrong"))} {
		if v := bound.ExecuteWithBinding(context.Background(), "apply_patch", valid, binding); v.OK {
			t.Fatal("missing or wrong binding published")
		}
	}
	if _, e := os.Lstat(filepath.Join(parent, "normalize.awk")); !os.IsNotExist(e) {
		t.Fatal("unbound execution wrote target")
	}
	if v := bound.ExecuteWithBinding(context.Background(), "apply_patch", valid, plan.ExecutionBinding); !v.OK || v.SHA256 != ref.SHA256 {
		t.Fatal("exact bound copy failed", v.Code)
	}
	if v := bound.ExecuteWithBinding(context.Background(), "apply_patch", valid, plan.ExecutionBinding); v.OK {
		t.Fatal("same binding reissued")
	}
}
