package settings

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/BurntSushi/toml"
	tomlv2 "github.com/pelletier/go-toml/v2"
)

// strictDecode parses with a strict TOML 1.0 parser (the one Codex itself uses
// is equally strict). BurntSushi/toml is deliberately lenient — it accepts
// multi-line inline tables, trailing commas and a [table] header for a table a
// dotted key already defined — so it cannot tell a legal document from one
// Codex would reject.
func strictDecode(src string) error {
	var doc map[string]any
	return tomlv2.Unmarshal([]byte(src), &doc)
}

// The Codex wire/unwire path rewrites the user's ~/.codex/config.toml with a
// hand-written, comment-preserving TOML editor. Its hardest invariant is that the
// result is still valid TOML and that nothing outside the few keys it owns changes.
// These fuzz targets use BurntSushi/toml as an independent oracle for both.

const fuzzBinPath = "/home/user/.local/share/agent-hud/bin/agent-hud"

// deepMap normalizes decoded TOML into plain map[string]any/[]any trees so that two
// documents can be compared with reflect.DeepEqual regardless of concrete slice types.
func deepMap(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			out[k] = deepMap(val)
		}
		return out
	case []map[string]any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = deepMap(val)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = deepMap(val)
		}
		return out
	case []string:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = val
		}
		return out
	case float64:
		if math.IsNaN(t) {
			return "NaN" // DeepEqual(NaN, NaN) is false; TOML `nan` must compare equal to itself
		}
		return t
	default:
		return v
	}
}

// deletePath removes a (possibly nested) key from a decoded document.
func deletePath(doc map[string]any, path ...string) {
	cur := doc
	for i, k := range path {
		if i == len(path)-1 {
			delete(cur, k)
			return
		}
		next, ok := cur[k].(map[string]any)
		if !ok {
			return
		}
		cur = next
	}
}

// ownedKeys are the keys applyCodexWireEdits / applyCodexUnwireEdits are allowed to
// create, change, or remove.
var ownedKeys = [][]string{
	{"features", codexFeatureFlag},
	{"tui", "status_line_provider"},
	{"mcp_servers", codexMCPServerName},
}

// withoutOwnedKeys removes every key the editors own, plus any tables that are left
// empty by that removal: wire legitimately has to introduce the [features] and [tui]
// tables (or [mcp_servers]) to hold its keys, so a table that becomes empty once our
// key is taken out is not an "unowned" change.
func withoutOwnedKeys(doc map[string]any) map[string]any {
	for _, p := range ownedKeys {
		deletePath(doc, p...)
	}
	pruneEmptyTables(doc)
	return doc
}

func pruneEmptyTables(m map[string]any) {
	for k, v := range m {
		if sub, ok := v.(map[string]any); ok {
			pruneEmptyTables(sub)
			if len(sub) == 0 {
				delete(m, k)
			}
		}
	}
}

// validSeedDecoded returns the decoded seed, or skips the fuzz input when it is
// not itself strict TOML 1.0 (the editor's contract only covers well-formed
// documents; lenient inputs are covered by explicit tests).
func validSeedDecoded(t *testing.T, src string) map[string]any {
	t.Helper()
	var doc map[string]any
	if _, err := toml.Decode(src, &doc); err != nil {
		t.Skipf("seed is not valid TOML: %v", err)
	}
	if err := strictDecode(src); err != nil {
		t.Skipf("seed is not strict TOML 1.0: %v", err)
	}
	return doc
}

// decodeOut fails the test if an editor OUTPUT is not strict TOML 1.0. `input`
// is only shown for context.
func decodeOut(t *testing.T, label, input, output string) map[string]any {
	t.Helper()
	var doc map[string]any
	if _, err := toml.Decode(output, &doc); err != nil {
		t.Fatalf("%s: output is not valid TOML: %v\n--- input ---\n%q\n--- output ---\n%q", label, err, input, output)
	}
	if err := strictDecode(output); err != nil {
		t.Fatalf("%s: output is not strict TOML 1.0 (Codex would reject it): %v\n--- input ---\n%q\n--- output ---\n%q", label, err, input, output)
	}
	return doc
}

// assertUnownedUntouched fails if any key outside ownedKeys differs between the
// decoded seed and the decoded editor output.
func assertUnownedUntouched(t *testing.T, label string, inDoc, outDoc map[string]any, input, output string) {
	t.Helper()
	inRest := deepMap(withoutOwnedKeys(inDoc)).(map[string]any)
	outRest := deepMap(withoutOwnedKeys(outDoc)).(map[string]any)
	if !reflect.DeepEqual(inRest, outRest) {
		t.Fatalf("%s: unowned keys changed\n--- before ---\n%#v\n--- after ---\n%#v\n--- input ---\n%q\n--- output ---\n%q",
			label, inRest, outRest, input, output)
	}
}

// assertCommentsKept fails when a comment present in the input is missing from
// the output. Only comments on lines the editors do not remove are checked:
// the editors may delete an owned table ([mcp_servers.agent-hud], comment
// included) or an owned assignment (its trailing comment goes with the line),
// but every other comment — standalone, trailing on an unowned line, or
// trailing on an owned line that was replaced rather than removed — must
// survive. '#' inside a string is not a comment, multi-line strings included.
// This oracle is independent of the editor's own scanner.
func assertCommentsKept(t *testing.T, label, input, output string) {
	t.Helper()
	have := map[string]bool{}
	sc := newCommentScanner()
	for _, line := range strings.Split(output, "\n") {
		_, c := sc.next(line)
		if c = strings.TrimSpace(c); c != "" {
			have[c] = true
		}
	}
	assigned := assignedPaths(output)
	sc = newCommentScanner()
	for _, line := range strings.Split(input, "\n") {
		code, comment := sc.next(line)
		comment = strings.TrimSpace(comment)
		if comment == "" {
			continue
		}
		trimmed := strings.TrimSpace(code)
		path := sc.pathOf(code)
		if path != "" && ownedDottedPath(path) {
			// A line (header or assignment) addressing an owned key. Its comment
			// may go only if the line itself went: an owned table header, or an
			// owned assignment that is no longer assigned in the same place.
			if strings.HasPrefix(trimmed, "[") || !assigned[assignmentKey(sc.section, trimmed)] {
				continue
			}
			if trimmed == "" {
				continue // closing line of a multi-line value: the editors replace the whole value
			}
		} else if trimmed == "" && ownedDottedPath(sc.section) && !sectionStillPresent(output, sc.section) {
			// A standalone comment inside an owned table that the editors removed
			// whole ([mcp_servers.agent-hud] with its comments) may go with it.
			continue
		}
		if !have[comment] {
			t.Fatalf("%s: comment %q was dropped\n--- input ---\n%q\n--- output ---\n%q", label, comment, input, output)
		}
	}
}

