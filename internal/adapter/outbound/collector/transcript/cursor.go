package transcript

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	json "encoding/json/v2"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/hud"
)

const (
	prefixHashSize   = 4096
	maxInspectDetail = 32
)

// CursorState stores incremental scan state for a single transcript file.
type CursorState struct {
	Inode            uint64                  `json:"inode"`
	Offset           int64                   `json:"offset"`
	PrefixSHA256     string                  `json:"prefixSha256"`
	InputTokens      int64                   `json:"inputTokens"`
	OutputTokens     int64                   `json:"outputTokens"`
	CacheReadTokens  int64                   `json:"cacheReadTokens"`
	CacheWriteTokens int64                   `json:"cacheWriteTokens"`
	TurnDelta        int64                   `json:"turnDelta"`
	LastSpeedTokSec  float64                 `json:"lastSpeedTokSec"`
	FirstTimestamp   int64                   `json:"firstTimestamp"`
	LastTimestamp    int64                   `json:"lastTimestamp"`
	Compactions      int                     `json:"compactions"`
	MCPErrors        int                     `json:"mcpErrors"`
	ActiveTools      map[string]hud.ToolChip `json:"activeTools,omitempty"`
	CompletedTools   map[string]int          `json:"completedTools,omitempty"`
	CompletedTargets map[string]string       `json:"completedTargets,omitempty"`
	AgentRunning     int                     `json:"agentRunning"`
	AgentTotal       int                     `json:"agentTotal"`
	AgentRoles       []string                `json:"agentRoles,omitempty"`
	AgentItems       []hud.AgentItem         `json:"agentItems,omitempty"`
	AgentIDIndex     map[string]int          `json:"agentIdIndex,omitempty"`
	TodosDone        int                     `json:"todosDone"`
	TodosTotal       int                     `json:"todosTotal"`
	TodoItems        []hud.TaskItem          `json:"todoItems,omitempty"`
	LatestModel      string                  `json:"latestModel,omitempty"`
}

func newEmptyCursor(inode uint64, prefixSHA string) CursorState {
	return CursorState{
		Inode:            inode,
		PrefixSHA256:     prefixSHA,
		ActiveTools:      make(map[string]hud.ToolChip),
		CompletedTools:   make(map[string]int),
		CompletedTargets: make(map[string]string),
		AgentIDIndex:     make(map[string]int),
	}
}

func computePrefixSHA256(f *os.File, fileSize int64) (string, error) {
	n := int64(prefixHashSize)
	if fileSize < n {
		n = fileSize
	}
	if n <= 0 {
		sum := sha256.Sum256(nil)
		return hex.EncodeToString(sum[:]), nil
	}
	buf := make([]byte, n)
	readN, err := f.ReadAt(buf, 0)
	if err != nil && err != io.EOF {
		return "", err
	}
	sum := sha256.Sum256(buf[:readN])
	return hex.EncodeToString(sum[:]), nil
}

func canResumeCursor(cur CursorState, f *os.File, fileSize int64, inode uint64, prefixSHA string) bool {
	if cur.Offset <= 0 || cur.Offset > fileSize {
		return false
	}
	if inode != 0 && cur.Inode != 0 && cur.Inode != inode {
		return false
	}
	if cur.PrefixSHA256 == "" || cur.PrefixSHA256 != prefixSHA {
		return false
	}
	// Verify byte immediately before Offset is '\n' to confirm line alignment.
	var prev [1]byte
	if _, err := f.ReadAt(prev[:], cur.Offset-1); err != nil || prev[0] != '\n' {
		return false
	}
	return true
}

type rawTranscriptLine struct {
	Type       string         `json:"type"`
	Subtype    string         `json:"subtype"`
	Timestamp  jsontext.Value `json:"timestamp"`
	Model      string         `json:"model"`
	DurationMs float64        `json:"duration_ms"`
	ElapsedMs  float64        `json:"elapsed_ms"`
	Usage      *usageBlock    `json:"usage"`
	Message    *struct {
		Role    string         `json:"role"`
		Model   string         `json:"model"`
		Usage   *usageBlock    `json:"usage"`
		Content jsontext.Value `json:"content"`
	} `json:"message"`
}

type usageBlock struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

type contentBlock struct {
	Type      string         `json:"type"`
	ID        string         `json:"id"`
	Name      string         `json:"name"`
	ToolUseID string         `json:"tool_use_id"`
	IsError   bool           `json:"is_error"`
	Input     jsontext.Value `json:"input"`
}

