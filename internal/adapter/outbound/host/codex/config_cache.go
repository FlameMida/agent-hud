package codex

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

type codexProfileConfig struct {
	modelContextWindow         int64
	modelAutoCompactTokenLimit int64
}

type codexConfigEntry struct {
	modNano        int64
	size           int64
	defaultProfile string
	top            codexProfileConfig
	profiles       map[string]codexProfileConfig
}

// ConfigCache caches parsed ${CODEX_HOME:-~/.codex}/config.toml context settings
// keyed by (path, mtime, size).
type ConfigCache struct {
	mu       sync.Mutex
	entries  map[string]codexConfigEntry
	readFile func(string) ([]byte, error)
}

// NewConfigCache constructs a thread-safe Codex config.toml cache.
func NewConfigCache(readFile func(string) ([]byte, error)) *ConfigCache {
	if readFile == nil {
		readFile = os.ReadFile
	}
	return &ConfigCache{
		entries:  make(map[string]codexConfigEntry),
		readFile: readFile,
	}
}

func resolveCodexConfigPath(env map[string]string) string {
	if env == nil {
		return ""
	}
	if dir := strings.TrimSpace(env["CODEX_HOME"]); dir != "" {
		return filepath.Join(filepath.Clean(dir), "config.toml")
	}
	if h := strings.TrimSpace(env["HOME"]); h != "" {
		return filepath.Join(filepath.Clean(h), ".codex", "config.toml")
	}
	if h := strings.TrimSpace(env["USERPROFILE"]); h != "" {
		return filepath.Join(filepath.Clean(h), ".codex", "config.toml")
	}
	return ""
}

// Lookup returns (modelContextWindow, modelAutoCompactTokenLimit) for profileName
// from ${CODEX_HOME:-~/.codex}/config.toml, applying [profiles.<profile>] over top-level defaults.
func (c *ConfigCache) Lookup(env map[string]string, profileName string) (modelWindow, autoCompactLimit int64) {
	if c == nil || env == nil {
		return 0, 0
	}
	cfgPath := resolveCodexConfigPath(env)
	if cfgPath == "" {
		return 0, 0
	}
	fi, err := os.Stat(cfgPath)
	if err != nil || fi.IsDir() {
		return 0, 0
	}

	c.mu.Lock()
	ent, hit := c.entries[cfgPath]
	c.mu.Unlock()

	if !hit || ent.modNano != fi.ModTime().UnixNano() || ent.size != fi.Size() {
		raw, rErr := c.readFile(cfgPath)
		var parsed codexConfigEntry
		if rErr == nil {
			parsed = parseCodexConfigTOML(raw)
		}
		parsed.modNano = fi.ModTime().UnixNano()
		parsed.size = fi.Size()
		c.mu.Lock()
		if len(c.entries) >= 16 {
			clear(c.entries)
		}
		c.entries[cfgPath] = parsed
		c.mu.Unlock()
		ent = parsed
	}

	modelWindow = ent.top.modelContextWindow
	autoCompactLimit = ent.top.modelAutoCompactTokenLimit

	activeProf := strings.TrimSpace(profileName)
	if activeProf == "" {
		activeProf = ent.defaultProfile
	}
	if activeProf != "" && len(ent.profiles) > 0 {
		if pCfg, ok := ent.profiles[activeProf]; ok {
			if pCfg.modelContextWindow > 0 {
				modelWindow = pCfg.modelContextWindow
			}
			if pCfg.modelAutoCompactTokenLimit > 0 {
				autoCompactLimit = pCfg.modelAutoCompactTokenLimit
			}
		}
	}
	return modelWindow, autoCompactLimit
}

func parseCodexConfigTOML(raw []byte) codexConfigEntry {
	out := codexConfigEntry{
		profiles: make(map[string]codexProfileConfig),
	}
	section := ""
	activeProfile := ""

	lines := strings.Split(string(raw), "\n")
	for _, rawLine := range lines {
		line := strings.TrimSpace(stripTOMLComment(rawLine))
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			hdr := strings.TrimSpace(line[1 : len(line)-1])
			// Ignore array-of-tables [[...]]
			if strings.HasPrefix(hdr, "[") && strings.HasSuffix(hdr, "]") {
				section = "__other__"
				activeProfile = ""
				continue
			}
			if prof, ok := parseCodexProfileHeader(hdr); ok {
				section = "profile"
				activeProfile = prof
			} else {
				section = "__other__"
				activeProfile = ""
			}
			continue
		}

		eq := strings.IndexByte(line, '=')
		if eq <= 0 {
			continue
		}
		key := strings.TrimSpace(line[:eq])
		val := strings.TrimSpace(line[eq+1:])
		if key == "" || val == "" {
			continue
		}

		switch section {
		case "":
			switch key {
			case "profile":
				if s, ok := parseTOMLString(val); ok {
					out.defaultProfile = s
				}
			case "model_context_window":
				if n, ok := parseTOMLPositiveInt(val); ok {
					out.top.modelContextWindow = n
				}
			case "model_auto_compact_token_limit":
				if n, ok := parseTOMLPositiveInt(val); ok {
					out.top.modelAutoCompactTokenLimit = n
				}
			}
		case "profile":
			if activeProfile == "" {
				continue
			}
			pCfg := out.profiles[activeProfile]
			switch key {
			case "model_context_window":
				if n, ok := parseTOMLPositiveInt(val); ok {
					pCfg.modelContextWindow = n
					out.profiles[activeProfile] = pCfg
				}
			case "model_auto_compact_token_limit":
				if n, ok := parseTOMLPositiveInt(val); ok {
					pCfg.modelAutoCompactTokenLimit = n
					out.profiles[activeProfile] = pCfg
				}
			}
		}
	}
	return out
}

func stripTOMLComment(line string) string {
	inDouble := false
	inSingle := false
	escaped := false
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if inDouble {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inDouble = false
			}
			continue
		}
		if inSingle {
			if ch == '\'' {
				inSingle = false
			}
			continue
		}
		switch ch {
		case '"':
			inDouble = true
		case '\'':
			inSingle = true
		case '#':
			return line[:i]
		}
	}
	return line
}

func parseCodexProfileHeader(hdr string) (string, bool) {
	if !strings.HasPrefix(hdr, "profiles.") {
		return "", false
	}
	rest := strings.TrimSpace(hdr[len("profiles."):])
	if rest == "" {
		return "", false
	}
	if s, ok := parseTOMLString(rest); ok {
		return s, s != ""
	}
	// Bare key must not contain nested table dots (e.g., profiles.work.sub).
	if strings.Contains(rest, ".") {
		return "", false
	}
	return rest, true
}

func parseTOMLString(val string) (string, bool) {
	if len(val) >= 2 && val[0] == '"' && val[len(val)-1] == '"' {
		u, err := strconv.Unquote(val)
		if err != nil {
			return "", false
		}
		return strings.TrimSpace(u), true
	}
	if len(val) >= 2 && val[0] == '\'' && val[len(val)-1] == '\'' {
		return strings.TrimSpace(val[1 : len(val)-1]), true
	}
	return "", false
}

func parseTOMLPositiveInt(val string) (int64, bool) {
	clean := strings.ReplaceAll(strings.TrimSpace(val), "_", "")
	if clean == "" || clean[0] == '-' || clean[0] == '+' {
		return 0, false
	}
	n, err := strconv.ParseInt(clean, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}
