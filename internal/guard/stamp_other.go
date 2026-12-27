//go:build !darwin && !linux && !windows

package guard

import "os"

func indexableVolume(*os.File) bool { return false }

func readPlatformStamp(*os.Root, string, os.FileInfo) platformStamp {
	return platformStamp{}
}
