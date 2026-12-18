package agent

import (
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
)

// errNotOnWindows answers what only Unix hosts can do: run now, full
// tracking, crontab edits and the inbox of jobs running as other users.
var errNotOnWindows = errors.New("not supported on Windows")

// errLink is the error of an open that met a reparse point (a symbolic
// link, a junction...).
var errLink = errors.New("a reparse point")

// noUID is the Unix owner of every Windows file: nobody, so that no check
// meant for root's files ever passes.
const noUID = math.MaxUint32

// openNoFollow opens an existing file without following reparse points,
// and refuses one.
func openNoFollow(path string, flag int) (*os.File, error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	access := uint32(windows.GENERIC_READ)
	switch flag & (os.O_RDONLY | os.O_WRONLY | os.O_RDWR) {
	case os.O_WRONLY:
		access = windows.GENERIC_WRITE
	case os.O_RDWR:
		access = windows.GENERIC_READ | windows.GENERIC_WRITE
	}
	h, err := windows.CreateFile(name, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		_ = windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		_ = windows.CloseHandle(h)
		return nil, &os.PathError{Op: "open", Path: path, Err: errLink}
	}
	return os.NewFile(uintptr(h), path), nil
}

// fileStat is the part of a file's status the agent checks.
type fileStat struct {
	UID, GID uint32
	Nlink    uint64
	Ino      uint64
}

// statOf cannot tell the owner from a FileInfo on Windows: ok is false,
// and callers refuse the file or skip what depends on it.
func statOf(os.FileInfo) (fileStat, bool) { return fileStat{}, false }

// fileStatOf reads the link count, file index and owner of an open file.
// ok is false unless its owner is SYSTEM, Administrators or the agent's
// own account.
func fileStatOf(f *os.File, _ os.FileInfo) (fileStat, bool) {
	h := windows.Handle(f.Fd())
	var fi windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &fi); err != nil {
		return fileStat{}, false
	}
	if fi.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return fileStat{}, false
	}
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return fileStat{}, false
	}
	if checkOwner(ownerOf(sd), trustedSIDs(selfSID())) != nil {
		return fileStat{}, false
	}
	return fileStat{UID: noUID, GID: noUID, Nlink: uint64(fi.NumberOfLinks),
		Ino: uint64(fi.FileIndexHigh)<<32 | uint64(fi.FileIndexLow)}, true
}

// selfSID is the account the agent runs as (SYSTEM for the service).
func selfSID() string {
	u, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return ""
	}
	return u.User.Sid.String()
}

func ownerOf(sd *windows.SECURITY_DESCRIPTOR) string {
	o, _, err := sd.Owner()
	if err != nil || o == nil {
		return ""
	}
	return o.String()
}

// lockStateDir gives a new state directory a protected access list: full
// control for SYSTEM and Administrators, inherited by what it holds, and
// nothing from its parent.
func lockStateDir(dir string) error {
	var entries []windows.EXPLICIT_ACCESS
	for _, s := range []windows.WELL_KNOWN_SID_TYPE{windows.WinLocalSystemSid, windows.WinBuiltinAdministratorsSid} {
		sid, err := windows.CreateWellKnownSid(s)
		if err != nil {
			return err
		}
		entries = append(entries, windows.EXPLICIT_ACCESS{AccessPermissions: windows.GENERIC_ALL, AccessMode: windows.GRANT_ACCESS,
			Inheritance: windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{TrusteeForm: windows.TRUSTEE_IS_SID, TrusteeType: windows.TRUSTEE_IS_WELL_KNOWN_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid)}})
	}
	acl, err := windows.ACLFromEntries(entries, nil)
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(dir, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

// secureStateDir refuses a state directory others could change: each of
// its directories must be a real directory (no reparse point) owned by
// SYSTEM, Administrators or the agent's account, with an access list
// letting only them in, and the state directory's own list must not
// inherit from its parent.
func secureStateDir(dir, inbox string) error {
	trusted := trustedSIDs(selfSID())
	for _, p := range []string{dir, filepath.Join(dir, OutboxDir), filepath.Join(dir, "backups"), inbox} {
		si, err := securityOf(p)
		if err != nil {
			return err
		}
		if err := checkPrivate(si, trusted, p == dir); err != nil {
			return fmt.Errorf("%s is not private to SYSTEM and Administrators: %w", p, err)
		}
	}
	return nil
}

// checkConfigFile refuses a configuration file, or a folder holding it,
// that a non-admin owns or may change: the service runs as SYSTEM with
// what it says (the server it talks to, its key).
func checkConfigFile(path string) error {
	trusted := trustedSIDs(selfSID())
	for _, p := range []string{path, filepath.Dir(path)} {
		si, err := securityOf(p)
		if err != nil {
			return err
		}
		if err := checkPrivate(si, trusted, false); err != nil {
			return fmt.Errorf("%s is not private to SYSTEM and Administrators (reinstall with install-windows.ps1): %w", p, err)
		}
	}
	return nil
}

// securityOf reads the reparse attribute, owner and access list of a path,
// without following it.
func securityOf(p string) (securityInfo, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return securityInfo{}, err
	}
	if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
		return securityInfo{Reparse: true}, nil
	}
	sd, err := windows.GetNamedSecurityInfo(p, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return securityInfo{}, fmt.Errorf("%s: %w", p, err)
	}
	si := securityInfo{Owner: ownerOf(sd)}
	si.Present, si.Protected, si.ACEs, err = daclOf(sd)
	if err != nil {
		return securityInfo{}, fmt.Errorf("%s: %w", p, err)
	}
	return si, nil
}

// daclOf reads the access list of a security descriptor.
func daclOf(sd *windows.SECURITY_DESCRIPTOR) (present, protected bool, aces []aceInfo, err error) {
	control, _, err := sd.Control()
	if err != nil {
		return false, false, nil, err
	}
	protected = control&windows.SE_DACL_PROTECTED != 0
	dacl, _, err := sd.DACL()
	if errors.Is(err, windows.ERROR_OBJECT_NOT_FOUND) || (err == nil && dacl == nil) {
		return false, protected, nil, nil
	}
	if err != nil {
		return false, false, nil, err
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return false, false, nil, err
		}
		a := aceInfo{Type: ace.Header.AceType}
		if a.Type == aceAllowed || a.Type == aceDenied {
			a.SID = (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		}
		aces = append(aces, a)
	}
	return true, protected, aces, nil
}

// detach leaves cmd as it is.
func detach(*exec.Cmd) {}

// runAs is not supported: jobs are never started by the agent on Windows.
func runAs(*exec.Cmd, uint32, uint32, []uint32) error { return errNotOnWindows }