func (cs *CursorState) applyLine(line []byte) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return
	}
	if cs.ActiveTools == nil {
		cs.ActiveTools = make(map[string]hud.ToolChip)
	}
	if cs.CompletedTools == nil {
		cs.CompletedTools = make(map[string]int)
	}
	if cs.CompletedTargets == nil {
		cs.CompletedTargets = make(map[string]string)
	}
	if cs.AgentIDIndex == nil {
		cs.AgentIDIndex = make(map[string]int)
	}

	var rec rawTranscriptLine
	if err := json.Unmarshal(trimmed, &rec); err != nil {
		return
	}

	// Track timestamps for duration and token throughput.
	if ts := parseTimestampSec(rec.Timestamp); ts > 0 {
		if cs.FirstTimestamp == 0 || ts < cs.FirstTimestamp {
			cs.FirstTimestamp = ts
		}
		if ts > cs.LastTimestamp {
			cs.LastTimestamp = ts
		}
	}

	// Compactions.
	if strings.EqualFold(rec.Type, "compact") || strings.EqualFold(rec.Subtype, "compact_boundary") {
		cs.Compactions++
	}

	// Model tracking.
	if rec.Model != "" {
		cs.LatestModel = rec.Model
	}
	if rec.Message != nil && rec.Message.Model != "" {
		cs.LatestModel = rec.Message.Model
	}

	// Token usage.
	u := rec.Usage
	if u == nil && rec.Message != nil {
		u = rec.Message.Usage
	}
	if u != nil {
		cs.InputTokens += u.InputTokens
		cs.OutputTokens += u.OutputTokens
		cs.CacheReadTokens += u.CacheReadInputTokens
		cs.CacheWriteTokens += u.CacheCreationInputTokens
		turnTot := u.InputTokens + u.OutputTokens
		if turnTot > 0 {
			cs.TurnDelta = turnTot
		}
		durMs := rec.DurationMs
		if durMs <= 0 {
			durMs = rec.ElapsedMs
		}
		if u.OutputTokens > 0 && durMs > 0 {
			cs.LastSpeedTokSec = float64(u.OutputTokens) / (durMs / 1000.0)
		}
	}

	// Tool uses, tool results, subagents, todos, and MCP errors inside message.content[].
	if rec.Message != nil && len(rec.Message.Content) > 0 && rec.Message.Content[0] == '[' {
		var blocks []contentBlock
		if err := json.Unmarshal(rec.Message.Content, &blocks); err == nil {
			for _, blk := range blocks {
				switch blk.Type {
				case "tool_use":
					id := blk.ID
					if id == "" {
						id = blk.Name
					}
					target := extractToolTarget(blk.Name, blk.Input)
					cs.ActiveTools[id] = hud.ToolChip{
						Name:    blk.Name,
						Target:  target,
						Running: true,
					}
					if strings.EqualFold(blk.Name, "Agent") || strings.EqualFold(blk.Name, "Task") || strings.EqualFold(blk.Name, "invoke_subagent") {
						cs.AgentTotal++
						cs.AgentRunning++
						role := extractField(blk.Input, "role", "subagent_type", "description")
						if role != "" {
							cs.AgentRoles = appendUniqueLimited(cs.AgentRoles, role, 3)
						}
						if len(cs.AgentItems) < maxInspectDetail {
							itemRole := role
							if itemRole == "" {
								itemRole = blk.Name
							}
							cs.AgentIDIndex[id] = len(cs.AgentItems)
							cs.AgentItems = append(cs.AgentItems, hud.AgentItem{
								Role:    itemRole,
								Running: true,
							})
						}
					}
					if strings.EqualFold(blk.Name, "TodoWrite") {
						done, total, items := extractTodoDetails(blk.Input)
						if total > 0 {
							cs.TodosDone = done
							cs.TodosTotal = total
							cs.TodoItems = items
						}
					}

				case "tool_result":
					if active, ok := cs.ActiveTools[blk.ToolUseID]; ok {
						delete(cs.ActiveTools, blk.ToolUseID)
						cs.CompletedTools[active.Name]++
						if active.Target != "" {
							cs.CompletedTargets[active.Name] = active.Target
						}
						if strings.HasPrefix(strings.ToLower(active.Name), "mcp__") && blk.IsError {
							cs.MCPErrors++
						}
						if strings.EqualFold(active.Name, "Agent") || strings.EqualFold(active.Name, "Task") || strings.EqualFold(active.Name, "invoke_subagent") {
							if cs.AgentRunning > 0 {
								cs.AgentRunning--
							}
							if idx, ok := cs.AgentIDIndex[blk.ToolUseID]; ok {
								if idx >= 0 && idx < len(cs.AgentItems) {
									cs.AgentItems[idx].Running = false
								}
								delete(cs.AgentIDIndex, blk.ToolUseID)
							}
						}
					} else if blk.IsError && strings.HasPrefix(strings.ToLower(blk.Name), "mcp__") {
						cs.MCPErrors++
					}
				}
			}
		}
	}
}

