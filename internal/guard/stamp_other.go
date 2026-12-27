//go:build !darwin && !linux && !windows

package guard

import "os"

type platformStamp struct{}

func readPlatformStamp(os.FileInfo) (platformStamp, int64) {
	return platformStamp{}, 0
}
