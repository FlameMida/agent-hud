package update_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FlameMida/agent-hud/internal/adapter/outbound/update"
	"github.com/FlameMida/agent-hud/internal/port"
)

func sha256HexBytes(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

func TestHTTPFetcher_StrictAllowlistChecksumsConflictMirrorFallbackAndLeaseHook(t *testing.T) {
	ctx := context.Background()

	// 1. ResolveLatestTag: 302 to v2.0.3 succeeds; prerelease v2.0.3-rc.1, foreign host, userinfo rejected.
	t.Run("resolve_latest_tag_strict_rules", func(t *testing.T) {
		var loc string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/releases/latest" {
				w.Header().Set("Location", loc)
				w.WriteHeader(http.StatusFound)
				return
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		f := update.NewHTTPFetcher(
			update.WithBaseURL(srv.URL),
			update.WithAllowedHosts(u.Hostname()),
			update.WithAllowHTTPForTest(true),
		)

		loc = srv.URL + "/releases/tag/v2.0.3"
		tag, err := f.ResolveLatestTag(ctx)
		if err != nil || tag != "v2.0.3" {
			t.Fatalf("valid stable tag: got (%q, %v), want (v2.0.3, nil)", tag, err)
		}

		badLocs := []string{
			srv.URL + "/releases/tag/v2.0.3-rc.1",
			"https://evil.example.com/releases/tag/v2.0.3",
			"http://user:pass@" + u.Host + "/releases/tag/v2.0.3",
		}
		for _, bl := range badLocs {
			loc = bl
			if got, err := f.ResolveLatestTag(ctx); err == nil {
				t.Fatalf("expected reject for location %q, got tag=%q", bl, got)
			}
		}
	})

	// 2. FetchChecksums: allowlisted redirect strips Authorization/Cookie; non-allowlisted, http:// (when disallowed),
	//    > 1 MiB + 1 sentinel, and duplicate conflicting digests all fail closed.
	t.Run("fetch_checksums_allowlist_header_strip_sentinel_and_conflict", func(t *testing.T) {
		var sawAuth, sawCookie atomic.Bool
		var assetBody []byte
		assetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") != "" {
				sawAuth.Store(true)
			}
			if r.Header.Get("Cookie") != "" {
				sawCookie.Store(true)
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(assetBody)
		}))
		defer assetSrv.Close()

		var redirectTarget string
		ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/checksums.txt") {
				w.Header().Set("Location", redirectTarget)
				w.WriteHeader(http.StatusFound)
				return
			}
			http.NotFound(w, r)
		}))
		defer ghSrv.Close()

		ghURL, _ := url.Parse(ghSrv.URL)
		assetURL, _ := url.Parse(assetSrv.URL)
		// Use custom RoundTripper injecting Authorization/Cookie on the first request to verify redirect strips them!
		injectClient := &http.Client{
			Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if req.URL.Host == ghURL.Host {
					req.Header.Set("Authorization", "Bearer secret-token")
					req.Header.Set("Cookie", "session=secret")
				}
				return http.DefaultTransport.RoundTrip(req)
			}),
		}

		f := update.NewHTTPFetcher(
			update.WithBaseURL(ghSrv.URL),
			update.WithAllowedHosts(ghURL.Hostname(), assetURL.Hostname()),
			update.WithAllowHTTPForTest(true),
			update.WithHTTPClient(injectClient),
		)

		goodDigest1 := strings.Repeat("a", 64)
		goodDigest2 := strings.Repeat("b", 64)
		assetBody = []byte(goodDigest1 + "  agent-hud-v2.0.3-darwin-arm64.tar.gz\n" + goodDigest2 + "  agent-hud-darwin-arm64\n")
		redirectTarget = assetSrv.URL + "/release-assets/checksums.txt"

		sums, err := f.FetchChecksums(ctx, "v2.0.3")
		if err != nil {
			t.Fatalf("FetchChecksums valid redirect failed: %v", err)
		}
		if sums["agent-hud-v2.0.3-darwin-arm64.tar.gz"] != goodDigest1 || sums["agent-hud-darwin-arm64"] != goodDigest2 {
			t.Fatalf("unexpected checksums map: %+v", sums)
		}
		if sawAuth.Load() || sawCookie.Load() {
			t.Fatalf("redirect leaked sensitive headers: auth=%v cookie=%v", sawAuth.Load(), sawCookie.Load())
		}

		// Non-allowlisted redirect host -> rejected.
		redirectTarget = "https://untrusted.example.net/checksums.txt"
		if _, err := f.FetchChecksums(ctx, "v2.0.3"); err == nil {
			t.Fatalf("expected non-allowlisted redirect rejected")
		}

		// http:// rejected when allowHTTPTest == false.
		strictF := update.NewHTTPFetcher(
			update.WithBaseURL(ghSrv.URL),
			update.WithAllowedHosts(ghURL.Hostname(), assetURL.Hostname()),
		)
		redirectTarget = assetSrv.URL + "/release-assets/checksums.txt"
		if _, err := strictF.FetchChecksums(ctx, "v2.0.3"); err == nil {
			t.Fatalf("expected http:// rejected when AllowHTTPForTest is false")
		}

		// > 1 MiB + 1 sentinel -> rejected.
		redirectTarget = assetSrv.URL + "/release-assets/checksums.txt"
		assetBody = bytes.Repeat([]byte("a"), (1<<20)+1)
		if _, err := f.FetchChecksums(ctx, "v2.0.3"); err == nil {
			t.Fatalf("expected >1MiB checksums.txt rejected")
		}

		// Duplicate conflicting digests -> fail-closed!
		assetBody = []byte(goodDigest1 + "  agent-hud-v2.0.3-darwin-arm64.tar.gz\n" + goodDigest2 + "  agent-hud-v2.0.3-darwin-arm64.tar.gz\n")
		if _, err := f.FetchChecksums(ctx, "v2.0.3"); err == nil {
			t.Fatalf("expected duplicate conflicting digest rejected")
		}
	})

	// 3. DownloadArchive: first mirror returns HTTP 200 tampered bytes -> deletes temp, invokes OnMirrorAttempt,
	//    falls back to healthy second source; also tests empty Mirrors (disables default mirrors) & template expansion.
	t.Run("download_archive_tampered_mirror_fallback_lease_hook_and_templates", func(t *testing.T) {
		goodPayload := []byte("real-release-archive-bytes-for-v2.0.3")
		goodSHA := sha256HexBytes(goodPayload)
		var m1Hits, m2Hits, officialHits atomic.Int32
		var m2Path string

		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasPrefix(r.URL.Path, "/m1/"):
				m1Hits.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte("TAMPERED-HTTP-200-PAYLOAD"))
			case strings.HasPrefix(r.URL.Path, "/m2/"):
				m2Hits.Add(1)
				m2Path = r.URL.Path
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(goodPayload)
			case r.URL.Path == "/releases/download/v2.0.3/agent-hud-v2.0.3-darwin-arm64.tar.gz":
				officialHits.Add(1)
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write(goodPayload)
			default:
				http.NotFound(w, r)
			}
		}))
		defer srv.Close()

		u, _ := url.Parse(srv.URL)
		f := update.NewHTTPFetcher(
			update.WithBaseURL(srv.URL),
			update.WithAllowedHosts(u.Hostname()),
			update.WithAllowHTTPForTest(true),
		)

		dst := filepath.Join(t.TempDir(), "stage.arc")
		var leaseHooks atomic.Int32
		src, gotSHA, err := f.DownloadArchive(ctx, port.ArchiveDownloadRequest{
			Tag:            "v2.0.3",
			Version:        "2.0.3",
			GOOS:           "darwin",
			GOARCH:         "arm64",
			AssetName:      "agent-hud-v2.0.3-darwin-arm64.tar.gz",
			ExpectedSHA256: goodSHA,
			Mirrors: []string{
				srv.URL + "/m1",
				srv.URL + "/m2/{version}/{os}/{arch}/{asset}",
			},
			MirrorFirst:     true,
			DstPath:         dst,
			OnMirrorAttempt: func() error { leaseHooks.Add(1); return nil },
		})
		if err != nil {
			t.Fatalf("DownloadArchive mirror fallback failed: %v", err)
		}
		if src != "mirror" || gotSHA != goodSHA {
			t.Fatalf("got (%q, %q), want (mirror, %q)", src, gotSHA, goodSHA)
		}
		if m1Hits.Load() != 1 || m2Hits.Load() != 1 || leaseHooks.Load() < 2 {
			t.Fatalf("expected tampered m1 then healthy m2 with lease hooks >=2: m1=%d m2=%d hooks=%d", m1Hits.Load(), m2Hits.Load(), leaseHooks.Load())
		}
		if m2Path != "/m2/2.0.3/darwin/arm64/agent-hud-v2.0.3-darwin-arm64.tar.gz" {
			t.Fatalf("unexpected expanded template path: %q", m2Path)
		}

		// Empty Mirrors slice -> downloads directly from official primary only (no default mirrors used).
		dst2 := filepath.Join(t.TempDir(), "stage2.arc")
		src2, gotSHA2, err := f.DownloadArchive(ctx, port.ArchiveDownloadRequest{
			Tag:            "v2.0.3",
			Version:        "2.0.3",
			GOOS:           "darwin",
			GOARCH:         "arm64",
			AssetName:      "agent-hud-v2.0.3-darwin-arm64.tar.gz",
			ExpectedSHA256: goodSHA,
			Mirrors:        []string{},
			DstPath:        dst2,
		})
		if err != nil || src2 != "official" || gotSHA2 != goodSHA || officialHits.Load() != 1 {
			t.Fatalf("official-only download failed: src=%q sha=%q hits=%d err=%v", src2, gotSHA2, officialHits.Load(), err)
		}
	})
}

