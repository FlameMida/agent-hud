//go:build windows

package daemon

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func currentUserPipeSDDL() (string, error) {
	tok := windows.GetCurrentProcessToken()
	tu, err := tok.GetTokenUser()
	if err != nil {
		return "", fmt.Errorf("resolve current Windows user SID: %w", err)
	}
	sid := tu.User.Sid.String()
	// Protected DACL granting Generic All strictly to the current user SID and LocalSystem.
	return fmt.Sprintf("D:P(A;;GA;;;%s)(A;;GA;;;SY)", sid), nil
}

func listenLocal(pipePath string) (net.Listener, func() error, error) {
	sddl, err := currentUserPipeSDDL()
	if err != nil {
		return nil, nil, err
	}
	ln, err := winio.ListenPipe(pipePath, &winio.PipeConfig{
		SecurityDescriptor: sddl,
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	})
	if err != nil {
		return nil, nil, err
	}
	return ln, func() error { return nil }, nil
}

func isEndpointMissing(_ string, dialErr error) bool {
	return errors.Is(dialErr, windows.ERROR_FILE_NOT_FOUND) || errors.Is(dialErr, os.ErrNotExist)
}

func dialLocal(ctx context.Context, pipePath string, timeout time.Duration) (net.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return winio.DialPipeContext(dialCtx, pipePath)
}

func isStaleSocketPath(_ string, _ error) bool {
	return false
}

func removeStaleSocketPath(_ string) error {
	return nil
}
