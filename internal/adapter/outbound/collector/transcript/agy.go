package transcript

import (
	json "encoding/json/v2"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
)

const agySubagentAliveTTL = 5 * time.Minute

type agySubagentCacheEntry struct {
	modNano        int64
	size           int64
	conversationID string
	role           string
	state          string
	inputTokens    int64
	outputTokens   int64
}

type agySubagentSummary struct {
	inTokens  int64
	outTokens int64
	running   int
	completed int
	roles     []string
	items     []hud.AgentItem
	chips     []hud.ToolChip
}

func isValidSingleSegmentID(id string) bool {
	s := strings.TrimSpace(id)
	if s == "" || s == "." || s == ".." {
		return false
	}
	if strings.ContainsAny(s, `/\*?:`) || strings.Contains(s, "..") {
		return false
	}
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			continue
		}
		return false
	}
	return true
}

func resolveAgyCLIConfigDir(env map[string]string) string {
	get := func(k string) string {
		if env != nil {
			return strings.TrimSpace(env[k])
		}
		return strings.TrimSpace(os.Getenv(k))
	}
	if d := get("ANTIGRAVITY_CLI_CONFIG_DIR"); d != "" {
		return filepath.Clean(d)
	}
	if d := get("AGY_CONFIG_DIR"); d != "" {
		return filepath.Clean(d)
	}
	home := paths.HomeDir(env)
	if home == "" {
		return ""
	}
	return filepath.Join(home, ".gemini", "antigravity-cli")
}

// resolveAgyTranscriptPath corrects missing "-cli" segments in Agy transcript paths
// (e.g. ~/.gemini/antigravity/brain/<id>/... -> ~/.gemini/antigravity-cli/brain/<id>/...)
// and supports safe sessionID fallback while strictly preventing directory traversal and symlink escapes.
func resolveAgyTranscriptPath(rawPath, sessionID string, env map[string]string) string {
	rawPath = strings.TrimSpace(rawPath)
	if rawPath != "" {
		if isRegularFileNoEscape(rawPath, "") {
			return rawPath
		}
		// Detect missing "-cli" segment (both POSIX and Windows separators).
		slashed := filepath.ToSlash(rawPath)
		lower := strings.ToLower(slashed)
		const marker = "/.gemini/antigravity/brain/"
		if idx := strings.Index(lower, marker); idx >= 0 {
			rest := slashed[idx+len(marker):]
			parts := strings.SplitN(rest, "/", 2)
			if len(parts) == 2 && isValidSingleSegmentID(parts[0]) && !strings.Contains(parts[1], "..") {
				cliDir := resolveAgyCLIConfigDir(env)
				if cliDir != "" {
					brainRoot := filepath.Join(cliDir, "brain")
					candidate := filepath.Join(brainRoot, parts[0], filepath.FromSlash(parts[1]))
					if isRegularFileNoEscape(candidate, brainRoot) {
						return candidate
					}
				}
			}
		}
	}

	// Fallback by sessionID strictly bounded inside <agyCLIDir>/brain/<sessionID>/...
	sid := strings.TrimSpace(sessionID)
	if !isValidSingleSegmentID(sid) {
		return ""
	}
	cliDir := resolveAgyCLIConfigDir(env)
	if cliDir == "" {
		return ""
	}
	brainRoot := filepath.Join(cliDir, "brain")
	candidate := filepath.Join(brainRoot, sid, ".system_generated", "logs", "transcript.jsonl")
	if isRegularFileNoEscape(candidate, brainRoot) {
		return candidate
	}
	return ""
}

func isRegularFileNoEscape(target, requiredRoot string) bool {
	cleanTarget := filepath.Clean(target)
	if requiredRoot != "" {
		cleanRoot := filepath.Clean(requiredRoot)
		rel, err := filepath.Rel(cleanRoot, cleanTarget)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return false
		}
	}
	fi, err := os.Lstat(cleanTarget)
	if err != nil || fi.IsDir() || fi.Mode()&os.ModeSymlink != 0 {
		return false
	}
	if requiredRoot != "" {
		realTarget, err1 := filepath.EvalSymlinks(cleanTarget)
		realRoot, err2 := filepath.EvalSymlinks(requiredRoot)
		if err1 != nil || err2 != nil {
			return false
		}
		rel, err := filepath.Rel(realRoot, realTarget)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return false
		}
	}
	return fi.Mode().IsRegular()
}

