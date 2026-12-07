//go:build windows

package transcript

import "os"

func fileInode(_ os.FileInfo) uint64 {
	return 0
}
