package sqlite

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/capabilities/task"
	"github.com/fxbin/yifold/internal/contract"
)

func b214StoreDigest(c string) string { return "sha256:" + strings.Repeat(c, 64) }
func b214StorePrepared(t *testing.T) (task.Task, task.Task) {
	t.Helper()
	now := time.Now().UTC().Add(-time.Minute)
	v, e := task.New(b214StoreDigest("a"), task.Definition{Goal: "synthetic goal", Criteria: []contract.AcceptanceCriterion{{ID: "check", Statement: "synthetic check", Required: true, Checks: []string{"check"}}}}, now)
	if e != nil {
		t.Fatal(e)
	}
	b := task.WorkflowBinding{DefinitionID: "wfl_task_plan_" + string(v.ID), DefinitionRevision: 1, DefinitionArtifact: contract.Ref{SHA256: b214StoreDigest("b"), Bytes: 32, MediaType: "application/json"}, ConfigFingerprint: b214StoreDigest("c"), AuthorizedRevision: 1, ReviewedPlanDigest: b214StoreDigest("d"), MaxModelRequests: 6}
	b.WorkflowID = fmt.Sprintf("wf_reviewed_limit_%x", sha256.Sum256([]byte(fmt.Sprintf("yifold-reviewed-limit-v1\x00%s\x00%s\x00%s\x00%d", b.ReviewedPlanDigest, b.DefinitionArtifact.SHA256, b.ConfigFingerprint, b.MaxModelRequests))))
	if e = v.PrepareWorkflow(b); e != nil {
		t.Fatal(e)
	}
	v.Revision++
	v.UpdatedAt = now.Add(time.Second)
	d, e := task.VerifiedProcedurePreparedTaskDigestV1(v)
	if e != nil {
		t.Fatal(e)
	}
	bd, e := task.VerifiedProcedurePreparedBindingDigestV1(b)
	if e != nil {
		t.Fatal(e)
	}
	r := task.VerifiedProcedurePreparedReviewV1{Version: 1, ReviewOnly: true, TaskID: v.ID, OriginalRevision: 1, PreparedRevision: v.Revision, WorkflowID: b.WorkflowID, PreparedTaskDigest: d, PreparedBindingDigest: bd, PlanDigest: b.ReviewedPlanDigest, ReferenceDigest: b214StoreDigest("1"), ProcedureDigest: b214StoreDigest("2"), ChoiceArtifactDigest: b214StoreDigest("3"), MaterialSHA256: b214StoreDigest("4"), MaterialBytes: 512}
	r.Digest, e = task.VerifiedProcedurePreparedReviewDigestV1(r)
	if e != nil {
		t.Fatal(e)
	}
	c := v
	i := task.VerifiedProcedureAssistIntentV1{Version: 1, Receipt: r, PreparedUpdatedAt: v.UpdatedAt, SelectedAt: now.Add(2 * time.Second), ExpiresAt: now.Add(time.Hour), ScopeDigest: b214StoreDigest("5")}
	if e = c.ReserveVerifiedProcedureAssistV1(i); e != nil {
		t.Fatal(e)
	}
	return v, c
}

func TestVerifiedProcedureAssistB214StoreCreateFence(t *testing.T) {
	_, c := b214StorePrepared(t)
	c.Revision++
	db, e := Open(context.Background(), filepath.Join(t.TempDir(), "task.db"), false)
	if e != nil {
		t.Fatal(e)
	}
	defer db.Close()
	if e = db.Create(context.Background(), c); e == nil {
		t.Fatal("generic Create admitted reserved row")
	}
}

