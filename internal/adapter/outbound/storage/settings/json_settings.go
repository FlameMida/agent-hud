package settings

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/storage/paths"
	"github.com/FlameMida/agent-hud/internal/port"
)

const lockStaleAge = 2 * time.Second

// Option configures JSONSettingsStore.
type Option func(*JSONSettingsStore)

// WithEnv overrides environment variable lookups (HOME, USERPROFILE, XDG_DATA_HOME, CLAUDE_CONFIG_DIR, etc.).
func WithEnv(env map[string]string) Option {
	return func(s *JSONSettingsStore) { s.env = env }
}

// JSONSettingsStore manages transactional statusLine wiring for Claude Code and Agy CLI.
type JSONSettingsStore struct {
	env map[string]string
}

// NewJSONSettingsStore creates a JSONSettingsStore with optional environment overrides.
func NewJSONSettingsStore(opts ...Option) *JSONSettingsStore {
	s := &JSONSettingsStore{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

type statusLineBackup struct {
	Host        string          `json:"host"`
	BackedUpAt  string          `json:"backedUpAt"`
	HadPrevious bool            `json:"hadPrevious"`
	Previous    json.RawMessage `json:"previous,omitempty"`
	// SettingsPath is the settings file the previous value was taken from, spelled as
	// BackupFileName spells its key (see there). Records written before this field existed carry
	// nothing; such a record is ambiguous, because the host may read one of several settings
	// directories, and is only restored when the file is still exactly what wire wrote.
	SettingsPath string `json:"settingsPath,omitempty"`
}

func (s *JSONSettingsStore) envVal(k string) string {
	if s.env != nil {
		return s.env[k]
	}
	return os.Getenv(k)
}

func (s *JSONSettingsStore) settingsPath(host string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(host)) {
	case "claude":
		if dir := s.envVal("CLAUDE_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		home := paths.HomeDir(s.env)
		if home == "" {
			return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for claude settings.json")
		}
		return filepath.Join(home, ".claude", "settings.json"), nil

	case "agy":
		if dir := s.envVal("ANTIGRAVITY_CLI_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		if dir := s.envVal("AGY_CONFIG_DIR"); dir != "" {
			return filepath.Join(dir, "settings.json"), nil
		}
		home := paths.HomeDir(s.env)
		if home == "" {
			return "", fmt.Errorf("cannot resolve HOME/USERPROFILE for agy settings.json")
		}
		return filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"), nil

	default:
		return "", fmt.Errorf("unsupported host %q (expected claude or agy)", host)
	}
}

// backupFileNameBase is the file name (without the key suffix) of the settings backups under the
// backups directory. A host is written in lower case; pi keeps its historical record name.
const backupFileNameBase = "-statusline"

// legacyBackupPath is where builds before the target key wrote host's backup: a single file per
// host, whatever settings directory the host was configured to read. It is still read by unwire,
// because a user who wired with such a build and upgrades must be able to unwire, but never by
// Inspect (which cannot tell whose backup it is) and never written again.
func (s *JSONSettingsStore) legacyBackupPath(host string) string {
	return filepath.Join(paths.DataDir(s.env), "backups", strings.ToLower(host)+backupFileNameBase+".json")
}

// backupPath is the backup file for host's settings file target: one per (host, settings file), so
// that two config directories of one host (QWEN_HOME, KIMI_CODE_HOME, CLAUDE_CONFIG_DIR, ...) never
// share or overwrite each other's backup. It used to be one file per host, and unwire of the first
// directory restored the second one's status line into it and consumed the only backup.
//
// The key is derived from the target so that it is the SAME for every spelling of one file and for
// every state of it: wire may be the first thing to create the file (so the file itself cannot be
// resolved through a symlink yet), and the file or its directory may be reached through a symlink.
// The parent directory is resolved instead, which exists or is created before anything is written,
// and the base name is kept as spelled: a symlinked settings file reached through two spellings
// has one resolved parent either way when the link is in that directory, and a first wire on a
// missing file yields the same key as the unwire that follows it. Only Windows folds case.
func (s *JSONSettingsStore) backupPath(host, target string) string {
	return filepath.Join(paths.DataDir(s.env), "backups", BackupFileName(host, target))
}

// BackupFileName returns the file name under the backups directory that holds the backup of
// target for host: "<host>-statusline-<12 hex>.json", the hex being the start of the SHA-256 of
// the normalized target (see backupTargetKey). It is exported so that callers which only know the
// settings path (the setup wizard's backup hint) can name the file without rebuilding the formula.
func BackupFileName(host, target string) string {
	return strings.ToLower(host) + backupFileNameBase + "-" + backupTargetKey(target) + ".json"
}

// backupTargetKey is the stable identity of a settings file path for the backup name: 12 hex
// characters of the SHA-256 of the cleaned, absolute path with the parent directory's symlinks
// resolved. A path is never used as a file name itself: SanitizeKeyToken would collapse the
// separators and is not injective, and a long path would overflow the name limit.
func backupTargetKey(target string) string {
	sum := sha256.Sum256([]byte(normalizeBackupTarget(target)))
	return hex.EncodeToString(sum[:])[:12]
}

// normalizeBackupTarget resolves the parent directory of target (so that the file may be reached
// through a symlinked directory, or be missing, and still key the same) and joins the base name as
// spelled. Case is folded on Windows only, where the file system does not distinguish it.
func normalizeBackupTarget(target string) string {
	target = filepath.Clean(target)
	if abs, err := filepath.Abs(target); err == nil {
		target = abs
	}
	parent, base := filepath.Split(target)
	if resolved, err := filepath.EvalSymlinks(parent); err == nil {
		parent = resolved
	}
	normalized := filepath.Join(parent, base)
	if runtime.GOOS == "windows" {
		normalized = strings.ToLower(normalized)
	}
	return normalized
}

// Inspect inspects a host's settings file without mutating it.
func (s *JSONSettingsStore) Inspect(host string) (port.HostWireStatus, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.inspectPi()
	}
	if h == "codex" {
		return s.inspectCodex()
	}
	if ch, ok := commandHosts[h]; ok {
		return s.inspectCommandHost(ch)
	}
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.HostWireStatus{}, err
	}
	st := port.HostWireStatus{
		Host:         h,
		SettingsPath: sp,
		Detected:     s.detectHost(sp, hostBinaries(h)...),
	}
	// Only a backup of THIS settings file counts: the legacy per-host file may belong to another
	// config directory of the same host, so it is not reported.
	if _, bErr := os.Stat(s.backupPath(h, sp)); bErr == nil {
		st.BackupExists = true
	}

	raw, err := os.ReadFile(sp)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return st, nil
		}
		return st, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return st, err
	}
	cmd := extractStatusLineCommand(doc["statusLine"])
	st.Command = cmd
	if cmd != "" {
		if isAgentHUDCommand(cmd) {
			st.Wired = true
		} else {
			st.ForeignOwner = true
		}
	} else if existingStatusLineIsConfigured(doc["statusLine"]) {
		// A statusLine that is set without a command (a user's own preset, an explicit null) is
		// somebody else's choice as far as agent-hud is concerned: wire must not overwrite it
		// without --replace, and doctor and the wizard must see it.
		st.ForeignOwner = true
	}
	return st, nil
}

