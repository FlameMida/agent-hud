package transcript

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
)

func resolveCodexSessionsDir(env map[string]string) string {
	var codexHome string
	if env != nil {
		codexHome = strings.TrimSpace(env["CODEX_HOME"])
	} else {
		codexHome = strings.TrimSpace(os.Getenv("CODEX_HOME"))
	}
	if codexHome == "" {
		home := paths.HomeDir(env)
		if home == "" {
			return ""
		}
		codexHome = filepath.Join(home, ".codex")
	}
	return filepath.Join(filepath.Clean(codexHome), "sessions")
}

// resolveCodexRolloutPath locates the persisted Codex rollout-*<threadID>*.jsonl file
// under ${CODEX_HOME:-~/.codex}/sessions. Strictly requires a non-empty valid single-segment
// threadID and NEVER wildcard-reads unrelated threads.
func (c *Collector) resolveCodexRolloutPath(threadID string) string {
	tid := strings.TrimSpace(threadID)
	if !isValidSingleSegmentID(tid) {
		return ""
	}

	sessionsDir := resolveCodexSessionsDir(c.env)
	if sessionsDir == "" {
		return ""
	}
	fi, err := os.Lstat(sessionsDir)
	if err != nil || !fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return ""
	}

	cacheKey := sessionsDir + "\x00" + tid
	c.shared.rolloutMu.Lock()
	cachedPath := c.shared.rolloutPaths[cacheKey]
	c.shared.rolloutMu.Unlock()
	if cachedPath != "" && isRegularFileNoEscape(cachedPath, sessionsDir) {
		return cachedPath
	}

	var bestPath string
	var bestMod time.Time
	rootDepth := strings.Count(filepath.Clean(sessionsDir), string(filepath.Separator))

	_ = filepath.WalkDir(sessionsDir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			depth := strings.Count(filepath.Clean(p), string(filepath.Separator)) - rootDepth
			if depth > 4 {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasPrefix(name, "rollout-") || !strings.HasSuffix(name, ".jsonl") {
			return nil
		}
		if !strings.Contains(name, tid) {
			return nil
		}
		if !isRegularFileNoEscape(p, sessionsDir) {
			return nil
		}
		if info, iErr := d.Info(); iErr == nil {
			if bestPath == "" || info.ModTime().After(bestMod) {
				bestPath = p
				bestMod = info.ModTime()
			}
		}
		return nil
	})

	if bestPath != "" {
		c.shared.rolloutMu.Lock()
		if c.shared.rolloutPaths == nil {
			c.shared.rolloutPaths = make(map[string]string)
		}
		if len(c.shared.rolloutPaths) >= 64 {
			clear(c.shared.rolloutPaths)
		}
		c.shared.rolloutPaths[cacheKey] = bestPath
		c.shared.rolloutMu.Unlock()
	}
	return bestPath
}
