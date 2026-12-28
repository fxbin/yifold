//go:build e2e && (darwin || linux)

package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/app"
	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/cli"
)

// Explicit user-selected historical MCP author definition and independent Task.
// First prove creation and plan preparation have no execution; only a subsequent
// separately admitted actual author stage can produce acceptance evidence.
func proveMCPAuthorTaskCreationE2E(t *testing.T, fixture taskCLI, draftArgs []string, reviewDigest string, definition app.TaskDefinition, runDraft func(...string) (int, []byte), author *mcpAuthorProviderB95) {
	t.Helper()
	if len(draftArgs) < 3 || draftArgs[0] != "skills" || draftArgs[1] != "review-mcp-author-draft" {
		t.Fatal("invalid original fixture")
	}
	create := append([]string{}, draftArgs...)
	create[1] = "create-reviewed-mcp-author-task"
	accepted := time.Now().UTC().Format(time.RFC3339Nano)
	create = append(create, "--expect-review-digest", reviewDigest, "--accepted-at", accepted, "--reason", "explicitly reviewed local candidate-author fixture")
	wrong := append([]string{}, create...)
	for i, v := range wrong {
		if v == "--expect-review-digest" {
			wrong[i+1] = "sha256:" + strings.Repeat("f", 64)
			break
		}
	}
	if code, out := runDraft(wrong...); code != cli.ExitFailed || len(bytes.TrimSpace(out)) != 0 {
		t.Fatal("wrong original draft created task", code)
	}
	if entries, e := os.ReadDir(fixture.state); e != nil || len(entries) != 0 {
		t.Fatal("wrong review mutated state", e)
	}
	code, out := runDraft(create...)
	if code != cli.ExitOK {
		t.Fatalf("explicit MCP author creation unavailable exit=%d", code)
	}
	var result app.SkillAuthorCreateObservation
	if json.Unmarshal(out, &result) != nil || result.Status != "created" || result.Current == nil || result.TaskID != result.Current.ID || result.ReviewDigest != reviewDigest || result.Current.State != task.Active || result.Current.Revision != 1 || result.Current.WorkflowBinding != nil || result.Current.Completion != nil || !reflect.DeepEqual(result.Current.Definition, definition) {
		t.Fatal("created author not exact independent ordinary definition")
	}
	original := fixture.get(t, result.TaskID)
	if !reflect.DeepEqual(original.Task, *result.Current) || len(original.Assignments) != 0 || original.Workflow != nil {
		t.Fatal("creation unexpectedly started task")
	}
	if code, out := runDraft(create...); code != cli.ExitFailed || len(bytes.TrimSpace(out)) != 0 {
		t.Fatal("duplicate author creation accepted", code)
	}
	read := []string{"skills", "read-reviewed-mcp-author-task", create[2]}
	omit := map[string]bool{"--config": true, "--expect-workspace-hash": true, "--candidate-name": true, "--check-id": true, "--max-model-requests": true}
	for i := 3; i < len(create); i++ {
		if omit[create[i]] {
			i++
			continue
		}
		read = append(read, create[i])
	}
	c, raw := runDraft(read...)
	var cold app.SkillAuthorCreateObservation
	if c != cli.ExitOK || json.Unmarshal(raw, &cold) != nil || !reflect.DeepEqual(cold, result) {
		t.Fatal("cold original MCP author claim mismatch", c)
	}
	legacy := append([]string{}, read...)
	legacy[1] = "read-reviewed-author-task"
	for i, v := range legacy {
		if v == "--mcp-observation-digest" {
			legacy[i] = "--command-digest"
		}
	}
	if c, raw := runDraft(legacy...); c != cli.ExitFailed || len(bytes.TrimSpace(raw)) != 0 {
		t.Fatal("CLI author receipt scope conflated with MCP history", c)
	}
	// Explicitly review the next independent ordinary plan. It is still not a
	// prepared binding, authorization, execution, or successful verifier.
	plan := twoRoundJSON[app.TaskPlan](t, fixture.run(t, 0, "task", "plan", string(result.TaskID), "--expected-revision", "0", "--max-model-requests", "4"))
	if plan.TaskID != result.TaskID || plan.TaskRevision != 1 || plan.Definition.MaxModelRequests != 4 || len(plan.Definition.Nodes) != 4 {
		t.Fatal("new ordinary review not exact original")
	}
	after := fixture.get(t, result.TaskID)
	if !reflect.DeepEqual(original, after) {
		t.Fatal("read-only ordinary plan changed author task")
	}
	if _, e := os.Lstat(filepath.Join(fixture.workspace, "candidate-skill", "mcp-learning-fixture")); !os.IsNotExist(e) {
		t.Fatal("author candidate already written", e)
	}
	proveMCPAuthorPlanPreparationE2E(t, fixture, create, read, result, plan, runDraft, author)
	t.Logf("explicit original MCP historical author Task %s durably claimed and created, same original cold, duplicate and CLI-scope read rejected; separate ordinary original plan explicitly prepared and accepted by independent two human gates (procedure only)", result.TaskID)
}
