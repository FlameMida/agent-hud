package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/FlameMida/agent-hud/internal/domain/semver"
	"github.com/FlameMida/agent-hud/internal/port"
)

const (
	// DefaultGitHubBaseURL is the official GitHub repository base anchored for release discovery and checksums.
	DefaultGitHubBaseURL = "https://github.com/FlameMida/agent-hud"

	maxChecksumsBytes   = 1 << 20  // 1 MiB strict cap (+1 sentinel)
	maxArchiveBodyBytes = 64 << 20 // 64 MiB strict cap (+1 sentinel)
	maxRedirectHops     = 5

	latestTimeout    = 10 * time.Second
	checksumsTimeout = 15 * time.Second
	downloadTimeout  = 45 * time.Second
)

// DefaultOfficialHosts lists the exact 5 official GitHub release hosts allowed for checksums.txt.
var DefaultOfficialHosts = []string{
	"github.com",
	"objects.githubusercontent.com",
	"release-assets.githubusercontent.com",
	"github-releases.githubusercontent.com",
	"raw.githubusercontent.com",
}

// FetcherOption configures HTTPFetcher.
type FetcherOption func(*HTTPFetcher)

// WithBaseURL overrides the official GitHub repository URL (intended for tests).
func WithBaseURL(u string) FetcherOption {
	return func(f *HTTPFetcher) { f.baseURL = strings.TrimRight(strings.TrimSpace(u), "/") }
}

// WithAllowedHosts replaces the strict official redirect host allowlist (intended for tests).
func WithAllowedHosts(hosts ...string) FetcherOption {
	return func(f *HTTPFetcher) {
		f.allowedHosts = make(map[string]struct{}, len(hosts))
		for _, h := range hosts {
			if lh := strings.ToLower(strings.TrimSpace(h)); lh != "" {
				f.allowedHosts[lh] = struct{}{}
			}
		}
	}
}

// WithAllowHTTPForTest allows http:// and ephemeral ports strictly for local httptest servers.
func WithAllowHTTPForTest(allow bool) FetcherOption {
	return func(f *HTTPFetcher) { f.allowHTTPTest = allow }
}

// WithHTTPClient injects a custom HTTP client (its transport is preserved; redirect policies are enforced per-call).
func WithHTTPClient(c *http.Client) FetcherOption {
	return func(f *HTTPFetcher) { f.client = c }
}

// HTTPFetcher implements port.ReleaseFetcher with GitHub-anchored trust, strict host allowlists,
// sensitive-header stripping on redirect, N+1 sentinel overflow rejection, and mirror fallback.
type HTTPFetcher struct {
	baseURL       string
	allowedHosts  map[string]struct{}
	allowHTTPTest bool
	client        *http.Client
}

var _ port.ReleaseFetcher = (*HTTPFetcher)(nil)

// NewHTTPFetcher constructs a GitHub-anchored ReleaseFetcher.
func NewHTTPFetcher(opts ...FetcherOption) *HTTPFetcher {
	allowed := make(map[string]struct{}, len(DefaultOfficialHosts))
	for _, h := range DefaultOfficialHosts {
		allowed[h] = struct{}{}
	}
	f := &HTTPFetcher{
		baseURL:      DefaultGitHubBaseURL,
		allowedHosts: allowed,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(f)
		}
	}
	if f.client == nil {
		f.client = &http.Client{}
	}
	return f
}

