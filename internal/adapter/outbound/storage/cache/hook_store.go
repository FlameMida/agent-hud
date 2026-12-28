package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/domain/layout"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	hookSidecarSchemaVersion   = 1
	hookSidecarSanitizationVer = 1
	hookLockStaleAge           = 2 * time.Second
	hookLockWaitBudget         = 50 * time.Millisecond
	hookSidecarFreshTTL        = 30 * time.Minute
	hookSidecarMaxFiles        = 50
	hookSidecarMaxAge          = 24 * time.Hour
	hookMaxActiveItems         = 32
	hookMaxCompletedEvents     = 256
	hookMaxTombstones          = 512
	hookMaxInvocations         = 128
	hookMaxMatchedOutOfOrder   = 64
	hookPermanentGapLookback   = 32
	hookTombstoneTTLMs         = int64(10 * time.Minute / time.Millisecond)
	hookPendingConfirmTTLMs    = int64(5 * time.Minute / time.Millisecond)
)

func effectiveHookLockWaitBudget() time.Duration {
	if runtime.GOOS == "windows" {
		// Windows timer granularity (~15.6ms) and NTFS atomic temp+rename overhead mean
		// 50ms allows only ~2-3 retry ticks and drops concurrent parallel hook updates.
		return 300 * time.Millisecond
	}
	return hookLockWaitBudget
}

// HookEventStore persists per-session lightweight hook sidecar files under <cacheDir>/hooks/
// with 0600 atomic writes, 50ms per-session locking, tombstone out-of-order protection,
// and bounded 50-file / 24h retention.
type HookEventStore struct {
	cacheDir string
	hooksDir string
	locks    [32]sync.Mutex
}

// NewHookEventStore creates a HookEventStore rooted at <cacheDir>/hooks.
func NewHookEventStore(cacheDir string) *HookEventStore {
	return &HookEventStore{
		cacheDir: cacheDir,
		hooksDir: filepath.Join(cacheDir, "hooks"),
	}
}

func (s *HookEventStore) sidecarPath(hostID, sessionID string) string {
	host := paths.SanitizeKeyToken(strings.ToLower(strings.TrimSpace(hostID)))
	sum := sha256.Sum256([]byte(strings.TrimSpace(sessionID)))
	prefix := hex.EncodeToString(sum[:])[:12]
	return filepath.Join(s.hooksDir, host+"-"+prefix+".json")
}

