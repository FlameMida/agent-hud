//go:build windows

package daemon

import (
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modKernel32                 = windows.NewLazySystemDLL("kernel32.dll")
	procGetNamedPipeServerPID   = modKernel32.NewProc("GetNamedPipeServerProcessId")
)

func inspectPeerCredentials(conn net.Conn) (peerCredentials, error) {
	var handle windows.Handle
	if sc, ok := conn.(syscall.Conn); ok {
		rawConn, err := sc.SyscallConn()
		if err == nil {
			_ = rawConn.Control(func(fd uintptr) {
				handle = windows.Handle(fd)
			})
		}
	}
	if handle == 0 {
		if fder, ok := conn.(interface{ Fd() uintptr }); ok {
			handle = windows.Handle(fder.Fd())
		}
	}
	if handle == 0 {
		return peerCredentials{}, errPeerCredUnsupported
	}

	var serverPID uint32
	r1, _, callErr := procGetNamedPipeServerPID.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(&serverPID)),
	)
	if r1 == 0 {
		return peerCredentials{}, fmt.Errorf("GetNamedPipeServerProcessId: %w", callErr)
	}

	sameUser, err := windowsProcessOwnedByCurrentUser(serverPID)
	if err != nil {
		return peerCredentials{}, err
	}
	return peerCredentials{
		PID:     int(serverPID),
		SameUID: sameUser,
	}, nil
}

func windowsProcessOwnedByCurrentUser(pid uint32) (bool, error) {
	curTok := windows.GetCurrentProcessToken()
	curUser, err := curTok.GetTokenUser()
	if err != nil {
		return false, err
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false, err
	}
	defer func() { _ = windows.CloseHandle(hProc) }()

	var pTok windows.Token
	if err := windows.OpenProcessToken(hProc, windows.TOKEN_QUERY, &pTok); err != nil {
		return false, err
	}
	defer func() { _ = pTok.Close() }()

	pUser, err := pTok.GetTokenUser()
	if err != nil {
		return false, err
	}
	return strings.EqualFold(curUser.User.Sid.String(), pUser.User.Sid.String()), nil
}

func endpointOwnedByCurrentUser(pipePath string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(pipePath)), `\\.\pipe\agent-hud-`)
}

func verifyDaemonProcessRole(pid int, _ string) error {
	if pid <= 0 {
		return errors.New("invalid peer PID")
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(hProc) }()

	buf := make([]uint16, windows.MAX_PATH*4)
	size := uint32(len(buf))
	if err := windows.QueryFullProcessImageName(hProc, 0, &buf[0], &size); err != nil {
		return err
	}
	exePath := windows.UTF16ToString(buf[:size])
	if !isAgentHUDBinaryPath(exePath) {
		return fmt.Errorf("peer process image %q is not agent-hud", exePath)
	}
	// On Windows without a kernel argv syscall, fail closed for legacy v1 PID termination
	// so agent-hud.exe mcp/config processes are never misclassified as daemon.
	return errPeerCredUnsupported
}

func terminateVerifiedProcess(pid int) error {
	if pid <= 0 {
		return errors.New("invalid peer PID")
	}
	hProc, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(hProc) }()
	return windows.TerminateProcess(hProc, 0)
}
