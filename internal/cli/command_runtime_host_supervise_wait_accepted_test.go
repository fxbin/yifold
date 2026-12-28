package cli

import "testing"

func TestHostSupervisorWaitAcceptedLiteralV1(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{nil, true},
		{[]string{"--workspace", "wait-accepted"}, true},
		{[]string{"--workspace", "-wait-accepted"}, true},
		{[]string{"--workspace", "--wait-accepted"}, true}, // value, not the opt-in flag
		{[]string{"--workspace=--wait-accepted"}, true},
		{[]string{"--wait-accepted"}, true},
		{[]string{"--check-only", "--wait-accepted"}, true},
		{[]string{"--wait-accepted", "--task", "original:1:workflow:1"}, true},
		{[]string{"--wait-accepted", "--wait-accepted"}, false},
		{[]string{"-wait-accepted"}, false},
		{[]string{"--wait-accepted=true"}, false},
		{[]string{"--wait-accepted=false"}, false},
		{[]string{"--workspace", "--record-launch-witness"}, true},
		{[]string{"--record-launch-witness"}, false},
		{[]string{"--wait-accepted", "--record-launch-witness"}, true},
		{[]string{"--wait-accepted", "-record-launch-witness"}, false},
		{[]string{"--wait-accepted", "--record-launch-witness=true"}, false},
		{[]string{"--wait-accepted", "--record-launch-witness", "--record-launch-witness"}, false},
	} {
		if got := hostSupervisorWaitAcceptedLiteralV1(tc.args); got != tc.ok {
			t.Fatal(tc.args, got, tc.ok)
		}
	}
}

func TestHostSupervisorWitnessStrictArgumentsV1(t *testing.T) {
	base := []string{"--workspace", "/fixture/workspace", "--state-dir", "/fixture/state", "--config", "/fixture/config", "--task", "original:1:wf:1", "--wait-accepted", "--record-launch-witness"}
	if !hostSupervisorWitnessArgsV1(base) || !hostSupervisorWitnessArgsV1(append(append([]string{}, base...), "--check-only")) {
		t.Fatal("exact original witness arguments rejected")
	}
	for _, tail := range [][]string{{"--workspace", "/other"}, {"--config", "/other"}, {"--record-launch-witness"}, {"--timeout=1m"}, {"--json"}, {"--check-only=true"}} {
		if hostSupervisorWitnessArgsV1(append(append([]string{}, base...), tail...)) {
			t.Fatal("ambiguous new witness launch accepted", tail)
		}
	}
	id := "0123456789abcdef0123456789abcdef"
	cold := []string{id, "--workspace", "/fixture/workspace", "--state-dir", "/fixture/state", "--json"}
	if !supervisorWitnessColdArgsV1(cold) {
		t.Fatal("exact witness read rejected")
	}
	for _, tail := range [][]string{{"--workspace", "/other"}, {"--config", "/other"}, {"--json"}, {id}} {
		if supervisorWitnessColdArgsV1(append(append([]string{}, cold...), tail...)) {
			t.Fatal("ambiguous cold witness accepted", tail)
		}
	}
}