// Apply atomically folds one allowlisted, redacted HookEvent into the per-session sidecar file.
// If the per-session lock cannot be acquired within 50ms, Apply degrades gracefully without blocking.
func (s *HookEventStore) Apply(event port.HookEvent, now time.Time) error {
	if s == nil || strings.TrimSpace(s.hooksDir) == "" {
		return nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return l2Err
	}
	if !acquired {
		return nil
	}
	defer unlockL2()

	host := strings.ToLower(strings.TrimSpace(event.HostID))
	sid := strings.TrimSpace(event.SessionID)
	if host == "" || sid == "" {
		return nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	sidecar := s.sidecarPath(host, sid)
	mu := stripeMutex(&s.locks, sidecar)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(sidecar+".lock", hookLockStaleAge, effectiveHookLockWaitBudget())
	if err != nil {
		// Non-blocking contract: drop update on lock contention rather than stalling host.
		return nil
	}
	defer unlock()

	var st port.HookSessionState
	isNewFile := false
	raw, rErr := os.ReadFile(sidecar)
	if rErr != nil {
		if !errors.Is(rErr, os.ErrNotExist) {
			return rErr
		}
		isNewFile = true
		st = port.HookSessionState{
			SchemaVersion:        hookSidecarSchemaVersion,
			SanitizationVersion:  hookSidecarSanitizationVer,
			HostID:               host,
			SessionID:            sid,
			MatchedHighWatermark: -1,
			HasMatchedWatermark:  true,
		}
	} else {
		if json.Unmarshal(raw, &st) != nil || st.SchemaVersion != hookSidecarSchemaVersion {
			st = port.HookSessionState{
				SchemaVersion:        hookSidecarSchemaVersion,
				SanitizationVersion:  hookSidecarSanitizationVer,
				HostID:               host,
				SessionID:            sid,
				MatchedHighWatermark: -1,
				HasMatchedWatermark:  true,
			}
		} else {
			if !st.HasMatchedWatermark {
				st.MatchedHighWatermark = -1
				st.HasMatchedWatermark = true
			}
			sanitizeHookSessionState(&st)
		}
	}

	// Single external encoding boundary: events from HookService carry IdentifiersSanitized=true
	// (idempotent internal check); direct external callers undergo SanitizeExternalToolCallID.
	if event.IdentifiersSanitized {
		event.ToolID = layout.EnsureInternalToolCallIDSanitized(event.ToolID)
		event.AgentID = layout.EnsureInternalToolCallIDSanitized(event.AgentID)
	} else {
		event.ToolID = layout.SanitizeExternalToolCallID(event.ToolID)
		event.AgentID = layout.SanitizeExternalToolCallID(event.AgentID)
	}
	event.IdentifiersSanitized = true

	ts := event.TimestampUnixMs
	if ts <= 0 {
		ts = now.UnixMilli()
	}
	if st.Tombstones == nil {
		st.Tombstones = make(map[string]int64)
	}
	pruneTombstones(st.Tombstones, ts)
	st.UpdatedAtUnixMs = ts

	applyHookEventToState(&st, event, ts)

	encoded, err := json.Marshal(st)
	if err != nil {
		return err
	}
	if err := writeHookFileAtomic(sidecar, encoded); err != nil {
		return err
	}
	if isNewFile {
		s.pruneOldSidecars(now)
	}
	return nil
}

// LoadFresh reads the session's hook sidecar if it exists and is within the 30-minute freshness window.
func (s *HookEventStore) LoadFresh(hostID, sessionID string, now time.Time) (port.HookSessionState, bool) {
	if s == nil || strings.TrimSpace(s.hooksDir) == "" {
		return port.HookSessionState{}, false
	}
	host := strings.ToLower(strings.TrimSpace(hostID))
	sid := strings.TrimSpace(sessionID)
	if host == "" || sid == "" {
		return port.HookSessionState{}, false
	}
	if now.IsZero() {
		now = time.Now()
	}

	raw, err := os.ReadFile(s.sidecarPath(host, sid))
	if err != nil {
		return port.HookSessionState{}, false
	}
	var st port.HookSessionState
	if json.Unmarshal(raw, &st) != nil || st.SchemaVersion != hookSidecarSchemaVersion {
		return port.HookSessionState{}, false
	}
	nowMs := now.UnixMilli()
	if st.UpdatedAtUnixMs <= 0 || nowMs-st.UpdatedAtUnixMs > hookSidecarFreshTTL.Milliseconds() {
		return port.HookSessionState{}, false
	}
	// Auto-expire stale permission confirmation state after 5 minutes.
	if st.PendingConfirm && st.PendingConfirmAt > 0 && nowMs-st.PendingConfirmAt > hookPendingConfirmTTLMs {
		st.PendingConfirm = false
		st.PendingConfirmAt = 0
	}
	if !st.HasMatchedWatermark {
		st.MatchedHighWatermark = -1
		st.HasMatchedWatermark = true
	}
	sanitizeHookSessionState(&st)
	return st, true
}

// CommitMatchedInvocations atomically commits unambiguously matched Agy invocation speed observations
// under the per-session file lock. Inside the lock it strictly:
//  1. Initializes MatchedHighWatermark = -1 when unset (protecting legal invocationNum == 0),
//  2. Sorts and applies every valid unseen candidate > MatchedHighWatermark in ascending order,
//     advancing MatchedHighWatermark continuously as consecutive gaps close,
//  3. ONLY AFTER all batch candidates are processed, seals permanent missing gaps up to
//     latestObservedInvNum - 32, deletes keys <= MatchedHighWatermark, advances continuously again,
//     and enforces len(MatchedOutOfOrder) <= 64.
func (s *HookEventStore) CommitMatchedInvocations(
	hostID, sessionID string,
	candidates []port.InvocationMatchCandidate,
	latestObservedInvNum int,
	now time.Time,
) (port.HookSessionState, error) {
	if s == nil || strings.TrimSpace(s.hooksDir) == "" {
		return port.HookSessionState{}, nil
	}
	unlockL2, acquired, l2Err := tryAcquireCacheSharedLock(s.cacheDir)
	if l2Err != nil {
		return port.HookSessionState{}, l2Err
	}
	if !acquired {
		return port.HookSessionState{}, nil
	}
	defer unlockL2()

	host := strings.ToLower(strings.TrimSpace(hostID))
	sid := strings.TrimSpace(sessionID)
	if host == "" || sid == "" {
		return port.HookSessionState{}, nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	sidecar := s.sidecarPath(host, sid)
	mu := stripeMutex(&s.locks, sidecar)
	mu.Lock()
	defer mu.Unlock()
	unlock, err := paths.AcquireFileLock(sidecar+".lock", hookLockStaleAge, effectiveHookLockWaitBudget())
	if err != nil {
		// Non-blocking fallback: return current disk snapshot without stalling render.
		st, _ := s.LoadFresh(host, sid, now)
		return st, nil
	}
	defer unlock()

	var st port.HookSessionState
	isNewFile := false
	sanitizedChanged := false
	raw, rErr := os.ReadFile(sidecar)
	if rErr != nil {
		if !errors.Is(rErr, os.ErrNotExist) {
			return port.HookSessionState{}, rErr
		}
		isNewFile = true
		st = port.HookSessionState{
			SchemaVersion:        hookSidecarSchemaVersion,
			SanitizationVersion:  hookSidecarSanitizationVer,
			HostID:               host,
			SessionID:            sid,
			MatchedHighWatermark: -1,
			HasMatchedWatermark:  true,
		}
	} else {
		if json.Unmarshal(raw, &st) != nil || st.SchemaVersion != hookSidecarSchemaVersion {
			st = port.HookSessionState{
				SchemaVersion:        hookSidecarSchemaVersion,
				SanitizationVersion:  hookSidecarSanitizationVer,
				HostID:               host,
				SessionID:            sid,
				MatchedHighWatermark: -1,
				HasMatchedWatermark:  true,
			}
			sanitizedChanged = true
		} else {
			if !st.HasMatchedWatermark {
				st.MatchedHighWatermark = -1
				st.HasMatchedWatermark = true
			}
			sanitizedChanged = sanitizeHookSessionState(&st)
		}
	}

	outOfOrder := make(map[int]struct{}, len(st.MatchedOutOfOrder)+len(candidates))
	for _, n := range st.MatchedOutOfOrder {
		if n > st.MatchedHighWatermark {
			outOfOrder[n] = struct{}{}
		}
	}

	advanceContinuous := func() {
		for {
			next := st.MatchedHighWatermark + 1
			if _, ok := outOfOrder[next]; !ok {
				break
			}
			delete(outOfOrder, next)
			st.MatchedHighWatermark = next
		}
	}

	// Step 1 (strictly FIRST): sort batch candidates ascending and commit every valid unseen match.
	sorted := append([]port.InvocationMatchCandidate(nil), candidates...)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].InvocationNum < sorted[j].InvocationNum
	})

	maxSeenInBatch := latestObservedInvNum
	changed := isNewFile || sanitizedChanged
	for _, c := range sorted {
		if c.InvocationNum < 0 || c.OutputTokens <= 0 || c.EffectiveGenMs < 0 || c.EffectiveGenMs > hud.SpeedMaxResponseSpanMs {
			continue
		}
		if c.SpanMs > hud.SpeedMaxResponseSpanMs {
			continue
		}
		if c.InvocationNum > maxSeenInBatch {
			maxSeenInBatch = c.InvocationNum
		}
		if c.InvocationNum <= st.MatchedHighWatermark {
			continue
		}
		if _, dup := outOfOrder[c.InvocationNum]; dup {
			continue
		}
		denom := c.EffectiveGenMs
		if denom < hud.SpeedMinEffectiveDenomMs {
			denom = hud.SpeedMinEffectiveDenomMs
		}
		st.MatchedOutTokens += c.OutputTokens
		st.MatchedGenMs += denom
		st.MatchedCount++
		outOfOrder[c.InvocationNum] = struct{}{}
		advanceContinuous()
		changed = true
	}

	// Step 2 (strictly AFTER Step 1): seal permanent lost gaps using latestObservedInvNum - 32.
	if maxSeenInBatch >= hookPermanentGapLookback {
		sealTarget := maxSeenInBatch - hookPermanentGapLookback
		if sealTarget > st.MatchedHighWatermark {
			st.MatchedHighWatermark = sealTarget
			for n := range outOfOrder {
				if n <= st.MatchedHighWatermark {
					delete(outOfOrder, n)
				}
			}
			advanceContinuous()
			changed = true
		}
	}

	// Enforce strict <= 64 out-of-order cap by advancing watermark past oldest excess entries if needed.
	if len(outOfOrder) > hookMaxMatchedOutOfOrder {
		keys := make([]int, 0, len(outOfOrder))
		for n := range outOfOrder {
			keys = append(keys, n)
		}
		sort.Ints(keys)
		excess := len(keys) - hookMaxMatchedOutOfOrder
		if excess > 0 {
			newWM := keys[excess-1]
			if newWM > st.MatchedHighWatermark {
				st.MatchedHighWatermark = newWM
			}
			for n := range outOfOrder {
				if n <= st.MatchedHighWatermark {
					delete(outOfOrder, n)
				}
			}
			advanceContinuous()
			changed = true
		}
	}

	if len(outOfOrder) > 0 {
		keys := make([]int, 0, len(outOfOrder))
		for n := range outOfOrder {
			keys = append(keys, n)
		}
		sort.Ints(keys)
		st.MatchedOutOfOrder = keys
	} else {
		st.MatchedOutOfOrder = nil
	}

	if changed {
		ts := now.UnixMilli()
		if ts > st.UpdatedAtUnixMs {
			st.UpdatedAtUnixMs = ts
		}
		encoded, mErr := json.Marshal(st)
		if mErr != nil {
			return st, mErr
		}
		if wErr := writeHookFileAtomic(sidecar, encoded); wErr != nil {
			return st, wErr
		}
		if isNewFile {
			s.pruneOldSidecars(now)
		}
	}
	return st, nil
}

