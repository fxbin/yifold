//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	"github.com/fxbin/yifold/internal/cli"
)

func TestB102TaskBoundAcceptedJoinOriginalProgressE2E(t *testing.T) {
	// Deliberate response loss after real public CLI successfully committed the
	// original Task update; there is no replacement Task and no second write.
	if os.Getenv("YIFOLD_B102_PROGRESS_LOST_ACK") == "1" {
		for i, arg := range os.Args {
			if arg == "--" {
				code := (cli.Command{Service: app.Service{}, Stdout: io.Discard, Stderr: os.Stderr}).Run(context.Background(), os.Args[i+1:])
				if code == 0 {
					os.Exit(79)
				}
				os.Exit(code)
			}
		}
		os.Exit(1)
	}
	for _, mode := range []string{"one_committed_among_12", "lost_return_same_original"} {
		t.Run(mode, func(t *testing.T) {
			b90DynamicParallelBuilderTeamMode(t, false, "", "task-bound-progress", nil, func(f b90TeamDecisionFixture) {
				f.CheckSource()
				for _, name := range []string{"tasks.db", "runs.db", "workflow.db", "workflow-builder-drafts.db"} {
					info, e := os.Lstat(filepath.Join(f.State, "workspaces", f.View.WorkspaceHash, name))
					if e != nil {
						t.Fatal(name, e)
					}
					t.Logf("actual original %s mode=%o", name, info.Mode().Perm())
				}
				read := func(raw []byte, dest any) {
					t.Helper()
					if e := json.Unmarshal(raw, dest); e != nil {
						t.Fatal(e, string(raw))
					}
				}
				saveArgs := []string{"--save-review", f.OriginalSaveReviewFile, "--expect-save-review-digest", f.OriginalSaveReviewDigest}
				preview := func(head string, success bool) []byte {
					return f.Invoke(success, false, append([]string{"task", "review-builder-join-progress", f.Launch, "--decision-head", head}, saveArgs...)...)
				}
				var review app.TaskBuilderJoinProgressReviewV1
				preview(strings.Repeat("a", 64), false)
				save, err := app.ReadTaskBuilderCoordinatorSaveReviewFileV1(f.OriginalSaveReviewFile, f.OriginalSaveReviewDigest)
				if err != nil {
					t.Fatal("original save review file", err)
				}
				type historyFile struct {
					Info  os.FileInfo
					Bytes []byte
				}
				snapshotHistory := func() map[string]historyFile {
					t.Helper()
					out := map[string]historyFile{}
					for _, name := range []string{"runs.db", "workflow.db"} {
						for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
							path := filepath.Join(f.State, "workspaces", f.View.WorkspaceHash, name+suffix)
							info, e := os.Lstat(path)
							if os.IsNotExist(e) {
								out[name+suffix] = historyFile{}
								continue
							}
							if e != nil {
								t.Fatal(e)
							}
							raw, e := os.ReadFile(path)
							if e != nil {
								t.Fatal(e)
							}
							out[name+suffix] = historyFile{info, raw}
						}
					}
					return out
				}
				unchangedHistory := func(before map[string]historyFile) {
					t.Helper()
					after := snapshotHistory()
					for name, old := range before {
						now := after[name]
						if old.Info == nil || now.Info == nil {
							if old.Info != nil || now.Info != nil {
								t.Fatal("original history sidecar presence changed", name)
							}
							continue
						}
						if !os.SameFile(old.Info, now.Info) || old.Info.Mode() != now.Info.Mode() || old.Info.Size() != now.Info.Size() || !old.Info.ModTime().Equal(now.Info.ModTime()) || !bytes.Equal(old.Bytes, now.Bytes) {
							t.Fatal("original history modified, including SQLite sidecar", name)
						}
					}
				}
				readOnlyHistory := snapshotHistory()
				if _, err = (app.Service{}).ReviewTaskBuilderJoinProgressV1(t.Context(), app.TaskScope{Workspace: f.Workspace, StateDir: f.State}, save, f.OriginalSaveReviewDigest, f.Launch, f.View.EventHash); err != nil {
					t.Fatal("direct same App review", err)
				}
				read(preview(f.View.EventHash, true), &review)
				unchangedHistory(readOnlyHistory)
				var handoff app.BuilderAgentParallelAcceptedHandoffV1
				read(f.Invoke(true, false, "workflow", "builder-agent-parallel-accepted-handoff", f.Launch, "--decision-head", f.View.EventHash), &handoff)
				wantSummary := f.OriginalTask.Progress.Summary + "\n\n" + handoff.TaskProgressSummary
				if !review.ReviewOnly || review.Authorization != "none" || !reflect.DeepEqual(review.PriorTask, f.OriginalTask) || !reflect.DeepEqual(review.Handoff, handoff) || review.NextSummary != wantSummary || review.ReviewDigest == "" || review.Handoff.Source.DecisionHeadHash != f.View.EventHash {
					t.Fatal("wrong original exact progress review", review)
				}
				write := func(name string, v app.TaskBuilderJoinProgressReviewV1) string {
					t.Helper()
					p := filepath.Join(filepath.Dir(f.OriginalSaveReviewFile), name)
					raw, e := json.Marshal(v)
					if e != nil {
						t.Fatal(e)
					}
					if e = os.WriteFile(p, raw, 0600); e != nil {
						t.Fatal(e)
					}
					return p
				}
				path := write("b102-progress-review.json", review)
				args := func(action, path, digest string, allow bool) []string {
					a := append([]string{"task", action, path, "--expect-review-digest", digest}, saveArgs...)
					if allow {
						a = append(a, "--allow-progress-update")
					}
					return a
				}
				confirm := args("confirm-builder-join-progress", path, review.ReviewDigest, true)
				status := args("read-builder-join-progress", path, review.ReviewDigest, false)
				var got app.TaskBuilderJoinProgressViewV1
				read(f.Invoke(true, false, status...), &got)
				if got.Status != "unconfirmed" || got.TaskID != f.OriginalTask.ID || got.Revision != 0 || got.Authorization != "none" {
					t.Fatal("premature persisted result", got)
				}
				f.Invoke(false, false, args("confirm-builder-join-progress", path, review.ReviewDigest, false)...)
				f.Invoke(false, false, args("confirm-builder-join-progress", path, "sha256:"+strings.Repeat("b", 64), true)...)
				bad := review
				bad.Handoff.Source.DecisionHeadHash = strings.Repeat("a", 64)
				bad.ReviewDigest = ""
				var e error
				bad.ReviewDigest, e = canonicaljson.Fingerprint("yifold.task-builder.accepted-join-progress-review.v1", bad)
				if e != nil {
					t.Fatal(e)
				}
				f.Invoke(false, false, args("confirm-builder-join-progress", write("b102-foreign-head.json", bad), bad.ReviewDigest, true)...)
				expired := review
				now := time.Now().UTC().Add(-6 * time.Minute)
				expired.ReviewedAt = now.Format(time.RFC3339Nano)
				expired.ValidUntil = now.Add(5 * time.Minute).Format(time.RFC3339Nano)
				expired.ReviewDigest = ""
				expired.ReviewDigest, e = canonicaljson.Fingerprint("yifold.task-builder.accepted-join-progress-review.v1", expired)
				if e != nil {
					t.Fatal(e)
				}
				f.Invoke(false, false, args("confirm-builder-join-progress", write("b102-expired.json", expired), expired.ReviewDigest, true)...)
				f.CheckSource()
				commitHistory := snapshotHistory()
				ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
				defer cancel()
				if mode == "one_committed_among_12" {
					type result struct {
						raw []byte
						err error
					}
					results := make(chan result, 12)
					start := make(chan struct{})
					for i := 0; i < 12; i++ {
						go func() { <-start; b, e := f.NewCommand(ctx, false, confirm...).Output(); results <- result{b, e} }()
					}
					close(start)
					wins := 0
					for i := 0; i < 12; i++ {
						r := <-results
						if r.err == nil {
							wins++
							var v app.TaskBuilderJoinProgressViewV1
							read(r.raw, &v)
							if v.Status != "recorded_current_revision" || v.TaskID != f.OriginalTask.ID || v.Revision != f.OriginalTask.Revision+1 || v.Authorization != "none" {
								t.Fatal(v)
							}
						} else if _, ok := r.err.(*exec.ExitError); !ok {
							t.Fatal(r.err)
						}
					}
					if wins != 1 {
						t.Fatal("exact original Task commit winners", wins)
					}
				} else {
					cmd := f.NewCommand(ctx, false, confirm...)
					cmd.Args[1] = "-test.run=^TestB102TaskBoundAcceptedJoinOriginalProgressE2E$"
					cmd.Env = append(cmd.Env, "YIFOLD_B102_PROGRESS_LOST_ACK=1")
					var stderr bytes.Buffer
					cmd.Stderr = &stderr
					raw, e := cmd.Output()
					if exit, ok := e.(*exec.ExitError); !ok || exit.ExitCode() != 79 || len(raw) != 0 {
						t.Fatal("real lost return did not reach committed child boundary", e, string(raw), stderr.String())
					}
				}
				read(f.Invoke(true, false, status...), &got)
				if got.Status != "recorded_current_revision" || got.TaskID != f.OriginalTask.ID || got.Revision != f.OriginalTask.Revision+1 || got.State != "active" || got.SummaryDigest != workflow.BuilderAgentParallelGoalDigestV1(wantSummary) || got.Authorization != "none" {
					t.Fatal("wrong current original Task status", got)
				}
				unchangedHistory(commitHistory)
				var current app.TaskView
				read(f.Invoke(true, true, "task", "get", string(f.OriginalTask.ID)), &current)
				expected := f.OriginalTask
				expected.UpdatedAt = current.UpdatedAt
				expected.Revision++
				expected.Progress.Summary = wantSummary
				if !reflect.DeepEqual(current.Task, expected) || len(current.Assignments) != 0 || current.Workflow != nil {
					t.Fatal("other original task facts changed", current)
				}
				f.Invoke(false, false, confirm...)
				preview(f.View.EventHash, false)
				f.CheckSourceHistory()
				// A later separately explicit progress update leaves cold status current
				// only; it cannot prove prior adoption remains in the history.
				change := []string{"task", "progress", string(current.ID), "--revision", strconv.FormatUint(current.Revision, 10), "--summary", "Later independently selected current progress"}
				for _, item := range current.Progress.Remaining {
					change = append(change, "--remaining", item)
				}
				f.Invoke(true, true, change...)
				got = app.TaskBuilderJoinProgressViewV1{}
				read(f.Invoke(true, false, status...), &got)
				if got.Status != "present_current_only" || got.TaskID != current.ID || got.Revision != current.Revision+1 || got.SummaryDigest != "" || got.State != "active" {
					t.Fatal("later revision not current-only", got)
				}
				f.Invoke(false, false, confirm...)
				f.CheckSourceHistory()
				t.Logf("B102 exact original Task %s rev %d → %d, mode=%s, later rev %d is current-only; original accepted seq3 and 3 original Runs/receipt/other Task unchanged; no new Task, Run, provider, authority or acceptance", current.ID, f.OriginalTask.Revision, current.Revision, mode, got.Revision)
			})
		})
	}
}
