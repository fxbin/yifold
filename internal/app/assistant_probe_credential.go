package app

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/fxbin/yifold/internal/runtime/credential"
)

// Resolve only the referenced user slot, after the probe claim. No old
// workspace or fallback credentials. The same regular descriptor supplies
// bounded bytes; a replaced FIFO cannot hang the connector.
func assistantProbeCredential(name string) (string, error) {
	if name == "" {
		return "", nil
	}
	if credential.ValidateEnvReference(name) != nil {
		return "", ErrTaskConflict
	}
	if value := os.Getenv(name); value != "" {
		return value, nil
	}
	path, err := credential.UserKeysPath()
	if err != nil {
		return "", ErrTaskConflict
	}
	dir, nameOnDisk := filepath.Dir(path), filepath.Base(path)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil || !info.IsDir() {
		return "", ErrTaskConflict
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", ErrTaskConflict
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		return "", ErrTaskConflict
	}
	entry, err := root.Lstat(nameOnDisk)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", ErrTaskConflict
	}
	raw, err := readAssistantProbeCredential(root, nameOnDisk, entry)
	if err != nil {
		return "", ErrTaskConflict
	}
	latest, err := os.Lstat(dir)
	if err != nil || !os.SameFile(info, latest) {
		return "", ErrTaskConflict
	}
	value := ""
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		n, v, found := strings.Cut(line, "=")
		if !found || credential.ValidateEnvReference(n) != nil {
			return "", ErrTaskConflict
		}
		if n == name && value == "" {
			value = v
		}
	}
	return value, nil
}

func validAssistantProbeCredentialInfo(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 && info.Size() >= 0 && info.Size() <= 1<<20
}
func readAssistantProbeCredential(root *os.Root, name string, expected os.FileInfo) ([]byte, error) {
	if !validAssistantProbeCredentialInfo(expected) {
		return nil, ErrTaskConflict
	}
	f, err := openAssistantData(root, name)
	if err != nil {
		return nil, ErrTaskConflict
	}
	defer f.Close()
	opened, err := f.Stat()
	same := func(info os.FileInfo) bool {
		return validAssistantProbeCredentialInfo(info) && os.SameFile(expected, info) && expected.Size() == info.Size() && expected.ModTime().Equal(info.ModTime())
	}
	if err != nil || !same(opened) {
		return nil, ErrTaskConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil || int64(len(raw)) != opened.Size() {
		return nil, ErrTaskConflict
	}
	post, err := f.Stat()
	if err != nil || !same(post) {
		return nil, ErrTaskConflict
	}
	current, err := root.Lstat(name)
	if err != nil || !same(current) {
		return nil, ErrTaskConflict
	}
	return raw, nil
}