func sanitizeHookToolName(rawName string, isMCP bool, cat string) string {
	name := strings.TrimSpace(rawName)
	if name == "" {
		return ""
	}
	low := strings.ToLower(name)
	if isMCP || strings.EqualFold(cat, "mcp") || strings.HasPrefix(low, "mcp__") || strings.HasPrefix(low, "mcp:") {
		switch {
		case strings.HasPrefix(low, "mcp:"):
			srv := layout.RedactMCPServerName(name[4:])
			if srv != "" {
				return "mcp:" + srv
			}
			return "mcp"
		case strings.HasPrefix(low, "mcp__"):
			rest := name[5:]
			if idx := strings.Index(rest, "__"); idx > 0 {
				rest = rest[:idx]
			}
			srv := layout.RedactMCPServerName(rest)
			if srv != "" {
				return "mcp:" + srv
			}
			return "mcp"
		case strings.HasPrefix(low, "mcp_") && len(name) > 4:
			rest := name[4:]
			if idx := strings.IndexByte(rest, '_'); idx > 0 {
				rest = rest[:idx]
			}
			srv := layout.RedactMCPServerName(rest)
			if srv != "" {
				return "mcp:" + srv
			}
			return "mcp"
		}
	}
	return layout.RedactSensitive(name)
}