// sectionStillPresent reports whether src still has a header for section.
func sectionStillPresent(src, section string) bool {
	sc := newCommentScanner()
	for _, line := range strings.Split(src, "\n") {
		code, _ := sc.next(line)
		if trimmed := strings.TrimSpace(code); strings.HasPrefix(trimmed, "[") && headerPath(trimmed) == section {
			return true
		}
	}
	return false
}

// assignmentKey identifies an assignment by its section and key spelling,
// so that the same path written under a different header counts as moved.
func assignmentKey(section, code string) string {
	key := code
	if i := strings.IndexAny(key, "= \t"); i >= 0 {
		key = key[:i]
	}
	return section + "\x00" + joinDotted("", key)
}

// linePath returns the full dotted path a non-empty code line addresses:
// the header's path for `[a.b]`, or section.key for an assignment. "" when
// the line is neither (e.g. a continuation of a multi-line value).
func linePath(section, code string) string {
	if strings.HasPrefix(code, "[") {
		return headerPath(code)
	}
	key := code
	if i := strings.IndexAny(key, "= \t"); i >= 0 {
		key = key[:i]
	}
	if strings.TrimSpace(key) == "" {
		return ""
	}
	return joinDotted(section, key)
}

// assignedPaths returns the full dotted path of every assignment in src,
// resolving each against its [section]. Quoted segments are unquoted. An
// assignment that moved to another section is a different entry: the editors
// remove the old line (comment included) and write a new one elsewhere.
func assignedPaths(src string) map[string]bool {
	out := map[string]bool{}
	sc := newCommentScanner()
	for _, line := range strings.Split(src, "\n") {
		code, _ := sc.next(line)
		trimmed := strings.TrimSpace(code)
		if trimmed == "" || strings.HasPrefix(trimmed, "[") {
			continue
		}
		key := trimmed
		if i := strings.IndexAny(key, "= \t"); i >= 0 {
			key = key[:i]
		}
		out[sc.section+"\x00"+joinDotted("", key)] = true
	}
	return out
}

// commentScanner walks a document line by line, tracking the open multi-line
// string (if any) and the current [section]. next returns the line's code
// (strings kept, comment cut) and its comment ("" when none, leading
// whitespace included). Inside a multi-line string both are "" — the line
// has no code and no comment of its own.
type commentScanner struct {
	inML    byte   // opening quote of the open multi-line string, or 0
	mlPath  string // full path of the assignment the open string / brackets belong to
	depth   int    // open '[' / '{' of a multi-line array or inline table
	section string
}

func newCommentScanner() *commentScanner { return &commentScanner{} }

// next returns the line's code and comment. A line inside a multi-line string
// or a multi-line array/inline table has no code of its own; a comment after
// the closing delimiter belongs to the assignment that opened it, which the
// caller sees through pathOf.
func (sc *commentScanner) next(line string) (code, comment string) {
	if sc.inML != 0 {
		if i := skipToMLClose(line, sc.inML); i >= 0 {
			rest := line[i:]
			sc.inML = 0
			opener := sc.mlPath
			_, c := sc.next(rest)
			// A comment after the closing delimiter belongs to the assignment
			// that opened the string, not to whatever the tail parses as.
			sc.mlPath = opener
			return "", c
		}
		return "", ""
	}
	code, comment, open, depth := stripStringsAndComment(line)
	sc.inML = open
	trimmed := strings.TrimSpace(code)
	if sc.depth > 0 {
		// Continuation of a multi-line array/inline table: not a line of its
		// own. The opener's path stays so a comment on the closing line is
		// attributed to it; the next ordinary line resets it below. stripStringsAndComment
		// only reports a '#' as a comment once the brackets have closed.
		sc.depth = depth
		return "", comment
	}
	if open != 0 || depth > 0 {
		sc.mlPath = linePath(sc.section, trimmed)
	} else {
		sc.mlPath = ""
	}
	sc.depth = depth
	if strings.HasPrefix(trimmed, "[") {
		sc.section = headerPath(trimmed)
	}
	return code, comment
}

// pathOf returns the full path the most recent line belongs to: its own when
// it is a header or assignment, the opening assignment's when it closed a
// multi-line string.
func (sc *commentScanner) pathOf(code string) string {
	if p := linePath(sc.section, strings.TrimSpace(code)); p != "" {
		return p
	}
	return sc.mlPath
}

// skipToMLClose returns the index just past the closing delimiter of an open
// multi-line string in line, or -1 when it does not close on this line.
func skipToMLClose(line string, q byte) int {
	delim := strings.Repeat(string(q), 3)
	if q == '"' {
		escaped := false
		for i := 0; i < len(line); i++ {
			if escaped {
				escaped = false
				continue
			}
			if line[i] == '\\' {
				escaped = true
				continue
			}
			if strings.HasPrefix(line[i:], delim) {
				return i + 3
			}
		}
		return -1
	}
	if i := strings.Index(line, delim); i >= 0 {
		return i + 3
	}
	return -1
}

func headerPath(header string) string {
	h := strings.TrimPrefix(header, "[")
	h = strings.TrimPrefix(h, "[")
	if i := strings.IndexByte(h, ']'); i >= 0 {
		h = h[:i]
	}
	var segs []string
	for _, seg := range strings.Split(h, ".") {
		segs = append(segs, strings.Trim(strings.TrimSpace(seg), `"'`))
	}
	return strings.Join(segs, ".")
}

func joinDotted(section, key string) string {
	var segs []string
	for _, seg := range strings.Split(key, ".") {
		segs = append(segs, strings.Trim(strings.TrimSpace(seg), `"'`))
	}
	k := strings.Join(segs, ".")
	if section == "" {
		return k
	}
	return section + "." + k
}

// ownedDottedPath reports whether a full dotted path is, or lives under, a
// key the editors own (ownedKeys).
func ownedDottedPath(path string) bool {
	segs := strings.Split(path, ".")
	for _, owned := range ownedKeys {
		for start := 0; start+len(owned) <= len(segs); start++ {
			match := true
			for i := range owned {
				if segs[start+i] != owned[i] {
					match = false
					break
				}
			}
			if match {
				return true
			}
		}
	}
	return false
}

// stripStringsAndComment splits a line into (code, comment, openML, depth):
// the comment is everything from the first '#' outside a basic/literal string
// (including the whitespace before it) or ""; openML is the quote character
// of a multi-line string left open at the end of the line, or 0; depth is the
// net number of '[' / '{' left open at the end of the line (a multi-line
// array or inline table, which TOML 1.0 forbids but lenient parsers take).
func stripStringsAndComment(line string) (code, comment string, openML byte, depth int) {
	i := 0
	depth = 0
	for i < len(line) {
		switch line[i] {
		case '"', '\'':
			q := line[i]
			if strings.HasPrefix(line[i:], strings.Repeat(string(q), 3)) {
				j := skipToMLClose(line[i+3:], q)
				if j < 0 {
					return line, "", q, depth
				}
				i = i + 3 + j
				continue
			}
			j := i + 1
			for j < len(line) && line[j] != q {
				if q == '"' && line[j] == '\\' {
					j++
				}
				j++
			}
			i = j + 1
		case '[', '{':
			depth++
			i++
		case ']', '}':
			if depth > 0 {
				depth--
			}
			i++
		case '#':
			k := i
			for k > 0 && (line[k-1] == ' ' || line[k-1] == '\t') {
				k--
			}
			if depth > 0 {
				// A '#' inside an open array/inline table is part of the value,
				// not a trailing comment on the assignment.
				return line, "", 0, depth
			}
			return line[:k], line[k:], 0, depth
		default:
			i++
		}
	}
	return line, "", 0, depth
}

