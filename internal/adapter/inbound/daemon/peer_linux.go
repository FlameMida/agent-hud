//go:build linux

package daemon

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/sys/unix"
)

func inspectPeerCredentials(conn net.Conn) (peerCredentials, error) {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return peerCredentials{}, errors.New("connection is not a Unix domain socket")
	}
	rawConn, err := uc.SyscallConn()
	if err != nil {
		return peerCredentials{}, err
	}
	var creds peerCredentials
	var ctlErr error
	err = rawConn.Control(func(fd uintptr) {
		ucred, uErr := unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
		if uErr != nil {
			ctlErr = fmt.Errorf("SO_PEERCRED: %w", uErr)
			return
		}
		creds = peerCredentials{
			PID:     int(ucred.Pid),
			SameUID: int(ucred.Uid) == os.Getuid(),
		}
	})
	if err != nil {
		return peerCredentials{}, err
	}
	if ctlErr != nil {
		return peerCredentials{}, ctlErr
	}
	return creds, nil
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

func verifyDaemonProcessRole(pid int, expectedSocketPath string) error {
	if pid <= 0 {
		return errors.New("invalid peer PID")
	}
	procDir := "/proc/" + strconv.Itoa(pid)
	exePath, err := os.Readlink(procDir + "/exe")
	if err != nil {
		return fmt.Errorf("read %s/exe: %w", procDir, err)
	}
	rawCmd, err := os.ReadFile(procDir + "/cmdline")
	if err != nil {
		return fmt.Errorf("read %s/cmdline: %w", procDir, err)
	}
	parts := bytes.Split(bytes.TrimRight(rawCmd, "\x00"), []byte{0})
	argv := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) > 0 {
			argv = append(argv, string(p))
		}
	}
	return verifyDaemonExecutableAndArgs(exePath, argv, expectedSocketPath)
}

func terminateVerifiedProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