func b214StoreFixture(t *testing.T) (string, task.Task, task.Task, os.FileInfo) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("new private physical CAS unsupported")
	}
	folder, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	folder = filepath.Join(folder, "private")
	if e = os.Mkdir(folder, 0700); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(folder, "task.db")
	v, c := b214StorePrepared(t)
	db, e := Open(context.Background(), path, false)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Create(context.Background(), v); e != nil {
		t.Fatal(e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	return path, v, c, pin
}
func TestVerifiedProcedureAssistB214StoreNativeCAS(t *testing.T) {
	ctx := context.Background()
	path, v, c, pin := b214StoreFixture(t)
	legacy, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	actual, assignments, e := ReadColdTask(ctx, path, v.ID)
	actualRaw, _ := json.Marshal(actual)
	if e != nil || len(assignments) != 0 || !bytes.Equal(actualRaw, legacy) || bytes.Contains(actualRaw, []byte("verified_procedure_assist")) {
		t.Fatal("ordinary bytes changed", e)
	}
	db, e := OpenExistingPinned(ctx, path, pin)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Commit(ctx, c, nil); e == nil {
		t.Fatal("generic reserve")
	}
	if e = db.commit(ctx, c, nil, task.VerifiedProcedureAssistCASReserveV1); e == nil {
		t.Fatal("unbound private action")
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	out, e := CommitVerifiedProcedureAssistSelectionV1(ctx, path, pin, c)
	c.Revision++
	if e != nil || !out.Attempted || !out.Confirmed || !reflect.DeepEqual(out.Current, c) || out.IntentDigest == "" {
		t.Fatal("dedicated CAS", out, e)
	}
	stored, as, e := ReadColdTask(ctx, path, v.ID)
	if e != nil || len(as) != 0 || !reflect.DeepEqual(stored, c) || stored.WorkflowBinding.WorkflowID != v.WorkflowBinding.WorkflowID {
		t.Fatal("cold read", e)
	}
	currentPin, e := os.Lstat(path)
	if e != nil || !os.SameFile(pin, currentPin) {
		t.Fatal("physical original changed", e)
	}
	before, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	v.Revision = c.Revision
	db, e = OpenExistingPinned(ctx, path, currentPin)
	if e != nil {
		t.Fatal(e)
	}
	if e = db.Commit(ctx, c, nil); e == nil {
		t.Fatal("generic marker update")
	}
	if e = db.Commit(ctx, v, nil); e == nil {
		t.Fatal("generic marker downgrade")
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	c.Revision--
	if repeat, e := CommitVerifiedProcedureAssistSelectionV1(ctx, path, currentPin, c); e == nil || repeat.Confirmed {
		t.Fatal("repeat confirmed", e)
	}
	after, e := os.ReadFile(path)
	if e != nil || !bytes.Equal(before, after) {
		t.Fatal("rejected updates changed DB", e)
	}
}
func TestVerifiedProcedureAssistB214StoreRejectRawAndAssignments(t *testing.T) {
	ctx := context.Background()
	v, c := b214StorePrepared(t)
	raw, _ := json.Marshal(v)
	c.Revision++
	marked, _ := json.Marshal(c)
	for name, body := range map[string][]byte{
		"top_null":          append([]byte(`{"verified_procedure_assist_v1":null,`), raw[1:]...),
		"nested_alias_null": bytes.Replace(raw, []byte(`"workflow_binding":{`), []byte(`"workflow_binding":{"VERIFIED_PROCEDURE_ASSIST_V1":null,`), 1),
		"duplicate_schema":  append([]byte(`{"schema_version":11,`), raw[1:]...),
		"duplicate_binding": append([]byte(`{"workflow_binding":{"verified_procedure_assist_v1":null},`), raw[1:]...),
		"duplicate_mode":    bytes.Replace(raw, []byte(`"workflow_binding":{`), []byte(`"workflow_binding":{"PLAN_MODE":"VERIFIED-PROCEDURE-ASSIST-V1","plan_mode":"",`), 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, e := decodeTask(body, v.ID, v.Revision); e == nil {
				t.Fatal("hidden marker decoded")
			}
		})
	}
	if _, e := decodeTask(append([]byte(" "), marked...), c.ID, c.Revision); e == nil {
		t.Fatal("noncanonical schema11 decoded")
	}
	path, v, c, pin := b214StoreFixture(t)
	if _, e := CommitVerifiedProcedureAssistSelectionV1(ctx, path, pin, c); e != nil {
		t.Fatal(e)
	}
	db, e := Open(ctx, path, false)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = db.db.ExecContext(ctx, "INSERT INTO assignments (task_id,id,run_id,task_revision,body) VALUES (?,?,?,?,?)", v.ID, "x", "run-x", 1, []byte("{}")); e != nil {
		t.Fatal(e)
	}
	if _, _, e = db.Read(ctx, v.ID); e == nil {
		t.Fatal("schema11 with assignment accepted")
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
	if _, _, e = ReadColdTask(ctx, path, v.ID); e == nil {
		t.Fatal("cold schema11 with assignment accepted")
	}
}
func TestVerifiedProcedureAssistB214StoreInvalidPrior(t *testing.T) {
	ctx := context.Background()
	for _, name := range []string{"expired", "future", "same_revision_changed", "noncanonical_prior", "assigned_prior", "missing_db", "replaced_db", "hardlinked_db", "unexpected_trigger"} {
		t.Run(name, func(t *testing.T) {
			path, v, c, pin := b214StoreFixture(t)
			switch name {
			case "expired", "future":
				x := *c.WorkflowBinding.VerifiedProcedureAssist
				if name == "expired" {
					x.ExpiresAt = time.Now().UTC().Add(-time.Second)
				} else {
					x.SelectedAt = time.Now().UTC().Add(time.Minute)
					x.ExpiresAt = x.SelectedAt.Add(time.Hour)
				}
				c = v
				if e := c.ReserveVerifiedProcedureAssistV1(x); e != nil {
					t.Fatal(e)
				}
			case "missing_db":
				if e := os.Rename(path, path+".saved"); e != nil {
					t.Fatal(e)
				}
			case "replaced_db":
				raw, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				if e = os.Rename(path, path+".saved"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			case "hardlinked_db":
				if e := os.Link(path, path+".alias"); e != nil {
					t.Fatal(e)
				}
			default:
				db, e := Open(ctx, path, false)
				if e != nil {
					t.Fatal(e)
				}
				switch name {
				case "same_revision_changed":
					v.Progress.Summary = "changed"
					raw, _ := json.Marshal(v)
					_, e = db.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", raw, v.ID)
				case "noncanonical_prior":
					raw, _ := json.Marshal(v)
					_, e = db.db.ExecContext(ctx, "UPDATE tasks SET body=? WHERE id=?", append([]byte(" "), raw...), v.ID)
				case "assigned_prior":
					_, e = db.db.ExecContext(ctx, "INSERT INTO assignments (task_id,id,run_id,task_revision,body) VALUES (?,?,?,?,?)", v.ID, "x", "run-x", 1, []byte("{}"))
				case "unexpected_trigger":
					_, e = db.db.ExecContext(ctx, "CREATE TRIGGER rogue AFTER UPDATE ON tasks BEGIN SELECT 1; END")
				}
				if e != nil {
					t.Fatal(e)
				}
				if e = db.Close(); e != nil {
					t.Fatal(e)
				}
				pin, e = os.Lstat(path)
				if e != nil {
					t.Fatal(e)
				}
			}
			before, be := os.ReadFile(path)
			out, e := CommitVerifiedProcedureAssistSelectionV1(ctx, path, pin, c)
			if e == nil || out.Confirmed {
				t.Fatal("invalid prior committed", out, e)
			}
			after, ae := os.ReadFile(path)
			if name == "missing_db" {
				if !os.IsNotExist(ae) {
					t.Fatal("missing DB recreated")
				}
			} else if be != nil || ae != nil || !bytes.Equal(before, after) {
				t.Fatal("invalid prior DB changed", be, ae)
			}
		})
	}
}

func TestVerifiedProcedureAssistB214StoreTransactionSchemaRecheck(t *testing.T) {
	ctx := context.Background()
	path, v, c, info := b214StoreFixture(t)
	pin, e := ObserveGoalDAGParentCapacityPinV1(path, info)
	if e != nil {
		t.Fatal(e)
	}
	db, e := OpenExistingPinned(ctx, path, info)
	if e != nil {
		t.Fatal(e)
	}
	db.verifiedProcedureAssistPin = &pin
	// Actual post-open schema substitution must be rejected inside the CAS.
	if _, e = db.db.ExecContext(ctx, "CREATE TRIGGER rogue AFTER UPDATE ON tasks BEGIN SELECT 1; END"); e != nil {
		t.Fatal(e)
	}
	if e = db.commit(ctx, c, nil, task.VerifiedProcedureAssistCASReserveV1); e == nil {
		t.Fatal("schema drift after open admitted")
	}
	var revision uint64
	if e = db.db.QueryRowContext(ctx, "SELECT revision FROM tasks WHERE id=?", v.ID).Scan(&revision); e != nil || revision != v.Revision {
		t.Fatal("task advanced", e)
	}
	if e = db.Close(); e != nil {
		t.Fatal(e)
	}
}