// ownedTables are the tables the editors must write a key into. Each of them,
// and every table on the way to it, has to be a table in the document for the
// edit to be possible without restructuring.
var ownedTables = [][]string{
	{"features"},
	{"tui"},
	{"mcp_servers", codexMCPServerName},
}

// wireRefusalIsLegitimate reports whether src is a document the editor may
// legitimately refuse to wire: one where a table the editor must write into is
// defined as a non-table value (`features = "x"`, `mcp_servers = { agent-hud = 1 }`,
// an array of tables) or is defined by an assignment spanning several lines (a
// multi-line inline table, which TOML 1.0 forbids but lenient parsers accept).
// The editor's contract is to restructure nothing, so in both cases there is
// no edit that both installs the keys and leaves the rest alone.
// This oracle is deliberately independent of the editor's own layout scanner.
func wireRefusalIsLegitimate(doc map[string]any, src string) bool {
	for _, p := range ownedTables {
		cur := doc
		for _, k := range p {
			v, exists := cur[k]
			if !exists {
				break
			}
			sub, ok := v.(map[string]any)
			if !ok {
				return true
			}
			cur = sub
		}
	}
	return ownedKeyInMultilineAssignment(src)
}

// ownedKeyInMultilineAssignment reports whether any table the editors must
// write into, or a table on the way to it, is defined by an assignment spanning
// several lines.
func ownedKeyInMultilineAssignment(src string) bool {
	for _, p := range ownedTables {
		for i := 1; i <= len(p); i++ {
			if assignmentSpansLines(src, p[:i]) {
				return true
			}
		}
	}
	return false
}

// assignmentSpansLines reports whether the dotted key path is defined by an
// assignment whose value does not close on the same line, at the top level or
// as the direct child of its parent table's section (`[mcp_servers]` followed
// by a multi-line `agent-hud = {…}`). The scan carries multi-line string and
// bracket state across lines, so a line that merely looks like an assignment
// inside a multi-line string is not fooled by.
func assignmentSpansLines(src string, path []string) bool {
	inBasicML, inLitML, depth := false, false, 0
	var section []string
	for _, line := range strings.Split(src, "\n") {
		line = strings.TrimRight(line, "\r")
		if !inBasicML && !inLitML && depth == 0 {
			trimmed := strings.TrimSpace(line)
			if keys, isArray, ok := parseTableHeader(trimmed); ok {
				section = keys
				_ = isArray
			} else if keys, eq, ok := parseAssignmentLHS(line); ok {
				full := append(append([]string(nil), section...), keys...)
				if equalPath(full, path) {
					_, b, d := scanTomlLexState(line[eq+1:], false, false, 0)
					return b || d != 0
				}
			}
		}
		inBasicML, inLitML, depth = scanTomlLexState(line, inBasicML, inLitML, depth)
	}
	return false
}

func nestedBool(doc map[string]any, section, key string) (bool, bool) {
	m, ok := doc[section].(map[string]any)
	if !ok {
		return false, false
	}
	v, ok := m[key].(bool)
	return v, ok
}

// wireSeeds covers the awkward shapes a real config.toml can take: every existing
// spelling of the keys the editor owns, comments, BOM, CRLF, multi-line strings
// that contain fake structure, arrays of inline tables, quoted and dotted keys.
var wireSeeds = []string{
	"",
	"\n",
	"# just a comment\n",
	"\xef\xbb\xbfmodel = \"gpt-5\"\r\n",
	"model = \"gpt-5\"\n",
	"[features]\ntui_extensions_statusline = false\n",
	"[tui]\nstatus_line_provider = { server = \"other\", tool = \"x\" }\n",
	"[tui]\nstatus_line_provider.server = \"other\"\nstatus_line_provider.tool = \"x\"\n",
	"[tui.status_line_provider]\nserver = \"other\"\ntool = \"x\"\n",
	"[mcp_servers.agent-hud]\ncommand = \"/old/agent-hud\"\nargs = [\"mcp\"]\nenabled = false\n",
	"[mcp_servers.\"agent-hud\"]\ncommand = \"/old/agent-hud\"\n",
	"mcp_servers.agent-hud.command = \"/old/agent-hud\"\n",
	"mcp_servers = { agent-hud = { command = \"/old\" } }\n",
	"[mcp_servers]\nagent-hud = { command = \"/old\", args = [\"mcp\"] }\n",
	"[features] # inline comment\r\n# tui_extensions_statusline = true\r\n",
	"[features]\n  tui_extensions_statusline   =   false   # keep me\n",
	"key = \"value with = equals and [brackets]\"\n[features]\n",
	"notes = \"\"\"\n[features]\ntui_extensions_statusline = true\n\"\"\"\n",
	"notes = '''\n[mcp_servers.agent-hud]\ncommand = \"x\"\n'''\n",
	"notes = \"line one \\\n[features] continued\"\n",
	"profiles = [\n  { name = \"a\" },\n  { name = \"b\" },\n]\n[features]\n",
	"sandbox = [\n  \"a\",\n  \"b\",\n]\n",
	"\"features\".tui_extensions_statusline = false\n",
	"'tui'.status_line_provider = { server = \"x\" }\n",
	"a.b.c = 1\na.b.d = 2\n",
	"when = 1979-05-27T07:32:00Z\nf = 1e300\ni = -0\nb = true\n",
	"esc = \"tab\\there\\u00e9\\U0001F600\"\n",
	"[tui]\nstatus_line_provider = { server = 'other', tool = 'x', extra = 1 }\n",
	"[tui.status_line_provider.extra]\ndeep = true\n",
	"   \n\t\n",
	"\xef\xbb\xbf",
	// Regression seeds: each of these once made the editor emit illegal TOML or
	// edit the wrong table (found by the fuzz targets below).
	"mcp_servers = { agent-hud = { command = \"/old\" } }", // nested inline table
	"mcp_servers = { other = 1, agent-hud = { command = \"/old\", enabled = false } }",
	"mcp_servers.agent-hud = { command = \"/old\", enabled = false }\n",
	"[tui.0]\n0=\"\"\n",      // deeper table sharing the prefix
	"mcp_servers = \"\"\n",   // ancestor defined as a scalar
	"'tui'={\n}\n",           // multi-line inline table
	"0=\"\"\"\r\n\n\"\"\"\n", // mixed line endings in a string
	// Found by the pre-PR adversarial review.
	"features = { x = '''ok''', y = 1 }\n",             // single-line multi-line string inside an inline table
	"features = { x = \"\"\"ok\"\"\", y = 1 }\n",       // same, basic
	"[[features]]\nx = 1\n",                            // array of tables where a table is needed
	"mcp_servers = { agent-hud = \"x\" }\n",            // owned key is a scalar inside an inline table
	"mcp_servers = { agent-hud.command = \"/old\" }\n", // dotted key inside an inline table
	"mcp_servers = { agent-hud.command = \"/old\", agent-hud.args = [\"a\"] }\n",
	// A run of two or more removed dotted-key entries with a survivor on BOTH
	// sides must keep exactly one separator between the survivors.
	"mcp_servers = { other = { command = \"y\" }, agent-hud.command = \"/old\", agent-hud.args = [\"a\"], z = 1 }\n",
	"mcp_servers = { agent-hud = { a = 1, env.X = \"1\", env.Y = \"2\", b = 2 } }\n",
	"tui = { a = 1, status_line_provider.server = \"other\", status_line_provider.tool = \"x\", b = 2 }\n",
	// A trailing comment on an owned key survives being replaced in place.
	"[tui]\nstatus_line_provider = { server = \"other\", tool = \"x\" }  # agent-hud: do not edit\n",
	"[mcp_servers.agent-hud]\ncommand = \"/old#1\"  # keep\n",
	"[mcp_servers.agent-hud]\ncommand = \"/old\"\nargs = [\n  \"a\",\n]  # keep me\n", // comment after a multi-line value
	// A multi-line inline table (lenient parsers only) is replaced whole,
	// closing-line comment included.
	"[tui]\nstatus_line_provider={\n}\"\"}#",
	"[tui]\nstatus_line_provider={\n}#",
	"[tui]\nstatus_line_provider={#\n}",
	"[mcp_servers.agent-hud]\nargs=[#0\n] ",
	"notes = \"\"\"\ntui = {\n\"\"\"\n[tui]\nstatus_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n", // fake assignment inside a string
	"features={a=1,b=2}\n",                 // compact spacing must survive
	"features = {}\n",                      // empty inline table
	"mcp_servers={agent-hud.command.0=[]}", // owned leaf defined as a table by a dotted key
	"mcp_servers= {\n}",                    // multi-line inline table, space before the brace
	"features.other = 1\n",                 // table implied by a top-level dotted key: no [features] header may follow
	"tui.x = 1\n\n[tui.y]\nz = 1\n",        // same, with a sibling sub-table header
}