func (f *HTTPFetcher) validateURL(u *url.URL, checkOfficialAllowlist bool) error {
	if u == nil {
		return errors.New("empty URL")
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "https" && (!f.allowHTTPTest || scheme != "http") {
		return fmt.Errorf("disallowed URL scheme %q", u.Scheme)
	}
	if u.User != nil {
		return errors.New("URL userinfo is forbidden")
	}
	if !f.allowHTTPTest {
		if portStr := u.Port(); portStr != "" && portStr != "443" {
			return fmt.Errorf("non-default HTTPS port %q is forbidden", portStr)
		}
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("URL hostname is empty")
	}
	if checkOfficialAllowlist {
		if _, ok := f.allowedHosts[host]; !ok {
			return fmt.Errorf("host %q not in official allowlist", host)
		}
	}
	return nil
}

func stripSensitiveRedirectHeaders(req *http.Request) {
	if req == nil {
		return
	}
	req.Header.Del("Authorization")
	req.Header.Del("Cookie")
	req.Header.Del("Proxy-Authorization")
}

func (f *HTTPFetcher) cloneClient(timeout time.Duration, checkRedirect func(req *http.Request, via []*http.Request) error) *http.Client {
	c := *f.client
	c.Timeout = timeout
	c.CheckRedirect = checkRedirect
	return &c
}

// ResolveLatestTag resolves the latest stable GitHub release tag via /releases/latest 3xx Location header.
func (f *HTTPFetcher) ResolveLatestTag(ctx context.Context) (string, error) {
	if f == nil {
		return "", errors.New("release fetcher unavailable")
	}
	baseParsed, err := url.Parse(f.baseURL)
	if err != nil {
		return "", fmt.Errorf("invalid base URL: %w", err)
	}
	if err := f.validateURL(baseParsed, true); err != nil {
		return "", err
	}

	latestURL := f.baseURL + "/releases/latest"
	reqCtx, cancel := context.WithTimeout(ctx, latestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, latestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "agent-hud-updater/2")

	client := f.cloneClient(latestTimeout, func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	})
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("releases/latest expected 3xx redirect, got HTTP %d", resp.StatusCode)
	}
	locRaw := strings.TrimSpace(resp.Header.Get("Location"))
	if locRaw == "" {
		return "", errors.New("releases/latest redirect missing Location header")
	}
	locURL, err := baseParsed.Parse(locRaw)
	if err != nil {
		return "", fmt.Errorf("parse Location URL: %w", err)
	}
	if err := f.validateURL(locURL, false); err != nil {
		return "", err
	}
	if !strings.EqualFold(locURL.Hostname(), baseParsed.Hostname()) {
		return "", fmt.Errorf("releases/latest redirected to unexpected host %q", locURL.Hostname())
	}

	expectedPrefix := strings.TrimRight(baseParsed.Path, "/") + "/releases/tag/"
	if !strings.HasPrefix(locURL.Path, expectedPrefix) {
		return "", fmt.Errorf("releases/latest redirect path %q does not match releases/tag/", locURL.Path)
	}
	tag := strings.TrimPrefix(locURL.Path, expectedPrefix)
	if strings.Contains(tag, "/") || !semver.IsStableTag(tag) {
		return "", fmt.Errorf("releases/latest tag %q is not a stable vX.Y.Z release", tag)
	}
	return tag, nil
}

// FetchChecksums downloads and strictly parses checksums.txt exclusively from the 5-host official allowlist.
func (f *HTTPFetcher) FetchChecksums(ctx context.Context, tag string) (map[string]string, error) {
	if f == nil {
		return nil, errors.New("release fetcher unavailable")
	}
	if !semver.IsStableTag(tag) {
		return nil, fmt.Errorf("invalid release tag %q", tag)
	}
	targetURL := fmt.Sprintf("%s/releases/download/%s/checksums.txt", f.baseURL, tag)
	parsed, err := url.Parse(targetURL)
	if err != nil {
		return nil, err
	}
	if err := f.validateURL(parsed, true); err != nil {
		return nil, err
	}

	reqCtx, cancel := context.WithTimeout(ctx, checksumsTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "agent-hud-updater/2")

	client := f.cloneClient(checksumsTimeout, func(nextReq *http.Request, via []*http.Request) error {
		if len(via) > maxRedirectHops {
			return fmt.Errorf("checksums redirect limit exceeded (>%d)", maxRedirectHops)
		}
		if err := f.validateURL(nextReq.URL, true); err != nil {
			return err
		}
		stripSensitiveRedirectHeaders(nextReq)
		return nil
	})

	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("checksums.txt returned HTTP %d", resp.StatusCode)
	}

	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxChecksumsBytes+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxChecksumsBytes {
		return nil, errors.New("checksums.txt exceeds 1 MiB safety limit")
	}
	return parseChecksumsStrict(string(raw))
}

