//go:build windows

package guard

import (
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

func indexableVolume(f *os.File) bool {
	h := windows.Handle(f.Fd())
	// Volume GUID paths are local. Reject network shares and coarse file systems.
	const volumeNameGUID = 1
	var path [512]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &path[0], uint32(len(path)), volumeNameGUID)
	if err != nil || n >= uint32(len(path)) || !strings.HasPrefix(windows.UTF16ToString(path[:n]), `\\?\Volume{`) {
		return false
	}
	var fs [32]uint16
	return windows.GetVolumeInformationByHandle(h, nil, 0, nil, nil, nil, &fs[0], uint32(len(fs))) == nil &&
		windows.UTF16ToString(fs[:]) == "NTFS"
}

func readPlatformStamp(r *os.Root, rel string, fi os.FileInfo) platformStamp {
	f, err := r.Open(rel)
	if err != nil {
		return platformStamp{}
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.IsDir() || !os.SameFile(fi, info) {
		return platformStamp{}
	}
	h := windows.Handle(f.Fd())
	var id windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &id) != nil || id.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return platformStamp{}
	}
	// FILE_BASIC_INFO reports metadata changes separately from creation and write time.
	var basic struct {
		created, accessed, written, changed windows.Filetime
		attrs, padding                      uint32
	}
	if windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))) != nil {
		return platformStamp{}
	}
	return platformStamp{
		dev:       uint64(id.VolumeSerialNumber),
		ino:       uint64(id.FileIndexHigh)<<32 | uint64(id.FileIndexLow),
		nlink:     uint64(id.NumberOfLinks),
		ctimeNano: basic.changed.Nanoseconds(),
	}
}