func sanitizeHookSessionState(st *port.HookSessionState) bool {
	if st == nil {
		return false
	}
	isLegacy := st.SanitizationVersion < hookSidecarSanitizationVer
	changed := isLegacy
	idFn := layout.EnsureInternalToolCallIDSanitized
	if isLegacy {
		idFn = layout.SanitizeExternalToolCallID
	}

	for i := range st.ActiveTools {
		t := &st.ActiveTools[i]
		newID := idFn(t.ID)
		newName := sanitizeHookToolName(t.Name, t.IsMCP, t.Category)
		newTarget := layout.RedactSensitive(t.Target)
		if newID != t.ID || newName != t.Name || newTarget != t.Target {
			t.ID = newID
			t.Name = newName
			t.Target = newTarget
			changed = true
		}
	}
	for i := range st.ActiveAgents {
		a := &st.ActiveAgents[i]
		newID := idFn(a.ID)
		newRole := layout.RedactSensitive(a.Role)
		if newID != a.ID || newRole != a.Role {
			a.ID = newID
			a.Role = newRole
			changed = true
		}
	}
	for i := range st.CompletedEvents {
		ev := &st.CompletedEvents[i]
		newID := idFn(ev.ID)
		newName := sanitizeHookToolName(ev.Name, ev.IsMCP, ev.Category)
		newTarget := layout.RedactSensitive(ev.Target)
		if newID != ev.ID || newName != ev.Name || newTarget != ev.Target {
			ev.ID = newID
			ev.Name = newName
			ev.Target = newTarget
			changed = true
		}
	}
	if len(st.Tombstones) > 0 {
		rebuilt := make(map[string]int64, len(st.Tombstones))
		tombChanged := false
		for k, ts := range st.Tombstones {
			nk := idFn(k)
			if nk != k {
				tombChanged = true
			}
			if nk == "" {
				tombChanged = true
				continue
			}
			if prev, exists := rebuilt[nk]; !exists || ts > prev {
				rebuilt[nk] = ts
			}
		}
		if tombChanged {
			st.Tombstones = rebuilt
			changed = true
		}
	}
	st.SanitizationVersion = hookSidecarSanitizationVer
	return changed
}

