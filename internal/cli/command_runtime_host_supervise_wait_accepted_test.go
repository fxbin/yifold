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
	} {
		if got := hostSupervisorWaitAcceptedLiteralV1(tc.args); got != tc.ok {
			t.Fatal(tc.args, got, tc.ok)
		}
	}
}
