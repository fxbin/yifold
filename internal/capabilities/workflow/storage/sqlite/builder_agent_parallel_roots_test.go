package sqlite

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/domain"
)

func builderRootsSQLiteSHA(s string) string {
	return fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(s)))
}
func builderRootsSQLiteFixture(t *testing.T) (string, workflow.BuilderAgentParallelRootsClaimV1) {
	t.Helper()
	at := time.Now().UTC()
	w := builderRootsSQLiteSHA("isolated workspace")
	raw := []byte(`{"name":"Independent comparison","nodes":[{"id":"east","kind":"analyse","goal":"Read east"},{"id":"west","kind":"analyse","goal":"Read west"},{"id":"join","kind":"summarize","goal":"Compare","depends_on":["east","west"]},{"id":"human","kind":"human","goal":"Human review","depends_on":["join"]}]}`)
	r, e := workflow.ReviewBuilderDraft(w, "Check two actual sources", raw)
	if e != nil {
		t.Fatal(e)
	}
	c := workflow.BuilderAgentParallelRootsClaimV1{LaunchID: "parallel-fixture", DraftID: "fixture-draft", DraftRevision: 1, DraftDigest: r.Digest, IntentDigest: r.IntentDigest, Draft: r.Draft,
		ScopeDigest: builderRootsSQLiteSHA("scope"), ConfigFingerprint: builderRootsSQLiteSHA("cfg"), WorkerConfigFingerprint: builderRootsSQLiteSHA("readonly"), AdmissionDigest: builderRootsSQLiteSHA("admission"),
		ProviderPreset: "named-local", ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano), MaxWallSeconds: 180}
	for i := range c.Claims {
		n := c.Draft.Nodes[i]
		c.Claims[i] = workflow.BuilderAgentParallelRootClaimV1{StepID: n.ID, RunID: domain.NewRunID(), CreationEventID: domain.NewID("evt"), SessionID: domain.NewID("session"), GoalDigest: workflow.BuilderAgentParallelGoalDigestV1(n.Goal), Allowance: 2}
	}
	c.ReviewDigest, e = workflow.BuilderAgentParallelReviewDigestV1(w, c)
	if e != nil {
		t.Fatal(e)
	}
	return w, c
}

func TestBuilderAgentParallelRootsV1SQLiteAtomicCold(t *testing.T) {
	p := filepath.Join(t.TempDir(), "workflow.db")
	s, e := Open(p)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	w, c := builderRootsSQLiteFixture(t)
	if _, e = s.ClaimBuilderAgentParallelRootsV1(t.Context(), w, c, "wrong"); e == nil {
		t.Fatal("wrong proof")
	}
	// 12 independent Store connections contend for the original shared key.
	stores := make([]*Store, 12)
	for i := range stores {
		stores[i], e = Open(p)
		if e != nil {
			t.Fatal(e)
		}
		defer stores[i].Close()
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	for _, st := range stores {
		wg.Add(1)
		go func(st *Store) {
			defer wg.Done()
			out, err := st.ClaimBuilderAgentParallelRootsV1(t.Context(), w, c, c.ReviewDigest)
			if err == nil && out.Confirmed {
				won.Add(1)
				return
			}
			if !errors.Is(err, workflow.ErrConflict) {
				t.Errorf("unexpected contender result %v", err)
			}
		}(st)
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatal("winners", won.Load())
	}
	cold, e := s.ReadBuilderAgentParallelRootsV1(t.Context(), w, c.LaunchID)
	if e != nil || cold.Event.Seq != 1 {
		t.Fatal(cold, e)
	}
	for _, root := range c.Claims {
		yes, e := s.HasTaskParallelRunReservationV2(t.Context(), w, root.RunID)
		if e != nil || !yes {
			t.Fatal(root.RunID, e)
		}
	}
	if _, e = s.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: cold.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "east"})}); e == nil {
		t.Fatal("generic append on claim")
	}
	if _, e = s.Append(t.Context(), 0, workflow.EventDraft{WorkflowID: cold.WorkflowID, WorkspaceHash: w, Type: workflow.EventRunCreated, Payload: mustPayload(t, workflow.RunCreatedPayload{Steps: []workflow.StepSpec{{ID: "east", Kind: workflow.StepKindExecute}}, PlanSHA256: "sha256:old", ConfigFingerprint: "sha256:old", AuthorizationSource: "user:old"})}); e == nil {
		t.Fatal("same launch old serial")
	}
	other := appendCreated(t, s, workflow.ID("ordinary-test"), w)[0]
	if _, e = s.Append(t.Context(), 1, workflow.EventDraft{WorkflowID: other.WorkflowID, WorkspaceHash: w, Type: workflow.EventStepStarted, Payload: mustPayload(t, workflow.StepStartedPayload{StepID: "prepare", RunID: string(c.Claims[0].RunID), CreationEventID: c.Claims[0].CreationEventID})}); e == nil {
		t.Fatal("old identity takeover")
	}
	newClaim := c
	newClaim.LaunchID = "different-launch"
	newClaim.ReviewDigest, _ = workflow.BuilderAgentParallelReviewDigestV1(w, newClaim)
	if _, e = s.ClaimBuilderAgentParallelRootsV1(t.Context(), w, newClaim, newClaim.ReviewDigest); e == nil {
		t.Fatal("reservation collision")
	}
	if e = s.Check(t.Context()); e != nil {
		t.Fatal(e)
	}
	// Damaged claim must not make *either* reserved identity available.
	if _, e = s.db.ExecContext(t.Context(), `UPDATE workflow_events SET payload_json=? WHERE workflow_id=?`, []byte(`{}`), cold.WorkflowID); e != nil {
		t.Fatal(e)
	}
	for _, root := range c.Claims {
		if _, e = s.HasTaskParallelRunReservationV2(t.Context(), w, root.RunID); e == nil {
			t.Fatal("damaged claim availability")
		}
	}
}

