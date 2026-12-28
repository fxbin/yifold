package app

import (
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"strings"
	"testing"
)

func TestMCPAuthorSelectionDigestBoundaries(t *testing.T) {
	// 纯预演：同一已回放合成事件的观察摘要；完整Journal另由真实CLI E2E验证。
	e := mcpLearningFixture(t)
	r := mcpLearningObservations(e)
	if len(r.Observations) != 1 {
		t.Fatal("no source observation")
	}
	o := r.Observations[0]
	if !contract.ValidEvidenceDigest(o.ObservationDigest) {
		t.Fatal("missing observation identity")
	}
	d, err := mcpLearningObservationDigest(e[0].RunID, e[0].WorkspaceHash, o)
	if err != nil || d != o.ObservationDigest {
		t.Fatal("same source observation not stable")
	}
	for _, mutate := range []func(*SkillMCPLearningObservation){func(o *SkillMCPLearningObservation) { o.Business.TerminalSequence++ }, func(o *SkillMCPLearningObservation) { o.CatalogDigest = "sha256:" + strings.Repeat("f", 64) }, func(o *SkillMCPLearningObservation) { o.DiscoveryApproval.GrantEventHash = strings.Repeat("f", 64) }} {
		other := o
		mutate(&other)
		x, e := mcpLearningObservationDigest(e[0].RunID, e[0].WorkspaceHash, other)
		if e != nil || x == d {
			t.Fatal("different original evidence not bound")
		}
	}
	x, _ := mcpLearningObservationDigest(domain.RunID("different"), e[0].WorkspaceHash, o)
	y, _ := mcpLearningObservationDigest(e[0].RunID, "sha256:"+strings.Repeat("b", 64), o)
	if x == d || y == d {
		t.Fatal("scope not bound")
	}
}

func TestMCPAuthorStateFoldedContainment(t *testing.T) {
	if !independentMCPAuthorScopes("/fixture/workspace", "/fixture/source", "/fixture/source-sibling") {
		t.Fatal("disjoint sibling roots rejected")
	}
	for _, paths := range [][3]string{
		{"/fixture/workspace", "/fixture/source", "/fixture/workspace/author"},
		{"/fixture/Workspace", "/fixture/source", "/fixture/WORKSPACE/author"},
		{"/fixture/workspace", "/fixture/source", "/fixture"},
		{"/fixture/Workspace", "/fixture/WORKSPACE/source", "/fixture/author"},
		{"/fixture/workspace", "/fixture", "/other/author"},
		{"/fixture/workspace", "/fixture/Source", "/fixture/source/author"},
		{"/fixture/workspace", "/fixture/source", "/fixture/SOURCE"},
	} {
		if independentMCPAuthorScopes(paths[0], paths[1], paths[2]) {
			t.Fatal("case-folded physical ancestry accepted", paths)
		}
	}
}