// FuzzApplyCodexWireEditsPreservesUnownedKeys checks that wiring never corrupts the
// document, always sets its own keys, and never touches anything it does not own.
func FuzzApplyCodexWireEditsPreservesUnownedKeys(f *testing.F) {
	for _, s := range wireSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		inDoc := validSeedDecoded(t, src)

		out, err := applyCodexWireEdits(src, fuzzBinPath)
		if err != nil {
			if !wireRefusalIsLegitimate(inDoc, src) {
				t.Fatalf("wire refused a document it should be able to edit: %v\nsrc:\n%s", err, src)
			}
			return
		}
		doc := decodeOut(t, "wire", src, out)

		// The three owned keys must be present with the exact wired values.
		if got, ok := nestedBool(doc, "features", codexFeatureFlag); !ok || got != true {
			t.Fatalf("features.%s = (%v, %v), want true\nsrc:\n%s\nout:\n%s", codexFeatureFlag, got, ok, src, out)
		}
		prov, ok := doc["tui"].(map[string]any)["status_line_provider"].(map[string]any)
		if !ok || prov["server"] != codexMCPServerName || prov["tool"] != codexStatuslineTool {
			t.Fatalf("tui.status_line_provider = %#v, want {server:%s tool:%s}\nsrc:\n%s\nout:\n%s", doc["tui"], codexMCPServerName, codexStatuslineTool, src, out)
		}
		mcp, ok := doc["mcp_servers"].(map[string]any)[codexMCPServerName].(map[string]any)
		if !ok || mcp["command"] != fuzzBinPath || !reflect.DeepEqual(deepMap(mcp["args"]), []any{"mcp"}) {
			t.Fatalf("mcp_servers.%s = %#v, want command=%s args=[mcp]\nsrc:\n%s\nout:\n%s", codexMCPServerName, doc["mcp_servers"], fuzzBinPath, src, out)
		}
		if _, exists := mcp["enabled"]; exists {
			t.Fatalf("mcp_servers.%s.enabled must be removed so Codex loads the server\nout:\n%s", codexMCPServerName, out)
		}

		assertUnownedUntouched(t, "wire", inDoc, doc, src, out)
		assertCommentsKept(t, "wire", src, out)
	})
}

// FuzzApplyCodexUnwireEditsIsValidAndRemovesOwnedKeys checks that unwiring leaves a
// valid document with every agent-hud key removed and nothing else disturbed.
func FuzzApplyCodexUnwireEditsIsValidAndRemovesOwnedKeys(f *testing.F) {
	for _, s := range wireSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		inDoc := validSeedDecoded(t, src)
		for _, restore := range []string{"", `{ server = "prev", tool = "pt" }`} {
			for _, removeMCP := range []bool{true, false} {
				// Unwire refuses in exactly one case: an owned key that the editor
				// cannot reach would survive the removal (it sits in a multi-line
				// construct). Then it must return an error and nothing to write.
				// Everything else is removed, and a restore it cannot place is
				// skipped, not an error.
				out, restored, err := applyCodexUnwireEdits(src, restore, removeMCP)
				if err != nil {
					if out != "" {
						t.Fatalf("unwire(restore=%q, removeMCP=%v) returned an error AND a document to write: %v\nsrc:\n%s\nout:\n%s", restore, removeMCP, err, src, out)
					}
					if !ownedKeyInMultilineAssignment(src) {
						t.Fatalf("unwire(restore=%q, removeMCP=%v) refused a document it should be able to edit: %v\nsrc:\n%s", restore, removeMCP, err, src)
					}
					continue
				}
				if restored && restore == "" {
					t.Fatalf("unwire reported a restore with nothing to restore:\nsrc:\n%s\nout:\n%s", src, out)
				}
				doc := decodeOut(t, "unwire", src, out)

				// An owned key that lives inside a multi-line construct may be out
				// of the editor's reach; in that case unwire refused above and we
				// never get here. A successful unwire must have removed it.
				inMultiline := ownedKeyInMultilineAssignment(src)

				if tui, ok := doc["tui"].(map[string]any); ok && !inMultiline {
					if restore == "" {
						if _, exists := tui["status_line_provider"]; exists {
							t.Fatalf("unwire without restore must remove tui.status_line_provider\nout:\n%s", out)
						}
					} else {
						p, ok := tui["status_line_provider"].(map[string]any)
						if !ok || p["server"] != "prev" || p["tool"] != "pt" {
							t.Fatalf("unwire must restore provider, got %#v\nout:\n%s", tui["status_line_provider"], out)
						}
					}
				}
				if removeMCP && !inMultiline {
					if ms, ok := doc["mcp_servers"].(map[string]any); ok {
						if _, exists := ms[codexMCPServerName]; exists {
							t.Fatalf("unwire(removeMCP) must remove mcp_servers.%s\nout:\n%s", codexMCPServerName, out)
						}
					}
				}
				assertUnownedUntouched(t, "unwire", inDoc, doc, src, out)
				assertCommentsKept(t, "unwire", src, out)
			}
		}
	})
}

