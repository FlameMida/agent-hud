package agy

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/url"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
	"github.com/FlameMida/agent-hud/internal/port"
)

const defaultWidth = 120

// Normalizer adapts Antigravity CLI (agy) stdin JSON and width rules to CanonicalState.
type Normalizer struct{}

// NewNormalizer creates an Antigravity CLI host normalizer.
func NewNormalizer() *Normalizer {
	return &Normalizer{}
}

// ID returns the canonical host identifier.
func (n *Normalizer) ID() string {
	return "agy"
}

type widthProbe struct {
	TerminalWidth int `json:"terminal_width"`
}

// DetectWidth prefers terminal_width from Agy stdin JSON, falling back to COLUMNS or 120.
// Known positive widths are never artificially inflated to 20.
func (n *Normalizer) DetectWidth(rawStdin []byte, env map[string]string, horizPadding int) int {
	if len(rawStdin) > 0 {
		var probe widthProbe
		if err := json.Unmarshal(rawStdin, &probe); err == nil && probe.TerminalWidth > 0 {
			w := probe.TerminalWidth - 2*horizPadding
			if w <= 0 {
				return -1
			}
			return w
		}
	}
	if env != nil {
		if raw, ok := env["COLUMNS"]; ok && strings.TrimSpace(raw) != "" {
			if cols, err := strconv.Atoi(strings.TrimSpace(raw)); err == nil && cols > 0 {
				w := cols - 2*horizPadding
				if w <= 0 {
					return -1
				}
				return w
			}
		}
	}
	w := defaultWidth - 2*horizPadding
	if w <= 0 {
		return -1
	}
	return w
}

type payload struct {
	SessionID      string `json:"session_id"`
	ConversationID string `json:"conversation_id"`
	TranscriptPath string `json:"transcript_path"`
	CWD            string `json:"cwd"`
	TerminalWidth  int    `json:"terminal_width"`
	Status         string `json:"status"`
	AgentState     string `json:"agent_state"`
	CycleMode      string `json:"cycle_mode"`
	VimMode        string `json:"vim_mode"`
	Vim            *struct {
		Mode string `json:"mode"`
	} `json:"vim"`
	SandboxEnabled *bool `json:"sandbox_enabled"`
	Sandbox        *struct {
		Enabled *bool `json:"enabled"`
	} `json:"sandbox"`
	Version                 string `json:"version"`
	SessionTitle            string `json:"session_title"`
	ConversationTitle       string `json:"conversation_title"`
	Title                   string `json:"title"`
	Email                   string `json:"email"`
	PlanTier                string `json:"plan_tier"`
	GitBranch               string `json:"git_branch"`
	DurationSec             int64  `json:"duration_sec"`
	TaskCount               int    `json:"task_count"`
	ArtifactCount           int    `json:"artifact_count"`
	ToolConfirmationPending bool   `json:"tool_confirmation_pending"`
	PendingInputCount       int    `json:"pending_input_count"`
	AgentStatus             *struct {
		State                string `json:"state"`
		PendingConfirmations int    `json:"pending_confirmations"`
	} `json:"agent_status"`
	Model struct {
		ID            string `json:"id"`
		DisplayName   string `json:"display_name"`
		Name          string `json:"name"`
		Effort        string `json:"effort"`
		ThinkingLevel string `json:"thinking_level"`
		FastMode      bool   `json:"fast_mode"`
		RouteTag      string `json:"route_tag"`
	} `json:"model"`
	Workspace struct {
		CurrentDir string   `json:"current_dir"`
		ProjectDir string   `json:"project_dir"`
		Name       string   `json:"name"`
		AddedDirs  []string `json:"added_dirs"`
	} `json:"workspace"`
	Context *struct {
		UsedTokens          *int64   `json:"used_tokens"`
		MaxTokens           int64    `json:"max_tokens"`
		UsedPercentage      *float64 `json:"used_percentage"`
		RemainingPercentage *float64 `json:"remaining_percentage"`
	} `json:"context"`
	ContextWindow *struct {
		ContextWindowSize   int64    `json:"context_window_size"`
		UsedTokens          *int64   `json:"used_tokens"`
		TotalInputTokens    int64    `json:"total_input_tokens"`
		TotalOutputTokens   int64    `json:"total_output_tokens"`
		UsedPercentage      *float64 `json:"used_percentage"`
		RemainingPercentage *float64 `json:"remaining_percentage"`
		CurrentUsage        *struct {
			InputTokens              int64 `json:"input_tokens"`
			OutputTokens             int64 `json:"output_tokens"`
			CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
		} `json:"current_usage"`
	} `json:"context_window"`
	Quota json.RawMessage `json:"quota"`
	Cost  *struct {
		TotalUSD        *float64 `json:"total_usd"`
		TotalCostUSD    *float64 `json:"total_cost_usd"`
		SubagentUSD     *float64 `json:"subagent_usd"`
		Estimated       bool     `json:"estimated"`
		TotalDurationMs int64    `json:"total_duration_ms"`
	} `json:"cost"`
	Agents *struct {
		Running int      `json:"running"`
		Total   int      `json:"total"`
		Roles   []string `json:"roles"`
	} `json:"agents"`
	Subagents []struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		Status string `json:"status"`
	} `json:"subagents"`
	Tasks *struct {
		Done          int `json:"done"`
		Total         int `json:"total"`
		Background    int `json:"background"`
		ArtifactCount int `json:"artifact_count"`
	} `json:"tasks"`
	Git *struct {
		Branch string `json:"branch"`
	} `json:"git"`
}

