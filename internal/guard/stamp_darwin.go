//go:build darwin

package guard

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func indexableVolume(f *os.File) bool {
	var st unix.Statfs_t
	return unix.Fstatfs(int(f.Fd()), &st) == nil && st.Flags&unix.MNT_LOCAL != 0 &&
		unix.ByteSliceToString(st.Fstypename[:]) == "apfs"
}

func readPlatformStamp(_ *os.Root, _ string, fi os.FileInfo) platformStamp {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return platformStamp{uint64(st.Dev), st.Ino, uint64(st.Nlink), st.Ctimespec.Nano()}
	}
	return platformStamp{}
}
