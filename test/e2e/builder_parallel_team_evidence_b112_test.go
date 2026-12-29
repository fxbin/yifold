//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
	"github.com/fxbin/yifold/internal/cli"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/contract"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// The original B95/B102 fixture performs actual local synthetic TLS admission,
// Coordinator and two independent read-only roots then Join. This test uses a
// separately compiled production CLI ONLY for offline evidence, before and
// after the explicit original human decision. No live transport, user key,
// current configuration, new Task/Run, or physical overlap claim is inferred
// from the evidence report itself.
func TestB112BuilderParallelTeamEvidenceActualCLI(t *testing.T) {
	binary, e := filepath.EvalSymlinks(buildYiFoldBinary(t))
	if e != nil {
		t.Fatal(e)
	}
	physical := func() string {
		p, e := filepath.EvalSymlinks(t.TempDir())
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chmod(p, 0700); e != nil {
			t.Fatal(e)
		}
		return p
	}
	home, tmp := physical(), physical()
	foreignState, foreignWorkspace := physical(), physical()
	// The actual cold CLI receives no original or current model environment or
	// config path. Neither fresh HOME nor the unrelated scope may be populated.
	env := []string{"PATH=/opt/homebrew/bin:/usr/bin:/bin", "HOME=" + home, "USERPROFILE=" + home, "TMPDIR=" + tmp}
	var seq2 *app.BuilderParallelTeamEvidenceV1
	check := func(f b90TeamDecisionFixture, accepted bool) {
		t.Helper()
		if f.View.Join == nil || f.View.AutoJoin == nil || f.View.Sequence != 2 && f.View.Sequence != 3 || accepted != (f.View.Status == "accepted") || (!accepted && f.View.Status != "waiting_human") || accepted != (f.View.Decision != nil) || f.CheckSource == nil {
			t.Fatal("fixture did not provide exact original terminal head", f.View)
		}
		if accepted && f.View.Decision.Note != b110ResearchCorrectionNote {
			t.Fatal("original actual human review note not selected")
		}
		f.CheckSource() // normal legacy source query is outside immutable window
		root := filepath.Join(f.State, "workspaces", f.View.WorkspaceHash)
		store, e := workflowsqlite.OpenReadOnly(filepath.Join(root, "workflow.db"))
		if e != nil {
			t.Fatal(e)
		}
		reserv, e := store.ReadBuilderAgentParallelRootsV1(t.Context(), f.View.WorkspaceHash, f.Launch)
		closeErr := store.Close()
		if e != nil || closeErr != nil || reserv.Join == nil || reserv.JoinEvent == nil || reserv.Claim.AutoJoin == nil {
			t.Fatal("exact original workflow events", e, closeErr)
		}
		if f.View.Sequence == 2 && reserv.JoinEvent.EventHash != f.View.EventHash || f.View.Sequence == 3 && (reserv.DecisionEvent == nil || reserv.DecisionEvent.EventHash != f.View.EventHash) {
			t.Fatal("original workflow head differs")
		}
		views := [3]app.BuilderAgentParallelRootViewV1{f.View.Roots[0], f.View.Roots[1], *f.View.Join}
		var rows [3]app.BuilderParallelTeamRunEvidenceV1
		for i, want := range views {
			in, e := (app.Service{}).Inspect(t.Context(), f.Workspace, f.State, config.Defaults(), want.RunID, true)
			if e != nil || in.Projection.ID != want.RunID || in.Projection.State != domain.RunCompleted || in.Projection.LastMutationSeq != 0 || len(in.Events) == 0 || in.Events[len(in.Events)-1].EventHash != want.EventHash {
				t.Fatal("actual original terminal run not inspectable", want, e)
			}
			row := app.BuilderParallelTeamRunEvidenceV1{StepID: want.StepID, RunID: want.RunID, Sequence: want.Sequence, EventHash: want.EventHash, AnswerDigest: want.ResponseDigest, ReadPaths: []app.BuilderParallelTeamReadPathV1{}, PathsComplete: true}
			proposed := map[domain.OperationID]string{}
			starts := map[domain.OperationID]uint64{}
			for _, ev := range in.Events {
				switch ev.Type {
				case domain.EventModelRequestStarted:
					row.ModelAttempts++
				case domain.EventModelResponseFinished:
					var p struct {
						Usage     *ports.Usage `json:"usage"`
						Estimated bool         `json:"usage_estimated"`
					}
					if json.Unmarshal(ev.Payload, &p) != nil || p.Usage == nil || p.Estimated || *p.Usage != (ports.Usage{PromptTokens: 1, CompletionTokens: 1, TotalTokens: 2}) {
						t.Fatal("original synthetic response lacks actual exact nonestimated usage", ev.Seq)
					}
					row.Usage.ReportedAttempts++
					row.Usage.ProviderReported.Input++
					row.Usage.ProviderReported.Output++
					row.Usage.ProviderReported.Total += 2
				case domain.EventToolCallProposed:
					var p struct {
						Tool string `json:"tool_name"`
						Args struct {
							Path string `json:"path"`
						} `json:"arguments"`
					}
					if json.Unmarshal(ev.Payload, &p) != nil || ev.OperationID == nil || p.Tool != "read_file" || p.Args.Path == "" {
						t.Fatal("unexpected actual original proposal", ev.Seq)
					}
					proposed[*ev.OperationID] = p.Args.Path
				case domain.EventOperationStarted:
					if ev.OperationID == nil || proposed[*ev.OperationID] == "" {
						t.Fatal("original actual read without proposal", ev.Seq)
					}
					starts[*ev.OperationID] = ev.Seq
					row.StartedReads++
				case domain.EventOperationSucceeded:
					if ev.OperationID == nil || starts[*ev.OperationID] == 0 {
						t.Fatal("original actual read without start", ev.Seq)
					}
					row.SucceededReads++
					var p struct {
						Result contract.ToolResult `json:"result"`
					}
					var data struct {
						Path       string `json:"path"`
						Content    string `json:"content"`
						TotalBytes int64  `json:"total_bytes"`
						Offset     int64  `json:"offset"`
						Limit      int64  `json:"limit"`
					}
					if i >= 2 {
						t.Fatal("unexpected actual Join read")
					}
					body := []string{b87ABody, b87BBody}[i]
					if json.Unmarshal(ev.Payload, &p) != nil || !p.Result.OK || p.Result.Code != "ok" || json.Unmarshal(p.Result.Data, &data) != nil || data.Path != proposed[*ev.OperationID] || data.Content != body || p.Result.SHA256 != fmt.Sprintf("sha256:%x", sha256.Sum256([]byte(body))) || p.Result.Bytes != int64(len(body)) || data.TotalBytes != int64(len(body)) || data.Offset != 0 || data.Limit < int64(len(body)) || p.Result.Truncated {
						t.Fatal("actual durable read metadata or independent fixture body mismatch", ev.Seq)
					}
					row.ReadPaths = append(row.ReadPaths, app.BuilderParallelTeamReadPathV1{ToolName: "read_file", Path: proposed[*ev.OperationID], OperationID: *ev.OperationID, StartedSequence: starts[*ev.OperationID], TerminalSequence: ev.Seq, Status: "succeeded", RecordedRead: &app.BuilderParallelTeamRecordedReadV1{FullFileSHA256: p.Result.SHA256, TotalBytes: data.TotalBytes, Offset: data.Offset, Limit: data.Limit, Truncated: p.Result.Truncated}})
				case domain.EventModelRequestFailed, domain.EventOperationFailed, domain.EventOperationCancelled:
					t.Fatal("unexpected original fixture failed attempt/read", ev.Seq)
				}
			}
			if i < 2 {
				wantPath := []string{b87APath, b87BPath}[i]
				if row.ModelAttempts != 2 || row.Usage.ReportedAttempts != 2 || row.StartedReads != 1 || row.SucceededReads != 1 || len(row.ReadPaths) != 1 || row.ReadPaths[0].Path != wantPath {
					t.Fatal("wrong actual root oracle", row)
				}
			} else if row.ModelAttempts != 1 || row.Usage.ReportedAttempts != 1 || row.StartedReads != 0 || row.SucceededReads != 0 || len(row.ReadPaths) != 0 {
				t.Fatal("wrong actual Join oracle", row)
			}
			rows[i] = row
		}
		// Include exact SQLite sidecars even when absent. Snapshot only after all
		// independent ordinary journal/store reads; those old mode=ro readers
		// may update ephemeral SHM, but the new metadata route must not.
		type pin struct {
			Info os.FileInfo
			Body []byte
		}
		snap := func() map[string]pin {
			t.Helper()
			out := map[string]pin{}
			for _, db := range []string{"tasks.db", "runs.db", "workflow.db", "workflow-builder-drafts.db"} {
				for _, suf := range []string{"", "-wal", "-shm", "-journal"} {
					name := db + suf
					p := filepath.Join(root, name)
					i, e := os.Lstat(p)
					if os.IsNotExist(e) {
						out[name] = pin{}
						continue
					}
					if e != nil || !i.Mode().IsRegular() {
						t.Fatal("original SQLite path", name, e)
					}
					b, e := os.ReadFile(p)
					if e != nil {
						t.Fatal(e)
					}
					out[name] = pin{i, b}
				}
			}
			return out
		}
		prior := snap()
		for _, db := range []string{"tasks.db", "runs.db", "workflow.db", "workflow-builder-drafts.db"} {
			if prior[db].Info == nil {
				t.Fatal("original expected database missing", db)
			}
		}
		verifyPins := func() {
			t.Helper()
			now := snap()
			for name, p := range prior {
				q := now[name]
				if p.Info == nil || q.Info == nil {
					if p.Info != nil || q.Info != nil {
						t.Fatal("new cold metadata changed sidecar presence", name)
					}
					continue
				}
				if !os.SameFile(p.Info, q.Info) || p.Info.Mode() != q.Info.Mode() || p.Info.Size() != q.Info.Size() || !p.Info.ModTime().Equal(q.Info.ModTime()) || !bytes.Equal(p.Body, q.Body) {
					t.Fatal("new cold metadata changed exact SQLite original", name)
				}
			}
		}
		invoke := func(want int, workspace, state, head string, extra ...string) []byte {
			t.Helper()
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			args := []string{"workflow", "builder-agent-parallel-evidence", f.Launch, "--expect-head", head, "--workspace", workspace, "--state-dir", state, "--json"}
			args = append(args, extra...)
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = workspace
			cmd.Env = env
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			raw, e := cmd.Output()
			var x *exec.ExitError
			if ctx.Err() != nil || want == 0 && e != nil || want != 0 && (!errors.As(e, &x) || x.ExitCode() != want || len(raw) != 0) {
				t.Fatalf("actual evidence CLI expected=%d got=%v stdout=%s stderr=%s", want, e, raw, stderr.String())
			}
			if want == 0 && stderr.Len() != 0 {
				t.Fatal("unexpected evidence diagnostics", stderr.String())
			}
			return raw
		}
		raw := invoke(0, f.Workspace, f.State, f.View.EventHash)
		if repeat := invoke(0, f.Workspace, f.State, f.View.EventHash); !bytes.Equal(raw, repeat) {
			t.Fatal("same immutable head evidence bytes changed")
		}
		if bytes.Count(raw, []byte("\n")) != 1 {
			t.Fatal("expected exact one NDJSON object")
		}
		var evidence app.BuilderParallelTeamEvidenceV1
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.DisallowUnknownFields()
		if e := dec.Decode(&evidence); e != nil {
			t.Fatal("strict actual metadata JSON", e)
		}
		if !evidence.ReviewOnly || evidence.Authorization != "none" || evidence.WorkspaceHash != f.View.WorkspaceHash || evidence.WorkflowID != f.View.WorkflowID || evidence.LaunchID != f.Launch || evidence.Status != f.View.Status || evidence.Sequence != f.View.Sequence || evidence.EventHash != f.View.EventHash || evidence.RootClaimHash != reserv.Event.EventHash || evidence.JoinClaimHash != reserv.JoinEvent.EventHash || evidence.RootsReviewDigest != reserv.Claim.ReviewDigest || evidence.JoinReviewDigest != reserv.Join.ReviewDigest || evidence.HumanStepID != f.View.HumanStepID || evidence.EvidenceKind != "recorded_event_chain_v1" || evidence.ArtifactEvidence != "not_checked" || evidence.TransportEvidence != "unavailable" || !evidence.UsageComplete || evidence.Usage != (app.BuilderParallelTeamUsageV1{ReportedAttempts: 5, ProviderReported: app.BuilderParallelTeamTokenUsageV1{Input: 5, Output: 5, Total: 10}}) || !reflect.DeepEqual(evidence.Runs, rows) {
			t.Fatal("actual original metadata mismatch", evidence, rows)
		}
		if evidence.AutoJoin == nil || evidence.AutoJoin.Mode != reserv.Claim.AutoJoin.Mode || evidence.AutoJoin.RunID != reserv.Claim.AutoJoin.Join.RunID || evidence.AutoJoin.StepID != reserv.Claim.AutoJoin.Join.StepID || evidence.AutoJoin.Deadline != reserv.Claim.AutoJoin.Deadline || evidence.AutoJoin.TotalMaxModelRequests != reserv.Claim.AutoJoin.TotalMaxModelRequests {
			t.Fatal("wrong original AutoJoin metadata")
		}
		if accepted {
			if evidence.Decision == nil || evidence.Decision.Actor != "human" || evidence.Decision.Decision != "accepted" || evidence.Decision.ReviewDigest != reserv.Decision.ReviewDigest || seq2 == nil || seq2.EventHash != evidence.JoinClaimHash || !reflect.DeepEqual(seq2.Runs, evidence.Runs) || seq2.Usage != evidence.Usage || !reflect.DeepEqual(seq2.AutoJoin, evidence.AutoJoin) {
				t.Fatal("human decision altered or obscured original execution metadata")
			}
			invoke(cli.ExitFailed, f.Workspace, f.State, seq2.EventHash)
		} else {
			if evidence.Decision != nil {
				t.Fatal("waiting-human metadata fabricated decision")
			}
			seq2 = &evidence
		}
		invoke(cli.ExitFailed, f.Workspace, f.State, reserv.Event.EventHash)
		wrong := strings.Repeat("a", 64)
		if wrong == f.View.EventHash {
			wrong = strings.Repeat("b", 64)
		}
		invoke(cli.ExitFailed, f.Workspace, f.State, wrong)
		invoke(cli.ExitFailed, foreignWorkspace, foreignState, f.View.EventHash)
		invoke(cli.ExitUsage, f.Workspace, f.State, f.View.EventHash, "--config", filepath.Join(home, "nonexistent-config.yaml"))
		// Exact fields, not merely absence of named secrets: no raw tool
		// arguments, note, model output, path queries, or invented transport.
		object := func(raw json.RawMessage, keys ...string) map[string]json.RawMessage {
			t.Helper()
			var fields map[string]json.RawMessage
			if e := json.Unmarshal(raw, &fields); e != nil || len(fields) != len(keys) {
				t.Fatal("metadata schema mismatch", e, fields, keys)
			}
			for _, k := range keys {
				if _, ok := fields[k]; !ok {
					t.Fatal("metadata field absent", k)
				}
			}
			return fields
		}
		keys := []string{"review_only", "authorization", "workspace_hash", "workflow_id", "launch_id", "status", "sequence", "event_hash", "root_claim_hash", "join_claim_hash", "roots_review_digest", "join_review_digest", "human_step_id", "auto_join", "runs", "usage", "usage_complete", "evidence_kind", "artifact_evidence", "transport_evidence"}
		if accepted {
			keys = append(keys, "decision")
		}
		fields := object(raw, keys...)
		usage := func(raw json.RawMessage) {
			u := object(raw, "reported_attempts", "estimated_attempts", "missing_attempts", "provider_reported")
			object(u["provider_reported"], "input", "output", "total")
		}
		usage(fields["usage"])
		object(fields["auto_join"], "mode", "step_id", "run_id", "deadline", "total_max_model_requests")
		if accepted {
			object(fields["decision"], "actor", "decision", "review_digest")
		}
		var rawRows []json.RawMessage
		if json.Unmarshal(fields["runs"], &rawRows) != nil || len(rawRows) != 3 {
			t.Fatal("exact three run rows")
		}
		for _, row := range rawRows {
			r := object(row, "step_id", "run_id", "sequence", "event_hash", "answer_digest", "model_attempts", "started_reads", "succeeded_reads", "usage", "read_paths", "paths_complete")
			usage(r["usage"])
			var ps []json.RawMessage
			if json.Unmarshal(r["read_paths"], &ps) != nil || ps == nil {
				t.Fatal("metadata path rows not explicit array")
			}
			for _, p := range ps {
				read := object(p, "tool_name", "path", "operation_id", "started_sequence", "terminal_sequence", "status", "recorded_read")
				object(read["recorded_read"], "full_file_sha256", "total_bytes", "offset", "limit", "truncated")
			}
		}
		private := append(slices.Clone(f.PrivateSourceSentinels), b87Intent, b87ABody, b87BBody, b87AAnswer, b87BAnswer, "east=31; west=27; difference=4", b110ResearchCorrectionNote, "Examine east inventory independently.", "Examine west inventory independently.", "Compare both original inventories without deciding acceptance.", f.Workspace, f.State)
		// Inspect decoded strings as well, so JSON escaping cannot hide a
		// copied newline-containing file body or note from this oracle.
		var projected any
		if e := json.Unmarshal(raw, &projected); e != nil {
			t.Fatal(e)
		}
		var rejectPrivate func(any)
		rejectPrivate = func(v any) {
			switch x := v.(type) {
			case string:
				for _, secret := range private {
					if secret != "" && strings.Contains(x, secret) {
						t.Fatal("metadata exposed raw original private content")
					}
				}
			case []any:
				for _, item := range x {
					rejectPrivate(item)
				}
			case map[string]any:
				for _, item := range x {
					rejectPrivate(item)
				}
			}
		}
		rejectPrivate(projected)
		verifyPins()
		for _, p := range []string{home, foreignState, foreignWorkspace} {
			entries, e := os.ReadDir(p)
			if e != nil || len(entries) != 0 {
				t.Fatal("offline metadata created current configuration or foreign state", p, e)
			}
		}
		f.CheckSource() // original source histories and Task independently stable
		t.Logf("B112 actual current %s seq%d, exact three original Run/terminal/operation coordinates, root ReadFile original safe paths and recorded whole-file digest/range, 5 logical nonestimated usages 5/5/10, recorded-event-only artifact not_checked and transport unavailable; no raw answer/note, current cfg/key, Task/Run/authority or DB/WAL/SHM change", f.View.Status, f.View.Sequence)
	}
	// New narrowly scoped test-only fixture mode: first callback before the
	// explicit original human decision, second after actual seq3 acceptance.
	b90DynamicParallelBuilderTeamMode(t, false, "", "task-bound-evidence-note", nil, func(f b90TeamDecisionFixture) { check(f, false) }, func(f b90TeamDecisionFixture) { check(f, true) })
	if seq2 == nil {
		t.Fatal("actual seq2 evidence callback missing")
	}
}
