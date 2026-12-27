package app

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAssistantStateReadPin(t *testing.T) {
	const name = "fixture.json"
	const body = "synthetic-data"
	for _, tc := range []string{"same", "absent", "replaced", "disappeared", "directory", "permissions", "too_large"} {
		t.Run(tc, func(t *testing.T) {
			dir := t.TempDir()
			root, err := os.OpenRoot(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			path := filepath.Join(dir, name)
			if tc != "absent" {
				if err = os.WriteFile(path, []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if tc == "absent" {
				raw, err := readAssistantData(root, name)
				if raw != nil || !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("initial absence: %q, %v", raw, err)
				}
				return
			}
			info, err := root.Lstat(name)
			if err != nil {
				t.Fatal(err)
			}
			switch tc {
			case "replaced", "disappeared", "directory":
				if err = root.Rename(name, "original.json"); err != nil {
					t.Fatal(err)
				}
				if tc == "replaced" {
					err = os.WriteFile(path, []byte(body), 0600)
				} else if tc == "directory" {
					err = root.Mkdir(name, 0700)
				}
			case "permissions":
				if runtime.GOOS == "windows" {
					t.Skip("Unix file mode")
				}
				err = root.Chmod(name, 0644)
			case "too_large":
				err = os.Truncate(path, personalFileLimit+1)
			}
			if err != nil {
				t.Fatal(err)
			}
			raw, err := readAssistantDataPinned(root, name, info)
			if tc == "same" {
				if string(raw) != body || err != nil {
					t.Fatalf("normal read: %q, %v", raw, err)
				}
				return
			}
			if raw != nil || !errors.Is(err, ErrStateCorrupt) || errors.Is(err, os.ErrNotExist) {
				t.Fatalf("changed identity or attributes: content length %d, error %v", len(raw), err)
			}
		})
	}
}
