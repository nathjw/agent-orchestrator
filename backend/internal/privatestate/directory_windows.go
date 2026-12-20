// Package privatestate protects AO-owned Windows state.
package privatestate

import (
	"errors"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ProtectDirectory restricts a dedicated, existing state directory to the daemon user and SYSTEM.
func ProtectDirectory(path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Verify and protect the same directory, without following junctions or symlinks.
	handle, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL|windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(handle)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(handle, &info); err != nil {
		return err
	}
	if info.FileAttributes&(windows.FILE_ATTRIBUTE_DIRECTORY|windows.FILE_ATTRIBUTE_REPARSE_POINT) != windows.FILE_ATTRIBUTE_DIRECTORY {
		return errors.New("local daemon state must be a directory, not a reparse point")
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return errors.New("local daemon state directory belongs to another user")
	}
	// New children inherit access for this user and SYSTEM. Set only the root's
	// descriptor, without propagating changes through existing worktrees.
	if privateDirectoryACL(sd, owner) {
		return nil
	}
	private, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + owner.String() + ")")
	if err != nil {
		return err
	}
	if err := windows.SetKernelObjectSecurity(handle, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, private); err != nil {
		return err
	}
	secured, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	if !privateDirectoryACL(secured, owner) {
		return errors.New("could not verify private daemon state permissions")
	}
	return nil
}

// Windows can render SIDs as aliases and include extra descriptor control
// flags in SDDL. Check the protected DACL and both inheritable grants directly.
func privateDirectoryACL(sd *windows.SECURITY_DESCRIPTOR, owner *windows.SID) bool {
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 2 {
		return false
	}
	const fileAllAccess = 0x1f01ff // FILE_ALL_ACCESS (SDDL FA)
	var user, system bool
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil || ace == nil ||
			ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE ||
			ace.Header.AceFlags != windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT || ace.Mask != fileAllAccess {
			return false
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if !sid.IsValid() {
			return false
		}
		user = user || sid.Equals(owner)
		system = system || sid.IsWellKnown(windows.WinLocalSystemSid)
	}
	return user && system
}
