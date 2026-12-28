package app

import (
	"fmt"
	"github.com/fxbin/yifold/internal/domain"
	"testing"
)

func TestReferenceCandidateWitnessesV1(t *testing.T) {
	const name = "fixture"
	const main = "---\nname: fixture\ndescription: reference example\ndisable-model-invocation: true\nuser-invocable: true\n---\nread local reference\n"
	const doc = "plain reference\n"
	base := func(tool string) []domain.Event {
		v := candidateSourceFixtureEvents(t, tool, "candidate-skill/fixture/SKILL.md", main)
		other := candidateSourceFixtureEvents(t, tool, "candidate-skill/fixture/references/guide.md", doc)
		id := domain.OperationID("other")
		for i := range other {
			other[i].Seq += 4
			other[i].EventHash = fmt.Sprintf("%064x", other[i].Seq)
			other[i].OperationID = &id
		}
		return append(v, other...)
	}
	for _, tc := range []struct {
		name   string
		mutate func(w, r []domain.Event) ([]domain.Event, []domain.Event)
		ok     bool
	}{
		{"exact", func(w, r []domain.Event) ([]domain.Event, []domain.Event) { return w, r }, true},
		{"missing second", func(w, r []domain.Event) ([]domain.Event, []domain.Event) { return w[:4], r }, false},
		{"duplicate started", func(w, r []domain.Event) ([]domain.Event, []domain.Event) { return append(w, w[1]), r }, false},
		{"wrong path", func(w, r []domain.Event) ([]domain.Event, []domain.Event) {
			candidateSourceModify(t, &w[5], func(m map[string]any) { m["planned_path"] = "candidate-skill/fixture/references/../guide.md" })
			return w, r
		}, false},
		{"unknown", func(w, r []domain.Event) ([]domain.Event, []domain.Event) {
			w[6].Type = domain.EventOperationReconciled
			return w, r
		}, false},
		{"missing full read", func(w, r []domain.Event) ([]domain.Event, []domain.Event) { return w, r[:4] }, false},
		{"partial second read", func(w, r []domain.Event) ([]domain.Event, []domain.Event) {
			candidateSourceModify(t, &r[6], func(m map[string]any) { m["result"].(map[string]any)["truncated"] = true })
			candidateSourceModify(t, &r[7], func(m map[string]any) { m["truncated"] = true })
			return w, r
		}, false},
		{"same length changed read", func(w, r []domain.Event) ([]domain.Event, []domain.Event) {
			candidateSourceModify(t, &r[6], func(m map[string]any) {
				m["result"].(map[string]any)["data"].(map[string]any)["content"] = "other reference\n"
			})
			candidateSourceModify(t, &r[7], func(m map[string]any) { m["data"].(map[string]any)["content"] = "other reference\n" })
			return w, r
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, r := tc.mutate(base("apply_patch"), base("read_file"))
			files, d, ok := referenceCandidateWitnesses(name, w, r, 9)
			if ok != tc.ok || ok && (len(files) != 2 || d == "" || files[0].WorkerPatchSequence != 3 || files[1].WorkerPatchSequence != 7) || !ok && (files != nil || d != "") {
				t.Fatal("wrong witness result", ok)
			}
		})
	}
}
