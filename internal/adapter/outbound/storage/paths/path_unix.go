//go:build !windows

package paths

func defaultWinEnvPathStore() WinEnvPathStore {
	return nil
}