type builderRootsChildProof struct {
	Path, Workspace string
	Claim           workflow.BuilderAgentParallelRootsClaimV1
}

const builderRootsChildEnv = "YIFOLD_B88_ISOLATED_ROOT_CLAIM_CHILD"

func TestBuilderAgentParallelRootsV1SQLiteCrashChild(t *testing.T) {
	p := os.Getenv(builderRootsChildEnv)
	if p == "" {
		t.Skip("isolated child only")
	}
	if !filepath.IsAbs(p) || filepath.Base(p) != "proof.json" {
		t.Fatal("wrong fixture")
	}
	raw, e := os.ReadFile(p)
	if e != nil {
		t.Fatal(e)
	}
	var proof builderRootsChildProof
	if json.Unmarshal(raw, &proof) != nil || proof.Path != filepath.Join(filepath.Dir(p), "workflow.db") {
		t.Fatal("wrong fixture")
	}
	s, e := Open(proof.Path)
	if e != nil {
		t.Fatal(e)
	}
	out, e := s.ClaimBuilderAgentParallelRootsV1(context.Background(), proof.Workspace, proof.Claim, proof.Claim.ReviewDigest)
	if e != nil || !out.Confirmed {
		t.Fatal(out, e)
	}
	os.Exit(79) // prior commit and independent readback; no Close/normal response.
}
func TestBuilderAgentParallelRootsV1SQLiteCrash(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "workflow.db")
	w, c := builderRootsSQLiteFixture(t)
	raw, _ := json.Marshal(builderRootsChildProof{p, w, c})
	f := filepath.Join(dir, "proof.json")
	if e := os.WriteFile(f, raw, 0600); e != nil {
		t.Fatal(e)
	}
	executable, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	cmd := exec.CommandContext(t.Context(), executable, "-test.run=^TestBuilderAgentParallelRootsV1SQLiteCrashChild$")
	cmd.Env = []string{builderRootsChildEnv + "=" + f, "HOME=" + dir, "TMPDIR=" + dir, "PATH=/usr/bin:/bin"}
	body, e := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(e, &exit) || exit.ExitCode() != 79 {
		t.Fatal(e, string(body))
	}
	s, e := OpenReadOnly(p)
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	out, e := s.ReadBuilderAgentParallelRootsV1(t.Context(), w, c.LaunchID)
	if e != nil || out.Event.Seq != 1 {
		t.Fatal(out, e)
	}
	for _, root := range c.Claims {
		yes, e := s.HasTaskParallelRunReservationV2(t.Context(), w, root.RunID)
		if e != nil || !yes {
			t.Fatal(root.RunID, e)
		}
	}
	if _, e = os.Stat(filepath.Join(dir, "runs.db")); !os.IsNotExist(e) {
		t.Fatal("claim invented Run Journal", e)
	}
}