func isHex64Lower(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

func parseChecksumsStrict(text string) (map[string]string, error) {
	out := make(map[string]string)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(strings.TrimSuffix(line, "\r"))
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("invalid checksums.txt line format")
		}
		digest := strings.ToLower(fields[0])
		if !isHex64Lower(digest) {
			return nil, fmt.Errorf("invalid SHA-256 digest in checksums.txt")
		}
		name := strings.TrimPrefix(fields[1], "*")
		name = strings.TrimPrefix(name, "./")
		if name == "" || strings.ContainsAny(name, `/\`) {
			return nil, fmt.Errorf("invalid asset name %q in checksums.txt", fields[1])
		}
		if prev, exists := out[name]; exists && prev != digest {
			return nil, fmt.Errorf("conflicting duplicate checksum entries for %q", name)
		}
		out[name] = digest
	}
	if len(out) == 0 {
		return nil, errors.New("checksums.txt contains no valid entries")
	}
	return out, nil
}

type archiveCandidate struct {
	url    string
	source string // "official"|"mirror"
}

func expandMirrorTemplate(tmpl, primary, version, asset, goos, goarch string) string {
	t := strings.TrimSpace(tmpl)
	if strings.Contains(t, "{url}") || strings.Contains(t, "{asset}") {
		r := strings.NewReplacer(
			"{url}", primary,
			"{version}", version,
			"{asset}", asset,
			"{os}", goos,
			"{arch}", goarch,
		)
		return r.Replace(t)
	}
	return strings.TrimRight(t, "/") + "/" + primary
}

// DownloadArchive downloads a release archive with mirror fallback, verifying each source's stream SHA-256
// against the GitHub-anchored ExpectedSHA256 before returning.
func (f *HTTPFetcher) DownloadArchive(ctx context.Context, req port.ArchiveDownloadRequest) (string, string, error) {
	if f == nil {
		return "", "", errors.New("release fetcher unavailable")
	}
	expected := strings.ToLower(strings.TrimSpace(req.ExpectedSHA256))
	if !isHex64Lower(expected) {
		return "", "", errors.New("expected archive SHA-256 is missing or invalid")
	}
	if strings.TrimSpace(req.DstPath) == "" || strings.TrimSpace(req.AssetName) == "" || !semver.IsStableTag(req.Tag) {
		return "", "", errors.New("invalid archive download request")
	}

	primaryURL := fmt.Sprintf("%s/releases/download/%s/%s", f.baseURL, req.Tag, req.AssetName)
	var mirrorCands []archiveCandidate
	for _, rawM := range req.Mirrors {
		m := strings.TrimSpace(rawM)
		lc := strings.ToLower(m)
		if m == "" || lc == "none" || lc == "off" {
			continue
		}
		mirrorCands = append(mirrorCands, archiveCandidate{
			url:    expandMirrorTemplate(m, primaryURL, req.Version, req.AssetName, req.GOOS, req.GOARCH),
			source: "mirror",
		})
	}
	officialCand := archiveCandidate{url: primaryURL, source: "official"}

	var candidates []archiveCandidate
	if req.MirrorFirst && len(mirrorCands) > 0 {
		candidates = append(candidates, mirrorCands...)
		candidates = append(candidates, officialCand)
	} else {
		candidates = append(candidates, officialCand)
		candidates = append(candidates, mirrorCands...)
	}

	if err := os.MkdirAll(filepath.Dir(req.DstPath), 0o700); err != nil {
		return "", "", err
	}

	var lastErr error
	for _, cand := range candidates {
		if ctx.Err() != nil {
			_ = os.Remove(req.DstPath)
			return "", "", ctx.Err()
		}
		if req.OnMirrorAttempt != nil {
			if err := req.OnMirrorAttempt(); err != nil {
				_ = os.Remove(req.DstPath)
				return "", "", err
			}
		}
		actualSHA, err := f.downloadOneVerified(ctx, cand.url, req.DstPath, expected)
		if err == nil {
			return cand.source, actualSHA, nil
		}
		_ = os.Remove(req.DstPath)
		lastErr = err
	}
	if lastErr == nil {
		lastErr = errors.New("no archive download candidates available")
	}
	return "", "", lastErr
}

func (f *HTTPFetcher) downloadOneVerified(ctx context.Context, rawURL, dstPath, expectedSHA string) (string, error) {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	if err := f.validateURL(parsed, false); err != nil {
		return "", err
	}

	reqCtx, cancel := context.WithTimeout(ctx, downloadTimeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("User-Agent", "agent-hud-updater/2")

	client := f.cloneClient(downloadTimeout, func(nextReq *http.Request, via []*http.Request) error {
		if len(via) > maxRedirectHops {
			return fmt.Errorf("download redirect limit exceeded (>%d)", maxRedirectHops)
		}
		if err := f.validateURL(nextReq.URL, false); err != nil {
			return err
		}
		stripSensitiveRedirectHeaders(nextReq)
		return nil
	})

	resp, err := client.Do(httpReq)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("archive download returned HTTP %d", resp.StatusCode)
	}

	_ = os.Remove(dstPath)
	outF, err := os.OpenFile(dstPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return "", err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = outF.Close()
			_ = os.Remove(dstPath)
		}
	}()

	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(outF, h), io.LimitReader(resp.Body, maxArchiveBodyBytes+1))
	if copyErr != nil {
		return "", copyErr
	}
	if n > maxArchiveBodyBytes {
		return "", errors.New("archive download exceeds 64 MiB safety limit")
	}
	if err := outF.Sync(); err != nil {
		return "", err
	}
	if err := outF.Close(); err != nil {
		return "", err
	}

	actual := hex.EncodeToString(h.Sum(nil))
	if actual != expectedSHA {
		_ = os.Remove(dstPath)
		return "", fmt.Errorf("archive SHA-256 mismatch (expected=%s actual=%s)", expectedSHA, actual)
	}
	cleanup = false
	return actual, nil
}
