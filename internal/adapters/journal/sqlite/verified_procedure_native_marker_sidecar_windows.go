//go:build windows

package sqlite

import (
	"os"

	"golang.org/x/sys/windows"
)

func verifiedProcedureMarkerOwnerV1(f *os.File, info os.FileInfo) bool {
	if f == nil || info == nil || !info.Mode().IsRegular() {
		return false
	}
	var identity windows.ByHandleFileInformation
	handle := windows.Handle(f.Fd())
	if windows.GetFileInformationByHandle(handle, &identity) != nil || identity.NumberOfLinks != 1 {
		return false
	}
	sd, e := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if e != nil || sd == nil {
		return false
	}
	owner, _, e := sd.Owner()
	if e != nil || owner == nil {
		return false
	}
	token, e := windows.OpenCurrentProcessToken()
	if e != nil {
		return false
	}
	defer token.Close()
	user, e := token.GetTokenUser()
	return e == nil && user != nil && user.User.Sid != nil && owner.Equals(user.User.Sid)
}

// Windows FileMode has no POSIX owner/group ACL semantics. Only the explicit checkpointed observer uses the actual owner SID/link check on the held descriptor. Historical strict mode is unchanged.
func verifiedProcedureMarkerModeV1(info os.FileInfo, allowEmpty bool) bool {
	return info != nil && (allowEmpty || info.Mode().Perm()&0022 == 0)
}
