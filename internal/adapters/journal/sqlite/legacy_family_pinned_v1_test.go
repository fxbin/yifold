package sqlite

import (
	"database/sql/driver"
	"os"
	"path/filepath"
	"testing"
)

func TestLegacyFamilyPinnedJournalOriginalV1(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	owner, e := OpenLegacyFamilyPinnedJournalV1(path)
	if e != nil {
		t.Fatal(e)
	}
	defer owner.Close()
	if owner.JournalV1() == nil || owner.RequireCurrentV1() != nil {
		t.Fatal("fresh original absent")
	}
	b, e := os.ReadFile(path)
	if e != nil {
		t.Fatal(e)
	}
	old, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(path, path+".old"); e != nil {
		t.Skip("platform cannot replace an open DB:", e)
	}
	if e = os.WriteFile(path, b, old.Mode().Perm()); e != nil {
		t.Fatal(e)
	}
	newPin, e := os.Lstat(path)
	if e != nil || os.SameFile(old, newPin) {
		t.Fatal("replacement fixture", e)
	}
	if owner.RequireCurrentV1() == nil {
		t.Fatal("same-byte replacement accepted")
	}
	if e = owner.Close(); e != nil {
		t.Fatal(e)
	}
	if owner.RequireCurrentV1() == nil {
		t.Fatal("released descriptor available")
	}
}

func TestLegacyFamilyPinnedJournalExistingV1(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	first, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = first.Close(); e != nil {
		t.Fatal(e)
	}
	pin, e := os.Lstat(path)
	if e != nil {
		t.Fatal(e)
	}
	owner, e := OpenLegacyFamilyPinnedJournalV1(path)
	if e != nil {
		t.Fatal(e)
	}
	defer owner.Close()
	current, e := os.Lstat(path)
	if e != nil || !os.SameFile(pin, current) || owner.RequireCurrentV1() != nil {
		t.Fatal("existing original not retained", e)
	}
}

func TestLegacyFamilyPinnedJournalLostConnectionNoReopenV1(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	owner, e := OpenLegacyFamilyPinnedJournalV1(filepath.Join(dir, "runs.db"))
	if e != nil {
		t.Fatal(e)
	}
	defer owner.Close()
	c, e := owner.journal.db.Conn(t.Context())
	if e != nil {
		t.Fatal(e)
	}
	if e = c.Raw(func(any) error { return driver.ErrBadConn }); e == nil {
		t.Fatal("disconnect not observed")
	}
	_ = c.Close()
	if _, e = owner.journal.RunIDs(t.Context()); e == nil {
		t.Fatal("physical connection silently reopened")
	}
	if owner.connector.physicalConnects.Load() != 1 {
		t.Fatal("physical connection count", owner.connector.physicalConnects.Load())
	}
}

func TestLegacyFamilyPinnedJournalHardlinkV1(t *testing.T) {
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(dir, "runs.db")
	j, e := Open(path)
	if e != nil {
		t.Fatal(e)
	}
	if e = j.Close(); e != nil {
		t.Fatal(e)
	}
	if e = os.Link(path, path+".alias"); e != nil {
		t.Skip(e)
	}
	if owner, e := OpenLegacyFamilyPinnedJournalV1(path); e == nil {
		owner.Close()
		t.Fatal("shared physical DB gained live family authority")
	}
}