func TestUpdateStateAllWritePathsMirrorLeaseFailureAbortsDownload(t *testing.T) {
	ctx := context.Background()
	goodPayload := []byte("real-release-archive-bytes")
	goodSHA := sha256HexBytes(goodPayload)
	var m1Hits, m2Hits, officialHits atomic.Int32

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasPrefix(r.URL.Path, "/m1/"):
			m1Hits.Add(1)
			w.WriteHeader(http.StatusBadGateway)
		case strings.HasPrefix(r.URL.Path, "/m2/"):
			m2Hits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(goodPayload)
		default:
			officialHits.Add(1)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(goodPayload)
		}
	}))
	defer srv.Close()

	u, _ := url.Parse(srv.URL)
	f := update.NewHTTPFetcher(
		update.WithBaseURL(srv.URL),
		update.WithAllowedHosts(u.Hostname()),
		update.WithAllowHTTPForTest(true),
	)

	injectedLeaseErr := errors.New("lease renew save failed on mirror 2")
	var attempts atomic.Int32
	dst := filepath.Join(t.TempDir(), "stage.arc")
	_, _, err := f.DownloadArchive(ctx, port.ArchiveDownloadRequest{
		Tag:            "v2.0.3",
		Version:        "2.0.3",
		GOOS:           "darwin",
		GOARCH:         "arm64",
		AssetName:      "agent-hud-v2.0.3-darwin-arm64.tar.gz",
		ExpectedSHA256: goodSHA,
		Mirrors:        []string{srv.URL + "/m1", srv.URL + "/m2"},
		MirrorFirst:    true,
		DstPath:        dst,
		OnMirrorAttempt: func() error {
			if attempts.Add(1) == 2 {
				return injectedLeaseErr
			}
			return nil
		},
	})
	if !errors.Is(err, injectedLeaseErr) {
		t.Fatalf("DownloadArchive err=%v, want injectedLeaseErr", err)
	}
	if m1Hits.Load() != 1 || m2Hits.Load() != 0 || officialHits.Load() != 0 {
		t.Fatalf("expected abort before m2/official: m1=%d m2=%d official=%d", m1Hits.Load(), m2Hits.Load(), officialHits.Load())
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
