//go:build windows

package guard

import (
	"os"
	"syscall"
)

type platformStamp struct {
	attrs     uint64
	ctimeNano int64
}

func readPlatformStamp(fi os.FileInfo) (platformStamp, int64) {
	if ad, ok := fi.Sys().(*syscall.Win32FileAttributeData); ok && ad != nil {
		ct := ad.CreationTime.Nanoseconds()
		return platformStamp{
			attrs:     uint64(ad.FileAttributes),
			ctimeNano: ct,
		}, ct
	}
	return platformStamp{}, 0
}