// existingStatusLineIsConfigured reports whether raw holds a statusLine setting that is present
// but carries no command: a preset object, the literal null, a command object without a command.
// Such a value is a choice the user made (for Qwen, null even means "status line off", as opposed
// to "not configured"), and it used to read as "not wired", so wire overwrote it without asking
// and unwire deleted the key.
func existingStatusLineIsConfigured(raw json.RawMessage) bool {
	return len(raw) > 0 && strings.TrimSpace(extractStatusLineCommand(raw)) == ""
}

// Wire atomically configures statusLine for host, checking ownership, preserving symlinks and 0600 mode,
// and backing up any replaced third-party statusLine with rollback if writing settings.json fails.
func (s *JSONSettingsStore) Wire(host string, binaryPath string, replace bool) (port.WireResult, error) {
	return s.WireWithOptions(host, binaryPath, port.WireOptions{Replace: replace})
}

// WireWithOptions configures host integration with optional Pi package directory resolution.
func (s *JSONSettingsStore) WireWithOptions(host string, binaryPath string, opts port.WireOptions) (port.WireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.wirePi(binaryPath, opts)
	}
	if h == "codex" {
		return s.wireCodex(binaryPath, opts)
	}
	if ch, ok := commandHosts[h]; ok {
		return s.wireCommandHost(ch, binaryPath, opts)
	}
	replace := opts.Replace
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.WireResult{}, err
	}
	if strings.TrimSpace(binaryPath) == "" {
		return port.WireResult{}, fmt.Errorf("binary path cannot be empty")
	}

	realTarget, perm, err := resolveTargetAndPerm(sp)
	if err != nil {
		return port.WireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.WireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	doc := make(map[string]json.RawMessage)
	if raw, rErr := os.ReadFile(realTarget); rErr == nil {
		if len(strings.TrimSpace(string(raw))) > 0 {
			parsed, pErr := parseSettingsObject(raw)
			if pErr != nil {
				return port.WireResult{}, fmt.Errorf("parse %s: %w", sp, pErr)
			}
			doc = parsed
		}
	} else if !errors.Is(rErr, os.ErrNotExist) {
		return port.WireResult{}, rErr
	}

	existingSL, hasSL := doc["statusLine"]
	existingCmd := extractStatusLineCommand(existingSL)
	// An existing statusLine that is not agent-hud's own command is somebody else's, whether it is
	// a third-party command, a user preset or an explicit null: all of them are replaced only with
	// --replace, backed up first, and restored by unwire. Rewiring agent-hud's own command is a
	// plain idempotent update.
	replaced := hasSL && (existingCmd == "" || !isAgentHUDCommand(existingCmd))

	backupPath := ""
	var prevBackup []byte
	hadPrevBackup := false
	if replaced {
		if !replace {
			return port.WireResult{}, port.ErrForeignStatusLine
		}
		backupPath = s.backupPath(h, realTarget)
		if prev, pErr := os.ReadFile(backupPath); pErr == nil {
			prevBackup, hadPrevBackup = prev, true
		}
		if err := writeBackup(backupPath, statusLineBackup{
			Host:         h,
			BackedUpAt:   time.Now().UTC().Format(time.RFC3339),
			HadPrevious:  hasSL,
			Previous:     existingSL,
			SettingsPath: backupTargetKey(realTarget),
		}); err != nil {
			return port.WireResult{}, fmt.Errorf("backup previous statusLine: %w", err)
		}
	}

	cmdStr := formatRenderCommand(binaryPath, h)
	encodedSL, err := json.Marshal(claudeStatusLine(h, cmdStr))
	if err != nil {
		return port.WireResult{}, err
	}
	doc["statusLine"] = encodedSL

	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.WireResult{}, err
	}
	outBytes = append(outBytes, '\n')

	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		// Put the backup the way it was: the record that was there before, or nothing.
		if backupPath != "" {
			if hadPrevBackup {
				_ = writeAtomicWithPerm(backupPath, prevBackup, 0o600)
			} else {
				_ = os.Remove(backupPath) // #nosec G703 -- the backup agent-hud wrote a moment ago, under its own data directory
			}
		}
		return port.WireResult{}, err
	}

	return port.WireResult{
		Host:         h,
		SettingsPath: sp,
		Command:      cmdStr,
		BackupPath:   backupPath,
		Replaced:     replaced,
	}, nil
}