func applyHookEventToState(st *port.HookSessionState, ev port.HookEvent, ts int64) {
	cat := normalizeHookCategory(ev.Category, ev.IsMCP)
	safeTarget := layout.RedactSensitive(ev.Target)
	safeToolName := sanitizeHookToolName(ev.ToolName, ev.IsMCP, cat)
	safeAgentRole := layout.RedactSensitive(ev.AgentRole)

	switch ev.Event {
	case "pre-tool":
		st.PendingConfirm = false
		st.PendingConfirmAt = 0
		if strings.EqualFold(ev.HostID, "claude") && cat == "agent" {
			// Claude tracks subagents authoritatively via dedicated SubagentStart/SubagentStop hooks.
			return
		}
		if ev.ToolID != "" && st.Tombstones[ev.ToolID] > 0 {
			// Completed earlier (out-of-order delivery): never resurrect.
			return
		}
		chip := hud.ToolChip{
			ID:              ev.ToolID,
			Name:            safeToolName,
			Target:          safeTarget,
			Running:         true,
			StartedAtUnixMs: ts,
			IsMCP:           ev.IsMCP || cat == "mcp",
			Category:        cat,
		}
		// Deduplicate by ToolID if present.
		replaced := false
		if ev.ToolID != "" {
			for i := range st.ActiveTools {
				if st.ActiveTools[i].ID == ev.ToolID {
					st.ActiveTools[i] = chip
					replaced = true
					break
				}
			}
		}
		if !replaced {
			st.ActiveTools = append(st.ActiveTools, chip)
			if len(st.ActiveTools) > hookMaxActiveItems {
				st.ActiveTools = st.ActiveTools[len(st.ActiveTools)-hookMaxActiveItems:]
			}
		}

	case "post-tool", "post-tool-failure":
		st.PendingConfirm = false
		st.PendingConfirmAt = 0
		if strings.EqualFold(ev.HostID, "claude") && cat == "agent" {
			// Claude tracks subagents authoritatively via dedicated SubagentStart/SubagentStop hooks.
			return
		}
		hasErr := ev.HasError || ev.Event == "post-tool-failure"
		if ev.ToolID != "" && st.Tombstones[ev.ToolID] > 0 {
			// Already recorded completion for this ToolID.
			return
		}
		// Remove from ActiveTools and inherit startedAt/metadata if missing from post-tool payload.
		var startedAt int64
		name := safeToolName
		target := safeTarget
		isMCP := ev.IsMCP || cat == "mcp"
		if idx := findActiveToolIndex(st.ActiveTools, ev.ToolID, name); idx >= 0 {
			prev := st.ActiveTools[idx]
			startedAt = prev.StartedAtUnixMs
			if name == "" {
				name = prev.Name
			}
			if target == "" {
				target = prev.Target
			}
			if prev.IsMCP {
				isMCP = true
				cat = "mcp"
			} else if prev.Category != "" && ev.Category == "" {
				cat = prev.Category
			}
			st.ActiveTools = append(st.ActiveTools[:idx], st.ActiveTools[idx+1:]...)
		}

		if ev.ToolID != "" {
			st.Tombstones[ev.ToolID] = ts
		}
		rec := port.HookCompletedRecord{
			ID:              ev.ToolID,
			Name:            name,
			Target:          target,
			Category:        cat,
			IsMCP:           isMCP,
			HasError:        hasErr,
			StartedAtUnixMs: startedAt,
			CompletedAtMs:   ts,
		}
		st.CompletedEvents = appendCompletedBounded(st.CompletedEvents, rec)
		switch cat {
		case "mcp":
			st.MCPCompleted++
			if hasErr {
				st.MCPErrors++
			}
		case "agent":
			st.AgentsCompleted++
		default:
			st.ToolsCompleted++
		}

	case "permission":
		st.PendingConfirm = true
		st.PendingConfirmAt = ts

	case "subagent-start":
		if ev.AgentID != "" && st.Tombstones[ev.AgentID] > 0 {
			return
		}
		item := port.HookActiveAgent{
			ID:              ev.AgentID,
			Role:            safeAgentRole,
			StartedAtUnixMs: ts,
		}
		replaced := false
		if ev.AgentID != "" {
			for i := range st.ActiveAgents {
				if st.ActiveAgents[i].ID == ev.AgentID {
					st.ActiveAgents[i] = item
					replaced = true
					break
				}
			}
		}
		if !replaced {
			st.ActiveAgents = append(st.ActiveAgents, item)
			if len(st.ActiveAgents) > hookMaxActiveItems {
				st.ActiveAgents = st.ActiveAgents[len(st.ActiveAgents)-hookMaxActiveItems:]
			}
		}

	case "subagent-stop":
		if ev.AgentID != "" && st.Tombstones[ev.AgentID] > 0 {
			return
		}
		role := safeAgentRole
		var startedAt int64
		if idx := findActiveAgentIndex(st.ActiveAgents, ev.AgentID, role); idx >= 0 {
			prev := st.ActiveAgents[idx]
			startedAt = prev.StartedAtUnixMs
			if role == "" {
				role = prev.Role
			}
			st.ActiveAgents = append(st.ActiveAgents[:idx], st.ActiveAgents[idx+1:]...)
		}
		if ev.AgentID != "" {
			st.Tombstones[ev.AgentID] = ts
		}
		st.CompletedEvents = appendCompletedBounded(st.CompletedEvents, port.HookCompletedRecord{
			ID:              ev.AgentID,
			Name:            role,
			Category:        "agent",
			StartedAtUnixMs: startedAt,
			CompletedAtMs:   ts,
		})
		st.AgentsCompleted++

	case "user-prompt":
		st.PendingConfirm = false
		st.PendingConfirmAt = 0

	case "session-start":
		// Metadata/liveness update only; MUST NOT clear ActiveTools or ActiveAgents.

	case "pre-invocation":
		// Record Agy invocation start & initialNumSteps; MUST NOT clear ActiveTools or ActiveAgents.
		if ev.InvocationNum != nil && *ev.InvocationNum >= 0 {
			upsertHookInvocationWindow(st, *ev.InvocationNum, ev.InitialNumSteps, ts, 0, false)
		}

	case "post-invocation":
		// Record Agy invocation end & error status; MUST NOT clear ActiveTools or ActiveAgents.
		if ev.InvocationNum != nil && *ev.InvocationNum >= 0 {
			upsertHookInvocationWindow(st, *ev.InvocationNum, ev.InitialNumSteps, 0, ts, ev.HasError)
		}

	case "stop":
		st.PendingConfirm = false
		st.PendingConfirmAt = 0
		// Agy Stop respects fullyIdle: only clear when fullyIdle == true (protojson omits false -> nil).
		if strings.EqualFold(ev.HostID, "agy") && (ev.FullyIdle == nil || !*ev.FullyIdle) {
			return
		}
		for _, t := range st.ActiveTools {
			if t.ID != "" {
				st.Tombstones[t.ID] = ts
			}
		}
		for _, a := range st.ActiveAgents {
			if a.ID != "" {
				st.Tombstones[a.ID] = ts
			}
		}
		st.ActiveTools = nil
		st.ActiveAgents = nil
	}
}

