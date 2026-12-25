//go:build windows

package paths

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
	"unsafe"

	"github.com/FlameMida/agent-hud/internal/port"
	"golang.org/x/sys/windows/registry"
)

func captureFrozenFileIdentity(path string) (*port.FrozenFileIdentity, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("file identity capture requires a regular non-symlink file")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var info syscall.ByHandleFileInformation
	if err := syscall.GetFileInformationByHandle(syscall.Handle(f.Fd()), &info); err != nil {
		return &port.FrozenFileIdentity{Captured: false}, nil
	}
	return &port.FrozenFileIdentity{
		Captured:        true,
		VolumeSerial:    info.VolumeSerialNumber,
		FileIndexHigh:   info.FileIndexHigh,
		FileIndexLow:    info.FileIndexLow,
		Size:            fi.Size(),
		ModTimeUnixNano: fi.ModTime().UnixNano(),
	}, nil
}

func isHardlinkUnsupportedErr(err error) bool {
	if err == nil || errors.Is(err, os.ErrExist) {
		return false
	}
	const (
		errInvalidFunction = syscall.Errno(1)
		errNotSameDevice   = syscall.Errno(17)
		errNotSupported    = syscall.Errno(50)
	)
	return errors.Is(err, errors.ErrUnsupported) ||
		errors.Is(err, errInvalidFunction) ||
		errors.Is(err, errNotSameDevice) ||
		errors.Is(err, errNotSupported)
}

const (
	hwndBroadcast    = 0xffff
	wmSettingChange  = 0x001A
	smtoAbortIfHung  = 0x0002
	broadcastPerCall = 1000 // ms
	broadcastBudget  = 2 * time.Second
)

var (
	user32DLL               = syscall.NewLazyDLL("user32.dll")
	procSendMessageTimeoutW = user32DLL.NewProc("SendMessageTimeoutW")
)

type realWinEnvPathStore struct{}

func defaultWinEnvPathStore() WinEnvPathStore {
	return &realWinEnvPathStore{}
}

func (s *realWinEnvPathStore) ReadUserPath() (string, uint32, bool, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, "Environment", registry.QUERY_VALUE)
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return "", 0, false, nil
		}
		return "", 0, false, err
	}
	defer func() { _ = k.Close() }()

	val, valType, err := k.GetStringValue("Path")
	if err != nil {
		if errors.Is(err, registry.ErrNotExist) {
			return "", 0, false, nil
		}
		return "", 0, false, err
	}
	return val, valType, true, nil
}

func (s *realWinEnvPathStore) WriteUserPath(value string, valueType uint32) error {
	k, _, err := registry.CreateKey(registry.CURRENT_USER, "Environment", registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return err
	}
	defer func() { _ = k.Close() }()

	if valueType == WinRegExpandSZ {
		return k.SetExpandStringValue("Path", value)
	}
	return k.SetStringValue("Path", value)
}

func (s *realWinEnvPathStore) BroadcastEnvChange(ctx context.Context) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	bctx, cancel := context.WithTimeout(ctx, broadcastBudget)
	defer cancel()

	ch := make(chan bool, 1)
	go func() {
		envPtr, err := syscall.UTF16PtrFromString("Environment")
		if err != nil {
			ch <- false
			return
		}
		var result uintptr
		r1, _, _ := procSendMessageTimeoutW.Call(
			uintptr(hwndBroadcast),
			uintptr(wmSettingChange),
			0,
			uintptr(unsafe.Pointer(envPtr)),
			uintptr(smtoAbortIfHung),
			uintptr(broadcastPerCall),
			uintptr(unsafe.Pointer(&result)),
		)
		ch <- r1 != 0
	}()

	select {
	case ok := <-ch:
		return ok, nil
	case <-bctx.Done():
		return false, nil
	}
}
