package update

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	maxArchiveEntries       = 128
	maxArchiveExpandedBytes = 64 << 20 // 64 MiB (+1 sentinel)
	versionProbeTimeout     = 5 * time.Second
	versionProbeMaxBytes    = 1024
	postApplyTimeout        = 10 * time.Second
)

var reVersionLine = regexp.MustCompile(`agent-hud\s+(v?[0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.-]+)?(?:\+[0-9A-Za-z.-]+)?)(?:\s|$)`)

// VerifierOption configures StdlibArchiveVerifier.
type VerifierOption func(*StdlibArchiveVerifier)

// WithVersionProbeFn injects a custom --version probe function for tests.
func WithVersionProbeFn(fn func(ctx context.Context, binPath string) (string, error)) VerifierOption {
	return func(v *StdlibArchiveVerifier) { v.versionProbeFn = fn }
}

// StdlibArchiveVerifier implements port.ArchiveVerifier using only Go standard library codecs.
type StdlibArchiveVerifier struct {
	versionProbeFn func(ctx context.Context, binPath string) (string, error)
}

var _ port.ArchiveVerifier = (*StdlibArchiveVerifier)(nil)

// NewArchiveVerifier constructs a StdlibArchiveVerifier enforcing all four security gates.
func NewArchiveVerifier(opts ...VerifierOption) *StdlibArchiveVerifier {
	v := &StdlibArchiveVerifier{
		versionProbeFn: defaultVersionProbe,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(v)
		}
	}
	if v.versionProbeFn == nil {
		v.versionProbeFn = defaultVersionProbe
	}
	return v
}

func defaultVersionProbe(ctx context.Context, binPath string) (string, error) {
	pctx, cancel := context.WithTimeout(ctx, versionProbeTimeout)
	defer cancel()
	cmd := exec.CommandContext(pctx, binPath, "--version")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	raw, _ := io.ReadAll(io.LimitReader(stdout, versionProbeMaxBytes))
	if wErr := cmd.Wait(); wErr != nil {
		return "", wErr
	}
	return strings.TrimSpace(string(raw)), nil
}

