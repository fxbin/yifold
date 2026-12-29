package contract

import (
	"strings"
	"testing"
	"time"
)

func scopedLedgerDigestV1(v string) string { return "sha256:" + strings.Repeat(v, 64) }
func scopedLedgerFixtureV1(t *testing.T) (ScopedPermissionGrantV1, ScopedPermissionConsumptionV1, ScopedPermissionRevocationV1) {
	t.Helper()
	at := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	subject := ScopedPermissionSubjectV1{WorkspaceHash: scopedLedgerDigestV1("1"), TaskID: "task_program", TaskRevision: 1, SessionID: "session_original", RunID: "run_program", Role: "program", ConfigFingerprint: scopedLedgerDigestV1("2"), ToolManifestDigest: scopedLedgerDigestV1("3")}
	p := ScopedPermissionProgramV1{SubjectRunID: subject.RunID, PlanDigest: scopedLedgerDigestV1("4"), ArgumentsDigest: scopedLedgerDigestV1("5"), CWD: ".", WorkspaceObservation: scopedLedgerDigestV1("6"), ExecutableDigest: scopedLedgerDigestV1("7"), RunnerDigest: scopedLedgerDigestV1("8"), NoNetwork: true}
	review := ScopedPermissionReviewV1{Version: 1, Mode: ScopedPermissionSmartV1, ScopeKind: "session", ScopeID: subject.SessionID, ScopeRevision: 1, ScopeAnchorDigest: scopedLedgerDigestV1("9"), IssuedAt: at, ExpiresAt: at.Add(time.Hour), Subjects: []ScopedPermissionSubjectV1{subject}, Programs: []ScopedPermissionProgramV1{p}, Budget: ScopedPermissionBudgetV1{MaxActions: 2, MaxPrograms: 2}}
	digest, e := review.ReviewDigest()
	if e != nil {
		t.Fatal(e)
	}
	g := ScopedPermissionGrantV1{Version: 1, GrantID: "grant_fixture", OwnerScopeDigest: scopedLedgerDigestV1("a"), PrincipalDigest: scopedLedgerDigestV1("b"), Review: review, ReviewDigest: digest, ConsentID: "consent_fixture", ConsentProofDigest: scopedLedgerDigestV1("c"), ApprovedAt: at}
	c := ScopedPermissionConsumptionV1{Subject: subject, TurnID: "turn_a", OperationID: "op_a", AskSequence: 8, AskEventHash: scopedLedgerDigestV1("d"), AttemptSequence: 9, AttemptEventHash: scopedLedgerDigestV1("a"), OperationFingerprint: scopedLedgerDigestV1("e"), ArgumentsDigest: p.ArgumentsDigest, SourceProofDigest: scopedLedgerDigestV1("f"), Tool: "exec_command", Program: &p}
	r := ScopedPermissionRevocationV1{PrincipalDigest: g.PrincipalDigest, ConsentID: "consent_revoke", ConsentProofDigest: scopedLedgerDigestV1("1")}
	return g, c, r
}

func TestScopedPermissionLedgerPureV1(t *testing.T) {
	g, c, r := scopedLedgerFixtureV1(t)
	raw, e := EncodeScopedPermissionGrantV1(g)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = DecodeScopedPermissionGrantV1(raw); e != nil {
		t.Fatal(e)
	}
	h, e := ScopedPermissionGenesisHeadV1(g)
	if e != nil {
		t.Fatal(e)
	}
	ev, e := NewScopedPermissionLedgerEventV1(g, h, g.ApprovedAt.Add(time.Second), &c, nil)
	if e != nil {
		t.Fatal(e)
	}
	snapshot, e := ProjectScopedPermissionLedgerV1(g, []ScopedPermissionLedgerEventV1{ev})
	if e != nil || snapshot.Usage.ConsumedActions != 1 || snapshot.Usage.ConsumedPrograms != 1 {
		t.Fatal(snapshot, e)
	}
	// Once-only fixed Program selector cannot be repeated under a fresh native Ask.
	c.OperationID = "op_b"
	c.AskEventHash = scopedLedgerDigestV1("2")
	c.AttemptEventHash = scopedLedgerDigestV1("3")
	again, e := NewScopedPermissionLedgerEventV1(g, snapshot.Head, g.ApprovedAt.Add(2*time.Second), &c, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ProjectScopedPermissionLedgerV1(g, []ScopedPermissionLedgerEventV1{ev, again}); e == nil {
		t.Fatal("program replay permitted")
	}
	if _, e = NewScopedPermissionLedgerEventV1(g, snapshot.Head, g.Review.ExpiresAt, &c, nil); e == nil {
		t.Fatal("expiry inclusive accepted")
	}
	revoked, e := NewScopedPermissionLedgerEventV1(g, snapshot.Head, g.Review.ExpiresAt, nil, &r)
	if e != nil {
		t.Fatal(e)
	}
	done, e := ProjectScopedPermissionLedgerV1(g, []ScopedPermissionLedgerEventV1{ev, revoked})
	if e != nil || !done.Usage.Revoked || done.Usage.ConsumedPrograms != 1 {
		t.Fatal(done, e)
	}
	if _, e = ProjectScopedPermissionLedgerV1(g, []ScopedPermissionLedgerEventV1{ev, revoked, again}); e == nil {
		t.Fatal("post-revoke consumption accepted")
	}
	forged := ev
	forged.Consumption.SourceProofDigest = scopedLedgerDigestV1("1")
	if _, e = ProjectScopedPermissionLedgerV1(g, []ScopedPermissionLedgerEventV1{forged}); e == nil {
		t.Fatal("hash-tampered event accepted")
	}
}

func TestScopedPermissionLedgerPureV1NoRefillOrScopeDrift(t *testing.T) {
	g, c, _ := scopedLedgerFixtureV1(t)
	scope, e := g.ScopeKey()
	if e != nil {
		t.Fatal(e)
	}
	alternate := g
	alternate.GrantID = "grant_alternate"
	alternate.Review.ScopeRevision++
	alternate.ReviewDigest, _ = alternate.Review.ReviewDigest()
	same, e := alternate.ScopeKey()
	if e != nil || same != scope {
		t.Fatal("scope key refill", same, e)
	}
	h, _ := ScopedPermissionGenesisHeadV1(g)
	for _, name := range []string{"scope", "role", "program", "argument", "non-network", "source proof", "operation", "consent", "attempt sequence", "attempt hash", "same event hash", "zero attempt hash"} {
		t.Run(name, func(t *testing.T) {
			bad := g
			request := c
			p := *c.Program
			request.Program = &p
			switch name {
			case "scope":
				request.Subject.TaskRevision++
			case "role":
				request.Subject.Role = "worker"
			case "program":
				p.CommandIndex++
			case "argument":
				request.ArgumentsDigest = scopedLedgerDigestV1("2")
			case "non-network":
				p.NoNetwork = false
			case "source proof":
				request.SourceProofDigest = "unknown"
			case "operation":
				request.OperationID = ""
			case "attempt sequence":
				request.AttemptSequence++
			case "attempt hash":
				request.AttemptEventHash = "invalid"
			case "same event hash":
				request.AttemptEventHash = request.AskEventHash
			case "zero attempt hash":
				request.AttemptEventHash = "sha256:" + strings.Repeat("0", 64)
			case "consent":
				bad.ConsentProofDigest = "unknown"
			}
			if _, e := NewScopedPermissionLedgerEventV1(bad, h, g.ApprovedAt, &request, nil); e == nil {
				t.Fatal("invalid request accepted")
			}
		})
	}
}
