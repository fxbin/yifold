//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/canonicaljson"
)

func TestB97TaskBuilderCoordinatorSavePhysicalE2E(t *testing.T) {
	b96TaskBuilderCoordinatorPhysicalE2E(t, func(f b97CoordinatorSaveFixture) {
		ctx := t.Context()
		beforeCoord, beforeProbes := f.Counts()
		localCommand := func(c context.Context, args ...string) *exec.Cmd {
			cmd := f.NewCommand(c, args...)
			for i, a := range cmd.Args {
				if a == "--config" {
					cmd.Args = append(cmd.Args[:i], cmd.Args[i+2:]...)
					break
				}
			}
			return cmd
		}
		invoke := func(success bool, args ...string) []byte {
			t.Helper()
			c, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			cmd := localCommand(c, args...)
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			raw, e := cmd.Output()
			if (e == nil) != success {
				t.Fatalf("actual B97 local %v success=%v e=%v stdout=%s stderr=%s", args[:2], success, e, raw, stderr.String())
			}
			return raw
		}
		write := func(name string, v any) string {
			t.Helper()
			p := filepath.Join(f.Tmp, name)
			raw, e := json.Marshal(v)
			if e != nil {
				t.Fatal(e)
			}
			if e = os.WriteFile(p, raw, 0600); e != nil {
				t.Fatal(e)
			}
			return p
		}
		claims := func(suffix string) []string {
			t.Helper()
			a, e := filepath.Glob(filepath.Join(f.State, "model-sends-v1", "*."+suffix+".json"))
			if e != nil {
				t.Fatal(e)
			}
			return a
		}
		const draft = "b97-original-reviewed"
		candidate := f.Candidate
		previewArgs := func(p, digest, id string) []string {
			return []string{"task", "builder-coordinator-save-preview", p, "--candidate-digest", digest, "--draft-id", id}
		}
		path := write("b97-candidate.json", candidate)
		var review app.TaskBuilderCoordinatorSaveReviewV1
		if e := json.Unmarshal(invoke(true, previewArgs(path, candidate.CandidateDigest, draft)...), &review); e != nil {
			t.Fatal(e)
		}
		if review.Mode != "task_bound_coordinator_local_save_v1" || review.SaveReviewDigest == "" || review.SourceReceiptDigest == "" || review.DraftID != draft || review.Revision != 1 || !reflect.DeepEqual(candidate, review.Original) {
			t.Fatal("wrong save review", review)
		}
		if len(claims("task-builder-save-claim")) != 0 || len(claims("task-builder-save-result")) != 0 {
			t.Fatal("preview wrote a claim")
		}
		var dbPath string
		if e := filepath.WalkDir(f.State, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Name() == "tasks.db" {
				dbPath = filepath.Join(filepath.Dir(p), "workflow-builder-drafts.db")
			}
			return nil
		}); e != nil || dbPath == "" {
			t.Fatal(dbPath, e)
		}
		if _, e := os.Lstat(dbPath); !os.IsNotExist(e) {
			t.Fatal("preview created builder db", e)
		}
		f.CheckOriginal()
		// A self-consistent envelope still lacks the exact original physical result receipt.
		tampered := candidate
		tampered.Usage.PromptTokens++
		tampered.Usage.TotalTokens++
		tampered.CandidateDigest = ""
		var e error
		tampered.CandidateDigest, e = canonicaljson.Fingerprint("yifold.task-builder-coordinator.candidate.v1", tampered)
		if e != nil {
			t.Fatal(e)
		}
		invoke(false, previewArgs(write("b97-false-usage.json", tampered), tampered.CandidateDigest, "not-authorized")...)
		if e = os.Symlink(path, filepath.Join(f.Tmp, "b97-alias.json")); e != nil {
			t.Fatal(e)
		}
		invoke(false, previewArgs(filepath.Join(f.Tmp, "b97-alias.json"), candidate.CandidateDigest, "not-authorized")...)
		reviewFile := write("b97-save-review.json", review)
		saveArgs := func(action string) []string {
			return []string{"task", action, reviewFile, "--confirm-digest", review.SaveReviewDigest}
		}
		var unknown app.TaskBuilderCoordinatorSavedViewV1
		if e = json.Unmarshal(invoke(true, saveArgs("builder-coordinator-save-status")...), &unknown); e != nil || unknown.Status != "unconfirmed" || unknown.Version != nil {
			t.Fatal("unclaimed inferred success", unknown, e)
		}
		type outcome struct {
			raw []byte
			error
		}
		out := make(chan outcome, 12)
		begin := make(chan struct{})
		for i := 0; i < 12; i++ {
			go func() {
				<-begin
				c, cancel := context.WithTimeout(ctx, 30*time.Second)
				defer cancel()
				raw, e := localCommand(c, saveArgs("builder-coordinator-save")...).Output()
				out <- outcome{raw, e}
			}()
		}
		close(begin)
		wins := 0
		var saved app.TaskBuilderCoordinatorSavedViewV1
		for i := 0; i < 12; i++ {
			r := <-out
			if r.error == nil {
				wins++
				if e = json.Unmarshal(r.raw, &saved); e != nil {
					t.Fatal(e)
				}
			}
		}
		if wins != 1 || saved.Status != "saved" || saved.Version == nil || saved.Version.Revision != 1 || saved.Version.ID != draft || !reflect.DeepEqual(saved.Version.Review, candidate.Candidate.Review) {
			t.Fatal("original save race", wins, saved)
		}
		var cold app.TaskBuilderCoordinatorSavedViewV1
		if e = json.Unmarshal(invoke(true, saveArgs("builder-coordinator-save-status")...), &cold); e != nil || !reflect.DeepEqual(saved, cold) {
			t.Fatal("wrong original cold save", cold, e)
		}
		var old app.WorkflowBuilderVersion
		if e = json.Unmarshal(f.Invoke(true, "workflow", "builder-get", draft, "--revision", "1"), &old); e != nil || !reflect.DeepEqual(old, *saved.Version) {
			t.Fatal("old draft compatibility", old, e)
		}
		// Reuse the old independently admitted auto-Join preview; no actual launch/consent.
		var auto app.BuilderAgentParallelRootsReviewV1
		if e = json.Unmarshal(f.Invoke(true, "workflow", "builder-agent-parallel-auto-join-preview", draft, "--revision", "1", "--preset", "b87-local", "--launch-id", "b97-explicit-separate"), &auto); e != nil || auto.Claim.AutoJoin == nil {
			t.Fatal("separate old auto-Join preview", auto, e)
		}
		invoke(false, saveArgs("builder-coordinator-save")...)
		invoke(false, previewArgs(path, candidate.CandidateDigest, "different-id")...)
		if len(claims("task-builder-save-claim")) != 1 || len(claims("task-builder-save-result")) != 1 {
			t.Fatal("save receipts wrong")
		}
		for _, p := range append(claims("task-builder-save-claim"), claims("task-builder-save-result")...) {
			raw, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			if bytes.Contains(raw, []byte(candidate.Source.Goal)) || strings.Contains(string(raw), "PRIVATE-ONLY-PROGRESS-SENTINEL") {
				t.Fatal("raw private data saved in coordination receipt")
			}
		}
		f.CheckOriginal()
		// Independently explicit later ordinary progress leaves historical save intact.
		if _, e = f.Service.UpdateTaskProgress(ctx, f.Scope, f.Original.ID, f.Original.Revision, app.TaskProgress{Summary: "Independent later progress", Remaining: f.Original.Definition.Acceptance}); e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(invoke(true, saveArgs("builder-coordinator-save-status")...), &cold); e != nil || !reflect.DeepEqual(cold, saved) {
			t.Fatal("later current Task erased historical save", cold, e)
		}
		// Real persisted DB remains; deleting only the isolated terminal receipt is
		// a concrete loss-of-evidence oracle, not a simulated process-crash window.
		if e = os.Remove(claims("task-builder-save-result")[0]); e != nil {
			t.Fatal(e)
		}
		cold = app.TaskBuilderCoordinatorSavedViewV1{}
		if e = json.Unmarshal(invoke(true, saveArgs("builder-coordinator-save-status")...), &cold); e != nil || cold.Status != "unconfirmed" || cold.Version != nil {
			t.Fatal("missing terminal result inferred from matching graph", cold, e)
		}
		invoke(false, saveArgs("builder-coordinator-save")...)
		if e = json.Unmarshal(f.Invoke(true, "workflow", "builder-get", draft, "--revision", "1"), &old); e != nil || !reflect.DeepEqual(old, *saved.Version) {
			t.Fatal("unknown repaired or removed original draft", old, e)
		}
		afterCoord, afterProbes := f.Counts()
		if afterCoord != beforeCoord || afterProbes != beforeProbes || len(claims("task-builder-save-claim")) != 1 || len(claims("task-builder-save-result")) != 0 {
			t.Fatal("save caused model or retry", afterCoord, afterProbes)
		}
		t.Logf("B97 actual 12 distinct CLI save contenders one exact revision1; source candidate/Task no mutation during save, original generic cold graph + separate autoJoin preview, later explicit Task progress preserves history, isolated terminal receipt loss yields unconfirmed, no repeat or additional TLS (%s)", fmt.Sprint(afterCoord, afterProbes))
	})
}

