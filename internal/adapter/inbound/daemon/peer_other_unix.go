//go:build unix && !darwin && !linux

package daemon

import (
	"net"
	"os"
	"syscall"
)

func inspectPeerCredentials(_ net.Conn) (peerCredentials, error) {
	return peerCredentials{}, errPeerCredUnsupported
}

func endpointOwnedByCurrentUser(socketPath string) bool {
	fi, err := os.Lstat(socketPath)
	if err != nil {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 || fi.Mode()&os.ModeSocket == 0 {
		return false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	return int(st.Uid) == os.Getuid()
}

func verifyDaemonProcessRole(_ int, _ string) error {
	return errPeerCredUnsupported
}

func terminateVerifiedProcess(_ int) error {
	return errPeerCredUnsupported
}
