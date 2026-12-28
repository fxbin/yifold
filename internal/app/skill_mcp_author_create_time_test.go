//go:build darwin || linux

package app

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/canonicaljson"
	"github.com/fxbin/yifold/internal/capabilities/task"
	tasksqlite "github.com/fxbin/yifold/internal/capabilities/task/sqlite"
	"github.com/fxbin/yifold/internal/config"
	"github.com/fxbin/yifold/internal/domain"
	"github.com/fxbin/yifold/internal/ports"
)

// The test-owned SQLite row and canonical O_EXCL claim intentionally agree on
// identity and definition, but some pairs contradict the reviewed time window.
// Cold MCP evidence must not turn that temporal contradiction into a success.
// Historical valid receipts are still readable after the original window.
func TestMCPAuthorCreationColdDecisionWindow(t *testing.T) {
	decisionAt := time.Date(2020, 1, 2, 3, 4, 5, 6, time.UTC)
	for _, tc := range []struct {
		name      string
		createdAt time.Time
		mcp       bool
		created   bool
	}{
		{"MCP-before-one-nanosecond", decisionAt.Add(-time.Nanosecond), true, false},
		{"MCP-inclusive-start-historical", decisionAt, true, true},
		{"MCP-before-exclusive-end-historical", decisionAt.Add(skillAuthorCreateTTL - time.Nanosecond), true, true},
		{"MCP-at-exclusive-end", decisionAt.Add(skillAuthorCreateTTL), true, false},
		{"MCP-after-end-one-nanosecond", decisionAt.Add(skillAuthorCreateTTL + time.Nanosecond), true, false},
		{"legacy-earlier-time-unchanged", decisionAt.Add(-time.Nanosecond), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			physical := func() string {
				t.Helper()
				p, e := filepath.EvalSymlinks(t.TempDir())
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			workspace, source, state := physical(), physical(), physical()
			cfg := config.Defaults()
			cfg.Provider.BaseURL = "http://127.0.0.1:1/v1"
			cfg.Provider.Model = "fixture"
			target := TaskScope{Workspace: workspace, StateDir: state, Config: cfg}
			run := domain.NewRunID()
			obs := "sha256:" + strings.Repeat("a", 64)
			d := SkillAuthorCreateDecision{ReviewDigest: "sha256:" + strings.Repeat("b", 64), AcceptedAt: decisionAt, Reason: "explicit isolated MCP author review"}
			s, e := resolveAuthorCreateScopeWithKind(source, target, run, obs, tc.mcp)
			if e != nil {
				t.Fatal(e)
			}
			row, e := task.New(s.hash, TaskDefinition{Goal: "Synthetic candidate author", Acceptance: []string{"fixed independent criterion"}}, tc.createdAt)
			if e != nil || row.CreatedAt != tc.createdAt {
				t.Fatal("test row did not preserve actual requested instant", e)
			}
			dbPath := target.databasePath(s.hash)
			store, e := tasksqlite.Open(t.Context(), dbPath, false)
			if e != nil {
				t.Fatal(e)
			}
			if e = store.Create(t.Context(), row); e != nil {
				_ = store.Close()
				t.Fatal(e)
			}
			if e = store.Close(); e != nil {
				t.Fatal(e)
			}
			dg, e := canonicaljson.Fingerprint("yifold.skill-author-create.definition.v1", row.Definition)
			if e != nil {
				t.Fatal(e)
			}
			root, dirInfo, e := s.open(true)
			if e != nil {
				t.Fatal(e)
			}
			defer root.Close()
			rec := authorCreateReceipt{Version: 1, Key: s.key, Decision: d, DefinitionDigest: dg, ReviewConfigFingerprint: target.Config.Fingerprint(), ReviewedMaxModelRequests: 4, TaskID: row.ID, CreatedAt: row.CreatedAt}
			raw, e := canonicaljson.Marshal(rec)
			if e != nil {
				t.Fatal(e)
			}
			if e = writeResidentReceipt(root, s.slot, raw); e != nil {
				t.Fatal(e)
			}
			if e = writeResidentReceipt(root, s.slot, raw); !errors.Is(e, os.ErrExist) {
				t.Fatal("original exclusive claim overwritten", e)
			}
			info, e := root.Lstat(s.slot)
			if e != nil || !info.Mode().IsRegular() {
				t.Fatal("physical original receipt unavailable", e)
			}
			dbBefore, e := os.ReadFile(dbPath)
			if e != nil {
				t.Fatal(e)
			}
			called := 0
			svc := Service{NewProvider: func(config.Config) (ports.Provider, error) {
				called++
				return nil, errors.New("unwanted provider construction")
			}}
			// Cold read has no present-day configuration dependence. Use
			// defaults deliberately lacking the fixture's original provider.
			cold := TaskScope{Workspace: workspace, StateDir: state, Config: config.Defaults()}
			var out SkillAuthorCreateObservation
			if tc.mcp {
				out, e = svc.ReadSkillMCPAuthorTaskCreation(t.Context(), source, cold, run, obs, d)
			} else {
				out, e = svc.ReadSkillAuthorTaskCreation(t.Context(), source, cold, run, obs, d)
			}
			if tc.created {
				if e != nil || out.Status != "created" || out.TaskID != row.ID || out.Current == nil || !reflect.DeepEqual(*out.Current, row) {
					t.Errorf("historical valid or legacy receipt was degraded: %+v %v", out, e)
				}
			} else if out.Status == "created" || out.Current != nil || (out.Status != "unconfirmed" && out.Status != "reserved") ||
				(out.TaskID != "" && out.TaskID != row.ID) {
				t.Errorf("temporally contradictory MCP claim accepted: created=%s accepted=%s out=%+v error=%v", row.CreatedAt.Format(time.RFC3339Nano), d.AcceptedAt.Format(time.RFC3339Nano), out, e)
			}
			fresh, freshRootInfo, e := s.open(false)
			if e != nil {
				t.Fatal(e)
			}
			defer fresh.Close()
			again, againRaw, againInfo, e := readAuthorCreateReceipt(fresh, s.slot)
			if e != nil || !os.SameFile(dirInfo, freshRootInfo) || !os.SameFile(info, againInfo) || again != rec || !bytes.Equal(raw, againRaw) {
				t.Fatal("cold read changed original physical receipt", e)
			}
			if dbAfter, e := os.ReadFile(dbPath); e != nil || !bytes.Equal(dbBefore, dbAfter) {
				t.Fatal("cold read changed original physical Task store", e)
			}
			if called != 0 {
				t.Fatal("cold time validation constructed a provider")
			}
		})
	}
}
