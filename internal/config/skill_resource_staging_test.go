package config

import (
	"path/filepath"
	"testing"
)

func TestSkillResourceStagingExplicitConfig(t *testing.T) {
	base := withValidTestProvider(Defaults())
	base.Skills = &SkillsConfig{Enabled: true, ExtraDirs: []string{filepath.Join(t.TempDir(), "external")}}
	off := base.Fingerprint()
	copy := *base.Skills
	copy.MaterializeResources = false
	base.Skills = &copy
	if base.Fingerprint() != off {
		t.Fatal("explicit false changed default config fingerprint")
	}
	copy.MaterializeResources = true
	if base.Fingerprint() == off || Validate(base) != nil {
		t.Fatal("valid exact opt-in lacked distinct identity")
	}
	for _, change := range []func(*SkillsConfig){
		func(s *SkillsConfig) { s.Enabled = false },
		func(s *SkillsConfig) { s.Shared = true },
		func(s *SkillsConfig) { s.Skillshare = true },
		func(s *SkillsConfig) { s.ExtraDirs = nil },
		func(s *SkillsConfig) { s.ExtraDirs = []string{"relative"} },
		func(s *SkillsConfig) { s.ExtraDirs = []string{"/one", "/two"} },
	} {
		c := *base.Skills
		change(&c)
		b := base
		b.Skills = &c
		if Validate(b) == nil {
			t.Fatal("invalid staging config accepted")
		}
	}
}