func normalizeHookCategory(cat string, isMCP bool) string {
	switch strings.ToLower(strings.TrimSpace(cat)) {
	case "mcp":
		return "mcp"
	case "agent":
		return "agent"
	case "tool":
		return "tool"
	default:
		if isMCP {
			return "mcp"
		}
		return "tool"
	}
}

func findActiveToolIndex(list []hud.ToolChip, id, name string) int {
	if id != "" {
		for i := range list {
			if list[i].ID == id {
				return i
			}
		}
	}
	if name != "" {
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Name == name {
				return i
			}
		}
	}
	return -1
}

func findActiveAgentIndex(list []port.HookActiveAgent, id, role string) int {
	if id != "" {
		for i := range list {
			if list[i].ID == id {
				return i
			}
		}
	}
	if role != "" {
		for i := len(list) - 1; i >= 0; i-- {
			if list[i].Role == role {
				return i
			}
		}
	}
	return -1
}

func appendCompletedBounded(list []port.HookCompletedRecord, rec port.HookCompletedRecord) []port.HookCompletedRecord {
	list = append(list, rec)
	if len(list) > hookMaxCompletedEvents {
		list = list[len(list)-hookMaxCompletedEvents:]
	}
	return list
}

func pruneTombstones(m map[string]int64, nowMs int64) {
	for k, ts := range m {
		if nowMs-ts > hookTombstoneTTLMs {
			delete(m, k)
		}
	}
	if len(m) <= hookMaxTombstones {
		return
	}
	type pair struct {
		k  string
		ts int64
	}
	all := make([]pair, 0, len(m))
	for k, ts := range m {
		all = append(all, pair{k: k, ts: ts})
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ts < all[j].ts })
	drop := len(all) - hookMaxTombstones
	for i := 0; i < drop; i++ {
		delete(m, all[i].k)
	}
}