// Unwire verifies current statusLine ownership BEFORE restoring backup or deleting statusLine,
// guaranteeing that a third-party statusLine configured after wiring is never overwritten.
func (s *JSONSettingsStore) Unwire(host string) (port.UnwireResult, error) {
	h := strings.ToLower(strings.TrimSpace(host))
	if h == "pi" {
		return s.unwirePi()
	}
	if h == "codex" {
		return s.unwireCodex()
	}
	if ch, ok := commandHosts[h]; ok {
		return s.unwireCommandHost(ch)
	}
	sp, err := s.settingsPath(h)
	if err != nil {
		return port.UnwireResult{}, err
	}

	realTarget, perm, err := resolveTargetAndPerm(sp)
	if err != nil {
		return port.UnwireResult{}, err
	}
	unlock, err := paths.AcquireFileLock(realTarget+".lock", lockStaleAge, 200*time.Millisecond)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("lock %s: %w", realTarget, err)
	}
	defer unlock()

	raw, err := os.ReadFile(realTarget)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return port.UnwireResult{Host: h, SettingsPath: sp}, nil
		}
		return port.UnwireResult{}, err
	}
	doc, err := parseSettingsObject(raw)
	if err != nil {
		return port.UnwireResult{}, fmt.Errorf("parse %s: %w", sp, err)
	}

	// Ownership guard MUST execute before restoring any backup or deleting statusLine.
	existingSL, hasSL := doc["statusLine"]
	existingCmd := extractStatusLineCommand(existingSL)
	if hasSL && (existingCmd == "" || !isAgentHUDCommand(existingCmd)) {
		return port.UnwireResult{}, port.ErrForeignStatusLine
	}
	// A --replace backup is only undone while agent-hud's own command is still in the file: that
	// is the one state in which restoring the previous statusLine reverts something agent-hud did.
	// A file rewritten, blanked or emptied without our command is left byte-identical and the
	// backup is kept, exactly as the command hosts do (see unwireCommandHost).
	if !hasSL || existingCmd == "" {
		return port.UnwireResult{Host: h, SettingsPath: sp}, nil
	}

	bp, b, ok := s.readStatusLineBackup(h, realTarget, raw)
	if ok {
		doc["statusLine"] = b.Previous
		outBytes, mErr := json.MarshalIndent(doc, "", "  ")
		if mErr != nil {
			return port.UnwireResult{}, mErr
		}
		outBytes = append(outBytes, '\n')
		if wErr := writeAtomicWithPerm(realTarget, outBytes, perm); wErr != nil {
			return port.UnwireResult{}, wErr
		}
		_ = os.Remove(bp)
		return port.UnwireResult{
			Host:            h,
			SettingsPath:    sp,
			RestoredBackup:  true,
			RestoredCommand: extractStatusLineCommand(b.Previous),
		}, nil
	}

	delete(doc, "statusLine")
	outBytes, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return port.UnwireResult{}, err
	}
	outBytes = append(outBytes, '\n')
	if err := writeAtomicWithPerm(realTarget, outBytes, perm); err != nil {
		return port.UnwireResult{}, err
	}
	return port.UnwireResult{
		Host:         h,
		SettingsPath: sp,
	}, nil
}

