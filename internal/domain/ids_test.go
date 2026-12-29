package domain

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

func TestGeneratedIdentityRedactionCollisionB357(t *testing.T) {
	const hazard = "AA-sk-abcdefghijklmnoA"
	const safe = "AA-xk-abcdefghijklmnoA"
	bad, e := base64.RawURLEncoding.Strict().DecodeString(hazard)
	if e != nil || len(bad) != 16 {
		t.Fatal("bad fixture")
	}
	good, e := base64.RawURLEncoding.Strict().DecodeString(safe)
	if e != nil || len(good) != 16 {
		t.Fatal("safe fixture")
	}
	stamp := time.Unix(1767000000, 123).UTC()
	for _, prefix := range []string{"run", "evt", "session", "task", "wfl"} {
		calls := 0
		got := newIDWithEntropyV1(prefix, func(p []byte) (int, error) {
			calls++
			if calls == 1 {
				return copy(p, bad), nil
			}
			if calls == 2 {
				return copy(p, good), nil
			}
			t.Fatal("unexpected entropy read")
			return 0, nil
		}, func() time.Time { return stamp })
		if calls != 2 || got != prefix+"_1767000000000000123_"+safe || strings.Contains(got, "-sk-") {
			t.Fatal("generated identity shape changed")
		}
	}
}