// FuzzCodexWireUnwireRoundTrip checks the strongest property: after wire then
// unwire(removeMCP=false, no restore), every unowned key is semantically identical
// to the original document.
func FuzzCodexWireUnwireRoundTrip(f *testing.F) {
	for _, s := range wireSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		srcDoc := validSeedDecoded(t, src)
		wired, err := applyCodexWireEdits(src, fuzzBinPath)
		if err != nil {
			if !wireRefusalIsLegitimate(srcDoc, src) {
				t.Fatalf("wire refused a document it should be able to edit: %v\nsrc:\n%s", err, src)
			}
			return
		}
		back, _, err := applyCodexUnwireEdits(wired, "", false)
		if err != nil {
			t.Fatalf("unwire of a document wire just produced must never fail: %v\nwired:\n%s", err, wired)
		}
		backDoc := decodeOut(t, "roundtrip", wired, back)
		assertUnownedUntouched(t, "roundtrip", srcDoc, backDoc, src, back)
	})
}

// FuzzTomlQuoteRoundTrip checks the string quoting helper against the oracle for
// arbitrary values (paths with quotes, unicode, control characters, BOM...).
func FuzzTomlQuoteRoundTrip(f *testing.F) {
	for _, s := range []string{
		"", "plain", `with "quote"`, `back\slash`, "tab\there", "new\nline",
		"unicodé-日本", "\x00\x1f\x7f", "\xef\xbb\xbf", `C:\Users\x\agent-hud.exe`,
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			t.Skip("a TOML document must be UTF-8; invalid bytes are replaced with U+FFFD by design")
		}
		quoted := tomlQuote(s)
		var doc struct {
			V string `toml:"v"`
		}
		full := "v = " + quoted + "\n"
		if _, err := toml.Decode(full, &doc); err != nil {
			t.Fatalf("tomlQuote produced invalid TOML for %q: %v\n%s", s, err, full)
		}
		if doc.V != s {
			t.Fatalf("tomlQuote round trip mismatch: in %q out %q", s, doc.V)
		}
		if parsed, ok := parseTomlBasicString(quoted); !ok || parsed != s {
			t.Fatalf("parseTomlBasicString(%q) = (%q, %v), want %q", quoted, parsed, ok, s)
		}
	})
}

// FuzzParseTomlLayoutIdempotentRender checks that parsing and re-rendering is
// stable, and that a no-op render preserves the body (apart from the outer
// blank-line trimming that render() intentionally performs).
func FuzzParseTomlLayoutIdempotentRender(f *testing.F) {
	for _, s := range []string{
		"", "a = 1\n", "a = 1", "\xef\xbb\xbfa = 1\r\n", "[x]\n# c\ny = 'z'\n",
		"s = \"\"\"multi\nline\"\"\"\n", "\n\n\na = 1\n\n\n",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		validSeedDecoded(t, src)
		once := parseTomlLayout(src).render()
		twice := parseTomlLayout(once).render()
		if once != twice {
			t.Fatalf("render is not idempotent\nsrc:   %q\nonce:  %q\ntwice: %q", src, once, twice)
		}
		// Same EOL family and no BOM involved -> the body must be byte-identical
		// apart from the blank lines render() trims at both ends by design.
		if !strings.Contains(src, "\r") && !strings.Contains(src, "\xef\xbb\xbf") {
			if a, b := trimBlankLines(src), trimBlankLines(once); a != b {
				t.Fatalf("no-op render altered the body\nsrc:  %q\nonce: %q", src, once)
			}
		}
	})
}

// trimBlankLines drops leading/trailing lines that are empty or whitespace-only,
// mirroring the single normalisation render() is allowed to perform.
func trimBlankLines(s string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	for len(lines) > 0 && strings.TrimSpace(lines[len(lines)-1]) == "" {
		lines = lines[:len(lines)-1]
	}
	return strings.Join(lines, "\n")
}

// The tests below pin, in readable form, shapes the pre-PR adversarial review
// found the editor getting wrong. They run the editors directly (no store) so
// the exact bytes and the exact error wording can be asserted.

func TestWireAcceptsSingleLineMultilineStringInInlineTable(t *testing.T) {
	// `'''ok'''` and `"""ok"""` are legal single-line values. The editor once
	// treated any triple quote as a multi-line string and refused the file.
	for _, src := range []string{
		"features = { x = '''ok''', y = 1 }\n",
		"features = { x = \"\"\"ok\"\"\", y = 1 }\n",
	} {
		out, err := applyCodexWireEdits(src, fuzzBinPath)
		if err != nil {
			t.Fatalf("wire refused an editable document: %v\nsrc:\n%s", err, src)
		}
		doc := decodeOut(t, "wire", src, out)
		if got, _ := nestedBool(doc, "features", codexFeatureFlag); !got {
			t.Fatalf("feature flag not set:\n%s", out)
		}
		// The inline table's own text is preserved; the new key is appended
		// after the last entry.
		head := src[:strings.LastIndex(src, " }")]
		if !strings.HasPrefix(out, head+", ") {
			t.Fatalf("the inline table's own text must be preserved:\n%s", out)
		}
	}
}