func hostBinaries(host string) []string {
	if ch, ok := commandHosts[host]; ok {
		return ch.binaries
	}
	switch host {
	case "claude":
		return []string{"claude"}
	case "agy":
		return []string{"agy", "antigravity"}
	case "pi":
		return []string{"pi"}
	case "codex":
		return []string{"codex"}
	default:
		return nil
	}
}

func (s *JSONSettingsStore) detectHost(settingsPath string, binaries ...string) bool {
	if settingsPath != "" {
		if _, err := os.Stat(settingsPath); err == nil {
			return true
		}
		if dir := filepath.Dir(settingsPath); dir != "" && dir != "." {
			if info, err := os.Stat(dir); err == nil && info.IsDir() {
				return true
			}
		}
	}
	return s.hasBinaryInPath(binaries...)
}

func (s *JSONSettingsStore) hasBinaryInPath(names ...string) bool {
	pathEnv := s.envVal("PATH")
	if strings.TrimSpace(pathEnv) == "" || len(names) == 0 {
		return false
	}
	exts := []string{""}
	if runtime.GOOS == "windows" {
		exts = []string{"", ".exe", ".cmd", ".bat"}
	}
	for _, dir := range filepath.SplitList(pathEnv) {
		if strings.TrimSpace(dir) == "" {
			continue
		}
		for _, name := range names {
			for _, ext := range exts {
				cand := filepath.Join(dir, name+ext)
				info, err := os.Stat(cand)
				if err != nil || info.IsDir() {
					continue
				}
				if runtime.GOOS == "windows" || info.Mode().Perm()&0o111 != 0 {
					return true
				}
			}
		}
	}
	return false
}

func formatRenderCommand(binaryPath, host string) string {
	bin := strings.TrimSpace(binaryPath)
	if runtime.GOOS == "windows" {
		if strings.ContainsAny(bin, " \t&()^") {
			return fmt.Sprintf(`"%s" render --host %s`, bin, host)
		}
		return fmt.Sprintf("%s render --host %s", bin, host)
	}
	if strings.ContainsAny(bin, " \t'\"$&()|;<>?*") {
		escaped := "'" + strings.ReplaceAll(bin, "'", `'\''`) + "'"
		return fmt.Sprintf("%s render --host %s", escaped, host)
	}
	return fmt.Sprintf("%s render --host %s", bin, host)
}

// isAgentHUDCommand reports whether cmd runs the agent-hud program. The program is what counts,
// and only in command position: agent-hud (agent-hud.exe on Windows), bare or as a path, in any
// case, quoted or not, with or without an npm version (npx agent-hud@1.2.3), at the head of a
// command; behind the words a shell or a launcher puts in front of the program (NAME=value
// assignments; command, exec, env, nohup, xargs, time, sudo, doas, nice, npx and timeout with
// their options); behind a control operator (a pipeline, a list, a subshell, a new line); or in
// the body of a shell's -c option (sh -c 'agent-hud …'), which is judged as a line of its own.
//
// Everything else that carries the letters is somebody else's, and is left alone like any third
// party's line: the program with the letters as an argument or a label (my-status --label agent-hud,
// echo "agent-hud" | my-status, which agent-hud, find . -name agent-hud), the letters as a
// redirection target (echo > agent-hud), a function definition (agent-hud() { … }), the letters
// inside a longer name (a plug-in under /opt/agent-hud-plugins/, agent-hud-statusline.js, a program
// in a directory called agent-hud, an agent-hudify), and a launcher that is not in the list or does
// not hand its arguments to a program (command -v, ssh, env -S, npx -c). So is a line that cannot
// be split with confidence: an unterminated quote or $(…), a here-document (<<), arithmetic
// ((…)). Command substitution and alias bodies are not followed either. Such a line is protected
// like any third party's: wire refuses it without --replace and backs it up with it, and unwire
// brings it back. It used to be enough for the word to be delimited by whitespace or a quote
// anywhere in the line, which took a third party's argument for agent-hud's own: wire overwrote it
// without a backup and unwire deleted it. When in doubt, the line is the third party's.
func isAgentHUDCommand(cmd string) bool {
	words, ok := splitShellWords(cmd)
	if !ok {
		return false
	}
	return runsAgentHUD(words)
}

// runsAgentHUD reports whether any of the commands spelled by words runs agent-hud. The words of a
// line form one command each between control operators; a redirection operator stays inside its
// command.
func runsAgentHUD(words []shellWord) bool {
	start := 0
	for i := 0; i <= len(words); i++ {
		if i == len(words) || words[i].kind == opControl {
			segment := words[start:i]
			if i < len(words) && words[i].text == "(" && len(segment) == 1 {
				// NAME() { … } defines a function; nothing in the definition runs.
				return false
			}
			if commandRunsAgentHUD(segment) {
				return true
			}
			start = i + 1
		}
	}
	return false
}

