package pricing_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	pricingadapter "github.com/FlameMida/agent-hud/internal/adapter/outbound/pricing"
	domainpricing "github.com/FlameMida/agent-hud/internal/domain/pricing"
)

func buildValidLiteLLMJSON(count int) string {
	var b strings.Builder
	b.WriteString(`{"sample_spec":{"input_cost_per_token":0.001},`)
	b.WriteString(`"bad-negative":{"input_cost_per_token":-0.001,"output_cost_per_token":0.002},`)
	b.WriteString(`"free-model":{"input_cost_per_token":0,"output_cost_per_token":0,"max_input_tokens":128000},`)
	b.WriteString(`"missing-fields":{"mode":"chat"}`)
	for i := 0; i < count; i++ {
		fmt.Fprintf(&b, `,"model-%02d":{"input_cost_per_token":0.000003,"output_cost_per_token":0.000015,"cache_read_input_token_cost":0.0000003,"cache_creation_input_token_cost":0.00000375,"max_input_tokens":200000}`, i)
	}
	b.WriteString("}")
	return b.String()
}

func buildValidOpenRouterJSON(count int) string {
	var b strings.Builder
	b.WriteString(`{"data":[`)
	for i := 0; i < count; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"id":"openai/or-model-%02d","context_length":400000,"pricing":{"prompt":"0.000002","completion":"0.000008","input_cache_read":"0.0000005"}}`, i)
	}
	b.WriteString(`]}`)
	return b.String()
}

func hostOf(t *testing.T, rawURL string) string {
	t.Helper()
	u, err := url.Parse(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	return u.Hostname()
}

func TestPricingFetcherMergesSourcesEnforces16MiBPlusOneAndAllowlistedRedirects(t *testing.T) {
	t.Run("single source success plus other source failure validates explicit 0 and rejects negative", func(t *testing.T) {
		goodSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildValidLiteLLMJSON(12)))
		}))
		defer goodSrv.Close()

		badSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer badSrv.Close()

		f := pricingadapter.NewFetcher(
			pricingadapter.WithLiteLLMURL(goodSrv.URL),
			pricingadapter.WithOpenRouterURL(badSrv.URL),
			pricingadapter.WithAllowedHosts(hostOf(t, goodSrv.URL)),
			pricingadapter.WithAllowHTTPForTest(true),
		)
		cat, err := f.Fetch(context.Background())
		if err != nil {
			t.Fatalf("Fetch with single surviving source failed: %v", err)
		}
		if len(cat.Models) < 12 {
			t.Fatalf("expected >= 12 models, got %d", len(cat.Models))
		}
		if _, hasBad := cat.Models["bad-negative"]; hasBad {
			t.Fatalf("negative price model was not rejected")
		}
		if _, hasMissing := cat.Models["missing-fields"]; hasMissing {
			t.Fatalf("missing-fields model was not rejected")
		}
		if freeP, ok := cat.Models["free-model"]; !ok || freeP.InputPer1M != 0 || freeP.OutputPer1M != 0 {
			t.Fatalf("explicit 0 free-model was rejected or mangled: ok=%v price=%+v", ok, freeP)
		}
	})

	t.Run("rejects catalog with fewer than 10 valid models", func(t *testing.T) {
		smallSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildValidOpenRouterJSON(5)))
		}))
		defer smallSrv.Close()

		f := pricingadapter.NewFetcher(
			pricingadapter.WithLiteLLMURL(smallSrv.URL),
			pricingadapter.WithOpenRouterURL(smallSrv.URL),
			pricingadapter.WithAllowedHosts(hostOf(t, smallSrv.URL)),
			pricingadapter.WithAllowHTTPForTest(true),
		)
		if _, err := f.Fetch(context.Background()); err == nil {
			t.Fatalf("expected error for < 10 valid models")
		}
	})

	t.Run("rejects 16 MiB + 1 oversized response and preserves existing disk cache", func(t *testing.T) {
		cacheDir := t.TempDir()
		store := pricingadapter.NewCatalogStore(cacheDir)
		seed := domainpricing.BuiltinCatalog()
		seed.UpdatedAtUnix = 1700000000
		if err := store.Save(seed); err != nil {
			t.Fatal(err)
		}

		bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Write 16 MiB + 1 bytes
			payload := bytes.Repeat([]byte(" "), (16<<20)+1)
			_, _ = w.Write(payload)
		}))
		defer bigSrv.Close()

		f := pricingadapter.NewFetcher(
			pricingadapter.WithLiteLLMURL(bigSrv.URL),
			pricingadapter.WithOpenRouterURL(bigSrv.URL),
			pricingadapter.WithAllowedHosts(hostOf(t, bigSrv.URL)),
			pricingadapter.WithAllowHTTPForTest(true),
		)
		if _, err := f.Fetch(context.Background()); err == nil {
			t.Fatalf("expected error for 16 MiB + 1 oversized body")
		}
		loaded, ok := store.Load()
		if !ok || loaded.UpdatedAtUnix != 1700000000 {
			t.Fatalf("existing cache was damaged after oversized fetch: ok=%v cat=%+v", ok, loaded)
		}
	})

	t.Run("rejects redirect to non-allowlisted host and rejects > 3 redirect hops", func(t *testing.T) {
		evilSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(buildValidLiteLLMJSON(12)))
		}))
		defer evilSrv.Close()

		redirToEvil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "https://evil.example.invalid/prices.json", http.StatusFound)
		}))
		defer redirToEvil.Close()

		fEvil := pricingadapter.NewFetcher(
			pricingadapter.WithLiteLLMURL(redirToEvil.URL),
			pricingadapter.WithOpenRouterURL(redirToEvil.URL),
			pricingadapter.WithAllowedHosts(hostOf(t, redirToEvil.URL)),
			pricingadapter.WithAllowHTTPForTest(true),
		)
		if _, err := fEvil.Fetch(context.Background()); err == nil {
			t.Fatalf("expected redirect to non-allowlisted host to be rejected")
		}

		// 4 redirect hops (> 3 max) must be rejected.
		var hopsSrv *httptest.Server
		hopsSrv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				http.Redirect(w, r, hopsSrv.URL+"/1", http.StatusFound)
			case "/1":
				http.Redirect(w, r, hopsSrv.URL+"/2", http.StatusFound)
			case "/2":
				http.Redirect(w, r, hopsSrv.URL+"/3", http.StatusFound)
			case "/3":
				http.Redirect(w, r, hopsSrv.URL+"/4", http.StatusFound)
			default:
				_, _ = w.Write([]byte(buildValidLiteLLMJSON(12)))
			}
		}))
		defer hopsSrv.Close()

		fHops := pricingadapter.NewFetcher(
			pricingadapter.WithLiteLLMURL(hopsSrv.URL+"/"),
			pricingadapter.WithOpenRouterURL(hopsSrv.URL+"/"),
			pricingadapter.WithAllowedHosts(hostOf(t, hopsSrv.URL)),
			pricingadapter.WithAllowHTTPForTest(true),
		)
		if _, err := fHops.Fetch(context.Background()); err == nil {
			t.Fatalf("expected > 3 redirect hops to be rejected")
		}
	})
}
