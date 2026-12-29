//go:build darwin || linux

package app

import (
	"bytes"
	"os"
	"syscall"
)

func verifiedProcedureMaterialDirCurrentV1(path string, expected os.FileInfo, root *os.Root) bool {
	current, e := projectVerificationPairPrivateDir(path)
	if e != nil || !verifiedProcedureSourceSameV1(expected, current, false) {
		return false
	}
	if root != nil {
		fd, e := root.Stat(".")
		if e != nil || !verifiedProcedureSourceSameV1(expected, fd, false) {
			return false
		}
	}
	return true
}

func verifiedProcedureMaterialFileInfoV1(info os.FileInfo, nlink uint64) bool {
	if info == nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return false
	}
	s, ok := info.Sys().(*syscall.Stat_t)
	return ok && s.Ino != 0 && uint32(s.Uid) == uint32(os.Geteuid()) && uint64(s.Nlink) == nlink
}
func verifiedProcedureMaterialLinkedSameV1(a, b os.FileInfo, nlink uint64) bool {
	return verifiedProcedureMaterialFileInfoV1(a, 1) && verifiedProcedureMaterialFileInfoV1(b, nlink) && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func verifiedProcedureMaterialReadV1(root *os.Root, name string, raw []byte, expected os.FileInfo) (*os.File, os.FileInfo, error) {
	fail := func() (*os.File, os.FileInfo, error) { return nil, nil, ErrRunExperiencePreviewV1 }
	info, e := root.Lstat(name)
	if e != nil || !verifiedProcedureMaterialFileInfoV1(info, 1) || info.Size() != int64(len(raw)) || expected != nil && !verifiedProcedureSourceSameV1(expected, info, true) {
		return fail()
	}
	f, e := root.OpenFile(name, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if e != nil {
		return fail()
	}
	opened, e := f.Stat()
	if e != nil || !verifiedProcedureSourceSameV1(info, opened, true) {
		_ = f.Close()
		return fail()
	}
	body := make([]byte, len(raw))
	n, e := f.ReadAt(body, 0)
	after, ae := root.Lstat(name)
	again, fe := f.Stat()
	if e != nil || n != len(raw) || !bytes.Equal(body, raw) || ae != nil || fe != nil || !verifiedProcedureSourceSameV1(info, after, true) || !verifiedProcedureSourceSameV1(info, again, true) {
		_ = f.Close()
		return fail()
	}
	return f, info, nil
}