type agyQuotaBucket struct {
	RemainingFraction *float64        `json:"remaining_fraction"`
	RemainingAmount   *float64        `json:"remaining_amount"`
	UsedPercentage    *float64        `json:"used_percentage"`
	ResetTime         json.RawMessage `json:"reset_time"`
	ResetInSec        int64           `json:"reset_in_sec"`
	ResetInSeconds    int64           `json:"reset_in_seconds"`
	LeftText          string          `json:"left_text"`
	Disabled          bool            `json:"disabled"`
}

// NormalizeDiskless parses Agy CLI stdin payload strictly in memory without disk IO.
func (n *Normalizer) NormalizeDiskless(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	return n.Normalize(rawStdin, env)
}

var _ port.DisklessNormalizer = (*Normalizer)(nil)

// Normalize parses Agy CLI stdin payload into CanonicalState, inverting remaining_fraction into used percentage,
// performing field-level context/context_window merge, hashing email internally, and running Stage 1 BillingMode adjudication.
func (n *Normalizer) Normalize(rawStdin []byte, env map[string]string) (hud.CanonicalState, error) {
	now := time.Now()
	state := hud.CanonicalState{
		HostID:      n.ID(),
		WidthBudget: n.DetectWidth(rawStdin, env, 0),
	}
	if env != nil {
		if gw := extractGatewayHost(env["AGY_BASE_URL"], env["ANTHROPIC_BASE_URL"], env["OPENAI_BASE_URL"], env["GEMINI_BASE_URL"], env["GOOGLE_GEMINI_BASE_URL"]); gw != "" {
			state.GatewayHost = gw
		}
	}
	if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		state.Workspace.CWD = env["PWD"]
		state.Workspace.ProjectName = baseName(env["PWD"])
	}
	if len(strings.TrimSpace(string(rawStdin))) == 0 {
		return state, nil
	}

	var p payload
	if err := json.Unmarshal(rawStdin, &p); err != nil {
		return state, err
	}

	// Workspace (preserve raw non-empty CWD including legal trailing spaces).
	cwd := ""
	if strings.TrimSpace(p.Workspace.CurrentDir) != "" {
		cwd = p.Workspace.CurrentDir
	} else if strings.TrimSpace(p.CWD) != "" {
		cwd = p.CWD
	} else if env != nil && strings.TrimSpace(env["PWD"]) != "" {
		cwd = env["PWD"]
	}
	projName := p.Workspace.Name
	if projName == "" {
		projName = baseName(cwd)
	}
	sessionID := p.SessionID
	if sessionID == "" {
		sessionID = p.ConversationID
	}
	state.Workspace = hud.WorkspaceInfo{
		CWD:            cwd,
		ProjectDir:     p.Workspace.ProjectDir,
		ProjectName:    projName,
		ExtraDirCount:  len(p.Workspace.AddedDirs),
		TranscriptPath: p.TranscriptPath,
		SessionID:      sessionID,
		ConversationID: strings.TrimSpace(p.ConversationID),
	}
	if env != nil {
		if ov := env["AGY_CLI_AUTO_COMPACT_OVERRIDE"]; ov != "" {
			state.HostContextHints = &hud.HostContextHints{
				AgyOverrideRaw: ov,
			}
		}
	}

	// Status & Vim
	agentState := strings.ToLower(strings.TrimSpace(p.Status))
	if agentState == "" {
		agentState = strings.ToLower(strings.TrimSpace(p.AgentState))
	}
	pending := 0
	if p.AgentStatus != nil {
		if p.AgentStatus.State != "" {
			agentState = strings.ToLower(strings.TrimSpace(p.AgentStatus.State))
		}
		pending = p.AgentStatus.PendingConfirmations
	}
	if p.PendingInputCount > 0 && pending == 0 {
		pending = p.PendingInputCount
	}
	if p.ToolConfirmationPending {
		agentState = "confirm"
	}
	vimRaw := p.VimMode
	if vimRaw == "" && p.Vim != nil {
		vimRaw = p.Vim.Mode
	}
	state.Status = hud.AgentStatus{
		State:        agentState,
		PendingCount: pending,
		CycleMode:    p.CycleMode,
		VimMode:      shortVimMode(vimRaw),
	}

	// Model
	displayName := p.Model.DisplayName
	if displayName == "" {
		displayName = p.Model.Name
	}
	if displayName == "" {
		displayName = p.Model.ID
	}
	effort := p.Model.Effort
	if effort == "" {
		effort = p.Model.ThinkingLevel
	}
	state.Model = hud.ModelInfo{
		ID:          p.Model.ID,
		DisplayName: displayName,
		Effort:      effort,
		Thinking:    p.Model.ThinkingLevel,
		FastMode:    p.Model.FastMode,
		RouteTag:    p.Model.RouteTag,
	}

	// Field-level merge across context and context_window (non-zero wins; used_percentage > remaining_percentage).
	const agyProvisionalWindowSize int64 = 512_000
	var used, limit int64
	var hasUsed bool
	var limitFromContextWindow bool
	var usedPct, hostUsedPct float64
	var hasPct, hasHostUsedPct bool
	pctSource := ""

	if p.Context != nil {
		if p.Context.UsedTokens != nil && *p.Context.UsedTokens >= 0 {
			used = *p.Context.UsedTokens
			hasUsed = true
		}
		if p.Context.MaxTokens > 0 {
			limit = p.Context.MaxTokens
		}
		if p.Context.UsedPercentage != nil {
			usedPct = clampPct(*p.Context.UsedPercentage)
			hostUsedPct = usedPct
			hasPct = true
			hasHostUsedPct = true
			pctSource = "host"
		}
	}
	if p.ContextWindow != nil {
		if !hasUsed {
			if p.ContextWindow.UsedTokens != nil && *p.ContextWindow.UsedTokens >= 0 {
				used = *p.ContextWindow.UsedTokens
				hasUsed = true
			} else if p.ContextWindow.CurrentUsage != nil {
				cu := p.ContextWindow.CurrentUsage
				used = max(int64(0), cu.InputTokens) +
					max(int64(0), cu.CacheCreationInputTokens) +
					max(int64(0), cu.CacheReadInputTokens)
				hasUsed = true
			}
		}
		if limit == 0 && p.ContextWindow.ContextWindowSize > 0 {
			limit = p.ContextWindow.ContextWindowSize
			limitFromContextWindow = true
		}
		if !hasPct && p.ContextWindow.UsedPercentage != nil {
			usedPct = clampPct(*p.ContextWindow.UsedPercentage)
			hostUsedPct = usedPct
			hasPct = true
			hasHostUsedPct = true
			pctSource = "host"
		}
	}
	if !hasPct && p.Context != nil && p.Context.RemainingPercentage != nil {
		usedPct = clampPct(100.0 - *p.Context.RemainingPercentage)
		hostUsedPct = usedPct
		hasPct = true
		hasHostUsedPct = true
		pctSource = "host"
	}
	if !hasPct && p.ContextWindow != nil && p.ContextWindow.RemainingPercentage != nil {
		usedPct = clampPct(100.0 - *p.ContextWindow.RemainingPercentage)
		hostUsedPct = usedPct
		hasPct = true
		hasHostUsedPct = true
		pctSource = "host"
	}
	if hasUsed && limit > 0 {
		usedPct = math.Round(clampPct(float64(used)*100/float64(limit))*10) / 10
		hasPct = true
		pctSource = "derived"
	} else if hasUsed && hasPct {
		pctSource = ""
	}
	usedUnknown := !hasUsed && (hasPct || limit > 0)
	limitSource := ""
	if limit > 0 {
		if limitFromContextWindow && limit == agyProvisionalWindowSize {
			limitSource = "provisional"
		} else {
			limitSource = "host"
		}
	}
	state.Context = hud.MetricRatio{
		Used:           used,
		Limit:          limit,
		HasLimit:       limit > 0,
		UsedPct:        usedPct,
		HasPct:         hasPct,
		UsedUnknown:    usedUnknown,
		Unit:           "tokens",
		LimitSource:    limitSource,
		PctSource:      pctSource,
		HostUsedPct:    hostUsedPct,
		HasHostUsedPct: hasHostUsedPct,
		HasHostUsed:    hasUsed,
	}

	// Tokens & Cache from context_window (coherent Layer 1 accounting).
	if p.ContextWindow != nil {
		cw := p.ContextWindow
		if cw.TotalInputTokens > 0 || cw.TotalOutputTokens > 0 || cw.CurrentUsage != nil {
			uncached := max(int64(0), cw.TotalInputTokens)
			out := max(int64(0), cw.TotalOutputTokens)
			var cr, cwTok int64
			if cw.CurrentUsage != nil {
				cu := cw.CurrentUsage
				if uncached == 0 && cu.InputTokens > 0 {
					uncached = cu.InputTokens
				}
				if out == 0 && cu.OutputTokens > 0 {
					out = cu.OutputTokens
				}
				cr = max(int64(0), cu.CacheReadInputTokens)
				cwTok = max(int64(0), cu.CacheCreationInputTokens)
			}
			inTotal := uncached + cr + cwTok
			reportedTot := max(int64(0), cw.TotalInputTokens) + max(int64(0), cw.TotalOutputTokens)
			total := max(reportedTot, inTotal+out)
			if total > 0 || cr > 0 || cwTok > 0 {
				ts := &hud.TokenStats{
					UncachedInput:    uncached,
					HasUncachedInput: true,
					Input:            inTotal,
					Output:           out,
					CacheRead:        cr,
					CacheWrite:       cwTok,
					Total:            total,
				}
				if cr > 0 && inTotal > 0 {
					pct := clampPct(float64(cr) * 100 / float64(inTotal))
					ts.CacheHot = true
					ts.CacheRatio = &hud.MetricRatio{
						Used:     cr,
						Limit:    inTotal,
						HasLimit: false,
						UsedPct:  pct,
						HasPct:   true,
					}
				}
				state.Tokens = ts
			}
		}
	}

	// Quotas: parse raw quota object to distinguish absent vs explicit empty {} vs all disabled.
	quotaExplicitEmpty := false
	quotaAllDisabled := false
	if rawQ := strings.TrimSpace(string(p.Quota)); rawQ != "" && rawQ != "null" {
		var qMap map[string]agyQuotaBucket
		if json.Unmarshal(p.Quota, &qMap) == nil {
			if len(qMap) == 0 {
				quotaExplicitEmpty = true
			} else {
				keys := make([]string, 0, len(qMap))
				for k := range qMap {
					keys = append(keys, k)
				}
				sort.Slice(keys, func(i, j int) bool {
					return quotaOrder(keys[i]) < quotaOrder(keys[j])
				})
				enabledCount := 0
				for _, k := range keys {
					b := qMap[k]
					if b.Disabled {
						continue
					}
					enabledCount++
					var pct float64
					var hasPct bool
					leftText := strings.TrimSpace(b.LeftText)
					if b.RemainingFraction != nil {
						pct = clampPct((1.0 - *b.RemainingFraction) * 100.0)
						hasPct = true
					} else if b.UsedPercentage != nil {
						pct = clampPct(*b.UsedPercentage)
						hasPct = true
					}
					if b.RemainingAmount != nil && leftText == "" {
						leftText = strconv.FormatFloat(*b.RemainingAmount, 'f', -1, 64)
					}
					if !hasPct && leftText == "" {
						continue
					}
					resetSec := b.ResetInSeconds
					if resetSec <= 0 {
						resetSec = b.ResetInSec
					}
					resetAtUnix := parseFlexibleUnix(b.ResetTime)
					resetSource := ""
					if resetAtUnix > 0 {
						resetSource = "absolute"
						if resetSec <= 0 {
							if diff := resetAtUnix - now.Unix(); diff > 0 {
								resetSec = diff
							}
						}
					} else if resetSec > 0 {
						// Timeless passive relative input: NEVER bake now.Unix()+resetSec into ResetAtUnix.
						resetSource = "relative"
					}
					id := normalizeQuotaID(k)
					state.Quotas = append(state.Quotas, hud.QuotaBucket{
						ID:    id,
						Label: id,
						Ratio: hud.MetricRatio{
							UsedPct:  pct,
							HasPct:   hasPct,
							LeftText: leftText,
						},
						ResetInSec:  resetSec,
						ResetAtUnix: resetAtUnix,
						ResetSource: resetSource,
					})
				}
				if enabledCount == 0 {
					quotaAllDisabled = true
				}
			}
		}
	}

	// Stage 1 BillingMode adjudication for Agy.
	strongAPI := isAgyAPISignal(p.Model.RouteTag) ||
		isAgyAPISignal(p.PlanTier) ||
		strings.Contains(strings.ToLower(p.Model.ID), "_byom") ||
		strings.Contains(strings.ToLower(p.Model.ID), "byom")
	weakAPI := quotaExplicitEmpty || quotaAllDisabled

	switch {
	case strongAPI:
		state.BillingMode = "api"
		state.Quotas = nil // Strong API signal immediately clears any stale native subscription buckets.
	case len(state.Quotas) > 0:
		state.BillingMode = "subscription"
	case weakAPI:
		state.BillingMode = "api"
		state.Quotas = nil
	case strings.TrimSpace(p.PlanTier) != "":
		state.BillingMode = "subscription"
	default:
		state.BillingMode = ""
	}

	// Cost & Duration
	if p.Cost != nil {
		var costPtr *float64
		if p.Cost.TotalUSD != nil {
			costPtr = p.Cost.TotalUSD
		} else if p.Cost.TotalCostUSD != nil {
			costPtr = p.Cost.TotalCostUSD
		} else if p.Cost.SubagentUSD != nil {
			costPtr = p.Cost.SubagentUSD
		}
		if costPtr != nil {
			state.Cost = &hud.CostInfo{
				SessionUSD: *costPtr,
				HasSession: true,
				Estimated:  p.Cost.Estimated,
			}
		}
		if p.Cost.TotalDurationMs > 0 {
			state.DurationSec = p.Cost.TotalDurationMs / 1000
		}
	}
	if state.DurationSec == 0 && p.DurationSec > 0 {
		state.DurationSec = p.DurationSec
	}

	// Agents / Subagents
	if p.Agents != nil {
		state.Agents = &hud.AgentCounts{
			Running: p.Agents.Running,
			Total:   p.Agents.Total,
			Roles:   append([]string(nil), p.Agents.Roles...),
		}
	}
	if len(p.Subagents) > 0 {
		if state.Agents == nil {
			state.Agents = &hud.AgentCounts{}
		}
		for _, sub := range p.Subagents {
			st := strings.ToLower(strings.TrimSpace(sub.Status))
			if st != "running" && st != "completed" {
				continue
			}
			role := strings.TrimSpace(sub.Role)
			if role == "" {
				role = strings.TrimSpace(sub.Name)
			}
			state.Agents.Total++
			isRunning := st == "running"
			if isRunning {
				state.Agents.Running++
				if role != "" {
					state.Agents.Roles = append(state.Agents.Roles, role)
				}
			}
			if role != "" {
				state.Agents.Items = append(state.Agents.Items, hud.AgentItem{
					Role:    role,
					Running: isRunning,
				})
			}
		}
		if state.Agents.Total == 0 && state.Agents.Running == 0 && len(state.Agents.Roles) == 0 {
			state.Agents = nil
		}
	}

	// Tasks: top-level task_count maps strictly to Tasks.Background (never Tasks.Total).
	if p.Tasks != nil {
		state.Tasks = &hud.TaskCounts{
			Done:          p.Tasks.Done,
			Total:         p.Tasks.Total,
			Background:    p.Tasks.Background,
			ArtifactCount: p.Tasks.ArtifactCount,
		}
	}
	if p.TaskCount > 0 || p.ArtifactCount > 0 {
		if state.Tasks == nil {
			state.Tasks = &hud.TaskCounts{}
		}
		if p.TaskCount > 0 && state.Tasks.Background == 0 {
			state.Tasks.Background = p.TaskCount
		}
		if p.ArtifactCount > 0 && state.Tasks.ArtifactCount == 0 {
			state.Tasks.ArtifactCount = p.ArtifactCount
		}
	}

	// Sandbox (flat sandbox_enabled or nested sandbox.enabled)
	var sbVal *bool
	if p.SandboxEnabled != nil {
		sbVal = p.SandboxEnabled
	} else if p.Sandbox != nil && p.Sandbox.Enabled != nil {
		sbVal = p.Sandbox.Enabled
	}
	if sbVal != nil {
		state.Env = &hud.EnvInfo{
			SandboxKnown: true,
			SandboxOn:    *sbVal,
		}
	}

	// Optional inline git branch
	branch := p.GitBranch
	if branch == "" && p.Git != nil {
		branch = p.Git.Branch
	}
	if branch != "" {
		state.Git = &hud.GitInfo{Branch: branch}
	}

	// Session metadata (including internal SHA-256 email hash even when email is the sole session field).
	title := p.SessionTitle
	if title == "" {
		title = p.ConversationTitle
	}
	if title == "" {
		title = p.Title
	}
	emailHash := hashEmailInternal(p.Email)
	if title != "" || p.Version != "" || p.PlanTier != "" || emailHash != "" {
		state.Session = &hud.SessionMeta{
			Title:            title,
			HostVersion:      p.Version,
			PlanTier:         p.PlanTier,
			AccountEmailHash: emailHash,
		}
	}

	return state, nil
}

