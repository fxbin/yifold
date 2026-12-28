package app

import (
	"github.com/fxbin/yifold/internal/config"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSkillAuthorArgumentShape(t *testing.T) {
	got, ok := skillAuthorArgumentShape([]string{"./fixture-cli", "--canonical", "private-file", "--option=private", "--api-key=secret", "value", "--", "--unexpected"}, "MODE=--canonical\n")
	want := []string{"./fixture-cli", "--canonical", "<ARG_1>", "<ARG_2>", "<ARG_3>", "<ARG_4>", "<ARG_5>", "<ARG_6>"}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("unsafe or mismatched shape %v", got)
	}
	// A dash-prefixed token after an option can be input data, not syntax.
	got, ok = skillAuthorArgumentShape([]string{"./fixture-cli", "--input", "--private-customer-123"}, "--input VALUE\n")
	if !ok || strings.Contains(strings.Join(got, " "), "--private-customer-123") {
		t.Fatal("dash-prefixed positional value exposed in draft")
	}
	if _, ok := skillAuthorArgumentShape([]string{"./fixture-cli", "--undocumented-private", "value"}, " --other VALUE\n"); ok {
		t.Fatal("undocumented first argument exposed")
	}
	got, ok = skillAuthorArgumentShape([]string{"./fixture-cli", "--option=private", "--flag"}, " --option=VALUE\n")
	if !ok || !reflect.DeepEqual(got, []string{"./fixture-cli", "--option=<VALUE>", "<ARG_1>"}) {
		t.Fatalf("option value or later token not masked: %v", got)
	}
	for _, a := range [][]string{{"/bin/sh", "-c", "echo private"}, {"/private/path/fixture-cli", "--flag", strings.Repeat("x", 8193)}} {
		if _, ok := skillAuthorArgumentShape(a, "--flag VALUE\n"); ok {
			t.Fatal("unsafe command was converted into an author shape")
		}
	}
	got, ok = skillAuthorArgumentShape([]string{"/private/path/fixture-cli", "--flag", "path"}, "--flag VALUE\n")
	if !ok || !reflect.DeepEqual(got, []string{"fixture-cli", "--flag", "<ARG_1>"}) {
		t.Fatal("absolute path leaked or shape invalid")
	}
}

func TestSkillAuthorDestinationNoWritesOrDiscoveryRootOverlap(t *testing.T) {
	canonical := func() string {
		p, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	home, workspace := canonical(), canonical()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	cfg := config.Defaults()
	cfg.Skills = &config.SkillsConfig{Enabled: true}
	a, err := observeSkillAuthorDestination(workspace, "candidate-name", cfg)
	if err != nil || a.candidate != nil {
		t.Fatalf("clean proposed missing directory blocked %v", err)
	}
	b, err := observeSkillAuthorDestination(workspace, "candidate-name", cfg)
	if err != nil || !sameSkillAuthorDestination(a, b) {
		t.Fatal("read-only destination observation not stable")
	}
	if _, err := os.Lstat(filepath.Join(workspace, "candidate-skill")); !os.IsNotExist(err) {
		t.Fatal("observation created candidate parent")
	}
	caseAlias := cfg
	caseAlias.Skills = &config.SkillsConfig{Enabled: true, ExtraDirs: []string{filepath.Join(workspace, "CANDIDATE-SKILL")}}
	if _, err := observeSkillAuthorDestination(workspace, "candidate-name", caseAlias); err == nil {
		t.Fatal("missing case-alias discovery root overlaps future candidate")
	}
	candidate := filepath.Join(workspace, "candidate-skill", "candidate-name")
	if err := os.MkdirAll(candidate, 0700); err != nil {
		t.Fatal(err)
	}
	b, err = observeSkillAuthorDestination(workspace, "candidate-name", cfg)
	if err != nil || b.candidate == nil || sameSkillAuthorDestination(a, b) {
		t.Fatal("empty existing candidate directory not separately observed")
	}
	bad := cfg
	bad.Skills = &config.SkillsConfig{Enabled: true, ExtraDirs: []string{filepath.Join(workspace, "candidate-skill")}}
	if _, err := observeSkillAuthorDestination(workspace, "candidate-name", bad); err == nil {
		t.Fatal("candidate inside discovered root accepted")
	}
	if err := os.WriteFile(filepath.Join(candidate, "SKILL.md"), []byte("private-existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := observeSkillAuthorDestination(workspace, "candidate-name", cfg); err == nil {
		t.Fatal("nonempty candidate could be overwritten")
	}
	if raw, err := os.ReadFile(filepath.Join(candidate, "SKILL.md")); err != nil || string(raw) != "private-existing" {
		t.Fatal("candidate was edited", err)
	}
}