func (cs *CursorState) applyToState(state *hud.CanonicalState, transcriptPath string) {
	subIn, subOut, subAgents := summarizeAgySubagents(transcriptPath)
	totalIn := cs.InputTokens + subIn
	totalOut := cs.OutputTokens + subOut
	totalAll := totalIn + totalOut

	if totalAll > 0 || cs.CacheReadTokens > 0 || cs.LastSpeedTokSec > 0 {
		if state.Tokens == nil {
			state.Tokens = &hud.TokenStats{}
		}
		if totalAll >= state.Tokens.Total {
			state.Tokens.Input = totalIn
			state.Tokens.Output = totalOut
			state.Tokens.Total = totalAll
		}
		if cs.TurnDelta > 0 {
			state.Tokens.TurnDelta = cs.TurnDelta
		}
		if cs.LastSpeedTokSec > 0 {
			state.Tokens.SpeedTokSec = cs.LastSpeedTokSec
		}
		if cs.CacheReadTokens > 0 {
			state.Tokens.CacheRead = cs.CacheReadTokens
			state.Tokens.CacheWrite = cs.CacheWriteTokens
			denom := totalIn + cs.CacheReadTokens + cs.CacheWriteTokens
			if denom > 0 {
				pct := float64(cs.CacheReadTokens) * 100.0 / float64(denom)
				state.Tokens.CacheHot = true
				state.Tokens.CacheRatio = &hud.MetricRatio{
					Used:    cs.CacheReadTokens,
					Limit:   denom,
					UsedPct: pct,
					HasPct:  true,
				}
			}
		}
	}

	if state.DurationSec == 0 && cs.FirstTimestamp > 0 {
		endTS := cs.LastTimestamp
		if endTS <= cs.FirstTimestamp {
			endTS = time.Now().Unix()
		}
		if d := endTS - cs.FirstTimestamp; d > 0 {
			state.DurationSec = d
		}
	}

	// Build deterministic ToolChip list (active tools first, then top completed tools).
	var tools []hud.ToolChip
	if len(cs.ActiveTools) > 0 {
		ids := make([]string, 0, len(cs.ActiveTools))
		for id := range cs.ActiveTools {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		for _, id := range ids {
			tools = append(tools, cs.ActiveTools[id])
		}
	}
	if len(cs.CompletedTools) > 0 {
		names := make([]string, 0, len(cs.CompletedTools))
		for name := range cs.CompletedTools {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			tools = append(tools, hud.ToolChip{
				Name:    name,
				Target:  cs.CompletedTargets[name],
				Running: false,
				Count:   cs.CompletedTools[name],
			})
		}
	}
	if len(tools) > 0 {
		state.Tools = tools
	}

	if state.Agents == nil && (cs.AgentTotal > 0 || subAgents > 0) {
		tot := cs.AgentTotal
		if subAgents > tot {
			tot = subAgents
		}
		state.Agents = &hud.AgentCounts{
			Running: cs.AgentRunning,
			Total:   tot,
			Roles:   append([]string(nil), cs.AgentRoles...),
			Items:   append([]hud.AgentItem(nil), cs.AgentItems...),
		}
	}

	if state.Tasks == nil && cs.TodosTotal > 0 {
		state.Tasks = &hud.TaskCounts{
			Done:  cs.TodosDone,
			Total: cs.TodosTotal,
			Items: append([]hud.TaskItem(nil), cs.TodoItems...),
		}
	}

	if cs.MCPErrors > 0 {
		if state.MCP == nil {
			state.MCP = &hud.MCPInfo{}
		}
		state.MCP.ErrorCount += cs.MCPErrors
	}

	if cs.Compactions > 0 {
		if state.Session == nil {
			state.Session = &hud.SessionMeta{}
		}
		state.Session.Compactions = cs.Compactions
	}
}

func summarizeAgySubagents(transcriptPath string) (inTok, outTok int64, count int) {
	if transcriptPath == "" {
		return 0, 0, 0
	}
	subDir := filepath.Join(filepath.Dir(transcriptPath), ".system_generated", "subagents")
	entries, err := os.ReadDir(subDir)
	if err != nil {
		return 0, 0, 0
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		count++
		raw, rErr := os.ReadFile(filepath.Join(subDir, entry.Name()))
		if rErr != nil {
			continue
		}
		var sub struct {
			Usage *usageBlock `json:"usage"`
		}
		if json.Unmarshal(raw, &sub) == nil && sub.Usage != nil {
			inTok += sub.Usage.InputTokens
			outTok += sub.Usage.OutputTokens
		}
	}
	return inTok, outTok, count
}

func parseTimestampSec(raw jsontext.Value) int64 {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return 0
	}
	switch raw[0] {
	case '"':
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
				return ts.Unix()
			}
			if ts, err := time.Parse(time.RFC3339, s); err == nil {
				return ts.Unix()
			}
		}
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		var num int64
		if json.Unmarshal(raw, &num) == nil && num > 0 {
			if num > 1_000_000_000_000 {
				return num / 1000
			}
			return num
		}
	}
	return 0
}