// commandRunsAgentHUD reports whether the one command spelled by words (no control operator) runs
// agent-hud. The words are read from the left: redirections, assignments and launchers are stepped
// over, and the first word that is none of them is the program, so anything else ends the search —
// a third party's line never reaches agent-hud through its arguments.
func commandRunsAgentHUD(words []shellWord) bool {
	for i := 0; i < len(words); {
		w := words[i]
		switch {
		case w.kind == opRedirect:
			i += 2 // the operator and its target; a missing target ends the command
		case isIONumber(words, i):
			i++ // 2>&1: the number belongs to the redirection that follows
		case !w.leadQuoted && isEnvAssignment(w.text):
			i++
		case isAgentHUDProgram(w.text):
			return true
		case isShell(w.text):
			body, ok := shellBody(words[i:])
			return ok && isAgentHUDCommand(body)
		case isLauncher(w.text):
			i += launcherOffset(w.text, words[i:])
		default:
			return false
		}
	}
	return false
}

// isShell reports whether word is a shell, whose -c option carries the command to run as one body.
func isShell(word string) bool {
	switch programBase(word) {
	case "sh", "bash", "zsh", "dash", "ksh":
		return true
	}
	return false
}

// shellBody returns the body of the -c option among words (the shell first): the word after -c,
// also when -c is one letter of a cluster such as -lc. ok is false when the shell is given no
// body: it then runs a script file, or nothing.
func shellBody(words []shellWord) (string, bool) {
	for i := 1; i < len(words); i++ {
		w := words[i]
		if w.kind != opWord || w.leadQuoted || !strings.HasPrefix(w.text, "-") {
			return "", false // the script file
		}
		switch {
		case w.text == "-o" || w.text == "-O" || w.text == "+o" || w.text == "--rcfile" || w.text == "--init-file":
			i++ // the option's value
		case !strings.HasPrefix(w.text, "--") && strings.Contains(w.text[1:], "c"):
			if i+1 < len(words) {
				return words[i+1].text, true
			}
			return "", false
		}
	}
	return "", false
}

// launcherSpec describes a program that runs another program named on its own command line: the
// options that take the next word as their value (so that it is not taken for the program), and
// how many words stand between the options and the program (timeout DURATION PROGRAM).
type launcherSpec struct {
	values []string
	lead   int
}

// launcherValues are the value-taking options of the launchers in launcherSpecs. sudo's include
// -e (edit a file) and -l (list privileges), which never run the word that follows; doas shares
// the table, its options being a subset with the same letters.
var (
	envValues     = []string{"-u", "--unset", "-C", "--chdir", "-S", "--split-string"}
	xargsValues   = []string{"-I", "-J", "-n", "--max-args", "-d", "--delimiter", "-E", "-e", "-R", "-s", "--max-chars", "-S", "-L", "--max-lines", "-P", "--max-procs", "-a", "--arg-file", "-f", "--file"}
	sudoValues    = []string{"-u", "--user", "-g", "--group", "-h", "--host", "-p", "--prompt", "-C", "--close-from", "-D", "--chdir", "-R", "--chroot", "-r", "--role", "-t", "--type", "-T", "--timeout", "-U", "--other-user", "-a", "--auth-type", "-e", "--edit", "-l", "--list"}
	launcherSpecs = map[string]launcherSpec{
		"command": {values: []string{"-v", "-V"}}, // -v and -V only look the name up; nothing runs
		"exec":    {values: []string{"-a"}},
		"env":     {values: envValues},
		"nohup":   {},
		"xargs":   {values: xargsValues},
		"time":    {values: []string{"-f", "--format", "-o", "--output"}},
		"sudo":    {values: sudoValues},
		"doas":    {values: sudoValues},
		"nice":    {values: []string{"-n", "--adjustment"}},
		"npx":     {values: []string{"-p", "--package", "-c", "--call", "-w", "--workspace", "--node-options"}},
		"timeout": {values: []string{"-s", "--signal", "-k", "--kill-after"}, lead: 1},
	}
)

// isLauncher reports whether word is one of the launchers in launcherSpecs, by its base name.
func isLauncher(word string) bool {
	_, ok := launcherSpecs[programBase(word)]
	return ok
}

// launcherOffset reports how many words the launcher and everything it puts in front of the
// program occupy in rest (the launcher first). An option is a word starting with '-', up to the
// `--` marker; the value of a value-taking option is one more word, as is timeout's duration.
// The word after all that is the program.
func launcherOffset(launcher string, rest []shellWord) int {
	spec := launcherSpecs[programBase(launcher)]
	n := 1
	for n < len(rest) {
		w := rest[n]
		if w.kind != opWord || w.leadQuoted || !strings.HasPrefix(w.text, "-") {
			break
		}
		n++
		if w.text == "--" {
			break
		}
		if optionTakesValue(spec.values, w.text) {
			n++
		}
	}
	return n + spec.lead
}

