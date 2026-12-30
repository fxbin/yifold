//go:build darwin || linux

package host

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeHostCloseObservationPhysicalMarkers(t *testing.T) {
	for _, kind := range []string{"absent", "ordinary", "hardlink", "symlink", "directory", "nonempty", "wrong_mode"} {
		t.Run(kind, func(t *testing.T) {
			f := newSupervisorWitnessFixture(t)
			original, err := f.root.Stat(".")
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(f.root.Name(), RuntimeHostClosedMarker)
			switch kind {
			case "ordinary":
				err = WriteRuntimeHostMarker(f.root, RuntimeHostClosedMarker)
			case "hardlink", "symlink":
				other := filepath.Join(t.TempDir(), "synthetic-empty")
				if err = os.WriteFile(other, nil, 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "hardlink" {
					err = os.Link(other, path)
				} else {
					err = os.Symlink(other, path)
				}
			case "directory":
				err = f.root.Mkdir(RuntimeHostClosedMarker, 0700)
			case "nonempty":
				err = f.root.WriteFile(RuntimeHostClosedMarker, []byte("synthetic"), 0600)
			case "wrong_mode":
				err = f.root.WriteFile(RuntimeHostClosedMarker, nil, 0644)
			}
			if err != nil {
				t.Fatal(err)
			}
			before, beforeErr := f.root.Lstat(RuntimeHostClosedMarker)
			seen, err := ObserveRuntimeHostCloseReceipt(f.scope, f.base, f.root, testWitnessHost, original)
			if kind == "ordinary" || kind == "absent" {
				if err != nil || seen != (kind == "ordinary") {
					t.Fatal(seen, err)
				}
			} else if err == nil || seen {
				t.Fatal("invalid fixture reported a close receipt", seen, err)
			}
			after, afterErr := f.root.Lstat(RuntimeHostClosedMarker)
			if kind == "absent" {
				if !os.IsNotExist(beforeErr) || !os.IsNotExist(afterErr) {
					t.Fatal(beforeErr, afterErr)
				}
			} else if beforeErr != nil || afterErr != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() ||
				before.Size() != after.Size() || !before.ModTime().Equal(after.ModTime()) {
				t.Fatal("observer changed marker", beforeErr, afterErr)
			}
		})
	}
}

func TestRuntimeHostCloseObservationRejectsReplacedAndForeignIdentity(t *testing.T) {
	f := newSupervisorWitnessFixture(t)
	original, err := f.root.Stat(".")
	if err != nil {
		t.Fatal(err)
	}
	if err = WriteRuntimeHostMarker(f.root, RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	first, err := readHostCloseMarker(f.root)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.root.Rename(RuntimeHostClosedMarker, "same-bytes-original"); err != nil {
		t.Fatal(err)
	}
	if err = WriteRuntimeHostMarker(f.root, RuntimeHostClosedMarker); err != nil {
		t.Fatal(err)
	}
	second, err := readHostCloseMarker(f.root)
	if err != nil || sameHostCloseMarker(first, second) {
		t.Fatal("replaced marker accepted as the earlier sample", err)
	}
	const other = "abcdef0123456789abcdef0123456789"
	if err = f.base.Mkdir(other, 0700); err != nil {
		t.Fatal(err)
	}
	if seen, err := ObserveRuntimeHostCloseReceipt(f.scope, f.base, f.root, other, original); seen || err == nil {
		t.Fatal("foreign host accepted", seen, err)
	}
	if err = f.base.Rename(testWitnessHost, "original-host"); err != nil {
		t.Fatal(err)
	}
	if err = f.base.Mkdir(testWitnessHost, 0700); err != nil {
		t.Fatal(err)
	}
	if seen, err := ObserveRuntimeHostCloseReceipt(f.scope, f.base, f.root, testWitnessHost, original); seen || err == nil {
		t.Fatal("replaced host accepted", seen, err)
	}
}