func (s *HookEventStore) pruneOldSidecars(now time.Time) {
	entries, err := os.ReadDir(s.hooksDir)
	if err != nil {
		return
	}
	type item struct {
		path    string
		modTime time.Time
	}
	var kept []item
	for _, ent := range entries {
		name := ent.Name()
		if ent.IsDir() || !strings.HasSuffix(name, ".json") {
			continue
		}
		p := filepath.Join(s.hooksDir, name)
		fi, sErr := os.Lstat(p)
		if sErr != nil || fi.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if now.Sub(fi.ModTime()) > hookSidecarMaxAge {
			_ = os.Remove(p)
			continue
		}
		kept = append(kept, item{path: p, modTime: fi.ModTime()})
	}
	if len(kept) <= hookSidecarMaxFiles {
		return
	}
	sort.Slice(kept, func(i, j int) bool { return kept[i].modTime.Before(kept[j].modTime) })
	for i := 0; i < len(kept)-hookSidecarMaxFiles; i++ {
		_ = os.Remove(kept[i].path)
	}
}

func writeHookFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func upsertHookInvocationWindow(st *port.HookSessionState, invNum int, initialSteps *int, startedAtMs, endedAtMs int64, hasErr bool) {
	idx := -1
	for i := range st.Invocations {
		if st.Invocations[i].InvocationNum == invNum {
			idx = i
			break
		}
	}
	if idx < 0 {
		win := port.HookInvocationWindow{
			InvocationNum: invNum,
			StartedAtMs:   startedAtMs,
			EndedAtMs:     endedAtMs,
			HasError:      hasErr,
		}
		if initialSteps != nil {
			win.InitialNumSteps = *initialSteps
		}
		st.Invocations = append(st.Invocations, win)
	} else {
		win := &st.Invocations[idx]
		if initialSteps != nil {
			win.InitialNumSteps = *initialSteps
		}
		if startedAtMs > 0 && (win.StartedAtMs == 0 || startedAtMs < win.StartedAtMs) {
			win.StartedAtMs = startedAtMs
		}
		if endedAtMs > 0 && endedAtMs > win.EndedAtMs {
			win.EndedAtMs = endedAtMs
		}
		if hasErr {
			win.HasError = true
		}
	}
	sort.Slice(st.Invocations, func(i, j int) bool {
		return st.Invocations[i].InvocationNum < st.Invocations[j].InvocationNum
	})
	if len(st.Invocations) > hookMaxInvocations {
		st.Invocations = append([]port.HookInvocationWindow(nil), st.Invocations[len(st.Invocations)-hookMaxInvocations:]...)
	}
}

var _ port.InvocationMatchHookStore = (*HookEventStore)(nil)
