//go:build linux

package guard

import (
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

func indexableVolume(f *os.File) bool {
	var st unix.Statfs_t
	if unix.Fstatfs(int(f.Fd()), &st) != nil {
		return false
	}
	switch uint32(st.Type) {
	case unix.EXT4_SUPER_MAGIC, unix.TMPFS_MAGIC, unix.XFS_SUPER_MAGIC, unix.BTRFS_SUPER_MAGIC, unix.OVERLAYFS_SUPER_MAGIC:
		return true
	}
	return false
}

func readPlatformStamp(_ *os.Root, _ string, fi os.FileInfo) platformStamp {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		return platformStamp{uint64(st.Dev), st.Ino, uint64(st.Nlink), st.Ctim.Nano()}
	}
	return platformStamp{}
}
