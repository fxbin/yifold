//go:build darwin || linux

package sqlite

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestNativeSelectedBirthObservationB287aExactAbsentEmptyPair(t *testing.T) {
	dir, dirPin := b274Dir(t)
	path := filepath.Join(dir, "runs.db")
	before, e := os.ReadDir(dir)
	if e != nil || RequireAbsentGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, dirPin) != nil {
		t.Fatal("original absence", e)
	}
	after, e := os.ReadDir(dir)
	if e != nil || !reflect.DeepEqual(before, after) {
		t.Fatal("absence wrote files")
	}
	pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, dirPin)
	if e != nil {
		t.Fatal(e)
	}
	emptyBytes := b263Disk(t, path)
	if RequireAbsentGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, dirPin) == nil || RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(t.Context(), path, pin) != nil || !reflect.DeepEqual(emptyBytes, b263Disk(t, path)) {
		t.Fatal("original initialized empty proof")
	}
	d, r := b263Drafts(t)
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, d, r)
	if e != nil {
		t.Fatal(e)
	}
	bytes := b263Disk(t, path)
	got, e := ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, born.Pin, born.Events, r)
	if e != nil || !reflect.DeepEqual(got, born.Events) || RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(t.Context(), path, born.Pin) == nil || !reflect.DeepEqual(bytes, b263Disk(t, path)) {
		t.Fatal("actual original pair cold", e)
	}
	other := born.Events
	other[0].EventID = "foreign_fixture"
	if got, e := ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, born.Pin, other, r); e == nil || got[0].EventID != "" {
		t.Fatal("foreign pair proof")
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, pin, born.Events, r); e == nil {
		t.Fatal("preappend pin treated as postappend")
	}
}
func TestNativeSelectedBirthObservationB287aAbsentRejectsAliases(t *testing.T) {
	for _, mode := range []string{"case alias", "wal", "shm", "rollback", "foreign pin", "wrong mode", "directory alias", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			dir, pin := b274Dir(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var path string
			switch mode {
			case "case alias":
				path = filepath.Join(dir, "RUNS.DB")
			case "wal":
				path = filepath.Join(dir, "RUNS.DB-WAL")
			case "shm":
				path = filepath.Join(dir, "runs.db-shm")
			case "rollback":
				path = filepath.Join(dir, "runs.db-journal")
			case "foreign pin":
				_, pin = b274Dir(t)
			case "wrong mode":
				if e := os.Chmod(dir, 0755); e != nil {
					t.Fatal(e)
				}
			case "directory alias":
				other, _ := b274Dir(t)
				alias := filepath.Join(other, "alias")
				if e := os.Symlink(dir, alias); e != nil {
					t.Fatal(e)
				}
				dir = alias
			case "canceled":
				cancel()
			}
			if path != "" {
				if e := os.WriteFile(path, []byte("synthetic protected"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			before, e := os.ReadDir(dir)
			if e != nil {
				t.Fatal(e)
			}
			if RequireAbsentGoalDAGNativeSelectedBirthJournalV1(ctx, dir, pin) == nil {
				t.Fatal("invalid absent scope")
			}
			after, e := os.ReadDir(dir)
			if e != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("absent rejection modified namespace", e)
			}
			if path != "" {
				raw, e := os.ReadFile(path)
				if e != nil || string(raw) != "synthetic protected" {
					t.Fatal("protected alias changed", e)
				}
			}
		})
	}
}
func TestNativeSelectedBirthObservationB287aEmptyForeignDamaged(t *testing.T) {
	for _, mode := range []string{"foreign pin", "sidecar", "corrupt", "schema object", "nonempty", "replaced inode", "canceled"} {
		t.Run(mode, func(t *testing.T) {
			dir, dirPin := b274Dir(t)
			path := filepath.Join(dir, "runs.db")
			pin, e := InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), dir, dirPin)
			if e != nil {
				t.Fatal(e)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			switch mode {
			case "foreign pin":
				other, p := b274Dir(t)
				pin, e = InitializeGoalDAGNativeSelectedBirthJournalV1(t.Context(), other, p)
				if e != nil {
					t.Fatal(e)
				}
			case "sidecar":
				if e = os.WriteFile(path+"-wal", []byte("fixture"), 0600); e != nil {
					t.Fatal(e)
				}
			case "corrupt":
				if e = os.WriteFile(path, []byte("not sqlite fixture"), 0600); e != nil {
					t.Fatal(e)
				}
				pin = b263Pin(t, path)
			case "schema object":
				j, err := OpenExistingReadWriteContext(t.Context(), path, pin.File)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = j.db.ExecContext(t.Context(), "CREATE TABLE foreign_fixture(id TEXT)"); err != nil {
					t.Fatal(err)
				}
				if err = j.Close(); err != nil {
					t.Fatal(err)
				}
				pin = b263Pin(t, path)
			case "nonempty":
				d, r := b263Drafts(t)
				born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, pin, d, r)
				if e != nil {
					t.Fatal(e)
				}
				pin = born.Pin
			case "replaced inode":
				raw := b263Disk(t, path)
				if e = os.Rename(path, path+".original"); e != nil {
					t.Fatal(e)
				}
				if e = os.WriteFile(path, raw, 0600); e != nil {
					t.Fatal(e)
				}
			case "canceled":
				cancel()
			}
			before := b263Disk(t, path)
			entries, e := os.ReadDir(dir)
			if e != nil {
				t.Fatal(e)
			}
			if RequireColdEmptyGoalDAGNativeSelectedBirthJournalV1(ctx, path, pin) == nil {
				t.Fatal("invalid empty proof")
			}
			after, e := os.ReadDir(dir)
			if e != nil || !reflect.DeepEqual(entries, after) || !reflect.DeepEqual(before, b263Disk(t, path)) {
				t.Fatal("empty rejection changed original state")
			}
		})
	}
}
func TestNativeSelectedBirthObservationB287aBoundedNamespace(t *testing.T) {
	path := b263Path(t)
	d, r := b263Drafts(t)
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, b263Pin(t, path), d, r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, born.Pin, born.Events, r); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4097; i++ {
		if e = os.WriteFile(filepath.Join(filepath.Dir(path), fmt.Sprintf("synthetic-%04d", i)), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	pin := b263Pin(t, path)
	before := b263Disk(t, path)
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, pin, born.Events, r); e == nil {
		t.Fatal("unbounded directory accepted")
	}
	if !reflect.DeepEqual(before, b263Disk(t, path)) {
		t.Fatal("unbounded rejection changed db")
	}
}
func TestNativeSelectedBirthObservationB287aBornAliasHold(t *testing.T) {
	path := b263Path(t)
	d, r := b263Drafts(t)
	born, e := AppendGoalDAGNativeSelectedBirthPairV1(t.Context(), path, b263Pin(t, path), d, r)
	if e != nil {
		t.Fatal(e)
	}
	// Case variants of SQLite sidecar names are also forbidden even on
	// case-sensitive filesystems; no attempt to interpret the bytes.
	alias := filepath.Join(filepath.Dir(path), "RUNS.DB-JOURNAL")
	if e = os.WriteFile(alias, []byte("protected"), 0600); e != nil {
		t.Fatal(e)
	}
	before := b263Disk(t, path)
	entries, e := os.ReadDir(filepath.Dir(path))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = ReadColdGoalDAGNativeSelectedBirthPairOwnedV1(t.Context(), path, born.Pin, born.Events, r); e == nil {
		t.Fatal("born namespace alias accepted")
	}
	after, e := os.ReadDir(filepath.Dir(path))
	if e != nil || !reflect.DeepEqual(entries, after) || !reflect.DeepEqual(before, b263Disk(t, path)) {
		t.Fatal("born rejection modified namespace")
	}
}
