package host

import (
	"errors"
	"os"
)

// readHostCloseMarker samples only the existing, bounded empty marker. Its
// physical identity does not establish which process published it.
func readHostCloseMarker(root *os.Root) (os.FileInfo, error) {
	before, err := root.Lstat(RuntimeHostClosedMarker)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !validHostCloseMarker(before) {
		return nil, errors.New("invalid local close receipt")
	}
	body, err := ReadReceipt(root, RuntimeHostClosedMarker, 0)
	after, ae := root.Lstat(RuntimeHostClosedMarker)
	if err != nil || ae != nil || len(body) != 0 || !sameHostCloseMarker(before, after) {
		return nil, errors.New("local close receipt changed during observation")
	}
	return after, nil
}

func validHostCloseMarker(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && info.Mode().Perm() == 0600 &&
		info.Size() == 0 && supervisorWitnessObjectIdentity(info) != ""
}

func sameHostCloseMarker(a, b os.FileInfo) bool {
	return validHostCloseMarker(a) && validHostCloseMarker(b) &&
		os.SameFile(a, b) && a.Mode() == b.Mode() && a.ModTime().Equal(b.ModTime()) &&
		supervisorWitnessObjectIdentity(a) == supervisorWitnessObjectIdentity(b)
}

func sameHostCloseDirectory(a, b os.FileInfo) bool {
	return a != nil && b != nil && a.IsDir() && b.IsDir() && a.Mode().Perm() == 0700 && b.Mode().Perm() == 0700 &&
		os.SameFile(a, b) && supervisorWitnessObjectIdentity(a) != "" &&
		supervisorWitnessObjectIdentity(a) == supervisorWitnessObjectIdentity(b)
}

// ObserveRuntimeHostCloseReceipt checks one already opened physical control
// identity twice. It never creates files, acquires leases, or infers that the
// marker is authentic runtime publication, process exit, or task completion.
func ObserveRuntimeHostCloseReceipt(scope RuntimeHostControlScope, base, root *os.Root, id string, originalHost os.FileInfo) (bool, error) {
	changed := errors.New("invalid receipt or changed control scope")
	if base == nil || root == nil || !ValidRuntimeHostControlID(id) {
		return false, changed
	}
	originalBase, err := base.Stat(".")
	if err != nil {
		return false, changed
	}
	bound := func() bool {
		openedHost, err := root.Stat(".")
		if err != nil || !sameHostCloseDirectory(originalHost, openedHost) || !scope.RuntimeHostWorkspaceUnchanged() {
			return false
		}
		current, err := scope.OpenRuntimeHostControlBase(false)
		if err != nil {
			return false
		}
		defer current.Close()
		currentBase, err := current.Stat(".")
		if err != nil || !sameHostCloseDirectory(originalBase, currentBase) {
			return false
		}
		currentHost, err := current.Lstat(id)
		return err == nil && sameHostCloseDirectory(originalHost, currentHost)
	}
	if !bound() {
		return false, changed
	}
	first, err := readHostCloseMarker(root)
	if err != nil {
		return false, err
	}
	second, err := readHostCloseMarker(root)
	if err != nil {
		return false, err
	}
	if !bound() {
		return false, changed
	}
	if first == nil {
		// Publication can legitimately happen during a poll. The next poll
		// must still establish two matching samples before reporting it.
		return false, nil
	}
	if !sameHostCloseMarker(first, second) {
		return false, changed
	}
	return true, nil
}
