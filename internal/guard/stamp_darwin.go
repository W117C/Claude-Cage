//go:build darwin

package guard

import (
	"os"
	"syscall"
)

type platformStamp struct {
	dev       uint64
	ino       uint64
	nlink     uint64
	ctimeNano int64
}

func readPlatformStamp(fi os.FileInfo) (platformStamp, int64) {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && st != nil {
		ct := st.Ctimespec.Nano()
		return platformStamp{
			dev:       uint64(st.Dev),
			ino:       uint64(st.Ino),
			nlink:     uint64(st.Nlink),
			ctimeNano: ct,
		}, ct
	}
	return platformStamp{}, 0
}
