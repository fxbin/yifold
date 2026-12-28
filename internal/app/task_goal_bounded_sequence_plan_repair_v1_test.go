package app

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestGoalBoundedRepairPhysicalPrefixV1(t *testing.T) {
	for _, tc := range []struct {
		name      string
		count     int
		positions []int
		want      bool
	}{
		{"two-empty", 2, nil, true}, {"two-all-claimed", 2, []int{1}, false},
		{"four-empty", 4, nil, true}, {"four-partial", 4, []int{1}, true}, {"four-gap", 4, []int{2}, false}, {"four-late-gap", 4, []int{1, 3}, false}, {"four-all-claimed", 4, []int{1, 2, 3}, false},
		{"eight-partial", 8, []int{1, 2, 3, 4, 5, 6}, true}, {"eight-all-claimed", 8, []int{1, 2, 3, 4, 5, 6, 7}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := boundedSequenceFixtureV3(t, tc.count)
			at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
			d := GoalSequenceContinuationDecisionV2{ReviewDigest: r.Digest, AcceptedAt: at, ExpiresAt: at.Add(goalContinuationTTL), Reason: "原有限许可"}
			rec, e := goalSequenceGrantDecisionV3(r, d)
			if e != nil {
				t.Fatal(e)
			}
			root := t.TempDir()
			base, e := os.OpenRoot(root)
			if e != nil {
				t.Fatal(e)
			}
			defer base.Close()
			raw, e := canonicaljson.Marshal(rec)
			if e != nil {
				t.Fatal(e)
			}
			gn, _ := goalSequenceGrantNamesV3(r)
			if e = writeResidentReceipt(base, gn, raw); e != nil {
				t.Fatal(e)
			}
			pin, e := goalSequenceReadGrantV3(base, r, rec.GrantDigest)
			if e != nil {
				t.Fatal(e)
			}
			previous := ""
			var expected []goalSequenceAcceptedProofV2
			for i := 1; i <= len(r.Tail); i++ {
				item := r.Tail[i-1]
				c := goalSequenceStageClaimV3{Version: 3, GrantDigest: rec.GrantDigest, ReviewDigest: r.Digest, Ordinal: i + 1, TaskID: item.TaskID, CriterionID: item.CriterionID, Decision: d, PreviousStageDigest: previous, Predecessor: boundedProofV3(r, i-1)}
				c.StageDigest, e = goalSequenceStageDigestV3(c)
				if e != nil {
					t.Fatal(e)
				}
				previous = c.StageDigest
				for _, j := range tc.positions {
					if j == i {
						body, e := canonicaljson.Marshal(c)
						if e != nil {
							t.Fatal(e)
						}
						if e = writeResidentReceipt(base, goalSequenceClaimNameV3(r, i), body); e != nil {
							t.Fatal(e)
						}
						expected = append(expected, c.Predecessor)
					}
				}
			}
			claims, e := goalBoundedRepairClaimsV1(base, r, pin)
			if (e == nil) != tc.want {
				t.Fatal("unexpected original prefix result", e)
			}
			if !tc.want {
				return
			}
			if len(claims) != len(tc.positions) {
				t.Fatal("claim count inferred incorrectly")
			}
			expected = append(expected, boundedProofV3(r, len(claims)))
			if e = goalBoundedRepairPinsV1(base, r, pin, claims, expected); e != nil {
				t.Fatal(e)
			}
			if len(claims) > 0 {
				f := claims[0].file
				if e = os.WriteFile(filepath.Join(root, f.Name), append(bytes.Clone(f.Raw), ' '), 0600); e != nil {
					t.Fatal(e)
				}
				if e = goalBoundedRepairPinsV1(base, r, pin, claims, expected); e == nil {
					t.Fatal("changed actual claim pin accepted")
				}
				if _, e = goalBoundedRepairClaimsV1(base, r, pin); e == nil {
					t.Fatal("noncanonical actual claim accepted")
				}
			} else {
				name := goalSequenceClaimNameV3(r, 1)
				if e = os.Symlink("missing", filepath.Join(root, name)); e != nil {
					t.Fatal(e)
				}
				if e = goalBoundedRepairPinsV1(base, r, pin, claims, expected); e == nil {
					t.Fatal("actual alias was considered absent")
				}
				if _, e = goalBoundedRepairClaimsV1(base, r, pin); e == nil {
					t.Fatal("nonregular claim accepted")
				}
			}
		})
	}
}
