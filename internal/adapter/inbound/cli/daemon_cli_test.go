package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/inbound/cli"
	"github.com/FlameMida/agent-hud/internal/adapter/inbound/daemon"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func TestCLIDaemonRejectsNonPositiveIdleTimeout(t *testing.T) {
	tmp := t.TempDir()
	sock := filepath.Join(tmp, "keep.sock")
	if err := os.WriteFile(sock, []byte("placeholder"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"HOME":            tmp,
		"XDG_CONFIG_HOME": filepath.Join(tmp, "cfg"),
		"XDG_CACHE_HOME":  filepath.Join(tmp, "cache"),
		"XDG_DATA_HOME":   filepath.Join(tmp, "data"),
	}

	for _, val := range []string{"0", "-5s"} {
		var out, errBuf bytes.Buffer
		code := cli.NewDefaultRunner(env).Run(
			context.Background(),
			[]string{"daemon", "--socket", sock, "--idle-timeout", val},
			nil,
			&out,
			&errBuf,
			env,
		)
		if code != 2 {
			t.Fatalf("daemon --idle-timeout %s exit code = %d, want 2 (stderr=%q)", val, code, errBuf.String())
		}
		if _, err := os.Stat(sock); err != nil {
			t.Fatalf("rejected daemon invocation removed socket placeholder: %v", err)
		}
	}
}

type spyBoundedLedger struct {
	mu       sync.Mutex
	timeouts []time.Duration
	release  chan struct{}
}

func (s *spyBoundedLedger) RecordAndSummarize(string, float64, time.Time) (float64, float64, error) {
	return 0, 0, nil
}
func (s *spyBoundedLedger) Flush(time.Time) error { return nil }
func (s *spyBoundedLedger) Summarize(time.Time) (float64, float64, int) {
	return 0, 0, 0
}
func (s *spyBoundedLedger) StartPeriodicFlushBounded(_ context.Context, _ time.Duration) func(timeout time.Duration) error {
	return func(timeout time.Duration) error {
		s.mu.Lock()
		s.timeouts = append(s.timeouts, timeout)
		s.mu.Unlock()
		if timeout <= 0 {
			select {
			case <-s.release:
				return nil
			default:
				return cache.ErrPeriodicFlushStopTimeout
			}
		}
		timer := time.NewTimer(timeout)
		defer timer.Stop()
		select {
		case <-s.release:
			return nil
		case <-timer.C:
			return cache.ErrPeriodicFlushStopTimeout
		}
	}
}

func TestDaemonCLIOuterDeferDoesNotDoubleBlockAfterBoundedServerStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("unix socket CLI test runs on POSIX")
	}

	// Case 1: Server runs teardown -> Server calls stop(budget), outer defer MUST call stop(0) without double-blocking!
	t.Run("normal_teardown_zero_outer_defer_wait", func(t *testing.T) {
		sockDir, err := os.MkdirTemp("/tmp", "ahcli-t04-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		cacheDir := filepath.Join(sockDir, "c", "agent-hud")
		_ = os.MkdirAll(cacheDir, 0o700)
		sock := filepath.Join(cacheDir, "d.sock")

		env := map[string]string{
			"HOME":           sockDir,
			"XDG_CACHE_HOME": filepath.Join(sockDir, "c"),
			"XDG_DATA_HOME":  filepath.Join(sockDir, "d"),
		}
		spy := &spyBoundedLedger{release: make(chan struct{})}
		defer close(spy.release)

		runner := cli.NewRunner(cli.Deps{Ledger: spy})
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var out, errBuf bytes.Buffer
		done := make(chan int, 1)
		go func() {
			done <- runner.Run(ctx, []string{"daemon", "--socket", sock, "--idle-timeout", "5s"}, nil, &out, &errBuf, env)
		}()

		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			if chk, _ := daemon.Probe(context.Background(), sock, 100*time.Millisecond); chk.Running {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}

		// Cancel daemon -> idle/signal totalBudget = 450ms -> periodicBudget = 150ms.
		// Outer defer MUST NOT add an extra 250ms wait!
		stopStart := time.Now()
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Fatalf("daemon exit=%d want 0 (stderr=%q)", code, errBuf.String())
			}
		case <-time.After(2 * time.Second):
			t.Fatal("daemon did not exit")
		}
		elapsed := time.Since(stopStart)

		spy.mu.Lock()
		gotTimeouts := append([]time.Duration(nil), spy.timeouts...)
		spy.mu.Unlock()

		if len(gotTimeouts) != 2 {
			t.Fatalf("expected 2 stop calls (server bounded + outer defer 0ms), got %v", gotTimeouts)
		}
		if gotTimeouts[0] <= 0 || gotTimeouts[0] > 250*time.Millisecond {
			t.Fatalf("server stop timeout = %v, want in (0, 250ms]", gotTimeouts[0])
		}
		if gotTimeouts[1] != 0 {
			t.Fatalf("outer defer timeout = %v, want 0 (non-blocking)", gotTimeouts[1])
		}
		if elapsed > 380*time.Millisecond {
			t.Fatalf("daemon teardown + outer defer took %v, indicates double blocking", elapsed)
		}
	})

	// Case 2: Early exit before Server teardown (L2 EX held) -> outer defer executes bounded 250ms wait.
	t.Run("early_exit_uses_bounded_250ms_defer", func(t *testing.T) {
		sockDir, err := os.MkdirTemp("/tmp", "ahcli-t04e-*")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
		cacheDir := filepath.Join(sockDir, "c", "agent-hud")
		_ = os.MkdirAll(cacheDir, 0o700)
		sock := filepath.Join(cacheDir, "d.sock")

		uEx, acq, err := paths.TryAcquireFileLock(paths.LifecycleCacheLockPath(cacheDir))
		if err != nil || !acq {
			t.Fatalf("acquire L2 EX: %v", err)
		}
		defer uEx()

		env := map[string]string{
			"HOME":           sockDir,
			"XDG_CACHE_HOME": filepath.Join(sockDir, "c"),
			"XDG_DATA_HOME":  filepath.Join(sockDir, "d"),
		}
		spy := &spyBoundedLedger{release: make(chan struct{})}
		defer close(spy.release)

		runner := cli.NewRunner(cli.Deps{Ledger: spy})
		var out, errBuf bytes.Buffer
		code := runner.Run(context.Background(), []string{"daemon", "--socket", sock, "--idle-timeout", "5s"}, nil, &out, &errBuf, env)
		if code != 1 {
			t.Fatalf("expected exit 1 under L2 EX, got %d", code)
		}
		spy.mu.Lock()
		gotTimeouts := append([]time.Duration(nil), spy.timeouts...)
		spy.mu.Unlock()
		if len(gotTimeouts) != 1 || gotTimeouts[0] != 250*time.Millisecond {
			t.Fatalf("early exit outer defer timeouts = %v, want [250ms]", gotTimeouts)
		}
	})
}
