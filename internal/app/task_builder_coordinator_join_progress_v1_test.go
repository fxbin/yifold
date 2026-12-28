package app

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	journalsqlite "github.com/fxbin/yifold/internal/adapters/journal/sqlite"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/capabilities/workflow"
	workflowsqlite "github.com/fxbin/yifold/internal/capabilities/workflow/storage/sqlite"
)

func TestBuilderJoinProgressPreservesPriorAndCurrentOnlyV1(t *testing.T) {
	at := time.Now().UTC()
	prior, e := task.New("sha256:"+strings.Repeat("a", 64), task.Definition{Goal: "Original goal", Acceptance: []string{"Original criterion"}}, at)
	if e != nil {
		t.Fatal(e)
	}
	prior.Progress = task.Progress{Summary: "Original user text", Remaining: []string{"Original criterion"}}
	answer := "Observed east=31; west=27"
	src := BuilderAgentParallelAcceptedHandoffSourceV1{Join: workflow.BuilderAgentParallelAnswerProofV1{AnswerBytes: int64(len(answer)), AnswerDigest: workflow.BuilderAgentParallelGoalDigestV1(answer)}}
	handoff, e := buildBuilderParallelAcceptedHandoffV1(src, answer)
	if e != nil {
		t.Fatal(e)
	}
	summary, e := builderJoinProgressSummaryV1(prior, handoff)
	if e != nil || summary != prior.Progress.Summary+"\n\n"+handoff.TaskProgressSummary {
		t.Fatal(summary, e)
	}
	large := prior
	large.Progress.Summary = strings.Repeat("x", 8192)
	if _, e = builderJoinProgressSummaryV1(large, handoff); e == nil {
		t.Fatal("truncation or overflow accepted")
	}
	closed := prior
	closed.State = task.Completed
	if _, e = builderJoinProgressSummaryV1(closed, handoff); e == nil {
		t.Fatal("terminal Task accepted")
	}
	changed := handoff
	changed.Authorization = "execute"
	if _, e = builderJoinProgressSummaryV1(prior, changed); e == nil {
		t.Fatal("extra authority accepted")
	}
	v := TaskBuilderJoinProgressReviewV1{PriorTask: prior, NextSummary: summary, ReviewedAt: at.Format(time.RFC3339Nano), ValidUntil: at.Add(5 * time.Minute).Format(time.RFC3339Nano)}
	largeReview := v
	largeReview.PriorTask.Progress.Remaining = make([]string, 16)
	for i := range largeReview.PriorTask.Progress.Remaining {
		largeReview.PriorTask.Progress.Remaining[i] = strings.Repeat("x", 8192)
	}
	if taskBuilderJoinProgressReviewBoundedV1(largeReview) || !taskBuilderJoinProgressReviewBoundedV1(v) {
		t.Fatal("review exceeds strict file reader bound")
	}
	if got := builderJoinProgressObservedV1(v, prior, false); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	current := prior
	current.Revision++
	current.UpdatedAt = at
	current.Progress.Summary = summary
	if got := builderJoinProgressObservedV1(v, current, false); got.Status != "recorded_current_revision" || got.SummaryDigest == "" {
		t.Fatal(got)
	}
	if got := builderJoinProgressObservedV1(v, current, true); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	old := current
	old.UpdatedAt = at.Add(-time.Second)
	if got := builderJoinProgressObservedV1(v, old, false); got.Status != "unconfirmed" {
		t.Fatal(got)
	}
	current.Revision++
	if got := builderJoinProgressObservedV1(v, current, false); got.Status != "present_current_only" || got.SummaryDigest != "" {
		t.Fatal(got)
	}
}

// Actual cold-only readers must neither manufacture sidecars nor accept a
// nonempty WAL. Physical alias/foreign mode guards stay separate from SQLite.
func TestBuilderJoinProgressCheckpointedReadersV1(t *testing.T) {
	if !detachedTaskParallelObservationPlatform() {
		t.Skip("native private file identity unavailable")
	}
	ctx := t.Context()
	dir := t.TempDir()
	jp := filepath.Join(dir, "runs.db")
	wp := filepath.Join(dir, "workflow.db")
	j, e := journalsqlite.Open(jp)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	w, e := workflowsqlite.Open(wp)
	if e != nil {
		t.Fatal(e)
	}
	if e = w.Close(); e != nil {
		t.Fatal(e)
	}
	for _, path := range []string{jp, wp} {
		pin, e := os.Lstat(path)
		if e != nil {
			t.Fatal(e)
		}
		raw, e := os.ReadFile(path)
		if e != nil {
			t.Fatal(e)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
				t.Fatal("fresh closed actual DB has unexpected sidecar", suffix, e)
			}
		}
		open := func() error {
			if path == jp {
				j, e := journalsqlite.OpenBuilderJoinColdV1(ctx, path, pin)
				if e != nil {
					return e
				}
				return j.Close()
			}
			w, e := workflowsqlite.OpenBuilderJoinColdV1(ctx, path, pin)
			if e != nil {
				return e
			}
			return w.Close()
		}
		if e = open(); e != nil {
			t.Fatal("exact checkpointed database", e)
		}
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			if _, e = os.Lstat(path + suffix); !os.IsNotExist(e) {
				t.Fatal("immutable read created sidecar", suffix, e)
			}
		}
		if e = os.WriteFile(path+"-wal", []byte("synthetic nonempty WAL must not be ignored"), 0600); e != nil {
			t.Fatal(e)
		}
		if e = open(); e == nil {
			t.Fatal("nonempty WAL accepted")
		}
		if e = os.Remove(path + "-wal"); e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(path+"-journal", nil, 0600); e != nil {
			t.Fatal(e)
		}
		if e = open(); e == nil {
			t.Fatal("rollback journal accepted")
		}
		if e = os.Remove(path + "-journal"); e != nil {
			t.Fatal(e)
		}
		after, e := os.ReadFile(path)
		if e != nil || !bytes.Equal(raw, after) {
			t.Fatal("original DB changed", e)
		}
	}
	p := filepath.Join(dir, "history-identity")
	if e = os.WriteFile(p, []byte("synthetic"), 0644); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0644); e != nil {
		t.Fatal(e)
	}
	i, e := os.Lstat(p)
	if e != nil || !builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("known readonly0644", e)
	}
	link := filepath.Join(dir, "link")
	if e = os.Link(p, link); e != nil {
		t.Fatal(e)
	}
	i, e = os.Lstat(p)
	if e != nil || builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("hardlink accepted", e)
	}
	if e = os.Remove(link); e != nil {
		t.Fatal(e)
	}
	if e = os.Chmod(p, 0666); e != nil {
		t.Fatal(e)
	}
	i, e = os.Lstat(p)
	if e != nil || builderJoinProgressHistoricalInfoV1(i) {
		t.Fatal("writable outsider mode accepted", e)
	}
}