// optionTakesValue reports whether option is one of the launcher's value-taking options in its
// separate form (-u USER). The glued form (--user=neo) carries its value in the same word.
func optionTakesValue(values []string, option string) bool {
	if strings.Contains(option, "=") {
		return false
	}
	for _, v := range values {
		if v == option {
			return true
		}
	}
	return false
}

// isIONumber reports whether word i is the file-descriptor number of the redirection after it
// (2>&1, 2>/dev/null), which belongs to the redirection rather than to the command.
func isIONumber(words []shellWord, i int) bool {
	w := words[i]
	if w.kind != opWord || w.leadQuoted || w.text == "" || i+1 >= len(words) || words[i+1].kind != opRedirect {
		return false
	}
	for j := 0; j < len(w.text); j++ {
		if w.text[j] < '0' || w.text[j] > '9' {
			return false
		}
	}
	return true
}

// programBase returns the file name of word (the part after the last path separator), lower-cased.
func programBase(word string) string {
	name := strings.ToLower(word)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// isAgentHUDProgram reports whether word names the agent-hud program as a whole: agent-hud, or
// agent-hud.exe on Windows, bare or as a path, in any case, quoted or not, followed by an npm
// package version (@1.2.3). A longer name is not it, and neither is a path that merely passes
// through a directory called agent-hud.
func isAgentHUDProgram(word string) bool {
	name := programBase(word)
	if at := strings.IndexByte(name, '@'); at > 0 {
		name = name[:at]
	}
	name = strings.TrimSuffix(name, ".exe")
	return name == "agent-hud"
}

// isEnvAssignment reports whether word is a NAME=value assignment, which the shell applies to the
// command that follows instead of running it.
func isEnvAssignment(word string) bool {
	eq := strings.IndexByte(word, '=')
	if eq <= 0 {
		return false
	}
	for i := 0; i < eq; i++ {
		c := word[i]
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// shellOp kinds a word of a shell line: a word, a control operator (which ends one command and
// starts another), or a redirection operator (which stays inside its command).
type shellOp uint8

const (
	opWord shellOp = iota
	opControl
	opRedirect
)

// shellWord is one word of a shell line: its text with the quotes removed, whether it began with
// a quote character, and its kind. A word that begins with a quote (leadQuoted) is never an
// assignment or an option; a quote later in the word (FOO="bar baz") does not make it one. An
// operator has text set to its spelling.
type shellWord struct {
	text       string
	leadQuoted bool
	kind       shellOp
}

// shellOperators are the operators outside quotes, each longest first so that `&&` is not read as
// `&` `&` and `2>&1` as `2>` `&` `1`.
var shellOperators = []struct {
	text string
	kind shellOp
}{
	{"&&", opControl}, {"||", opControl}, {";;", opControl}, {"|&", opControl},
	{"|", opControl}, {"&", opControl}, {";", opControl}, {"(", opControl}, {")", opControl}, {"\n", opControl},
	{"&>>", opRedirect}, {"&>", opRedirect}, {">>", opRedirect}, {">|", opRedirect}, {">&", opRedirect},
	{">", opRedirect}, {"<<<", opRedirect}, {"<<-", opRedirect}, {"<<", opRedirect}, {"<&", opRedirect}, {"<>", opRedirect},
	{"<", opRedirect},
}

// splitShellWords splits a shell line into words. Quotes group characters into one word and are
// removed; outside quotes a backslash escapes the next character — except inside a Windows path
// (a word that starts with a drive letter and a colon), where the backslashes are path separators.
// An operator outside quotes is a word of its own, also in the middle of a word (agent-hud;). A
// command substitution $(…) or `…` is kept as part of the word it sits in and is not looked into,
// and a comment (# at the start of a word) runs to the end of its line. ok is false when the line
// cannot be split with confidence: an unterminated quote or $(…), a here-document (<<), or
// arithmetic ((…)). A backtick that nothing closes is a plain character of its word: wire itself
// spells a binary path that contains one unquoted (formatRenderCommand does not quote it), and the
// shell could not run such a line anyway, so no third party's program hides behind it.
func splitShellWords(line string) ([]shellWord, bool) {
	var out []shellWord
	var cur strings.Builder
	leadQuoted := false
	hasWord := false
	wordStart := 0
	flushWord := func() {
		if hasWord {
			out = append(out, shellWord{text: cur.String(), leadQuoted: leadQuoted})
		}
		cur.Reset()
		leadQuoted = false
		hasWord = false
	}
	for i := 0; i < len(line); {
		c := line[i]
		switch {
		case c == ' ' || c == '\t':
			flushWord()
			i++
			wordStart = i
		case c == '#' && !hasWord && (i == 0 || isShellSpace(line[i-1])):
			for i < len(line) && line[i] != '\n' {
				i++
			}
		case c == '\\' && i+1 < len(line):
			if windowsDriveWord(strings.TrimLeft(line[wordStart:], `'"`)) {
				cur.WriteByte(c) // a path separator
				hasWord = true
				i++
				continue
			}
			cur.WriteByte(line[i+1])
			hasWord = true
			i += 2
		case c == '\'' || c == '"':
			if !hasWord {
				leadQuoted = true
			}
			body, next, ok := quotedText(line, i)
			if !ok {
				return nil, false
			}
			cur.WriteString(body)
			hasWord = true
			i = next
		case c == '$' && i+1 < len(line) && line[i+1] == '(':
			next, ok := substitutionEnd(line, i+1)
			if !ok {
				return nil, false
			}
			cur.WriteString(line[i:next])
			hasWord = true
			i = next
		case c == '`':
			if next, ok := backtickEnd(line, i); ok {
				cur.WriteString(line[i:next])
				hasWord = true
				i = next
				continue
			}
			// Nothing closes it: a path separator like any other character (see the comment above).
			cur.WriteByte(c)
			hasWord = true
			i++
		default:
			if strings.HasPrefix(line[i:], "((") {
				return nil, false // arithmetic: ((1 + 1)) runs nothing, and its body is not words
			}
			text, kind := leadingOperator(line[i:])
			if text != "" {
				if text == "<<" || text == "<<-" {
					return nil, false // here-document: its body is lines, not words
				}
				flushWord()
				out = append(out, shellWord{text: text, kind: kind})
				i += len(text)
				wordStart = i
				continue
			}
			cur.WriteByte(c)
			hasWord = true
			i++
		}
	}
	flushWord()
	return out, true
}

// isShellSpace reports whether c separates words in a shell line: blank, tab or line break. A
// carriage return is none: the shell takes it for an ordinary character, and wire spells a binary
// path that contains one unquoted.
func isShellSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n'
}

// leadingOperator returns the longest operator that s starts with, and its kind, or "".
func leadingOperator(s string) (string, shellOp) {
	for _, op := range shellOperators {
		if strings.HasPrefix(s, op.text) {
			return op.text, op.kind
		}
	}
	return "", opWord
}

// quotedText returns the text of the quote that starts at line[i], the quote characters removed,
// and the index behind its closing quote. Inside double quotes a backslash escapes only a double
// quote, a backslash, a dollar, a backtick or a newline (the POSIX rule); every other backslash is
// a literal character, which keeps C:\Users\… a path. ok is false when the quote is unterminated.
func quotedText(line string, i int) (string, int, bool) {
	quote := line[i]
	var body strings.Builder
	for j := i + 1; j < len(line); j++ {
		if quote == '"' && line[j] == '\\' && j+1 < len(line) && escapesInDoubleQuotes(line[j+1]) {
			j++
			body.WriteByte(line[j])
			continue
		}
		if line[j] == quote {
			return body.String(), j + 1, true
		}
		body.WriteByte(line[j])
	}
	return "", 0, false
}

// escapesInDoubleQuotes reports whether a backslash in front of c inside double quotes escapes c.
func escapesInDoubleQuotes(c byte) bool {
	switch c {
	case '"', '\\', '$', '`', '\n':
		return true
	}
	return false
}

// substitutionEnd returns the index behind the closing parenthesis of the $(…) whose opening
// parenthesis is at line[i], or ok=false when it is unterminated. The body is not interpreted:
// quotes, backticks and nested parentheses are stepped over.
func substitutionEnd(line string, i int) (int, bool) {
	depth := 0
	for j := i; j < len(line); {
		switch line[j] {
		case '(':
			depth++
			j++
		case ')':
			depth--
			j++
			if depth == 0 {
				return j, true
			}
		case '\'', '"':
			_, next, ok := quotedText(line, j)
			if !ok {
				return 0, false
			}
			j = next
		case '\\':
			j += 2
		case '`':
			next, ok := backtickEnd(line, j)
			if !ok {
				return 0, false
			}
			j = next
		default:
			j++
		}
	}
	return 0, false
}

// backtickEnd returns the index behind the closing backtick of the `…` that starts at line[i], or
// ok=false when it is unterminated. A backslash inside escapes the next character.
func backtickEnd(line string, i int) (int, bool) {
	for j := i + 1; j < len(line); j++ {
		switch line[j] {
		case '\\':
			j++
		case '`':
			return j + 1, true
		}
	}
	return 0, false
}

// windowsDriveWord reports whether s starts a Windows path word: a drive letter, a colon and a
// backslash (C:\…), so that the backslashes in it are not taken for escapes.
func windowsDriveWord(s string) bool {
	return len(s) >= 3 && isASCLetter(s[0]) && s[1] == ':' && s[2] == '\\'
}

func isASCLetter(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

func extractStatusLineCommand(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var obj struct {
		Command string `json:"command"`
	}
	if json.Unmarshal(raw, &obj) == nil {
		return strings.TrimSpace(obj.Command)
	}
	return ""
}

func parseSettingsObject(raw []byte) (map[string]json.RawMessage, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc == nil {
		doc = make(map[string]json.RawMessage)
	}
	return doc, nil
}

func resolveTargetAndPerm(path string) (string, os.FileMode, error) {
	perm := os.FileMode(0o600)
	if _, err := os.Lstat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return path, perm, nil
		}
		return "", 0, err
	}
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return path, perm, nil
	}
	if fi, sErr := os.Stat(resolved); sErr == nil {
		if p := fi.Mode().Perm(); p != 0 {
			perm = p
		}
	}
	return resolved, perm, nil
}