func extractToolTarget(name string, input jsontext.Value) string {
	switch strings.ToLower(name) {
	case "bash", "run_command":
		return extractField(input, "command", "CommandLine", "cmd")
	case "read", "edit", "write", "read_file", "edit_file", "write_file":
		p := extractField(input, "file_path", "path", "Path")
		if p != "" {
			return filepath.Base(p)
		}
	default:
		return extractField(input, "command", "path", "pattern", "query")
	}
	return ""
}

func extractField(input jsontext.Value, keys ...string) string {
	input = bytes.TrimSpace(input)
	if len(input) == 0 || input[0] != '{' || len(keys) == 0 {
		return ""
	}
	dec := jsontext.NewDecoder(bytes.NewReader(input))
	tok, err := dec.ReadToken()
	if err != nil || tok.Kind() != '{' {
		return ""
	}
	bestRank := len(keys)
	bestVal := ""
	for dec.PeekKind() != '}' {
		kTok, err := dec.ReadToken()
		if err != nil || kTok.Kind() != '"' {
			return ""
		}
		keyName := kTok.String()
		rank := -1
		for i, want := range keys {
			if keyName == want {
				rank = i
				break
			}
		}
		if rank >= 0 && rank < bestRank && dec.PeekKind() == '"' {
			vTok, err := dec.ReadToken()
			if err != nil {
				return ""
			}
			if s := strings.TrimSpace(vTok.String()); s != "" {
				bestRank = rank
				bestVal = s
				if bestRank == 0 {
					return bestVal
				}
			}
			continue
		}
		if err := dec.SkipValue(); err != nil {
			return ""
		}
	}
	return bestVal
}

func extractTodoDetails(input jsontext.Value) (done, total int, items []hud.TaskItem) {
	var body struct {
		Todos []struct {
			Content string `json:"content"`
			Title   string `json:"title"`
			Text    string `json:"text"`
			Status  string `json:"status"`
		} `json:"todos"`
	}
	if err := json.Unmarshal(input, &body); err != nil {
		return 0, 0, nil
	}
	total = len(body.Todos)
	capLen := total
	if capLen > maxInspectDetail {
		capLen = maxInspectDetail
	}
	if capLen > 0 {
		items = make([]hud.TaskItem, 0, capLen)
	}
	for _, td := range body.Todos {
		isDone := strings.EqualFold(td.Status, "completed") || strings.EqualFold(td.Status, "done")
		if isDone {
			done++
		}
		if len(items) < maxInspectDetail {
			txt := strings.TrimSpace(td.Content)
			if txt == "" {
				txt = strings.TrimSpace(td.Title)
			}
			if txt == "" {
				txt = strings.TrimSpace(td.Text)
			}
			if txt != "" {
				items = append(items, hud.TaskItem{
					Text: txt,
					Done: isDone,
				})
			}
		}
	}
	return done, total, items
}

func appendUniqueLimited(list []string, val string, max int) []string {
	for _, existing := range list {
		if existing == val {
			return list
		}
	}
	if len(list) >= max {
		return list
	}
	return append(list, val)
}
