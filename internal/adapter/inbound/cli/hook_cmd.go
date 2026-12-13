package cli

import (
	"context"
	"flag"
	"io"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/cache"
	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/app"
)

const (
	hookStdinTimeout = 100 * time.Millisecond
	hookMaxStdinSize = 256 * 1024 // 256 KiB strict reject limit
)

// runHook executes `agent-hud hook --host <claude|agy> --event <...>` under strict
// non-blocking guarantees: 100ms stdin budget, 256 KiB hard reject limit (never truncating),
// single-line compliant protojson on stdout, and exit code ALWAYS 0.
func runHook(ctx context.Context, args []string, stdin io.Reader, stdout io.Writer, env map[string]string) (exitCode int) {
	hostVal := ""
	eventVal := ""
	wrote := false

	defer func() {
		_ = recover()
		if !wrote && stdout != nil {
			_, _ = stdout.Write(app.HookResponseBytes(hostVal, eventVal))
		}
		exitCode = 0
	}()

	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	hostFlag := fs.String("host", "", "host identifier (claude|agy)")
	eventFlag := fs.String("event", "", "hook event slug")
	parseErr := fs.Parse(args)
	hostVal = *hostFlag
	eventVal = *eventFlag

	resp := app.HookResponseBytes(hostVal, eventVal)
	if parseErr != nil || (hostVal != "claude" && hostVal != "agy") || eventVal == "" {
		if stdout != nil {
			_, _ = stdout.Write(resp)
			wrote = true
		}
		return 0
	}

	hookCtx, cancel := context.WithTimeout(ctx, hookStdinTimeout)
	defer cancel()

	raw, oversized := readHookStdinStrict(hookCtx, stdin, hookStdinTimeout, hookMaxStdinSize)
	if oversized {
		if stdout != nil {
			_, _ = stdout.Write(resp)
			wrote = true
		}
		return 0
	}

	cacheDir := paths.CacheDir(env)
	store := cache.NewHookEventStore(cacheDir)
	svc := app.NewHookService(store, time.Now)
	out := svc.Handle(hookCtx, hostVal, eventVal, raw)
	if stdout != nil {
		_, _ = stdout.Write(out)
		wrote = true
	}
	return 0
}

// readHookStdinStrict reads stdin up to maxBytes within timeout. If the input exceeds maxBytes,
// it rejects the payload completely (oversized=true) rather than parsing truncated JSON.
func readHookStdinStrict(ctx context.Context, r io.Reader, timeout time.Duration, maxBytes int64) ([]byte, bool) {
	if r == nil {
		return nil, false
	}
	type res struct {
		data      []byte
		oversized bool
	}
	ch := make(chan res, 1)
	go func() {
		limited := io.LimitReader(r, maxBytes+1)
		data, _ := io.ReadAll(limited)
		if int64(len(data)) > maxBytes {
			ch <- res{oversized: true}
			return
		}
		ch <- res{data: data}
	}()

	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case out := <-ch:
		return out.data, out.oversized
	case <-timer.C:
		return nil, false
	case <-ctx.Done():
		return nil, false
	}
}