func agySubagentsDir(transcriptPath string) string {
	if transcriptPath == "" {
		return ""
	}
	dir := filepath.Dir(transcriptPath)
	// Real Agy layout: .../.system_generated/logs/transcript.jsonl -> sibling .../.system_generated/subagents
	if strings.EqualFold(filepath.Base(dir), "logs") {
		sibling := filepath.Join(filepath.Dir(dir), "subagents")
		if fi, err := os.Lstat(sibling); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
			return sibling
		}
	}
	// Fallback flat layout if tests place transcript directly inside brain/<id>/.
	nested := filepath.Join(dir, ".system_generated", "subagents")
	if fi, err := os.Lstat(nested); err == nil && fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
		return nested
	}
	return ""
}

func (c *Collector) scanAgySubagents(transcriptPath string, now time.Time) agySubagentSummary {
	var sum agySubagentSummary
	subDir := agySubagentsDir(transcriptPath)
	if subDir == "" {
		return sum
	}
	entries, err := os.ReadDir(subDir)
	if err != nil {
		return sum
	}
	names := make([]string, 0, len(entries))
	for _, ent := range entries {
		if !ent.IsDir() && strings.HasSuffix(ent.Name(), ".json") {
			names = append(names, ent.Name())
		}
	}
	sort.Strings(names)

	for _, name := range names {
		full := filepath.Join(subDir, name)
		fi, sErr := os.Lstat(full)
		if sErr != nil || fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			continue
		}
		modNano := fi.ModTime().UnixNano()
		size := fi.Size()

		c.shared.subMu.Lock()
		cached, hit := c.shared.subCache[full]
		c.shared.subMu.Unlock()

		if !hit || cached.modNano != modNano || cached.size != size {
			parsed := parseAgySubagentFile(full, modNano, size)
			c.shared.subParses.Add(1)
			c.shared.subMu.Lock()
			if c.shared.subCache == nil {
				c.shared.subCache = make(map[string]agySubagentCacheEntry)
			}
			if len(c.shared.subCache) >= 128 {
				clear(c.shared.subCache)
			}
			c.shared.subCache[full] = parsed
			c.shared.subMu.Unlock()
			cached = parsed
		}

		sum.inTokens += cached.inputTokens
		sum.outTokens += cached.outputTokens

		role := cached.role
		if role == "" {
			role = "subagent"
		}
		isAlive := strings.EqualFold(cached.state, "SUBAGENT_STATE_ALIVE") && now.Sub(fi.ModTime()) < agySubagentAliveTTL
		isKilled := strings.EqualFold(cached.state, "SUBAGENT_STATE_KILLED")
		if isAlive {
			sum.running++
			sum.roles = appendUniqueLimited(sum.roles, role, 3)
			sum.items = append(sum.items, hud.AgentItem{Role: role, Running: true})
		} else if isKilled || strings.EqualFold(cached.state, "SUBAGENT_STATE_ALIVE") {
			sum.completed++
			sum.items = append(sum.items, hud.AgentItem{Role: role, Running: false})
			chipID := cached.conversationID
			if chipID == "" {
				chipID = name
			}
			sum.chips = append(sum.chips, hud.ToolChip{
				ID:                "agy-sub-" + chipID,
				Name:              role,
				Running:           false,
				CompletedAtUnixMs: fi.ModTime().UnixMilli(),
				Category:          "agent",
			})
		}
	}
	return sum
}

func parseAgySubagentFile(path string, modNano, size int64) agySubagentCacheEntry {
	ent := agySubagentCacheEntry{
		modNano: modNano,
		size:    size,
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return ent
	}
	var doc struct {
		ConversationID     string `json:"conversationId"`
		State              string `json:"state"`
		SubagentDescriptor *struct {
			TypeName string `json:"typeName"`
			Role     string `json:"role"`
		} `json:"subagentDescriptor"`
		Usage *usageBlock `json:"usage"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ent
	}
	ent.conversationID = strings.TrimSpace(doc.ConversationID)
	ent.state = strings.TrimSpace(doc.State)
	if doc.SubagentDescriptor != nil {
		role := strings.TrimSpace(doc.SubagentDescriptor.Role)
		if role == "" {
			role = strings.TrimSpace(doc.SubagentDescriptor.TypeName)
		}
		ent.role = layout.RedactSensitive(role)
	}
	if doc.Usage != nil {
		ent.inputTokens = doc.Usage.InputTokens
		ent.outputTokens = doc.Usage.OutputTokens
	}
	return ent
}