func TestWireRefusesShapesItCannotEditAndNamesTheForm(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"array of tables for features", "[[features]]\nx = 1\n", `defines "features" as an array of tables`},
		{"array of tables for tui", "[[tui]]\nx = 1\n", `defines "tui" as an array of tables`},
		{"array of tables for mcp_servers", "[[mcp_servers]]\nx = 1\n", `defines "mcp_servers" as an array of tables`},
		{"owned key is a scalar in an inline table", "mcp_servers = { agent-hud = \"x\" }\n", `defines "mcp_servers.agent-hud" as a non-table value`},
		{"owned key is an array in an inline table", "mcp_servers = { agent-hud = [1] }\n", `defines "mcp_servers.agent-hud" as a non-table value`},
		{"multi-line inline table", "tui = {\n}\n", `defines "tui" as a multi-line inline table`},
		{"multi-line array", "features = [\n  1,\n]\n", `defines "features" as a multi-line array`},
		{"multi-line string", "features = \"\"\"\nx\n\"\"\"\n", `defines "features" as a value spanning several lines`},
		{"scalar ancestor", "features = \"x\"\n", `defines "features" as a non-table value`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := applyCodexWireEdits(tc.src, fuzzBinPath)
			if err == nil {
				t.Fatalf("wire must refuse, got:\n%s", out)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error should contain %q, got %v", tc.want, err)
			}
		})
	}
	// Unwire with a provider to restore hits the same guard, but must not let
	// it stop the removal: agent-hud's keys go, the user's shape stays, the
	// restore is skipped and reported as not done (the backup is kept).
	unwired, restored, err := applyCodexUnwireEdits("[[tui]]\nx = 1\n\n[mcp_servers.agent-hud]\ncommand = \"/bin/agent-hud\"\n", `{ server = "p", tool = "t" }`, true)
	if err != nil {
		t.Fatalf("unwire(restore) over an array of tables must not fail, got %v", err)
	}
	if restored {
		t.Fatal("unwire must not report the provider as restored when the table is an array of tables")
	}
	if !strings.HasPrefix(unwired, "[[tui]]\nx = 1\n") || strings.Contains(unwired, "agent-hud") {
		t.Fatalf("unwire must leave the user's [[tui]] intact and remove agent-hud's keys, got:\n%s", unwired)
	}
	if err := strictDecode(unwired); err != nil {
		t.Fatalf("unwired output must be strict TOML: %v\n%s", err, unwired)
	}
}

func TestWireEditsDottedKeysInsideInlineTables(t *testing.T) {
	// `{ agent-hud.command = "/old" }` defines table agent-hud through a dotted
	// key. The editor must write in that spelling, not add a second `agent-hud = {…}`
	// entry (an illegal redefinition), and must replace a leaf that a dotted key
	// turned into a table.
	cases := []struct{ name, src, wantPrefix string }{
		{
			"dotted leaf",
			"mcp_servers = { agent-hud.command = \"/old\" }\n",
			"mcp_servers = { agent-hud.command = \"" + fuzzBinPath + "\", agent-hud.args = [\"mcp\"] }\n",
		},
		{
			// The dotted key turned `command` into a table; wire replaces the
			// leaf as a whole and, with nothing left of the dotted group, writes
			// the entry as a nested inline table.
			"dotted leaf is a table",
			"mcp_servers={agent-hud.command.0=[]}",
			"mcp_servers={ agent-hud = { command = \"" + fuzzBinPath + "\", args = [\"mcp\"] } }",
		},
		{
			"deeper dotted key",
			"mcp_servers = { agent-hud.env.A = \"1\" }\n",
			"mcp_servers = { agent-hud.env.A = \"1\", agent-hud.command = \"" + fuzzBinPath + "\", agent-hud.args = [\"mcp\"] }\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := applyCodexWireEdits(tc.src, fuzzBinPath)
			if err != nil {
				t.Fatalf("wire refused: %v", err)
			}
			if !strings.HasPrefix(out, tc.wantPrefix) {
				t.Fatalf("got:\n%s\nwant prefix:\n%s", out, tc.wantPrefix)
			}
			decodeOut(t, "wire", tc.src, out)
		})
	}
}

