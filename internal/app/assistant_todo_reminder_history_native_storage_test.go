package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/fxbin/yifold/internal/domain"
)

func nativeTodoReminderHistoryTestSnapshot(t *testing.T, path string) map[string][]byte {
	t.Helper()
	rows := map[string][]byte{}
	entries, e := os.ReadDir(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, entry := range entries {
		p := filepath.Join(path, entry.Name())
		if entry.IsDir() {
			rows[entry.Name()+"/"] = nil
			for name, raw := range nativeTodoReminderHistoryTestSnapshot(t, p) {
				rows[entry.Name()+"/"+name] = raw
			}
		} else {
			raw, e := os.ReadFile(p)
			if e != nil {
				t.Fatal(e)
			}
			rows[entry.Name()] = raw
		}
	}
	return rows
}

func TestNativeTodoReminderHistoryStorageMissingAndNamespace(t *testing.T) {
	state := filepath.Join(t.TempDir(), "absent")
	rows, coverage, gaps, e := listNativeTodoReminderHistory(t.Context(), state)
	if e != nil || coverage != "complete" || len(gaps) != 0 || len(rows) != 0 {
		t.Fatal(rows, coverage, gaps, e)
	}
	waits, coverage, gaps, e := listNativeTodoReminderWaitHistory(t.Context(), state, domain.NewID("mandate"))
	if e != nil || coverage != "complete" || len(gaps) != 0 || len(waits) != 0 {
		t.Fatal(waits, coverage, gaps, e)
	}
	if _, e = os.Lstat(state); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("absent root created", e)
	}

	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	grant := h.grant
	if e = nativeTodoReminderWaitStorageStop(h); e != nil {
		t.Fatal(e)
	}
	if e = h.Close(); e != nil {
		t.Fatal(e)
	}
	path := f.path(t)
	c, found, e := readNativeTodoReminder(t.Context(), f.State, grant.MandateID)
	if e != nil || !found {
		t.Fatal(c, found, e)
	}
	// All of these unrelated records and wait side receipts are excluded.
	for _, name := range []string{domain.NewID("mandate") + ".json", "ordinary-user-document.json", "native-todo-reminder-wait-owner-" + grant.MandateID + ".lock", nativeTodoReminderWaitCheckName(grant.MandateID, grant.Revision)} {
		if e = os.WriteFile(filepath.Join(path, name), []byte("not readable as a checkpoint"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	if e = os.WriteFile(filepath.Join(path, nativeTodoReminderWaitDirectory(grant.WaitID), "final.json"), []byte("corrupt ignored final"), 0600); e != nil {
		t.Fatal(e)
	}
	seed, e := nativeTodoSeed(f.State)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, seed.name()), []byte("corrupt ignored personal todo"), 0600); e != nil {
		t.Fatal(e)
	}
	before := nativeTodoReminderHistoryTestSnapshot(t, path)
	rows, coverage, gaps, e = listNativeTodoReminderHistory(t.Context(), f.State)
	if e != nil || coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(rows, []nativeTodoReminderCheckpoint{c}) {
		t.Fatal(rows, coverage, gaps, e)
	}
	waits, coverage, gaps, e = listNativeTodoReminderWaitHistory(t.Context(), f.State, grant.MandateID)
	if e != nil || coverage != "complete" || len(gaps) != 0 || !reflect.DeepEqual(waits, []nativeTodoReminderWaitGrant{grant}) {
		t.Fatal(waits, coverage, gaps, e)
	}
	waits, coverage, gaps, e = listNativeTodoReminderWaitHistory(t.Context(), f.State, domain.NewID("mandate"))
	if e != nil || coverage != "complete" || len(gaps) != 0 || len(waits) != 0 {
		t.Fatal(waits, coverage, gaps, e)
	}
	after := nativeTodoReminderHistoryTestSnapshot(t, path)
	if !reflect.DeepEqual(before, after) {
		t.Fatal("history modified state")
	}
}
func nativeTodoReminderHistoryTestWriteCheckpoint(t *testing.T, r *os.Root, c nativeTodoReminderCheckpoint) string {
	t.Helper()
	name := nativeTodoReminderName(c.MandateID)
	if e := writeResidentReceipt(r, name+".lock", nil); e != nil {
		t.Fatal(e)
	}
	if _, e := writeAssistantProbeRecord(r, name, c); e != nil {
		t.Fatal(e)
	}
	return name
}
func nativeTodoReminderHistoryTestWriteWait(t *testing.T, r *os.Root, name string, g nativeTodoReminderWaitGrant) {
	t.Helper()
	if e := r.Mkdir(name, 0700); e != nil {
		t.Fatal(e)
	}
	child, _, e := openAssistantProbeChild(r, name)
	if e != nil {
		t.Fatal(e)
	}
	_, e = writeAssistantProbeRecord(child, "start.json", g)
	e = errors.Join(e, child.Close())
	if e != nil {
		t.Fatal(e)
	}
}
func nativeTodoReminderHistoryTestNewCheckpoint(t *testing.T, c nativeTodoReminderCheckpoint) nativeTodoReminderCheckpoint {
	t.Helper()
	c.RecordID = domain.NewID("item")
	c.MandateID = nativeTodoReminderMandateID(c.RecordID)
	c.ReminderID = domain.NewID("item")
	var e error
	c.ReviewDigest, e = nativeTodoReminderReviewDigest(c)
	if e != nil || !nativeTodoReminderCheckpointValid(c) {
		t.Fatal(c, e)
	}
	return c
}
func nativeTodoReminderHistoryTestNewWait(t *testing.T, g nativeTodoReminderWaitGrant, other bool) nativeTodoReminderWaitGrant {
	t.Helper()
	g.WaitID = domain.NewID("wait")
	if other {
		g.RecordID = domain.NewID("item")
		g.MandateID = nativeTodoReminderMandateID(g.RecordID)
		g.ReminderID = domain.NewID("item")
	}
	var e error
	g.ReviewDigest, e = nativeTodoReminderWaitReviewDigest(g)
	if e != nil || !nativeTodoReminderWaitGrantValid(g, true) {
		t.Fatal(g, e)
	}
	return g
}
func TestNativeTodoReminderHistoryStorageMalformed(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	grant := h.grant
	h.Close()
	path := f.path(t)
	c, found, e := readNativeTodoReminder(t.Context(), f.State, grant.MandateID)
	if e != nil || !found {
		t.Fatal(c, found, e)
	}
	r, _, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	// Cross-ID canonical envelope, isolated malformed lock, lock-only tombstone,
	// and malformed namespace entries never produce an inferred row.
	badID := domain.NewID("mandate")
	if e = writeResidentReceipt(r, nativeTodoReminderName(badID)+".lock", nil); e != nil {
		t.Fatal(e)
	}
	if _, e = writeAssistantProbeRecord(r, nativeTodoReminderName(badID), c); e != nil {
		t.Fatal(e)
	}
	if e = writeResidentReceipt(r, nativeTodoReminderName(domain.NewID("mandate"))+".lock", nil); e != nil {
		t.Fatal(e)
	}
	invalidLock := nativeTodoReminderHistoryTestNewCheckpoint(t, c)
	name := nativeTodoReminderHistoryTestWriteCheckpoint(t, r, invalidLock)
	if e = os.WriteFile(filepath.Join(path, name+".lock"), []byte("bad lock"), 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(path, "native-todo-reminder-mandate_bad.json"), []byte("malformed"), 0600); e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		if e = exec.Command("mkfifo", "-m", "600", filepath.Join(path, nativeTodoReminderName(domain.NewID("mandate")))).Run(); e != nil {
			t.Fatal(e)
		}
	}
	rows, coverage, gaps, e := listNativeTodoReminderHistory(t.Context(), f.State)
	if e != nil || coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidate) || !reflect.DeepEqual(rows, []nativeTodoReminderCheckpoint{c}) {
		t.Fatal(rows, coverage, gaps, e)
	}
	// Valid other mandate is not output; bad/cross-ID grants cannot infer
	// affiliation with the selected mandate and expose no candidate IDs.
	other := nativeTodoReminderHistoryTestNewWait(t, grant, true)
	nativeTodoReminderHistoryTestWriteWait(t, r, nativeTodoReminderWaitDirectory(other.WaitID), other)
	nativeTodoReminderHistoryTestWriteWait(t, r, nativeTodoReminderWaitDirectory(domain.NewID("wait")), grant)
	if e = r.Mkdir(nativeTodoReminderWaitDirectory(domain.NewID("wait")), 0700); e != nil {
		t.Fatal(e)
	}
	if e = r.Mkdir("native-todo-reminder-wait-wait_broken", 0700); e != nil {
		t.Fatal(e)
	}
	if runtime.GOOS != "windows" {
		d := nativeTodoReminderWaitDirectory(domain.NewID("wait"))
		if e = r.Mkdir(d, 0700); e != nil {
			t.Fatal(e)
		}
		if e = exec.Command("mkfifo", "-m", "600", filepath.Join(path, d, "start.json")).Run(); e != nil {
			t.Fatal(e)
		}
	}
	waits, coverage, gaps, e := listNativeTodoReminderWaitHistory(t.Context(), f.State, grant.MandateID)
	if e != nil || coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidate) || !reflect.DeepEqual(waits, []nativeTodoReminderWaitGrant{grant}) {
		t.Fatal(waits, coverage, gaps, e)
	}
	waits, coverage, gaps, e = listNativeTodoReminderWaitHistory(t.Context(), f.State, other.MandateID)
	if e != nil || coverage != "partial" || !reflect.DeepEqual(waits, []nativeTodoReminderWaitGrant{other}) {
		t.Fatal(waits, coverage, gaps, e)
	}
}
func TestNativeTodoReminderHistoryStorageCandidateLimit(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	h, e := f.reserve(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	grant := h.grant
	h.Close()
	path := f.path(t)
	root, _, e := openAssistantProbeRoot(path)
	if e != nil {
		t.Fatal(e)
	}
	defer root.Close()
	c, found, e := readNativeTodoReminder(t.Context(), f.State, grant.MandateID)
	if e != nil || !found {
		t.Fatal(c, found, e)
	}
	old := time.Now().Add(-time.Hour)
	if e = os.Chtimes(filepath.Join(path, nativeTodoReminderName(c.MandateID)), old, old); e != nil {
		t.Fatal(e)
	}
	if e = os.Chtimes(filepath.Join(path, nativeTodoReminderWaitDirectory(grant.WaitID)), old, old); e != nil {
		t.Fatal(e)
	}
	for range nativeTodoReminderHistoryCandidateLimit {
		next := nativeTodoReminderHistoryTestNewCheckpoint(t, c)
		nativeTodoReminderHistoryTestWriteCheckpoint(t, root, next)
		g := nativeTodoReminderHistoryTestNewWait(t, grant, true)
		nativeTodoReminderHistoryTestWriteWait(t, root, nativeTodoReminderWaitDirectory(g.WaitID), g)
	}
	rows, coverage, gaps, e := listNativeTodoReminderHistory(t.Context(), f.State)
	if e != nil || coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidateLimit) || len(rows) != nativeTodoReminderHistoryCandidateLimit {
		t.Fatal(len(rows), coverage, gaps, e)
	}
	for _, row := range rows {
		if row.MandateID == c.MandateID {
			t.Fatal("mtime candidate selection ignored")
		}
	}
	waits, coverage, gaps, e := listNativeTodoReminderWaitHistory(t.Context(), f.State, grant.MandateID)
	if e != nil || coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapCandidateLimit) || len(waits) != 0 {
		t.Fatal(waits, coverage, gaps, e)
	}
}
func TestNativeTodoReminderHistoryStorageRootLimit(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	path := f.path(t)
	for i := 0; i < nativeTodoReminderHistoryRootLimit+1; i++ {
		if e := os.WriteFile(filepath.Join(path, fmt.Sprintf("unrelated-%04d", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	rows, coverage, gaps, e := listNativeTodoReminderHistory(t.Context(), f.State)
	if e != nil || coverage != "unavailable" || !slices.Contains(gaps, nativeTodoReminderHistoryGapRootLimit) || len(rows) != 0 {
		t.Fatal(rows, coverage, gaps, e)
	}
	waits, coverage, gaps, e := listNativeTodoReminderWaitHistory(t.Context(), f.State, f.Grant.MandateID)
	if e != nil || coverage != "unavailable" || !slices.Contains(gaps, nativeTodoReminderHistoryGapRootLimit) || len(waits) != 0 {
		t.Fatal(waits, coverage, gaps, e)
	}
}
func TestNativeTodoReminderHistoryStoragePinnedChange(t *testing.T) {
	for _, mode := range []string{"checkpoint", "lock", "wait-start", "wait-child", "root", "different-mandate-start", "name-added"} {
		t.Run(mode, func(t *testing.T) {
			f := nativeTodoReminderWaitStorageSetup(t)
			h, e := f.reserve(t.Context())
			if e != nil {
				t.Fatal(e)
			}
			grant := h.grant
			h.Close()
			seed, e := nativeTodoSeed(f.State)
			if e != nil {
				t.Fatal(e)
			}
			altered := false
			if mode == "wait-start" || mode == "wait-child" || mode == "different-mandate-start" {
				selected := grant.MandateID
				if mode == "different-mandate-start" {
					selected = domain.NewID("mandate")
				}
				waits, coverage, gaps, e := listNativeTodoReminderHistoryIndex(t.Context(), f.State, true, func(root *os.Root, path, canonical string, info os.FileInfo, candidate nativeTodoReminderHistoryCandidate) (nativeTodoReminderHistoryObservation[nativeTodoReminderWaitGrant], string) {
					ob, gap := observeNativeTodoReminderWaitHistoryGrant(root, path, canonical, info, selected, candidate)
					if gap == "" && !altered {
						altered = true
						if mode == "wait-child" {
							p := filepath.Join(path, candidate.name)
							if e := os.Rename(p, p+".saved"); e != nil {
								t.Fatal(e)
							}
							nativeTodoReminderHistoryTestWriteWait(t, root, candidate.name, grant)
						} else {
							child, _, e := openAssistantProbeChild(root, candidate.name)
							if e != nil {
								t.Fatal(e)
							}
							raw, e := readAssistantProbeBytes(child, "start.json")
							if e != nil {
								t.Fatal(e)
							}
							if e = writeAssistantData(child, "start.json", raw); e != nil {
								t.Fatal(e)
							}
							child.Close()
						}
					}
					return ob, gap
				})
				if e != nil || !altered || coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) || len(waits) != 0 {
					t.Fatal(waits, coverage, gaps, e, altered)
				}
				return
			}
			rows, coverage, gaps, e := listNativeTodoReminderHistoryIndex(t.Context(), f.State, false, func(root *os.Root, path, canonical string, info os.FileInfo, candidate nativeTodoReminderHistoryCandidate) (nativeTodoReminderHistoryObservation[nativeTodoReminderCheckpoint], string) {
				ob, gap := observeNativeTodoReminderHistoryCheckpoint(root, path, canonical, info, seed.Agent, candidate)
				if gap == "" && !altered {
					altered = true
					switch mode {
					case "checkpoint":
						raw, e := readAssistantProbeBytes(root, candidate.name)
						if e != nil {
							t.Fatal(e)
						}
						if e = writeAssistantData(root, candidate.name, raw); e != nil {
							t.Fatal(e)
						}
					case "lock":
						p := filepath.Join(path, candidate.name+".lock")
						if e = os.Rename(p, p+".saved"); e != nil {
							t.Fatal(e)
						}
						if e = os.WriteFile(p, nil, 0600); e != nil {
							t.Fatal(e)
						}
					case "root":
						if e = os.Rename(path, path+".saved"); e != nil {
							t.Fatal(e)
						}
						if e = os.Mkdir(path, 0700); e != nil {
							t.Fatal(e)
						}
					case "name-added":
						if e = writeResidentReceipt(root, nativeTodoReminderName(domain.NewID("mandate"))+".lock", nil); e != nil {
							t.Fatal(e)
						}
					}
				}
				return ob, gap
			})
			if e != nil || !altered {
				t.Fatal(coverage, gaps, e, altered)
			}
			if mode == "root" {
				if coverage != "unavailable" || !slices.Contains(gaps, nativeTodoReminderHistoryGapRoot) || len(rows) != 0 {
					t.Fatal(rows, coverage, gaps)
				}
			} else if mode == "name-added" {
				if coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) || len(rows) != 1 {
					t.Fatal(rows, coverage, gaps)
				}
			} else if coverage != "partial" || !slices.Contains(gaps, nativeTodoReminderHistoryGapChanged) || len(rows) != 0 {
				t.Fatal(rows, coverage, gaps)
			}
		})
	}
}
func TestNativeTodoReminderHistoryStorageCancellation(t *testing.T) {
	f := nativeTodoReminderWaitStorageSetup(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, _, e := listNativeTodoReminderHistory(ctx, f.State); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, _, _, e := listNativeTodoReminderWaitHistory(ctx, f.State, f.Grant.MandateID); !errors.Is(e, context.Canceled) {
		t.Fatal(e)
	}
	if _, _, _, e := listNativeTodoReminderWaitHistory(t.Context(), f.State, "bad"); e == nil {
		t.Fatal("invalid scope")
	}
}