func TestB97TaskBuilderCoordinatorSavePhysicalInterrupted(t *testing.T) {
	b96TaskBuilderCoordinatorPhysicalE2E(t, func(f b97CoordinatorSaveFixture) {
		ctx := t.Context()
		// A previously independent ordinary version uses the old public store.
		seed, e := f.Service.SaveWorkflowBuilderVersion(ctx, app.WorkflowScope{Workspace: f.Workspace, StateDir: f.State, Config: f.Scope.Config}, "ordinary-existing", 0, f.Candidate.Source.Intent, f.Candidate.Candidate.Proposal, f.Candidate.Candidate.Review.Digest)
		if e != nil || seed.Revision != 1 {
			t.Fatal("ordinary fixture draft", seed, e)
		}
		var dbPath string
		if e = filepath.WalkDir(f.State, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Name() == "workflow-builder-drafts.db" {
				dbPath = p
			}
			return nil
		}); e != nil || dbPath == "" {
			t.Fatal(dbPath, e)
		}
		// Old generic stores may be created with 0644 under current umask.
		// New dedicated path refuses unsafe existing mode; never silently chmods.
		priorInfo, e := os.Stat(dbPath)
		if e != nil {
			t.Fatal(e)
		}
		priorRaw, e := os.ReadFile(dbPath)
		if e != nil {
			t.Fatal(e)
		}
		if priorInfo.Mode().Perm() != 0600 {
			if _, e = f.Service.PreviewTaskBuilderCoordinatorSaveV1(ctx, f.Scope, f.Candidate, f.Candidate.CandidateDigest, "unsafe-mode"); e == nil {
				t.Fatal("unsafe existing DB accepted")
			}
			afterInfo, e := os.Stat(dbPath)
			if e != nil {
				t.Fatal(e)
			}
			afterRaw, e := os.ReadFile(dbPath)
			if e != nil || !os.SameFile(priorInfo, afterInfo) || afterInfo.Mode() != priorInfo.Mode() || !bytes.Equal(priorRaw, afterRaw) {
				t.Fatal("denied unsafe existing DB changed", e)
			}
			t.Logf("actual previously generic DB mode %04o: dedicated preview refused; original inode/bytes/mode unchanged", priorInfo.Mode().Perm())
		}
		// Only this synthetic DB is made private for the subsequent independent
		// writer-lock fault; no product chmod and no claimed unsafe-mode compatibility.
		if e = os.Chmod(dbPath, 0600); e != nil {
			t.Fatal(e)
		}
		const target = "interrupted-original"
		review, e := f.Service.PreviewTaskBuilderCoordinatorSaveV1(ctx, f.Scope, f.Candidate, f.Candidate.CandidateDigest, target)
		if e != nil {
			t.Fatal(e)
		}
		// A different occupied draft is rejected before consuming the original.
		if _, e = f.Service.PreviewTaskBuilderCoordinatorSaveV1(ctx, f.Scope, f.Candidate, f.Candidate.CandidateDigest, seed.ID); e == nil {
			t.Fatal("existing draft preview allowed")
		}
		raw, e := json.Marshal(review)
		p := filepath.Join(f.Tmp, "b97-interrupt.json")
		if e != nil {
			t.Fatal(e)
		}
		if e = os.WriteFile(p, raw, 0600); e != nil {
			t.Fatal(e)
		}
		// Real cross-process SQLite writer reservation, no test production hooks.
		db, e := sql.Open("sqlite", "file:"+dbPath+"?mode=rw&_txlock=immediate")
		if e != nil {
			t.Fatal(e)
		}
		defer db.Close()
		tx, e := db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer tx.Rollback()
		beforeCoord, beforeProbe := f.Counts()
		cmdFor := func(c context.Context, action string) *exec.Cmd {
			cmd := f.NewCommand(c, "task", action, p, "--confirm-digest", review.SaveReviewDigest)
			for i, a := range cmd.Args {
				if a == "--config" {
					cmd.Args = append(cmd.Args[:i], cmd.Args[i+2:]...)
					break
				}
			}
			return cmd
		}
		c, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := cmdFor(c, "builder-coordinator-save")
		if e = cmd.Start(); e != nil {
			t.Fatal(e)
		}
		waited := false
		defer func() {
			if !waited {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		}()
		claims := func(kind string) []string {
			a, e := filepath.Glob(filepath.Join(f.State, "model-sends-v1", "*."+kind+".json"))
			if e != nil {
				t.Fatal(e)
			}
			return a
		}
		deadline := time.Now().Add(3 * time.Second)
		for len(claims("task-builder-save-claim")) != 1 {
			if time.Now().After(deadline) {
				t.Fatal("actual claim not published while old DB reserved")
			}
			time.Sleep(5 * time.Millisecond)
		}
		// Verify the complete claim bytes and leave enough time for the real
		// fsync/close before killing. No terminal receipt exists while writer held.
		claimPath := claims("task-builder-save-claim")[0]
		var claim map[string]any
		for {
			raw, e = os.ReadFile(claimPath)
			if e == nil && json.Unmarshal(raw, &claim) == nil && claim["save_review_digest"] == review.SaveReviewDigest {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("claim not complete")
			}
			time.Sleep(5 * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		if len(claims("task-builder-save-result")) != 0 {
			t.Fatal("unexpected terminal while held")
		}
		if e = cmd.Process.Kill(); e != nil {
			t.Fatal(e)
		}
		if e = cmd.Wait(); e == nil {
			t.Fatal("child survived actual kill")
		}
		waited = true
		if e = tx.Rollback(); e != nil {
			t.Fatal(e)
		}
		if _, e = os.Stat(claimPath); e != nil {
			t.Fatal("original claim disappeared", e)
		}
		v, e := f.Service.ReadTaskBuilderCoordinatorSavedV1(ctx, f.Scope, review, review.SaveReviewDigest)
		if e != nil || v.Status != "unconfirmed" || v.Version != nil {
			t.Fatal("killed save reported terminal", v, e)
		}
		if _, e = cmdFor(ctx, "builder-coordinator-save").Output(); e == nil {
			t.Fatal("original consumed save replayed")
		}
		if _, e = f.Service.PreviewTaskBuilderCoordinatorSaveV1(ctx, f.Scope, f.Candidate, f.Candidate.CandidateDigest, "different-target"); e == nil {
			t.Fatal("consumed original moved to different draft")
		}
		if _, e = f.Service.ReadWorkflowBuilderVersion(ctx, app.WorkflowScope{Workspace: f.Workspace, StateDir: f.State, Config: f.Scope.Config}, target, 1); e == nil {
			t.Fatal("killed claim produced a version")
		}
		check, e := f.Service.ReadWorkflowBuilderVersion(ctx, app.WorkflowScope{Workspace: f.Workspace, StateDir: f.State, Config: f.Scope.Config}, seed.ID, 1)
		if e != nil || !reflect.DeepEqual(seed, check) {
			t.Fatal("ordinary prior version mutated", check, e)
		}
		f.CheckOriginal()
		afterCoord, afterProbe := f.Counts()
		if afterCoord != beforeCoord || afterProbe != beforeProbe || len(claims("task-builder-save-claim")) != 1 || len(claims("task-builder-save-result")) != 0 {
			t.Fatal("killed save retried or dispatched")
		}
		t.Log("B97 actual separate CLI killed after complete observed original save claim while SQLite original writer reserved; no target draft/result, old independent ordinary version same; same or different target no retry, no new TLS")
	})
}