func writeBackup(path string, b statusLineBackup) error {
	encoded, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	return writeAtomicWithPerm(path, encoded, 0o600)
}

// readStatusLineBackup returns the backup of the settings file at target for host, which is to be
// restored over current, the document as it is now (still carrying agent-hud's command). ok is
// false when there is none to restore; a record that is on disk but not usable is not an error,
// the entry is then removed without a restore (as it always was when the record was unreadable).
//
// The target-keyed record is read first. A record that names ANOTHER target is not ours — the host
// may read several settings directories, each with its own backup — and is left alone. Only when
// no target-keyed record exists is the legacy per-host record considered, which was written by
// earlier builds without a target: since it may belong to another config directory of the same
// host, it is restored only on the witness this record format allows — the current statusLine is
// exactly what wire writes for agent-hud (these records hold the previous statusLine value only,
// never the whole document, so nothing else of the file can bear witness). After such a restore
// the legacy file is removed.
func (s *JSONSettingsStore) readStatusLineBackup(host, target string, current []byte) (string, statusLineBackup, bool) {
	key := backupTargetKey(target)
	if raw, err := os.ReadFile(s.backupPath(host, target)); err == nil {
		var b statusLineBackup
		if json.Unmarshal(raw, &b) == nil && b.HadPrevious && len(b.Previous) > 0 && b.SettingsPath == key {
			return s.backupPath(host, target), b, true
		}
		return "", statusLineBackup{}, false
	}
	bp := s.legacyBackupPath(host)
	raw, err := os.ReadFile(bp)
	if err != nil {
		return "", statusLineBackup{}, false
	}
	var b statusLineBackup
	if json.Unmarshal(raw, &b) != nil || !b.HadPrevious || len(b.Previous) == 0 {
		return "", statusLineBackup{}, false
	}
	// A legacy record that happens to carry a target must match it like a keyed record does.
	if b.SettingsPath != "" && b.SettingsPath != key {
		return "", statusLineBackup{}, false
	}
	if !statusLineStillWiresAgentHUD(host, current) {
		return "", statusLineBackup{}, false
	}
	return bp, b, true
}