func isAgyAPISignal(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	return s == "api" || s == "byom" || s == "byok" ||
		strings.Contains(s, "byom") || strings.Contains(s, "byok") ||
		strings.HasPrefix(s, "api-") || strings.HasSuffix(s, "-api") || strings.Contains(s, "_api")
}

func hashEmailInternal(raw string) string {
	norm := strings.ToLower(strings.TrimSpace(raw))
	if norm == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

func parseFlexibleUnix(raw json.RawMessage) int64 {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return 0
	}
	var num float64
	if json.Unmarshal(raw, &num) == nil && num > 0 {
		sec := int64(num)
		if sec > 1_000_000_000_000 {
			sec /= 1000
		}
		return sec
	}
	var str string
	if json.Unmarshal(raw, &str) == nil {
		str = strings.TrimSpace(str)
		if str == "" {
			return 0
		}
		if ts, err := time.ParseInLocation(time.RFC3339Nano, str, time.UTC); err == nil {
			return ts.Unix()
		}
		if ts, err := time.ParseInLocation(time.RFC3339, str, time.UTC); err == nil {
			return ts.Unix()
		}
		if v, err := strconv.ParseInt(str, 10, 64); err == nil && v > 0 {
			if v > 1_000_000_000_000 {
				v /= 1000
			}
			return v
		}
	}
	return 0
}

func clampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

func baseName(p string) string {
	if strings.TrimSpace(p) == "" {
		return ""
	}
	b := filepath.Base(p)
	if b == "." || b == "/" || b == `\` {
		return path.Base(strings.ReplaceAll(p, `\`, `/`))
	}
	return b
}

func shortVimMode(m string) string {
	switch strings.ToUpper(strings.TrimSpace(m)) {
	case "NORMAL", "N":
		return "N"
	case "INSERT", "I":
		return "I"
	case "VISUAL", "V":
		return "V"
	default:
		return strings.TrimSpace(m)
	}
}

func splitQuotaTokens(raw string) []string {
	return strings.FieldsFunc(strings.ToLower(strings.TrimSpace(raw)), func(r rune) bool {
		return r == '-' || r == '_' || r == '/' || r == ':' || r == '.' || r == ' ' || r == '\t'
	})
}

func hasToken(tokens []string, want string) bool {
	for _, tok := range tokens {
		if tok == want {
			return true
		}
	}
	return false
}

func hasAdjacentTokens(tokens []string, a, b string) bool {
	for i := 0; i+1 < len(tokens); i++ {
		if tokens[i] == a && tokens[i+1] == b {
			return true
		}
	}
	return false
}

func isStandard5hTokens(tokens []string) bool {
	return hasToken(tokens, "5h") || hasAdjacentTokens(tokens, "five", "hour")
}

func isStandard7dTokens(tokens []string) bool {
	return hasToken(tokens, "7d") || hasToken(tokens, "weekly") || hasToken(tokens, "week") || hasAdjacentTokens(tokens, "seven", "day")
}

func normalizeQuotaID(k string) string {
	trimmed := strings.TrimSpace(k)
	tokens := splitQuotaTokens(trimmed)
	isGemini := hasToken(tokens, "gemini")
	is3P := hasToken(tokens, "3p") || hasToken(tokens, "thirdparty") || hasAdjacentTokens(tokens, "third", "party")
	is5h := isStandard5hTokens(tokens)
	is7d := isStandard7dTokens(tokens)

	switch {
	case isGemini && is5h:
		return "gemini-5h"
	case isGemini && is7d:
		return "gemini-weekly"
	case is3P && is5h:
		return "3p-5h"
	case is3P && is7d:
		return "3p-weekly"
	case !isGemini && !is3P && is5h && (len(tokens) == 1 || (len(tokens) == 2 && hasAdjacentTokens(tokens, "five", "hour"))):
		return "5h"
	case !isGemini && !is3P && is7d && (len(tokens) == 1 || (len(tokens) == 2 && hasAdjacentTokens(tokens, "seven", "day"))):
		return "7d"
	default:
		return trimmed
	}
}

func quotaOrder(k string) string {
	id := normalizeQuotaID(k)
	switch id {
	case "gemini-5h":
		return "0_0_" + k
	case "gemini-weekly":
		return "0_1_" + k
	case "3p-5h":
		return "1_0_" + k
	case "3p-weekly":
		return "1_1_" + k
	case "5h":
		return "2_0_" + k
	case "7d":
		return "2_1_" + k
	default:
		tokens := splitQuotaTokens(id)
		if hasToken(tokens, "gemini") {
			return "0_2_" + k
		}
		if hasToken(tokens, "3p") || hasToken(tokens, "thirdparty") || hasAdjacentTokens(tokens, "third", "party") {
			return "1_2_" + k
		}
		return "3_" + k
	}
}

func extractGatewayHost(rawURLs ...string) string {
	for _, raw := range rawURLs {
		s := strings.TrimSpace(raw)
		if s == "" {
			continue
		}
		if !strings.Contains(s, "://") {
			s = "https://" + s
		}
		u, err := url.Parse(s)
		if err != nil {
			continue
		}
		host := strings.ToLower(strings.TrimSpace(u.Hostname()))
		if host != "" {
			return host
		}
	}
	return ""
}