func TestUnwireRemovesDottedKeysInsideInlineTables(t *testing.T) {
	cases := []struct{ src, want string }{
		{"mcp_servers = { agent-hud.command = \"/x\" }\n", "mcp_servers = { }\n"},
		{"mcp_servers = { agent-hud.command = \"/x\", other = 1 }\n", "mcp_servers = { other = 1 }\n"},
		{"mcp_servers = { other = 1, agent-hud.command = \"/x\" }\n", "mcp_servers = { other = 1 }\n"},
		{"mcp_servers = { a = 1, agent-hud.command = \"/x\", agent-hud.args = [\"a\"] }\n", "mcp_servers = { a = 1 }\n"},
		{"mcp_servers = { agent-hud.command = \"/x\", agent-hud.args = [\"a\"] }\n", "mcp_servers = { }\n"},
		// A run of removed entries with survivors on both sides keeps exactly one
		// separator between the survivors.
		{"mcp_servers = { other = { command = \"y\" }, agent-hud.command = \"/x\", agent-hud.args = [\"a\"], z = 1 }\n", "mcp_servers = { other = { command = \"y\" }, z = 1 }\n"},
		{"mcp_servers = {a=1,agent-hud.command=\"/x\",agent-hud.args=[\"a\"],b=2}\n", "mcp_servers = {a=1,b=2}\n"},
		{"mcp_servers = { a = 1, agent-hud.command = \"/x\", agent-hud.args = [\"a\"], b = 2, c = 3 }\n", "mcp_servers = { a = 1, b = 2, c = 3 }\n"},
		{"mcp_servers = { agent-hud.command = \"/x\", agent-hud.args = [\"a\"], b = 2 }\n", "mcp_servers = { b = 2 }\n"},
		{"mcp_servers = { a = 1, agent-hud.command = \"/x\", agent-hud.args = [\"a\"], b = 2, agent-hud.env = {}, c = 3 }\n", "mcp_servers = { a = 1, b = 2, c = 3 }\n"},
		// removeMCP takes the whole entry, `enabled` included.
		{"mcp_servers = { agent-hud = { command = \"/x\", enabled = false } }\n", "mcp_servers = { }\n"},
		// removeMCP takes the section as a whole.
		{"[mcp_servers.agent-hud]\ncommand = \"/x\"\nenabled = false\n", ""},
	}
	for _, tc := range cases {
		out, _, err := applyCodexUnwireEdits(tc.src, "", true)
		if err != nil {
			t.Fatalf("unwire refused %q: %v", tc.src, err)
		}
		if out != tc.want {
			t.Fatalf("unwire(%q)\n got %q\nwant %q", tc.src, out, tc.want)
		}
		decodeOut(t, "unwire", tc.src, out)
	}
	// The wire case: `enabled = false` inside a nested inline table is removed in place.
	wired, err := applyCodexWireEdits("mcp_servers = { agent-hud = { command = \"/x\", enabled = false } }\n", fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if prefix := "mcp_servers = { agent-hud = { command = \"" + fuzzBinPath + "\", args = [\"mcp\"] } }"; !strings.HasPrefix(wired, prefix) {
		t.Fatalf("wire must drop `enabled` in place:\n%s", wired)
	}
}

func TestInlineTableEditsPreserveUserSpacing(t *testing.T) {
	// Only the edited entry's bytes change; key spelling, spacing around '=',
	// separators and trailing comments are the user's.
	cases := []struct{ src, wantPrefix string }{
		{"features={a=1,b=2}\n", "features={a=1,b=2,tui_extensions_statusline = true}"},
		{"features = { a = 1, b = 2 } # note\n", "features = { a = 1, b = 2, tui_extensions_statusline = true } # note\n"},
		{"features = { tui_extensions_statusline = false, b = 2 }\n", "features = { tui_extensions_statusline = true, b = 2 }\n"},
		{"features={tui_extensions_statusline=false,b=2}\n", "features={tui_extensions_statusline=true,b=2}\n"},
		{"features={tui_extensions_statusline   =  false,b=2}\n", "features={tui_extensions_statusline   =  true,b=2}\n"},
		{"features = {a=1,}\n", "features = {a=1, tui_extensions_statusline = true,}\n"},
		{"features = {}\n", "features = { tui_extensions_statusline = true }\n"},
		{"features = {  }\n", "features = { tui_extensions_statusline = true }\n"},
		{"features = {\ta = 1,\tb = 2 }\n", "features = {\ta = 1,\tb = 2, tui_extensions_statusline = true }\n"},
		{"tui={notifications=true}\n", "tui={notifications=true, status_line_provider = { server = \"agent-hud\", tool = \"statusline\" }}\n"},
		{"mcp_servers={agent-hud={command=\"/old\",enabled=false},other=1}\n", "mcp_servers={agent-hud={command=\"" + fuzzBinPath + "\",args = [\"mcp\"]},other=1}\n"},
		{"features = { \"a b\" = 1, 'c.d' = 2 }\n", "features = { \"a b\" = 1, 'c.d' = 2, tui_extensions_statusline = true }\n"},
		{"features = { x = \"a\\\"b\", y = 'c}' }\n", "features = { x = \"a\\\"b\", y = 'c}', tui_extensions_statusline = true }\n"},
	}
	for _, tc := range cases {
		out, err := applyCodexWireEdits(tc.src, fuzzBinPath)
		if err != nil {
			t.Fatalf("wire refused %q: %v", tc.src, err)
		}
		if !strings.HasPrefix(out, tc.wantPrefix) {
			t.Fatalf("wire(%q)\n got  %q\nwant prefix %q", tc.src, out, tc.wantPrefix)
		}
		decodeOut(t, "wire", tc.src, out)
	}
}

func TestAssignmentSpansLinesIgnoresAssignmentsInsideStrings(t *testing.T) {
	// The fuzz oracle's multi-line detector must carry string state across
	// lines; a `tui = {` inside a multi-line string is not an assignment.
	src := "notes = \"\"\"\ntui = {\n\"\"\"\n[tui]\nstatus_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n"
	if ownedKeyInMultilineAssignment(src) {
		t.Fatal("a line inside a multi-line string must not count as an assignment")
	}
	// ...while a real multi-line inline table in a section is detected.
	if !ownedKeyInMultilineAssignment("[mcp_servers]\nagent-hud = {\n}\n") {
		t.Fatal("a multi-line inline table inside its parent section must be detected")
	}
	if !ownedKeyInMultilineAssignment("mcp_servers= {\n}") {
		t.Fatal("a top-level multi-line inline table must be detected")
	}
}

func TestWireReplacesDottedProviderRunWithSurvivorsAround(t *testing.T) {
	// deleteSubtable([tui status_line_provider]) removes a dotted-key run that
	// has survivors on both sides; the result must stay strict TOML.
	src := "tui = { a = 1, status_line_provider.server = \"other\", status_line_provider.tool = \"x\", b = 2 }\n"
	out, err := applyCodexWireEdits(src, fuzzBinPath)
	if err != nil {
		t.Fatalf("wire refused: %v", err)
	}
	want := "tui = { a = 1, b = 2, status_line_provider = { server = \"agent-hud\", tool = \"statusline\" } }\n"
	if !strings.HasPrefix(out, want) {
		t.Fatalf("got  %q\nwant %q", out, want)
	}
	decodeOut(t, "wire", src, out)
}

func TestWireWritesDottedKeyWhenTableIsImpliedByOne(t *testing.T) {
	// `features.other = 1` makes features a table through a dotted key. TOML 1.0
	// forbids a [features] header on top of that ("table features already exists
	// as defined by a dotted key"), so the key must be written as a dotted key
	// next to its sibling — at the top level and inside a section alike.
	cases := []struct{ src, want string }{
		{
			"features.other = 1\n",
			"features.other = 1\nfeatures.tui_extensions_statusline = true\n\n[tui]\n",
		},
		{
			"features.other = 1\n\n[features.sub]\nx = 1\n",
			"features.other = 1\nfeatures.tui_extensions_statusline = true\n\n[features.sub]\nx = 1\n\n[tui]\n",
		},
		{
			"tui.x = 1\n\n[tui.y]\nz = 1\n",
			"tui.x = 1\ntui.status_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n\n[tui.y]\nz = 1\n\n[features]\ntui_extensions_statusline = true\n",
		},
	}
	for _, tc := range cases {
		out, err := applyCodexWireEdits(tc.src, fuzzBinPath)
		if err != nil {
			t.Fatalf("wire refused %q: %v", tc.src, err)
		}
		if !strings.HasPrefix(out, tc.want) {
			t.Fatalf("wire(%q)\n got  %q\nwant prefix %q", tc.src, out, tc.want)
		}
		decodeOut(t, "wire", tc.src, out)
	}
	// Inside an explicit [mcp_servers] section a sub-table header stays legal;
	// the edit just has to be strict TOML and land in the right place.
	out, err := applyCodexWireEdits("[mcp_servers]\nother = 1\n", fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	doc := decodeOut(t, "wire", "", out)
	if ms, ok := doc["mcp_servers"].(map[string]any); !ok || ms["other"] != int64(1) {
		t.Fatalf("sibling key must survive:\n%s", out)
	}
}

func TestRenderKeepsFinalLineEndingsInMixedDocuments(t *testing.T) {
	// An LF document that legitimately contains a CRLF inside a multi-line string
	// is still an LF document: every untouched line, the last one included,
	// comes back with its own terminator. New lines use the dominant one.
	src := "notes = \"\"\"\r\nline\r\n\"\"\"\n# trailing comment\n"
	out, err := applyCodexWireEdits(src, fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, src) {
		t.Fatalf("untouched prefix must be byte-identical:\n got %q\nwant %q", out, src)
	}
	// Lines the editor appends take the document's dominant terminator (CRLF
	// here, because the document contains one).
	if !strings.HasSuffix(out, "args = [\"mcp\"]\r\n") {
		t.Fatalf("appended lines must use the dominant terminator:\n%q", out)
	}
	// A source without a trailing newline still ends with one after the edit.
	// And through render() directly: an untouched LF line that stays last keeps LF.
	for _, src := range []string{
		"a = \"\"\"\r\n\"\"\"\n# last\n",
		"a = 1\r\nb = 2\n# last\n",
	} {
		if got := parseTomlLayout(src).render(); got != src {
			t.Fatalf("render changed the final line's terminator: %q -> %q", src, got)
		}
	}
	out, err = applyCodexWireEdits("model = \"gpt-5\"", fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Fatalf("result must end with a newline:\n%q", out)
	}
}

func TestWireKeepsTrailingCommentOnReplacedKey(t *testing.T) {
	// Re-wiring replaces agent-hud's own keys in place. A comment the user put
	// on that line is theirs: the replacement must carry it over, whatever the
	// value's shape (scalar, inline table) and whatever surrounds the '#'.
	cases := []struct{ name, src, wantLine string }{
		{"scalar with hash inside the string", "[mcp_servers.agent-hud]\ncommand = \"/old#1\"  # agent-hud: do not edit\n",
			"command = \"" + fuzzBinPath + "\"  # agent-hud: do not edit\n"},
		{"inline table", "[tui]\nstatus_line_provider = { server = \"old\", tool = \"x\" } # kept\n",
			"status_line_provider = { server = \"agent-hud\", tool = \"statusline\" } # kept\n"},
		{"no comment gets none", "[tui]\nstatus_line_provider = { server = \"old\", tool = \"x\" }\n",
			"status_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\n"},
		{"hash only inside value, no comment", "[mcp_servers.agent-hud]\ncommand = \"/a#b\"\n",
			"command = \"" + fuzzBinPath + "\"\n"},
		{"tab before comment", "[tui]\nstatus_line_provider = { server = \"old\", tool = \"x\" }\t# tabbed\n",
			"status_line_provider = { server = \"agent-hud\", tool = \"statusline\" }\t# tabbed\n"},
		{"literal string with hash and quote", "[mcp_servers.agent-hud]\ncommand = 'a#\"b' # note\n",
			"command = \"" + fuzzBinPath + "\" # note\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := applyCodexWireEdits(tc.src, fuzzBinPath)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out, "\n"+tc.wantLine) {
				t.Fatalf("replaced line must keep its trailing comment:\n got: %q\nwant line: %q\n%s", out, tc.wantLine, out)
			}
			if err := strictDecode(out); err != nil {
				t.Fatalf("output must be strict TOML: %v\n%s", err, out)
			}
		})
	}
	// Unwire restores the previous provider onto the same line: same rule.
	unwired, restored, err := applyCodexUnwireEdits("[tui]\nstatus_line_provider = { server = \"agent-hud\", tool = \"statusline\" }  # mine\n", `{ server = "prev", tool = "pt" }`, false)
	if err != nil || !restored {
		t.Fatalf("unwire(restore): err=%v restored=%v", err, restored)
	}
	if want := "status_line_provider = { server = \"prev\", tool = \"pt\" }  # mine\n"; !strings.Contains(unwired, want) {
		t.Fatalf("restored line must keep its trailing comment:\n got: %q\nwant: %q", unwired, want)
	}
}

