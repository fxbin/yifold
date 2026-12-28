package app

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestNativeSignalBackgroundChildArgsStrict(t *testing.T) {
	marker := NativeSignalBackgroundChildFlag
	mandate := "mandate_1_" + strings.Repeat("a", 22)
	watch := "watch_" + strings.Repeat("b", 64)
	outer := "sha256:" + strings.Repeat("c", 64)
	launch := "sha256:" + strings.Repeat("d", 64)
	want := NativeSignalBackgroundChildArgs{MandateID: mandate, Revision: nativeMaxSignalRevision - 1, WatchID: watch, ReviewDigest: outer, LaunchDigest: launch}
	raw := []string{marker, mandate, strconv.FormatUint(want.Revision, 10), watch, outer, launch}
	got, err := ParseNativeSignalBackgroundChildArgs(raw)
	if err != nil || got != want || !slices.Equal(raw, nativeSignalBackgroundChildArgv(got)) || !HasNativeSignalBackgroundChildMarker(raw) {
		t.Fatal("valid fixed original scope rejected")
	}
	set := func(i int, s string) []string { r := slices.Clone(raw); r[i] = s; return r }
	for name, args := range map[string][]string{
		"missing": raw[:5], "extra": append(slices.Clone(raw), "--state-dir"), "duplicate": append(slices.Clone(raw), marker), "marker elsewhere": append([]string{"--other"}, raw...),
		"marker suffix": set(0, marker+"=1"), "todo marker": set(0, NativeTodoReminderBackgroundChildFlag), "mixed": append(slices.Clone(raw), NativeTodoReminderBackgroundChildFlag),
		"empty mandate": set(1, ""), "traversal": set(1, "../private"), "zero": set(2, "0"), "leading zero": set(2, "03"), "signed": set(2, "+3"), "decimal": set(2, "3.0"), "max": set(2, strconv.FormatUint(nativeMaxSignalRevision, 10)), "overflow": set(2, "18446744073709551616"),
		"wrong watch": set(3, "wait_1_"+strings.Repeat("b", 22)), "newline": set(3, watch+"\n"), "uppercase": set(3, strings.ToUpper(watch)),
		"raw digest": set(4, strings.Repeat("c", 64)), "zero digest": set(5, "sha256:"+strings.Repeat("0", 64)), "same digest": set(5, outer), "uppercase digest": set(5, strings.ToUpper(launch)),
	} {
		t.Run(name, func(t *testing.T) {
			if got, e := ParseNativeSignalBackgroundChildArgs(args); e == nil || got != (NativeSignalBackgroundChildArgs{}) {
				t.Fatal("invalid original scope accepted")
			}
		})
	}
	for _, args := range [][]string{{marker + "=1"}, {"unrelated", marker}, {marker, marker}, {NativeTodoReminderBackgroundChildFlag, marker}} {
		if !HasNativeSignalBackgroundChildMarker(args) {
			t.Fatal("reserved marker could fall through to GUI")
		}
	}
	for _, args := range [][]string{{}, {"unrelated"}, {NativeTodoReminderBackgroundChildFlag}} {
		if HasNativeSignalBackgroundChildMarker(args) {
			t.Fatal("normal or independent todo marker misclassified")
		}
	}
}
