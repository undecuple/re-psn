package games

import (
	"fmt"
	"io/fs"
	"unsafe"

	"golang.org/x/sys/windows"
)

// fileBasicInfo is FILE_BASIC_INFO, which golang.org/x/sys/windows does not define.
type fileBasicInfo struct {
	CreationTime, LastAccessTime, LastWriteTime, ChangeTime int64
	FileAttributes                                          uint32
	_                                                       uint32
}

// fileIdentity names the file itself: the volume serial number and file index (GetFileInformationByHandle) and the
// change time (GetFileInformationByHandleEx with FileBasicInfo), which any write moves and an ordinary call to set the
// modification time does not set back. The file is opened only to read its attributes.
func fileIdentity(path string, _ fs.FileInfo) (string, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", err
	}
	h, err := windows.CreateFile(p, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return "", err
	}
	defer windows.CloseHandle(h)
	var d windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &d); err != nil {
		return "", err
	}
	var b fileBasicInfo
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&b)), uint32(unsafe.Sizeof(b))); err != nil {
		return "", err
	}
	return fmt.Sprintf("vol %d idx %d.%d change %d", d.VolumeSerialNumber, d.FileIndexHigh, d.FileIndexLow, b.ChangeTime), nil
}

// fileOwner reports no owner: Windows programs are not checked by owner.
func fileOwner(fs.FileInfo) (int, bool) { return 0, false }