func TestWireReplacedKeyKeepsIndentAndMultiLineValueComment(t *testing.T) {
	// An indented owned key keeps its indentation when replaced in place.
	out, err := applyCodexWireEdits("[mcp_servers.agent-hud]\n  command = \"/old\"  # keep\n", fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if want := "  command = \"" + fuzzBinPath + "\"  # keep\n"; !strings.Contains(out, want) {
		t.Fatalf("indent and trailing comment must survive:\n got %q\nwant %q", out, want)
	}
	// A multi-line value's last line: the comment after the closing bracket is
	// the user's, with its own spacing.
	out, err = applyCodexWireEdits("[mcp_servers.agent-hud]\ncommand = \"/old\"\nargs = [\n  \"a\",\n]  # keep me\n", fuzzBinPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "args = [\"mcp\"]  # keep me\n") {
		t.Fatalf("comment after a multi-line value must keep its spacing:\n%s", out)
	}
	if err := strictDecode(out); err != nil {
		t.Fatalf("output must be strict TOML: %v\n%s", err, out)
	}
}

func TestWireKeepsTrailingCommentWhereverTheClosingBracketSits(t *testing.T) {
	// Review finding: `trailingTomlComment` only saw the last line and gave up
	// at the first ']' it met, so a comment after a closing bracket that shares
	// its line with the value's last element was dropped. The lexer state is now
	// carried from the assignment's first line, so the comment is found for every
	// legal placement of the closing bracket — and is not invented from a '#'
	// that is inside the value.
	for _, tc := range []struct{ name, args, wantArgs string }{
		{"closing bracket after the last element", "[\n  \"mcp\"]  # keep this note\n", "[\"mcp\"]  # keep this note"},
		{"closing bracket after the last element, no space", "[\n  \"mcp\"]#keep\n", "[\"mcp\"]#keep"},
		{"closing bracket alone", "[\n  \"mcp\",\n] # keep\n", "[\"mcp\"] # keep"},
		{"tab before comment", "[\n  \"mcp\"\t]\t# tabbed\n", "[\"mcp\"]\t# tabbed"},
		{"closing brackets of a nested inline table", "[\n  { a = 1 }\n]  # keep\n", "[\"mcp\"]  # keep"},
		{"no comment", "[\n  \"mcp\",\n]\n", "[\"mcp\"]"},
		{"comment-only line inside the array is not the trailing comment", "[ # inner\n  \"mcp\",\n] # outer\n", "[\"mcp\"] # outer"},
		// A multi-line string closes on its own line: the comment after the
		// delimiter is found the same way (regression guard for the lexer-state
		// path, which must not take over from the delimiter-skipping one).
		{"multi-line basic string", "\"\"\"\n/old # not a comment\n\"\"\" # trailing\n", "[\"mcp\"] # trailing"},
		{"multi-line literal string, no space", "'''\n/old\n'''#tight\n", "[\"mcp\"]#tight"},
		{"multi-line string, four closing quotes then comment", "\"\"\"\n/old # x\n\"\"\"\"  # four\n", "[\"mcp\"]  # four"},
		{"multi-line string, five closing quotes then comment", "\"\"\"\n/old\n\"\"\"\"\"  # five\n", "[\"mcp\"]  # five"},
		{"multi-line string containing a fake closing bracket and comment", "\"\"\"\n] # fake close\n\"\"\" # real\n", "[\"mcp\"] # real"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			src := "[mcp_servers.agent-hud]\nargs = " + tc.args + "\n"
			out, err := applyCodexWireEdits(src, fuzzBinPath)
			if err != nil {
				t.Fatalf("wire refused: %v", err)
			}
			if !strings.Contains(out, "args = "+tc.wantArgs+"\n") {
				t.Fatalf("trailing comment must be kept:\n got: %q\nwant line: %q", out, "args = "+tc.wantArgs)
			}
			if strings.Contains(out, "# inner") {
				t.Fatalf("a comment inside the replaced value goes with the value:\n%s", out)
			}
			if err := strictDecode(out); err != nil {
				t.Fatalf("output must be strict TOML: %v\n%s", err, out)
			}
		})
	}
}