// statusLineStillWiresAgentHUD reports whether the statusLine member of a claude/agy settings
// document is exactly the object agent-hud writes for host: the entry wire put in, unchanged
// since. It is the one witness a legacy record — which holds only the previous statusLine value —
// can be held to before it is restored.
func statusLineStillWiresAgentHUD(host string, current []byte) bool {
	doc, err := parseSettingsObjectLoose(current)
	if err != nil {
		return false
	}
	curCmd := extractStatusLineCommand(doc["statusLine"])
	if !isAgentHUDCommand(curCmd) {
		return false
	}
	wired, err := json.Marshal(claudeStatusLine(host, curCmd))
	if err != nil {
		return false
	}
	// Compared as decoded JSON: wire writes the object indented, the document may have been
	// re-spelled since without a change of value.
	var a, b any
	if json.Unmarshal(doc["statusLine"], &a) != nil || json.Unmarshal(wired, &b) != nil {
		return false
	}
	return reflect.DeepEqual(a, b)
}

// claudeStatusLine is the statusLine object agent-hud writes for a claude/agy host.
func claudeStatusLine(host, cmdStr string) map[string]any {
	if host == "agy" {
		return map[string]any{
			"type":               "command",
			"command":            cmdStr,
			"enabled":            true,
			"stack_with_default": false,
		}
	}
	return map[string]any{
		"type":    "command",
		"command": cmdStr,
	}
}

func writeAtomicWithPerm(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil { // #nosec G703 -- the directory of the user's own settings or backup file, which agent-hud edits by design
		return err
	}
	tmp, err := os.CreateTemp(dir, ".agent-hud-settings-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName) // #nosec G703 -- the temporary file this function created a moment ago
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil { // #nosec G703 -- the user's own settings or backup file, which agent-hud edits by design
		return err
	}
	cleanup = false
	return nil
}
