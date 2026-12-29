package decision

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

type exactEvidenceResolverB119 func(context.Context, EvidenceRef) (EvidenceResolution, error)

func (resolve exactEvidenceResolverB119) Resolve(ctx context.Context, ref EvidenceRef) (EvidenceResolution, error) {
	return resolve(ctx, ref)
}

func TestVerifyEvidenceRequiresExactResolvedDigestB119(t *testing.T) {
	refs := []struct {
		name     string
		ref      EvidenceRef
		expected string
	}{
		{"journal", fixtureJournalEvidence(), fixtureEventHash},
		{"artifact", EvidenceRef{Kind: EvidenceKindArtifact, Digest: fixtureArtifactDigest}, fixtureArtifactDigest},
		{"test", EvidenceRef{Kind: EvidenceKindTestResult, Digest: fixtureArtifactDigest}, fixtureArtifactDigest},
		{"git", EvidenceRef{Kind: EvidenceKindGitCommit, CommitID: fixtureCommitID}, fixtureCommitID},
		{"git_sha256", EvidenceRef{Kind: EvidenceKindGitCommit, CommitID: fixtureEventHash}, fixtureEventHash},
	}
	for _, entry := range refs {
		for _, mode := range []string{"exact", "mismatch", "valid_mismatch", "empty", "missing", "missing_with_digest", "error", "error_with_found", "case_mismatch"} {
			t.Run(entry.name+"/"+mode, func(t *testing.T) {
				called := 0
				expectedStatus := EvidenceResolutionFailed
				var response EvidenceResolution
				var resolverErr error
				switch mode {
				case "exact":
					expectedStatus = EvidenceResolutionFound
					response = EvidenceResolution{Found: true, Digest: entry.expected}
				case "mismatch":
					response = EvidenceResolution{Found: true, Digest: "synthetic-arbitrary-private-value"}
				case "valid_mismatch":
					response = EvidenceResolution{Found: true, Digest: strings.ReplaceAll(entry.expected, "a", "b")}
				case "empty":
					response = EvidenceResolution{Found: true}
				case "missing":
					expectedStatus = EvidenceResolutionMissing
				case "missing_with_digest":
					response = EvidenceResolution{Digest: entry.expected}
				case "error":
					resolverErr = errors.New("synthetic-private-error")
				case "error_with_found":
					response = EvidenceResolution{Found: true, Digest: entry.expected}
					resolverErr = errors.New("synthetic-private-error")
				case "case_mismatch":
					response = EvidenceResolution{Found: true, Digest: strings.ToUpper(entry.expected)}
				}
				resolver := exactEvidenceResolverB119(func(_ context.Context, got EvidenceRef) (EvidenceResolution, error) {
					called++
					if got != entry.ref {
						t.Fatal("resolver received incorrect immutable identity")
					}
					return response, resolverErr
				})
				record := DecisionRecord{ID: "record_1", Evidence: []EvidenceRef{entry.ref}}
				records := []DecisionRecord{record}
				report, err := VerifyEvidence(context.Background(), resolver, records, fixtureTime)
				if err != nil {
					t.Fatal(err)
				}
				if called != 1 || len(report.Statuses) != 1 || len(records) != 1 || records[0].ID != "record_1" || len(records[0].Evidence) != 1 || records[0].Evidence[0] != entry.ref {
					t.Fatal("incorrect lookup/report or mutated source")
				}
				status := report.Statuses[0]
				wantResolved, wantUnresolved := 0, 1
				wantDigest := ""
				if expectedStatus == EvidenceResolutionFound {
					wantResolved, wantUnresolved = 1, 0
					wantDigest = entry.expected
				}
				if status.RecordID != record.ID || status.Ref != entry.ref || status.Status != expectedStatus || status.Digest != wantDigest || report.Resolved != wantResolved || report.Unresolved != wantUnresolved || report.Resolved+report.Unresolved != len(report.Statuses) {
					t.Fatalf("unexpected result: %+v", report)
				}
				raw, err := json.Marshal(report)
				if err != nil {
					t.Fatal(err)
				}
				if strings.Contains(string(raw), "synthetic-private-error") || strings.Contains(string(raw), "synthetic-arbitrary-private-value") {
					t.Fatal("unexpected resolver data leaked")
				}
			})
		}
	}
}

func TestVerifyEvidenceInvalidRefNeverResolvedB119(t *testing.T) {
	invalid := []EvidenceRef{
		{Kind: "unknown", Digest: fixtureArtifactDigest},
		{Kind: EvidenceKindJournalEvent, RunID: "run_1", EventHash: fixtureEventHash},
		{Kind: EvidenceKindArtifact, Digest: "invalid"},
		{Kind: EvidenceKindGitCommit, CommitID: fixtureCommitID, Digest: fixtureArtifactDigest},
	}
	refs := append(append([]EvidenceRef{}, invalid...), fixtureJournalEvidence())
	calls := 0
	resolver := exactEvidenceResolverB119(func(_ context.Context, ref EvidenceRef) (EvidenceResolution, error) {
		calls++
		return EvidenceResolution{Found: true, Digest: fixtureEventHash}, nil
	})
	report, err := VerifyEvidence(context.Background(), resolver, []DecisionRecord{{ID: "record_1", Evidence: refs}}, fixtureTime)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 || report.Resolved != 1 || report.Unresolved != len(invalid) || len(report.Statuses) != len(refs) {
		t.Fatalf("incorrect invalid-ref accounting: calls=%d report=%+v", calls, report)
	}
	for i := range invalid {
		if report.Statuses[i].Status != EvidenceResolutionFailed || report.Statuses[i].Digest != "" {
			t.Fatalf("invalid index %d resolved", i)
		}
	}
}
