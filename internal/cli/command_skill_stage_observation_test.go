package cli

import (
	"strings"
	"testing"
)

func TestSkillStageObservationExactCLIGrammar(t *testing.T) {
	good := []string{"--skill-stage-publication", "--workspace", "/workspace", "--state-dir", "/state", "--config", "/cfg", "--operation-id", "op_123_abcdefghijklmnopqrstuv", "--started-event-hash", strings.Repeat("a", 64), "--json", "run_123_abcdefghijklmnopqrstuv"}
	if !IsSkillStageObservationCommand(good) {
		t.Fatal("exact command refused")
	}
	for _, extra := range [][]string{{"--events"}, {"--json"}, {"--skill-stage-publication"}, {"--mode", "foo"}, {"--workspace", "/other"}, {"--trial-activation"}, {"--unknown"}} {
		if IsSkillStageObservationCommand(append(append([]string(nil), good...), extra...)) {
			t.Fatal("extra flag accepted", extra)
		}
	}
	for _, i := range []int{0, 11, 12} {
		bad := append([]string{}, good[:i]...)
		bad = append(bad, good[i+1:]...)
		if IsSkillStageObservationCommand(bad) {
			t.Fatal("required field optional", i)
		}
	}
	for i, v := range map[int]string{2: ".", 4: "/state/../else", 6: "config", 8: "bad", 10: strings.Repeat("A", 64)} {
		bad := append([]string(nil), good...)
		bad[i] = v
		if IsSkillStageObservationCommand(bad) {
			t.Fatal("malformed field accepted", i)
		}
	}
}