func sanitizeArchiveEntryName(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, 0) {
		return "", errors.New("empty or NUL archive entry name")
	}
	if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, `\`) {
		return "", fmt.Errorf("absolute archive entry %q forbidden", raw)
	}
	// Reject Windows drive letters like C:...
	if len(raw) >= 2 && ((raw[0] >= 'A' && raw[0] <= 'Z') || (raw[0] >= 'a' && raw[0] <= 'z')) && raw[1] == ':' {
		return "", fmt.Errorf("drive-prefixed archive entry %q forbidden", raw)
	}
	norm := strings.ReplaceAll(raw, `\`, "/")
	for _, seg := range strings.Split(norm, "/") {
		if seg == ".." {
			return "", fmt.Errorf("path traversal archive entry %q forbidden", raw)
		}
	}
	norm = strings.TrimPrefix(norm, "./")
	norm = strings.TrimSuffix(norm, "/")
	if norm == "" || norm == "." {
		return ".", nil
	}
	return norm, nil
}

func randomHex4Bytes() (string, error) {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// ExtractAndVerify extracts the single expected binary from a .tar.gz or .zip archive into StageDir,
// enforcing entry-count, expanded-size, symlink/hardlink/traversal, duplicate-target, secondary SHA-256,
// and post-gate --version verification.
func (v *StdlibArchiveVerifier) ExtractAndVerify(ctx context.Context, req port.ArchiveVerifyRequest) (string, error) {
	if v == nil {
		return "", errors.New("archive verifier unavailable")
	}
	wantSHA := strings.ToLower(strings.TrimSpace(req.ExpectedBinSHA256))
	if !isHex64Lower(wantSHA) {
		return "", errors.New("expected binary SHA-256 is missing or invalid")
	}
	if strings.TrimSpace(req.ArchivePath) == "" || strings.TrimSpace(req.StageDir) == "" {
		return "", errors.New("archivePath and stageDir are required")
	}
	goos := strings.ToLower(strings.TrimSpace(req.GOOS))
	if goos == "" {
		goos = runtime.GOOS
	}
	targetName := "agent-hud"
	stageExt := ".bin"
	if goos == "windows" {
		targetName = "agent-hud.exe"
		stageExt = ".exe"
	}

	if err := os.MkdirAll(req.StageDir, 0o700); err != nil {
		return "", err
	}
	r8, err := randomHex4Bytes()
	if err != nil {
		return "", err
	}
	stagedPath := filepath.Join(req.StageDir, fmt.Sprintf(".stage-%d-%d-%s%s", os.Getpid(), time.Now().Unix(), r8, stageExt))

	isZip := strings.HasSuffix(strings.ToLower(req.ArchivePath), ".zip")
	if !isZip {
		// Also sniff magic bytes in case extension was renamed to .arc!
		if hdr, rErr := readMagic4(req.ArchivePath); rErr == nil && bytes.Equal(hdr, []byte{'P', 'K', 0x03, 0x04}) {
			isZip = true
		}
	}

	var gotSHA string
	if isZip {
		gotSHA, err = extractFromZipStrict(req.ArchivePath, targetName, stagedPath)
	} else {
		gotSHA, err = extractFromTarGzStrict(req.ArchivePath, targetName, stagedPath)
	}
	if err != nil {
		_ = os.Remove(stagedPath)
		return "", err
	}
	if gotSHA != wantSHA {
		_ = os.Remove(stagedPath)
		return "", fmt.Errorf("extracted binary SHA-256 mismatch (expected=%s actual=%s)", wantSHA, gotSHA)
	}
	if runtime.GOOS != "windows" {
		if chErr := os.Chmod(stagedPath, 0o700); chErr != nil { //nolint:gosec // G302: staged executable binary requires owner execute bit after SHA-256 verification
			_ = os.Remove(stagedPath)
			return "", chErr
		}
	}

	// Gate 4: ONLY after all structural, size, and secondary SHA-256 gates pass, probe --version!
	verOut, pErr := v.versionProbeFn(ctx, stagedPath)
	if pErr != nil {
		_ = os.Remove(stagedPath)
		return "", fmt.Errorf("staged binary --version probe failed: %w", pErr)
	}
	if strings.TrimSpace(req.ExpectedVersion) != "" {
		m := reVersionLine.FindStringSubmatch(verOut)
		if len(m) < 2 {
			_ = os.Remove(stagedPath)
			return "", fmt.Errorf("staged binary --version output %q did not match expected format", verOut)
		}
		cmp, ok := semver.Compare(m[1], req.ExpectedVersion)
		if !ok || cmp != 0 {
			_ = os.Remove(stagedPath)
			return "", fmt.Errorf("staged binary version %q does not match expected %q", m[1], req.ExpectedVersion)
		}
	}

	return stagedPath, nil
}

func readMagic4(p string) ([]byte, error) {
	f, err := os.Open(p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	var buf [4]byte
	if _, err := io.ReadFull(f, buf[:]); err != nil {
		return nil, err
	}
	return buf[:], nil
}

func extractFromTarGzStrict(arcPath, targetName, stagedPath string) (string, error) {
	f, err := os.Open(arcPath)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()

	gz, err := gzip.NewReader(f)
	if err != nil {
		return "", fmt.Errorf("open gzip: %w", err)
	}
	defer func() { _ = gz.Close() }()

	tr := tar.NewReader(gz)
	entryCount := 0
	var totalExpanded int64
	foundTarget := false
	gotSHA := ""

	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read tar entry: %w", err)
		}
		entryCount++
		if entryCount > maxArchiveEntries {
			return "", fmt.Errorf("archive exceeds max entry limit (%d)", maxArchiveEntries)
		}
		if strings.ContainsRune(hdr.Name, '\\') {
			return "", fmt.Errorf("backslash in tar entry %q forbidden", hdr.Name)
		}
		cleanName, err := sanitizeArchiveEntryName(hdr.Name)
		if err != nil {
			return "", err
		}

		switch hdr.Typeflag {
		case tar.TypeDir:
			continue
		case tar.TypeReg:
			// Allowed regular file.
		default:
			// Reject TypeLink (hardlink), TypeSymlink, TypeChar, TypeBlock, TypeFifo, etc.
			return "", fmt.Errorf("disallowed tar entry type %d for %q", hdr.Typeflag, hdr.Name)
		}

		remBudget := (maxArchiveExpandedBytes + 1) - totalExpanded
		if remBudget <= 0 {
			return "", errors.New("archive expanded size exceeds 64 MiB limit")
		}

		if cleanName == targetName {
			if foundTarget {
				return "", fmt.Errorf("duplicate target binary entry %q in archive", targetName)
			}
			foundTarget = true
			outF, oErr := os.OpenFile(stagedPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if oErr != nil {
				return "", oErr
			}
			h := sha256.New()
			n, cErr := io.Copy(io.MultiWriter(outF, h), io.LimitReader(tr, remBudget))
			totalExpanded += n
			if cErr != nil {
				_ = outF.Close()
				return "", cErr
			}
			if totalExpanded > maxArchiveExpandedBytes {
				_ = outF.Close()
				return "", errors.New("archive expanded size exceeds 64 MiB limit")
			}
			if sErr := outF.Sync(); sErr != nil {
				_ = outF.Close()
				return "", sErr
			}
			if cErr := outF.Close(); cErr != nil {
				return "", cErr
			}
			gotSHA = hex.EncodeToString(h.Sum(nil))
		} else {
			n, cErr := io.Copy(io.Discard, io.LimitReader(tr, remBudget))
			totalExpanded += n
			if cErr != nil {
				return "", cErr
			}
			if totalExpanded > maxArchiveExpandedBytes {
				return "", errors.New("archive expanded size exceeds 64 MiB limit")
			}
		}
	}

	if !foundTarget {
		return "", fmt.Errorf("archive missing required binary %q", targetName)
	}
	return gotSHA, nil
}

func extractFromZipStrict(arcPath, targetName, stagedPath string) (string, error) {
	zr, err := zip.OpenReader(arcPath)
	if err != nil {
		return "", fmt.Errorf("open zip: %w", err)
	}
	defer func() { _ = zr.Close() }()

	if len(zr.File) > maxArchiveEntries {
		return "", fmt.Errorf("zip archive exceeds max entry limit (%d)", maxArchiveEntries)
	}

	var totalExpanded int64
	foundTarget := false
	gotSHA := ""

	for _, zf := range zr.File {
		cleanName, err := sanitizeArchiveEntryName(zf.Name)
		if err != nil {
			return "", err
		}
		mode := zf.Mode()
		if mode&os.ModeSymlink != 0 || mode&(os.ModeDevice|os.ModeCharDevice|os.ModeNamedPipe|os.ModeSocket) != 0 {
			return "", fmt.Errorf("disallowed zip entry mode for %q", zf.Name)
		}
		if zf.FileInfo().IsDir() {
			continue
		}

		rc, err := zf.Open()
		if err != nil {
			return "", err
		}
		remBudget := (maxArchiveExpandedBytes + 1) - totalExpanded
		if remBudget <= 0 {
			_ = rc.Close()
			return "", errors.New("zip expanded size exceeds 64 MiB limit")
		}

		if cleanName == targetName {
			if foundTarget {
				_ = rc.Close()
				return "", fmt.Errorf("duplicate target binary entry %q in zip", targetName)
			}
			foundTarget = true
			outF, oErr := os.OpenFile(stagedPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
			if oErr != nil {
				_ = rc.Close()
				return "", oErr
			}
			h := sha256.New()
			n, cErr := io.Copy(io.MultiWriter(outF, h), io.LimitReader(rc, remBudget))
			_ = rc.Close()
			totalExpanded += n
			if cErr != nil {
				_ = outF.Close()
				return "", cErr
			}
			if totalExpanded > maxArchiveExpandedBytes {
				_ = outF.Close()
				return "", errors.New("zip expanded size exceeds 64 MiB limit")
			}
			if sErr := outF.Sync(); sErr != nil {
				_ = outF.Close()
				return "", sErr
			}
			if cErr := outF.Close(); cErr != nil {
				return "", cErr
			}
			gotSHA = hex.EncodeToString(h.Sum(nil))
		} else {
			n, cErr := io.Copy(io.Discard, io.LimitReader(rc, remBudget))
			_ = rc.Close()
			totalExpanded += n
			if cErr != nil {
				return "", cErr
			}
			if totalExpanded > maxArchiveExpandedBytes {
				return "", errors.New("zip expanded size exceeds 64 MiB limit")
			}
		}
	}

	if !foundTarget {
		return "", fmt.Errorf("zip archive missing required binary %q", targetName)
	}
	return gotSHA, nil
}

// ExecPostApplyRunner implements port.PostApplyRunner by verifying target binary non-symlink + live SHA-256
// before spawning `<BinaryPath> update --post-apply ... --json`.
type ExecPostApplyRunner struct{}

var _ port.PostApplyRunner = (*ExecPostApplyRunner)(nil)

// NewPostApplyRunner constructs an ExecPostApplyRunner.
func NewPostApplyRunner() *ExecPostApplyRunner {
	return &ExecPostApplyRunner{}
}

// RunPostApply verifies BinaryPath is a regular non-symlink whose live SHA-256 equals ExpectedSHA256,
// then runs Stage 3 post-apply reconciliation and parses its JSON report.
func (r *ExecPostApplyRunner) RunPostApply(ctx context.Context, req port.PostApplyRunRequest) ([]port.PostApplyAction, error) {
	if strings.TrimSpace(req.BinaryPath) == "" {
		return nil, errors.New("post-apply binary path is empty")
	}
	wantSHA := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if !isHex64Lower(wantSHA) {
		return nil, errors.New("post-apply expected SHA-256 is invalid")
	}
	fi, err := os.Lstat(req.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("stat post-apply binary: %w", err)
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, errors.New("refusing to execute symlink or non-regular post-apply binary")
	}
	rawBytes, err := os.ReadFile(req.BinaryPath)
	if err != nil {
		return nil, fmt.Errorf("read post-apply binary: %w", err)
	}
	sum := sha256.Sum256(rawBytes)
	liveSHA := hex.EncodeToString(sum[:])
	if liveSHA != wantSHA {
		return nil, fmt.Errorf("post-apply binary SHA-256 drifted (expected=%s actual=%s)", wantSHA, liveSHA)
	}

	runCtx, cancel := context.WithTimeout(ctx, postApplyTimeout)
	defer cancel()

	args := []string{
		"update", "--post-apply",
		"--expected-version", req.ExpectedVersion,
		"--expected-sha256", wantSHA,
		"--json",
	}
	if strings.TrimSpace(req.FromVersion) != "" {
		args = append(args, "--from-version", req.FromVersion)
	}
	cmd := exec.CommandContext(runCtx, req.BinaryPath, args...)
	if len(req.Env) > 0 {
		envList := make([]string, 0, len(req.Env))
		for k, v := range req.Env {
			envList = append(envList, k+"="+v)
		}
		cmd.Env = envList
	}
	out, execErr := cmd.Output()
	var rep port.UpdateReport
	if uErr := json.Unmarshal(bytes.TrimSpace(out), &rep); uErr == nil {
		if execErr != nil {
			return rep.PostApplyActions, fmt.Errorf("post-apply exited with error: %w", execErr)
		}
		return rep.PostApplyActions, nil
	}
	if execErr != nil {
		return nil, fmt.Errorf("post-apply exec failed: %w", execErr)
	}
	return nil, errors.New("post-apply returned invalid JSON output")
}
