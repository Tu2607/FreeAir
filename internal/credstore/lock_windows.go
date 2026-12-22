package credstore

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	fullAccess   = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff // FILE_ALL_ACCESS
	inheritToAll = windows.OBJECT_INHERIT_ACE | windows.CONTAINER_INHERIT_ACE
)

// createDir gives a new directory a protected DACL that grants only the current
// user and SYSTEM access and passes the same access to its files. An existing
// directory is left alone for checkAccess to judge.
func createDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	user, err := currentUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf("O:%[1]sD:P(A;OICI;FA;;;SY)(A;OICI;FA;;;%[1]s)", user))
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return err
	}
	sa := windows.SecurityAttributes{SecurityDescriptor: sd}
	sa.Length = uint32(unsafe.Sizeof(sa))
	if err := windows.CreateDirectory(name, &sa); err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		return &os.PathError{Op: "mkdir", Path: dir, Err: err}
	}
	return nil
}

// checkAccess rejects paths whose DACL grants access to anyone but the current
// user and SYSTEM. A directory must also block inherited access and pass its
// own permissions to new files.
func checkAccess(path string, dir bool) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if info.IsDir() != dir || !dir && !info.Mode().IsRegular() {
		return fmt.Errorf("%s has unexpected type %s", path, info.Mode())
	}
	user, err := currentUser()
	if err != nil {
		return err
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return fmt.Errorf("read permissions of %s: %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return fmt.Errorf("read owner of %s: %w", path, err)
	}
	// An owner can always change the DACL. Files made by an elevated process
	// belong to Administrators, who can take ownership anyway.
	if !owner.Equals(user) && !owner.IsWellKnown(windows.WinLocalSystemSid) && !owner.IsWellKnown(windows.WinBuiltinAdministratorsSid) {
		return fmt.Errorf("%s is owned by another user", path)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return fmt.Errorf("read permissions of %s: %w", path, err)
	}
	if dacl == nil {
		return fmt.Errorf("%s is accessible to every user", path)
	}
	userOK, systemOK := false, false
	for i := range uint32(dacl.AceCount) {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return fmt.Errorf("read permissions of %s: %w", path, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return fmt.Errorf("%s has an unexpected permission entry", path)
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		full := ace.Mask == fullAccess && (!dir || ace.Header.AceFlags == inheritToAll)
		switch {
		case sid.Equals(user):
			userOK = userOK || full
		case sid.IsWellKnown(windows.WinLocalSystemSid):
			systemOK = systemOK || full
		default:
			return fmt.Errorf("%s is accessible to other users", path)
		}
	}
	if !dir {
		return nil
	}
	control, _, err := sd.Control()
	if err != nil {
		return fmt.Errorf("read permissions of %s: %w", path, err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 || !userOK || !systemOK {
		return fmt.Errorf("%s does not restrict its files to the current user and SYSTEM", path)
	}
	return nil
}

func currentUser() (*windows.SID, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("find current user: %w", err)
	}
	return user.User.Sid, nil
}

func lockFile(f *os.File, exclusive bool) error {
	var flags uint32
	if exclusive {
		flags = windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, new(windows.Overlapped))
}

func unlockFile(f *os.File) {
	windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

func replaceFile(from, to string) error {
	fromName, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	toName, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(fromName, toName, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "replace", Old: from, New: to, Err: err}
	}
	return nil
}

// removeFile renames first because only a rename can be written through to disk.
// Without that a power loss could restore a revoked pin.
func removeFile(path string) error {
	tmp := path + ".tmp"
	if err := replaceFile(path, tmp); err != nil {
		return err
	}
	os.Remove(tmp) // The record is already gone. writeFile clears leftovers.
	return nil
}
