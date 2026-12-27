package app

import (
	"slices"
	"strings"
	"testing"
)

func TestNativeTodoReminderBackgroundChildArgsStrict(t *testing.T) {
	const marker = NativeTodoReminderBackgroundChildFlag
	mandate := "mandate_1_" + strings.Repeat("a", 22)
	wait := "wait_1_" + strings.Repeat("b", 22)
	outer := "sha256:" + strings.Repeat("c", 64)
	launch := "sha256:" + strings.Repeat("d", 64)
	want := NativeTodoReminderBackgroundChildArgs{MandateID: mandate, Revision: 3, WaitID: wait, ReviewDigest: outer, LaunchDigest: launch}
	raw := []string{marker, mandate, "3", wait, outer, launch}
	got, err := ParseNativeTodoReminderBackgroundChildArgs(raw)
	if err != nil || got != want || !slices.Equal(raw, nativeTodoReminderBackgroundChildArgv(got)) || !HasNativeTodoReminderBackgroundChildMarker(raw) {
		t.Fatalf("valid fixed argv rejected: %v", err)
	}
	set := func(i int, s string) []string { copy := slices.Clone(raw); copy[i] = s; return copy }
	for name, args := range map[string][]string{
		"missing": raw[:5], "extra": append(slices.Clone(raw), "--state-dir"),
		"duplicate": append(slices.Clone(raw), marker), "marker elsewhere": append([]string{"--other"}, raw...),
		"marker suffix": set(0, marker+"=true"), "empty id": set(1, ""), "traversal": set(1, "../private"),
		"zero rev": set(2, "0"), "leading zero": set(2, "03"), "signed": set(2, "+3"), "float": set(2, "3.0"),
		"max": set(2, "9007199254740990"), "overflow": set(2, "18446744073709551616"), "newline": set(3, wait+"\n"),
		"wrong wait type": set(3, mandate), "raw digest": set(4, strings.Repeat("a", 64)), "zero digest": set(5, "sha256:"+strings.Repeat("0", 64)),
		"same digest": set(5, outer), "upper digest": set(5, strings.ToUpper(launch)),
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := ParseNativeTodoReminderBackgroundChildArgs(args); err == nil || got != (NativeTodoReminderBackgroundChildArgs{}) {
				t.Fatal("malformed fixed argv accepted")
			}
		})
	}
	for _, args := range [][]string{{marker + "=true"}, {"x", marker}, {marker, marker}} {
		if !HasNativeTodoReminderBackgroundChildMarker(args) {
			t.Fatal("malformed reserved marker could fall through to GUI")
		}
	}
	for _, args := range [][]string{{}, {"--normal"}, {"unrelated", "yifold"}} {
		if HasNativeTodoReminderBackgroundChildMarker(args) {
			t.Fatal("ordinary launch misclassified")
		}
	}
}
