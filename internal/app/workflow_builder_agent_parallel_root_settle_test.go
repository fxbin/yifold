package app

import (
	"crypto/sha256"
	"encoding/hex"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/runtime/artifact"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
)

func TestBuilderRootSettlementDeadlineV1(t *testing.T) {
	start := time.Date(2026, 12, 28, 0, 0, 0, 0, time.UTC)
	cfg := config.Defaults()
	cfg.Budget.MaxWallTime = "12s"
	for _, tc := range []struct {
		wall                time.Duration
		valid, created, now time.Duration
		allow               bool
		want                time.Duration
	}{
		{10 * time.Second, 20 * time.Second, time.Second, 9 * time.Second, true, 10 * time.Second},
		{10 * time.Second, 20 * time.Second, time.Second, 10 * time.Second, false, 0},
		{20 * time.Second, 8 * time.Second, time.Second, 7 * time.Second, true, 8 * time.Second},
		{20 * time.Second, 20 * time.Second, time.Second, 13 * time.Second, false, 0},
		{20 * time.Second, 20 * time.Second, time.Second, 0, false, 0},
	} {
		r := workflow.BuilderAgentParallelRootsReservationV1{Event: workflow.Event{OccurredAt: start}, Claim: workflow.BuilderAgentParallelRootsClaimV1{ValidUntil: start.Add(tc.valid).Format(time.RFC3339Nano), MaxWallSeconds: int(tc.wall / time.Second)}}
		p := domain.RunProjection{CreatedAt: start.Add(tc.created), UpdatedAt: start.Add(tc.created)}
		end, e := builderRootSettlementDeadlineV1(r, p, cfg, start.Add(tc.now))
		if tc.allow {
			if e != nil || !end.Equal(start.Add(tc.want)) {
				t.Fatal(tc, end, e)
			}
		} else if e == nil {
			t.Fatal("stale or expired settled", tc)
		}
	}
}

// Marker presence alone excludes cold settlement; no interpretation of
// deadline or future Join identity can convert the original live grant.
func TestBuilderRootSettlementManualOnlyV1(t *testing.T) {
	r := workflow.BuilderAgentParallelRootsReservationV1{}
	if !builderRootManualSettlementAllowedV1(r) {
		t.Fatal("manual marker absent")
	}
	for _, permit := range []*workflow.BuilderAgentParallelAutoJoinPermitV1{
		{},
		{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: "2026-12-28T01:00:00Z"},
		{Mode: workflow.BuilderAgentParallelAutoJoinModeV1, AllowOriginalRootAnswers: true, Deadline: "2030-12-28T01:00:00Z"},
	} {
		r.Claim.AutoJoin = permit
		if builderRootManualSettlementAllowedV1(r) {
			t.Fatal("auto marker survives manual cold gate")
		}
	}
}

func TestBuilderRootNewVerificationArtifactV1(t *testing.T) {
	for _, mode := range []string{"normal", "shard-link", "file-link", "changed-shard"} {
		t.Run(mode, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("B96 private POSIX artifact mode and alias fixture; not Windows runtime evidence")
			}
			root, e := filepath.EvalSymlinks(t.TempDir())
			if e != nil {
				t.Fatal(e)
			}
			storeRoot := filepath.Join(root, "artifacts")
			hashes := filepath.Join(storeRoot, "sha256")
			if e = os.MkdirAll(hashes, 0o700); e != nil {
				t.Fatal(e)
			}
			external := filepath.Join(root, "outside")
			if e = os.Mkdir(external, 0o700); e != nil {
				t.Fatal(e)
			}
			outside := filepath.Join(external, "untouched")
			if e = os.WriteFile(outside, []byte("fixed"), 0o600); e != nil {
				t.Fatal(e)
			}
			body := []byte("{\"kind\":\"new plan\"}")
			sum := sha256.Sum256(contract.RedactJSON(body))
			h := hex.EncodeToString(sum[:])
			shard := filepath.Join(hashes, h[:2])
			target := filepath.Join(shard, h)
			switch mode {
			case "shard-link":
				if e = os.Symlink(external, shard); e != nil {
					t.Fatal(e)
				}
			case "file-link":
				if e = os.Mkdir(shard, 0o700); e != nil {
					t.Fatal(e)
				}
				if e = os.Symlink(outside, target); e != nil {
					t.Fatal(e)
				}
			}
			a := builderRootNewVerificationArtifact{Store: artifact.Store{Root: storeRoot, MaxBytes: 4096, PreviewSize: 128}, unchanged: func() bool { return true }}
			ref, e := a.Put(body, "application/json")
			if mode == "shard-link" || mode == "file-link" {
				if e == nil || a.confirm() {
					t.Fatal("artifact write alias accepted", ref, e)
				}
			} else {
				if e != nil || !a.confirm() || ref.SHA256 != "sha256:"+h {
					t.Fatal(ref, e)
				}
				if mode == "changed-shard" {
					if e = os.Rename(shard, shard+"-original"); e != nil {
						t.Fatal(e)
					}
					if e = os.Mkdir(shard, 0o700); e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(target, body, 0o600); e != nil {
						t.Fatal(e)
					}
					if a.confirm() {
						t.Fatal("same bytes substituted shard")
					}
				}
			}
			got, e := os.ReadFile(outside)
			if e != nil || string(got) != "fixed" {
				t.Fatal("foreign content changed", e)
			}
			entries, e := os.ReadDir(external)
			if e != nil || len(entries) != 1 || entries[0].Name() != "untouched" {
				t.Fatal("foreign tree changed", entries, e)
			}
		})
	}
}
