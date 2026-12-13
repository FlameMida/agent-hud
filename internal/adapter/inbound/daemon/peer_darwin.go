//go:build darwin

package daemon

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"strings"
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
		pid, pErr := unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
		if pErr != nil {
			ctlErr = fmt.Errorf("LOCAL_PEERPID: %w", pErr)
			return
		}
		xu, uErr := unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
		if uErr != nil {
			ctlErr = fmt.Errorf("LOCAL_PEERCRED: %w", uErr)
			return
		}
		creds = peerCredentials{
			PID:     pid,
			SameUID: int(xu.Uid) == os.Getuid(),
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
	if execPath, argv, err := readDarwinProcArgs(pid); err == nil && len(argv) > 0 {
		return verifyDaemonExecutableAndArgs(execPath, argv, expectedSocketPath)
	}
	// Fallback to ps -p <pid> -o args= if sysctl is restricted.
	out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "args=").Output()
	if err != nil {
		return fmt.Errorf("inspect darwin peer process %d: %w", pid, err)
	}
	fields := strings.Fields(strings.TrimSpace(string(out)))
	if len(fields) == 0 {
		return fmt.Errorf("empty command line for pid %d", pid)
	}
	return verifyDaemonExecutableAndArgs(fields[0], fields, expectedSocketPath)
}

func readDarwinProcArgs(pid int) (execPath string, argv []string, err error) {
	raw, err := unix.SysctlRaw("kern.procargs2", pid)
	if err != nil || len(raw) < 4 {
		return "", nil, fmt.Errorf("sysctl kern.procargs2: %w", err)
	}
	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	if argc <= 0 || argc > 1024 {
		return "", nil, errors.New("invalid argc in kern.procargs2")
	}
	buf := raw[4:]
	// Format: exec_path\0 [padding \0...] argv[0]\0 argv[1]\0 ... argv[argc-1]\0
	nulIdx := bytes.IndexByte(buf, 0)
	if nulIdx <= 0 {
		return "", nil, errors.New("missing exec_path in kern.procargs2")
	}
	execPath = string(buf[:nulIdx])
	pos := nulIdx
	for pos < len(buf) && buf[pos] == 0 {
		pos++
	}
	argv = make([]string, 0, argc)
	for len(argv) < argc && pos < len(buf) {
		end := bytes.IndexByte(buf[pos:], 0)
		if end < 0 {
			argv = append(argv, string(buf[pos:]))
			break
		}
		argv = append(argv, string(buf[pos:pos+end]))
		pos += end + 1
	}
	return execPath, argv, nil
}

func terminateVerifiedProcess(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}
